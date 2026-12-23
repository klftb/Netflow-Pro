package alert

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"flow-analytics-backend/internal/model"
	"flow-analytics-backend/internal/repository"
)

const (
	SeverityCritical = "CRITICAL"
	SeverityHigh     = "HIGH"
	SeverityMedium   = "MEDIUM"
	SeverityLow      = "LOW"
)

// Engine orchestrates practical NetFlow/sFlow anomaly detection, state tracking,
// Top-N internal IP attribution on line alerts, ClickHouse persistence, and Webhook push.
type Engine struct {
	repo       *repository.ClickHouseRepo
	resolver   *repository.IPResolver
	outputFile string
	running    bool

	mu                sync.RWMutex
	portScanThreshold uint64
	silenceMinutes    int
	notifyCfg         model.NotifySettings
	emailConds        model.EmailConditions
	emailGroups       []model.EmailNotifyGroup
	emailTemplates    []model.EmailTemplate
	alertSilences     []model.AlertSilence
	rules             []model.AlertRule
	exporterMeta      map[string]model.ExporterDevice
	eventsByKey       map[string]*model.AlertEvent
	streakCounters    map[string]int
	lastNotified      map[string]time.Time

	baselineMu    sync.RWMutex
	baselineCache map[string]float64
	baselineAt    time.Time
}

func NewEngine(repo *repository.ClickHouseRepo, resolver *repository.IPResolver, outputFile string) *Engine {
	e := &Engine{
		repo:              repo,
		resolver:          resolver,
		outputFile:        outputFile,
		running:           true,
		portScanThreshold: 100,
		silenceMinutes:    5,
		exporterMeta:      make(map[string]model.ExporterDevice),
		eventsByKey:       make(map[string]*model.AlertEvent),
		streakCounters:    make(map[string]int),
		lastNotified:      make(map[string]time.Time),
		baselineCache:     make(map[string]float64),
	}
	return e
}

func (e *Engine) SetResolver(resolver *repository.IPResolver) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.resolver = resolver
}

