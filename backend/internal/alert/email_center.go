package alert

import (
	"context"
	"fmt"
	"html"
	"log"
	"net"
	"strings"
	"time"

	"flow-analytics-backend/internal/model"
	"flow-analytics-backend/internal/repository"
)

func containsFold(list []string, target string) bool {
	t := strings.ToUpper(strings.TrimSpace(target))
	for _, v := range list {
		if strings.ToUpper(strings.TrimSpace(v)) == t {
			return true
		}
	}
	return false
}

// MatchEmailConditions checks whether an alert event satisfies global SMTP severity and rule-type filters.
func MatchEmailConditions(cond model.EmailConditions, ev model.AlertEvent) bool {
	if !cond.Enabled {
		return false
	}
	allowedSevs := cond.Severities
	if len(allowedSevs) == 0 {
		allowedSevs = []string{SeverityCritical}
	}
	if !containsFold(allowedSevs, ev.Severity) {
		return false
	}
	if len(cond.RuleTypes) > 0 && !containsFold(cond.RuleTypes, ev.Type) {
		return false
	}
	return true
}

// MatchAlertSilence returns the first active silence rule matching the alert event at timestamp now.
func MatchAlertSilence(silences []model.AlertSilence, ev model.AlertEvent, now time.Time) *model.AlertSilence {
	for i := range silences {
		s := &silences[i]
		if !s.Enabled {
			continue
		}
		st := parseLocalDateTime(s.StartsAt)
		et := parseLocalDateTime(s.EndsAt)
		if st.IsZero() || et.IsZero() || now.Before(st) || now.After(et) {
			continue
		}
		if s.RuleType != "" && !strings.EqualFold(strings.TrimSpace(s.RuleType), strings.TrimSpace(ev.Type)) {
			continue
		}
		if s.ExporterIP != "" && strings.TrimSpace(s.ExporterIP) != strings.TrimSpace(ev.ExporterIP) {
			continue
		}
		if s.Severity != "" && !strings.EqualFold(strings.TrimSpace(s.Severity), strings.TrimSpace(ev.Severity)) {
			continue
		}
		if s.SourceCIDR != "" {
			raw := strings.TrimSpace(s.SourceCIDR)
			if !strings.Contains(raw, "/") {
				if ip := net.ParseIP(raw); ip != nil {
					if ip.To4() != nil {
						raw += "/32"
					} else {
						raw += "/128"
					}
				}
			}
			_, ipNet, err := net.ParseCIDR(raw)
			srcIP := net.ParseIP(strings.TrimSpace(ev.Source))
			if err != nil || srcIP == nil || !ipNet.Contains(srcIP) {
				continue
			}
		}
		return s
	}
	return nil
}

func parseLocalDateTime(raw string) time.Time {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "T", " "))
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t
		}
	}
	return time.Time{}
}

// SplitEmails parses comma/semicolon/newline separated emails and deduplicates them case-insensitively.
func SplitEmails(raw string) []string {
	replacer := strings.NewReplacer(";", ",", "\n", ",", "\r", ",", "\t", ",")
	parts := strings.Split(replacer.Replace(raw), ",")
	var out []string
	seen := make(map[string]bool)
	for _, p := range parts {
		addr := strings.TrimSpace(p)
		if addr == "" {
			continue
		}
		k := strings.ToLower(addr)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, addr)
	}
	return out
}

