package repository

import (
	"context"
	"fmt"
	"strings"
	"time"

	"flow-analytics-backend/internal/model"
)

const (
	DefaultTriggerSubjectTpl = "[{{.Severity}}] NetFlow Pro 告警触发 | {{.Title}}"
	DefaultTriggerBodyTpl    = `<div style="font-family:'Microsoft YaHei',Arial,sans-serif;background:#f1f5f9;padding:16px;color:#0f172a;">
  <div style="max-width:680px;margin:0 auto;background:#ffffff;border:1px solid #cbd5e1;border-radius:8px;overflow:hidden;">
    <div style="background:#dc2626;color:#ffffff;padding:14px 18px;font-size:16px;font-weight:bold;">🚨 {{.Title}}</div>
    <div style="padding:16px 18px;font-size:14px;line-height:1.6;">
      <table style="width:100%;border-collapse:collapse;margin-bottom:12px;">
        <tr><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;color:#475569;width:120px;font-weight:bold;">状态 / 级别</td><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;">{{.Severity}} ({{.Status}})</td></tr>
        <tr><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;color:#475569;font-weight:bold;">触发策略</td><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;">{{.RuleName}} ({{.RuleType}})</td></tr>
        <tr><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;color:#475569;font-weight:bold;">监控对象</td><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;">{{.DeviceName}} {{.IfName}} {{.Source}}</td></tr>
        <tr><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;color:#475569;font-weight:bold;">当前指标</td><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;">{{.MetricValue}} {{.Unit}}（阈值 {{.ThresholdValue}} {{.Unit}}）</td></tr>
        <tr><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;color:#475569;font-weight:bold;">告警详情</td><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;">{{.Description}}</td></tr>
        <tr><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;color:#475569;font-weight:bold;">检测时间</td><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;">{{.LastSeen}}（累计命中 {{.HitCount}} 次）</td></tr>
      </table>
      {{.DetailsHTML}}
      {{.DeepLinkHTML}}
      <div style="margin-top:14px;font-size:12px;color:#64748b;">此邮件由 NetFlow Pro 流量分析平台自动发送，请勿直接回复。</div>
    </div>
  </div>
</div>`

	DefaultRecoverySubjectTpl = "[RESOLVED] NetFlow Pro 告警恢复 | {{.Title}}"
	DefaultRecoveryBodyTpl    = `<div style="font-family:'Microsoft YaHei',Arial,sans-serif;background:#f1f5f9;padding:16px;color:#0f172a;">
  <div style="max-width:680px;margin:0 auto;background:#ffffff;border:1px solid #cbd5e1;border-radius:8px;overflow:hidden;">
    <div style="background:#059669;color:#ffffff;padding:14px 18px;font-size:16px;font-weight:bold;">✅ 告警已恢复 | {{.Title}}</div>
    <div style="padding:16px 18px;font-size:14px;line-height:1.6;">
      <table style="width:100%;border-collapse:collapse;margin-bottom:12px;">
        <tr><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;color:#475569;width:120px;font-weight:bold;">原级别 / 状态</td><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;">{{.Severity}} → RESOLVED</td></tr>
        <tr><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;color:#475569;font-weight:bold;">触发策略</td><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;">{{.RuleName}} ({{.RuleType}})</td></tr>
        <tr><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;color:#475569;font-weight:bold;">恢复对象</td><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;">{{.DeviceName}} {{.IfName}} {{.Source}}</td></tr>
        <tr><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;color:#475569;font-weight:bold;">说明</td><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;">{{.Description}}</td></tr>
        <tr><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;color:#475569;font-weight:bold;">恢复时间</td><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;">{{.LastSeen}}</td></tr>
      </table>
      <div style="margin-top:14px;font-size:12px;color:#64748b;">此邮件由 NetFlow Pro 流量分析平台自动发送，请勿直接回复。</div>
    </div>
  </div>
</div>`
)

