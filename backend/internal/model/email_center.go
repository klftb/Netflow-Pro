package model

// EmailConditions controls global SMTP alert filtering rules persisted in system_configs.
type EmailConditions struct {
	Enabled         bool     `json:"enabled"`
	Severities      []string `json:"severities"`       // e.g. ["CRITICAL"], subset of CRITICAL/HIGH/MEDIUM/LOW
	RuleTypes       []string `json:"rule_types"`       // empty = all rule types
	NotifyOnResolve bool     `json:"notify_on_resolve"`
}

// EmailNotifyGroup represents a recipient mailing group stored in ntopng.email_notify_groups.
type EmailNotifyGroup struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Recipients  string   `json:"recipients"` // Comma/semicolon/newline separated emails
	Severities  []string `json:"severities"` // Optional override; empty = inherit global EmailConditions.Severities
	Enabled     bool     `json:"enabled"`
	Description string   `json:"description"`
	UpdatedAt   string   `json:"updated_at,omitempty"`
}

// EmailTemplate stores a customizable subject/body alert email template in ntopng.email_templates.
type EmailTemplate struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	EventKind   string `json:"event_kind"` // TRIGGER or RECOVERY
	SubjectTpl  string `json:"subject_tpl"`
	BodyTpl     string `json:"body_tpl"`
	IsHTML      bool   `json:"is_html"`
	Enabled     bool   `json:"enabled"`
	Description string `json:"description"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

// AlertSilence defines a time-windowed notification mute rule in ntopng.alert_silences.
type AlertSilence struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	RuleType   string `json:"rule_type"`   // empty = all rule types
	ExporterIP string `json:"exporter_ip"` // empty = all exporters
	SourceCIDR string `json:"source_cidr"` // empty = all sources; IP or CIDR
	Severity   string `json:"severity"`    // empty = all severities
	StartsAt   string `json:"starts_at"`   // "YYYY-MM-DD HH:MM:SS"
	EndsAt     string `json:"ends_at"`     // "YYYY-MM-DD HH:MM:SS"
	Enabled    bool   `json:"enabled"`
	CreatedBy  string `json:"created_by"`
	Note       string `json:"note"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

// EmailSendLog records every email delivery attempt or silence suppression in ntopng.email_send_logs.
type EmailSendLog struct {
	ID         string `json:"id"`
	EventID    string `json:"event_id"`
	RuleID     string `json:"rule_id"`
	RuleType   string `json:"rule_type"`
	Severity   string `json:"severity"`
	EventKind  string `json:"event_kind"` // TRIGGER, RECOVERY, TEST
	GroupNames string `json:"group_names"`
	Recipients string `json:"recipients"`
	Subject    string `json:"subject"`
	Status     string `json:"status"` // SENT, FAILED, SUPPRESSED, SKIPPED
	ErrorMsg   string `json:"error_msg"`
	DurationMs int64  `json:"duration_ms"`
	CreatedAt  string `json:"created_at"`
}

// EmailTestRequest powers the dedicated email verification page.
type EmailTestRequest struct {
	GroupID    string `json:"group_id"`
	To         string `json:"to"`
	TemplateID string `json:"template_id"`
	Severity   string `json:"severity"`
	EventKind  string `json:"event_kind"` // TRIGGER or RECOVERY
	ForceSend  bool   `json:"force_send"`
}

// EmailTestResponse returns rendered preview and delivery result.
type EmailTestResponse struct {
	Sent       bool   `json:"sent"`
	Skipped    bool   `json:"skipped"`
	Message    string `json:"message"`
	Recipients string `json:"recipients"`
	Subject    string `json:"subject"`
	BodyHTML   string `json:"body_html"`
	DurationMs int64  `json:"duration_ms"`
}