// GetRuleSnapshot returns a thread-safe copy of the alert rule matching ruleID, or nil if absent.
func (e *Engine) GetRuleSnapshot(ruleID string) *model.AlertRule {
	if strings.TrimSpace(ruleID) == "" {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for i := range e.rules {
		if e.rules[i].ID == ruleID {
			cp := e.rules[i]
			return &cp
		}
	}
	return nil
}

func deviceMatchesGroupToken(exporterIP string, dev model.ExporterDevice, hasMeta bool, token string) bool {
	t := strings.TrimSpace(token)
	if t == "" {
		return false
	}
	low := strings.ToLower(t)
	if strings.HasPrefix(low, "type:") {
		return hasMeta && strings.EqualFold(strings.TrimSpace(dev.DeviceType), strings.TrimSpace(t[5:]))
	}
	if strings.HasPrefix(low, "location:") {
		return hasMeta && strings.EqualFold(strings.TrimSpace(dev.Location), strings.TrimSpace(t[9:]))
	}
	if strings.EqualFold(strings.TrimSpace(exporterIP), t) {
		return true
	}
	return hasMeta && (strings.EqualFold(strings.TrimSpace(dev.DeviceType), t) || strings.EqualFold(strings.TrimSpace(dev.Location), t))
}

// RuleMatchesExporter checks include (exporter_ip / match_device_groups) and exclude
// (exclude_exporter_ips / exclude_device_groups). Exclude always takes precedence.
func RuleMatchesExporter(rule model.AlertRule, exporterIP string, exporters map[string]model.ExporterDevice) bool {
	ip := strings.TrimSpace(exporterIP)
	dev, hasMeta := exporters[ip]

	for _, exIP := range splitRuleCSV(rule.ExcludeExporterIPs) {
		if strings.EqualFold(exIP, ip) {
			return false
		}
	}
	for _, exGrp := range splitRuleCSV(rule.ExcludeDeviceGroups) {
		if deviceMatchesGroupToken(ip, dev, hasMeta, exGrp) {
			return false
		}
	}

	incIPs := splitRuleCSV(rule.ExporterIP)
	incGrps := splitRuleCSV(rule.MatchDeviceGroups)
	if len(incIPs) == 0 && len(incGrps) == 0 {
		return true
	}
	for _, okIP := range incIPs {
		if strings.EqualFold(okIP, ip) {
			return true
		}
	}
	for _, okGrp := range incGrps {
		if deviceMatchesGroupToken(ip, dev, hasMeta, okGrp) {
			return true
		}
	}
	return false
}

func (e *Engine) ruleMatchesExporter(rule model.AlertRule, exporterIP string) bool {
	e.mu.RLock()
	meta := e.exporterMeta
	e.mu.RUnlock()
	return RuleMatchesExporter(rule, exporterIP, meta)
}

func (e *Engine) refreshExporterMeta(ctx context.Context) {
	if e.repo == nil {
		return
	}
	devs, err := e.repo.GetExporterDevices(ctx)
	if err != nil {
		return
	}
	m := make(map[string]model.ExporterDevice, len(devs))
	for _, d := range devs {
		ip := strings.TrimSpace(d.ExporterIP)
		if ip != "" {
			m[ip] = d
		}
	}
	e.mu.Lock()
	e.exporterMeta = m
	e.mu.Unlock()
}

func (e *Engine) getResolver() *repository.IPResolver {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.resolver
}

func (e *Engine) Start() {
	e.ReloadFromDB(context.Background())

	e.mu.RLock()
	log.Printf("[*] NBA Alert Engine started (Rules: %d, Active/History: %d, NotifyEnabled: %v, PortScanThreshold: %d, SilenceMinutes: %d)",
		len(e.rules), len(e.eventsByKey), e.notifyCfg.Enabled, e.portScanThreshold, e.silenceMinutes)
	e.mu.RUnlock()

	go e.runEvaluationLoop()
}

func (e *Engine) Stop() {
	e.running = false
}

// ReloadFromDB loads rules, notification settings, and persisted events from ClickHouse
func (e *Engine) ReloadFromDB(ctx context.Context) {
	if e.repo == nil {
		return
	}
	qCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	sysCfg, _ := e.repo.GetSystemConfigs(qCtx)
	_ = e.repo.EnsureEmailCenterTables(qCtx)
	emailConds, _ := e.repo.GetEmailConditions(qCtx)
	emailGroups, _ := e.repo.GetEmailNotifyGroups(qCtx)
	emailTpls, _ := e.repo.GetEmailTemplates(qCtx)
	alertSilences, _ := e.repo.GetAlertSilences(qCtx)
	rules, rErr := e.repo.GetAlertRules(qCtx)
	events, eErr := e.repo.GetAlertEvents(qCtx, 200)
	e.refreshExporterMeta(qCtx)

	e.mu.Lock()
	defer e.mu.Unlock()
	e.emailConds = emailConds
	e.emailGroups = emailGroups
	e.emailTemplates = emailTpls
	e.alertSilences = alertSilences

	if v, err := strconv.ParseUint(sysCfg["port_scan_threshold"], 10, 64); err == nil && v > 0 {
		e.portScanThreshold = v
	}
	if v, err := strconv.Atoi(sysCfg["silence_minutes"]); err == nil && v > 0 {
		e.silenceMinutes = v
	}
	smtpPort, _ := strconv.Atoi(strings.TrimSpace(sysCfg["notify_smtp_port"]))
	if smtpPort <= 0 {
		smtpPort = 587
	}
	smtpTLS := strings.TrimSpace(sysCfg["notify_smtp_tls"])
	if smtpTLS == "" {
		smtpTLS = "starttls"
	}
	publicBaseURL := strings.TrimRight(strings.TrimSpace(sysCfg["public_base_url"]), "/")
	if publicBaseURL == "" {
		publicBaseURL = strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")), "/")
	}
	e.notifyCfg = model.NotifySettings{
		Enabled:         sysCfg["notify_enabled"] == "true",
		Channel:         sysCfg["notify_channel"],
		WebhookURL:      sysCfg["notify_webhook_url"],
		WebhookSecret:   sysCfg["notify_webhook_secret"],
		NotifyOnResolve: sysCfg["notify_on_resolve"] != "false",
		PublicBaseURL:   publicBaseURL,
		EmailEnabled:    sysCfg["notify_email_enabled"] == "true",
		SMTPHost:        sysCfg["notify_smtp_host"],
		SMTPPort:        smtpPort,
		SMTPUser:        sysCfg["notify_smtp_user"],
		SMTPPassword:    sysCfg["notify_smtp_password"],
		SMTPTLS:         smtpTLS,
		SMTPFrom:        sysCfg["notify_smtp_from"],
		EmailTo:         sysCfg["notify_email_to"],
	}
	if rErr == nil {
		e.rules = rules
		for _, r := range rules {
			if r.RuleType == "PORT_SCAN_ATTACK" && r.WarningThreshold > 0 {
				e.portScanThreshold = uint64(r.WarningThreshold)
			}
			if r.RuleType == "DEVICE_SILENCE" && r.WarningThreshold > 0 {
				e.silenceMinutes = int(r.WarningThreshold)
			}
		}
	}
	if eErr == nil {
		for i := range events {
			ev := events[i]
			key := ev.DedupKey
			if ev.Status == "RESOLVED" || key == "" {
				key = "RESOLVED:" + ev.ID
			}
			cp := ev
			e.eventsByKey[key] = &cp
		}
	}
}

func (e *Engine) GetConfig() (uint64, int) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.portScanThreshold, e.silenceMinutes
}

func (e *Engine) SetConfig(portScan uint64, silenceMin int) {
	e.mu.Lock()
	if portScan > 0 {
		e.portScanThreshold = portScan
	}
	if silenceMin > 0 {
		e.silenceMinutes = silenceMin
	}
	for i := range e.rules {
		if e.rules[i].RuleType == "PORT_SCAN_ATTACK" && portScan > 0 {
			e.rules[i].WarningThreshold = float64(portScan)
			e.rules[i].CriticalThreshold = math.Max(float64(portScan)*2.5, float64(portScan)+50)
		}
		if e.rules[i].RuleType == "DEVICE_SILENCE" && silenceMin > 0 {
			e.rules[i].WarningThreshold = float64(silenceMin)
			e.rules[i].CriticalThreshold = float64(silenceMin * 3)
		}
	}
	e.mu.Unlock()

	// Sync back to built-in rules & system_configs in DB
	if e.repo != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cfgMap := map[string]string{}
		if portScan > 0 {
			cfgMap["port_scan_threshold"] = strconv.FormatUint(portScan, 10)
		}
		if silenceMin > 0 {
			cfgMap["silence_minutes"] = strconv.Itoa(silenceMin)
		}
		if len(cfgMap) > 0 {
			_ = e.repo.SaveSystemConfigs(ctx, cfgMap)
		}
		e.mu.RLock()
		for _, r := range e.rules {
			if r.ID == "builtin-port-scan" || r.ID == "builtin-device-silence" {
				_ = e.repo.SaveAlertRule(ctx, r)
			}
		}
		e.mu.RUnlock()
	}
}