// EnsureEmailCenterTables creates tables for groups, templates, silences, and email send logs idempotently.
func (r *ClickHouseRepo) EnsureEmailCenterTables(ctx context.Context) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS ntopng.email_notify_groups (
			id          String,
			name        String,
			recipients  String,
			severities  String DEFAULT '',
			enabled     UInt8 DEFAULT 1,
			description String DEFAULT '',
			updated_at  DateTime DEFAULT now()
		) ENGINE = ReplacingMergeTree(updated_at)
		ORDER BY id`,
		`CREATE TABLE IF NOT EXISTS ntopng.email_templates (
			id          String,
			name        String,
			event_kind  LowCardinality(String) DEFAULT 'TRIGGER',
			subject_tpl String,
			body_tpl    String,
			is_html     UInt8 DEFAULT 1,
			enabled     UInt8 DEFAULT 1,
			description String DEFAULT '',
			updated_at  DateTime DEFAULT now()
		) ENGINE = ReplacingMergeTree(updated_at)
		ORDER BY id`,
		`CREATE TABLE IF NOT EXISTS ntopng.alert_silences (
			id          String,
			name        String,
			rule_type   LowCardinality(String) DEFAULT '',
			exporter_ip String DEFAULT '',
			source_cidr String DEFAULT '',
			severity    LowCardinality(String) DEFAULT '',
			starts_at   DateTime,
			ends_at     DateTime,
			enabled     UInt8 DEFAULT 1,
			created_by  String DEFAULT '',
			note        String DEFAULT '',
			updated_at  DateTime DEFAULT now()
		) ENGINE = ReplacingMergeTree(updated_at)
		ORDER BY id`,
		`CREATE TABLE IF NOT EXISTS ntopng.email_send_logs (
			id          String,
			event_id    String DEFAULT '',
			rule_id     String DEFAULT '',
			rule_type   LowCardinality(String) DEFAULT '',
			severity    LowCardinality(String) DEFAULT '',
			event_kind  LowCardinality(String) DEFAULT 'TRIGGER',
			group_names String DEFAULT '',
			recipients  String DEFAULT '',
			subject     String DEFAULT '',
			status      LowCardinality(String),
			error_msg   String DEFAULT '',
			duration_ms Int64 DEFAULT 0,
			created_at  DateTime DEFAULT now()
		) ENGINE = MergeTree()
		ORDER BY (created_at, id)
		TTL created_at + INTERVAL 90 DAY`,
	}
	for _, s := range stmts {
		if err := r.conn.Exec(ctx, s); err != nil {
			return fmt.Errorf("create email center table: %w", err)
		}
	}

	// Seed default templates if missing (never overwrites user-edited built-in templates)
	existingTpls := make(map[string]bool)
	if rows, err := r.conn.Query(ctx, "SELECT id FROM ntopng.email_templates FINAL"); err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				existingTpls[id] = true
			}
		}
		_ = rows.Close()
	}
	if !existingTpls["builtin-tpl-trigger"] {
		_ = r.SaveEmailTemplate(ctx, model.EmailTemplate{
			ID:          "builtin-tpl-trigger",
			Name:        "默认告警触发模板",
			EventKind:   "TRIGGER",
			SubjectTpl:  DefaultTriggerSubjectTpl,
			BodyTpl:     DefaultTriggerBodyTpl,
			IsHTML:      true,
			Enabled:     true,
			Description: "系统内置 HTML 告警触发邮件模板，支持变量替换与明细表",
		})
	}
	if !existingTpls["builtin-tpl-recovery"] {
		_ = r.SaveEmailTemplate(ctx, model.EmailTemplate{
			ID:          "builtin-tpl-recovery",
			Name:        "默认告警恢复模板",
			EventKind:   "RECOVERY",
			SubjectTpl:  DefaultRecoverySubjectTpl,
			BodyTpl:     DefaultRecoveryBodyTpl,
			IsHTML:      true,
			Enabled:     true,
			Description: "系统内置 HTML 告警恢复通知模板",
		})
	}

	// Migrate legacy notify_email_to into a default recipient group if groups table is empty
	var grpCount uint64
	_ = r.conn.QueryRow(ctx, "SELECT count() FROM ntopng.email_notify_groups FINAL").Scan(&grpCount)
	if grpCount == 0 {
		cfgs, _ := r.GetSystemConfigs(ctx)
		legacyTo := strings.TrimSpace(cfgs["notify_email_to"])
		if legacyTo != "" {
			_ = r.SaveEmailNotifyGroup(ctx, model.EmailNotifyGroup{
				ID:          "builtin-default-group",
				Name:        "默认运维告警组",
				Recipients:  legacyTo,
				Severities:  nil, // inherit global email conditions
				Enabled:     true,
				Description: "由历史 SMTP 收件人配置自动迁移生成",
			})
		}
	}
	return nil
}

func splitCSVUpper(raw string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, p := range strings.Split(raw, ",") {
		v := strings.ToUpper(strings.TrimSpace(p))
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func joinCSVUpper(list []string) string {
	seen := make(map[string]bool)
	var out []string
	for _, p := range list {
		v := strings.ToUpper(strings.TrimSpace(p))
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return strings.Join(out, ",")
}

// GetEmailConditions loads global email trigger conditions from system_configs.
func (r *ClickHouseRepo) GetEmailConditions(ctx context.Context) (model.EmailConditions, error) {
	cfgs, err := r.GetSystemConfigs(ctx)
	if err != nil {
		return model.EmailConditions{Enabled: false, Severities: []string{"CRITICAL"}, NotifyOnResolve: true}, err
	}
	sevs := splitCSVUpper(cfgs["notify_email_severities"])
	if len(sevs) == 0 {
		// Default strictly to CRITICAL when unset
		sevs = []string{"CRITICAL"}
	}
	return model.EmailConditions{
		Enabled:         cfgs["notify_email_enabled"] == "true",
		Severities:      sevs,
		RuleTypes:       splitCSVUpper(cfgs["notify_email_rule_types"]),
		NotifyOnResolve: cfgs["notify_on_resolve"] != "false",
	}, nil
}

// SaveEmailConditions persists global email trigger conditions to system_configs.
func (r *ClickHouseRepo) SaveEmailConditions(ctx context.Context, c model.EmailConditions) error {
	sevs := joinCSVUpper(c.Severities)
	if sevs == "" {
		sevs = "CRITICAL"
	}
	enableStr := "false"
	if c.Enabled {
		enableStr = "true"
	}
	resolveStr := "false"
	if c.NotifyOnResolve {
		resolveStr = "true"
	}
	return r.SaveSystemConfigs(ctx, map[string]string{
		"notify_email_enabled":    enableStr,
		"notify_email_severities": sevs,
		"notify_email_rule_types": joinCSVUpper(c.RuleTypes),
		"notify_on_resolve":       resolveStr,
	})
}

// --- Recipient Groups CRUD ---

func (r *ClickHouseRepo) GetEmailNotifyGroups(ctx context.Context) ([]model.EmailNotifyGroup, error) {
	rows, err := r.conn.Query(ctx, `
		SELECT id, name, recipients, severities, enabled, description, updated_at
		FROM ntopng.email_notify_groups FINAL
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []model.EmailNotifyGroup
	for rows.Next() {
		var g model.EmailNotifyGroup
		var sevs string
		var en uint8
		var upd time.Time
		if rows.Scan(&g.ID, &g.Name, &g.Recipients, &sevs, &en, &g.Description, &upd) == nil {
			g.Severities = splitCSVUpper(sevs)
			g.Enabled = en == 1
			g.UpdatedAt = upd.Format("2006-01-02 15:04:05")
			list = append(list, g)
		}
	}
	return list, nil
}

