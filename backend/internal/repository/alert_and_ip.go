package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"flow-analytics-backend/internal/model"
)

// InterfaceTrafficSample represents sliding-window flow throughput for an exporter interface
type InterfaceTrafficSample struct {
	ExporterIP  string
	DeviceName  string
	IfIndex     uint32
	IfName      string
	DisplayName string
	SpeedMbps   uint32
	RxBps       float64
	TxBps       float64
	TotalBps    float64
	RxBytes     uint64
	TxBytes     uint64
}

// ExporterLastSeenSample captures latest flow timestamp per registered exporter
type ExporterLastSeenSample struct {
	ExporterIP string
	DeviceName string
	LastSeen   time.Time
	HasFlows   bool
}

func (r *ClickHouseRepo) ensureAlertTables(ctx context.Context) error {
	tRules := `
		CREATE TABLE IF NOT EXISTS ntopng.alert_rules (
			id                         String,
			name                       String,
			rule_type                  LowCardinality(String),
			enabled                    UInt8 DEFAULT 1,
			exporter_ip                String DEFAULT '',
			match_device_groups        String DEFAULT '',
			exclude_exporter_ips       String DEFAULT '',
			exclude_device_groups      String DEFAULT '',
			if_index                   UInt32 DEFAULT 0,
			direction          LowCardinality(String) DEFAULT 'max',
			metric_unit        LowCardinality(String) DEFAULT 'percent',
			warning_threshold  Float64 DEFAULT 70,
			critical_threshold Float64 DEFAULT 85,
			min_baseline_mbps  Float64 DEFAULT 20,
			duration_checks    UInt8 DEFAULT 1,
			cooldown_minutes   UInt32 DEFAULT 10,
			ignore_cidrs               String DEFAULT '',
			notify_enabled             UInt8 DEFAULT 1,
			email_enabled              UInt8 DEFAULT 1,
			email_severities           String DEFAULT '',
			email_notify_on_resolve    LowCardinality(String) DEFAULT '',
			email_group_ids            String DEFAULT '',
			email_template_id          String DEFAULT '',
			email_recovery_template_id String DEFAULT '',
			description                String DEFAULT '',
			updated_at                 DateTime DEFAULT now()
		) ENGINE = ReplacingMergeTree(updated_at)
		ORDER BY id
	`
	if err := r.conn.Exec(ctx, tRules); err != nil {
		return fmt.Errorf("create alert_rules table: %w", err)
	}

	alterRuleCols := []string{
		"ALTER TABLE ntopng.alert_rules ADD COLUMN IF NOT EXISTS match_device_groups String DEFAULT ''",
		"ALTER TABLE ntopng.alert_rules ADD COLUMN IF NOT EXISTS exclude_exporter_ips String DEFAULT ''",
		"ALTER TABLE ntopng.alert_rules ADD COLUMN IF NOT EXISTS exclude_device_groups String DEFAULT ''",
		"ALTER TABLE ntopng.alert_rules ADD COLUMN IF NOT EXISTS email_enabled UInt8 DEFAULT 1",
		"ALTER TABLE ntopng.alert_rules ADD COLUMN IF NOT EXISTS email_severities String DEFAULT ''",
		"ALTER TABLE ntopng.alert_rules ADD COLUMN IF NOT EXISTS email_notify_on_resolve LowCardinality(String) DEFAULT ''",
		"ALTER TABLE ntopng.alert_rules ADD COLUMN IF NOT EXISTS email_group_ids String DEFAULT ''",
		"ALTER TABLE ntopng.alert_rules ADD COLUMN IF NOT EXISTS email_template_id String DEFAULT ''",
		"ALTER TABLE ntopng.alert_rules ADD COLUMN IF NOT EXISTS email_recovery_template_id String DEFAULT ''",
	}
	for _, stmt := range alterRuleCols {
		if err := r.conn.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("alter alert_rules column: %w", err)
		}
	}

	tEvents := `
		CREATE TABLE IF NOT EXISTS ntopng.alert_events (
			id                String,
			dedup_key         String,
			rule_id           String,
			rule_name         String,
			rule_type         LowCardinality(String),
			severity          LowCardinality(String),
			status            LowCardinality(String) DEFAULT 'OPEN',
			exporter_ip       String DEFAULT '',
			device_name       String DEFAULT '',
			if_index          UInt32 DEFAULT 0,
			if_name           String DEFAULT '',
			source            String,
			title             String,
			description       String,
			metric_value      Float64 DEFAULT 0,
			threshold_value   Float64 DEFAULT 0,
			unit              String DEFAULT '',
			top_internal_json String DEFAULT '[]',
			metrics_json      String DEFAULT '{}',
			hit_count         UInt32 DEFAULT 1,
			notified          UInt8 DEFAULT 0,
			acked_by          String DEFAULT '',
			ack_note          String DEFAULT '',
			first_seen        DateTime DEFAULT now(),
			last_seen         DateTime DEFAULT now(),
			acked_at          DateTime DEFAULT toDateTime(0),
			resolved_at       DateTime DEFAULT toDateTime(0),
			updated_at        DateTime DEFAULT now()
		) ENGINE = ReplacingMergeTree(updated_at)
		ORDER BY id
		TTL updated_at + INTERVAL 90 DAY
	`
	if err := r.conn.Exec(ctx, tEvents); err != nil {
		return fmt.Errorf("create alert_events table: %w", err)
	}

	existingIDs := make(map[string]bool)
	if idRows, qErr := r.conn.Query(ctx, "SELECT id FROM ntopng.alert_rules FINAL"); qErr == nil {
		for idRows.Next() {
			var id string
			if idRows.Scan(&id) == nil {
				existingIDs[id] = true
			}
		}
		_ = idRows.Close()
	}

	sysCfg, _ := r.GetSystemConfigs(ctx)
	scanThresh := 100.0
	if v, err := strconv.ParseFloat(sysCfg["port_scan_threshold"], 64); err == nil && v >= 10 {
		scanThresh = v
	}
	silenceMin := 5.0
	if v, err := strconv.ParseFloat(sysCfg["silence_minutes"], 64); err == nil && v >= 1 {
		silenceMin = v
	}

	defaults := []model.AlertRule{
		{
			ID:                "builtin-line-bandwidth",
			Name:              "线路高带宽利用率告警 (自动归因最大内网IP)",
			RuleType:          "BANDWIDTH_UTILIZATION",
			Enabled:           true,
			Direction:         "max",
			MetricUnit:        "percent",
			WarningThreshold:  70,
			CriticalThreshold: 85,
			MinBaselineMbps:   20,
			DurationChecks:    1,
			CooldownMinutes:   10,
			NotifyEnabled:     true,
			Description:       "监测各线路入/出方向带宽利用率(%)，超限即触发告警并自动定位该线路消费流量最多的 Top 5 内网 IP",
		},
		{
			ID:                "builtin-traffic-spike",
			Name:              "线路突发流量基线偏离告警",
			RuleType:          "TRAFFIC_SPIKE",
			Enabled:           true,
			Direction:         "max",
			MetricUnit:        "multiplier",
			WarningThreshold:  3.0,
			CriticalThreshold: 5.0,
			MinBaselineMbps:   50,
			DurationChecks:    1,
			CooldownMinutes:   15,
			NotifyEnabled:     true,
			Description:       "实时速率较过去 24 小时均线暴涨 >=3倍(Warn) / >=5倍(Critical) 且达到底噪门槛时触发，同样自动定位最大内网 IP",
		},
		{
			ID:                "builtin-port-scan",
			Name:              "单源端口扫描 / 横向渗透告警",
			RuleType:          "PORT_SCAN_ATTACK",
			Enabled:           true,
			Direction:         "outbound",
			MetricUnit:        "ports",
			WarningThreshold:  scanThresh,
			CriticalThreshold: math.Max(scanThresh*2.5, 250),
			MinBaselineMbps:   0,
			DurationChecks:    1,
			CooldownMinutes:   10,
			NotifyEnabled:     true,
			Description:       "单源 IP 在 2 分钟内探测目的端口数达到阈值时触发，支持排除内网漏洞扫描器白名单",
		},
		{
			ID:                "builtin-device-silence",
			Name:              "单设备 NetFlow/sFlow 断流告警",
			RuleType:          "DEVICE_SILENCE",
			Enabled:           true,
			Direction:         "all",
			MetricUnit:        "minutes",
			WarningThreshold:  silenceMin,
			CriticalThreshold: silenceMin * 3,
			MinBaselineMbps:   0,
			DurationChecks:    1,
			CooldownMinutes:   15,
			NotifyEnabled:     true,
			Description:       "逐台检查已纳管 Exporter 设备最近流上报时间，避免单台防火墙/交换机掉线被其他设备掩盖",
		},
		{
			ID:                "builtin-host-sweep",
			Name:              "水平扫主机 / 慢速横向扩散告警 (15m)",
			RuleType:          "HOST_SWEEP_SCAN",
			Enabled:           true,
			Direction:         "outbound",
			MetricUnit:        "hosts",
			WarningThreshold:  20,
			CriticalThreshold: 50,
			MinBaselineMbps:   0,
			DurationChecks:    1,
			CooldownMinutes:   10,
			NotifyEnabled:     true,
			Description:       "15 分钟内单源针对同一高危 TCP 端口 (22/23/135/139/445/1433/3306/3389/5432/5900/5985/5986/6379/27017) 触达多台主机时触发（排除 ICMP 巡检噪声）",
		},
		{
			ID:                "builtin-exposure-risk",
			Name:              "违规公网暴露告警 (高危端口双向建连)",
			RuleType:          "EXPOSURE_HIGH_RISK",
			Enabled:           true,
			Direction:         "inbound",
			MetricUnit:        "sources",
			WarningThreshold:  1,
			CriticalThreshold: 3,
			MinBaselineMbps:   0,
			DurationChecks:    1,
			CooldownMinutes:   15,
			NotifyEnabled:     true,
			Description:       "5 分钟内检测到公网源成功与内网高危端口建立双向回包会话 (rev pkts>=2) 时触发，自动过滤被拦截的单向扫描",
		},
		{
			ID:                "builtin-exfil-upload",
			Name:              "异常公网上传 / 静默外泄告警 (15m)",
			RuleType:          "EXFILTRATION_UPLOAD",
			Enabled:           true,
			Direction:         "outbound",
			MetricUnit:        "MB",
			WarningThreshold:  1024,
			CriticalThreshold: 4096,
			MinBaselineMbps:   0,
			DurationChecks:    1,
			CooldownMinutes:   15,
			NotifyEnabled:     true,
			Description:       "15 分钟内单内网主机向公网累计上传超阈值且上行>=下行 2 倍时触发，可在白名单中排除合法备份/FTP 服务器",
		},
		{
			ID:                "builtin-flood-tunnel",
			Name:              "DDoS 洪泛 / 放大反射 & ICMP 隧道告警 (2m)",
			RuleType:          "FLOOD_OR_TUNNEL",
			Enabled:           true,
			Direction:         "inbound",
			MetricUnit:        "pkts",
			WarningThreshold:  5000,
			CriticalThreshold: 20000,
			MinBaselineMbps:   0,
			DurationChecks:    1,
			CooldownMinutes:   5,
			NotifyEnabled:     true,
			Description:       "2 分钟内检测纯 SYN 洪泛 (均包<=120B)、外部 UDP 反射放大 (53/123/1900/11211/389/161 均包>=350B) 及 ICMP 隧道大包 (均包>=250B，阈值按 1/10 计算，最低 200 pkts)",
		},
		{
			ID:                "builtin-system-disk",
			Name:              "系统与 ClickHouse 磁盘水位自监控告警",
			RuleType:          "SYSTEM_DISK_USAGE",
			Enabled:           true,
			Direction:         "all",
			MetricUnit:        "percent",
			WarningThreshold:  80,
			CriticalThreshold: 90,
			MinBaselineMbps:   0,
			DurationChecks:    1,
			CooldownMinutes:   30,
			NotifyEnabled:     true,
			Description:       "定时检测根分区 (/) 与 ClickHouse 数据目录 (/var/lib/clickhouse) 磁盘使用率，提前预警防止爆盘断流",
		},
	}
	inserted := false
	for _, rule := range defaults {
		if existingIDs[rule.ID] {
			continue
		}
		rule.EmailEnabled = true
		if err := r.SaveAlertRule(ctx, rule); err == nil {
			inserted = true
		}
	}
	if inserted {
		_ = r.conn.Exec(ctx, "OPTIMIZE TABLE ntopng.alert_rules FINAL")
	}
	return nil
}