// ResolveEmailRecipients merges recipients from all enabled matching groups (falling back to legacyTo only when no groups exist).
func ResolveEmailRecipients(groups []model.EmailNotifyGroup, legacyTo string, ev model.AlertEvent) (recipients []string, groupNames []string) {
	if len(groups) == 0 {
		if legacy := SplitEmails(legacyTo); len(legacy) > 0 {
			return legacy, []string{"默认收件人"}
		}
		return nil, nil
	}
	seen := make(map[string]bool)
	for _, g := range groups {
		if !g.Enabled {
			continue
		}
		if len(g.Severities) > 0 && !containsFold(g.Severities, ev.Severity) {
			continue
		}
		emails := SplitEmails(g.Recipients)
		if len(emails) == 0 {
			continue
		}
		addedForGroup := false
		for _, addr := range emails {
			k := strings.ToLower(addr)
			if !seen[k] {
				seen[k] = true
				recipients = append(recipients, addr)
				addedForGroup = true
			}
		}
		if addedForGroup || len(emails) > 0 {
			groupNames = append(groupNames, g.Name)
		}
	}
	return recipients, groupNames
}

// SelectEmailTemplate picks the first enabled template matching eventKind ("TRIGGER" or "RECOVERY"), falling back to defaults.
func SelectEmailTemplate(templates []model.EmailTemplate, eventKind string) model.EmailTemplate {
	kind := "TRIGGER"
	if strings.EqualFold(eventKind, "RECOVERY") {
		kind = "RECOVERY"
	}
	for _, t := range templates {
		if t.Enabled && strings.EqualFold(t.EventKind, kind) {
			return t
		}
	}
	if kind == "RECOVERY" {
		return model.EmailTemplate{
			ID:         "builtin-tpl-recovery",
			Name:       "默认告警恢复模板",
			EventKind:  "RECOVERY",
			SubjectTpl: repository.DefaultRecoverySubjectTpl,
			BodyTpl:    repository.DefaultRecoveryBodyTpl,
			IsHTML:     true,
			Enabled:    true,
		}
	}
	return model.EmailTemplate{
		ID:         "builtin-tpl-trigger",
		Name:       "默认告警触发模板",
		EventKind:  "TRIGGER",
		SubjectTpl: repository.DefaultTriggerSubjectTpl,
		BodyTpl:    repository.DefaultTriggerBodyTpl,
		IsHTML:     true,
		Enabled:    true,
	}
}

