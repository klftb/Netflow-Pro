package controller

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"flow-analytics-backend/internal/alert"
	"flow-analytics-backend/internal/librenms"
	"flow-analytics-backend/internal/middleware"
	"flow-analytics-backend/internal/model"
	"flow-analytics-backend/internal/netbox"
	"flow-analytics-backend/internal/repository"
	"flow-analytics-backend/internal/syncer"

	"github.com/gin-gonic/gin"
)

type TrafficController struct {
	repo          *repository.ClickHouseRepo
	alertEngine   *alert.Engine
	libreClient   *librenms.Client
	netboxClient  *netbox.Client
	syncer        *syncer.AutoDiscoverSyncer
	overviewCache *syncer.DeviceOverviewCache
	resolver      *repository.IPResolver
}

func NewTrafficController(repo *repository.ClickHouseRepo, alertEngine *alert.Engine, libreClient *librenms.Client, syncer *syncer.AutoDiscoverSyncer, netboxClient *netbox.Client, resolver *repository.IPResolver) *TrafficController {
	return &TrafficController{repo: repo, alertEngine: alertEngine, libreClient: libreClient, syncer: syncer, netboxClient: netboxClient, resolver: resolver}
}

func (c *TrafficController) SetOverviewCache(cache *syncer.DeviceOverviewCache) {
	c.overviewCache = cache
}

func (c *TrafficController) RegisterRoutes(r *gin.Engine) {
	adminOnly := middleware.RequireAdmin()
	v1 := r.Group("/api/v1")
	{
		v1.GET("/health", c.HealthCheck)
		v1.GET("/alerts", c.GetAlerts)
		v1.GET("/alerts/summary", c.GetAlertSummary)
		v1.POST("/alerts/:id/status", adminOnly, c.UpdateAlertStatus)
		v1.GET("/alerts/rules", c.GetAlertRules)
		v1.POST("/alerts/rules", adminOnly, c.SaveAlertRule)
		v1.POST("/alerts/rules/:id/ignore", adminOnly, c.AppendAlertRuleIgnore)
		v1.DELETE("/alerts/rules/:id", adminOnly, c.DeleteAlertRule)
		v1.POST("/alerts/evaluate", adminOnly, c.TriggerAlertEvaluation)

		v1.GET("/devices/overview", c.GetDeviceOverview)
		traffic := v1.Group("/traffic")
		{
			traffic.POST("/trend", c.GetTrafficTrend)
			traffic.POST("/topn", c.GetTopN)
			traffic.POST("/sankey", c.GetSankey)
			traffic.POST("/sessions", c.GetInterfaceSessions)
			traffic.POST("/sessions/export", c.ExportInterfaceSessions)
			traffic.GET("/ip-suggest", c.GetIPSuggest)
			traffic.POST("/ip-profile", c.GetIPProfile)
		}
	}
}

func isIPWithinCIDRs(rawIP string, cidrs []string) bool {
	if len(cidrs) == 0 {
		return true
	}
	ip := net.ParseIP(strings.TrimSpace(rawIP))
	if ip == nil {
		return false
	}
	for _, c := range cidrs {
		c = strings.TrimSpace(c)
		if !strings.Contains(c, "/") {
			c += "/32"
		}
		_, ipNet, err := net.ParseCIDR(c)
		if err == nil && ipNet.Contains(ip) {
			return true
		}
	}
	return false
}

func (c *TrafficController) checkExporterAccess(ctx *gin.Context, requestedExporter string) (*model.UserScope, bool) {
	scope := resolveRequestScope(c.repo, ctx)
	if !scope.IsAdmin && strings.TrimSpace(requestedExporter) != "" && len(scope.AllowedExporters) > 0 {
		if !containsStringFold(scope.AllowedExporters, requestedExporter) {
			ctx.JSON(http.StatusForbidden, model.ResponseEnvelope{
				Code:    403,
				Message: "权限不足：当前账号未授权访问设备 " + requestedExporter,
			})
			return scope, false
		}
	}
	return scope, true
}

