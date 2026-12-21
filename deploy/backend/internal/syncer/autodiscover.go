package syncer

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"flow-analytics-backend/internal/librenms"
	"flow-analytics-backend/internal/model"
)

// AutoDiscoverStore abstracts repository access required by AutoDiscoverSyncer.
type AutoDiscoverStore interface {
	FindUnregisteredExporters(ctx context.Context, minutes int) ([]string, error)
	ExporterExists(ctx context.Context, exporterIP string) (bool, error)
	GetExporterDevices(ctx context.Context) ([]model.ExporterDevice, error)
	SaveExporterDevice(ctx context.Context, dev model.ExporterDevice) error
	SaveDeviceInterface(ctx context.Context, item model.DeviceInterface) error
	GetActiveInterfacesForExporter(ctx context.Context, exporterIP string) ([]uint32, error)
}

// LibreDeviceFetcher abstracts LibreNMS metadata and port queries.
type LibreDeviceFetcher interface {
	GetDeviceByIP(ctx context.Context, ip string) (*librenms.LibreDevice, error)
	GetDevicePorts(ctx context.Context, deviceIdOrIP string) ([]librenms.LibrePort, error)
}

type AutoDiscoverSyncer struct {
	repo        AutoDiscoverStore
	libreClient LibreDeviceFetcher
	interval    time.Duration
	stopCh      chan struct{}
	syncMu      sync.Mutex
}

func NewAutoDiscoverSyncer(repo AutoDiscoverStore, libreClient LibreDeviceFetcher, interval time.Duration) *AutoDiscoverSyncer {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	return &AutoDiscoverSyncer{
		repo:        repo,
		libreClient: libreClient,
		interval:    interval,
		stopCh:      make(chan struct{}),
	}
}

func (s *AutoDiscoverSyncer) Start() {
	go func() {
		log.Printf("[*] NetFlow Auto-Discovery & LibreNMS Syncer started (Interval: %v)", s.interval)

		initCtx, initCancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, _ = s.CheckAndSyncNewExporters(initCtx)
		initCancel()

		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()

		for {
			select {
			case <-s.stopCh:
				log.Println("[*] NetFlow Auto-Discovery Syncer stopped")
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				_, _ = s.CheckAndSyncNewExporters(ctx)
				cancel()
			}
		}
	}()
}

func (s *AutoDiscoverSyncer) Stop() {
	close(s.stopCh)
}

// CheckAndSyncNewExporters inspects newly seen NetFlow exporters. It enriches via LibreNMS first
// and creates a fallback placeholder ONLY when the exporter is genuinely not registered yet.
func (s *AutoDiscoverSyncer) CheckAndSyncNewExporters(ctx context.Context) ([]string, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	unregistered, err := s.repo.FindUnregisteredExporters(ctx, 10)
	if err != nil {
		log.Printf("[WARN] [AutoDiscover] Failed to query unregistered exporters: %v", err)
		return nil, err
	}
	if len(unregistered) == 0 {
		return nil, nil
	}

	log.Printf("[+] [AutoDiscover] Detected %d new NetFlow exporter(s) needing registration: %v", len(unregistered), unregistered)
	var synced []string
	for _, ip := range unregistered {
		if _, err := s.syncDeviceFromLibreNMS(ctx, ip); err == nil {
			synced = append(synced, ip)
			continue
		}
		// Ensure we never overwrite an already-registered exporter with a fallback placeholder
		exists, _ := s.repo.ExporterExists(ctx, ip)
		if exists {
			continue
		}
		if err := s.registerFallbackExporter(ctx, ip); err == nil {
			synced = append(synced, ip)
		} else {
			log.Printf("[WARN] [AutoDiscover] Failed to auto-register exporter %s: %v", ip, err)
		}
	}
	return synced, nil
}

