package alert

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/smtp"
	"strings"
	"sync"
	"testing"
	"time"

	"flow-analytics-backend/internal/model"
)

func TestEvaluateThresholds(t *testing.T) {
	sev, thresh, hit := evaluateThresholds(91.5, 70, 85, SeverityHigh)
	if !hit || sev != SeverityCritical || thresh != 85 {
		t.Fatalf("expected CRITICAL@85, got hit=%v sev=%s thresh=%v", hit, sev, thresh)
	}

	sev, thresh, hit = evaluateThresholds(75.0, 70, 85, SeverityHigh)
	if !hit || sev != SeverityHigh || thresh != 70 {
		t.Fatalf("expected HIGH@70, got hit=%v sev=%s thresh=%v", hit, sev, thresh)
	}

	_, _, hit = evaluateThresholds(65.0, 70, 85, SeverityHigh)
	if hit {
		t.Fatalf("expected no alert below warning threshold")
	}
}

func TestAlertLifecycleAckResolveAndSummary(t *testing.T) {
	e := NewEngine(nil, nil, "")
	e.eventsByKey["k1"] = &model.AlertEvent{
		ID:       "ALT-1",
		DedupKey: "k1",
		Type:     "BANDWIDTH_UTILIZATION",
		Severity: SeverityCritical,
		Status:   "OPEN",
		Title:    "Line High",
		LastSeen: "2026-12-18 14:00:00",
	}
	e.eventsByKey["k2"] = &model.AlertEvent{
		ID:       "ALT-2",
		DedupKey: "k2",
		Type:     "PORT_SCAN_ATTACK",
		Severity: SeverityHigh,
		Status:   "OPEN",
		Title:    "Port Scan",
		LastSeen: "2026-12-18 13:59:00",
	}

	sum := e.GetAlertSummary("ALL")
	if sum.TotalActive != 2 || sum.CriticalCount != 1 || sum.HighCount != 1 {
		t.Fatalf("unexpected initial summary: %+v", sum)
	}

	updated, err := e.UpdateAlertStatus(context.Background(), "ALT-1", "ACKED", "admin", "正在联系用户限流")
	if err != nil || updated.Status != "ACKED" || updated.AckedBy != "admin" {
		t.Fatalf("ack failed: err=%v ev=%+v", err, updated)
	}

	sumAfterAck := e.GetAlertSummary("OPEN")
	if len(sumAfterAck.Events) != 1 || sumAfterAck.AckedCount != 1 {
		t.Fatalf("unexpected OPEN filter after ack: %+v", sumAfterAck)
	}

	updated, err = e.UpdateAlertStatus(context.Background(), "ALT-1", "RESOLVED", "admin", "已限流")
	if err != nil || updated.Status != "RESOLVED" || updated.ResolvedAt == "" {
		t.Fatalf("resolve failed: err=%v ev=%+v", err, updated)
	}

	sumAfterResolve := e.GetAlertSummary("ALL")
	if sumAfterResolve.TotalActive != 1 || sumAfterResolve.ResolvedCount != 1 {
		t.Fatalf("unexpected summary after resolve: %+v", sumAfterResolve)
	}
}

func TestWebhookPayloadChannels(t *testing.T) {
	var receivedBody map[string]interface{}
	var receivedAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&receivedBody)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	defer srv.Close()

	ev := model.AlertEvent{
		ID:             "ALT-TEST",
		RuleName:       "线路高带宽利用率告警",
		Type:           "BANDWIDTH_UTILIZATION",
		Severity:       SeverityCritical,
		Status:         "OPEN",
		DeviceName:     "FG-200F",
		ExporterIP:     "10.23.251.238",
		IfName:         "port1 (WAN1)",
		MetricValue:    92.3,
		ThresholdValue: 85,
		Unit:           "%",
		Description:    "WAN1 利用率达 92.3%",
		LastSeen:       "2026-12-18 14:15:00",
		HitCount:       1,
		TopInternalIPs: []model.TopInternalIPItem{
			{IP: "10.40.6.86", Hostname: "build-srv01", SubnetName: "研发网段", FormattedRate: "620.50 Mbps", SharePct: 68.4, TopPeersSummary: "-> 52.114.209.200:443"},
		},
	}

	// 1. WeCom channel
	err := SendWebhookNotification(context.Background(), model.NotifySettings{
		Enabled:    true,
		Channel:    "wecom",
		WebhookURL: srv.URL,
	}, ev, false)
	if err != nil {
		t.Fatalf("wecom webhook failed: %v", err)
	}
	if receivedBody["msgtype"] != "markdown" {
		t.Fatalf("expected wecom markdown payload, got %+v", receivedBody)
	}
	mdMap := receivedBody["markdown"].(map[string]interface{})
	if !strings.Contains(mdMap["content"].(string), "10.40.6.86") {
		t.Fatalf("expected top internal IP in wecom markdown: %s", mdMap["content"])
	}

	// 2. Generic webhook with Bearer secret
	receivedBody = nil
	err = SendWebhookNotification(context.Background(), model.NotifySettings{
		Enabled:       true,
		Channel:       "webhook",
		WebhookURL:    srv.URL,
		WebhookSecret: "tok-123",
	}, ev, true)
	if err != nil {
		t.Fatalf("generic webhook failed: %v", err)
	}
	if receivedAuth != "Bearer tok-123" || receivedBody["event_type"] != "alert.resolved" {
		t.Fatalf("unexpected generic webhook auth/payload: auth=%q body=%+v", receivedAuth, receivedBody)
	}
}