func (c *TrafficController) GetAlerts(ctx *gin.Context) {
	if c.alertEngine == nil {
		ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: []interface{}{}})
		return
	}
	scope := resolveRequestScope(c.repo, ctx)
	events := c.alertEngine.GetAlerts()
	if !scope.IsAdmin && len(scope.AllowedExporters) > 0 {
		var filtered []model.AlertEvent
		for _, ev := range events {
			if ev.ExporterIP == "" || containsStringFold(scope.AllowedExporters, ev.ExporterIP) {
				filtered = append(filtered, ev)
			}
		}
		events = filtered
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "success",
		Data:    events,
	})
}

func (c *TrafficController) GetAlertSummary(ctx *gin.Context) {
	if c.alertEngine == nil {
		ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: model.AlertSummaryResponse{Events: []model.AlertEvent{}}})
		return
	}
	statusFilter := strings.ToUpper(strings.TrimSpace(ctx.DefaultQuery("status", "ALL")))
	summary := c.alertEngine.GetAlertSummary(statusFilter)
	scope := resolveRequestScope(c.repo, ctx)
	if !scope.IsAdmin && len(scope.AllowedExporters) > 0 {
		var filtered []model.AlertEvent
		summary.CriticalCount = 0
		summary.HighCount = 0
		summary.TotalActive = 0
		for _, ev := range summary.Events {
			if ev.ExporterIP == "" || containsStringFold(scope.AllowedExporters, ev.ExporterIP) {
				filtered = append(filtered, ev)
				if ev.Status == "OPEN" || ev.Status == "ACKED" {
					summary.TotalActive++
					if ev.Severity == "CRITICAL" {
						summary.CriticalCount++
					} else if ev.Severity == "HIGH" {
						summary.HighCount++
					}
				}
			}
		}
		summary.Events = filtered
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "success",
		Data:    summary,
	})
}

func (c *TrafficController) UpdateAlertStatus(ctx *gin.Context) {
	if c.alertEngine == nil {
		ctx.JSON(http.StatusServiceUnavailable, model.ResponseEnvelope{Code: 5003, Message: "Alert engine not initialized"})
		return
	}
	alertID := strings.TrimSpace(ctx.Param("id"))
	var req model.AlertAckRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: "Invalid request payload: " + err.Error()})
		return
	}
	status := strings.ToUpper(strings.TrimSpace(req.Status))
	if status == "" {
		status = "ACKED"
	}
	username := ctx.GetString("username")
	if username == "" {
		username = "admin"
	}
	updated, err := c.alertEngine.UpdateAlertStatus(ctx.Request.Context(), alertID, status, username, strings.TrimSpace(req.Note))
	if err != nil {
		recordAudit(c.repo, ctx, "ALERT_STATUS_UPDATE", alertID, err.Error(), "FAILED")
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: err.Error()})
		return
	}
	recordAudit(c.repo, ctx, "ALERT_STATUS_UPDATE", alertID, "status="+status+" note="+strings.TrimSpace(req.Note), "SUCCESS")
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "告警状态更新成功",
		Data:    updated,
	})
}

func (c *TrafficController) GetAlertRules(ctx *gin.Context) {
	if c.alertEngine == nil {
		ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: []model.AlertRule{}})
		return
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "success",
		Data:    c.alertEngine.GetRules(),
	})
}

func (c *TrafficController) SaveAlertRule(ctx *gin.Context) {
	if c.repo == nil || c.alertEngine == nil {
		ctx.JSON(http.StatusServiceUnavailable, model.ResponseEnvelope{Code: 5003, Message: "Service not initialized"})
		return
	}
	var rule model.AlertRule
	if err := ctx.ShouldBindJSON(&rule); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: "Invalid alert rule payload: " + err.Error()})
		return
	}
	if strings.TrimSpace(rule.Name) == "" || strings.TrimSpace(rule.RuleType) == "" {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: "规则名称与规则类型不能为空"})
		return
	}
	if err := c.repo.SaveAlertRule(ctx.Request.Context(), rule); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4003, Message: err.Error()})
		return
	}
	_ = c.alertEngine.ReloadRules(ctx.Request.Context())
	if strings.TrimSpace(rule.IgnoreCIDRs) != "" {
		c.alertEngine.ResolveIgnoredAlerts(ctx.Request.Context(), rule.ID, rule.IgnoreCIDRs, ctx.GetString("username"))
	}
	recordAudit(c.repo, ctx, "ALERT_RULE_SAVE", rule.ID, rule.Name+" ("+rule.RuleType+")", "SUCCESS")
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "告警规则已保存并即时生效"})
}