func buildDetailsHTMLSnippet(ev model.AlertEvent, isRecovery bool) string {
	if isRecovery {
		return ""
	}
	var b strings.Builder
	scanTargets := extractScanTargets(ev)
	exfilPeers := extractExfilPeers(ev)
	sampleSrcs := extractSampleSrcIPs(ev)
	if len(scanTargets) > 0 {
		secTitle := "扫描目标地址与被扫端口详情"
		if ev.Type == "HOST_SWEEP_SCAN" {
			secTitle = "水平扫描目标主机与端口"
		}
		b.WriteString(fmt.Sprintf(`<div style="font-weight:bold;margin:10px 0 6px;color:#0f172a;">%s</div>`, html.EscapeString(secTitle)))
		b.WriteString(`<table style="width:100%;border-collapse:collapse;font-size:13px;border:1px solid #e2e8f0;">`)
		b.WriteString(`<tr style="background:#f1f5f9;"><th style="text-align:left;padding:6px;border-bottom:1px solid #e2e8f0;">目标 IP</th><th style="text-align:right;padding:6px;border-bottom:1px solid #e2e8f0;">端口数</th><th style="text-align:left;padding:6px;border-bottom:1px solid #e2e8f0;">端口样本</th></tr>`)
		for i, t := range scanTargets {
			if i >= 5 {
				break
			}
			label := t.TargetIP
			if t.TargetHostname != "" {
				label = fmt.Sprintf("%s (%s)", t.TargetHostname, t.TargetIP)
			}
			b.WriteString(fmt.Sprintf(`<tr><td style="padding:6px;border-bottom:1px solid #e2e8f0;font-family:Consolas,monospace;">%s</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;text-align:right;">%d</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;font-family:Consolas,monospace;">%s</td></tr>`,
				html.EscapeString(label), t.ScannedPorts, html.EscapeString(strings.Join(t.SamplePorts, ", "))))
		}
		b.WriteString(`</table>`)
	} else if len(exfilPeers) > 0 {
		b.WriteString(`<div style="font-weight:bold;margin:10px 0 6px;color:#0f172a;">Top 外发公网目的 IP</div>`)
		b.WriteString(`<table style="width:100%;border-collapse:collapse;font-size:13px;border:1px solid #e2e8f0;">`)
		b.WriteString(`<tr style="background:#f1f5f9;"><th style="text-align:left;padding:6px;border-bottom:1px solid #e2e8f0;">目的公网 IP</th><th style="text-align:right;padding:6px;border-bottom:1px solid #e2e8f0;">上传量</th><th style="text-align:right;padding:6px;border-bottom:1px solid #e2e8f0;">流数</th></tr>`)
		for i, p := range exfilPeers {
			if i >= 5 {
				break
			}
			b.WriteString(fmt.Sprintf(`<tr><td style="padding:6px;border-bottom:1px solid #e2e8f0;font-family:Consolas,monospace;">%s</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;text-align:right;">%s</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;text-align:right;">%d</td></tr>`,
				html.EscapeString(p.IP), html.EscapeString(formatBytesHuman(p.Bytes)), p.Flows))
		}
		b.WriteString(`</table>`)
	} else if len(sampleSrcs) > 0 {
		b.WriteString(fmt.Sprintf(`<div style="margin:10px 0;font-size:13px;"><strong>成功双向建连的公网源 IP：</strong><span style="font-family:Consolas,monospace;">%s</span></div>`, html.EscapeString(strings.Join(sampleSrcs, ", "))))
	} else if len(ev.TopInternalIPs) > 0 {
		b.WriteString(`<div style="font-weight:bold;margin:10px 0 6px;color:#0f172a;">关联 Top 内网 IP</div>`)
		b.WriteString(`<table style="width:100%;border-collapse:collapse;font-size:13px;border:1px solid #e2e8f0;">`)
		b.WriteString(`<tr style="background:#f1f5f9;"><th style="text-align:left;padding:6px;border-bottom:1px solid #e2e8f0;">IP / 主机</th><th style="text-align:right;padding:6px;border-bottom:1px solid #e2e8f0;">速率/量</th><th style="text-align:right;padding:6px;border-bottom:1px solid #e2e8f0;">占比</th></tr>`)
		for i, ip := range ev.TopInternalIPs {
			if i >= 5 {
				break
			}
			lbl := ip.IP
			if ip.Hostname != "" {
				lbl = fmt.Sprintf("%s (%s)", ip.Hostname, ip.IP)
			}
			b.WriteString(fmt.Sprintf(`<tr><td style="padding:6px;border-bottom:1px solid #e2e8f0;font-family:Consolas,monospace;">%s</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;text-align:right;">%s</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;text-align:right;">%.1f%%</td></tr>`,
				html.EscapeString(lbl), html.EscapeString(ip.FormattedRate), ip.SharePct))
		}
		b.WriteString(`</table>`)
	}
	return b.String()
}

