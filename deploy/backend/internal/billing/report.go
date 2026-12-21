package billing

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"flow-analytics-backend/internal/model"
)

func safeCSVCell(val string) string {
	if len(val) > 0 && (val[0] == '=' || val[0] == '+' || val[0] == '-' || val[0] == '@') {
		return "'" + val
	}
	return val
}

// ExportCSV builds a UTF-8 BOM CSV spreadsheet for the billing report.
func ExportCSV(rep *model.BillingReportResponse) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{
		"排名", "计费分组对象", "所属部门/Tenant", "机房/Site",
		"包含网段 (CIDRs)", "有效5分钟采样点数", "95峰值带宽(Mbps)",
		"最大峰值(Mbps)", "平均速率(Mbps)", "额度利用率(%)",
		"周期累计流量", "累计字节(Bytes)", "计费周期",
	})
	for _, r := range rep.Rows {
		_ = w.Write([]string{
			strconv.Itoa(r.Rank),
			safeCSVCell(r.GroupKey),
			safeCSVCell(r.Department),
			safeCSVCell(r.Site),
			safeCSVCell(r.SubnetsSummary),
			strconv.FormatUint(r.SampleBuckets, 10),
			fmt.Sprintf("%.2f", r.P95Mbps),
			fmt.Sprintf("%.2f", r.PeakMbps),
			fmt.Sprintf("%.2f", r.AvgMbps),
			fmt.Sprintf("%.2f", r.CapUtilization),
			safeCSVCell(r.FormattedBytes),
			strconv.FormatUint(r.TotalBytes, 10),
			fmt.Sprintf("%s ~ %s", rep.StartTime, rep.EndTime),
		})
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

// ExportHTML renders a standalone offline-ready A4 printable HTML archive report.
func ExportHTML(rep *model.BillingReportResponse) string {
	var rowsHTML strings.Builder
	for _, r := range rep.Rows {
		capCol := "--"
		if rep.BandwidthCapMbps > 0 {
			capCol = fmt.Sprintf("%.1f%%", r.CapUtilization)
		}
		rowsHTML.WriteString(fmt.Sprintf(
			"<tr><td>%d</td><td><strong>%s</strong></td><td>%s</td><td>%s</td><td style=\"font-family:monospace;font-size:12px;\">%s</td><td style=\"text-align:right;font-weight:bold;color:#b45309;\">%.2f Mbps</td><td style=\"text-align:right;\">%.2f Mbps</td><td style=\"text-align:right;\">%.2f Mbps</td><td style=\"text-align:right;\">%s</td><td style=\"text-align:right;\">%s</td></tr>\n",
			r.Rank,
			html.EscapeString(r.GroupKey),
			html.EscapeString(r.Department),
			html.EscapeString(r.Site),
			html.EscapeString(r.SubnetsSummary),
			r.P95Mbps,
			r.PeakMbps,
			r.AvgMbps,
			html.EscapeString(capCol),
			html.EscapeString(r.FormattedBytes),
		))
	}

	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<title>NetFlow Pro 95 峰值计费报表 (%s ~ %s)</title>
<style>
  body { font-family: "Microsoft YaHei", "PingFang SC", sans-serif; color: #0f172a; margin: 28px; background: #fff; }
  h1 { margin: 0 0 6px 0; font-size: 20px; }
  .meta { color: #475569; font-size: 13px; margin-bottom: 18px; }
  .summary { display: flex; gap: 16px; margin-bottom: 20px; }
  .card { border: 1px solid #cbd5e1; border-radius: 6px; padding: 12px 16px; flex: 1; background: #f8fafc; }
  .card-label { font-size: 12px; color: #64748b; }
  .card-val { font-size: 18px; font-weight: bold; margin-top: 4px; color: #0369a1; }
  table { width: 100%%; border-collapse: collapse; font-size: 13px; }
  th, td { border: 1px solid #cbd5e1; padding: 8px 10px; text-align: left; }
  th { background: #e2e8f0; font-weight: bold; }
  @media print { .no-print { display: none; } body { margin: 10px; } }
</style>
</head>
<body>
  <div style="display:flex;justify-content:space-between;align-items:center;">
    <div>
      <h1>NetFlow Pro - 95th Percentile 部门带宽计费统计报表</h1>
      <div class="meta">统计周期: %s ~ %s | 分组口径: %s | 生成时间: %s</div>
    </div>
    <button class="no-print" onclick="window.print()" style="padding:8px 14px;cursor:pointer;">打印 / 另存为 PDF</button>
  </div>
  <div class="summary">
    <div class="card"><div class="card-label">累计 95 峰值总带宽</div><div class="card-val">%.2f Mbps</div></div>
    <div class="card"><div class="card-label">周期全网业务总流量</div><div class="card-val">%s</div></div>
    <div class="card"><div class="card-label">纳入核算部门/单元数</div><div class="card-val">%d 个</div></div>
  </div>
  <table>
    <thead>
      <tr><th>排名</th><th>计费分组</th><th>部门/Tenant</th><th>机房/Site</th><th>网段 CIDR</th><th style="text-align:right;">95 峰值速率</th><th style="text-align:right;">最大峰值</th><th style="text-align:right;">平均速率</th><th style="text-align:right;">配额占用</th><th style="text-align:right;">周期总流量</th></tr>
    </thead>
    <tbody>
      %s
    </tbody>
  </table>
</body>
</html>`,
		html.EscapeString(rep.StartTime), html.EscapeString(rep.EndTime),
		html.EscapeString(rep.StartTime), html.EscapeString(rep.EndTime),
		html.EscapeString(rep.GroupBy), html.EscapeString(rep.GeneratedAt),
		rep.TotalP95Mbps, html.EscapeString(rep.FormattedTotal), len(rep.Rows),
		rowsHTML.String(),
	)
}

func encodeUTF16BEHex(s string) string {
	u16 := utf16.Encode([]rune(s))
	raw := make([]byte, len(u16)*2)
	for i, v := range u16 {
		raw[i*2] = byte(v >> 8)
		raw[i*2+1] = byte(v)
	}
	return "<" + strings.ToUpper(hex.EncodeToString(raw)) + ">"
}

// ExportPDF builds a pure-Go PDF 1.4 binary archive using Adobe Type0 CJK CIDFont (UniGB-UTF16-H)
// so both Chinese labels and billing metrics open crisply with zero CGO or external font dependencies.
func ExportPDF(rep *model.BillingReportResponse) []byte {
	var stream strings.Builder
	drawText := func(font string, size int, x, y int, text string) {
		stream.WriteString(fmt.Sprintf("BT /%s %d Tf %d %d Td %s Tj ET\n", font, size, x, y, encodeUTF16BEHex(text)))
	}
	drawASCII := func(size int, x, y int, text string) {
		esc := strings.NewReplacer("\\", "\\\\", "(", "\\(", ")", "\\)").Replace(text)
		stream.WriteString(fmt.Sprintf("BT /F2 %d Tf %d %d Td (%s) Tj ET\n", size, x, y, esc))
	}

	drawText("F1", 15, 40, 795, "NetFlow Pro - 95th Percentile 部门/机房带宽计费报告")
	drawText("F1", 9, 40, 775, fmt.Sprintf("计费周期: %s ~ %s   |   分组口径: %s   |   生成时间: %s", rep.StartTime, rep.EndTime, rep.GroupBy, rep.GeneratedAt))
	drawText("F1", 10, 40, 755, fmt.Sprintf("合计 95 峰值: %.2f Mbps   |   周期总流量: %s   |   核算单元数: %d", rep.TotalP95Mbps, rep.FormattedTotal, len(rep.Rows)))
	stream.WriteString("0.5 w 40 745 m 555 745 l S\n")

	y := 726
	drawText("F1", 9, 40, y, "排名   计费对象 / 部门                         网段 CIDR             95峰值(Mbps)   峰值(Mbps)   总流量")
	stream.WriteString("0.5 w 40 720 m 555 720 l S\n")
	y -= 18

	maxRows := 32
	if len(rep.Rows) < maxRows {
		maxRows = len(rep.Rows)
	}
	for i := 0; i < maxRows; i++ {
		r := rep.Rows[i]
		name := r.GroupKey
		if len([]rune(name)) > 16 {
			name = string([]rune(name)[:16]) + ".."
		}
		cidr := r.SubnetsSummary
		if len(cidr) > 18 {
			cidr = cidr[:18] + ".."
		}
		drawText("F1", 9, 40, y, fmt.Sprintf("#%-3d  %s", r.Rank, name))
		drawASCII(9, 250, y, fmt.Sprintf("%-20s %9.2f    %9.2f    %s", cidr, r.P95Mbps, r.PeakMbps, r.FormattedBytes))
		y -= 18
		if y < 60 {
			break
		}
	}
	if len(rep.Rows) > maxRows {
		drawText("F1", 8, 40, 42, fmt.Sprintf("注: 共 %d 条记录，其余明细请导出 CSV 查看完整报表。", len(rep.Rows)))
	}

	contentBytes := []byte(stream.String())
	objects := []string{
		"1 0 obj << /Type /Catalog /Pages 2 0 R >> endobj\n",
		"2 0 obj << /Type /Pages /Kids [3 0 R] /Count 1 >> endobj\n",
		"3 0 obj << /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 4 0 R /F2 6 0 R >> >> /Contents 5 0 R >> endobj\n",
		"4 0 obj << /Type /Font /Subtype /Type0 /BaseFont /STSong-Light /Encoding /UniGB-UTF16-H /DescendantFonts [7 0 R] >> endobj\n",
		fmt.Sprintf("5 0 obj << /Length %d >> stream\n%s\nendstream endobj\n", len(contentBytes), string(contentBytes)),
		"6 0 obj << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> endobj\n",
		"7 0 obj << /Type /Font /Subtype /CIDFontType0 /BaseFont /STSong-Light /CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 4 >> >> endobj\n",
	}

	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects)+1)
	for i, obj := range objects {
		offsets[i+1] = out.Len()
		out.WriteString(obj)
	}
	xrefPos := out.Len()
	out.WriteString(fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", len(objects)+1))
	for i := 1; i <= len(objects); i++ {
		out.WriteString(fmt.Sprintf("%010d 00000 n \n", offsets[i]))
	}
	out.WriteString(fmt.Sprintf("trailer << /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xrefPos))
	return out.Bytes()
}

// PushReportWebhook formats and dispatches a billing report summary to the configured Webhook channel.
func PushReportWebhook(ctx context.Context, cfg model.NotifySettings, rep *model.BillingReportResponse) error {
	rawURL := strings.TrimSpace(cfg.WebhookURL)
	if rawURL == "" {
		return fmt.Errorf("未配置 Webhook URL，请在【告警中心 -> 通知渠道】配置企业微信/飞书/钉钉/Webhook URL")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("非法 Webhook URL")
	}

	var md strings.Builder
	md.WriteString(fmt.Sprintf("### 📊 NetFlow Pro 95 峰值计费报表 (%s)\n", rep.Period))
	md.WriteString(fmt.Sprintf("- **统计周期**: `%s` ~ `%s`\n", rep.StartTime, rep.EndTime))
	md.WriteString(fmt.Sprintf("- **分组口径**: `%s` | **累计 95 峰值**: **%.2f Mbps** | **总流量**: **%s**\n", rep.GroupBy, rep.TotalP95Mbps, rep.FormattedTotal))
	maxShow := 8
	if len(rep.Rows) < maxShow {
		maxShow = len(rep.Rows)
	}
	if maxShow > 0 {
		md.WriteString("- **Top 计费排行**:\n")
		for i := 0; i < maxShow; i++ {
			r := rep.Rows[i]
			md.WriteString(fmt.Sprintf("  %d. **%s** — P95: **%.2f Mbps** (峰值 %.2f Mbps, 流量 %s)\n", r.Rank, r.GroupKey, r.P95Mbps, r.PeakMbps, r.FormattedBytes))
		}
	}

	var payload map[string]interface{}
	channel := strings.ToLower(strings.TrimSpace(cfg.Channel))
	switch channel {
	case "wecom":
		payload = map[string]interface{}{"msgtype": "markdown", "markdown": map[string]string{"content": md.String()}}
	case "dingtalk":
		payload = map[string]interface{}{"msgtype": "markdown", "markdown": map[string]string{"title": "NetFlow Pro 95 峰值计费报表", "text": md.String()}}
	case "feishu":
		payload = map[string]interface{}{
			"msg_type": "interactive",
			"card": map[string]interface{}{
				"header":   map[string]interface{}{"title": map[string]string{"tag": "plain_text", "content": "📊 NetFlow Pro 95 峰值计费报表"}, "template": "blue"},
				"elements": []map[string]interface{}{{"tag": "markdown", "content": md.String()}},
			},
		}
	case "slack":
		payload = map[string]interface{}{"text": md.String()}
	default:
		payload = map[string]interface{}{"event_type": "billing.report", "report": rep}
	}

	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if channel == "webhook" && strings.TrimSpace(cfg.WebhookSecret) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.WebhookSecret))
	}
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

// ReportStore abstracts DB operations required by BillingScheduler.
type ReportStore interface {
	QueryBillingReport(ctx context.Context, req model.BillingReportRequest) (*model.BillingReportResponse, error)
	GetSystemConfigs(ctx context.Context) (map[string]string, error)
	SaveSystemConfigs(ctx context.Context, configs map[string]string) error
	GetNotifySettings(ctx context.Context) (model.NotifySettings, error)
}

// BillingScheduler periodically pushes scheduled 95th percentile billing reports via Webhook.
type BillingScheduler struct {
	store    ReportStore
	stopCh   chan struct{}
	stopOnce sync.Once
}

func NewBillingScheduler(store ReportStore) *BillingScheduler {
	return &BillingScheduler{
		store:  store,
		stopCh: make(chan struct{}),
	}
}

func (s *BillingScheduler) Start() {
	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-s.stopCh:
				return
			case <-ticker.C:
				s.checkAndPushOnce()
			}
		}
	}()
	log.Println("[*] Billing Report Scheduler started (Webhook scheduled delivery)")
}

func (s *BillingScheduler) Stop() {
	s.stopOnce.Do(func() { close(s.stopCh) })
}

func (s *BillingScheduler) checkAndPushOnce() {
	if s.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfgs, err := s.store.GetSystemConfigs(ctx)
	if err != nil || cfgs["billing_schedule_enabled"] != "true" {
		return
	}
	freq := strings.ToLower(strings.TrimSpace(cfgs["billing_schedule_freq"]))
	lastStr := strings.TrimSpace(cfgs["billing_schedule_last_at"])
	var interval time.Duration
	period := "month"
	switch freq {
	case "daily":
		interval = 24 * time.Hour
		period = "day"
	case "weekly":
		interval = 7 * 24 * time.Hour
		period = "week"
	default:
		interval = 30 * 24 * time.Hour
		period = "month"
	}
	if lastStr != "" {
		if lt, perr := time.ParseInLocation("2006-01-02 15:04:05", lastStr, time.Local); perr == nil {
			if time.Since(lt) < interval {
				return
			}
		}
	}
	capVal, _ := strconv.ParseFloat(cfgs["billing_schedule_cap_mbps"], 64)
	rep, err := s.store.QueryBillingReport(ctx, model.BillingReportRequest{
		Period:           period,
		GroupBy:          cfgs["billing_schedule_groupby"],
		BandwidthCapMbps: capVal,
	})
	if err != nil {
		return
	}
	notifyCfg, _ := s.store.GetNotifySettings(ctx)
	status := "OK"
	if pushErr := PushReportWebhook(ctx, notifyCfg, rep); pushErr != nil {
		status = "FAILED: " + pushErr.Error()
	}
	_ = s.store.SaveSystemConfigs(ctx, map[string]string{
		"billing_schedule_last_at":   time.Now().Format("2006-01-02 15:04:05"),
		"billing_schedule_last_stat": status,
	})
}
