package controller

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"flow-analytics-backend/internal/alert"
	"flow-analytics-backend/internal/middleware"
	"flow-analytics-backend/internal/model"
	"flow-analytics-backend/internal/repository"

	"github.com/gin-gonic/gin"
)

// EmailCenterController manages the 6 dedicated SMTP alert pages:
// 1. SMTP settings, 2. Trigger conditions, 3. Recipient groups,
// 4. Templates, 5. Test delivery, 6. Send history & silence rules.
type EmailCenterController struct {
	repo        *repository.ClickHouseRepo
	alertEngine *alert.Engine
}

func NewEmailCenterController(repo *repository.ClickHouseRepo, alertEngine *alert.Engine) *EmailCenterController {
	return &EmailCenterController{repo: repo, alertEngine: alertEngine}
}

func (c *EmailCenterController) RegisterRoutes(r *gin.Engine) {
	adminOnly := middleware.RequireAdmin()
	ec := r.Group("/api/v1/email-center")
	{
		ec.GET("/smtp", adminOnly, c.GetSMTP)
		ec.POST("/smtp", adminOnly, c.SaveSMTP)

		ec.GET("/conditions", adminOnly, c.GetConditions)
		ec.POST("/conditions", adminOnly, c.SaveConditions)

		ec.GET("/groups", c.GetGroups)
		ec.POST("/groups", adminOnly, c.SaveGroup)
		ec.DELETE("/groups/:id", adminOnly, c.DeleteGroup)

		ec.GET("/templates", c.GetTemplates)
		ec.POST("/templates", adminOnly, c.SaveTemplate)
		ec.DELETE("/templates/:id", adminOnly, c.DeleteTemplate)
		ec.POST("/templates/preview", c.PreviewTemplate)

		ec.GET("/silences", c.GetSilences)
		ec.POST("/silences", adminOnly, c.SaveSilence)
		ec.DELETE("/silences/:id", adminOnly, c.DeleteSilence)

		ec.GET("/logs", c.GetLogs)
		ec.POST("/test", adminOnly, c.SendTest)
	}
}

// 1. SMTP Configuration
func (c *EmailCenterController) GetSMTP(ctx *gin.Context) {
	var cfg model.NotifySettings
	if c.repo != nil {
		cfg, _ = c.repo.GetNotifySettings(ctx.Request.Context())
	} else if c.alertEngine != nil {
		cfg = c.alertEngine.GetNotifySettings()
	}
	cfg.WebhookSecret = MaskSecret(cfg.WebhookSecret)
	cfg.SMTPPassword = MaskSecret(cfg.SMTPPassword)
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: cfg})
}

