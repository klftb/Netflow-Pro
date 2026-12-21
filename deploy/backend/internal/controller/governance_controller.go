package controller

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"flow-analytics-backend/internal/billing"
	"flow-analytics-backend/internal/middleware"
	"flow-analytics-backend/internal/model"
	"flow-analytics-backend/internal/repository"

	"github.com/gin-gonic/gin"
)

// GovernanceController serves 3.2 Audit Logs and 3.3 NetBox Department 95th Percentile Billing Reports.
type GovernanceController struct {
	repo *repository.ClickHouseRepo
}

func NewGovernanceController(repo *repository.ClickHouseRepo) *GovernanceController {
	return &GovernanceController{repo: repo}
}

func (c *GovernanceController) RegisterRoutes(r *gin.Engine) {
	adminOnly := middleware.RequireAdmin()
	v1 := r.Group("/api/v1")
	{
		v1.GET("/config/audit-logs", adminOnly, c.GetAuditLogs)

		rep := v1.Group("/reports")
		{
			rep.POST("/billing/query", c.QueryBillingReport)
			rep.POST("/billing/export", c.ExportBillingReport)
			rep.POST("/billing/push", adminOnly, c.PushBillingReport)
			rep.GET("/billing/schedule", c.GetBillingSchedule)
			rep.POST("/billing/schedule", adminOnly, c.SaveBillingSchedule)
		}
	}
}

func recordAudit(repo *repository.ClickHouseRepo, ctx *gin.Context, action, target, detail, status string) {
	if repo == nil || ctx == nil {
		return
	}
	username := ctx.GetString("username")
	if username == "" {
		username = "anonymous"
	}
	role := ctx.GetString("role")
	if role == "" {
		role = "unknown"
	}
	_ = repo.InsertAuditLog(ctx.Request.Context(), model.AuditLogEntry{
		Username: username,
		Role:     role,
		Action:   action,
		Target:   target,
		Detail:   detail,
		ClientIP: ctx.ClientIP(),
		Status:   status,
	})
}

func resolveRequestScope(repo *repository.ClickHouseRepo, ctx *gin.Context) *model.UserScope {
	role := ctx.GetString("role")
	username := ctx.GetString("username")
	if strings.EqualFold(role, "admin") || repo == nil {
		return &model.UserScope{Username: username, Role: role, IsAdmin: true}
	}
	scope, err := repo.ResolveUserScope(ctx.Request.Context(), username, role)
	if err != nil || scope == nil {
		return &model.UserScope{Username: username, Role: role, IsAdmin: false}
	}
	return scope
}

func (c *GovernanceController) GetAuditLogs(ctx *gin.Context) {
	if c.repo == nil {
		ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: model.AuditLogResponse{Items: []model.AuditLogEntry{}}})
		return
	}
	limit, _ := strconv.Atoi(ctx.DefaultQuery("limit", "50"))
	offset, _ := strconv.Atoi(ctx.DefaultQuery("offset", "0"))
	res, err := c.repo.QueryAuditLogs(ctx.Request.Context(), model.AuditLogQuery{
		Username:  ctx.Query("username"),
		Action:    ctx.Query("action"),
		Keyword:   ctx.Query("keyword"),
		StartTime: ctx.Query("start_time"),
		EndTime:   ctx.Query("end_time"),
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5001, Message: err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: res})
}

func (c *GovernanceController) QueryBillingReport(ctx *gin.Context) {
	var req model.BillingReportRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: "参数格式错误: " + err.Error()})
		return
	}
	scope := resolveRequestScope(c.repo, ctx)
	if !scope.IsAdmin && req.ExporterIP != "" && len(scope.AllowedExporters) > 0 && !containsStringFold(scope.AllowedExporters, req.ExporterIP) {
		ctx.JSON(http.StatusForbidden, model.ResponseEnvelope{Code: 403, Message: "权限不足：当前账号未授权查看该设备报表"})
		return
	}
	qCtx := repository.WithUserScope(ctx.Request.Context(), scope)
	rep, err := c.repo.QueryBillingReport(qCtx, req)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: rep})
}