func (e *Engine) GetNotifySettings() model.NotifySettings {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.notifyCfg
}

func (e *Engine) SetNotifySettings(cfg model.NotifySettings) {
	e.mu.Lock()
	e.notifyCfg = cfg
	e.mu.Unlock()
}

func (e *Engine) ReloadRules(ctx context.Context) error {
	if e.repo == nil {
		return nil
	}
	rules, err := e.repo.GetAlertRules(ctx)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.rules = rules
	for _, r := range rules {
		if r.RuleType == "PORT_SCAN_ATTACK" && r.WarningThreshold > 0 {
			e.portScanThreshold = uint64(r.WarningThreshold)
		}
		if r.RuleType == "DEVICE_SILENCE" && r.WarningThreshold > 0 {
			e.silenceMinutes = int(r.WarningThreshold)
		}
	}
	e.mu.Unlock()
	return nil
}

// GetRules returns current alert rules loaded in engine
func (e *Engine) GetRules() []model.AlertRule {
	e.mu.RLock()
	defer e.mu.RUnlock()
	res := make([]model.AlertRule, len(e.rules))
	copy(res, e.rules)
	return res
}

// GetAlerts returns active & recent alert events sorted with OPEN/ACKED first
func (e *Engine) GetAlerts() []model.AlertEvent {
	e.mu.RLock()
	defer e.mu.RUnlock()
	res := make([]model.AlertEvent, 0, len(e.eventsByKey))
	for _, ev := range e.eventsByKey {
		res = append(res, *ev)
	}
	sortAlertEvents(res)
	if len(res) > 200 {
		res = res[:200]
	}
	return res
}

// GetAlertSummary computes alert dashboard counts + sorted event list
func (e *Engine) GetAlertSummary(statusFilter string) model.AlertSummaryResponse {
	all := e.GetAlerts()
	resp := model.AlertSummaryResponse{
		Events: make([]model.AlertEvent, 0, len(all)),
	}
	for _, ev := range all {
		switch ev.Status {
		case "OPEN":
			resp.TotalActive++
			switch ev.Severity {
			case SeverityCritical:
				resp.CriticalCount++
			case SeverityHigh:
				resp.HighCount++
			default:
				resp.MediumCount++
			}
		case "ACKED":
			resp.TotalActive++
			resp.AckedCount++
		case "RESOLVED":
			resp.ResolvedCount++
		}
		if statusFilter == "" || statusFilter == "ALL" || ev.Status == statusFilter {
			resp.Events = append(resp.Events, ev)
		}
	}
	return resp
}

// UpdateAlertStatus transitions an alert between OPEN, ACKED, and RESOLVED
func (e *Engine) UpdateAlertStatus(ctx context.Context, alertID, newStatus, username, note string) (*model.AlertEvent, error) {
	if newStatus != "OPEN" && newStatus != "ACKED" && newStatus != "RESOLVED" {
		return nil, fmt.Errorf("无效告警状态: %s", newStatus)
	}

	e.mu.Lock()
	var target *model.AlertEvent
	var targetKey string
	for k, ev := range e.eventsByKey {
		if ev.ID == alertID {
			target = ev
			targetKey = k
			break
		}
	}
	if target == nil {
		e.mu.Unlock()
		return nil, fmt.Errorf("未找到指定告警事件: %s", alertID)
	}

	nowStr := time.Now().Format("2006-01-02 15:04:05")
	target.Status = newStatus
	if newStatus == "ACKED" {
		target.AckedBy = username
		target.AckNote = note
		target.AckedAt = nowStr
	} else if newStatus == "RESOLVED" {
		target.ResolvedAt = nowStr
		if note != "" {
			target.AckNote = note
		}
		e.streakCounters[target.DedupKey] = 0
		if targetKey == target.DedupKey {
			delete(e.eventsByKey, targetKey)
			e.eventsByKey["RESOLVED:"+target.ID] = target
		}
	} else if newStatus == "OPEN" {
		target.ResolvedAt = ""
	}
	copied := *target
	e.mu.Unlock()

	e.persistEventSnapshot(ctx, copied)
	return &copied, nil
}

func sortAlertEvents(list []model.AlertEvent) {
	statusRank := func(s string) int {
		switch s {
		case "OPEN":
			return 0
		case "ACKED":
			return 1
		default:
			return 2
		}
	}
	sevRank := func(s string) int {
		switch s {
		case SeverityCritical:
			return 0
		case SeverityHigh:
			return 1
		case SeverityMedium:
			return 2
		default:
			return 3
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if statusRank(list[i].Status) != statusRank(list[j].Status) {
			return statusRank(list[i].Status) < statusRank(list[j].Status)
		}
		if list[i].LastSeen != list[j].LastSeen {
			return list[i].LastSeen > list[j].LastSeen
		}
		return sevRank(list[i].Severity) < sevRank(list[j].Severity)
	})
}

