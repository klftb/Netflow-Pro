package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"flow-analytics-backend/internal/model"
)

type scopeCtxKey struct{}

// WithUserScope attaches a row-level UserScope to ctx.
func WithUserScope(ctx context.Context, scope *model.UserScope) context.Context {
	return context.WithValue(ctx, scopeCtxKey{}, scope)
}

// UserScopeFromContext retrieves an attached UserScope, or nil when unrestricted.
func UserScopeFromContext(ctx context.Context) *model.UserScope {
	if ctx == nil {
		return nil
	}
	v := ctx.Value(scopeCtxKey{})
	if s, ok := v.(*model.UserScope); ok {
		return s
	}
	return nil
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool)
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func joinCSV(items []string) string {
	clean := make([]string, 0, len(items))
	seen := make(map[string]bool)
	for _, it := range items {
		it = strings.TrimSpace(it)
		if it != "" && !seen[it] {
			seen[it] = true
			clean = append(clean, it)
		}
	}
	return strings.Join(clean, ",")
}

func (r *ClickHouseRepo) ensureGovernanceTables(ctx context.Context) error {
	_ = r.conn.Exec(ctx, "ALTER TABLE ntopng.system_users ADD COLUMN IF NOT EXISTS allowed_exporters String DEFAULT ''")
	_ = r.conn.Exec(ctx, "ALTER TABLE ntopng.system_users ADD COLUMN IF NOT EXISTS allowed_subnets String DEFAULT ''")
	_ = r.conn.Exec(ctx, "ALTER TABLE ntopng.business_groups ADD COLUMN IF NOT EXISTS site String DEFAULT ''")
	_ = r.conn.Exec(ctx, "ALTER TABLE ntopng.business_groups ADD COLUMN IF NOT EXISTS tenant String DEFAULT ''")
	_ = r.conn.Exec(ctx, "ALTER TABLE ntopng.business_groups ADD COLUMN IF NOT EXISTS role String DEFAULT ''")

	auditDDL := `
		CREATE TABLE IF NOT EXISTS ntopng.audit_logs (
			id          String,
			username    String,
			role        LowCardinality(String),
			action      LowCardinality(String),
			target      String,
			detail      String,
			client_ip   String,
			status      LowCardinality(String) DEFAULT 'SUCCESS',
			created_at  DateTime DEFAULT now()
		) ENGINE = MergeTree()
		ORDER BY (created_at, username, action)
		TTL created_at + INTERVAL 180 DAY
	`
	if err := r.conn.Exec(ctx, auditDDL); err != nil {
		return err
	}

	// Ensure default billing schedule keys exist silently
	defaults := map[string]string{
		"billing_schedule_enabled":   "false",
		"billing_schedule_freq":      "monthly",
		"billing_schedule_groupby":   "department",
		"billing_schedule_cap_mbps":  "0",
		"billing_schedule_last_at":   "",
		"billing_schedule_last_stat": "",
	}
	existing, _ := r.GetSystemConfigs(ctx)
	missing := make(map[string]string)
	for k, v := range defaults {
		if _, ok := existing[k]; !ok {
			missing[k] = v
		}
	}
	if len(missing) > 0 {
		_ = r.SaveSystemConfigs(ctx, missing)
	}
	return nil
}