func (r *ClickHouseRepo) SaveEmailNotifyGroup(ctx context.Context, g model.EmailNotifyGroup) error {
	if strings.TrimSpace(g.ID) == "" {
		g.ID = fmt.Sprintf("GRP-%d", time.Now().UnixNano())
	}
	var en uint8
	if g.Enabled {
		en = 1
	}
	err := r.conn.Exec(ctx, `
		INSERT INTO ntopng.email_notify_groups (id, name, recipients, severities, enabled, description, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, now())
	`, g.ID, strings.TrimSpace(g.Name), strings.TrimSpace(g.Recipients), joinCSVUpper(g.Severities), en, strings.TrimSpace(g.Description))
	if err == nil {
		_ = r.conn.Exec(ctx, "OPTIMIZE TABLE ntopng.email_notify_groups FINAL")
	}
	return err
}

func (r *ClickHouseRepo) DeleteEmailNotifyGroup(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("group id required")
	}
	return r.conn.Exec(ctx, "ALTER TABLE ntopng.email_notify_groups DELETE WHERE id = ?", id)
}

// --- Templates CRUD ---

func (r *ClickHouseRepo) GetEmailTemplates(ctx context.Context) ([]model.EmailTemplate, error) {
	rows, err := r.conn.Query(ctx, `
		SELECT id, name, event_kind, subject_tpl, body_tpl, is_html, enabled, description, updated_at
		FROM ntopng.email_templates FINAL
		ORDER BY event_kind DESC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []model.EmailTemplate
	for rows.Next() {
		var t model.EmailTemplate
		var isHTML, en uint8
		var upd time.Time
		if rows.Scan(&t.ID, &t.Name, &t.EventKind, &t.SubjectTpl, &t.BodyTpl, &isHTML, &en, &t.Description, &upd) == nil {
			t.IsHTML = isHTML == 1
			t.Enabled = en == 1
			t.UpdatedAt = upd.Format("2006-01-02 15:04:05")
			list = append(list, t)
		}
	}
	return list, nil
}

func (r *ClickHouseRepo) SaveEmailTemplate(ctx context.Context, t model.EmailTemplate) error {
	if strings.TrimSpace(t.ID) == "" {
		t.ID = fmt.Sprintf("TPL-%d", time.Now().UnixNano())
	}
	kind := strings.ToUpper(strings.TrimSpace(t.EventKind))
	if kind != "RECOVERY" {
		kind = "TRIGGER"
	}
	var isHTML, en uint8
	if t.IsHTML {
		isHTML = 1
	}
	if t.Enabled {
		en = 1
	}
	err := r.conn.Exec(ctx, `
		INSERT INTO ntopng.email_templates (id, name, event_kind, subject_tpl, body_tpl, is_html, enabled, description, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, now())
	`, t.ID, strings.TrimSpace(t.Name), kind, t.SubjectTpl, t.BodyTpl, isHTML, en, strings.TrimSpace(t.Description))
	if err == nil {
		_ = r.conn.Exec(ctx, "OPTIMIZE TABLE ntopng.email_templates FINAL")
	}
	return err
}

func (r *ClickHouseRepo) DeleteEmailTemplate(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("template id required")
	}
	if strings.HasPrefix(id, "builtin-") {
		return fmt.Errorf("内置模板不支持删除，可编辑修改或禁用")
	}
	return r.conn.Exec(ctx, "ALTER TABLE ntopng.email_templates DELETE WHERE id = ?", id)
}

// --- Silences CRUD ---

func (r *ClickHouseRepo) GetAlertSilences(ctx context.Context) ([]model.AlertSilence, error) {
	rows, err := r.conn.Query(ctx, `
		SELECT id, name, rule_type, exporter_ip, source_cidr, severity, starts_at, ends_at, enabled, created_by, note, updated_at
		FROM ntopng.alert_silences FINAL
		ORDER BY ends_at DESC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []model.AlertSilence
	for rows.Next() {
		var s model.AlertSilence
		var st, enTime, upd time.Time
		var en uint8
		if rows.Scan(&s.ID, &s.Name, &s.RuleType, &s.ExporterIP, &s.SourceCIDR, &s.Severity, &st, &enTime, &en, &s.CreatedBy, &s.Note, &upd) == nil {
			s.StartsAt = st.Format("2006-01-02 15:04:05")
			s.EndsAt = enTime.Format("2006-01-02 15:04:05")
			s.Enabled = en == 1
			s.UpdatedAt = upd.Format("2006-01-02 15:04:05")
			list = append(list, s)
		}
	}
	return list, nil
}

func parseSilenceTime(raw string, fallback time.Time) time.Time {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "T", " "))
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t
		}
	}
	return fallback
}