// GetAlertRules returns all persisted alert policies
func (r *ClickHouseRepo) GetAlertRules(ctx context.Context) ([]model.AlertRule, error) {
	query := `
		SELECT
			id, name, rule_type, enabled,
			exporter_ip, match_device_groups, exclude_exporter_ips, exclude_device_groups,
			if_index,
			direction, metric_unit, warning_threshold, critical_threshold,
			min_baseline_mbps, duration_checks, cooldown_minutes,
			ignore_cidrs, notify_enabled,
			email_enabled, email_severities, email_notify_on_resolve,
			email_group_ids, email_template_id, email_recovery_template_id,
			description, updated_at
		FROM ntopng.alert_rules FINAL
		ORDER BY rule_type ASC, id ASC
	`
	rows, err := r.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []model.AlertRule
	for rows.Next() {
		var item model.AlertRule
		var enabled, durChecks, notifyEnabled, emailEnabled uint8
		var updated time.Time
		if err := rows.Scan(
			&item.ID, &item.Name, &item.RuleType, &enabled,
			&item.ExporterIP, &item.MatchDeviceGroups, &item.ExcludeExporterIPs, &item.ExcludeDeviceGroups,
			&item.IfIndex,
			&item.Direction, &item.MetricUnit, &item.WarningThreshold, &item.CriticalThreshold,
			&item.MinBaselineMbps, &durChecks, &item.CooldownMinutes,
			&item.IgnoreCIDRs, &notifyEnabled,
			&emailEnabled, &item.EmailSeverities, &item.EmailNotifyOnResolve,
			&item.EmailGroupIDs, &item.EmailTemplateID, &item.EmailRecoveryTemplateID,
			&item.Description, &updated,
		); err == nil {
			item.Enabled = enabled == 1
			item.DurationChecks = durChecks
			if item.DurationChecks == 0 {
				item.DurationChecks = 1
			}
			item.NotifyEnabled = notifyEnabled == 1
			item.EmailEnabled = emailEnabled == 1
			item.UpdatedAt = updated.Format("2006-01-02 15:04:05")
			rules = append(rules, item)
		}
	}
	return rules, nil
}

// SaveAlertRule persists or updates an alert rule
func (r *ClickHouseRepo) SaveAlertRule(ctx context.Context, rule model.AlertRule) error {
	if strings.TrimSpace(rule.ID) == "" {
		rule.ID = fmt.Sprintf("RULE-%d", time.Now().UnixNano())
	}
	if strings.TrimSpace(rule.Direction) == "" {
		rule.Direction = "max"
	}
	if strings.TrimSpace(rule.MetricUnit) == "" {
		rule.MetricUnit = "percent"
	}
	if rule.DurationChecks == 0 {
		rule.DurationChecks = 1
	}
	cleanIncIPs, err := normalizeExporterIPListCSV(rule.ExporterIP)
	if err != nil {
		return fmt.Errorf("invalid exporter_ip: %w", err)
	}
	rule.ExporterIP = cleanIncIPs
	cleanExcIPs, err := normalizeExporterIPListCSV(rule.ExcludeExporterIPs)
	if err != nil {
		return fmt.Errorf("invalid exclude_exporter_ips: %w", err)
	}
	rule.ExcludeExporterIPs = cleanExcIPs
	rule.MatchDeviceGroups = normalizeTrimCSV(rule.MatchDeviceGroups)
	rule.ExcludeDeviceGroups = normalizeTrimCSV(rule.ExcludeDeviceGroups)

	var enabled, notifyEnabled, emailEnabled uint8
	if rule.Enabled {
		enabled = 1
	}
	if rule.NotifyEnabled {
		notifyEnabled = 1
	}
	if rule.EmailEnabled {
		emailEnabled = 1
	}

	// Normalize rule-level email condition & routing fields
	rule.EmailSeverities = joinCSVUpper(strings.Split(rule.EmailSeverities, ","))
	resolveMode := strings.ToLower(strings.TrimSpace(rule.EmailNotifyOnResolve))
	if resolveMode != "true" && resolveMode != "false" {
		resolveMode = ""
	}
	rule.EmailNotifyOnResolve = resolveMode
	rule.EmailGroupIDs = normalizeTrimCSV(rule.EmailGroupIDs)
	rule.EmailTemplateID = strings.TrimSpace(rule.EmailTemplateID)
	rule.EmailRecoveryTemplateID = strings.TrimSpace(rule.EmailRecoveryTemplateID)

	err = r.conn.Exec(ctx, `
		INSERT INTO ntopng.alert_rules (
			id, name, rule_type, enabled,
			exporter_ip, match_device_groups, exclude_exporter_ips, exclude_device_groups,
			if_index,
			direction, metric_unit, warning_threshold, critical_threshold,
			min_baseline_mbps, duration_checks, cooldown_minutes,
			ignore_cidrs, notify_enabled,
			email_enabled, email_severities, email_notify_on_resolve,
			email_group_ids, email_template_id, email_recovery_template_id,
			description, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, now())
	`,
		rule.ID, rule.Name, rule.RuleType, enabled,
		rule.ExporterIP, rule.MatchDeviceGroups, rule.ExcludeExporterIPs, rule.ExcludeDeviceGroups,
		rule.IfIndex,
		rule.Direction, rule.MetricUnit, rule.WarningThreshold, rule.CriticalThreshold,
		rule.MinBaselineMbps, rule.DurationChecks, rule.CooldownMinutes,
		rule.IgnoreCIDRs, notifyEnabled,
		emailEnabled, rule.EmailSeverities, rule.EmailNotifyOnResolve,
		rule.EmailGroupIDs, rule.EmailTemplateID, rule.EmailRecoveryTemplateID,
		rule.Description,
	)
	if err == nil {
		_ = r.conn.Exec(ctx, "OPTIMIZE TABLE ntopng.alert_rules FINAL")
	}
	return err
}