func (c *GovernanceController) ExportBillingReport(ctx *gin.Context) {
	var req model.BillingReportRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: "参数格式错误: " + err.Error()})
		return
	}
	scope := resolveRequestScope(c.repo, ctx)
	qCtx := repository.WithUserScope(ctx.Request.Context(), scope)
	rep, err := c.repo.QueryBillingReport(qCtx, req)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
		return
	}

	stamp := time.Now().Format("20060102_150405")
	format := strings.ToLower(strings.TrimSpace(req.Format))
	switch format {
	case "html":
		htmlStr := billing.ExportHTML(rep)
		ctx.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="netflow_billing_%s.html"`, stamp))
		ctx.Data(http.StatusOK, "text/html; charset=utf-8", []byte(htmlStr))
	case "pdf":
		pdfBytes := billing.ExportPDF(rep)
		ctx.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="netflow_billing_%s.pdf"`, stamp))
		ctx.Data(http.StatusOK, "application/pdf", pdfBytes)
	default:
		csvBytes, err := billing.ExportCSV(rep)
		if err != nil {
			ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5003, Message: err.Error()})
			return
		}
		ctx.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="netflow_billing_%s.csv"`, stamp))
		ctx.Data(http.StatusOK, "text/csv; charset=utf-8", csvBytes)
	}
}

func (c *GovernanceController) PushBillingReport(ctx *gin.Context) {
	var req model.BillingReportRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: "参数格式错误: " + err.Error()})
		return
	}
	rep, err := c.repo.QueryBillingReport(ctx.Request.Context(), req)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
		return
	}
	notifyCfg, err := c.repo.GetNotifySettings(ctx.Request.Context())
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
		return
	}
	if err := billing.PushReportWebhook(ctx.Request.Context(), notifyCfg, rep); err != nil {
		recordAudit(c.repo, ctx, "BILLING_PUSH", req.Period+"/"+req.GroupBy, err.Error(), "FAILED")
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4003, Message: err.Error()})
		return
	}
	recordAudit(c.repo, ctx, "BILLING_PUSH", req.Period+"/"+req.GroupBy, fmt.Sprintf("Pushed %d billing rows via %s", len(rep.Rows), notifyCfg.Channel), "SUCCESS")
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "95 计费报表已推送至告警通知渠道 (" + notifyCfg.Channel + ")"})
}

func (c *GovernanceController) GetBillingSchedule(ctx *gin.Context) {
	cfgs, err := c.repo.GetSystemConfigs(ctx.Request.Context())
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5001, Message: err.Error()})
		return
	}
	capVal, _ := strconv.ParseFloat(cfgs["billing_schedule_cap_mbps"], 64)
	freq := cfgs["billing_schedule_freq"]
	if freq == "" {
		freq = "monthly"
	}
	gb := cfgs["billing_schedule_groupby"]
	if gb == "" {
		gb = "department"
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "success",
		Data: model.BillingScheduleConfig{
			Enabled:          cfgs["billing_schedule_enabled"] == "true",
			Frequency:        freq,
			GroupBy:          gb,
			BandwidthCapMbps: capVal,
			LastSentAt:       cfgs["billing_schedule_last_at"],
			LastStatus:       cfgs["billing_schedule_last_stat"],
		},
	})
}

func (c *GovernanceController) SaveBillingSchedule(ctx *gin.Context) {
	var req model.BillingScheduleConfig
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: err.Error()})
		return
	}
	enabledStr := "false"
	if req.Enabled {
		enabledStr = "true"
	}
	err := c.repo.SaveSystemConfigs(ctx.Request.Context(), map[string]string{
		"billing_schedule_enabled":  enabledStr,
		"billing_schedule_freq":     req.Frequency,
		"billing_schedule_groupby":  req.GroupBy,
		"billing_schedule_cap_mbps": fmt.Sprintf("%.2f", req.BandwidthCapMbps),
	})
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
		return
	}
	recordAudit(c.repo, ctx, "BILLING_SCHEDULE_SAVE", req.Frequency+"/"+req.GroupBy, fmt.Sprintf("enabled=%v, cap=%.2f", req.Enabled, req.BandwidthCapMbps), "SUCCESS")
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "计费报表定时推送配置已保存"})
}

func containsStringFold(slice []string, target string) bool {
	for _, s := range slice {
		if strings.EqualFold(strings.TrimSpace(s), strings.TrimSpace(target)) {
			return true
		}
	}
	return false
}