func TestResolveClearedEvents_LocalTimezone(t *testing.T) {
	e := NewEngine(nil, nil, "")
	now := time.Now()
	e.eventsByKey["stale"] = &model.AlertEvent{
		ID:       "ALT-STALE",
		DedupKey: "stale",
		Status:   "OPEN",
		Title:    "Old Stale Alert",
		LastSeen: now.Add(-60 * time.Second).Format("2006-01-02 15:04:05"),
	}
	e.eventsByKey["fresh"] = &model.AlertEvent{
		ID:       "ALT-FRESH",
		DedupKey: "fresh",
		Status:   "OPEN",
		Title:    "Fresh Grace Alert",
		LastSeen: now.Add(-10 * time.Second).Format("2006-01-02 15:04:05"),
	}

	e.resolveClearedEvents(context.Background(), map[string]bool{})

	sum := e.GetAlertSummary("ALL")
	if sum.ResolvedCount != 1 || sum.TotalActive != 1 {
		t.Fatalf("expected 1 stale resolved and 1 fresh remaining active in grace period, got %+v", sum)
	}
}

func startMockSMTPServer(t *testing.T) (host string, port int, getCaptured func() (rcpts []string, body string), closeFn func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to start mock SMTP: %v", err)
	}
	tcpAddr := ln.Addr().(*net.TCPAddr)
	var mu sync.Mutex
	var rcpts []string
	var dataBuf strings.Builder
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				_, _ = c.Write([]byte("220 mock.smtp ESMTP ready\r\n"))
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					trimmed := strings.TrimSpace(line)
					upper := strings.ToUpper(trimmed)
					switch {
					case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
						_, _ = c.Write([]byte("250-mock.smtp\r\n250 OK\r\n"))
					case strings.HasPrefix(upper, "MAIL FROM:"):
						_, _ = c.Write([]byte("250 OK\r\n"))
					case strings.HasPrefix(upper, "RCPT TO:"):
						mu.Lock()
						rcpts = append(rcpts, trimmed)
						mu.Unlock()
						_, _ = c.Write([]byte("250 OK\r\n"))
					case upper == "DATA":
						_, _ = c.Write([]byte("354 Start mail input\r\n"))
						for {
							dl, derr := r.ReadString('\n')
							if derr != nil {
								return
							}
							if strings.TrimSpace(dl) == "." {
								break
							}
							mu.Lock()
							dataBuf.WriteString(dl)
							mu.Unlock()
						}
						_, _ = c.Write([]byte("250 Queued\r\n"))
					case upper == "QUIT":
						_, _ = c.Write([]byte("221 Bye\r\n"))
						return
					default:
						_, _ = c.Write([]byte("250 OK\r\n"))
					}
				}
			}(conn)
		}
	}()

	return "127.0.0.1", tcpAddr.Port, func() ([]string, string) {
		mu.Lock()
		defer mu.Unlock()
		cp := make([]string, len(rcpts))
		copy(cp, rcpts)
		return cp, dataBuf.String()
	}, func() {
		_ = ln.Close()
		wg.Wait()
	}
}

func TestSendEmailNotification_LocalSMTP(t *testing.T) {
	host, port, getCaptured, closeFn := startMockSMTPServer(t)
	defer closeFn()

	ev := model.AlertEvent{
		ID:             "ALT-MAIL-1",
		RuleName:       "出口带宽超限",
		Type:           "BANDWIDTH_UTILIZATION",
		Severity:       SeverityCritical,
		Status:         "OPEN",
		DeviceName:     "Core-FW-01",
		ExporterIP:     "10.3.255.254",
		IfName:         "port11",
		Title:          "出口带宽告警 <script>alert(1)</script>",
		Description:    "利用率 91.5%",
		MetricValue:    91.5,
		ThresholdValue: 85,
		Unit:           "%",
		LastSeen:       "2026-12-21 10:00:00",
		HitCount:       2,
		TopInternalIPs: []model.TopInternalIPItem{
			{IP: "10.40.6.86", Hostname: "eda01", SubnetName: "研发网段", FormattedRate: "450.20 Mbps", SharePct: 52.3},
		},
	}

	err := SendEmailNotification(context.Background(), model.NotifySettings{
		EmailEnabled: true,
		SMTPHost:     host,
		SMTPPort:     port,
		SMTPTLS:      "none",
		SMTPFrom:     "netflow@example.com",
		EmailTo:      "ops@example.com; noc@example.com, ops@example.com",
	}, ev, false)
	if err != nil {
		t.Fatalf("SendEmailNotification failed: %v", err)
	}

	rcpts, raw := getCaptured()
	if len(rcpts) != 2 {
		t.Fatalf("expected 2 deduplicated recipients, got %v", rcpts)
	}
	parts := strings.SplitN(raw, "\r\n\r\n", 2)
	if len(parts) != 2 {
		t.Fatalf("expected RFC 2822 header/body separator, got:\n%s", raw)
	}
	headers, body := parts[0], parts[1]
	if !strings.Contains(headers, "Subject: =?utf-8?q?") {
		t.Fatalf("expected RFC 2047 UTF-8 encoded subject, got:\n%s", headers)
	}
	if strings.Contains(body, "<script>alert(1)</script>") || !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatalf("expected HTML escaping of malicious script tag in body, got:\n%s", body)
	}
	if !strings.Contains(body, "10.40.6.86") || !strings.Contains(body, "450.20 Mbps") {
		t.Fatalf("expected top internal IP details in HTML body, got:\n%s", body)
	}

	if err := SendEmailNotification(context.Background(), model.NotifySettings{
		EmailEnabled: true,
		SMTPHost:     host,
		SMTPPort:     port,
		SMTPTLS:      "none",
		SMTPFrom:     "netflow@example.com",
		EmailTo:      "not-an-email",
	}, ev, false); err == nil {
		t.Fatal("expected error for invalid recipient address")
	}
}