func (c *EmailCenterController) SaveSMTP(ctx *gin.Context) {
	var req model.NotifySettings
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: "参数格式错误: " + err.Error()})
		return
	}
	var existingCfg model.NotifySettings
	if c.repo != nil {
		existingCfg, _ = c.repo.GetNotifySettings(ctx.Request.Context())
	} else if c.alertEngine != nil {
		existingCfg = c.alertEngine.GetNotifySettings()
	}

	req.SMTPHost = strings.TrimSpace(req.SMTPHost)
	if req.SMTPPort <= 0 {
		if strings.EqualFold(req.SMTPTLS, "ssl") {
			req.SMTPPort = 465
		} else {
			req.SMTPPort = 587
		}
	}
	req.SMTPTLS = strings.ToLower(strings.TrimSpace(req.SMTPTLS))
	if req.SMTPTLS != "none" && req.SMTPTLS != "starttls" && req.SMTPTLS != "ssl" {
		req.SMTPTLS = "starttls"
	}
	req.SMTPUser = strings.TrimSpace(req.SMTPUser)
	req.SMTPFrom = strings.TrimSpace(req.SMTPFrom)
	req.SMTPPassword = resolveSecretForSave(req.SMTPPassword, existingCfg.SMTPPassword)
	req.PublicBaseURL = strings.TrimRight(strings.TrimSpace(req.PublicBaseURL), "/")
	if req.PublicBaseURL != "" && !strings.HasPrefix(req.PublicBaseURL, "http://") && !strings.HasPrefix(req.PublicBaseURL, "https://") {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: "站点访问地址需以 http:// 或 https:// 开头"})
		return
	}

	if c.repo != nil {
		err := c.repo.SaveSystemConfigs(ctx.Request.Context(), map[string]string{
			"notify_smtp_host":     req.SMTPHost,
			"notify_smtp_port":     strconv.Itoa(req.SMTPPort),
			"notify_smtp_user":     req.SMTPUser,
			"notify_smtp_password": req.SMTPPassword,
			"notify_smtp_tls":      req.SMTPTLS,
			"notify_smtp_from":     req.SMTPFrom,
			"public_base_url":      req.PublicBaseURL,
		})
		if err != nil {
			ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: "保存 SMTP 配置失败: " + err.Error()})
			return
		}
	}

	// Preserve unrelated webhook/condition fields in engine snapshot
	existingCfg.SMTPHost = req.SMTPHost
	existingCfg.SMTPPort = req.SMTPPort
	existingCfg.SMTPUser = req.SMTPUser
	existingCfg.SMTPPassword = req.SMTPPassword
	existingCfg.SMTPTLS = req.SMTPTLS
	existingCfg.SMTPFrom = req.SMTPFrom
	existingCfg.PublicBaseURL = req.PublicBaseURL
	if c.alertEngine != nil {
		c.alertEngine.SetNotifySettings(existingCfg)
	}
	recordAudit(c.repo, ctx, "EMAIL_SMTP_SAVE", req.SMTPHost, fmt.Sprintf("port=%d tls=%s from=%s", req.SMTPPort, req.SMTPTLS, req.SMTPFrom), "SUCCESS")
	masked := existingCfg
	masked.WebhookSecret = MaskSecret(masked.WebhookSecret)
	masked.SMTPPassword = MaskSecret(masked.SMTPPassword)
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "SMTP 邮箱配置已持久化保存并即时生效", Data: masked})
}

// 2. Alert Trigger Conditions
func (c *EmailCenterController) GetConditions(ctx *gin.Context) {
	if c.repo == nil {
		ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: model.EmailConditions{Severities: []string{"CRITICAL"}, NotifyOnResolve: true}})
		return
	}
	conds, err := c.repo.GetEmailConditions(ctx.Request.Context())
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: conds})
}

func (c *EmailCenterController) SaveConditions(ctx *gin.Context) {
	var req model.EmailConditions
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: "参数格式错误: " + err.Error()})
		return
	}
	if len(req.Severities) == 0 {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: "请至少选择一个触发邮件的告警级别"})
		return
	}
	if c.repo != nil {
		if err := c.repo.SaveEmailConditions(ctx.Request.Context(), req); err != nil {
			ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
			return
		}
	}
	if c.alertEngine != nil {
		_ = c.alertEngine.ReloadEmailCenter(ctx.Request.Context())
		cur := c.alertEngine.GetNotifySettings()
		cur.EmailEnabled = req.Enabled
		cur.NotifyOnResolve = req.NotifyOnResolve
		c.alertEngine.SetNotifySettings(cur)
	}
	recordAudit(c.repo, ctx, "EMAIL_CONDITIONS_SAVE", "global", fmt.Sprintf("enabled=%v severities=%v rule_types=%v resolve=%v", req.Enabled, req.Severities, req.RuleTypes, req.NotifyOnResolve), "SUCCESS")
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "邮件告警触发条件已保存并即时生效", Data: req})
}

// 3. Recipient Groups
func (c *EmailCenterController) GetGroups(ctx *gin.Context) {
	if c.repo == nil {
		ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: []model.EmailNotifyGroup{}})
		return
	}
	list, err := c.repo.GetEmailNotifyGroups(ctx.Request.Context())
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
		return
	}
	if list == nil {
		list = []model.EmailNotifyGroup{}
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: list})
}