func normalizeTrimCSV(raw string) string {
	var out []string
	seen := make(map[string]bool)
	for _, p := range strings.Split(raw, ",") {
		v := strings.TrimSpace(p)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return strings.Join(out, ",")
}

func normalizeExporterIPListCSV(raw string) (string, error) {
	var out []string
	seen := make(map[string]bool)
	for _, p := range strings.Split(raw, ",") {
		v := strings.TrimSpace(p)
		if v == "" {
			continue
		}
		cleanIP, _, err := ValidateIPOrCIDR(v, false)
		if err != nil {
			return "", err
		}
		if seen[cleanIP] {
			continue
		}
		seen[cleanIP] = true
		out = append(out, cleanIP)
	}
	return strings.Join(out, ","), nil
}

// DeleteAlertRule deletes an alert rule by ID
func (r *ClickHouseRepo) DeleteAlertRule(ctx context.Context, ruleID string) error {
	if strings.TrimSpace(ruleID) == "" {
		return fmt.Errorf("rule id is required")
	}
	err := r.conn.Exec(ctx, "ALTER TABLE ntopng.alert_rules DELETE WHERE id = ? SETTINGS mutations_sync = 1", ruleID)
	if err != nil {
		err = r.conn.Exec(ctx, "ALTER TABLE ntopng.alert_rules DELETE WHERE id = ?", ruleID)
	}
	_ = r.conn.Exec(ctx, "OPTIMIZE TABLE ntopng.alert_rules FINAL")
	return err
}

func parseAlertTS(raw string, fallback time.Time) time.Time {
	if raw != "" {
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", raw, time.Local); err == nil {
			return t
		}
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			return t
		}
	}
	return fallback
}

// SaveAlertEvent inserts or updates an alert event row (ReplacingMergeTree keyed by id)
func (r *ClickHouseRepo) SaveAlertEvent(ctx context.Context, ev model.AlertEvent) error {
	topJSON, _ := json.Marshal(ev.TopInternalIPs)
	if len(ev.TopInternalIPs) == 0 {
		topJSON = []byte("[]")
	}
	metricsJSON, _ := json.Marshal(ev.Metrics)
	if len(ev.Metrics) == 0 {
		metricsJSON = []byte("{}")
	}

	firstSeen := parseAlertTS(ev.FirstSeen, time.Now())
	lastSeen := parseAlertTS(ev.LastSeen, time.Now())
	ackedAt := parseAlertTS(ev.AckedAt, time.Unix(0, 0))
	resolvedAt := parseAlertTS(ev.ResolvedAt, time.Unix(0, 0))

	var notified uint8
	if ev.Notified {
		notified = 1
	}
	if ev.HitCount == 0 {
		ev.HitCount = 1
	}

	return r.conn.Exec(ctx, `
		INSERT INTO ntopng.alert_events (
			id, dedup_key, rule_id, rule_name, rule_type, severity, status,
			exporter_ip, device_name, if_index, if_name, source, title, description,
			metric_value, threshold_value, unit, top_internal_json, metrics_json,
			hit_count, notified, acked_by, ack_note,
			first_seen, last_seen, acked_at, resolved_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, now())
	`,
		ev.ID, ev.DedupKey, ev.RuleID, ev.RuleName, ev.Type, ev.Severity, ev.Status,
		ev.ExporterIP, ev.DeviceName, ev.IfIndex, ev.IfName, ev.Source, ev.Title, ev.Description,
		ev.MetricValue, ev.ThresholdValue, ev.Unit, string(topJSON), string(metricsJSON),
		ev.HitCount, notified, ev.AckedBy, ev.AckNote,
		firstSeen, lastSeen, ackedAt, resolvedAt,
	)
}

// GetAlertEvents retrieves persisted alert events ordered by status priority and recency
func (r *ClickHouseRepo) GetAlertEvents(ctx context.Context, limit int) ([]model.AlertEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	query := fmt.Sprintf(`
		SELECT
			id, dedup_key, rule_id, rule_name, rule_type, severity, status,
			exporter_ip, device_name, if_index, if_name, source, title, description,
			metric_value, threshold_value, unit, top_internal_json, metrics_json,
			hit_count, notified, acked_by, ack_note,
			first_seen, last_seen, acked_at, resolved_at
		FROM ntopng.alert_events FINAL
		ORDER BY if(status = 'RESOLVED', 1, 0) ASC, last_seen DESC
		LIMIT %d
	`, limit)
	rows, err := r.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []model.AlertEvent
	for rows.Next() {
		var ev model.AlertEvent
		var topJSON, metricsJSON string
		var notified uint8
		var firstSeen, lastSeen, ackedAt, resolvedAt time.Time
		if err := rows.Scan(
			&ev.ID, &ev.DedupKey, &ev.RuleID, &ev.RuleName, &ev.Type, &ev.Severity, &ev.Status,
			&ev.ExporterIP, &ev.DeviceName, &ev.IfIndex, &ev.IfName, &ev.Source, &ev.Title, &ev.Description,
			&ev.MetricValue, &ev.ThresholdValue, &ev.Unit, &topJSON, &metricsJSON,
			&ev.HitCount, &notified, &ev.AckedBy, &ev.AckNote,
			&firstSeen, &lastSeen, &ackedAt, &resolvedAt,
		); err == nil {
			ev.Notified = notified == 1
			ev.FirstSeen = firstSeen.Format("2006-01-02 15:04:05")
			ev.LastSeen = lastSeen.Format("2006-01-02 15:04:05")
			ev.Timestamp = lastSeen.Format(time.RFC3339)
			if ackedAt.Unix() > 86400 {
				ev.AckedAt = ackedAt.Format("2006-01-02 15:04:05")
			}
			if resolvedAt.Unix() > 86400 {
				ev.ResolvedAt = resolvedAt.Format("2006-01-02 15:04:05")
			}
			if topJSON != "" && topJSON != "[]" {
				_ = json.Unmarshal([]byte(topJSON), &ev.TopInternalIPs)
			}
			if metricsJSON != "" && metricsJSON != "{}" {
				_ = json.Unmarshal([]byte(metricsJSON), &ev.Metrics)
			}
			events = append(events, ev)
		}
	}
	return events, nil
}

func ipv4NetBroadcast(n *net.IPNet) net.IP {
	ip := n.IP.To4()
	if ip == nil {
		return nil
	}
	b := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		b[i] = ip[i] | ^n.Mask[i]
	}
	return b
}

// collapseIPv4CIDRs deduplicates and drops subnets already covered by wider IPv4 CIDRs
// so large NetBox prefix imports do not bloat per-row SQL predicates.
func collapseIPv4CIDRs(base, extra []string) []string {
	type parsedNet struct {
		cidr string
		ones int
		net  *net.IPNet
	}
	seen := make(map[string]bool, len(base)+len(extra))
	var parsed []parsedNet
	add := func(raw string) {
		norm, isCIDR, err := ValidateIPOrCIDR(raw, true)
		if err != nil || norm == "" || strings.Contains(norm, ":") {
			return
		}
		if !isCIDR {
			norm += "/32"
		}
		if seen[norm] {
			return
		}
		_, ipNet, err := net.ParseCIDR(norm)
		if err != nil || ipNet.IP.To4() == nil {
			return
		}
		ipNet.IP = ipNet.IP.To4()
		ones, _ := ipNet.Mask.Size()
		seen[norm] = true
		parsed = append(parsed, parsedNet{cidr: ipNet.String(), ones: ones, net: ipNet})
	}
	for _, c := range base {
		add(c)
	}
	for _, c := range extra {
		add(c)
	}
	sort.Slice(parsed, func(i, j int) bool {
		if parsed[i].ones != parsed[j].ones {
			return parsed[i].ones < parsed[j].ones
		}
		return parsed[i].cidr < parsed[j].cidr
	})

	kept := make([]parsedNet, 0, len(parsed))
	for _, p := range parsed {
		bcast := ipv4NetBroadcast(p.net)
		covered := false
		for _, k := range kept {
			if k.net.Contains(p.net.IP) && (bcast == nil || k.net.Contains(bcast)) {
				covered = true
				break
			}
		}
		if !covered {
			kept = append(kept, p)
		}
	}
	out := make([]string, len(kept))
	for i, k := range kept {
		out[i] = k.cidr
	}
	return out
}

// buildInternalIPPredicate builds an injection-safe ClickHouse predicate identifying internal IPs
func buildInternalIPPredicate(col string, extraCIDRs []string) string {
	base := []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"100.64.0.0/10",
	}
	cidrs := collapseIPv4CIDRs(base, extraCIDRs)

	checks := make([]string, 0, len(cidrs))
	for _, c := range cidrs {
		checks = append(checks, fmt.Sprintf("isIPAddressInRange(%s, '%s')", col, c))
	}
	return fmt.Sprintf("(position(%s, '.') > 0 AND position(%s, ':') = 0 AND (%s))", col, col, strings.Join(checks, " OR "))
}

// buildIgnoreIPPredicate builds a safe exclusion clause for allowlisted CIDRs/IPs
func buildIgnoreIPPredicate(col string, rawList string) string {
	var checks []string
	for _, part := range strings.Split(rawList, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		norm, isCIDR, err := ValidateIPOrCIDR(part, true)
		if err != nil || norm == "" {
			continue
		}
		if isCIDR && !strings.Contains(norm, ":") {
			checks = append(checks, fmt.Sprintf("(position(%s, ':') = 0 AND isIPAddressInRange(%s, '%s'))", col, col, norm))
		} else if !isCIDR {
			checks = append(checks, fmt.Sprintf("%s = '%s'", col, norm))
		}
	}
	if len(checks) == 0 {
		return ""
	}
	return "NOT (" + strings.Join(checks, " OR ") + ")"
}