func TestSelectSMTPAuth_UnencryptedRelayAndStrictTLS(t *testing.T) {
	// tlsMode="none" allows non-localhost AUTH PLAIN (e.g. internal relays without STARTTLS)
	plainAuth := selectSMTPAuth("none", "svc@example.com", "secret", "198.51.100.10")
	mech, resp, err := plainAuth.Start(&smtp.ServerInfo{Name: "198.51.100.10", TLS: false, Auth: []string{"PLAIN", "LOGIN"}})
	if err != nil {
		t.Fatalf("expected PLAIN auth to work in tls_mode=none, got: %v", err)
	}
	if mech != "PLAIN" || string(resp) != "\x00svc@example.com\x00secret" {
		t.Fatalf("unexpected PLAIN payload: mech=%q resp=%q", mech, string(resp))
	}

	// tlsMode="none" also handles LOGIN-only relays
	loginAuth := selectSMTPAuth("none", "svc@example.com", "secret", "198.51.100.10")
	mech, resp, err = loginAuth.Start(&smtp.ServerInfo{Name: "198.51.100.10", TLS: false, Auth: []string{"LOGIN"}})
	if err != nil || mech != "LOGIN" || resp != nil {
		t.Fatalf("unexpected LOGIN Start result: mech=%q resp=%v err=%v", mech, resp, err)
	}
	if u, err := loginAuth.Next([]byte("Username:"), true); err != nil || string(u) != "svc@example.com" {
		t.Fatalf("unexpected LOGIN username response: %q err=%v", string(u), err)
	}
	if p, err := loginAuth.Next([]byte("Password:"), true); err != nil || string(p) != "secret" {
		t.Fatalf("unexpected LOGIN password response: %q err=%v", string(p), err)
	}

	// tlsMode="starttls"/"ssl" must still reject unencrypted non-localhost connections via stdlib smtp.PlainAuth
	strictAuth := selectSMTPAuth("starttls", "svc@example.com", "secret", "198.51.100.10")
	if _, _, err := strictAuth.Start(&smtp.ServerInfo{Name: "198.51.100.10", TLS: false, Auth: []string{"PLAIN"}}); err == nil {
		t.Fatal("expected starttls mode to reject unencrypted non-localhost auth")
	}
}

func TestSendAlertNotifications_WebhookAndEmailParallel(t *testing.T) {
	var webhookHit bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	host, port, getCaptured, closeFn := startMockSMTPServer(t)
	defer closeFn()

	cfg := model.NotifySettings{
		Enabled:      true,
		Channel:      "webhook",
		WebhookURL:   srv.URL,
		EmailEnabled: true,
		SMTPHost:     host,
		SMTPPort:     port,
		SMTPTLS:      "none",
		SMTPFrom:     "netflow@example.com",
		EmailTo:      "oncall@example.com",
	}
	if !HasActiveChannel(cfg) {
		t.Fatal("expected HasActiveChannel=true")
	}
	// 1. Non-CRITICAL (HIGH) alert: Webhook fires, email must NOT fire
	highEv := model.AlertEvent{
		ID:       "ALT-HIGH",
		Title:    "高等级告警测试",
		Severity: SeverityHigh,
		Status:   "OPEN",
		LastSeen: "2026-12-21 10:04:00",
	}
	if err := SendAlertNotifications(context.Background(), cfg, highEv, false); err != nil {
		t.Fatalf("SendAlertNotifications(HIGH) failed: %v", err)
	}
	rcptsHigh, _ := getCaptured()
	if !webhookHit || len(rcptsHigh) != 0 {
		t.Fatalf("expected HIGH to hit webhook only and skip email: webhookHit=%v rcpts=%v", webhookHit, rcptsHigh)
	}

	// 2. CRITICAL alert: both Webhook and email must fire
	webhookHit = false
	err := SendAlertNotifications(context.Background(), cfg, model.AlertEvent{
		ID:       "ALT-BOTH",
		Title:    "双渠道告警测试",
		Severity: SeverityCritical,
		Status:   "OPEN",
		LastSeen: "2026-12-21 10:05:00",
	}, true)
	if err != nil {
		t.Fatalf("SendAlertNotifications(CRITICAL) failed: %v", err)
	}
	rcpts, raw := getCaptured()
	if !webhookHit || len(rcpts) != 1 || !strings.Contains(raw, "#059669") {
		t.Fatalf("expected both webhook and green recovery email sent: webhookHit=%v rcpts=%v", webhookHit, rcpts)
	}
}

