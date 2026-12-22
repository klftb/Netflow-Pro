package alert

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"

	"flow-analytics-backend/internal/model"
)

// HasActiveChannel returns true when either Webhook or SMTP email notification is enabled and minimally configured.
func HasActiveChannel(cfg model.NotifySettings) bool {
	webhookReady := cfg.Enabled && strings.TrimSpace(cfg.WebhookURL) != ""
	emailReady := cfg.EmailEnabled && strings.TrimSpace(cfg.SMTPHost) != "" && strings.TrimSpace(cfg.EmailTo) != ""
	return webhookReady || emailReady
}

// IsCriticalSeverity returns true strictly for CRITICAL alert severity (case-insensitive).
func IsCriticalSeverity(severity string) bool {
	return strings.EqualFold(strings.TrimSpace(severity), SeverityCritical)
}

// WillDeliverNotification reports whether at least one configured channel will send for this event.
// Email alerts are delivered strictly for CRITICAL severity events.
func WillDeliverNotification(cfg model.NotifySettings, ev model.AlertEvent) bool {
	webhookReady := cfg.Enabled && strings.TrimSpace(cfg.WebhookURL) != ""
	emailReady := cfg.EmailEnabled && strings.TrimSpace(cfg.SMTPHost) != "" && strings.TrimSpace(cfg.EmailTo) != "" && IsCriticalSeverity(ev.Severity)
	return webhookReady || emailReady
}

// SendAlertNotifications dispatches an alert (or recovery) to eligible enabled notification channels.
// SMTP email notifications are sent strictly for CRITICAL severity alerts.
func SendAlertNotifications(ctx context.Context, cfg model.NotifySettings, ev model.AlertEvent, isRecovery bool) error {
	var errs []string
	sentAny := false

	webhookReady := cfg.Enabled && strings.TrimSpace(cfg.WebhookURL) != ""
	emailConfigured := cfg.EmailEnabled && strings.TrimSpace(cfg.SMTPHost) != "" && strings.TrimSpace(cfg.EmailTo) != ""

	if webhookReady {
		sentAny = true
		if err := SendWebhookNotification(ctx, cfg, ev, isRecovery); err != nil {
			errs = append(errs, "Webhook: "+err.Error())
		}
	}
	if emailConfigured && IsCriticalSeverity(ev.Severity) {
		sentAny = true
		if err := SendEmailNotification(ctx, cfg, ev, isRecovery); err != nil {
			errs = append(errs, "邮件: "+err.Error())
		}
	}
	if !sentAny {
		if emailConfigured && !IsCriticalSeverity(ev.Severity) {
			return nil // Intentionally skip non-CRITICAL email alerts without error
		}
		return fmt.Errorf("未启用任何通知渠道（请开启并填写 Webhook 或 SMTP 邮件配置）")
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, " | "))
	}
	return nil
}

// SendWebhookNotification formats and pushes an alert event (or recovery) to the configured channel.
func SendWebhookNotification(ctx context.Context, cfg model.NotifySettings, ev model.AlertEvent, isRecovery bool) error {
	rawURL := strings.TrimSpace(cfg.WebhookURL)
	if rawURL == "" {
		return fmt.Errorf("Webhook URL 不能为空")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("非法 Webhook URL，仅支持 http:// 或 https:// 地址")
	}

	channel := strings.ToLower(strings.TrimSpace(cfg.Channel))
	if channel == "" {
		channel = "webhook"
	}

	targetURL := rawURL
	payloadBytes, err := buildChannelPayload(channel, cfg.WebhookSecret, ev, isRecovery, &targetURL, cfg.PublicBaseURL)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payloadBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if channel == "webhook" && strings.TrimSpace(cfg.WebhookSecret) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.WebhookSecret))
	}

	client := &http.Client{Timeout: 6 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}
	return nil
}

func extractScanTargets(ev model.AlertEvent) []model.PortScanTarget {
	if ev.Metrics == nil {
		return nil
	}
	raw, ok := ev.Metrics["scan_targets"]
	if !ok || raw == nil {
		return nil
	}
	if typed, ok := raw.([]model.PortScanTarget); ok {
		return typed
	}
	buf, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []model.PortScanTarget
	if err := json.Unmarshal(buf, &out); err != nil {
		return nil
	}
	return out
}