// InsertAuditLog persists an audit event immediately so web queries reflect it within <1s.
func (r *ClickHouseRepo) InsertAuditLog(ctx context.Context, entry model.AuditLogEntry) error {
	if r == nil || r.conn == nil {
		return nil
	}
	if entry.ID == "" {
		var b [4]byte
		_, _ = rand.Read(b[:])
		entry.ID = fmt.Sprintf("AUD-%d-%s", time.Now().UnixNano(), hex.EncodeToString(b[:]))
	}
	if entry.Status == "" {
		entry.Status = "SUCCESS"
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now()
	}
	wCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return r.conn.Exec(wCtx,
		`INSERT INTO ntopng.audit_logs (id, username, role, action, target, detail, client_ip, status, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.Username, entry.Role, entry.Action, entry.Target, entry.Detail, entry.ClientIP, entry.Status, entry.CreatedAt,
	)
}

// QueryAuditLogs retrieves audit entries matching optional filters.
func (r *ClickHouseRepo) QueryAuditLogs(ctx context.Context, q model.AuditLogQuery) (*model.AuditLogResponse, error) {
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 50
	}
	if q.Offset < 0 {
		q.Offset = 0
	}

	conds := []string{"1 = 1"}
	var args []interface{}
	if strings.TrimSpace(q.Username) != "" {
		conds = append(conds, "positionCaseInsensitive(username, ?) > 0")
		args = append(args, strings.TrimSpace(q.Username))
	}
	if strings.TrimSpace(q.Action) != "" {
		conds = append(conds, "action = ?")
		args = append(args, strings.TrimSpace(q.Action))
	}
	if strings.TrimSpace(q.Keyword) != "" {
		kw := strings.TrimSpace(q.Keyword)
		conds = append(conds, "(positionCaseInsensitive(target, ?) > 0 OR positionCaseInsensitive(detail, ?) > 0 OR positionCaseInsensitive(client_ip, ?) > 0)")
		args = append(args, kw, kw, kw)
	}
	if strings.TrimSpace(q.StartTime) != "" || strings.TrimSpace(q.EndTime) != "" {
		st, et, _ := model.ParseTimeSpan(q.StartTime, q.EndTime)
		conds = append(conds, fmt.Sprintf("created_at >= '%s' AND created_at <= '%s'", st.Format("2006-01-02 15:04:05"), et.Format("2006-01-02 15:04:05")))
	}

	whereSQL := strings.Join(conds, " AND ")
	var total uint64
	_ = r.conn.QueryRow(ctx, "SELECT count() FROM ntopng.audit_logs WHERE "+whereSQL, args...).Scan(&total)

	listSQL := fmt.Sprintf(`
		SELECT id, username, role, action, target, detail, client_ip, status, created_at
		FROM ntopng.audit_logs
		WHERE %s
		ORDER BY created_at DESC
		LIMIT %d OFFSET %d
	`, whereSQL, q.Limit, q.Offset)
	rows, err := r.conn.Query(ctx, listSQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]model.AuditLogEntry, 0)
	for rows.Next() {
		var it model.AuditLogEntry
		if rows.Scan(&it.ID, &it.Username, &it.Role, &it.Action, &it.Target, &it.Detail, &it.ClientIP, &it.Status, &it.CreatedAt) == nil {
			items = append(items, it)
		}
	}
	return &model.AuditLogResponse{TotalCount: total, Items: items}, nil
}

// ResolveUserScope builds the effective data-visibility scope for a user.
func (r *ClickHouseRepo) ResolveUserScope(ctx context.Context, username, role string) (*model.UserScope, error) {
	scope := &model.UserScope{
		Username: username,
		Role:     role,
		IsAdmin:  strings.EqualFold(role, "admin"),
	}
	if scope.IsAdmin || strings.TrimSpace(username) == "" {
		scope.IsAdmin = true
		return scope, nil
	}
	u, err := r.GetUser(ctx, username)
	if err == nil && u != nil {
		scope.AllowedExporters = append([]string(nil), u.AllowedExporters...)
		scope.AllowedSubnets = append([]string(nil), u.AllowedSubnets...)
	}
	return scope, nil
}

// BuildScopeSQLPredicate returns safe exporter and CIDR SQL conditions for non-admin scoped viewers.
func BuildScopeSQLPredicate(scope *model.UserScope, alias string) string {
	if scope == nil || scope.IsAdmin {
		return ""
	}
	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}
	var clauses []string
	if len(scope.AllowedExporters) > 0 {
		var expQuoted []string
		for _, raw := range scope.AllowedExporters {
			if norm, isCIDR, err := ValidateIPOrCIDR(raw, false); err == nil && norm != "" && !isCIDR {
				expQuoted = append(expQuoted, "'"+norm+"'")
			}
		}
		if len(expQuoted) > 0 {
			clauses = append(clauses, fmt.Sprintf("%sexporter_ip IN (%s)", prefix, strings.Join(expQuoted, ",")))
		}
	}
	if len(scope.AllowedSubnets) > 0 {
		var cidrConds []string
		for _, raw := range scope.AllowedSubnets {
			norm, isCIDR, err := ValidateIPOrCIDR(raw, true)
			if err != nil || norm == "" {
				continue
			}
			if !isCIDR {
				norm += "/32"
			}
			if !strings.Contains(norm, ":") {
				cidrConds = append(cidrConds, fmt.Sprintf(
					"((position(%ssrc_ip, ':') = 0 AND isIPAddressInRange(%ssrc_ip, '%s')) OR (position(%sdst_ip, ':') = 0 AND isIPAddressInRange(%sdst_ip, '%s')))",
					prefix, prefix, norm, prefix, prefix, norm,
				))
			}
		}
		if len(cidrConds) > 0 {
			clauses = append(clauses, "("+strings.Join(cidrConds, " OR ")+")")
		}
	}
	return strings.Join(clauses, " AND ")
}

// UpsertNetboxBusinessGroups upserts NetBox-derived prefix groups while keeping Local subnets untouched.
func (r *ClickHouseRepo) UpsertNetboxBusinessGroups(ctx context.Context, prefixes []model.NetboxPrefixRecord) (int, error) {
	if len(prefixes) == 0 {
		return 0, nil
	}
	existing, _ := r.GetBusinessGroups(ctx)
	localCIDRs := make(map[string]bool)
	existingNetboxIDs := make(map[string]uint32)
	for _, g := range existing {
		if strings.EqualFold(g.Source, "Local") {
			localCIDRs[g.CIDR] = true
		} else {
			existingNetboxIDs[g.CIDR] = g.GroupID
		}
	}

	toInsert := make([]model.BusinessGroup, 0, len(prefixes))
	for _, p := range prefixes {
		normCIDR, _, err := ValidateIPOrCIDR(p.Prefix, true)
		if err != nil || normCIDR == "" || localCIDRs[normCIDR] {
			continue
		}
		site := strings.TrimSpace(p.Site)
		tenant := strings.TrimSpace(p.Tenant)
		role := strings.TrimSpace(p.Role)

		dept := tenant
		if dept == "" {
			dept = role
		}
		if dept == "" {
			dept = site
		}
		if dept == "" {
			dept = "NetBox-Unmanaged"
		}
		gName := strings.TrimSpace(p.Description)
		if gName == "" {
			if site != "" {
				gName = fmt.Sprintf("%s (%s)", site, normCIDR)
			} else {
				gName = fmt.Sprintf("%s (%s)", dept, normCIDR)
			}
		}
		gid, ok := existingNetboxIDs[normCIDR]
		if !ok {
			gid = 100000 + (crc32.ChecksumIEEE([]byte(normCIDR)) % 899999)
		}
		toInsert = append(toInsert, model.BusinessGroup{
			GroupID:    gid,
			GroupName:  gName,
			CIDR:       normCIDR,
			Department: dept,
			Source:     "Netbox",
			Site:       site,
			Tenant:     tenant,
			Role:       role,
		})
	}
	if len(toInsert) == 0 {
		return 0, nil
	}

	batch, err := r.conn.PrepareBatch(ctx, "INSERT INTO ntopng.business_groups (group_id, group_name, cidr, department, source, site, tenant, role)")
	if err != nil {
		return 0, fmt.Errorf("prepare business_groups batch failed: %w", err)
	}
	for _, g := range toInsert {
		if err := batch.Append(g.GroupID, g.GroupName, g.CIDR, g.Department, g.Source, g.Site, g.Tenant, g.Role); err != nil {
			return 0, fmt.Errorf("append business_group %s failed: %w", g.CIDR, err)
		}
	}
	if err := batch.Send(); err != nil {
		return 0, fmt.Errorf("send business_groups batch failed: %w", err)
	}
	_ = r.conn.Exec(ctx, "OPTIMIZE TABLE ntopng.business_groups FINAL")
	r.InvalidateSubnetsSummaryCache()
	return len(toInsert), nil
}

// QueryBillingReport calculates 5-minute 95th percentile carrier billing metrics per department / site / subnet.
func (r *ClickHouseRepo) QueryBillingReport(ctx context.Context, req model.BillingReportRequest) (*model.BillingReportResponse, error) {
	now := time.Now()
	period := strings.ToLower(strings.TrimSpace(req.Period))
	if period == "" {
		period = "month"
	}
	var startTime, endTime time.Time
	endTime = now
	switch period {
	case "day", "24h":
		startTime = now.Add(-24 * time.Hour)
	case "week", "7d":
		startTime = now.Add(-7 * 24 * time.Hour)
	case "month", "30d":
		startTime = now.Add(-30 * 24 * time.Hour)
	case "calendar_month":
		startTime = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local)
	default:
		st, et, _ := model.ParseTimeSpan(req.StartTime, req.EndTime)
		startTime = st
		endTime = et
	}

	groupBy := strings.ToLower(strings.TrimSpace(req.GroupBy))
	if groupBy != "site" && groupBy != "subnet" {
		groupBy = "department"
	}

	groups, err := r.GetBusinessGroups(ctx)
	if err != nil {
		return nil, err
	}
	scope := UserScopeFromContext(ctx)
	if scope != nil && !scope.IsAdmin && len(scope.AllowedSubnets) > 0 {
		allowedSet := make(map[string]bool)
		for _, s := range scope.AllowedSubnets {
			allowedSet[strings.TrimSpace(s)] = true
		}
		var filtered []model.BusinessGroup
		for _, g := range groups {
			if allowedSet[g.CIDR] || allowedSet[g.Department] || allowedSet[g.GroupName] {
				filtered = append(filtered, g)
			}
		}
		groups = filtered
	}

	startStr := startTime.Format("2006-01-02 15:04:05")
	endStr := endTime.Format("2006-01-02 15:04:05")
	startQ := time.Now()

	resp := &model.BillingReportResponse{
		GeneratedAt:      now.Format("2006-01-02 15:04:05"),
		Period:           period,
		StartTime:        startStr,
		EndTime:          endStr,
		GroupBy:          groupBy,
		BandwidthCapMbps: req.BandwidthCapMbps,
		Rows:             make([]model.BillingReportRow, 0),
	}
	if len(groups) == 0 {
		return resp, nil
	}

	var conds []string
	var args []interface{}
	conds = append(conds, fmt.Sprintf("f.time_bucket >= '%s' AND f.time_bucket <= '%s'", startStr, endStr))
	if strings.TrimSpace(req.ExporterIP) != "" {
		expIP, _, err := ValidateIPOrCIDR(req.ExporterIP, false)
		if err != nil {
			return nil, fmt.Errorf("invalid exporter_ip: %w", err)
		}
		conds = append(conds, "f.exporter_ip = ?")
		args = append(args, expIP)
	}
	if sc := BuildScopeSQLPredicate(scope, "f"); sc != "" {
		conds = append(conds, sc)
	}

	// Build safe key selector matching groupBy
	keyExpr := "if(g.tenant != '', g.tenant, if(g.department != '', g.department, g.group_name))"
	if groupBy == "site" {
		keyExpr = "if(g.site != '', g.site, '默认机房/Site')"
	} else if groupBy == "subnet" {
		keyExpr = "concat(g.group_name, ' (', g.safe_cidr, ')')"
	}

	sql := fmt.Sprintf(`
		SELECT
			%s AS grp_key,
			any(if(g.tenant != '', g.tenant, g.department)) AS dept,
			any(g.site) AS site_name,
			groupUniqArray(g.safe_cidr) AS cidrs,
			f.time_bucket,
			toUInt64(sum(f.bytes)) AS b_total,
			toUInt64(sumIf(f.bytes, isIPAddressInRange(f.dst_ip, g.safe_cidr))) AS b_rx,
			toUInt64(sumIf(f.bytes, isIPAddressInRange(f.src_ip, g.safe_cidr))) AS b_tx
		FROM ntopng.flows_5m AS f
		CROSS JOIN (
			SELECT
				group_name,
				department,
				ifNull(site, '') AS site,
				ifNull(tenant, '') AS tenant,
				if(position(cidr, '/') > 0, cidr, concat(cidr, '/32')) AS safe_cidr
			FROM ntopng.business_groups FINAL
			WHERE cidr != '' AND position(cidr, ':') = 0
		) AS g
		WHERE %s AND ((position(f.src_ip, ':') = 0 AND isIPAddressInRange(f.src_ip, g.safe_cidr)) OR (position(f.dst_ip, ':') = 0 AND isIPAddressInRange(f.dst_ip, g.safe_cidr)))
		GROUP BY grp_key, f.time_bucket
		ORDER BY grp_key ASC, f.time_bucket ASC
		SETTINGS max_threads = 8
	`, keyExpr, strings.Join(conds, " AND "))

	rows, err := r.conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("billing query failed: %w", err)
	}
	defer rows.Close()

	type aggBucket struct {
		dept    string
		site    string
		cidrSet map[string]bool
		totB    uint64
		rxB     uint64
		txB     uint64
		rates   []float64
	}
	aggMap := make(map[string]*aggBucket)
	var grandTotBytes uint64

	for rows.Next() {
		var gk, dept, siteName string
		var cidrs []string
		var tb time.Time
		var bTot, bRx, bTx uint64
		if rows.Scan(&gk, &dept, &siteName, &cidrs, &tb, &bTot, &bRx, &bTx) != nil {
			continue
		}
		ab, ok := aggMap[gk]
		if !ok {
			ab = &aggBucket{dept: dept, site: siteName, cidrSet: make(map[string]bool)}
			aggMap[gk] = ab
		}
		for _, c := range cidrs {
			ab.cidrSet[c] = true
		}
		ab.totB += bTot
		ab.rxB += bRx
		ab.txB += bTx
		grandTotBytes += bTot
		mbps := float64(bTot*8) / 300.0 / 1e6
		ab.rates = append(ab.rates, mbps)
	}

	resultRows := make([]model.BillingReportRow, 0, len(aggMap))
	var sumP95 float64
	for gk, ab := range aggMap {
		sort.Float64s(ab.rates)
		p95 := 0.0
		peak := 0.0
		avg := 0.0
		if len(ab.rates) > 0 {
			peak = ab.rates[len(ab.rates)-1]
			idx := int(math.Floor(float64(len(ab.rates)) * 0.95))
			if idx >= len(ab.rates) {
				idx = len(ab.rates) - 1
			}
			p95 = math.Round(ab.rates[idx]*100) / 100.0
			var sumR float64
			for _, v := range ab.rates {
				sumR += v
			}
			avg = math.Round((sumR/float64(len(ab.rates)))*100) / 100.0
		}
		var cidrList []string
		for c := range ab.cidrSet {
			cidrList = append(cidrList, c)
		}
		sort.Strings(cidrList)
		capUtil := 0.0
		if req.BandwidthCapMbps > 0 {
			capUtil = math.Round((p95/req.BandwidthCapMbps)*10000) / 100.0
		}
		sumP95 += p95
		resultRows = append(resultRows, model.BillingReportRow{
			GroupKey:       gk,
			Department:     ab.dept,
			Site:           ab.site,
			SubnetsSummary: strings.Join(cidrList, ", "),
			SampleBuckets:  uint64(len(ab.rates)),
			TotalBytes:     ab.totB,
			FormattedBytes: formatBytes(ab.totB),
			RxBytes:        ab.rxB,
			TxBytes:        ab.txB,
			AvgMbps:        avg,
			PeakMbps:       math.Round(peak*100) / 100.0,
			P95Mbps:        p95,
			CapUtilization: capUtil,
		})
	}

	sort.Slice(resultRows, func(i, j int) bool {
		if resultRows[i].P95Mbps != resultRows[j].P95Mbps {
			return resultRows[i].P95Mbps > resultRows[j].P95Mbps
		}
		return resultRows[i].TotalBytes > resultRows[j].TotalBytes
	})
	for i := range resultRows {
		resultRows[i].Rank = i + 1
	}

	resp.Rows = resultRows
	resp.TotalBytes = grandTotBytes
	resp.FormattedTotal = formatBytes(grandTotBytes)
	resp.TotalP95Mbps = math.Round(sumP95*100) / 100.0
	resp.QueryTimeMs = float64(time.Since(startQ).Microseconds()) / 1000.0
	return resp, nil
}

// GetNotifySettings reads persisted alert/report Webhook configuration from system_configs.
func (r *ClickHouseRepo) GetNotifySettings(ctx context.Context) (model.NotifySettings, error) {
	cfgs, err := r.GetSystemConfigs(ctx)
	if err != nil {
		return model.NotifySettings{Channel: "wecom", NotifyOnResolve: true}, err
	}
	ch := strings.TrimSpace(cfgs["notify_channel"])
	if ch == "" {
		ch = "wecom"
	}
	smtpPort, _ := strconv.Atoi(strings.TrimSpace(cfgs["notify_smtp_port"]))
	if smtpPort <= 0 {
		smtpPort = 587
	}
	smtpTLS := strings.TrimSpace(cfgs["notify_smtp_tls"])
	if smtpTLS == "" {
		smtpTLS = "starttls"
	}
	return model.NotifySettings{
		Enabled:         cfgs["notify_enabled"] == "true",
		Channel:         ch,
		WebhookURL:      cfgs["notify_webhook_url"],
		WebhookSecret:   cfgs["notify_webhook_secret"],
		NotifyOnResolve: cfgs["notify_on_resolve"] != "false",
		PublicBaseURL:   strings.TrimRight(strings.TrimSpace(cfgs["public_base_url"]), "/"),
		EmailEnabled:    cfgs["notify_email_enabled"] == "true",
		SMTPHost:        cfgs["notify_smtp_host"],
		SMTPPort:        smtpPort,
		SMTPUser:        cfgs["notify_smtp_user"],
		SMTPPassword:    cfgs["notify_smtp_password"],
		SMTPTLS:         smtpTLS,
		SMTPFrom:        cfgs["notify_smtp_from"],
		EmailTo:         cfgs["notify_email_to"],
	}, nil
}