func (e *Engine) runEvaluationLoop() {
	// Initial delay lets DB/syncers warm up cleanly
	time.Sleep(4 * time.Second)
	e.EvaluateOnce()

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for e.running {
		<-ticker.C
		if !e.running {
			break
		}
		e.EvaluateOnce()
	}
}

// EvaluateOnce executes all enabled alert policies in a single cycle
func (e *Engine) EvaluateOnce() {
	if e.repo == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	rules := e.GetRules()
	if len(rules) == 0 {
		return
	}
	e.refreshExporterMeta(ctx)

	var needIfaceTraffic, needBaseline, needPortScan, needSilence bool
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		switch r.RuleType {
		case "BANDWIDTH_UTILIZATION":
			needIfaceTraffic = true
		case "TRAFFIC_SPIKE":
			needIfaceTraffic = true
			needBaseline = true
		case "PORT_SCAN_ATTACK":
			needPortScan = true
		case "DEVICE_SILENCE":
			needSilence = true
		}
	}

	var ifaceSamples []repository.InterfaceTrafficSample
	if needIfaceTraffic {
		ifaceSamples, _ = e.repo.QueryRecentInterfaceTraffic(ctx, 180)
	}

	var baselineMap map[string]float64
	if needBaseline {
		baselineMap = e.getOrRefreshBaseline(ctx)
	}

	var extraCIDRs []string
	resolver := e.getResolver()
	if resolver != nil {
		extraCIDRs = resolver.GetSubnetCIDRs()
	}

	activeKeys := make(map[string]bool)

	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		switch rule.RuleType {
		case "BANDWIDTH_UTILIZATION":
			e.evalBandwidthRule(ctx, rule, ifaceSamples, extraCIDRs, activeKeys)
		case "TRAFFIC_SPIKE":
			e.evalSpikeRule(ctx, rule, ifaceSamples, baselineMap, extraCIDRs, activeKeys)
		case "PORT_SCAN_ATTACK":
			if needPortScan {
				e.evalPortScanRule(ctx, rule, activeKeys)
			}
		case "HOST_SWEEP_SCAN":
			e.evalHostSweepRule(ctx, rule, activeKeys)
		case "EXPOSURE_HIGH_RISK":
			e.evalExposureRule(ctx, rule, extraCIDRs, activeKeys)
		case "EXFILTRATION_UPLOAD":
			e.evalExfiltrationRule(ctx, rule, extraCIDRs, activeKeys)
		case "FLOOD_OR_TUNNEL":
			e.evalFloodTunnelRule(ctx, rule, extraCIDRs, activeKeys)
		case "SYSTEM_DISK_USAGE":
			e.evalSystemDiskRule(ctx, rule, activeKeys)
		case "DEVICE_SILENCE":
			if needSilence {
				e.evalSilenceRule(ctx, rule, activeKeys)
			}
		}
	}

	// Auto-resolve any active rule events whose condition has cleared
	e.resolveClearedEvents(ctx, activeKeys)
}

func (e *Engine) getOrRefreshBaseline(ctx context.Context) map[string]float64 {
	e.baselineMu.RLock()
	if time.Since(e.baselineAt) < 5*time.Minute && len(e.baselineCache) > 0 {
		cp := e.baselineCache
		e.baselineMu.RUnlock()
		return cp
	}
	e.baselineMu.RUnlock()

	fresh, err := e.repo.QueryBaselineInterfaceTraffic(ctx)
	if err == nil && fresh != nil {
		e.baselineMu.Lock()
		e.baselineCache = fresh
		e.baselineAt = time.Now()
		e.baselineMu.Unlock()
		return fresh
	}
	e.baselineMu.RLock()
	defer e.baselineMu.RUnlock()
	return e.baselineCache
}

func (e *Engine) evalBandwidthRule(
	ctx context.Context,
	rule model.AlertRule,
	samples []repository.InterfaceTrafficSample,
	extraCIDRs []string,
	activeKeys map[string]bool,
) {
	for _, s := range samples {
		if !e.ruleMatchesExporter(rule, s.ExporterIP) {
			continue
		}
		if rule.IfIndex > 0 && rule.IfIndex != s.IfIndex {
			continue
		}

		rateBps, dirLabel := selectDirectionRate(rule.Direction, s)
		rateMbps := rateBps / 1e6
		if rule.MinBaselineMbps > 0 && rateMbps < rule.MinBaselineMbps {
			continue
		}

		var metricVal float64
		var unit string
		if rule.MetricUnit == "mbps" {
			metricVal = math.Round(rateMbps*100) / 100.0
			unit = "Mbps"
		} else {
			if s.SpeedMbps == 0 {
				continue
			}
			metricVal = math.Round((rateMbps/float64(s.SpeedMbps))*10000) / 100.0
			unit = "%"
		}

		severity, thresh, hit := evaluateThresholds(metricVal, rule.WarningThreshold, rule.CriticalThreshold, SeverityHigh)
		if !hit {
			continue
		}

		dedupKey := fmt.Sprintf("%s|%s|%d|%s", rule.ID, s.ExporterIP, s.IfIndex, rule.Direction)
		activeKeys[dedupKey] = true
		if !e.bumpAndCheckStreak(dedupKey, rule.DurationChecks) {
			continue
		}

		topIPs, _ := e.repo.QueryTopInternalIPsForInterface(ctx, s.ExporterIP, s.IfIndex, rule.Direction, 180, 5, e.getResolver(), extraCIDRs)

		culpritDesc := "暂无匹配内网终端流"
		if len(topIPs) > 0 {
			top := topIPs[0]
			hostLabel := top.IP
			if top.Hostname != "" {
				hostLabel = fmt.Sprintf("%s (%s)", top.Hostname, top.IP)
			}
			culpritDesc = fmt.Sprintf("最大占用内网 IP: %s 速率 %s (占 %.1f%%)", hostLabel, top.FormattedRate, top.SharePct)
		}

		title := fmt.Sprintf("线路高负载告警: %s [%s] %s达 %.1f%s", s.DeviceName, s.DisplayName, dirLabel, metricVal, unit)
		desc := fmt.Sprintf("实时带宽 %.2f Mbps (接口速率 %d Mbps, 阈值 %.1f%s)；%s",
			rateMbps, s.SpeedMbps, thresh, unit, culpritDesc)

		e.recordOrUpdateAlert(ctx, rule, model.AlertEvent{
			DedupKey:       dedupKey,
			RuleID:         rule.ID,
			RuleName:       rule.Name,
			Type:           rule.RuleType,
			Severity:       severity,
			ExporterIP:     s.ExporterIP,
			DeviceName:     s.DeviceName,
			IfIndex:        s.IfIndex,
			IfName:         s.DisplayName,
			Source:         fmt.Sprintf("%s (%s)", s.DeviceName, s.DisplayName),
			Title:          title,
			Description:    desc,
			MetricValue:    metricVal,
			ThresholdValue: thresh,
			Unit:           unit,
			TopInternalIPs: topIPs,
			Metrics: map[string]interface{}{
				"rx_mbps":    math.Round((s.RxBps/1e6)*100) / 100.0,
				"tx_mbps":    math.Round((s.TxBps/1e6)*100) / 100.0,
				"speed_mbps": s.SpeedMbps,
				"direction":  dirLabel,
			},
		})
	}
}