func TestPortScanAlertEvent_ExternalAndInternalTargets(t *testing.T) {
	rule := model.AlertRule{
		ID:                "builtin-port-scan",
		Name:              "单源端口扫描告警",
		RuleType:          "PORT_SCAN_ATTACK",
		WarningThreshold:  100,
		CriticalThreshold: 250,
	}

	// External scanner targeting internal host (RFC 5737 public src -> RFC 1918 victim)
	extHit := model.PortScanSourceHit{
		SrcIP:        "203.0.113.55",
		ScannedPorts: 126,
		TargetCount:  1,
		FlowCount:    133,
		TotalBytes:   962690,
		ExporterIP:   "198.51.100.1",
		Targets: []model.PortScanTarget{
			{TargetIP: "10.0.1.25", ScannedPorts: 126, FlowCount: 133, TotalBytes: 962690, SamplePorts: []string{"TCP/22", "TCP/80", "TCP/443", "TCP/445"}},
		},
	}
	extEv := buildPortScanAlertEvent(rule, extHit, "k-ext", SeverityHigh, 100, nil)
	if !strings.Contains(extEv.Title, "外部扫描告警") || extEv.Metrics["scan_scope"] != "external" {
		t.Fatalf("unexpected external scan event header: title=%q scope=%v", extEv.Title, extEv.Metrics["scan_scope"])
	}
	if !strings.Contains(extEv.Description, "10.0.1.25") || !strings.Contains(extEv.Description, "TCP/445") {
		t.Fatalf("expected target IP and sampled ports in description, got: %s", extEv.Description)
	}
	if len(extEv.TopInternalIPs) != 1 || extEv.TopInternalIPs[0].IP != "10.0.1.25" {
		t.Fatalf("external scan should attribute internal victim target, got: %+v", extEv.TopInternalIPs)
	}

	// Round-trip through JSON to verify notifier extraction from persisted metrics_json
	rawMetrics, _ := json.Marshal(extEv.Metrics)
	var decoded map[string]interface{}
	_ = json.Unmarshal(rawMetrics, &decoded)
	extEv.Metrics = decoded
	_, md := formatAlertMarkdown(extEv, false)
	_, htmlBody := formatAlertHTML(extEv, false)
	if !strings.Contains(md, "10.0.1.25") || !strings.Contains(md, "TCP/22") || !strings.Contains(htmlBody, "TCP/445") {
		t.Fatalf("expected targets and ports in both markdown and HTML notifications:\nmd=%s\nhtml=%s", md, htmlBody)
	}

	// Internal scanner
	intHit := model.PortScanSourceHit{
		SrcIP:        "10.0.2.44",
		ScannedPorts: 320,
		TargetCount:  2,
		FlowCount:    410,
		TotalBytes:   68662,
		ExporterIP:   "198.51.100.1",
		Targets: []model.PortScanTarget{
			{TargetIP: "10.0.3.10", ScannedPorts: 320, FlowCount: 350, SamplePorts: []string{"TCP/135", "TCP/445"}},
			{TargetIP: "10.0.3.11", ScannedPorts: 110, FlowCount: 60, SamplePorts: []string{"TCP/22"}},
		},
	}
	intEv := buildPortScanAlertEvent(rule, intHit, "k-int", SeverityCritical, 250, nil)
	if !strings.Contains(intEv.Title, "内部扫描告警") || intEv.Metrics["scan_scope"] != "internal" {
		t.Fatalf("unexpected internal scan event header: title=%q scope=%v", intEv.Title, intEv.Metrics["scan_scope"])
	}
	if len(intEv.TopInternalIPs) != 1 || intEv.TopInternalIPs[0].IP != "10.0.2.44" {
		t.Fatalf("internal scan should list scanner source IP in TopInternalIPs, got: %+v", intEv.TopInternalIPs)
	}
	if !strings.Contains(intEv.Description, "10.0.3.10") || !strings.Contains(intEv.Description, "10.0.3.11") {
		t.Fatalf("expected both victim IPs in internal scan description, got: %s", intEv.Description)
	}
}