// RenderEmailTemplate performs safe whitelist placeholder substitution (preventing template injection & XSS).
func RenderEmailTemplate(tpl model.EmailTemplate, ev model.AlertEvent, isRecovery bool, publicBaseURL string) (subject string, bodyHTML string) {
	status := ev.Status
	if isRecovery {
		status = "RESOLVED"
	}
	var topIPs []string
	for i, ip := range ev.TopInternalIPs {
		if i >= 5 {
			break
		}
		topIPs = append(topIPs, fmt.Sprintf("%s (%s)", ip.IP, ip.FormattedRate))
	}
	deepLink := buildInspectorDeepLink(publicBaseURL, ev)
	deepLinkHTML := ""
	if deepLink != "" && !isRecovery {
		deepLinkHTML = fmt.Sprintf(`<div style="margin-top:12px;"><a href="%s" style="display:inline-block;background:#0284c7;color:#ffffff;text-decoration:none;padding:7px 14px;border-radius:6px;font-size:13px;font-weight:bold;">直达 IP 流量画像排查</a></div>`, html.EscapeString(deepLink))
	}

	plainPairs := []string{
		"{{.Title}}", ev.Title,
		"{{.Severity}}", ev.Severity,
		"{{.Status}}", status,
		"{{.RuleName}}", ev.RuleName,
		"{{.RuleType}}", ev.Type,
		"{{.Source}}", ev.Source,
		"{{.DeviceName}}", ev.DeviceName,
		"{{.ExporterIP}}", ev.ExporterIP,
		"{{.IfName}}", ev.IfName,
		"{{.MetricValue}}", fmt.Sprintf("%.2f", ev.MetricValue),
		"{{.ThresholdValue}}", fmt.Sprintf("%.2f", ev.ThresholdValue),
		"{{.Unit}}", ev.Unit,
		"{{.Description}}", ev.Description,
		"{{.LastSeen}}", ev.LastSeen,
		"{{.HitCount}}", fmt.Sprintf("%d", ev.HitCount),
		"{{.TopInternalIPs}}", strings.Join(topIPs, ", "),
		"{{.DeepLink}}", deepLink,
	}

	subject = sanitizeHeaderValue(strings.NewReplacer(plainPairs...).Replace(tpl.SubjectTpl))
	if subject == "" {
		subject = sanitizeHeaderValue(fmt.Sprintf("[%s] %s", ev.Severity, ev.Title))
	}

	if tpl.IsHTML {
		htmlPairs := make([]string, 0, len(plainPairs)+4)
		for i := 0; i < len(plainPairs); i += 2 {
			htmlPairs = append(htmlPairs, plainPairs[i], html.EscapeString(plainPairs[i+1]))
		}
		htmlPairs = append(htmlPairs,
			"{{.DetailsHTML}}", buildDetailsHTMLSnippet(ev, isRecovery),
			"{{.DeepLinkHTML}}", deepLinkHTML,
		)
		bodyHTML = strings.NewReplacer(htmlPairs...).Replace(tpl.BodyTpl)
	} else {
		renderedPlain := strings.NewReplacer(append(plainPairs, "{{.DetailsHTML}}", "", "{{.DeepLinkHTML}}", "")...).Replace(tpl.BodyTpl)
		bodyHTML = fmt.Sprintf(`<pre style="font-family:'Microsoft YaHei',Consolas,monospace;white-space:pre-wrap;font-size:14px;line-height:1.6;">%s</pre>`, html.EscapeString(renderedPlain))
	}
	return subject, bodyHTML
}

// ReloadEmailCenter refreshes conditions, recipient groups, templates, and silence windows from ClickHouse.
func (e *Engine) ReloadEmailCenter(ctx context.Context) error {
	if e.repo == nil {
		return nil
	}
	_ = e.repo.EnsureEmailCenterTables(ctx)
	conds, _ := e.repo.GetEmailConditions(ctx)
	groups, _ := e.repo.GetEmailNotifyGroups(ctx)
	tpls, _ := e.repo.GetEmailTemplates(ctx)
	silences, _ := e.repo.GetAlertSilences(ctx)

	e.mu.Lock()
	e.emailConds = conds
	e.emailGroups = groups
	e.emailTemplates = tpls
	e.alertSilences = silences
	e.mu.Unlock()
	return nil
}

// GetEmailCenterSnapshot returns a thread-safe copy of email routing settings for controller use.
func (e *Engine) GetEmailCenterSnapshot() (model.NotifySettings, model.EmailConditions, []model.EmailNotifyGroup, []model.EmailTemplate, []model.AlertSilence) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	grps := append([]model.EmailNotifyGroup(nil), e.emailGroups...)
	tpls := append([]model.EmailTemplate(nil), e.emailTemplates...)
	sils := append([]model.AlertSilence(nil), e.alertSilences...)
	return e.notifyCfg, e.emailConds, grps, tpls, sils
}