func extractExfilPeers(ev model.AlertEvent) []model.ExfilPeerItem {
	if ev.Metrics == nil {
		return nil
	}
	raw, ok := ev.Metrics["top_ext_peers"]
	if !ok || raw == nil {
		return nil
	}
	if typed, ok := raw.([]model.ExfilPeerItem); ok {
		return typed
	}
	buf, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []model.ExfilPeerItem
	if err := json.Unmarshal(buf, &out); err != nil {
		return nil
	}
	return out
}

func extractSampleSrcIPs(ev model.AlertEvent) []string {
	if ev.Metrics == nil {
		return nil
	}
	raw, ok := ev.Metrics["sample_src_ips"]
	if !ok || raw == nil {
		return nil
	}
	if typed, ok := raw.([]string); ok {
		return typed
	}
	buf, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []string
	if err := json.Unmarshal(buf, &out); err != nil {
		return nil
	}
	return out
}

func buildInspectorDeepLink(baseURL string, ev model.AlertEvent) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" || (!strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://")) {
		return ""
	}
	targetIP := strings.TrimSpace(ev.Source)
	if (ev.Type == "BANDWIDTH_UTILIZATION" || ev.Type == "TRAFFIC_SPIKE") && len(ev.TopInternalIPs) > 0 && strings.TrimSpace(ev.TopInternalIPs[0].IP) != "" {
		targetIP = strings.TrimSpace(ev.TopInternalIPs[0].IP)
	}
	if net.ParseIP(targetIP) == nil {
		return ""
	}
	return fmt.Sprintf("%s/#/alerts?ip=%s&range=6h", base, url.QueryEscape(targetIP))
}

func formatAlertMarkdown(ev model.AlertEvent, isRecovery bool) (string, string) {
	return formatAlertMarkdownWithLink(ev, isRecovery, "")
}