func (e *Engine) evalSpikeRule(
	ctx context.Context,
	rule model.AlertRule,
	samples []repository.InterfaceTrafficSample,
	baselineMap map[string]float64,
	extraCIDRs []string,
	activeKeys map[string]bool,
) {
	for _, s := range samples {
		if !e.ruleMatchesExporter(rule, s.ExporterIP) {
			continue
		}
		if rule.IfIndex > 0 && rule.IfIndex != s.IfIndex {
			continue
		}
		baseBps, ok := baselineMap[fmt.Sprintf("%s|%d", s.ExporterIP, s.IfIndex)]
		if !ok || baseBps < 1e5 {
			continue // Ignore sub-100Kbps quiet baselines
		}

		curMbps := s.TotalBps / 1e6
		if rule.MinBaselineMbps > 0 && curMbps < rule.MinBaselineMbps {
			continue
		}

		ratio := math.Round((s.TotalBps/baseBps)*100) / 100.0
		severity, thresh, hit := evaluateThresholds(ratio, rule.WarningThreshold, rule.CriticalThreshold, SeverityMedium)
		if !hit {
			continue
		}

		dedupKey := fmt.Sprintf("%s|%s|%d", rule.ID, s.ExporterIP, s.IfIndex)
		activeKeys[dedupKey] = true
		if !e.bumpAndCheckStreak(dedupKey, rule.DurationChecks) {
			continue
		}

		topIPs, _ := e.repo.QueryTopInternalIPsForInterface(ctx, s.ExporterIP, s.IfIndex, "all", 180, 5, e.getResolver(), extraCIDRs)
		culpritDesc := ""
		if len(topIPs) > 0 {
			top := topIPs[0]
			culpritDesc = fmt.Sprintf("；主要内网发起/接收 IP: %s (%s, 占 %.1f%%)", top.IP, top.FormattedRate, top.SharePct)
		}

		title := fmt.Sprintf("突发流量异常: %s [%s] 较 24h 基线暴涨 %.1f 倍", s.DeviceName, s.DisplayName, ratio)
		desc := fmt.Sprintf("当前总带宽 %.2f Mbps，24h 历史基线仅 %.2f Mbps (超 %.1f 倍阈值)%s",
			curMbps, baseBps/1e6, thresh, culpritDesc)

		e.recordOrUpdateAlert(ctx, rule, model.AlertEvent{
			DedupKey:       dedupKey,
			RuleID:         rule.ID,
			RuleName:       rule.Name,
			Type:           rule.RuleType,
			Severity:       severity,
			ExporterIP:     s.ExporterIP,
			DeviceName:     s.DeviceName,
			IfIndex:        s.IfIndex,
			IfName:         s.DisplayName,
			Source:         fmt.Sprintf("%s (%s)", s.DeviceName, s.DisplayName),
			Title:          title,
			Description:    desc,
			MetricValue:    ratio,
			ThresholdValue: thresh,
			Unit:           "x",
			TopInternalIPs: topIPs,
			Metrics: map[string]interface{}{
				"current_mbps":  math.Round(curMbps*100) / 100.0,
				"baseline_mbps": math.Round((baseBps/1e6)*100) / 100.0,
				"spike_ratio":   ratio,
			},
		})
	}
}

func isPrivateIPFallback(raw string) bool {
	ip := net.ParseIP(strings.TrimSpace(raw))
	if ip == nil {
		return false
	}
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
}