func (c *EmailCenterController) SaveGroup(ctx *gin.Context) {
	var req model.EmailNotifyGroup
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: "参数格式错误: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: "人员组名称不能为空"})
		return
	}
	emails := alert.SplitEmails(req.Recipients)
	if len(emails) == 0 {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: "请至少填写一个有效收件人邮箱"})
		return
	}
	req.Recipients = strings.Join(emails, ", ")
	if c.repo != nil {
		if err := c.repo.SaveEmailNotifyGroup(ctx.Request.Context(), req); err != nil {
			ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
			return
		}
	}
	if c.alertEngine != nil {
		_ = c.alertEngine.ReloadEmailCenter(ctx.Request.Context())
	}
	recordAudit(c.repo, ctx, "EMAIL_GROUP_SAVE", req.Name, fmt.Sprintf("enabled=%v count=%d", req.Enabled, len(emails)), "SUCCESS")
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "通知人员组已保存并生效"})
}

func (c *EmailCenterController) DeleteGroup(ctx *gin.Context) {
	id := strings.TrimSpace(ctx.Param("id"))
	if err := c.repo.DeleteEmailNotifyGroup(ctx.Request.Context(), id); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: err.Error()})
		return
	}
	if c.alertEngine != nil {
		_ = c.alertEngine.ReloadEmailCenter(ctx.Request.Context())
	}
	recordAudit(c.repo, ctx, "EMAIL_GROUP_DELETE", id, "Deleted email recipient group", "SUCCESS")
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "人员组已删除"})
}

// 4. Templates
func (c *EmailCenterController) GetTemplates(ctx *gin.Context) {
	if c.repo == nil {
		ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: []model.EmailTemplate{}})
		return
	}
	list, err := c.repo.GetEmailTemplates(ctx.Request.Context())
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
		return
	}
	if list == nil {
		list = []model.EmailTemplate{}
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: list})
}

func (c *EmailCenterController) SaveTemplate(ctx *gin.Context) {
	var req model.EmailTemplate
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: "参数格式错误: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.SubjectTpl) == "" || strings.TrimSpace(req.BodyTpl) == "" {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: "模板名称、标题模板和正文模板均不能为空"})
		return
	}
	if c.repo != nil {
		if err := c.repo.SaveEmailTemplate(ctx.Request.Context(), req); err != nil {
			ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
			return
		}
	}
	if c.alertEngine != nil {
		_ = c.alertEngine.ReloadEmailCenter(ctx.Request.Context())
	}
	recordAudit(c.repo, ctx, "EMAIL_TEMPLATE_SAVE", req.Name, fmt.Sprintf("kind=%s enabled=%v html=%v", req.EventKind, req.Enabled, req.IsHTML), "SUCCESS")
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "告警邮件模板已保存并生效"})
}

func (c *EmailCenterController) DeleteTemplate(ctx *gin.Context) {
	id := strings.TrimSpace(ctx.Param("id"))
	if err := c.repo.DeleteEmailTemplate(ctx.Request.Context(), id); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: err.Error()})
		return
	}
	if c.alertEngine != nil {
		_ = c.alertEngine.ReloadEmailCenter(ctx.Request.Context())
	}
	recordAudit(c.repo, ctx, "EMAIL_TEMPLATE_DELETE", id, "Deleted email template", "SUCCESS")
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "模板已删除"})
}

func sampleAlertEventForEmail(severity string, isRecovery bool) model.AlertEvent {
	if severity == "" {
		severity = alert.SeverityCritical
	}
	status := "OPEN"
	title := "线路高带宽利用率告警: 示例核心防火墙 port1 利用率达到 92.5%"
	desc := "这是一条来自 NetFlow Pro 邮件告警中心的测试验证事件，用于核验 SMTP 连接、触发级别、模板变量与人员组投递。"
	if isRecovery {
		status = "RESOLVED"
		title = "线路高带宽利用率告警已恢复: 示例核心防火墙 port1"
		desc = "该测试告警已模拟恢复至正常水平（当前 28.4%）。"
	}
	return model.AlertEvent{
		ID:             "ALT-EMAIL-TEST",
		RuleID:         "builtin-line-bandwidth",
		RuleName:       "线路高带宽利用率告警",
		Type:           "BANDWIDTH_UTILIZATION",
		Severity:       strings.ToUpper(severity),
		Status:         status,
		DeviceName:     "Core-FW-Sample",
		ExporterIP:     "198.51.100.1",
		IfName:         "port1 (WAN-Primary)",
		Source:         "10.0.10.25",
		Title:          title,
		Description:    desc,
		MetricValue:    92.5,
		ThresholdValue: 90.0,
		Unit:           "%",
		HitCount:       3,
		LastSeen:       time.Now().Format("2006-01-02 15:04:05"),
		TopInternalIPs: []model.TopInternalIPItem{
			{IP: "10.0.10.25", Hostname: "sample-host-01", SubnetName: "Office-LAN", FormattedRate: "184.2 Mbps", SharePct: 62.5},
		},
	}
}

