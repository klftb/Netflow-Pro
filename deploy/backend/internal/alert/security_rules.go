package alert

import (
	"context"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"

	"flow-analytics-backend/internal/model"
	"flow-analytics-backend/internal/repository"
)

func resolveHostLabel(ip string, res *repository.IPResolver) (hostname, subnet, label string, isInternal bool) {
	isInternal = isPrivateIPFallback(ip)
	if res != nil {
		isInternal = res.IsInternalIP(ip)
		_, hostname, _, subnet, _ = res.ResolveDetail(ip)
	}
	label = ip
	if hostname != "" {
		label = fmt.Sprintf("%s (%s)", hostname, ip)
	}
	return hostname, subnet, label, isInternal
}

func formatBytesHuman(b uint64) string {
	const (
		KB = 1024.0
		MB = 1024.0 * KB
		GB = 1024.0 * MB
	)
	fb := float64(b)
	switch {
	case fb >= GB:
		return fmt.Sprintf("%.2f GB", fb/GB)
	case fb >= MB:
		return fmt.Sprintf("%.2f MB", fb/MB)
	case fb >= KB:
		return fmt.Sprintf("%.2f KB", fb/KB)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func buildHostSweepAlertEvent(rule model.AlertRule, h model.HostSweepHit, dedupKey, severity string, thresh float64, res *repository.IPResolver) model.AlertEvent {
	hostname, _, hostTag, isInternalSrc := resolveHostLabel(h.SrcIP, res)
	targets := make([]model.PortScanTarget, len(h.Targets))
	copy(targets, h.Targets)
	for i := range targets {
		t := &targets[i]
		hn, sub, _, isInt := resolveHostLabel(t.TargetIP, res)
		t.TargetIsInternal = isInt
		t.TargetHostname = hn
		t.TargetSubnet = sub
	}

	portLabel := fmt.Sprintf("TCP/%d", h.DstPort)
	scanScope := "external"
	scopeTitle := "外部水平扫描告警"
	descLead := fmt.Sprintf("外部源 %s 在最近 15 分钟内对 %d 台目标主机持续探测高危端口 %s（共 %d 条流）", hostTag, h.TargetCount, portLabel, h.FlowCount)
	var topItems []model.TopInternalIPItem
	if isInternalSrc {
		scanScope = "internal"
		scopeTitle = "内部水平扫描告警"
		descLead = fmt.Sprintf("内网主机 %s 在最近 15 分钟内对 %d 台目标主机横向访问高危端口 %s（共 %d 条流），请核查是否蠕虫/勒索扩散或运维扫描器", hostTag, h.TargetCount, portLabel, h.FlowCount)
		topItems = append(topItems, model.TopInternalIPItem{
			IP:            h.SrcIP,
			Hostname:      hostname,
			TxBytes:       h.TotalBytes,
			TotalBytes:    h.TotalBytes,
			FormattedRate: fmt.Sprintf("%d hosts / %s", h.TargetCount, portLabel),
			SharePct:      100,
		})
	} else {
		for _, t := range targets {
			if !t.TargetIsInternal || len(topItems) >= 5 {
				continue
			}
			topItems = append(topItems, model.TopInternalIPItem{
				IP:            t.TargetIP,
				Hostname:      t.TargetHostname,
				SubnetName:    t.TargetSubnet,
				FormattedRate: portLabel,
			})
		}
	}

	if len(h.TargetSubnets) > 0 {
		var parts []string
		for i, s := range h.TargetSubnets {
			if i >= 5 {
				break
			}
			parts = append(parts, fmt.Sprintf("%s (%d 台)", s.Subnet, s.HostCount))
		}
		descLead += "；涉及网段: " + strings.Join(parts, ", ")
		if len(h.TargetSubnets) > 5 {
			descLead += fmt.Sprintf(" 等共 %d 个 /24 网段", len(h.TargetSubnets))
		}
	}

	return model.AlertEvent{
		DedupKey:       dedupKey,
		RuleID:         rule.ID,
		RuleName:       rule.Name,
		Type:           rule.RuleType,
		Severity:       severity,
		ExporterIP:     h.ExporterIP,
		Source:         h.SrcIP,
		Title:          fmt.Sprintf("%s: %s 横向探测 %d 台主机 (%s)", scopeTitle, hostTag, h.TargetCount, portLabel),
		Description:    descLead,
		MetricValue:    float64(h.TargetCount),
		ThresholdValue: thresh,
		Unit:           "主机",
		TopInternalIPs: topItems,
		Metrics: map[string]interface{}{
			"scan_scope":           scanScope,
			"attacker_ip":          h.SrcIP,
			"attacker_is_internal": isInternalSrc,
			"proto":                "tcp",
			"dst_port":             h.DstPort,
			"port_label":           portLabel,
			"target_count":         h.TargetCount,
			"flow_count":           h.FlowCount,
			"total_bytes":          h.TotalBytes,
			"scan_targets":         targets,
			"target_subnets":       h.TargetSubnets,
		},
	}
}

func (e *Engine) evalHostSweepRule(ctx context.Context, rule model.AlertRule, activeKeys map[string]bool) {
	minTargets := uint64(math.Max(rule.WarningThreshold, 5))
	hits, err := e.repo.QueryHostSweepSources(ctx, minTargets, rule.IgnoreCIDRs)
	if err != nil {
		return
	}
	res := e.getResolver()
	for _, h := range hits {
		if !e.ruleMatchesExporter(rule, h.ExporterIP) {
			continue
		}
		severity, thresh, _ := evaluateThresholds(float64(h.TargetCount), rule.WarningThreshold, rule.CriticalThreshold, SeverityHigh)
		dedupKey := fmt.Sprintf("%s|%s|%d", rule.ID, h.SrcIP, h.DstPort)
		activeKeys[dedupKey] = true
		if !e.bumpAndCheckStreak(dedupKey, rule.DurationChecks) {
			continue
		}
		e.recordOrUpdateAlert(ctx, rule, buildHostSweepAlertEvent(rule, h, dedupKey, severity, thresh, res))
	}
}

func buildExposureAlertEvent(rule model.AlertRule, h model.ExposureHit, dedupKey, severity string, thresh float64, res *repository.IPResolver) model.AlertEvent {
	hostname, subnet, hostTag, _ := resolveHostLabel(h.DstIP, res)
	portLabel := fmt.Sprintf("TCP/%d", h.DstPort)
	srcPreview := strings.Join(h.SampleSrcIPs, ", ")
	if srcPreview == "" {
		srcPreview = "--"
	}
	return model.AlertEvent{
		DedupKey:       dedupKey,
		RuleID:         rule.ID,
		RuleName:       rule.Name,
		Type:           rule.RuleType,
		Severity:       severity,
		ExporterIP:     h.ExporterIP,
		Source:         h.DstIP,
		Title:          fmt.Sprintf("违规公网暴露告警: %s 端口 %s 遭 %d 个公网 IP 双向建连", hostTag, portLabel, h.ExternalSrcCount),
		Description:    fmt.Sprintf("内网地址 %s 的高危端口 %s 在最近 5 分钟内收到 %d 个公网源 IP 的成功双向连接（回包 %d pkts，入向 %s），请核查防火墙 NAT/ACL 放行策略。样本公网源: %s", hostTag, portLabel, h.ExternalSrcCount, h.RevPackets, formatBytesHuman(h.TotalBytes), srcPreview),
		MetricValue:    float64(h.ExternalSrcCount),
		ThresholdValue: thresh,
		Unit:           "公网源",
		TopInternalIPs: []model.TopInternalIPItem{
			{
				IP:              h.DstIP,
				Hostname:        hostname,
				SubnetName:      subnet,
				RxBytes:         h.TotalBytes,
				TotalBytes:      h.TotalBytes,
				FormattedBytes:  formatBytesHuman(h.TotalBytes),
				FormattedRate:   fmt.Sprintf("暴露 %s", portLabel),
				SharePct:        100,
				TopPeersSummary: srcPreview,
			},
		},
		Metrics: map[string]interface{}{
			"exposed_ip":         h.DstIP,
			"exposed_port":       h.DstPort,
			"port_label":         portLabel,
			"external_src_count": h.ExternalSrcCount,
			"rev_packets":        h.RevPackets,
			"flow_count":         h.FlowCount,
			"total_bytes":        h.TotalBytes,
			"sample_src_ips":     h.SampleSrcIPs,
		},
	}
}

func (e *Engine) evalExposureRule(ctx context.Context, rule model.AlertRule, extraCIDRs []string, activeKeys map[string]bool) {
	minSrc := uint64(math.Max(rule.WarningThreshold, 1))
	hits, err := e.repo.QueryHighRiskExposures(ctx, minSrc, extraCIDRs, rule.IgnoreCIDRs)
	if err != nil {
		return
	}
	res := e.getResolver()
	for _, h := range hits {
		if !e.ruleMatchesExporter(rule, h.ExporterIP) {
			continue
		}
		severity, thresh, _ := evaluateThresholds(float64(h.ExternalSrcCount), rule.WarningThreshold, rule.CriticalThreshold, SeverityHigh)
		dedupKey := fmt.Sprintf("%s|%s|%d", rule.ID, h.DstIP, h.DstPort)
		activeKeys[dedupKey] = true
		if !e.bumpAndCheckStreak(dedupKey, rule.DurationChecks) {
			continue
		}
		e.recordOrUpdateAlert(ctx, rule, buildExposureAlertEvent(rule, h, dedupKey, severity, thresh, res))
	}
}

func buildExfiltrationAlertEvent(rule model.AlertRule, h model.ExfiltrationHit, dedupKey, severity string, threshMB float64, res *repository.IPResolver) model.AlertEvent {
	hostname, subnet, hostTag, _ := resolveHostLabel(h.SrcIP, res)
	upMB := math.Round((float64(h.UploadBytes)/(1024*1024))*10) / 10.0
	ratioText := fmt.Sprintf("%.1f×", h.Ratio)
	if h.DownloadBytes == 0 {
		ratioText = "纯上行"
	}
	peerParts := make([]string, 0, len(h.TopPeers))
	for i, p := range h.TopPeers {
		if i >= 3 {
			break
		}
		peerParts = append(peerParts, fmt.Sprintf("%s (%s)", p.IP, formatBytesHuman(p.Bytes)))
	}
	peerSummary := strings.Join(peerParts, "，")
	desc := fmt.Sprintf("内网主机 %s 在最近 15 分钟内向 %d 个公网 IP 累计上传 %s（同期下行 %s，上下行比 %s）", hostTag, h.ExtPeerCount, formatBytesHuman(h.UploadBytes), formatBytesHuman(h.DownloadBytes), ratioText)
	if peerSummary != "" {
		desc += "；主要目的公网: " + peerSummary
	}

	return model.AlertEvent{
		DedupKey:       dedupKey,
		RuleID:         rule.ID,
		RuleName:       rule.Name,
		Type:           rule.RuleType,
		Severity:       severity,
		ExporterIP:     h.ExporterIP,
		Source:         h.SrcIP,
		Title:          fmt.Sprintf("异常公网上传告警: %s 15m 外发 %s (%s)", hostTag, formatBytesHuman(h.UploadBytes), ratioText),
		Description:    desc,
		MetricValue:    upMB,
		ThresholdValue: threshMB,
		Unit:           "MB",
		TopInternalIPs: []model.TopInternalIPItem{
			{
				IP:              h.SrcIP,
				Hostname:        hostname,
				SubnetName:      subnet,
				TxBytes:         h.UploadBytes,
				RxBytes:         h.DownloadBytes,
				TotalBytes:      h.UploadBytes,
				FormattedBytes:  formatBytesHuman(h.UploadBytes),
				FormattedRate:   fmt.Sprintf("上行 %s (%s)", formatBytesHuman(h.UploadBytes), ratioText),
				SharePct:        100,
				TopPeersSummary: peerSummary,
			},
		},
		Metrics: map[string]interface{}{
			"upload_bytes":   h.UploadBytes,
			"download_bytes": h.DownloadBytes,
			"ratio":          math.Round(h.Ratio*100) / 100.0,
			"ext_peer_count": h.ExtPeerCount,
			"flow_count":     h.FlowCount,
			"top_ext_peers":  h.TopPeers,
		},
	}
}

func (e *Engine) evalExfiltrationRule(ctx context.Context, rule model.AlertRule, extraCIDRs []string, activeKeys map[string]bool) {
	warnMB := math.Max(rule.WarningThreshold, 100)
	minBytes := uint64(warnMB * 1024 * 1024)
	hits, err := e.repo.QueryExfiltrationUploads(ctx, minBytes, 2.0, extraCIDRs, rule.IgnoreCIDRs)
	if err != nil {
		return
	}
	res := e.getResolver()
	for _, h := range hits {
		if !e.ruleMatchesExporter(rule, h.ExporterIP) {
			continue
		}
		upMB := float64(h.UploadBytes) / (1024 * 1024)
		severity, threshMB, _ := evaluateThresholds(upMB, warnMB, rule.CriticalThreshold, SeverityHigh)
		dedupKey := fmt.Sprintf("%s|%s", rule.ID, h.SrcIP)
		activeKeys[dedupKey] = true
		if !e.bumpAndCheckStreak(dedupKey, rule.DurationChecks) {
			continue
		}
		e.recordOrUpdateAlert(ctx, rule, buildExfiltrationAlertEvent(rule, h, dedupKey, severity, threshMB, res))
	}
}

func buildFloodTunnelAlertEvent(rule model.AlertRule, h model.FloodTunnelHit, dedupKey, severity string, thresh float64, res *repository.IPResolver) model.AlertEvent {
	dstHost, dstSub, dstLabel, dstInt := resolveHostLabel(h.DstIP, res)
	var title, desc, sourceIP string
	var topItems []model.TopInternalIPItem

	switch h.SignalKind {
	case "SYN_FLOOD":
		sourceIP = h.DstIP
		title = fmt.Sprintf("SYN Flood 洪泛告警: %s (TCP/%d) 2m 收到 %d 个纯 SYN 包", dstLabel, h.Port, h.Packets)
		desc = fmt.Sprintf("目标 %s 端口 TCP/%d 在最近 2 分钟内收到 %d 个纯 SYN（无 ACK）小包，均包 %.1f B、共 %d 条流，疑似半连接洪泛攻击", dstLabel, h.Port, h.Packets, h.AvgPktBytes, h.FlowCount)
		if dstInt {
			topItems = append(topItems, model.TopInternalIPItem{
				IP:             h.DstIP,
				Hostname:       dstHost,
				SubnetName:     dstSub,
				RxBytes:        h.Bytes,
				TotalBytes:     h.Bytes,
				FormattedBytes: formatBytesHuman(h.Bytes),
				FormattedRate:  fmt.Sprintf("%d SYN pkts/2m", h.Packets),
				SharePct:       100,
			})
		}
	case "UDP_AMPLIFICATION":
		sourceIP = h.DstIP
		title = fmt.Sprintf("UDP 反射放大告警: %s 遭外部源端口 UDP/%d 轰击 (%d pkts/2m)", dstLabel, h.Port, h.Packets)
		desc = fmt.Sprintf("内网目标 %s 在最近 2 分钟内收到公网源端口 UDP/%d 返回 %d 个大包（总量 %s，均包 %.1f B），疑似 DNS/NTP/SSDP 等放大反射攻击", dstLabel, h.Port, h.Packets, formatBytesHuman(h.Bytes), h.AvgPktBytes)
		topItems = append(topItems, model.TopInternalIPItem{
			IP:             h.DstIP,
			Hostname:       dstHost,
			SubnetName:     dstSub,
			RxBytes:        h.Bytes,
			TotalBytes:     h.Bytes,
			FormattedBytes: formatBytesHuman(h.Bytes),
			FormattedRate:  fmt.Sprintf("%d pkts (%.0fB/pkt)", h.Packets, h.AvgPktBytes),
			SharePct:       100,
		})
	default: // ICMP_TUNNEL
		srcHost, srcSub, srcLabel, srcInt := resolveHostLabel(h.SrcIP, res)
		sourceIP = h.SrcIP
		title = fmt.Sprintf("ICMP 隧道/大包异常告警: %s → %s (均包 %.0f B)", srcLabel, dstLabel, h.AvgPktBytes)
		desc = fmt.Sprintf("%s 与 %s 在最近 2 分钟内产生 %d 个异常大 ICMP 包（总量 %s，均包 %.1f B，远超正常 ping 64~98B），疑似 ICMP 隐蔽隧道或大包泛洪", srcLabel, dstLabel, h.Packets, formatBytesHuman(h.Bytes), h.AvgPktBytes)
		if srcInt {
			topItems = append(topItems, model.TopInternalIPItem{
				IP:             h.SrcIP,
				Hostname:       srcHost,
				SubnetName:     srcSub,
				TxBytes:        h.Bytes,
				TotalBytes:     h.Bytes,
				FormattedBytes: formatBytesHuman(h.Bytes),
				FormattedRate:  fmt.Sprintf("%d ICMP pkts (%.0fB)", h.Packets, h.AvgPktBytes),
				SharePct:       100,
			})
		} else if dstInt {
			topItems = append(topItems, model.TopInternalIPItem{
				IP:             h.DstIP,
				Hostname:       dstHost,
				SubnetName:     dstSub,
				RxBytes:        h.Bytes,
				TotalBytes:     h.Bytes,
				FormattedBytes: formatBytesHuman(h.Bytes),
				FormattedRate:  fmt.Sprintf("%d ICMP pkts (%.0fB)", h.Packets, h.AvgPktBytes),
				SharePct:       100,
			})
		}
	}

	return model.AlertEvent{
		DedupKey:       dedupKey,
		RuleID:         rule.ID,
		RuleName:       rule.Name,
		Type:           rule.RuleType,
		Severity:       severity,
		ExporterIP:     h.ExporterIP,
		Source:         sourceIP,
		Title:          title,
		Description:    desc,
		MetricValue:    float64(h.Packets),
		ThresholdValue: thresh,
		Unit:           "pkts",
		TopInternalIPs: topItems,
		Metrics: map[string]interface{}{
			"signal_kind":   h.SignalKind,
			"src_ip":        h.SrcIP,
			"dst_ip":        h.DstIP,
			"port":          h.Port,
			"packets":       h.Packets,
			"bytes":         h.Bytes,
			"avg_pkt_bytes": math.Round(h.AvgPktBytes*10) / 10.0,
			"flow_count":    h.FlowCount,
		},
	}
}

func (e *Engine) evalFloodTunnelRule(ctx context.Context, rule model.AlertRule, extraCIDRs []string, activeKeys map[string]bool) {
	warnPkts := uint64(math.Max(rule.WarningThreshold, 100))
	hits, err := e.repo.QueryFloodAndTunnelSignals(ctx, warnPkts, extraCIDRs, rule.IgnoreCIDRs)
	if err != nil {
		return
	}
	res := e.getResolver()
	for _, h := range hits {
		if !e.ruleMatchesExporter(rule, h.ExporterIP) {
			continue
		}
		effWarn := float64(warnPkts)
		effCrit := rule.CriticalThreshold
		if h.SignalKind == "ICMP_TUNNEL" {
			effWarn = math.Max(float64(warnPkts)/10.0, 200)
			effCrit = math.Max(rule.CriticalThreshold/10.0, effWarn*3)
		}
		severity, thresh, hit := evaluateThresholds(float64(h.Packets), effWarn, effCrit, SeverityHigh)
		if !hit {
			continue
		}
		dedupKey := fmt.Sprintf("%s|%s|%s|%s|%d", rule.ID, h.SignalKind, h.SrcIP, h.DstIP, h.Port)
		activeKeys[dedupKey] = true
		if !e.bumpAndCheckStreak(dedupKey, rule.DurationChecks) {
			continue
		}
		e.recordOrUpdateAlert(ctx, rule, buildFloodTunnelAlertEvent(rule, h, dedupKey, severity, thresh, res))
	}
}

// parseDFMaxUsagePct parses `df -P -h` output and returns the highest percentage mount point.
func parseDFMaxUsagePct(out string) (pct float64, mount string, detail string) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := 1; i < len(lines); i++ {
		fields := strings.Fields(lines[i])
		if len(fields) < 6 {
			continue
		}
		pctStr := strings.TrimSuffix(fields[4], "%")
		v, err := strconv.ParseFloat(pctStr, 64)
		if err != nil {
			continue
		}
		if v > pct || mount == "" {
			pct = v
			mount = fields[5]
			detail = fmt.Sprintf("已用 %s / 总量 %s (可用 %s, %s)", fields[2], fields[1], fields[3], fields[4])
		}
	}
	return pct, mount, detail
}

func (e *Engine) evalSystemDiskRule(ctx context.Context, rule model.AlertRule, activeKeys map[string]bool) {
	out, err := exec.CommandContext(ctx, "df", "-P", "-h", "/", "/var/lib/clickhouse").Output()
	if err != nil {
		return
	}
	pct, mount, detail := parseDFMaxUsagePct(string(out))
	if mount == "" {
		return
	}
	severity, thresh, hit := evaluateThresholds(pct, rule.WarningThreshold, rule.CriticalThreshold, SeverityHigh)
	if !hit {
		return
	}
	dedupKey := fmt.Sprintf("%s|%s", rule.ID, mount)
	activeKeys[dedupKey] = true
	if !e.bumpAndCheckStreak(dedupKey, rule.DurationChecks) {
		return
	}
	e.recordOrUpdateAlert(ctx, rule, model.AlertEvent{
		DedupKey:       dedupKey,
		RuleID:         rule.ID,
		RuleName:       rule.Name,
		Type:           rule.RuleType,
		Severity:       severity,
		Source:         mount,
		Title:          fmt.Sprintf("磁盘水位告警: %s 使用率 %.0f%%", mount, pct),
		Description:    fmt.Sprintf("本机挂载点 %s %s，已达到告警阈值 %.0f%%；请尽快清理过期分区/日志或扩容磁盘，防止 Kafka 与 ClickHouse 断流", mount, detail, thresh),
		MetricValue:    pct,
		ThresholdValue: thresh,
		Unit:           "%",
		Metrics: map[string]interface{}{
			"mount":   mount,
			"detail":  detail,
			"pct":     pct,
		},
	})
}