func formatScanTargetSummary(targets []model.PortScanTarget, maxTargets int) string {
	if len(targets) == 0 {
		return ""
	}
	if maxTargets <= 0 || maxTargets > len(targets) {
		maxTargets = len(targets)
	}
	parts := make([]string, 0, maxTargets)
	for i := 0; i < maxTargets; i++ {
		t := targets[i]
		label := t.TargetIP
		if t.TargetHostname != "" {
			label = fmt.Sprintf("%s (%s)", t.TargetHostname, t.TargetIP)
		}
		if len(t.SamplePorts) > 0 {
			show := t.SamplePorts
			suffix := ""
			if uint64(len(show)) > 8 {
				show = show[:8]
			}
			if t.ScannedPorts > uint64(len(show)) {
				suffix = fmt.Sprintf(" 等共 %d 端口", t.ScannedPorts)
			}
			parts = append(parts, fmt.Sprintf("%s [%s%s]", label, strings.Join(show, ", "), suffix))
		} else {
			parts = append(parts, fmt.Sprintf("%s (%d 端口)", label, t.ScannedPorts))
		}
	}
	return strings.Join(parts, "；")
}

func buildPortScanAlertEvent(rule model.AlertRule, h model.PortScanSourceHit, dedupKey, severity string, thresh float64, res *repository.IPResolver) model.AlertEvent {
	isInternalSrc := isPrivateIPFallback(h.SrcIP)
	hostname := ""
	if res != nil {
		isInternalSrc = res.IsInternalIP(h.SrcIP)
		_, hostname, _ = res.Resolve(h.SrcIP)
	}
	hostTag := h.SrcIP
	if hostname != "" {
		hostTag = fmt.Sprintf("%s (%s)", hostname, h.SrcIP)
	}

	targets := make([]model.PortScanTarget, len(h.Targets))
	copy(targets, h.Targets)
	for i := range targets {
		t := &targets[i]
		t.TargetIsInternal = isPrivateIPFallback(t.TargetIP)
		if res != nil {
			t.TargetIsInternal = res.IsInternalIP(t.TargetIP)
			_, hn, _, sub, _ := res.ResolveDetail(t.TargetIP)
			t.TargetHostname = hn
			t.TargetSubnet = sub
		}
	}

	scanScope := "external"
	scopeTitle := "外部扫描告警"
	descLead := fmt.Sprintf("外部攻击源 %s 在最近 2 分钟内发起 %d 条流探测，命中 %d 个目标地址（单目标最高 %d 端口）", hostTag, h.FlowCount, h.TargetCount, h.ScannedPorts)
	var topItems []model.TopInternalIPItem

	if isInternalSrc {
		scanScope = "internal"
		scopeTitle = "内部扫描告警"
		descLead = fmt.Sprintf("内网源主机 %s 在最近 2 分钟内发起 %d 条流探测，命中 %d 个目标地址（单目标最高 %d 端口），请核查是否失陷或未加白扫描器", hostTag, h.FlowCount, h.TargetCount, h.ScannedPorts)
		topItems = append(topItems, model.TopInternalIPItem{
			IP:            h.SrcIP,
			Hostname:      hostname,
			TxBytes:       h.TotalBytes,
			TotalBytes:    h.TotalBytes,
			FormattedRate: fmt.Sprintf("源 %d ports/2m", h.ScannedPorts),
			SharePct:      100,
		})
	} else {
		// External scan: populate TopInternalIPs with victim internal targets instead of the public attacker IP
		for _, t := range targets {
			if !t.TargetIsInternal || len(topItems) >= 5 {
				continue
			}
			portsPreview := strings.Join(t.SamplePorts, ",")
			if len(t.SamplePorts) > 6 {
				portsPreview = strings.Join(t.SamplePorts[:6], ",") + "..."
			}
			topItems = append(topItems, model.TopInternalIPItem{
				IP:              t.TargetIP,
				Hostname:        t.TargetHostname,
				SubnetName:      t.TargetSubnet,
				RxBytes:         t.TotalBytes,
				TotalBytes:      t.TotalBytes,
				FormattedRate:   fmt.Sprintf("被扫 %d ports", t.ScannedPorts),
				TopPeersSummary: portsPreview,
			})
		}
	}

	desc := descLead
	if tgtSummary := formatScanTargetSummary(targets, 3); tgtSummary != "" {
		desc += "；主要目标及端口: " + tgtSummary
	}

	return model.AlertEvent{
		DedupKey:       dedupKey,
		RuleID:         rule.ID,
		RuleName:       rule.Name,
		Type:           rule.RuleType,
		Severity:       severity,
		ExporterIP:     h.ExporterIP,
		Source:         h.SrcIP,
		Title:          fmt.Sprintf("%s: %s 探测 %d 个目标 / 最高 %d 端口", scopeTitle, hostTag, h.TargetCount, h.ScannedPorts),
		Description:    desc,
		MetricValue:    float64(h.ScannedPorts),
		ThresholdValue: thresh,
		Unit:           "端口",
		TopInternalIPs: topItems,
		Metrics: map[string]interface{}{
			"scan_scope":           scanScope,
			"attacker_ip":          h.SrcIP,
			"attacker_is_internal": isInternalSrc,
			"scanned_ports":        h.ScannedPorts,
			"target_count":         h.TargetCount,
			"total_packets":        h.FlowCount,
			"total_bytes":          h.TotalBytes,
			"scan_targets":         targets,
		},
	}
}