func formatAlertMarkdownWithLink(ev model.AlertEvent, isRecovery bool, publicBaseURL string) (string, string) {
	prefix := "🚨 告警触发"
	statusLabel := fmt.Sprintf("%s (%s)", ev.Severity, ev.Status)
	if isRecovery {
		prefix = "✅ 告警已恢复"
		statusLabel = "RESOLVED"
	}
	subject := fmt.Sprintf("%s | %s", prefix, ev.Title)

	var b strings.Builder
	b.WriteString(fmt.Sprintf("### %s\n", subject))
	b.WriteString(fmt.Sprintf("- **状态/级别**: %s\n", statusLabel))
	b.WriteString(fmt.Sprintf("- **触发策略**: %s (%s)\n", ev.RuleName, ev.Type))
	if ev.DeviceName != "" || ev.ExporterIP != "" {
		lineDesc := ev.DeviceName
		if lineDesc == "" {
			lineDesc = ev.ExporterIP
		} else if ev.ExporterIP != "" && !strings.Contains(lineDesc, ev.ExporterIP) {
			lineDesc = fmt.Sprintf("%s (%s)", lineDesc, ev.ExporterIP)
		}
		if ev.IfName != "" {
			lineDesc += fmt.Sprintf(" / %s", ev.IfName)
		}
		b.WriteString(fmt.Sprintf("- **监控对象**: %s\n", lineDesc))
	} else {
		b.WriteString(fmt.Sprintf("- **告警源**: %s\n", ev.Source))
	}
	if ev.Unit != "" {
		b.WriteString(fmt.Sprintf("- **当前指标**: %.2f %s (阈值 %.2f %s)\n", ev.MetricValue, ev.Unit, ev.ThresholdValue, ev.Unit))
	}
	b.WriteString(fmt.Sprintf("- **详情**: %s\n", ev.Description))

	scanTargets := extractScanTargets(ev)
	exfilPeers := extractExfilPeers(ev)
	sampleSrcs := extractSampleSrcIPs(ev)
	if len(scanTargets) > 0 && !isRecovery {
		secTitle := "扫描目标地址与被扫端口详情"
		if ev.Type == "HOST_SWEEP_SCAN" {
			secTitle = "水平扫描目标主机与端口"
		}
		b.WriteString(fmt.Sprintf("- **%s**:\n", secTitle))
		maxT := 5
		if len(scanTargets) < maxT {
			maxT = len(scanTargets)
		}
		for i := 0; i < maxT; i++ {
			t := scanTargets[i]
			label := t.TargetIP
			if t.TargetHostname != "" {
				label = fmt.Sprintf("%s (%s)", t.TargetHostname, t.TargetIP)
			}
			ports := strings.Join(t.SamplePorts, ", ")
			if ports == "" {
				ports = "--"
			}
			if ev.Type == "HOST_SWEEP_SCAN" {
				b.WriteString(fmt.Sprintf("  %d. `%s` — 端口 `%s`\n", i+1, label, ports))
			} else {
				b.WriteString(fmt.Sprintf("  %d. `%s` — %d 端口 / %d 流 · 样本端口: `%s`\n", i+1, label, t.ScannedPorts, t.FlowCount, ports))
			}
		}
	} else if len(exfilPeers) > 0 && !isRecovery {
		b.WriteString("- **Top 外发公网目的 IP**:\n")
		maxP := 5
		if len(exfilPeers) < maxP {
			maxP = len(exfilPeers)
		}
		for i := 0; i < maxP; i++ {
			p := exfilPeers[i]
			b.WriteString(fmt.Sprintf("  %d. `%s` — **%s** (%d 流)\n", i+1, p.IP, formatBytesHuman(p.Bytes), p.Flows))
		}
	} else if len(sampleSrcs) > 0 && !isRecovery {
		b.WriteString(fmt.Sprintf("- **成功双向建连的公网源 IP**: `%s`\n", strings.Join(sampleSrcs, "`, `")))
	} else if len(ev.TopInternalIPs) > 0 && !isRecovery {
		b.WriteString("- **占用流量最大内网 IP (Top 内网源)**:\n")
		maxShow := 3
		if len(ev.TopInternalIPs) < maxShow {
			maxShow = len(ev.TopInternalIPs)
		}
		for i := 0; i < maxShow; i++ {
			ip := ev.TopInternalIPs[i]
			nameTag := ip.IP
			if ip.Hostname != "" {
				nameTag = fmt.Sprintf("%s (%s)", ip.Hostname, ip.IP)
			}
			if ip.SubnetName != "" {
				nameTag += fmt.Sprintf(" [%s]", ip.SubnetName)
			}
			b.WriteString(fmt.Sprintf("  %d. `%s` — **%s** (占 %.1f%%) %s\n",
				i+1, nameTag, ip.FormattedRate, ip.SharePct, ip.TopPeersSummary))
		}
	}
	b.WriteString(fmt.Sprintf("- **最近检测时间**: %s (累计命中 %d 次)\n", ev.LastSeen, ev.HitCount))
	if link := buildInspectorDeepLink(publicBaseURL, ev); link != "" && !isRecovery {
		b.WriteString(fmt.Sprintf("- **快速排障链接**: [打开 IP 流量画像](%s)\n", link))
	}
	return subject, b.String()
}

func buildChannelPayload(channel, secret string, ev model.AlertEvent, isRecovery bool, targetURL *string, publicBaseURL ...string) ([]byte, error) {
	base := ""
	if len(publicBaseURL) > 0 {
		base = publicBaseURL[0]
	}
	subject, md := formatAlertMarkdownWithLink(ev, isRecovery, base)

	switch channel {
	case "wecom":
		return json.Marshal(map[string]interface{}{
			"msgtype": "markdown",
			"markdown": map[string]string{
				"content": md,
			},
		})

	case "dingtalk":
		if strings.TrimSpace(secret) != "" {
			ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
			sig := computeHMACBase64(secret, ts+"\n"+secret)
			sep := "?"
			if strings.Contains(*targetURL, "?") {
				sep = "&"
			}
			*targetURL = fmt.Sprintf("%s%stimestamp=%s&sign=%s", *targetURL, sep, ts, url.QueryEscape(sig))
		}
		return json.Marshal(map[string]interface{}{
			"msgtype": "markdown",
			"markdown": map[string]string{
				"title": subject,
				"text":  md,
			},
		})

	case "feishu":
		headerColor := "red"
		if isRecovery {
			headerColor = "green"
		} else if ev.Severity == "HIGH" || ev.Severity == "MEDIUM" {
			headerColor = "orange"
		}
		body := map[string]interface{}{
			"msg_type": "interactive",
			"card": map[string]interface{}{
				"header": map[string]interface{}{
					"title": map[string]string{
						"tag":     "plain_text",
						"content": subject,
					},
					"template": headerColor,
				},
				"elements": []map[string]interface{}{
					{
						"tag":     "markdown",
						"content": md,
					},
				},
			},
		}
		if strings.TrimSpace(secret) != "" {
			ts := strconv.FormatInt(time.Now().Unix(), 10)
			body["timestamp"] = ts
			body["sign"] = computeHMACBase64(secret, ts+"\n"+secret)
		}
		return json.Marshal(body)

	case "slack":
		return json.Marshal(map[string]interface{}{
			"text": md,
		})

	default:
		// Generic structured webhook JSON
		eventType := "alert.firing"
		if isRecovery {
			eventType = "alert.resolved"
		}
		return json.Marshal(map[string]interface{}{
			"event_type":  eventType,
			"platform":    "NetFlow Pro",
			"timestamp":   time.Now().Format(time.RFC3339),
			"markdown":    md,
			"alert_event": ev,
		})
	}
}