// QueryRecentInterfaceTraffic calculates sliding-window (last 180s) Rx/Tx/Total effective bps per active interface
func (r *ClickHouseRepo) QueryRecentInterfaceTraffic(ctx context.Context, windowSec int) ([]InterfaceTrafficSample, error) {
	if windowSec <= 0 {
		windowSec = 180
	}

	// Load interface definitions & device names
	devNames := make(map[string]string)
	devRows, err := r.conn.Query(ctx, "SELECT exporter_ip, device_name FROM ntopng.exporter_devices FINAL")
	if err == nil {
		for devRows.Next() {
			var ip, name string
			if devRows.Scan(&ip, &name) == nil {
				devNames[ip] = name
			}
		}
		devRows.Close()
	}

	type ifMeta struct {
		ifName      string
		displayName string
		speedMbps   uint32
	}
	ifMetas := make(map[string]map[uint32]ifMeta)
	ifRows, err := r.conn.Query(ctx, "SELECT exporter_ip, if_index, if_name, display_name, speed_mbps FROM ntopng.device_interfaces FINAL")
	if err == nil {
		for ifRows.Next() {
			var ip, name, disp string
			var idx, speed uint32
			if ifRows.Scan(&ip, &idx, &name, &disp, &speed) == nil {
				if _, ok := ifMetas[ip]; !ok {
					ifMetas[ip] = make(map[uint32]ifMeta)
				}
				ifMetas[ip][idx] = ifMeta{ifName: name, displayName: disp, speedMbps: speed}
			}
		}
		ifRows.Close()
	}

	query := fmt.Sprintf(`
		SELECT
			exporter_ip,
			if_index,
			toUInt64(sumIf(effective_bytes, dir = 1)) AS rx_bytes,
			toUInt64(sumIf(effective_bytes, dir = 2)) AS tx_bytes
		FROM (
			SELECT
				exporter_ip,
				in_snmp AS if_index,
				toUInt64(
					bytes * least(
						greatest(toUnixTimestamp(least(last_switched, now())) - toUnixTimestamp(greatest(first_switched, toDateTime(now() - INTERVAL %d SECOND))), 1),
						%d
					) / greatest(toUnixTimestamp(last_switched) - toUnixTimestamp(first_switched), 1)
				) AS effective_bytes,
				1 AS dir
			FROM ntopng.flows_raw
			WHERE last_switched >= now() - INTERVAL %d SECOND AND first_switched <= now() AND in_snmp > 0
			UNION ALL
			SELECT
				exporter_ip,
				out_snmp AS if_index,
				toUInt64(
					bytes * least(
						greatest(toUnixTimestamp(least(last_switched, now())) - toUnixTimestamp(greatest(first_switched, toDateTime(now() - INTERVAL %d SECOND))), 1),
						%d
					) / greatest(toUnixTimestamp(last_switched) - toUnixTimestamp(first_switched), 1)
				) AS effective_bytes,
				2 AS dir
			FROM ntopng.flows_raw
			WHERE last_switched >= now() - INTERVAL %d SECOND AND first_switched <= now() AND out_snmp > 0
		)
		GROUP BY exporter_ip, if_index
		SETTINGS max_threads = 4
	`, windowSec, windowSec, windowSec, windowSec, windowSec, windowSec)

	rows, err := r.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var samples []InterfaceTrafficSample
	for rows.Next() {
		var expIP string
		var ifIdx uint32
		var rxBytes, txBytes uint64
		if err := rows.Scan(&expIP, &ifIdx, &rxBytes, &txBytes); err != nil {
			continue
		}
		meta := ifMetas[expIP][ifIdx]
		dispName := meta.displayName
		if dispName == "" {
			dispName = meta.ifName
		}
		if dispName == "" {
			dispName = fmt.Sprintf("Port #%d", ifIdx)
		}
		devName := devNames[expIP]
		if devName == "" {
			devName = expIP
		}
		rxBps := float64(rxBytes*8) / float64(windowSec)
		txBps := float64(txBytes*8) / float64(windowSec)
		samples = append(samples, InterfaceTrafficSample{
			ExporterIP:  expIP,
			DeviceName:  devName,
			IfIndex:     ifIdx,
			IfName:      meta.ifName,
			DisplayName: dispName,
			SpeedMbps:   meta.speedMbps,
			RxBps:       rxBps,
			TxBps:       txBps,
			TotalBps:    rxBps + txBps,
			RxBytes:     rxBytes,
			TxBytes:     txBytes,
		})
	}
	return samples, nil
}

// QueryBaselineInterfaceTraffic returns 24h average Rx/Tx bps per (exporter_ip, if_index) from flows_5m
func (r *ClickHouseRepo) QueryBaselineInterfaceTraffic(ctx context.Context) (map[string]float64, error) {
	query := `
		SELECT
			exporter_ip,
			if_index,
			sum(bytes) AS total_bytes,
			count(DISTINCT time_bucket) AS active_buckets
		FROM (
			SELECT exporter_ip, in_snmp AS if_index, time_bucket, bytes
			FROM ntopng.flows_5m
			WHERE time_bucket >= now() - INTERVAL 24 HOUR AND time_bucket < now() - INTERVAL 10 MINUTE AND in_snmp > 0
			UNION ALL
			SELECT exporter_ip, out_snmp AS if_index, time_bucket, bytes
			FROM ntopng.flows_5m
			WHERE time_bucket >= now() - INTERVAL 24 HOUR AND time_bucket < now() - INTERVAL 10 MINUTE AND out_snmp > 0
		)
		GROUP BY exporter_ip, if_index
		SETTINGS max_threads = 4
	`
	rows, err := r.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make(map[string]float64)
	for rows.Next() {
		var expIP string
		var ifIdx uint32
		var totalBytes, activeBuckets uint64
		if err := rows.Scan(&expIP, &ifIdx, &totalBytes, &activeBuckets); err == nil {
			if activeBuckets < 3 {
				continue // Require minimum historical baseline samples before spike comparison
			}
			// Average bps across active 5-minute intervals
			avgBps := float64(totalBytes*8) / float64(activeBuckets*300)
			res[fmt.Sprintf("%s|%d", expIP, ifIdx)] = avgBps
		}
	}
	return res, nil
}

// QueryTopInternalIPsForInterface pinpoints the highest-traffic internal IPs traversing an alerted interface
func (r *ClickHouseRepo) QueryTopInternalIPsForInterface(
	ctx context.Context,
	exporterIP string,
	ifIndex uint32,
	direction string,
	windowSec int,
	limit int,
	resolver *IPResolver,
	extraInternalCIDRs []string,
) ([]model.TopInternalIPItem, error) {
	if windowSec <= 0 {
		windowSec = 180
	}
	if limit <= 0 || limit > 20 {
		limit = 5
	}

	ifCond := fmt.Sprintf("(in_snmp = %d OR out_snmp = %d)", ifIndex, ifIndex)
	if direction == "inbound" && ifIndex > 0 {
		ifCond = fmt.Sprintf("in_snmp = %d", ifIndex)
	} else if direction == "outbound" && ifIndex > 0 {
		ifCond = fmt.Sprintf("out_snmp = %d", ifIndex)
	} else if ifIndex == 0 {
		ifCond = "1 = 1"
	}

	srcIntExpr := buildInternalIPPredicate("src_ip", extraInternalCIDRs)
	dstIntExpr := buildInternalIPPredicate("dst_ip", extraInternalCIDRs)

	effExpr := fmt.Sprintf(`toUInt64(
		bytes * least(
			greatest(toUnixTimestamp(least(last_switched, now())) - toUnixTimestamp(greatest(first_switched, toDateTime(now() - INTERVAL %d SECOND))), 1),
			%d
		) / greatest(toUnixTimestamp(last_switched) - toUnixTimestamp(first_switched), 1)
	)`, windowSec, windowSec)

	// Interface total bytes (window-weighted) for accurate rate & share calculation
	var ifaceTotalBytes uint64
	totalSQL := fmt.Sprintf(`
		SELECT toUInt64(sum(%s))
		FROM ntopng.flows_raw
		WHERE exporter_ip = ? AND %s AND last_switched >= now() - INTERVAL %d SECOND AND first_switched <= now()
	`, effExpr, ifCond, windowSec)
	_ = r.conn.QueryRow(ctx, totalSQL, exporterIP).Scan(&ifaceTotalBytes)

	topSQL := fmt.Sprintf(`
		SELECT
			internal_ip,
			toUInt64(sum(rx_b)) AS rx_bytes,
			toUInt64(sum(tx_b)) AS tx_bytes,
			toUInt64(sum(rx_b + tx_b)) AS total_bytes,
			argMax(peer_desc, rx_b + tx_b) AS top_peer
		FROM (
			SELECT
				src_ip AS internal_ip,
				toUInt64(0) AS rx_b,
				%s AS tx_b,
				concat('-> ', dst_ip, ':', toString(if(src_port > 0 AND src_port < dst_port AND (src_port <= 1024 OR dst_port >= 32768), src_port, dst_port))) AS peer_desc
			FROM ntopng.flows_raw
			WHERE exporter_ip = ? AND %s AND last_switched >= now() - INTERVAL %d SECOND AND first_switched <= now() AND %s
			UNION ALL
			SELECT
				dst_ip AS internal_ip,
				%s AS rx_b,
				toUInt64(0) AS tx_b,
				concat('<- ', src_ip, ':', toString(if(src_port > 0 AND src_port < dst_port AND (src_port <= 1024 OR dst_port >= 32768), src_port, dst_port))) AS peer_desc
			FROM ntopng.flows_raw
			WHERE exporter_ip = ? AND %s AND last_switched >= now() - INTERVAL %d SECOND AND first_switched <= now() AND %s
		)
		GROUP BY internal_ip
		ORDER BY total_bytes DESC
		LIMIT %d
		SETTINGS max_threads = 4
	`, effExpr, ifCond, windowSec, srcIntExpr, effExpr, ifCond, windowSec, dstIntExpr, limit)

	rows, err := r.conn.Query(ctx, topSQL, exporterIP, exporterIP)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []model.TopInternalIPItem
	for rows.Next() {
		var ip, topPeer string
		var rxB, txB, totB uint64
		if err := rows.Scan(&ip, &rxB, &txB, &totB, &topPeer); err != nil {
			continue
		}
		var hostname, subnetName string
		if resolver != nil {
			_, hostname, _, subnetName, _ = resolver.ResolveDetail(ip)
		}
		denom := ifaceTotalBytes
		if totB > denom {
			denom = totB
		}
		share := 0.0
		if denom > 0 {
			share = math.Round((float64(totB)/float64(denom))*10000) / 100.0
			if share > 100 {
				share = 100
			}
		}
		rxBps := float64(rxB*8) / float64(windowSec)
		txBps := float64(txB*8) / float64(windowSec)
		totBps := float64(totB*8) / float64(windowSec)

		items = append(items, model.TopInternalIPItem{
			IP:              ip,
			Hostname:        hostname,
			SubnetName:      subnetName,
			RxBytes:         rxB,
			TxBytes:         txB,
			TotalBytes:      totB,
			FormattedBytes:  formatBytes(totB),
			RxBps:           rxBps,
			TxBps:           txBps,
			TotalBps:        totBps,
			FormattedRate:   formatBps(totBps),
			SharePct:        share,
			TopPeersSummary: topPeer,
		})
	}
	return items, nil
}