func (e *Engine) evalPortScanRule(ctx context.Context, rule model.AlertRule, activeKeys map[string]bool) {
	minPorts := uint64(math.Max(rule.WarningThreshold, 10))
	hits, err := e.repo.QueryPortScanSources(ctx, minPorts, rule.IgnoreCIDRs)
	if err != nil {
		return
	}
	res := e.getResolver()
	for _, h := range hits {
		if !e.ruleMatchesExporter(rule, h.ExporterIP) {
			continue
		}
		severity, thresh, _ := evaluateThresholds(float64(h.ScannedPorts), rule.WarningThreshold, rule.CriticalThreshold, SeverityHigh)

		dedupKey := fmt.Sprintf("%s|%s", rule.ID, h.SrcIP)
		activeKeys[dedupKey] = true
		if !e.bumpAndCheckStreak(dedupKey, rule.DurationChecks) {
			continue
		}

		e.recordOrUpdateAlert(ctx, rule, buildPortScanAlertEvent(rule, h, dedupKey, severity, thresh, res))
	}
}

func (e *Engine) evalSilenceRule(ctx context.Context, rule model.AlertRule, activeKeys map[string]bool) {
	samples, err := e.repo.QueryExporterLastSeen(ctx)
	if err != nil {
		return
	}
	for _, s := range samples {
		if !e.ruleMatchesExporter(rule, s.ExporterIP) {
			continue
		}
		if !s.HasFlows {
			continue
		}
		silenceMin := math.Round(time.Since(s.LastSeen).Minutes()*10) / 10.0
		severity, thresh, hit := evaluateThresholds(silenceMin, rule.WarningThreshold, rule.CriticalThreshold, SeverityHigh)
		if !hit {
			continue
		}

		dedupKey := fmt.Sprintf("%s|%s", rule.ID, s.ExporterIP)
		activeKeys[dedupKey] = true
		if !e.bumpAndCheckStreak(dedupKey, rule.DurationChecks) {
			continue
		}

		devLabel := s.DeviceName
		if devLabel == "" {
			devLabel = s.ExporterIP
		}

		e.recordOrUpdateAlert(ctx, rule, model.AlertEvent{
			DedupKey:       dedupKey,
			RuleID:         rule.ID,
			RuleName:       rule.Name,
			Type:           rule.RuleType,
			Severity:       severity,
			ExporterIP:     s.ExporterIP,
			DeviceName:     devLabel,
			Source:         s.ExporterIP,
			Title:          fmt.Sprintf("设备流采集断流告警: %s 已断流 %.1f 分钟", devLabel, silenceMin),
			Description:    fmt.Sprintf("导出器 %s (%s) 最近一条 NetFlow/sFlow 停留在 %s，已超过阈值 %.0f 分钟未收到流报文", devLabel, s.ExporterIP, s.LastSeen.Format("15:04:05"), thresh),
			MetricValue:    silenceMin,
			ThresholdValue: thresh,
			Unit:           "分钟",
			Metrics: map[string]interface{}{
				"exporter_ip":     s.ExporterIP,
				"last_seen":       s.LastSeen.Format("2006-01-02 15:04:05"),
				"silence_minutes": silenceMin,
			},
		})
	}
}

func selectDirectionRate(direction string, s repository.InterfaceTrafficSample) (float64, string) {
	switch direction {
	case "inbound":
		return s.RxBps, "入向 (Rx)"
	case "outbound":
		return s.TxBps, "出向 (Tx)"
	case "total":
		return s.TotalBps, "双向合计"
	default:
		if s.RxBps >= s.TxBps {
			return s.RxBps, "入向 (Rx)"
		}
		return s.TxBps, "出向 (Tx)"
	}
}

func evaluateThresholds(val, warnThresh, critThresh float64, defaultWarnSev string) (severity string, matchedThresh float64, hit bool) {
	if critThresh > 0 && val >= critThresh {
		return SeverityCritical, critThresh, true
	}
	if warnThresh > 0 && val >= warnThresh {
		return defaultWarnSev, warnThresh, true
	}
	return "", 0, false
}

func (e *Engine) bumpAndCheckStreak(dedupKey string, required uint8) bool {
	if required <= 1 {
		return true
	}
	e.mu.Lock()
	e.streakCounters[dedupKey]++
	count := e.streakCounters[dedupKey]
	e.mu.Unlock()
	return count >= int(required)
}