func (r *ClickHouseRepo) SaveAlertSilence(ctx context.Context, s model.AlertSilence) error {
	if strings.TrimSpace(s.ID) == "" {
		s.ID = fmt.Sprintf("SIL-%d", time.Now().UnixNano())
	}
	if s.ExporterIP != "" {
		clean, _, err := ValidateIPOrCIDR(s.ExporterIP, false)
		if err != nil {
			return fmt.Errorf("invalid exporter_ip: %w", err)
		}
		s.ExporterIP = clean
	}
	if s.SourceCIDR != "" {
		clean, _, err := ValidateIPOrCIDR(s.SourceCIDR, true)
		if err != nil {
			return fmt.Errorf("invalid source_cidr: %w", err)
		}
		s.SourceCIDR = clean
	}
	now := time.Now()
	st := parseSilenceTime(s.StartsAt, now)
	et := parseSilenceTime(s.EndsAt, now.Add(time.Hour))
	if !et.After(st) {
		return fmt.Errorf("静默结束时间必须晚于开始时间")
	}
	var en uint8
	if s.Enabled {
		en = 1
	}
	err := r.conn.Exec(ctx, `
		INSERT INTO ntopng.alert_silences (id, name, rule_type, exporter_ip, source_cidr, severity, starts_at, ends_at, enabled, created_by, note, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, now())
	`, s.ID, strings.TrimSpace(s.Name), strings.ToUpper(strings.TrimSpace(s.RuleType)), s.ExporterIP, s.SourceCIDR, strings.ToUpper(strings.TrimSpace(s.Severity)), st, et, en, s.CreatedBy, strings.TrimSpace(s.Note))
	if err == nil {
		_ = r.conn.Exec(ctx, "OPTIMIZE TABLE ntopng.alert_silences FINAL")
	}
	return err
}