func (e *Engine) logEmailAttempt(item model.EmailSendLog) {
	if e.repo == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.repo.SaveEmailSendLog(ctx, item); err != nil {
		log.Printf("[WARN] Failed to save email send log: %v", err)
	}
}

func splitRuleCSV(raw string) []string {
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
	return out
}

// ShouldSendEmailForRule evaluates global kill-switch + per-strategy email sending conditions.
// Rules without custom email fields inherit global default severities, recovery flag, and rule-type filter.
func ShouldSendEmailForRule(rule *model.AlertRule, cond model.EmailConditions, ev model.AlertEvent, isRecovery bool) (bool, string) {
	if !cond.Enabled {
		return false, "全局邮件总开关未开启"
	}
	if rule != nil && !rule.EmailEnabled {
		return false, "当前策略已关闭邮件通知"
	}

	notifyResolve := cond.NotifyOnResolve
	if rule != nil {
		switch strings.ToLower(strings.TrimSpace(rule.EmailNotifyOnResolve)) {
		case "true":
			notifyResolve = true
		case "false":
			notifyResolve = false
		}
	}
	if isRecovery && !notifyResolve {
		return false, "未启用恢复邮件通知"
	}

	allowedSevs := cond.Severities
	hasCustomPolicy := false
	if rule != nil {
		if strings.TrimSpace(rule.EmailSeverities) != "" {
			allowedSevs = splitRuleCSV(rule.EmailSeverities)
			hasCustomPolicy = true
		}
		if strings.TrimSpace(rule.EmailGroupIDs) != "" ||
			strings.TrimSpace(rule.EmailTemplateID) != "" ||
			strings.TrimSpace(rule.EmailRecoveryTemplateID) != "" {
			hasCustomPolicy = true
		}
	}
	if len(allowedSevs) == 0 {
		allowedSevs = []string{SeverityCritical}
	}
	if !containsFold(allowedSevs, ev.Severity) {
		return false, fmt.Sprintf("级别 %s 未命中发送条件 (%s)", ev.Severity, strings.Join(allowedSevs, ","))
	}
	if !hasCustomPolicy && len(cond.RuleTypes) > 0 && !containsFold(cond.RuleTypes, ev.Type) {
		return false, fmt.Sprintf("规则类型 %s 未命中全局过滤条件", ev.Type)
	}
	return true, ""
}

// ResolveEmailRecipientsForRule routes to groups explicitly bound on the strategy;
// when no group is bound on the strategy, falls back to global enabled matching groups.
func ResolveEmailRecipientsForRule(groups []model.EmailNotifyGroup, legacyTo string, ev model.AlertEvent, rule *model.AlertRule) ([]string, []string) {
	if rule == nil || strings.TrimSpace(rule.EmailGroupIDs) == "" {
		return ResolveEmailRecipients(groups, legacyTo, ev)
	}
	allowed := make(map[string]bool)
	for _, id := range splitRuleCSV(rule.EmailGroupIDs) {
		allowed[id] = true
	}
	seen := make(map[string]bool)
	var recipients, groupNames []string
	for _, g := range groups {
		if !g.Enabled || !allowed[g.ID] {
			continue
		}
		emails := SplitEmails(g.Recipients)
		if len(emails) == 0 {
			continue
		}
		for _, addr := range emails {
			k := strings.ToLower(addr)
			if !seen[k] {
				seen[k] = true
				recipients = append(recipients, addr)
			}
		}
		groupNames = append(groupNames, g.Name)
	}
	return recipients, groupNames
}