func (e *Engine) recordOrUpdateAlert(ctx context.Context, rule model.AlertRule, incoming model.AlertEvent) {
	now := time.Now()
	nowStr := now.Format("2006-01-02 15:04:05")

	e.mu.Lock()
	existing, exists := e.eventsByKey[incoming.DedupKey]
	var shouldNotify bool
	var snapshot model.AlertEvent

	if exists && existing.Status != "RESOLVED" {
		// Merge update onto active OPEN/ACKED alert to avoid alert fatigue spam
		existing.Severity = incoming.Severity
		existing.Title = incoming.Title
		existing.Description = incoming.Description
		existing.MetricValue = incoming.MetricValue
		existing.ThresholdValue = incoming.ThresholdValue
		existing.TopInternalIPs = incoming.TopInternalIPs
		existing.Metrics = incoming.Metrics
		existing.LastSeen = nowStr
		existing.Timestamp = now.Format(time.RFC3339)
		existing.HitCount++
		snapshot = *existing
	} else {
		incoming.ID = fmt.Sprintf("ALT-%d", now.UnixNano())
		incoming.Status = "OPEN"
		incoming.FirstSeen = nowStr
		incoming.LastSeen = nowStr
		incoming.Timestamp = now.Format(time.RFC3339)
		incoming.HitCount = 1
		e.eventsByKey[incoming.DedupKey] = &incoming
		snapshot = incoming
	}

	cooldown := time.Duration(rule.CooldownMinutes) * time.Minute
	if cooldown <= 0 {
		cooldown = 10 * time.Minute
	}
	lastSent := e.lastNotified[incoming.DedupKey]
	webhookReady := rule.NotifyEnabled && e.notifyCfg.Enabled && strings.TrimSpace(e.notifyCfg.WebhookURL) != ""
	emailEligible := false
	if strings.TrimSpace(e.notifyCfg.SMTPHost) != "" {
		emailEligible, _ = ShouldSendEmailForRule(&rule, e.emailConds, incoming, false)
	}
	if (webhookReady || emailEligible) && (lastSent.IsZero() || now.Sub(lastSent) >= cooldown) {
		shouldNotify = true
		e.lastNotified[incoming.DedupKey] = now
		e.eventsByKey[incoming.DedupKey].Notified = true
		snapshot.Notified = true
	}
	e.mu.Unlock()

	if !exists || (exists && existing.HitCount == 1) {
		log.Printf("[ALERT][%s][%s] %s - %s", snapshot.Severity, snapshot.Type, snapshot.Title, snapshot.Description)
	}

	e.persistEventSnapshot(ctx, snapshot)

	if shouldNotify {
		e.dispatchAlertChannels(snapshot, false)
	}
}

func (e *Engine) resolveClearedEvents(ctx context.Context, activeKeys map[string]bool) {
	now := time.Now()
	nowStr := now.Format("2006-01-02 15:04:05")
	var resolved []model.AlertEvent
	var notifyCfg model.NotifySettings

	e.mu.Lock()
	for k, ev := range e.eventsByKey {
		if ev.Status == "RESOLVED" {
			continue
		}
		if !activeKeys[k] {
			// Check lastSeen grace period (45s) before closing to survive transient query misses
			lastT, err := time.ParseInLocation("2006-01-02 15:04:05", ev.LastSeen, time.Local)
			if err == nil && now.Sub(lastT) < 45*time.Second {
				continue
			}
			ev.Status = "RESOLVED"
			ev.ResolvedAt = nowStr
			ev.LastSeen = nowStr
			e.streakCounters[k] = 0
			resolved = append(resolved, *ev)
			delete(e.eventsByKey, k)
			e.eventsByKey["RESOLVED:"+ev.ID] = ev
		}
	}
	notifyCfg = e.notifyCfg
	e.mu.Unlock()

	for _, ev := range resolved {
		log.Printf("[ALERT][RESOLVED] %s (%s)", ev.Title, ev.ID)
		e.persistEventSnapshot(ctx, ev)
		e.dispatchAlertChannels(ev, true)
	}
	_ = notifyCfg
}

// ResolveIgnoredAlerts immediately resolves OPEN/ACKED alerts matching a rule's allowlist CIDRs/IPs
// so whitelisting takes visual effect at once instead of waiting for the 45s auto-resolve grace window.
func (e *Engine) ResolveIgnoredAlerts(ctx context.Context, ruleID, ignoreCIDRs, username string) int {
	var nets []*net.IPNet
	for _, part := range strings.Split(ignoreCIDRs, ",") {
		raw := strings.TrimSpace(part)
		if raw == "" {
			continue
		}
		if !strings.Contains(raw, "/") {
			if ip := net.ParseIP(raw); ip != nil {
				if ip.To4() != nil {
					raw += "/32"
				} else {
					raw += "/128"
				}
			}
		}
		if _, ipNet, err := net.ParseCIDR(raw); err == nil {
			nets = append(nets, ipNet)
		}
	}
	if len(nets) == 0 {
		return 0
	}

	nowStr := time.Now().Format("2006-01-02 15:04:05")
	var resolved []model.AlertEvent

	e.mu.Lock()
	for k, ev := range e.eventsByKey {
		if ev.RuleID != ruleID || ev.Status == "RESOLVED" {
			continue
		}
		srcIP := net.ParseIP(strings.TrimSpace(ev.Source))
		if srcIP == nil {
			continue
		}
		matched := false
		for _, n := range nets {
			if n.Contains(srcIP) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		ev.Status = "RESOLVED"
		ev.ResolvedAt = nowStr
		ev.LastSeen = nowStr
		ev.AckedBy = username
		ev.AckNote = "已加入规则白名单，自动关闭"
		e.streakCounters[ev.DedupKey] = 0
		resolved = append(resolved, *ev)
		delete(e.eventsByKey, k)
		e.eventsByKey["RESOLVED:"+ev.ID] = ev
	}
	e.mu.Unlock()

	for _, ev := range resolved {
		e.persistEventSnapshot(ctx, ev)
	}
	return len(resolved)
}

func (e *Engine) persistEventSnapshot(ctx context.Context, ev model.AlertEvent) {
	if e.repo != nil {
		if err := e.repo.SaveAlertEvent(ctx, ev); err != nil {
			log.Printf("[WARN] Failed to persist alert event %s to ClickHouse: %v", ev.ID, err)
		}
	}

	if e.outputFile != "" {
		all := e.GetAlerts()
		data, err := json.MarshalIndent(all, "", "  ")
		if err == nil {
			_ = os.WriteFile(e.outputFile, data, 0644)
		}
	}
}