func computeHMACBase64(secret, stringToSign string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func sanitizeHeaderValue(val string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(strings.TrimSpace(val))
}

func parseEmailRecipients(raw string) ([]string, error) {
	replacer := strings.NewReplacer(";", ",", "\n", ",", "\r", ",")
	parts := strings.Split(replacer.Replace(raw), ",")
	var out []string
	seen := make(map[string]bool)
	for _, p := range parts {
		addr := strings.TrimSpace(p)
		if addr == "" {
			continue
		}
		parsed, err := mail.ParseAddress(addr)
		if err != nil {
			return nil, fmt.Errorf("无效的收件人邮箱地址 %q: %w", addr, err)
		}
		lower := strings.ToLower(parsed.Address)
		if !seen[lower] {
			seen[lower] = true
			out = append(out, parsed.Address)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("收件人邮箱列表不能为空")
	}
	return out, nil
}

func formatAlertHTML(ev model.AlertEvent, isRecovery bool) (string, string) {
	return formatAlertHTMLWithLink(ev, isRecovery, "")
}

func formatAlertHTMLWithLink(ev model.AlertEvent, isRecovery bool, publicBaseURL string) (string, string) {
	prefix := "[告警触发]"
	headerBg := "#dc2626"
	statusLabel := fmt.Sprintf("%s (%s)", ev.Severity, ev.Status)
	if isRecovery {
		prefix = "[告警恢复]"
		headerBg = "#059669"
		statusLabel = "RESOLVED"
	} else if ev.Severity == "HIGH" || ev.Severity == "MEDIUM" {
		headerBg = "#d97706"
	}
	subject := sanitizeHeaderValue(fmt.Sprintf("%s %s", prefix, ev.Title))

	target := ev.Source
	if ev.DeviceName != "" || ev.ExporterIP != "" {
		target = ev.DeviceName
		if target == "" {
			target = ev.ExporterIP
		} else if ev.ExporterIP != "" && !strings.Contains(target, ev.ExporterIP) {
			target = fmt.Sprintf("%s (%s)", target, ev.ExporterIP)
		}
		if ev.IfName != "" {
			target += " / " + ev.IfName
		}
	}

	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html><body style="font-family:'Microsoft YaHei',Arial,sans-serif;background:#f8fafc;margin:0;padding:16px;color:#0f172a;">`)
	b.WriteString(`<div style="max-width:680px;margin:0 auto;background:#ffffff;border:1px solid #cbd5e1;border-radius:8px;overflow:hidden;">`)
	b.WriteString(fmt.Sprintf(`<div style="background:%s;color:#ffffff;padding:14px 18px;font-size:16px;font-weight:bold;">%s</div>`, headerBg, html.EscapeString(subject)))
	b.WriteString(`<div style="padding:16px 18px;font-size:14px;line-height:1.6;">`)
	b.WriteString(`<table style="width:100%;border-collapse:collapse;margin-bottom:12px;">`)
	row := func(k, v string) {
		b.WriteString(fmt.Sprintf(`<tr><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;color:#475569;width:120px;font-weight:bold;">%s</td><td style="padding:6px 8px;border-bottom:1px solid #e2e8f0;">%s</td></tr>`,
			html.EscapeString(k), html.EscapeString(v)))
	}
	row("状态 / 级别", statusLabel)
	row("触发策略", fmt.Sprintf("%s (%s)", ev.RuleName, ev.Type))
	row("监控对象", target)
	if ev.Unit != "" {
		row("当前指标", fmt.Sprintf("%.2f %s (阈值 %.2f %s)", ev.MetricValue, ev.Unit, ev.ThresholdValue, ev.Unit))
	}
	row("告警详情", ev.Description)
	row("检测时间", fmt.Sprintf("%s (累计命中 %d 次)", ev.LastSeen, ev.HitCount))
	b.WriteString(`</table>`)

	scanTargets := extractScanTargets(ev)
	exfilPeers := extractExfilPeers(ev)
	sampleSrcs := extractSampleSrcIPs(ev)
	if len(scanTargets) > 0 && !isRecovery {
		secTitle := "扫描目标地址与被扫端口详情"
		if ev.Type == "HOST_SWEEP_SCAN" {
			secTitle = "水平扫描目标主机与端口"
		}
		b.WriteString(fmt.Sprintf(`<div style="font-weight:bold;margin:12px 0 6px;color:#0f172a;">%s</div>`, html.EscapeString(secTitle)))
		b.WriteString(`<table style="width:100%;border-collapse:collapse;font-size:13px;border:1px solid #e2e8f0;">`)
		b.WriteString(`<tr style="background:#f1f5f9;"><th style="text-align:left;padding:6px;border-bottom:1px solid #e2e8f0;">目标 IP / 主机</th><th style="text-align:right;padding:6px;border-bottom:1px solid #e2e8f0;">端口数</th><th style="text-align:right;padding:6px;border-bottom:1px solid #e2e8f0;">流数</th><th style="text-align:left;padding:6px;border-bottom:1px solid #e2e8f0;">端口样本</th></tr>`)
		maxT := 5
		if len(scanTargets) < maxT {
			maxT = len(scanTargets)
		}
		for i := 0; i < maxT; i++ {
			t := scanTargets[i]
			label := t.TargetIP
			if t.TargetHostname != "" {
				label = fmt.Sprintf("%s (%s)", t.TargetHostname, t.TargetIP)
			}
			ports := strings.Join(t.SamplePorts, ", ")
			if ports == "" {
				ports = "--"
			}
			b.WriteString(fmt.Sprintf(`<tr><td style="padding:6px;border-bottom:1px solid #e2e8f0;font-family:Consolas,monospace;">%s</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;text-align:right;">%d</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;text-align:right;">%d</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;font-family:Consolas,monospace;">%s</td></tr>`,
				html.EscapeString(label), t.ScannedPorts, t.FlowCount, html.EscapeString(ports)))
		}
		b.WriteString(`</table>`)
	} else if len(exfilPeers) > 0 && !isRecovery {
		b.WriteString(`<div style="font-weight:bold;margin:12px 0 6px;color:#0f172a;">Top 外发公网目的 IP</div>`)
		b.WriteString(`<table style="width:100%;border-collapse:collapse;font-size:13px;border:1px solid #e2e8f0;">`)
		b.WriteString(`<tr style="background:#f1f5f9;"><th style="text-align:left;padding:6px;border-bottom:1px solid #e2e8f0;">目的公网 IP</th><th style="text-align:right;padding:6px;border-bottom:1px solid #e2e8f0;">上传量</th><th style="text-align:right;padding:6px;border-bottom:1px solid #e2e8f0;">流数</th></tr>`)
		maxP := 5
		if len(exfilPeers) < maxP {
			maxP = len(exfilPeers)
		}
		for i := 0; i < maxP; i++ {
			p := exfilPeers[i]
			b.WriteString(fmt.Sprintf(`<tr><td style="padding:6px;border-bottom:1px solid #e2e8f0;font-family:Consolas,monospace;">%s</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;text-align:right;">%s</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;text-align:right;">%d</td></tr>`,
				html.EscapeString(p.IP), html.EscapeString(formatBytesHuman(p.Bytes)), p.Flows))
		}
		b.WriteString(`</table>`)
	} else if len(sampleSrcs) > 0 && !isRecovery {
		b.WriteString(fmt.Sprintf(`<div style="margin:12px 0 6px;font-size:13px;"><strong>成功双向建连的公网源 IP：</strong><span style="font-family:Consolas,monospace;">%s</span></div>`, html.EscapeString(strings.Join(sampleSrcs, ", "))))
	} else if len(ev.TopInternalIPs) > 0 && !isRecovery {
		b.WriteString(`<div style="font-weight:bold;margin:12px 0 6px;color:#0f172a;">占用流量最大内网 IP (Top 内网源)</div>`)
		b.WriteString(`<table style="width:100%;border-collapse:collapse;font-size:13px;border:1px solid #e2e8f0;">`)
		b.WriteString(`<tr style="background:#f1f5f9;"><th style="text-align:left;padding:6px;border-bottom:1px solid #e2e8f0;">IP / 主机</th><th style="text-align:left;padding:6px;border-bottom:1px solid #e2e8f0;">网段</th><th style="text-align:right;padding:6px;border-bottom:1px solid #e2e8f0;">速率</th><th style="text-align:right;padding:6px;border-bottom:1px solid #e2e8f0;">占比</th></tr>`)
		maxShow := 3
		if len(ev.TopInternalIPs) < maxShow {
			maxShow = len(ev.TopInternalIPs)
		}
		for i := 0; i < maxShow; i++ {
			ip := ev.TopInternalIPs[i]
			label := ip.IP
			if ip.Hostname != "" {
				label = fmt.Sprintf("%s (%s)", ip.Hostname, ip.IP)
			}
			b.WriteString(fmt.Sprintf(`<tr><td style="padding:6px;border-bottom:1px solid #e2e8f0;font-family:Consolas,monospace;">%s</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;">%s</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;text-align:right;font-family:Consolas,monospace;">%s</td><td style="padding:6px;border-bottom:1px solid #e2e8f0;text-align:right;">%.1f%%</td></tr>`,
				html.EscapeString(label), html.EscapeString(ip.SubnetName), html.EscapeString(ip.FormattedRate), ip.SharePct))
		}
		b.WriteString(`</table>`)
	}

	if link := buildInspectorDeepLink(publicBaseURL, ev); link != "" && !isRecovery {
		esc := html.EscapeString(link)
		b.WriteString(fmt.Sprintf(`<div style="margin-top:12px;"><a href="%s" style="display:inline-block;background:#0284c7;color:#ffffff;text-decoration:none;padding:7px 14px;border-radius:6px;font-size:13px;font-weight:bold;">直达 IP 流量画像排查</a></div>`, esc))
	}
	b.WriteString(`<div style="margin-top:14px;font-size:12px;color:#64748b;">此邮件由 NetFlow Pro 流量智能分析平台自动发送，请勿直接回复。</div>`)
	b.WriteString(`</div></div></body></html>`)
	return subject, b.String()
}