func TestBatch1SecurityAlertEventsAndNotifications(t *testing.T) {
	// 1. Host sweep (internal horizontal SMB spread)
	sweepRule := model.AlertRule{ID: "builtin-host-sweep", Name: "水平扫主机告警", RuleType: "HOST_SWEEP_SCAN", WarningThreshold: 20, CriticalThreshold: 50}
	sweepEv := buildHostSweepAlertEvent(sweepRule, model.HostSweepHit{
		SrcIP: "10.0.5.10", Proto: 6, DstPort: 445, TargetCount: 25, FlowCount: 120, TotalBytes: 20480, ExporterIP: "198.51.100.1",
		Targets: []model.PortScanTarget{{TargetIP: "10.0.5.21", ScannedPorts: 1, SamplePorts: []string{"TCP/445"}}},
	}, "sw-1", SeverityHigh, 20, nil)
	if !strings.Contains(sweepEv.Title, "内部水平扫描告警") || sweepEv.Metrics["port_label"] != "TCP/445" {
		t.Fatalf("unexpected sweep event: %+v", sweepEv)
	}
	raw, _ := json.Marshal(sweepEv.Metrics)
	_ = json.Unmarshal(raw, &sweepEv.Metrics)
	_, swMD := formatAlertMarkdown(sweepEv, false)
	_, swHTML := formatAlertHTML(sweepEv, false)
	if !strings.Contains(swMD, "水平扫描目标主机与端口") || !strings.Contains(swHTML, "10.0.5.21") {
		t.Fatalf("missing sweep targets in notifications:\nmd=%s\nhtml=%s", swMD, swHTML)
	}

	// 2. High-risk public exposure (bidirectional confirmed)
	expRule := model.AlertRule{ID: "builtin-exposure-risk", Name: "违规公网暴露告警", RuleType: "EXPOSURE_HIGH_RISK", WarningThreshold: 1, CriticalThreshold: 3}
	expEv := buildExposureAlertEvent(expRule, model.ExposureHit{
		DstIP: "10.0.10.8", DstPort: 3389, Proto: 6, ExternalSrcCount: 2, FlowCount: 18, TotalBytes: 51200, RevPackets: 94, ExporterIP: "198.51.100.1",
		SampleSrcIPs: []string{"203.0.113.10", "203.0.113.20"},
	}, "ex-1", SeverityHigh, 1, nil)
	raw, _ = json.Marshal(expEv.Metrics)
	_ = json.Unmarshal(raw, &expEv.Metrics)
	_, exMD := formatAlertMarkdown(expEv, false)
	_, exHTML := formatAlertHTML(expEv, false)
	if !strings.Contains(exMD, "203.0.113.10") || !strings.Contains(exHTML, "203.0.113.20") || !strings.Contains(expEv.Description, "TCP/3389") {
		t.Fatalf("missing exposure details:\ndesc=%s\nmd=%s\nhtml=%s", expEv.Description, exMD, exHTML)
	}

	// 3. Exfiltration upload (outbound ratio >= 2x)
	exfRule := model.AlertRule{ID: "builtin-exfil-upload", Name: "异常公网上传告警", RuleType: "EXFILTRATION_UPLOAD", WarningThreshold: 1024, CriticalThreshold: 4096}
	exfEv := buildExfiltrationAlertEvent(exfRule, model.ExfiltrationHit{
		SrcIP: "10.0.6.42", UploadBytes: 2 * 1024 * 1024 * 1024, DownloadBytes: 200 * 1024 * 1024, Ratio: 10.24, ExtPeerCount: 3, FlowCount: 420, ExporterIP: "198.51.100.1",
		TopPeers: []model.ExfilPeerItem{{IP: "198.51.100.77", Bytes: 1500 * 1024 * 1024, Flows: 300}},
	}, "ef-1", SeverityHigh, 1024, nil)
	raw, _ = json.Marshal(exfEv.Metrics)
	_ = json.Unmarshal(raw, &exfEv.Metrics)
	_, efMD := formatAlertMarkdown(exfEv, false)
	_, efHTML := formatAlertHTML(exfEv, false)
	if !strings.Contains(efMD, "198.51.100.77") || !strings.Contains(efHTML, "Top 外发公网目的 IP") {
		t.Fatalf("missing exfil peer details:\nmd=%s\nhtml=%s", efMD, efHTML)
	}

	// 4. Flood & ICMP tunnel signals
	flRule := model.AlertRule{ID: "builtin-flood-tunnel", Name: "DDoS与ICMP隧道告警", RuleType: "FLOOD_OR_TUNNEL", WarningThreshold: 5000, CriticalThreshold: 20000}
	synEv := buildFloodTunnelAlertEvent(flRule, model.FloodTunnelHit{
		SignalKind: "SYN_FLOOD", DstIP: "10.0.10.5", Port: 443, Proto: 6, Packets: 12000, Bytes: 720000, AvgPktBytes: 60, FlowCount: 4000, ExporterIP: "198.51.100.1",
	}, "fl-syn", SeverityHigh, 5000, nil)
	ampEv := buildFloodTunnelAlertEvent(flRule, model.FloodTunnelHit{
		SignalKind: "UDP_AMPLIFICATION", DstIP: "10.0.10.6", Port: 53, Proto: 17, Packets: 25000, Bytes: 25000000, AvgPktBytes: 1000, FlowCount: 500, ExporterIP: "198.51.100.1",
	}, "fl-amp", SeverityCritical, 20000, nil)
	icmpEv := buildFloodTunnelAlertEvent(flRule, model.FloodTunnelHit{
		SignalKind: "ICMP_TUNNEL", SrcIP: "10.0.10.9", DstIP: "203.0.113.99", Proto: 1, Packets: 650, Bytes: 650000, AvgPktBytes: 1000, FlowCount: 12, ExporterIP: "198.51.100.1",
	}, "fl-icmp", SeverityHigh, 500, nil)
	if !strings.Contains(synEv.Title, "SYN Flood") || !strings.Contains(ampEv.Title, "UDP 反射放大") || !strings.Contains(icmpEv.Title, "ICMP 隧道") {
		t.Fatalf("unexpected flood/tunnel titles: %q | %q | %q", synEv.Title, ampEv.Title, icmpEv.Title)
	}
	if len(icmpEv.TopInternalIPs) != 1 || icmpEv.TopInternalIPs[0].IP != "10.0.10.9" {
		t.Fatalf("expected internal ICMP source attributed, got %+v", icmpEv.TopInternalIPs)
	}
}