func (c *EmailCenterController) PreviewTemplate(ctx *gin.Context) {
	var req model.EmailTemplate
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: err.Error()})
		return
	}
	isRecovery := strings.EqualFold(req.EventKind, "RECOVERY")
	baseURL := ""
	if c.alertEngine != nil {
		baseURL = c.alertEngine.GetNotifySettings().PublicBaseURL
	}
	subject, bodyHTML := alert.RenderEmailTemplate(req, sampleAlertEventForEmail(alert.SeverityCritical, isRecovery), isRecovery, baseURL)
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    0,
		Message: "success",
		Data:    gin.H{"subject": subject, "body_html": bodyHTML},
	})
}

// 5. Test Send Verification
func (c *EmailCenterController) SendTest(ctx *gin.Context) {
	var req model.EmailTestRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: "参数格式错误: " + err.Error()})
		return
	}
	cfg, conds, groups, templates, _ := c.alertEngine.GetEmailCenterSnapshot()
	if strings.TrimSpace(cfg.SMTPHost) == "" {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: "尚未配置 SMTP 服务器，请先在「SMTP 邮箱配置」页保存"})
		return
	}

	var recipients []string
	var groupLabel string
	if strings.TrimSpace(req.To) != "" {
		recipients = alert.SplitEmails(req.To)
		groupLabel = "手动测试邮箱"
	} else if strings.TrimSpace(req.GroupID) != "" {
		for _, g := range groups {
			if g.ID == req.GroupID {
				recipients = alert.SplitEmails(g.Recipients)
				groupLabel = g.Name
				break
			}
		}
	} else {
		recipients, _ = alert.ResolveEmailRecipients(groups, cfg.EmailTo, model.AlertEvent{Severity: req.Severity})
		groupLabel = "全部匹配人员组"
	}
	if len(recipients) == 0 {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: "请先选择通知人员组或输入临时测试邮箱"})
		return
	}

	isRecovery := strings.EqualFold(req.EventKind, "RECOVERY")
	kind := "TRIGGER"
	if isRecovery {
		kind = "RECOVERY"
	}
	sev := strings.ToUpper(strings.TrimSpace(req.Severity))
	if sev == "" {
		sev = alert.SeverityCritical
	}
	ev := sampleAlertEventForEmail(sev, isRecovery)

	tpl := alert.SelectEmailTemplate(templates, kind)
	if strings.TrimSpace(req.TemplateID) != "" {
		for _, t := range templates {
			if t.ID == req.TemplateID {
				tpl = t
				break
			}
		}
	}
	subject, bodyHTML := alert.RenderEmailTemplate(tpl, ev, isRecovery, cfg.PublicBaseURL)
	rcptJoined := strings.Join(recipients, ", ")

	// Respect configured trigger severity unless user explicitly checked ForceSend
	if !req.ForceSend {
		testCond := conds
		testCond.Enabled = true
		if !alert.MatchEmailConditions(testCond, ev) {
			ctx.JSON(http.StatusOK, model.ResponseEnvelope{
				Code:    0,
				Message: fmt.Sprintf("当前告警级别 %s 未在「触发条件」中启用（已跳过发送，可勾选强制发送测试）", sev),
				Data: model.EmailTestResponse{
					Sent:       false,
					Skipped:    true,
					Message:    fmt.Sprintf("已按触发条件拦截（当前允许级别: %s）", strings.Join(conds.Severities, ", ")),
					Recipients: rcptJoined,
					Subject:    subject,
					BodyHTML:   bodyHTML,
				},
			})
			return
		}
	}

	start := time.Now()
	err := alert.SendCustomEmail(ctx.Request.Context(), cfg, recipients, subject, bodyHTML)
	dur := time.Since(start).Milliseconds()

	status := "SENT"
	errMsg := ""
	msg := fmt.Sprintf("测试邮件已成功投递至 %s（耗时 %d ms）", rcptJoined, dur)
	if err != nil {
		status = "FAILED"
		errMsg = err.Error()
		msg = "测试邮件发送失败: " + err.Error()
	}
	if c.repo != nil {
		_ = c.repo.SaveEmailSendLog(ctx.Request.Context(), model.EmailSendLog{
			EventID:    ev.ID,
			RuleID:     ev.RuleID,
			RuleType:   ev.Type,
			Severity:   sev,
			EventKind:  "TEST",
			GroupNames: groupLabel,
			Recipients: rcptJoined,
			Subject:    subject,
			Status:     status,
			ErrorMsg:   errMsg,
			DurationMs: dur,
		})
	}
	recordAudit(c.repo, ctx, "EMAIL_TEST_SEND", groupLabel, fmt.Sprintf("sev=%s status=%s rcpt=%s", sev, status, rcptJoined), status)

	code := 0
	if err != nil {
		code = 5004
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{
		Code:    code,
		Message: msg,
		Data: model.EmailTestResponse{
			Sent:       err == nil,
			Message:    msg,
			Recipients: rcptJoined,
			Subject:    subject,
			BodyHTML:   bodyHTML,
			DurationMs: dur,
		},
	})
}