func portLabelOrder(lbl string) (proto string, port int) {
	parts := strings.SplitN(lbl, "/", 2)
	if len(parts) == 2 {
		p, err := strconv.Atoi(parts[1])
		if err == nil {
			return parts[0], p
		}
		return parts[0], 999999
	}
	p, err := strconv.Atoi(lbl)
	if err == nil {
		return "", p
	}
	return lbl, 999999
}

func sortPortLabels(labels []string) []string {
	out := make([]string, len(labels))
	copy(out, labels)
	sort.Slice(out, func(i, j int) bool {
		pi, ni := portLabelOrder(out[i])
		pj, nj := portLabelOrder(out[j])
		if ni != nj {
			return ni < nj
		}
		if pi != pj {
			return pi < pj
		}
		return out[i] < out[j]
	})
	return out
}

type scanPairStats struct {
	srcIP       string
	dstIP       string
	dpCnt       uint64
	spCnt       uint64
	flows       uint64
	pkts        uint64
	bytesSum    uint64
	expIP       string
	medSrcPort  float64
	medDstPort  float64
	samplePorts []string
}

type reversePairStats struct {
	dpCnt uint64
	spCnt uint64
	flows uint64
	pkts  uint64
}

// isReverseReplyTraffic detects server->client reply streams on high ephemeral port pairs
// (e.g. client 10.x:59913..60174 -> server ext:35102..35225) that bypass the <32768 static filter.
func isReverseReplyTraffic(fwd scanPairStats, rev reversePairStats) bool {
	if rev.flows == 0 || fwd.flows == 0 {
		return false
	}
	// 1. Symmetric bidirectional flow counts (at least 50% as many forward client->server flows)
	if float64(rev.flows) < float64(fwd.flows)*0.5 {
		return false
	}
	// 2. Mirrored port cardinality: many client ephemeral dst_ports vs fewer server src_ports
	if fwd.dpCnt <= fwd.spCnt {
		return false
	}
	if float64(rev.spCnt) < float64(fwd.dpCnt)*0.6 || float64(rev.dpCnt) < float64(fwd.spCnt)*0.6 {
		return false
	}
	// 3. Destination ports sit in OS ephemeral range (>=32768) and higher than source ports
	if fwd.medDstPort < 32768 || fwd.medDstPort <= fwd.medSrcPort {
		return false
	}
	// 4. Multi-packet established exchange (exclude 1-2 pkt SYN/RST probe reflections)
	if float64(rev.pkts) < float64(rev.flows)*3.0 {
		return false
	}
	return true
}

func (r *ClickHouseRepo) fetchReversePairStats(ctx context.Context, candidates []scanPairStats) map[string]reversePairStats {
	out := make(map[string]reversePairStats, len(candidates))
	if len(candidates) == 0 {
		return out
	}
	var tuples []string
	var args []interface{}
	seen := make(map[string]bool, len(candidates))
	for _, c := range candidates {
		// Reverse direction: (dst_ip -> src_ip)
		revSrc, _, err1 := ValidateIPOrCIDR(c.dstIP, false)
		revDst, _, err2 := ValidateIPOrCIDR(c.srcIP, false)
		if err1 != nil || err2 != nil || revSrc == "" || revDst == "" {
			continue
		}
		key := revSrc + "|" + revDst
		if seen[key] {
			continue
		}
		seen[key] = true
		tuples = append(tuples, "(?, ?)")
		args = append(args, revSrc, revDst)
	}
	if len(tuples) == 0 {
		return out
	}
	revSQL := fmt.Sprintf(`
		SELECT
			src_ip,
			dst_ip,
			count(DISTINCT dst_port) AS dp_cnt,
			count(DISTINCT src_port) AS sp_cnt,
			count() AS fl,
			sum(pkts) AS pkts_sum
		FROM ntopng.flows_raw
		WHERE first_switched >= now() - INTERVAL 3 MINUTE
		  AND (src_ip, dst_ip) IN (%s)
		GROUP BY src_ip, dst_ip
	`, strings.Join(tuples, ","))

	rows, err := r.conn.Query(ctx, revSQL, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var sIP, dIP string
		var st reversePairStats
		if rows.Scan(&sIP, &dIP, &st.dpCnt, &st.spCnt, &st.flows, &st.pkts) == nil {
			out[sIP+"|"+dIP] = st
		}
	}
	return out
}