// unencryptedSMTPAuth supports AUTH PLAIN / LOGIN strictly for explicitly configured
// tls_mode="none" internal SMTP relays (Go's smtp.PlainAuth refuses non-TLS non-localhost hosts).
type unencryptedSMTPAuth struct {
	username string
	password string
	mech     string
}

func (a *unencryptedSMTPAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	hasPlain, hasLogin := false, false
	for _, m := range server.Auth {
		switch strings.ToUpper(m) {
		case "PLAIN":
			hasPlain = true
		case "LOGIN":
			hasLogin = true
		}
	}
	if hasPlain || (!hasLogin && len(server.Auth) == 0) {
		a.mech = "PLAIN"
		return "PLAIN", []byte("\x00" + a.username + "\x00" + a.password), nil
	}
	if hasLogin {
		a.mech = "LOGIN"
		return "LOGIN", nil, nil
	}
	return "", nil, fmt.Errorf("服务器不支持 PLAIN/LOGIN 认证 (server auth: %v)", server.Auth)
}

func (a *unencryptedSMTPAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	if a.mech == "LOGIN" {
		prompt := strings.ToLower(strings.TrimSpace(string(fromServer)))
		if strings.Contains(prompt, "user") {
			return []byte(a.username), nil
		}
		if strings.Contains(prompt, "pass") {
			return []byte(a.password), nil
		}
		return nil, fmt.Errorf("未知的 LOGIN 认证提示: %q", string(fromServer))
	}
	return nil, fmt.Errorf("SMTP 认证交互意外中断: %s", string(fromServer))
}