// 6. Send History & Alert Silences
func (c *EmailCenterController) GetLogs(ctx *gin.Context) {
	if c.repo == nil {
		ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: []model.EmailSendLog{}})
		return
	}
	limit, _ := strconv.Atoi(ctx.Query("limit"))
	list, err := c.repo.QueryEmailSendLogs(ctx.Request.Context(), ctx.Query("status"), ctx.Query("q"), limit)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
		return
	}
	if list == nil {
		list = []model.EmailSendLog{}
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: list})
}

func (c *EmailCenterController) GetSilences(ctx *gin.Context) {
	if c.repo == nil {
		ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: []model.AlertSilence{}})
		return
	}
	list, err := c.repo.GetAlertSilences(ctx.Request.Context())
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, model.ResponseEnvelope{Code: 5002, Message: err.Error()})
		return
	}
	if list == nil {
		list = []model.AlertSilence{}
	}
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "success", Data: list})
}

func (c *EmailCenterController) SaveSilence(ctx *gin.Context) {
	var req model.AlertSilence
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4001, Message: "参数格式错误: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: "静默规则名称不能为空"})
		return
	}
	req.CreatedBy = ctx.GetString("username")
	if c.repo != nil {
		if err := c.repo.SaveAlertSilence(ctx.Request.Context(), req); err != nil {
			ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: err.Error()})
			return
		}
	}
	if c.alertEngine != nil {
		_ = c.alertEngine.ReloadEmailCenter(ctx.Request.Context())
	}
	recordAudit(c.repo, ctx, "ALERT_SILENCE_SAVE", req.Name, fmt.Sprintf("type=%s exp=%s src=%s %s~%s", req.RuleType, req.ExporterIP, req.SourceCIDR, req.StartsAt, req.EndsAt), "SUCCESS")
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "告警静默规则已保存并即时生效"})
}

func (c *EmailCenterController) DeleteSilence(ctx *gin.Context) {
	id := strings.TrimSpace(ctx.Param("id"))
	if err := c.repo.DeleteAlertSilence(ctx.Request.Context(), id); err != nil {
		ctx.JSON(http.StatusBadRequest, model.ResponseEnvelope{Code: 4002, Message: err.Error()})
		return
	}
	if c.alertEngine != nil {
		_ = c.alertEngine.ReloadEmailCenter(ctx.Request.Context())
	}
	recordAudit(c.repo, ctx, "ALERT_SILENCE_DELETE", id, "Deleted alert silence rule", "SUCCESS")
	ctx.JSON(http.StatusOK, model.ResponseEnvelope{Code: 0, Message: "静默规则已删除"})
}