// SyncDevice explicitly synchronizes one exporter's device name and interfaces from LibreNMS.
// If LibreNMS fails or rejects credentials, existing local metadata is preserved untouched and the error is returned.
func (s *AutoDiscoverSyncer) SyncDevice(ctx context.Context, ip string) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	_, err := s.syncDeviceFromLibreNMS(ctx, ip)
	return err
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		trimmed := strings.TrimSpace(v)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func formatInterfaceDisplayName(ifIndex uint32, ifName, ifDescr, ifAlias string) (string, string) {
	base := firstNonEmpty(ifName, ifDescr, fmt.Sprintf("Port #%d", ifIndex))
	alias := strings.TrimSpace(ifAlias)
	descr := strings.TrimSpace(ifDescr)

	if alias != "" && !strings.EqualFold(alias, base) {
		return base, fmt.Sprintf("%s (%s)", base, alias)
	}
	if descr != "" && !strings.EqualFold(descr, base) {
		return base, fmt.Sprintf("%s (%s)", base, descr)
	}
	return base, base
}

func (s *AutoDiscoverSyncer) syncDeviceFromLibreNMS(ctx context.Context, ip string) (int, error) {
	ip = strings.TrimSpace(ip)
	if ip == "" || ip == "0.0.0.0" {
		return 0, fmt.Errorf("无效的设备 IP")
	}
	if s.libreClient == nil {
		return 0, fmt.Errorf("LibreNMS 客户端未初始化")
	}

	ld, err := s.libreClient.GetDeviceByIP(ctx, ip)
	if err != nil {
		return 0, err
	}
	if ld == nil {
		return 0, fmt.Errorf("LibreNMS 未找到设备 %s", ip)
	}

	sysName := firstNonEmpty(ld.SysName, ld.Display, ld.Hostname, ip)
	sysDescr := firstNonEmpty(ld.SysDescr, ld.Hardware)
	devType := InferDeviceType(ld.OS + " " + ld.Hardware + " " + sysDescr + " " + ld.Type)

	displayName := sysName
	if !strings.EqualFold(sysName, ip) && !strings.Contains(sysName, ip) {
		displayName = fmt.Sprintf("%s (%s)", sysName, ip)
	}

	samplingRate := s.getExistingSamplingRate(ctx, ip)
	dev := model.ExporterDevice{
		ExporterIP:    ip,
		DeviceName:    displayName,
		DeviceType:    devType,
		Location:      strings.TrimSpace(ld.Location),
		Admin:         strings.TrimSpace(ld.SysContact),
		SNMPCommunity: strings.TrimSpace(ld.Community),
		SNMPVersion:   strings.TrimSpace(ld.SNMPVer),
		SamplingRate:  samplingRate,
		Description:   fmt.Sprintf("已由 LibreNMS 同步: %s (硬件: %s, 系统: %s)", sysName, strings.TrimSpace(ld.Hardware), strings.TrimSpace(ld.OS)),
	}
	if err := s.repo.SaveExporterDevice(ctx, dev); err != nil {
		return 0, fmt.Errorf("保存设备信息失败: %w", err)
	}

	portQueryKey := ip
	if ld.DeviceID > 0 {
		portQueryKey = strconv.Itoa(ld.DeviceID)
	}
	ports, pErr := s.libreClient.GetDevicePorts(ctx, portQueryKey)
	if pErr != nil && portQueryKey != ip {
		ports, pErr = s.libreClient.GetDevicePorts(ctx, ip)
	}
	if pErr != nil {
		return 0, fmt.Errorf("设备名称已更新，但拉取端口与备注失败: %w", pErr)
	}

	portCount := 0
	for _, p := range ports {
		if p.IfIndex == 0 {
			continue
		}
		speed := uint32(p.IfSpeed / 1000000)
		if speed == 0 {
			speed = 1000
		}
		cleanIfName, dispName := formatInterfaceDisplayName(p.IfIndex, p.IfName, p.IfDescr, p.IfAlias)
		ifc := model.DeviceInterface{
			ExporterIP:  ip,
			IfIndex:     p.IfIndex,
			IfName:      cleanIfName,
			IfDescr:     strings.TrimSpace(p.IfDescr),
			IfAlias:     strings.TrimSpace(p.IfAlias),
			DisplayName: dispName,
			SpeedMbps:   speed,
		}
		if err := s.repo.SaveDeviceInterface(ctx, ifc); err == nil {
			portCount++
		}
	}

	log.Printf("[+] [LibreNMS] Successfully synced %s as %q (%s) with %d ports", ip, displayName, devType, portCount)
	return portCount, nil
}