// SelectEmailTemplateForRule prefers the template explicitly bound on the strategy,
// falling back to the first enabled template for eventKind or the built-in default.
func SelectEmailTemplateForRule(templates []model.EmailTemplate, eventKind string, rule *model.AlertRule) model.EmailTemplate {
	if rule != nil {
		preferredID := strings.TrimSpace(rule.EmailTemplateID)
		if strings.EqualFold(eventKind, "RECOVERY") {
			preferredID = strings.TrimSpace(rule.EmailRecoveryTemplateID)
		}
		if preferredID != "" {
			for _, t := range templates {
				if t.ID == preferredID && t.Enabled {
					return t
				}
			}
		}
	}
	return SelectEmailTemplate(templates, eventKind)
}

func (e *Engine) dispatchAlertChannels(ev model.AlertEvent, isRecovery bool) {
	cfg, conds, groups, templates, silences := e.GetEmailCenterSnapshot()
	rule := e.GetRuleSnapshot(ev.RuleID)
	kind := "TRIGGER"
	if isRecovery {
		kind = "RECOVERY"
	}

	// 1. Webhook channel (respects rule NotifyEnabled & global NotifyOnResolve)
	webhookAllowed := rule == nil || rule.NotifyEnabled
	if cfg.Enabled && webhookAllowed && strings.TrimSpace(cfg.WebhookURL) != "" && (!isRecovery || cfg.NotifyOnResolve) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if err := SendWebhookNotification(ctx, cfg, ev, isRecovery); err != nil {
				log.Printf("[WARN] Webhook notification failed (%s): %v", ev.ID, err)
			}
		}()
	}

	// 2. Email Center channel (global kill-switch + strategy-level condition/group/template + silence + history log)
	if strings.TrimSpace(cfg.SMTPHost) == "" {
		return
	}
	if ok, _ := ShouldSendEmailForRule(rule, conds, ev, isRecovery); !ok {
		return
	}
	if sil := MatchAlertSilence(silences, ev, time.Now()); sil != nil {
		e.logEmailAttempt(model.EmailSendLog{
			EventID:    ev.ID,
			RuleID:     ev.RuleID,
			RuleType:   ev.Type,
			Severity:   ev.Severity,
			EventKind:  kind,
			Subject:    ev.Title,
			Status:     "SUPPRESSED",
			ErrorMsg:   fmt.Sprintf("命中静默规则「%s」(%s ~ %s)", sil.Name, sil.StartsAt, sil.EndsAt),
			DurationMs: 0,
		})
		return
	}

	recipients, grpNames := ResolveEmailRecipientsForRule(groups, cfg.EmailTo, ev, rule)
	if len(recipients) == 0 {
		e.logEmailAttempt(model.EmailSendLog{
			EventID:   ev.ID,
			RuleID:    ev.RuleID,
			RuleType:  ev.Type,
			Severity:  ev.Severity,
			EventKind: kind,
			Subject:   ev.Title,
			Status:    "SKIPPED",
			ErrorMsg:  "策略绑定的通知人员组为空或均已停用",
		})
		return
	}

	tpl := SelectEmailTemplateForRule(templates, kind, rule)
	subject, bodyHTML := RenderEmailTemplate(tpl, ev, isRecovery, cfg.PublicBaseURL)
	rcptJoined := strings.Join(recipients, ", ")
	grpJoined := strings.Join(grpNames, ", ")

	go func() {
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err := SendCustomEmail(ctx, cfg, recipients, subject, bodyHTML)
		dur := time.Since(start).Milliseconds()
		status := "SENT"
		errMsg := ""
		if err != nil {
			status = "FAILED"
			errMsg = err.Error()
			log.Printf("[WARN] Email notification failed (%s): %v", ev.ID, err)
		}
		e.logEmailAttempt(model.EmailSendLog{
			EventID:    ev.ID,
			RuleID:     ev.RuleID,
			RuleType:   ev.Type,
			Severity:   ev.Severity,
			EventKind:  kind,
			GroupNames: grpJoined,
			Recipients: rcptJoined,
			Subject:    subject,
			Status:     status,
			ErrorMsg:   errMsg,
			DurationMs: dur,
		})
	}()
}