func normalizeHostCIDR(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" || strings.Contains(t, "/") {
		return strings.ToLower(t)
	}
	if ip := net.ParseIP(t); ip != nil {
		if ip.To4() != nil {
			return ip.String() + "/32"
		}
		return ip.String() + "/128"
	}
	return strings.ToLower(t)
}

func appendIgnoreCIDR(existing, add string) (string, bool) {
	parts := strings.Split(existing, ",")
	out := make([]string, 0, len(parts)+1)
	seen := make(map[string]bool, len(parts))
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t == "" {
			continue
		}
		key := normalizeHostCIDR(t)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, t)
	}
	addKey := normalizeHostCIDR(add)
	if seen[addKey] {
		return strings.Join(out, ","), false
	}
	out = append(out, add)
	return strings.Join(out, ","), true
}

func (c *TrafficController) AppendAlertRuleIgnore(ctx *gin.Context) {
	if c.repo == nil || c.alertEngine == nil {
		ctx.JSON(http.StatusServiceUnavailable, model.ResponseEnvelope{Code: 5003, Message: "Service not initialized"})
		return
	}
	ruleID := strings.TrimSpace(ctx.Param("id"))
	var req struct {
		IP string `json:"ip"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: "请求格式错误: " + err.Error()})
		return
	}
	cleanIP, _, err := repository.ValidateIPOrCIDR(req.IP, true)
	if err != nil || cleanIP == "" {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: "无效的 IP 或 CIDR 地址"})
		return
	}
	rules, err := c.repo.GetAlertRules(ctx.Request.Context())
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
		return
	}
	var target *model.AlertRule
	for i := range rules {
		if rules[i].ID == ruleID {
			target = &rules[i]
			break
		}
	}
	if target == nil {
		ctx.JSON(http.StatusNotFound, model.ResponseEnvelope{Code: 4040, Message: "未找到指定告警规则: " + ruleID})
		return
	}
	updated, added := appendIgnoreCIDR(target.IgnoreCIDRs, cleanIP)
	target.IgnoreCIDRs = updated
	if added {
		if err := c.repo.SaveAlertRule(ctx.Request.Context(), *target); err != nil {
			ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
			return
		}
		_ = c.alertEngine.ReloadRules(ctx.Request.Context())
		recordAudit(c.repo, ctx, "ALERT_RULE_WHITELIST", ruleID, fmt.Sprintf("Added %s to ignore_cidrs", cleanIP), "SUCCESS")
	}
	resolvedCount := c.alertEngine.ResolveIgnoredAlerts(ctx.Request.Context(), ruleID, target.IgnoreCIDRs, ctx.GetString("username"))
	msg := fmt.Sprintf("已将 %s 加入规则「%s」白名单并即时生效", cleanIP, target.Name)
	if !added {
		msg = fmt.Sprintf("%s 已在规则「%s」白名单中", cleanIP, target.Name)
	}
	if resolvedCount > 0 {
		msg += fmt.Sprintf("（已自动关闭 %d 条当前告警）", resolvedCount)
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: msg, Data: target})
}

func (c *TrafficController) DeleteAlertRule(ctx *gin.Context) {
	if c.repo == nil || c.alertEngine == nil {
		ctx.JSON(http.StatusServiceUnavailable, model.ResponseEnvelope{Code: 5003, Message: "Service not initialized"})
		return
	}
	ruleID := strings.TrimSpace(ctx.Param("id"))
	if strings.HasPrefix(ruleID, "builtin-") {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: "内置基线规则不支持删除，请通过开关禁用"})
		return
	}
	if err := c.repo.DeleteAlertRule(ctx.Request.Context(), ruleID); err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
		return
	}
	_ = c.alertEngine.ReloadRules(ctx.Request.Context())
	recordAudit(c.repo, ctx, "ALERT_RULE_DELETE", ruleID, "Deleted custom alert rule", "SUCCESS")
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "告警规则已删除"})
}

func (c *TrafficController) TriggerAlertEvaluation(ctx *gin.Context) {
	if c.alertEngine == nil {
		ctx.JSON(http.StatusServiceUnavailable, model.ResponseEnvelope{Code: 5003, Message: "Alert engine not initialized"})
		return
	}
	c.alertEngine.EvaluateOnce()
	recordAudit(c.repo, ctx, "ALERT_EVALUATE", "all", "Triggered immediate alert evaluation", "SUCCESS")
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "已完成全量规则即时巡检",
		Data:    c.alertEngine.GetAlertSummary("ALL"),
	})
}

func (c *TrafficController) HealthCheck(ctx *gin.Context) {
	if err := c.repo.Ping(ctx.Request.Context()); err != nil {
		ctx.JSON(http.StatusServiceUnavailable, model.ResponseEnvelope{
			Code:    5003,
			Message: "ClickHouse connectivity failed: " + err.Error(),
			Data:    nil,
		})
		return
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "System operational. ClickHouse and Ingestion pipeline active.",
		Data: gin.H{
			"status": "healthy",
			"engine": "Akvorado-ClickHouse-Go",
		},
	})
}

func (c *TrafficController) GetTrafficTrend(ctx *gin.Context) {
	var req model.TrendRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{
			Code:    4001,
			Message: "Invalid request payload: " + err.Error(),
			Data:    nil,
		})
		return
	}

	scope, ok := c.checkExporterAccess(ctx, req.ExporterIP)
	if !ok {
		return
	}
	resp, err := c.repo.QueryTrafficTrend(repository.WithUserScope(ctx.Request.Context(), scope), req)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{
			Code:    5001,
			Message: "Trend query failed: " + err.Error(),
			Data:    nil,
		})
		return
	}

	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "success",
		Data:    resp,
	})
}

func (c *TrafficController) GetTopN(ctx *gin.Context) {
	var req model.TopNRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{
			Code:    4001,
			Message: "Invalid request payload: " + err.Error(),
			Data:    nil,
		})
		return
	}

	scope, ok := c.checkExporterAccess(ctx, req.ExporterIP)
	if !ok {
		return
	}
	resp, err := c.repo.QueryTopN(repository.WithUserScope(ctx.Request.Context(), scope), req)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{
			Code:    5002,
			Message: "TopN query failed: " + err.Error(),
			Data:    nil,
		})
		return
	}

	// Enrich with hostnames (Priority 1: NetBox DNS/Host, Priority 2: Local Host/Subnet, Fallback: IP)
	dim := strings.ToLower(strings.TrimSpace(req.Dimension))
	if c.resolver != nil && resp != nil && len(resp.Items) > 0 && (dim == "ip" || dim == "" || dim == "src_ip" || dim == "dst_ip" || dim == "pair" || dim == "session_pair") {
		for i := range resp.Items {
			key := resp.Items[i].Key
			if strings.Contains(key, "|") {
				parts := strings.SplitN(key, "|", 2)
				sDisp, sHost, _ := c.resolver.Resolve(parts[0])
				dDisp, dHost, _ := c.resolver.Resolve(parts[1])
				if sDisp == "" {
					sDisp = parts[0]
				}
				if dDisp == "" {
					dDisp = parts[1]
				}
				resp.Items[i].Label = sDisp + " ↔ " + dDisp
				if sHost != "" || dHost != "" {
					resp.Items[i].Hostname = strings.TrimSpace(sHost + " ↔ " + dHost)
				}
			} else if key != "" {
				displayName, matchedName, _ := c.resolver.Resolve(key)
				if matchedName != "" {
					resp.Items[i].Hostname = matchedName
					resp.Items[i].Label = displayName
				}
			}
		}
	}

	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "success",
		Data:    resp,
	})
}

func (c *TrafficController) GetSankey(ctx *gin.Context) {
	var req model.SankeyRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{
			Code:    4001,
			Message: "Invalid request payload: " + err.Error(),
			Data:    nil,
		})
		return
	}

	scope, ok := c.checkExporterAccess(ctx, req.ExporterIP)
	if !ok {
		return
	}
	resp, err := c.repo.QuerySankey(repository.WithUserScope(ctx.Request.Context(), scope), req)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{
			Code:    5003,
			Message: "Sankey query failed: " + err.Error(),
			Data:    nil,
		})
		return
	}

	// Enrich with hostnames (Priority 1: NetBox DNS/Host, Priority 2: Local Host/Subnet, Fallback: IP)
	if c.resolver != nil && resp != nil && len(resp.Nodes) > 0 {
		renameMap := make(map[string]string)
		for _, node := range resp.Nodes {
			if strings.HasPrefix(node.Name, "源: ") {
				ip := strings.TrimPrefix(node.Name, "源: ")
				displayName, matchedName, _ := c.resolver.Resolve(ip)
				if matchedName != "" {
					renameMap[node.Name] = "源: " + displayName
				}
			} else if strings.HasPrefix(node.Name, "目: ") {
				ip := strings.TrimPrefix(node.Name, "目: ")
				displayName, matchedName, _ := c.resolver.Resolve(ip)
				if matchedName != "" {
					renameMap[node.Name] = "目: " + displayName
				}
			}
		}
		if len(renameMap) > 0 {
			for i := range resp.Nodes {
				if newName, ok := renameMap[resp.Nodes[i].Name]; ok {
					resp.Nodes[i].Name = newName
				}
			}
			for i := range resp.Links {
				if newSrc, ok := renameMap[resp.Links[i].Source]; ok {
					resp.Links[i].Source = newSrc
				}
				if newDst, ok := renameMap[resp.Links[i].Target]; ok {
					resp.Links[i].Target = newDst
				}
			}
		}
	}

	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "success",
		Data:    resp,
	})
}

func (c *TrafficController) GetDeviceOverview(ctx *gin.Context) {
	var devices []model.DeviceOverviewItem
	var err error
	if c.overviewCache != nil {
		devices, err = c.overviewCache.Get(ctx.Request.Context())
	} else {
		devices, err = c.repo.QueryDeviceOverview(ctx.Request.Context())
	}
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{
			Code:    5004,
			Message: "Failed to query devices overview: " + err.Error(),
			Data:    nil,
		})
		return
	}

	scope := resolveRequestScope(c.repo, ctx)
	if !scope.IsAdmin && len(scope.AllowedExporters) > 0 {
		var filtered []model.DeviceOverviewItem
		for _, d := range devices {
			if containsStringFold(scope.AllowedExporters, d.ExporterIP) {
				filtered = append(filtered, d)
			}
		}
		devices = filtered
	}

	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "success",
		Data:    devices,
	})
}

func (c *TrafficController) GetInterfaceSessions(ctx *gin.Context) {
	var req model.SessionRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{
			Code:    4001,
			Message: "Invalid request payload: " + err.Error(),
			Data:    nil,
		})
		return
	}

	scope, ok := c.checkExporterAccess(ctx, req.ExporterIP)
	if !ok {
		return
	}
	resp, err := c.repo.QueryInterfaceSessions(repository.WithUserScope(ctx.Request.Context(), scope), req)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{
			Code:    5005,
			Message: "Failed to query interface sessions: " + err.Error(),
			Data:    nil,
		})
		return
	}

	c.enrichSessionHostnames(resp)

	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "success",
		Data:    resp,
	})
}

func (c *TrafficController) enrichSessionHostnames(resp *model.SessionResponse) {
	if c.resolver == nil || resp == nil || len(resp.Items) == 0 {
		return
	}
	for i := range resp.Items {
		if resp.Items[i].SrcIP != "" {
			_, matchedName, _ := c.resolver.Resolve(resp.Items[i].SrcIP)
			if matchedName != "" {
				resp.Items[i].SrcHostname = matchedName
			}
		}
		if resp.Items[i].DstIP != "" {
			_, matchedName, _ := c.resolver.Resolve(resp.Items[i].DstIP)
			if matchedName != "" {
				resp.Items[i].DstHostname = matchedName
			}
		}
	}
}

func safeCSVCell(val string) string {
	if len(val) > 0 && (val[0] == '=' || val[0] == '+' || val[0] == '-' || val[0] == '@') {
		return "'" + val
	}
	return val
}

func (c *TrafficController) ExportInterfaceSessions(ctx *gin.Context) {
	var req model.SessionRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{
			Code:    4001,
			Message: "Invalid request payload: " + err.Error(),
		})
		return
	}
	scope, ok := c.checkExporterAccess(ctx, req.ExporterIP)
	if !ok {
		return
	}
	resp, err := c.repo.QueryInterfaceSessionsForExport(repository.WithUserScope(ctx.Request.Context(), scope), req)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{
			Code:    5005,
			Message: "Failed to export sessions: " + err.Error(),
		})
		return
	}
	c.enrichSessionHostnames(resp)

	var buf bytes.Buffer
	// Write UTF-8 BOM for clean Chinese headers in Excel
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	cw := csv.NewWriter(&buf)
	_ = cw.Write([]string{
		"流向", "源IP", "源主机名", "源端口",
		"目的IP", "目的主机名", "目的端口",
		"协议", "应用", "入接口", "出接口",
		"持续时长(秒)", "速率(bps)", "格式化速率",
		"字节数(Bytes)", "格式化流量", "包数",
		"采集设备", "首包时间", "最近活跃时间",
	})
	for _, it := range resp.Items {
		_ = cw.Write([]string{
			safeCSVCell(it.Direction),
			safeCSVCell(it.SrcIP),
			safeCSVCell(it.SrcHostname),
			strconv.Itoa(int(it.SrcPort)),
			safeCSVCell(it.DstIP),
			safeCSVCell(it.DstHostname),
			strconv.Itoa(int(it.DstPort)),
			safeCSVCell(it.Proto),
			safeCSVCell(it.AppName),
			safeCSVCell(it.InIfName),
			safeCSVCell(it.OutIfName),
			strconv.FormatUint(uint64(it.DurationSec), 10),
			fmt.Sprintf("%.2f", it.Bps),
			safeCSVCell(it.FormattedRate),
			strconv.FormatUint(it.Bytes, 10),
			safeCSVCell(it.FormattedBytes),
			strconv.FormatUint(it.Packets, 10),
			safeCSVCell(it.ExporterIP),
			safeCSVCell(it.FirstSwitched),
			safeCSVCell(it.LastSwitched),
		})
	}
	cw.Flush()

	filename := fmt.Sprintf("netflow_sessions_%s.csv", time.Now().Format("20060102_150405"))
	ctx.Header("Content-Type", "text/csv; charset=utf-8")
	ctx.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	ctx.Data(http.StatusOK, "text/csv; charset=utf-8", buf.Bytes())
}

func (c *TrafficController) GetIPSuggest(ctx *gin.Context) {
	if c.repo == nil {
		ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: []model.IPSuggestItem{}})
		return
	}
	keyword := strings.TrimSpace(ctx.Query("q"))
	items, err := c.repo.QueryIPSuggest(ctx.Request.Context(), keyword, 15, c.resolver)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5005, Message: err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "success",
		Data:    items,
	})
}

func (c *TrafficController) GetIPProfile(ctx *gin.Context) {
	if c.repo == nil {
		ctx.JSON(http.StatusServiceUnavailable, model.ResponseEnvelope{Code: 5003, Message: "Repository not initialized"})
		return
	}
	var req model.IPProfileRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: "Invalid request payload: " + err.Error()})
		return
	}
	scope, ok := c.checkExporterAccess(ctx, req.ExporterIP)
	if !ok {
		return
	}
	if !scope.IsAdmin && len(scope.AllowedSubnets) > 0 && !isIPWithinCIDRs(req.IP, scope.AllowedSubnets) {
		ctx.JSON(http.StatusForbidden, model.ResponseEnvelope{Code: 403, Message: "权限不足：目标 IP 不在当前账号授权的业务网段范围内"})
		return
	}
	resp, err := c.repo.QueryIPProfile(repository.WithUserScope(ctx.Request.Context(), scope), req, c.resolver)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "success",
		Data:    resp,
	})
}