func (s *AutoDiscoverSyncer) registerFallbackExporter(ctx context.Context, ip string) error {
	ip = strings.TrimSpace(ip)
	dev := model.ExporterDevice{
		ExporterIP:   ip,
		DeviceName:   fmt.Sprintf("网络设备 (%s)", ip),
		DeviceType:   "Switch",
		SamplingRate: s.getExistingSamplingRate(ctx, ip),
		Description:  "由 NetFlow 流量自动发现入库 (LibreNMS 暂未匹配或未配置)",
	}
	if err := s.repo.SaveExporterDevice(ctx, dev); err != nil {
		return fmt.Errorf("failed to save fallback exporter device: %w", err)
	}

	ifIndices, _ := s.repo.GetActiveInterfacesForExporter(ctx, ip)
	for _, idx := range ifIndices {
		ifc := model.DeviceInterface{
			ExporterIP:  ip,
			IfIndex:     idx,
			IfName:      fmt.Sprintf("Port #%d", idx),
			DisplayName: fmt.Sprintf("接口 #%d (自动流采样口)", idx),
			SpeedMbps:   1000,
		}
		_ = s.repo.SaveDeviceInterface(ctx, ifc)
	}
	log.Printf("[+] [AutoDiscover] Registered fallback exporter %s with %d active flow ports", ip, len(ifIndices))
	return nil
}

func (s *AutoDiscoverSyncer) getExistingSamplingRate(ctx context.Context, ip string) uint32 {
	devs, err := s.repo.GetExporterDevices(ctx)
	if err != nil {
		return 0
	}
	for _, d := range devs {
		if d.ExporterIP == ip {
			return d.SamplingRate
		}
	}
	return 0
}

// SyncAllRegisteredDevices synchronizes all registered + recently active exporters against LibreNMS.
// Returns the count of successfully synced devices and an error if zero devices succeeded or any global error occurred.
func (s *AutoDiscoverSyncer) SyncAllRegisteredDevices(ctx context.Context) (int, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	targetIPs := make([]string, 0)
	seen := make(map[string]bool)

	devs, err := s.repo.GetExporterDevices(ctx)
	if err != nil {
		return 0, err
	}
	for _, dev := range devs {
		ip := strings.TrimSpace(dev.ExporterIP)
		if ip != "" && !seen[ip] {
			seen[ip] = true
			targetIPs = append(targetIPs, ip)
		}
	}

	unregistered, _ := s.repo.FindUnregisteredExporters(ctx, 60)
	for _, ip := range unregistered {
		ip = strings.TrimSpace(ip)
		if ip != "" && !seen[ip] {
			seen[ip] = true
			targetIPs = append(targetIPs, ip)
		}
	}

	if len(targetIPs) == 0 {
		return 0, nil
	}

	syncedCount := 0
	var errMsgs []string
	for _, ip := range targetIPs {
		if _, syncErr := s.syncDeviceFromLibreNMS(ctx, ip); syncErr == nil {
			syncedCount++
		} else {
			errMsgs = append(errMsgs, fmt.Sprintf("%s: %v", ip, syncErr))
			log.Printf("[WARN] [LibreNMS Sync] Device %s failed: %v", ip, syncErr)
		}
	}

	if syncedCount == 0 && len(errMsgs) > 0 {
		return 0, fmt.Errorf("%s", errMsgs[0])
	}
	return syncedCount, nil
}

func InferDeviceType(raw string) string {
	rawLower := strings.ToLower(raw)
	if strings.Contains(rawLower, "forti") || strings.Contains(rawLower, "firewall") {
		return "Firewall"
	}
	if strings.Contains(rawLower, "router") {
		return "Router"
	}
	if strings.Contains(rawLower, "switch") || strings.Contains(rawLower, "catalyst") ||
		strings.Contains(rawLower, "c29") || strings.Contains(rawLower, "c9") ||
		strings.Contains(rawLower, "ios") || strings.Contains(rawLower, "h3c") {
		return "Switch"
	}
	return "Switch"
}