func TestParseDFMaxUsagePctAndDeepLink(t *testing.T) {
	dfOut := `Filesystem      Size  Used Avail Use% Mounted on
/dev/mapper/rl-root  89G   45G   44G  51% /
/dev/sdb1           500G  425G   75G  85% /var/lib/clickhouse`
	pct, mount, detail := parseDFMaxUsagePct(dfOut)
	if pct != 85 || mount != "/var/lib/clickhouse" || !strings.Contains(detail, "425G") {
		t.Fatalf("unexpected df parse result: pct=%v mount=%q detail=%q", pct, mount, detail)
	}

	ev := model.AlertEvent{
		Type:     "EXFILTRATION_UPLOAD",
		Severity: SeverityHigh,
		Source:   "10.0.6.42",
		Title:    "异常外发",
		LastSeen: "2026-12-22 15:10:00",
	}
	link := buildInspectorDeepLink("http://netflow.example.com:8080/", ev)
	if link != "http://netflow.example.com:8080/#/alerts?ip=10.0.6.42&range=6h" {
		t.Fatalf("unexpected deep link: %q", link)
	}
	_, md := formatAlertMarkdownWithLink(ev, false, "http://netflow.example.com:8080")
	_, htmlBody := formatAlertHTMLWithLink(ev, false, "http://netflow.example.com:8080")
	if !strings.Contains(md, "ip=10.0.6.42") || !strings.Contains(htmlBody, "直达 IP 流量画像排查") {
		t.Fatalf("expected deep link in markdown & html:\nmd=%s\nhtml=%s", md, htmlBody)
	}
	if bad := buildInspectorDeepLink("javascript:alert(1)", ev); bad != "" {
		t.Fatalf("unsafe scheme must be rejected, got %q", bad)
	}
}

func TestResolveIgnoredAlerts_PlainAndCIDR(t *testing.T) {
	eng := NewEngine(nil, nil, "")
	eng.eventsByKey["r1|10.0.6.241"] = &model.AlertEvent{ID: "A1", DedupKey: "r1|10.0.6.241", RuleID: "r1", Status: "OPEN", Source: "10.0.6.241"}
	eng.eventsByKey["r1|10.0.6.99"] = &model.AlertEvent{ID: "A2", DedupKey: "r1|10.0.6.99", RuleID: "r1", Status: "OPEN", Source: "10.0.6.99"}
	eng.eventsByKey["r2|10.0.6.241"] = &model.AlertEvent{ID: "A3", DedupKey: "r2|10.0.6.241", RuleID: "r2", Status: "OPEN", Source: "10.0.6.241"}

	// Plain IP without /32 must immediately resolve matching OPEN alert in same rule only
	if n := eng.ResolveIgnoredAlerts(context.Background(), "r1", "10.0.6.241", "admin"); n != 1 {
		t.Fatalf("expected 1 resolved alert, got %d", n)
	}
	if eng.eventsByKey["RESOLVED:A1"] == nil || eng.eventsByKey["RESOLVED:A1"].Status != "RESOLVED" {
		t.Fatal("expected A1 to be moved to RESOLVED immediately")
	}
	if eng.eventsByKey["r1|10.0.6.99"] == nil || eng.eventsByKey["r2|10.0.6.241"] == nil {
		t.Fatal("unrelated alerts must remain OPEN")
	}
}

func TestEmailCenter_ConditionsGroupsSilenceAndTemplate(t *testing.T) {
	now := time.Now()
	evHigh := model.AlertEvent{ID: "E1", Type: "EXFILTRATION_UPLOAD", Severity: SeverityHigh, Source: "10.0.2.15", ExporterIP: "198.51.100.1", Title: "<script>alert(1)</script>外发"}
	evCrit := model.AlertEvent{ID: "E2", Type: "EXFILTRATION_UPLOAD", Severity: SeverityCritical, Source: "10.0.2.15", ExporterIP: "198.51.100.1", Title: "<script>alert(1)</script>外发", Description: "上传 5GB", MetricValue: 5120, ThresholdValue: 4096, Unit: "MB", HitCount: 2, LastSeen: now.Format("2006-01-02 15:04:05")}

	// 1. Conditions
	cond := model.EmailConditions{Enabled: true, Severities: []string{"CRITICAL"}, RuleTypes: []string{"EXFILTRATION_UPLOAD"}}
	if MatchEmailConditions(cond, evHigh) || !MatchEmailConditions(cond, evCrit) {
		t.Fatal("expected only CRITICAL EXFILTRATION_UPLOAD to match conditions")
	}

	// 2. Groups routing with dedup and optional per-group severity override
	groups := []model.EmailNotifyGroup{
		{ID: "g1", Name: "核心组", Recipients: "a@example.com, b@example.com", Enabled: true},
		{ID: "g2", Name: "高危值班", Recipients: "b@example.com; c@example.com", Severities: []string{"HIGH"}, Enabled: true},
		{ID: "g3", Name: "停用组", Recipients: "d@example.com", Enabled: false},
	}
	rcptsCrit, grpCrit := ResolveEmailRecipients(groups, "", evCrit)
	if len(rcptsCrit) != 2 || len(grpCrit) != 1 || grpCrit[0] != "核心组" {
		t.Fatalf("unexpected CRITICAL recipients: rcpts=%v groups=%v", rcptsCrit, grpCrit)
	}
	rcptsHigh, _ := ResolveEmailRecipients(groups, "", evHigh)
	if len(rcptsHigh) != 3 {
		t.Fatalf("expected 3 deduplicated recipients for HIGH, got %v", rcptsHigh)
	}

	// 3. Silence matching (time window + CIDR)
	silences := []model.AlertSilence{
		{
			ID: "s1", Name: "维护窗口", RuleType: "EXFILTRATION_UPLOAD", SourceCIDR: "10.0.2.0/24",
			StartsAt: now.Add(-10 * time.Minute).Format("2006-01-02 15:04:05"),
			EndsAt:   now.Add(10 * time.Minute).Format("2006-01-02 15:04:05"),
			Enabled:  true,
		},
	}
	if MatchAlertSilence(silences, evCrit, now) == nil {
		t.Fatal("expected active silence rule to suppress matching alert")
	}
	if MatchAlertSilence(silences, evCrit, now.Add(30*time.Minute)) != nil {
		t.Fatal("expired silence rule must not match")
	}

	// 4. Template variable rendering with XSS escaping
	tpl := model.EmailTemplate{
		Name:       "自定义",
		EventKind:  "TRIGGER",
		SubjectTpl: "[{{.Severity}}] {{.Source}} - {{.MetricValue}}{{.Unit}}",
		BodyTpl:    "<p>{{.Title}}</p>{{.DeepLinkHTML}}",
		IsHTML:     true,
		Enabled:    true,
	}
	subj, body := RenderEmailTemplate(tpl, evCrit, false, "http://netflow.example.com:8080")
	if subj != "[CRITICAL] 10.0.2.15 - 5120.00MB" {
		t.Fatalf("unexpected subject: %q", subj)
	}
	if strings.Contains(body, "<script>") || !strings.Contains(body, "&lt;script&gt;") || !strings.Contains(body, "ip=10.0.2.15") {
		t.Fatalf("expected escaped HTML and deep link, got: %s", body)
	}
}