// QueryPortScanSources returns source IPs scanning distinct destination ports in the last 2 minutes,
// enriched with targeted destination IPs and sampled protocol/port labels, filtering mirrored server->client replies.
func (r *ClickHouseRepo) QueryPortScanSources(ctx context.Context, minPorts uint64, ignoreCIDRs string) ([]model.PortScanSourceHit, error) {
	whereParts := []string{
		"first_switched >= now() - INTERVAL 2 MINUTE",
		// Exclude server-to-ephemeral-client response traffic (e.g. Zabbix 10050, SNMP 161, HTTPS 443 -> client >1024)
		"NOT (dst_port >= 1024 AND src_port IN (22,53,80,123,161,162,389,443,445,636,3306,3389,5432,6379,8080,8443,10050))",
		"NOT (dst_port >= 32768 AND src_port < 32768)",
	}
	if ignoreExpr := buildIgnoreIPPredicate("src_ip", ignoreCIDRs); ignoreExpr != "" {
		whereParts = append(whereParts, ignoreExpr)
	}

	query := fmt.Sprintf(`
		SELECT
			src_ip,
			dst_ip,
			dp_cnt,
			sp_cnt,
			fl,
			pkts_sum,
			bytes_sum,
			exp_ip,
			med_sp,
			med_dp,
			sample_ports
		FROM (
			SELECT
				src_ip,
				dst_ip,
				count(DISTINCT dst_port) AS dp_cnt,
				count(DISTINCT src_port) AS sp_cnt,
				count() AS fl,
				sum(pkts) AS pkts_sum,
				sum(bytes) AS bytes_sum,
				any(exporter_ip) AS exp_ip,
				toFloat64(quantile(0.5)(src_port)) AS med_sp,
				toFloat64(quantile(0.5)(dst_port)) AS med_dp,
				groupUniqArray(30)(concat(if(proto = 6, 'TCP/', if(proto = 17, 'UDP/', concat('P', toString(proto), '/'))), toString(dst_port))) AS sample_ports
			FROM ntopng.flows_raw
			WHERE %s
			GROUP BY src_ip, dst_ip
			HAVING dp_cnt >= %d AND sp_cnt >= 3
			ORDER BY dp_cnt DESC, fl DESC
			LIMIT 10 BY src_ip
		)
		ORDER BY dp_cnt DESC, fl DESC
		LIMIT 200
	`, strings.Join(whereParts, " AND "), minPorts)

	rows, err := r.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var candidates []scanPairStats
	for rows.Next() {
		var c scanPairStats
		if err := rows.Scan(&c.srcIP, &c.dstIP, &c.dpCnt, &c.spCnt, &c.flows, &c.pkts, &c.bytesSum, &c.expIP, &c.medSrcPort, &c.medDstPort, &c.samplePorts); err != nil {
			continue
		}
		candidates = append(candidates, c)
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, rErr
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	// Single batched reverse-direction lookup only when candidates exist (zero overhead during normal polls)
	revMap := r.fetchReversePairStats(ctx, candidates)

	bySrc := make(map[string]*model.PortScanSourceHit)
	for _, c := range candidates {
		if rev, ok := revMap[c.dstIP+"|"+c.srcIP]; ok && isReverseReplyTraffic(c, rev) {
			continue
		}
		hit, ok := bySrc[c.srcIP]
		if !ok {
			hit = &model.PortScanSourceHit{
				SrcIP:      c.srcIP,
				ExporterIP: c.expIP,
			}
			bySrc[c.srcIP] = hit
		}
		if c.dpCnt > hit.ScannedPorts {
			hit.ScannedPorts = c.dpCnt
			hit.ExporterIP = c.expIP
		}
		hit.TargetCount++
		hit.FlowCount += c.flows
		hit.TotalBytes += c.bytesSum
		hit.Targets = append(hit.Targets, model.PortScanTarget{
			TargetIP:     c.dstIP,
			ScannedPorts: c.dpCnt,
			FlowCount:    c.flows,
			TotalBytes:   c.bytesSum,
			SamplePorts:  sortPortLabels(c.samplePorts),
		})
	}

	res := make([]model.PortScanSourceHit, 0, len(bySrc))
	for _, h := range bySrc {
		sort.Slice(h.Targets, func(i, j int) bool {
			if h.Targets[i].ScannedPorts != h.Targets[j].ScannedPorts {
				return h.Targets[i].ScannedPorts > h.Targets[j].ScannedPorts
			}
			return h.Targets[i].FlowCount > h.Targets[j].FlowCount
		})
		res = append(res, *h)
	}
	sort.Slice(res, func(i, j int) bool {
		if res[i].ScannedPorts != res[j].ScannedPorts {
			return res[i].ScannedPorts > res[j].ScannedPorts
		}
		return res[i].FlowCount > res[j].FlowCount
	})
	if len(res) > 20 {
		res = res[:20]
	}
	return res, nil
}

// QueryExporterLastSeen inspects latest flow arrival timestamp per registered exporter device
func (r *ClickHouseRepo) QueryExporterLastSeen(ctx context.Context) ([]ExporterLastSeenSample, error) {
	devs, err := r.GetExporterDevices(ctx)
	if err != nil {
		return nil, err
	}
	if len(devs) == 0 {
		return nil, nil
	}

	lastSeenMap := make(map[string]time.Time)
	rows, err := r.conn.Query(ctx, `
		SELECT exporter_ip, max(first_switched) AS last_ts
		FROM ntopng.flows_raw
		WHERE first_switched >= now() - INTERVAL 7 DAY
		GROUP BY exporter_ip
	`)
	if err == nil {
		for rows.Next() {
			var ip string
			var ts time.Time
			if rows.Scan(&ip, &ts) == nil && !ts.IsZero() && ts.Unix() > 86400 {
				lastSeenMap[ip] = ts
			}
		}
		rows.Close()
	}

	res := make([]ExporterLastSeenSample, 0, len(devs))
	for _, d := range devs {
		ts, ok := lastSeenMap[d.ExporterIP]
		res = append(res, ExporterLastSeenSample{
			ExporterIP: d.ExporterIP,
			DeviceName: d.DeviceName,
			LastSeen:   ts,
			HasFlows:   ok,
		})
	}
	return res, nil
}

// QueryIPSuggest returns matching IPs/hostnames from NetBox/Local IPAM + recent active flows
func (r *ClickHouseRepo) QueryIPSuggest(ctx context.Context, keyword string, limit int, resolver *IPResolver) ([]model.IPSuggestItem, error) {
	kw := strings.TrimSpace(keyword)
	if limit <= 0 || limit > 30 {
		limit = 15
	}

	seen := make(map[string]bool)
	var results []model.IPSuggestItem

	// 1. Search ip_hosts table (Netbox & Local)
	likePat := "%" + strings.ToLower(kw) + "%"
	hostSQL := fmt.Sprintf(`
		SELECT ip, hostname, source
		FROM ntopng.ip_hosts FINAL
		WHERE lower(ip) LIKE ? OR lower(hostname) LIKE ? OR lower(dns_name) LIKE ?
		ORDER BY if(source = 'Local', 0, 1) ASC, ip ASC
		LIMIT %d
	`, limit)
	if kw == "" {
		hostSQL = fmt.Sprintf(`SELECT ip, hostname, source FROM ntopng.ip_hosts FINAL ORDER BY ip ASC LIMIT %d`, limit)
		rows, err := r.conn.Query(ctx, hostSQL)
		if err == nil {
			for rows.Next() {
				var ip, hn, src string
				if rows.Scan(&ip, &hn, &src) == nil && ip != "" && !seen[ip] {
					seen[ip] = true
					var sub string
					if resolver != nil {
						_, _, _, sub, _ = resolver.ResolveDetail(ip)
					}
					results = append(results, model.IPSuggestItem{IP: ip, Hostname: hn, Source: src, SubnetName: sub})
				}
			}
			rows.Close()
		}
	} else {
		rows, err := r.conn.Query(ctx, hostSQL, likePat, likePat, likePat)
		if err == nil {
			for rows.Next() {
				var ip, hn, src string
				if rows.Scan(&ip, &hn, &src) == nil && ip != "" && !seen[ip] {
					seen[ip] = true
					var sub string
					if resolver != nil {
						_, _, _, sub, _ = resolver.ResolveDetail(ip)
					}
					results = append(results, model.IPSuggestItem{IP: ip, Hostname: hn, Source: src, SubnetName: sub})
				}
			}
			rows.Close()
		}
	}

	// 2. Supplement with active flow IPs from the last 1h / 24h
	if len(results) < limit {
		remain := limit - len(results)
		flowCond := "1 = 1"
		var fArgs []interface{}
		if kw != "" {
			flowCond = "(position(ip, ?) > 0)"
			fArgs = append(fArgs, kw)
		}
		activeSQL := fmt.Sprintf(`
			SELECT ip, sum(vol) AS total_vol
			FROM (
				SELECT src_ip AS ip, bytes AS vol FROM ntopng.flows_raw WHERE first_switched >= now() - INTERVAL 6 HOUR
				UNION ALL
				SELECT dst_ip AS ip, bytes AS vol FROM ntopng.flows_raw WHERE first_switched >= now() - INTERVAL 6 HOUR
			)
			WHERE %s
			GROUP BY ip
			ORDER BY total_vol DESC
			LIMIT %d
		`, flowCond, remain*2)
		rows, err := r.conn.Query(ctx, activeSQL, fArgs...)
		if err == nil {
			for rows.Next() {
				var ip string
				var vol uint64
				if rows.Scan(&ip, &vol) == nil && ip != "" && !seen[ip] {
					seen[ip] = true
					var hn, src, sub string
					if resolver != nil {
						_, hn, src, sub, _ = resolver.ResolveDetail(ip)
					}
					results = append(results, model.IPSuggestItem{IP: ip, Hostname: hn, Source: src, SubnetName: sub})
					if len(results) >= limit {
						break
					}
				}
			}
			rows.Close()
		}
	}

	return results, nil
}

// QueryIPProfile builds a complete multi-dimensional traffic diagnostic profile for a typed IP
func (r *ClickHouseRepo) QueryIPProfile(ctx context.Context, req model.IPProfileRequest, resolver *IPResolver) (*model.IPProfileResponse, error) {
	cleanIP, isCIDR, err := ValidateIPOrCIDR(req.IP, false)
	if err != nil || cleanIP == "" || isCIDR {
		return nil, fmt.Errorf("请输入合法的单个 IPv4/IPv6 地址")
	}

	var expFilter string
	var cleanExp string
	if strings.TrimSpace(req.ExporterIP) != "" {
		cleanExp, _, err = ValidateIPOrCIDR(req.ExporterIP, false)
		if err != nil {
			return nil, fmt.Errorf("invalid exporter_ip: %w", err)
		}
		expFilter = " AND exporter_ip = ?"
	}
	if sc := BuildScopeSQLPredicate(UserScopeFromContext(ctx), ""); sc != "" {
		expFilter += " AND " + sc
	}

	startTime, endTime, duration := model.ParseTimeSpan(req.StartTime, req.EndTime)
	startStr := startTime.Format("2006-01-02 15:04:05")
	endStr := endTime.Format("2006-01-02 15:04:05")
	spanSec := uint64(math.Max(duration.Seconds(), 1))

	useRaw := duration <= 24*time.Hour
	stepSec := 60
	if duration <= 30*time.Minute {
		stepSec = 10
	} else if duration <= 2*time.Hour {
		stepSec = 60
	} else if duration <= 12*time.Hour {
		stepSec = 300
	} else if duration <= 24*time.Hour {
		stepSec = 600
	} else if duration <= 7*24*time.Hour {
		stepSec = 3600
	} else if duration <= 30*24*time.Hour {
		stepSec = 14400
	} else {
		stepSec = 86400
	}

	startQ := time.Now()
	resp := &model.IPProfileResponse{
		IP:         cleanIP,
		DataSource: "flows_raw (高精度流明细)",
	}
	if !useRaw {
		resp.DataSource = "flows_5m (长周期预聚合视图)"
	}

	if resolver != nil {
		_, hn, src, sub, dept := resolver.ResolveDetail(cleanIP)
		resp.Hostname = hn
		resp.HostSource = src
		resp.SubnetName = sub
		resp.Department = dept
		resp.IsInternal = resolver.IsInternalIP(cleanIP)
	}

	// Execute Trend, TopInterfaces (single-scan), TopPeers, TopApps, RecentSessions concurrently
	tableName := "ntopng.flows_raw"
	timeCol := "first_switched"
	flowExpr := "count()"
	if !useRaw {
		tableName = "ntopng.flows_5m"
		timeCol = "time_bucket"
		flowExpr = "sum(flows)"
	}
	svcPortExpr := "dst_port"
	if useRaw {
		svcPortExpr = "if(src_port > 0 AND src_port < dst_port AND (src_port <= 1024 OR dst_port >= 32768), src_port, dst_port)"
	}

	devNames := make(map[string]string)
	if dr, derr := r.conn.Query(ctx, "SELECT exporter_ip, device_name FROM ntopng.exporter_devices FINAL"); derr == nil {
		for dr.Next() {
			var ip, nm string
			if dr.Scan(&ip, &nm) == nil {
				devNames[ip] = nm
			}
		}
		dr.Close()
	}
	ifNames := make(map[string]map[uint32]string)
	if ir, ierr := r.conn.Query(ctx, "SELECT exporter_ip, if_index, if(display_name != '', display_name, if_name) FROM ntopng.device_interfaces FINAL"); ierr == nil {
		for ir.Next() {
			var ip, nm string
			var idx uint32
			if ir.Scan(&ip, &idx, &nm) == nil {
				if _, ok := ifNames[ip]; !ok {
					ifNames[ip] = make(map[uint32]string)
				}
				ifNames[ip][idx] = nm
			}
		}
		ir.Close()
	}
	appNames := make(map[string]string)
	if ar, aerr := r.conn.Query(ctx, "SELECT proto, port, app_name FROM ntopng.app_mapping FINAL"); aerr == nil {
		for ar.Next() {
			var p uint8
			var pt uint16
			var nm string
			if ar.Scan(&p, &pt, &nm) == nil {
				appNames[fmt.Sprintf("%d-%d", p, pt)] = nm
			}
		}
		ar.Close()
	}
	resolveApp := func(proto uint8, port uint16) (string, string) {
		pName := fmt.Sprintf("Proto-%d", proto)
		switch proto {
		case 6:
			pName = "TCP"
		case 17:
			pName = "UDP"
		case 1:
			pName = "ICMP"
		}
		if nm, ok := appNames[fmt.Sprintf("%d-%d", proto, port)]; ok && nm != "" {
			return pName, nm
		}
		if port == 0 && proto == 1 {
			return "ICMP", "ICMP"
		}
		return pName, fmt.Sprintf("%s/%d", pName, port)
	}

	var (
		wg            sync.WaitGroup
		rawTrendPts   []model.TrendPoint
		rxSum, txSum  uint64
		pktSum, flSum uint64
		peakRx, peakTx, peakTot float64
		ifacesRes     []model.IPInterfaceStat
		peersRes      []model.IPPeerStat
		appsRes       []model.IPAppStat
		sessRes       *model.SessionResponse
	)

	// 1. Trend
	wg.Add(1)
	go func() {
		defer wg.Done()
		var trendSQL string
		if useRaw {
			trendSQL = fmt.Sprintf(`
				SELECT
					bucket,
					toUInt64(sumIf(slot_bytes, dst_ip = ?)) AS rx_b,
					toUInt64(sumIf(slot_bytes, src_ip = ?)) AS tx_b,
					toUInt64(sum(slot_pkts)) AS pkts_sum,
					toUInt64(count()) AS fl_cnt
				FROM (
					SELECT
						arrayJoin(timeSlots(first_switched, toUInt32(least(if(last_switched > first_switched, last_switched - first_switched, 1), 86400)), %d)) AS bucket,
						toUInt64(bytes / greatest(length(timeSlots(first_switched, toUInt32(least(if(last_switched > first_switched, last_switched - first_switched, 1), 86400)), %d)), 1)) AS slot_bytes,
						toUInt64(pkts / greatest(length(timeSlots(first_switched, toUInt32(least(if(last_switched > first_switched, last_switched - first_switched, 1), 86400)), %d)), 1)) AS slot_pkts,
						src_ip,
						dst_ip
					FROM ntopng.flows_raw
					WHERE first_switched >= toDateTime('%s') - INTERVAL 24 HOUR
						AND first_switched <= '%s' AND last_switched >= '%s'
						AND (src_ip = ? OR dst_ip = ?) %s
				)
				WHERE bucket >= '%s' AND bucket <= '%s'
				GROUP BY bucket
				ORDER BY bucket ASC
				LIMIT 1000
				SETTINGS max_threads = 4
			`, stepSec, stepSec, stepSec, startStr, endStr, startStr, expFilter, startStr, endStr)
		} else {
			trendSQL = fmt.Sprintf(`
				SELECT
					toStartOfInterval(time_bucket, INTERVAL %d SECOND) AS bucket,
					toUInt64(sumIf(bytes, dst_ip = ?)) AS rx_b,
					toUInt64(sumIf(bytes, src_ip = ?)) AS tx_b,
					toUInt64(sum(pkts)) AS pkts_sum,
					toUInt64(sum(flows)) AS fl_cnt
				FROM ntopng.flows_5m
				WHERE time_bucket >= '%s' AND time_bucket <= '%s'
					AND (src_ip = ? OR dst_ip = ?) %s
				GROUP BY bucket
				ORDER BY bucket ASC
				LIMIT 1000
				SETTINGS optimize_aggregation_in_order = 1, max_threads = 4
			`, stepSec, startStr, endStr, expFilter)
		}
		tArgs := []interface{}{cleanIP, cleanIP, cleanIP, cleanIP}
		if cleanExp != "" {
			tArgs = append(tArgs, cleanExp)
		}
		if tRows, err := r.conn.Query(ctx, trendSQL, tArgs...); err == nil {
			for tRows.Next() {
				var bucket time.Time
				var rxB, txB, pSum, fCnt uint64
				if tRows.Scan(&bucket, &rxB, &txB, &pSum, &fCnt) == nil {
					rxBps := math.Round(float64(rxB*8)/float64(stepSec)*100) / 100.0
					txBps := math.Round(float64(txB*8)/float64(stepSec)*100) / 100.0
					totBps := rxBps + txBps
					rxSum += rxB
					txSum += txB
					pktSum += pSum
					flSum += fCnt
					if rxBps > peakRx {
						peakRx = rxBps
					}
					if txBps > peakTx {
						peakTx = txBps
					}
					if totBps > peakTot {
						peakTot = totBps
					}
					rawTrendPts = append(rawTrendPts, model.TrendPoint{
						Timestamp: bucket.Format("2006-01-02 15:04:05"),
						RxBps:     rxBps,
						TxBps:     txBps,
						TotalBps:  totBps,
						Pps:       float64(pSum) / float64(stepSec),
						Flows:     fCnt,
					})
				}
			}
			tRows.Close()
		}
	}()

	// 2. Top Interfaces (single-scan arrayJoin eliminates duplicate table scan)
	wg.Add(1)
	go func() {
		defer wg.Done()
		ifaceSQL := fmt.Sprintf(`
			SELECT
				exporter_ip,
				t.1 AS if_idx,
				toUInt64(sum(t.2)) AS rx_bytes,
				toUInt64(sum(t.3)) AS tx_bytes,
				toUInt64(sum(t.2 + t.3)) AS total_bytes
			FROM (
				SELECT
					exporter_ip,
					arrayJoin(arrayFilter(x -> x.1 > 0, [
						if(dst_ip = ?, tuple(in_snmp, bytes, toUInt64(0)), tuple(toUInt32(0), toUInt64(0), toUInt64(0))),
						if(src_ip = ?, tuple(out_snmp, toUInt64(0), bytes), tuple(toUInt32(0), toUInt64(0), toUInt64(0)))
					])) AS t
				FROM %s
				WHERE %s >= '%s' AND %s <= '%s' AND (src_ip = ? OR dst_ip = ?) %s
			)
			GROUP BY exporter_ip, if_idx
			ORDER BY total_bytes DESC
			LIMIT 10
			SETTINGS max_threads = 4
		`, tableName, timeCol, startStr, timeCol, endStr, expFilter)
		iArgs := []interface{}{cleanIP, cleanIP, cleanIP, cleanIP}
		if cleanExp != "" {
			iArgs = append(iArgs, cleanExp)
		}
		if iRows, err := r.conn.Query(ctx, ifaceSQL, iArgs...); err == nil {
			for iRows.Next() {
				var expIP string
				var idx uint32
				var rxB, txB, totB uint64
				if iRows.Scan(&expIP, &idx, &rxB, &txB, &totB) == nil {
					dName := devNames[expIP]
					if dName == "" {
						dName = expIP
					}
					inm := ""
					if m, ok := ifNames[expIP]; ok {
						inm = m[idx]
					}
					if inm == "" {
						inm = fmt.Sprintf("Port #%d", idx)
					}
					bps := float64(totB*8) / float64(spanSec)
					ifacesRes = append(ifacesRes, model.IPInterfaceStat{
						ExporterIP:     expIP,
						DeviceName:     dName,
						IfIndex:        idx,
						IfName:         inm,
						RxBytes:        rxB,
						TxBytes:        txB,
						TotalBytes:     totB,
						FormattedBytes: formatBytes(totB),
						AvgBps:         bps,
						FormattedRate:  formatBps(bps),
					})
				}
			}
			iRows.Close()
		}
	}()

	// 3. Top Peers
	wg.Add(1)
	go func() {
		defer wg.Done()
		peerSQL := fmt.Sprintf(`
			SELECT
				if(src_ip = ?, dst_ip, src_ip) AS peer_ip,
				toUInt64(sumIf(bytes, dst_ip = ?)) AS rx_b,
				toUInt64(sumIf(bytes, src_ip = ?)) AS tx_b,
				toUInt64(sum(bytes)) AS tot_b,
				toUInt64(%s) AS fl_cnt,
				argMax(%s, bytes) AS top_port,
				argMax(proto, bytes) AS top_proto
			FROM %s
			WHERE %s >= '%s' AND %s <= '%s' AND (src_ip = ? OR dst_ip = ?) %s
			GROUP BY peer_ip
			ORDER BY tot_b DESC
			LIMIT 10
			SETTINGS max_threads = 4
		`, flowExpr, svcPortExpr, tableName, timeCol, startStr, timeCol, endStr, expFilter)
		pArgs := []interface{}{cleanIP, cleanIP, cleanIP, cleanIP, cleanIP}
		if cleanExp != "" {
			pArgs = append(pArgs, cleanExp)
		}
		if pRows, err := r.conn.Query(ctx, peerSQL, pArgs...); err == nil {
			for pRows.Next() {
				var peerIP string
				var rxB, txB, totB, flCnt uint64
				var topPort uint16
				var topProto uint8
				if pRows.Scan(&peerIP, &rxB, &txB, &totB, &flCnt, &topPort, &topProto) == nil {
					var peerHost string
					if resolver != nil {
						_, peerHost, _ = resolver.Resolve(peerIP)
					}
					_, topApp := resolveApp(topProto, topPort)
					bps := float64(totB*8) / float64(spanSec)
					peersRes = append(peersRes, model.IPPeerStat{
						PeerIP:         peerIP,
						PeerHostname:   peerHost,
						RxBytes:        rxB,
						TxBytes:        txB,
						TotalBytes:     totB,
						FormattedBytes: formatBytes(totB),
						AvgBps:         bps,
						FormattedRate:  formatBps(bps),
						Flows:          flCnt,
						TopPort:        topPort,
						TopApp:         topApp,
					})
				}
			}
			pRows.Close()
		}
	}()

	// 4. Top Apps
	wg.Add(1)
	go func() {
		defer wg.Done()
		appSQL := fmt.Sprintf(`
			SELECT
				proto,
				%s AS svc_port,
				toUInt64(sum(bytes)) AS tot_b,
				toUInt64(%s) AS fl_cnt
			FROM %s
			WHERE %s >= '%s' AND %s <= '%s' AND (src_ip = ? OR dst_ip = ?) %s
			GROUP BY proto, svc_port
			ORDER BY tot_b DESC
			LIMIT 10
			SETTINGS max_threads = 4
		`, svcPortExpr, flowExpr, tableName, timeCol, startStr, timeCol, endStr, expFilter)
		aArgs := []interface{}{cleanIP, cleanIP}
		if cleanExp != "" {
			aArgs = append(aArgs, cleanExp)
		}
		if aRows, err := r.conn.Query(ctx, appSQL, aArgs...); err == nil {
			for aRows.Next() {
				var p uint8
				var pt uint16
				var totB, flCnt uint64
				if aRows.Scan(&p, &pt, &totB, &flCnt) == nil {
					pName, aName := resolveApp(p, pt)
					appsRes = append(appsRes, model.IPAppStat{
						AppName:        aName,
						Proto:          pName,
						Port:           pt,
						TotalBytes:     totB,
						FormattedBytes: formatBytes(totB),
						Flows:          flCnt,
					})
				}
			}
			aRows.Close()
		}
	}()

	// 5. Recent Raw Sessions (clipped to max 24h)
	sessStart := startTime
	if duration > 24*time.Hour {
		sessStart = endTime.Add(-24 * time.Hour)
		resp.SessionsNotice = fmt.Sprintf("时间跨度大于 24 小时，底层明细会话已自动截取最后 24 小时（%s 至 %s）高速展示", sessStart.Format("01-02 15:04"), endTime.Format("01-02 15:04"))
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		sOut, serr := r.QueryInterfaceSessions(ctx, model.SessionRequest{
			StartTime:  sessStart.Format("2006-01-02 15:04:05"),
			EndTime:    endStr,
			ExporterIP: cleanExp,
			Direction:  "all",
			SrcIP:      cleanIP,
			Limit:      30,
			Offset:     0,
		})
		if serr == nil {
			sessRes = sOut
		}
	}()

	wg.Wait()

	resp.RxBytes = rxSum
	resp.TxBytes = txSum
	resp.TotalBytes = rxSum + txSum
	resp.TotalPackets = pktSum
	resp.TotalFlows = flSum
	resp.PeakRxBps = peakRx
	resp.PeakTxBps = peakTx
	resp.PeakTotalBps = peakTot
	resp.FormattedTotal = formatBytes(resp.TotalBytes)
	resp.FormattedRx = formatBytes(resp.RxBytes)
	resp.FormattedTx = formatBytes(resp.TxBytes)
	resp.AvgRxBps = float64(resp.RxBytes*8) / float64(spanSec)
	resp.AvgTxBps = float64(resp.TxBytes*8) / float64(spanSec)
	resp.AvgTotalBps = float64(resp.TotalBytes*8) / float64(spanSec)
	resp.TrendPoints = padTrendPoints(rawTrendPts, startTime, endTime, stepSec)

	distinctExp := make(map[string]bool)
	for i := range ifacesRes {
		distinctExp[ifacesRes[i].ExporterIP] = true
		if resp.TotalBytes > 0 {
			pct := math.Round((float64(ifacesRes[i].TotalBytes)/float64(resp.TotalBytes))*10000) / 100.0
			if pct > 100 {
				pct = 100
			}
			ifacesRes[i].Percentage = pct
		}
	}
	for i := range peersRes {
		if resp.TotalBytes > 0 {
			peersRes[i].Percentage = math.Round((float64(peersRes[i].TotalBytes)/float64(resp.TotalBytes))*10000) / 100.0
		}
	}
	for i := range appsRes {
		if resp.TotalBytes > 0 {
			appsRes[i].Percentage = math.Round((float64(appsRes[i].TotalBytes)/float64(resp.TotalBytes))*10000) / 100.0
		}
	}

	sort.Slice(ifacesRes, func(i, j int) bool {
		return ifacesRes[i].TotalBytes > ifacesRes[j].TotalBytes
	})
	resp.TopInterfaces = ifacesRes
	resp.TopPeers = peersRes
	resp.TopApps = appsRes

	if cleanExp == "" && len(distinctExp) > 1 {
		resp.MultiExporterCount = len(distinctExp)
		resp.MultiExporterNotice = fmt.Sprintf("检测到该 IP 流量经过 %d 台采集设备（跨防火墙/核心交换机可能存在重复计数，导致全网汇总偏大）；点击下方「流经设备线路分布」任意设备行即可查看单设备精准口径。", len(distinctExp))
	}

	if sessRes != nil {
		for i := range sessRes.Items {
			it := &sessRes.Items[i]
			if it.SrcIP == cleanIP {
				it.Direction = "outbound"
			} else {
				it.Direction = "inbound"
			}
			if resolver != nil {
				if it.SrcIP != "" {
					_, h, _ := resolver.Resolve(it.SrcIP)
					it.SrcHostname = h
				}
				if it.DstIP != "" {
					_, h, _ := resolver.Resolve(it.DstIP)
					it.DstHostname = h
				}
			}
		}
		resp.RecentSessions = sessRes.Items
	}

	resp.QueryTimeMs = float64(time.Since(startQ).Microseconds()) / 1000.0
	return resp, nil
}

// padTrendPoints fills empty stepSec intervals with 0 bps so idle gaps are shown accurately instead of misleading sloped lines
func padTrendPoints(points []model.TrendPoint, startTime, endTime time.Time, stepSec int) []model.TrendPoint {
	if len(points) == 0 || stepSec <= 0 {
		return points
	}
	step := time.Duration(stepSec) * time.Second
	ptMap := make(map[string]model.TrendPoint, len(points))
	for _, p := range points {
		ptMap[p.Timestamp] = p
	}
	anchor, err := time.ParseInLocation("2006-01-02 15:04:05", points[0].Timestamp, time.Local)
	if err != nil {
		return points
	}
	// Walk anchor backward to cover [startTime, endTime] cleanly
	cursor := anchor
	for cursor.Add(-step).After(startTime) || cursor.Add(-step).Equal(startTime) {
		cursor = cursor.Add(-step)
		if anchor.Sub(cursor)/step > 450 {
			break
		}
	}

	var filled []model.TrendPoint
	for !cursor.After(endTime) && len(filled) < 480 {
		ts := cursor.Format("2006-01-02 15:04:05")
		if p, ok := ptMap[ts]; ok {
			filled = append(filled, p)
		} else {
			filled = append(filled, model.TrendPoint{Timestamp: ts})
		}
		cursor = cursor.Add(step)
	}
	return filled
}