func (r *ClickHouseRepo) DeleteAlertSilence(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("silence id required")
	}
	return r.conn.Exec(ctx, "ALTER TABLE ntopng.alert_silences DELETE WHERE id = ?", id)
}

// --- Email Send Logs ---

func (r *ClickHouseRepo) SaveEmailSendLog(ctx context.Context, logItem model.EmailSendLog) error {
	if strings.TrimSpace(logItem.ID) == "" {
		logItem.ID = fmt.Sprintf("EML-%d", time.Now().UnixNano())
	}
	return r.conn.Exec(ctx, `
		INSERT INTO ntopng.email_send_logs (id, event_id, rule_id, rule_type, severity, event_kind, group_names, recipients, subject, status, error_msg, duration_ms, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, now())
	`, logItem.ID, logItem.EventID, logItem.RuleID, logItem.RuleType, logItem.Severity, logItem.EventKind, logItem.GroupNames, logItem.Recipients, logItem.Subject, logItem.Status, logItem.ErrorMsg, logItem.DurationMs)
}

func (r *ClickHouseRepo) QueryEmailSendLogs(ctx context.Context, status, keyword string, limit int) ([]model.EmailSendLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	whereParts := []string{"1=1"}
	var args []interface{}
	if st := strings.ToUpper(strings.TrimSpace(status)); st != "" && st != "ALL" {
		whereParts = append(whereParts, "status = ?")
		args = append(args, st)
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		whereParts = append(whereParts, "(positionCaseInsensitive(subject, ?) > 0 OR positionCaseInsensitive(recipients, ?) > 0 OR positionCaseInsensitive(group_names, ?) > 0 OR positionCaseInsensitive(error_msg, ?) > 0)")
		args = append(args, kw, kw, kw, kw)
	}
	q := fmt.Sprintf(`
		SELECT id, event_id, rule_id, rule_type, severity, event_kind, group_names, recipients, subject, status, error_msg, duration_ms, created_at
		FROM ntopng.email_send_logs
		WHERE %s
		ORDER BY created_at DESC
		LIMIT %d
	`, strings.Join(whereParts, " AND "), limit)
	rows, err := r.conn.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []model.EmailSendLog
	for rows.Next() {
		var it model.EmailSendLog
		var ts time.Time
		if rows.Scan(&it.ID, &it.EventID, &it.RuleID, &it.RuleType, &it.Severity, &it.EventKind, &it.GroupNames, &it.Recipients, &it.Subject, &it.Status, &it.ErrorMsg, &it.DurationMs, &ts) == nil {
			it.CreatedAt = ts.Format("2006-01-02 15:04:05")
			list = append(list, it)
		}
	}
	return list, nil
}