func selectSMTPAuth(tlsMode, user, password, host string) smtp.Auth {
	if tlsMode == "none" {
		return &unencryptedSMTPAuth{username: user, password: password}
	}
	return smtp.PlainAuth("", user, password, host)
}

// SendEmailNotification delivers an HTML alert notification email via SMTP (supports none / starttls / ssl).
func SendEmailNotification(ctx context.Context, cfg model.NotifySettings, ev model.AlertEvent, isRecovery bool) error {
	recipients, err := parseEmailRecipients(cfg.EmailTo)
	if err != nil {
		return err
	}
	subject, htmlBody := formatAlertHTMLWithLink(ev, isRecovery, cfg.PublicBaseURL)
	return SendCustomEmail(ctx, cfg, recipients, subject, htmlBody)
}

// SendCustomEmail delivers a rendered HTML email to an explicit list of recipients via configured SMTP.
func SendCustomEmail(ctx context.Context, cfg model.NotifySettings, recipients []string, subject, htmlBody string) error {
	host := sanitizeHeaderValue(cfg.SMTPHost)
	if host == "" {
		return fmt.Errorf("SMTP 服务器地址不能为空")
	}
	port := cfg.SMTPPort
	if port <= 0 {
		if strings.EqualFold(cfg.SMTPTLS, "ssl") {
			port = 465
		} else {
			port = 587
		}
	}
	tlsMode := strings.ToLower(strings.TrimSpace(cfg.SMTPTLS))
	if tlsMode == "" {
		if port == 465 {
			tlsMode = "ssl"
		} else if port == 587 {
			tlsMode = "starttls"
		} else {
			tlsMode = "none"
		}
	}

	if len(recipients) == 0 {
		return fmt.Errorf("收件人邮箱不能为空")
	}
	validatedRcpts, err := parseEmailRecipients(strings.Join(recipients, ","))
	if err != nil {
		return err
	}
	recipients = validatedRcpts

	fromAddr := sanitizeHeaderValue(cfg.SMTPFrom)
	if fromAddr == "" {
		fromAddr = sanitizeHeaderValue(cfg.SMTPUser)
	}
	if fromAddr == "" {
		return fmt.Errorf("发件人邮箱 (SMTP From) 不能为空")
	}
	parsedFrom, err := mail.ParseAddress(fromAddr)
	if err != nil {
		return fmt.Errorf("无效的发件人邮箱地址 %q: %w", fromAddr, err)
	}
	fromAddr = parsedFrom.Address

	encodedSubject := mime.QEncoding.Encode("utf-8", sanitizeHeaderValue(subject))
	var msg strings.Builder
	msg.WriteString(fmt.Sprintf("From: NetFlow Pro <%s>\r\n", fromAddr))
	msg.WriteString(fmt.Sprintf("To: %s\r\n", strings.Join(recipients, ", ")))
	msg.WriteString(fmt.Sprintf("Subject: %s\r\n", encodedSubject))
	msg.WriteString(fmt.Sprintf("Date: %s\r\n", time.Now().Format(time.RFC1123Z)))
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
	msg.WriteString("\r\n")
	msg.WriteString(htmlBody)

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := &net.Dialer{Timeout: 8 * time.Second}

	var conn net.Conn
	if tlsMode == "ssl" {
		tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsCfg}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("连接 SMTP 服务器 %s 失败: %w", addr, err)
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("初始化 SMTP 客户端失败: %w", err)
	}
	defer func() { _ = client.Close() }()

	if tlsMode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return fmt.Errorf("SMTP 服务器 %s 不支持 STARTTLS，请调整加密模式", addr)
		}
		if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("SMTP STARTTLS 握手失败: %w", err)
		}
	}

	user := strings.TrimSpace(cfg.SMTPUser)
	if user != "" && cfg.SMTPPassword != "" {
		auth := selectSMTPAuth(tlsMode, user, cfg.SMTPPassword, host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP 身份认证失败: %w", err)
		}
	}

	if err := client.Mail(fromAddr); err != nil {
		return fmt.Errorf("SMTP MAIL FROM 失败: %w", err)
	}
	for _, rcpt := range recipients {
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("SMTP RCPT TO %s 失败: %w", rcpt, err)
		}
	}
	wc, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA 指令失败: %w", err)
	}
	if _, err := wc.Write([]byte(msg.String())); err != nil {
		_ = wc.Close()
		return fmt.Errorf("写入邮件内容失败: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("提交邮件数据失败: %w", err)
	}
	_ = client.Quit()
	return nil
}