func TestStrategyLevelEmailRouting(t *testing.T) {
	globalCond := model.EmailConditions{
		Enabled:         true,
		Severities:      []string{"CRITICAL"},
		RuleTypes:       []string{"BANDWIDTH_UTILIZATION"},
		NotifyOnResolve: false,
	}
	evHigh := model.AlertEvent{ID: "H1", RuleID: "r-sec", Type: "HOST_SWEEP_SCAN", Severity: SeverityHigh, Source: "10.0.5.9"}
	evCrit := model.AlertEvent{ID: "C1", RuleID: "r-sec", Type: "HOST_SWEEP_SCAN", Severity: SeverityCritical, Source: "10.0.5.9"}

	// 1. Default rule without custom email fields inherits global defaults (CRITICAL + global RuleTypes + NotifyOnResolve=false)
	defaultRule := &model.AlertRule{ID: "r-default", EmailEnabled: true}
	if ok, _ := ShouldSendEmailForRule(defaultRule, globalCond, evHigh, false); ok {
		t.Fatal("default rule must inherit global CRITICAL filter")
	}
	if ok, _ := ShouldSendEmailForRule(defaultRule, globalCond, evCrit, false); ok {
		t.Fatal("default rule must inherit global RuleTypes filter")
	}

	// 2. Strategy with custom email conditions overrides level, recovery flag, and bypasses legacy global RuleTypes filter
	secRule := &model.AlertRule{
		ID:                      "r-sec",
		EmailEnabled:            true,
		EmailSeverities:         "CRITICAL,HIGH",
		EmailNotifyOnResolve:    "true",
		EmailGroupIDs:           "g-sec",
		EmailTemplateID:         "tpl-sec-trig",
		EmailRecoveryTemplateID: "tpl-sec-rec",
	}
	if ok, reason := ShouldSendEmailForRule(secRule, globalCond, evHigh, false); !ok {
		t.Fatalf("expected strategy HIGH condition to pass, got blocked: %s", reason)
	}
	if ok, reason := ShouldSendEmailForRule(secRule, globalCond, evHigh, true); !ok {
		t.Fatalf("expected strategy recovery override to pass, got blocked: %s", reason)
	}

	// 3. Strategy with EmailEnabled=false must never send email
	mutedRule := &model.AlertRule{ID: "r-muted", EmailEnabled: false, EmailSeverities: "CRITICAL,HIGH"}
	if ok, _ := ShouldSendEmailForRule(mutedRule, globalCond, evCrit, false); ok {
		t.Fatal("disabled rule email must not send")
	}

	// 4. Global kill-switch stops email even if rule enables it
	globalOff := globalCond
	globalOff.Enabled = false
	if ok, _ := ShouldSendEmailForRule(secRule, globalOff, evCrit, false); ok {
		t.Fatal("global kill-switch must stop email delivery")
	}

	// 5. Explicit group binding overrides group's own severity tag & excludes unbound groups
	groups := []model.EmailNotifyGroup{
		{ID: "g-noc", Name: "NOC组", Recipients: "noc@example.com", Enabled: true},
		{ID: "g-sec", Name: "安全组", Recipients: "sec@example.com", Severities: []string{"CRITICAL"}, Enabled: true},
		{ID: "g-off", Name: "停用安全组", Recipients: "off@example.com", Enabled: false},
	}
	rcpts, names := ResolveEmailRecipientsForRule(groups, "legacy@example.com", evHigh, secRule)
	if len(rcpts) != 1 || rcpts[0] != "sec@example.com" || len(names) != 1 || names[0] != "安全组" {
		t.Fatalf("expected only bound enabled group sec@example.com, got rcpts=%v names=%v", rcpts, names)
	}

	// 6. Explicit template binding for TRIGGER and RECOVERY (with fallback when disabled)
	tpls := []model.EmailTemplate{
		{ID: "tpl-default", Name: "默认触发", EventKind: "TRIGGER", Enabled: true},
		{ID: "tpl-sec-trig", Name: "安全触发", EventKind: "TRIGGER", Enabled: true},
		{ID: "tpl-sec-rec", Name: "安全恢复", EventKind: "RECOVERY", Enabled: true},
	}
	if got := SelectEmailTemplateForRule(tpls, "TRIGGER", secRule); got.ID != "tpl-sec-trig" {
		t.Fatalf("expected tpl-sec-trig, got %s", got.ID)
	}
	if got := SelectEmailTemplateForRule(tpls, "RECOVERY", secRule); got.ID != "tpl-sec-rec" {
		t.Fatalf("expected tpl-sec-rec, got %s", got.ID)
	}
	if got := SelectEmailTemplateForRule(tpls, "TRIGGER", defaultRule); got.ID != "tpl-default" {
		t.Fatalf("expected fallback tpl-default, got %s", got.ID)
	}
}

func TestRuleMatchesExporter_IncludeExcludeAndGroups(t *testing.T) {
	exporters := map[string]model.ExporterDevice{
		"198.51.100.1": {ExporterIP: "198.51.100.1", DeviceName: "FW-HQ", DeviceType: "Firewall", Location: "HQ"},
		"198.51.100.2": {ExporterIP: "198.51.100.2", DeviceName: "FW-BR", DeviceType: "Firewall", Location: "Branch"},
		"198.51.100.3": {ExporterIP: "198.51.100.3", DeviceName: "SW-HQ", DeviceType: "Switch", Location: "HQ"},
		"198.51.100.4": {ExporterIP: "198.51.100.4", DeviceName: "SW-LAB", DeviceType: "Switch", Location: "Lab"},
	}

	// 1. Empty include/exclude matches all devices (including unregistered exporters)
	if !RuleMatchesExporter(model.AlertRule{}, "198.51.100.99", exporters) {
		t.Fatal("empty rule must match all exporters")
	}

	// 2. Match device group (type:Firewall) OR specific IP (198.51.100.3)
	rInc := model.AlertRule{MatchDeviceGroups: "type:Firewall", ExporterIP: "198.51.100.3"}
	if !RuleMatchesExporter(rInc, "198.51.100.1", exporters) ||
		!RuleMatchesExporter(rInc, "198.51.100.2", exporters) ||
		!RuleMatchesExporter(rInc, "198.51.100.3", exporters) ||
		RuleMatchesExporter(rInc, "198.51.100.4", exporters) {
		t.Fatal("unexpected include match result for type:Firewall OR 198.51.100.3")
	}

	// 3. Match location:HQ AND exclude specific IP (exclude always wins)
	rExcIP := model.AlertRule{MatchDeviceGroups: "location:HQ", ExcludeExporterIPs: "198.51.100.3"}
	if !RuleMatchesExporter(rExcIP, "198.51.100.1", exporters) ||
		RuleMatchesExporter(rExcIP, "198.51.100.3", exporters) ||
		RuleMatchesExporter(rExcIP, "198.51.100.2", exporters) {
		t.Fatal("exclude IP must override include location:HQ")
	}

	// 4. All devices EXCEPT excluded group (type:Switch) and excluded location:Branch
	rExcGrp := model.AlertRule{ExcludeDeviceGroups: "type:Switch,location:Branch"}
	if !RuleMatchesExporter(rExcGrp, "198.51.100.1", exporters) ||
		RuleMatchesExporter(rExcGrp, "198.51.100.2", exporters) ||
		RuleMatchesExporter(rExcGrp, "198.51.100.3", exporters) ||
		RuleMatchesExporter(rExcGrp, "198.51.100.4", exporters) {
		t.Fatal("exclude groups must filter out matching types/locations")
	}
}

func TestBuildHostSweepAlertEvent_TargetSubnets(t *testing.T) {
	rule := model.AlertRule{ID: "builtin-host-sweep", Name: "水平扫描", RuleType: "HOST_SWEEP_SCAN"}
	hit := model.HostSweepHit{
		SrcIP:       "10.0.10.64",
		Proto:       6,
		DstPort:     22,
		TargetCount: 254,
		FlowCount:   257,
		TotalBytes:  13728,
		ExporterIP:  "198.51.100.1",
		TargetSubnets: []model.SubnetHit{
			{Subnet: "192.0.2.0/24", HostCount: 200},
			{Subnet: "198.51.100.0/24", HostCount: 54},
		},
	}
	ev := buildHostSweepAlertEvent(rule, hit, "k", SeverityCritical, 50, nil)
	if !strings.Contains(ev.Description, "192.0.2.0/24 (200 台)") || !strings.Contains(ev.Description, "198.51.100.0/24 (54 台)") {
		t.Fatalf("expected subnet breakdown in description, got: %s", ev.Description)
	}
	if ev.Metrics["dst_port"] != uint16(22) || ev.Metrics["proto"] != "tcp" {
		t.Fatalf("expected proto/dst_port metrics, got: %#v", ev.Metrics)
	}
	subs, ok := ev.Metrics["target_subnets"].([]model.SubnetHit)
	if !ok || len(subs) != 2 {
		t.Fatalf("expected 2 target_subnets in metrics, got: %#v", ev.Metrics["target_subnets"])
	}
}
