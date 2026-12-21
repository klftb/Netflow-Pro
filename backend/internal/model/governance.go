package model

import "time"

// UserScope enforces optional device-group and subnet-CIDR row-level visibility for viewer accounts.
type UserScope struct {
	Username         string   `json:"username"`
	Role             string   `json:"role"`
	IsAdmin          bool     `json:"is_admin"`
	AllowedExporters []string `json:"allowed_exporters,omitempty"`
	AllowedSubnets   []string `json:"allowed_subnets,omitempty"`
}

// AuditLogEntry tracks administrative and security-relevant operations.
type AuditLogEntry struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	Action    string    `json:"action"`
	Target    string    `json:"target"`
	Detail    string    `json:"detail"`
	ClientIP  string    `json:"client_ip"`
	Status    string    `json:"status"` // SUCCESS, DENIED, FAILED
	CreatedAt time.Time `json:"created_at"`
}

// AuditLogQuery filters stored audit log records.
type AuditLogQuery struct {
	Username  string
	Action    string
	Keyword   string
	StartTime string
	EndTime   string
	Limit     int
	Offset    int
}

// AuditLogResponse wraps paginated audit search results.
type AuditLogResponse struct {
	TotalCount uint64          `json:"total_count"`
	Items      []AuditLogEntry `json:"items"`
}

// NetboxPrefixRecord represents a prefix with tenant/site/role metadata fetched from NetBox.
type NetboxPrefixRecord struct {
	ID          int    `json:"id"`
	Prefix      string `json:"prefix"`
	Description string `json:"description"`
	Tenant      string `json:"tenant"`
	Site        string `json:"site"`
	Role        string `json:"role"`
}

// BillingReportRequest defines time span, grouping, and quota parameters for 95th percentile billing.
type BillingReportRequest struct {
	Period            string  `json:"period"` // "month", "week", "day", "custom"
	StartTime         string  `json:"start_time"`
	EndTime           string  `json:"end_time"`
	GroupBy           string  `json:"group_by"` // "department", "site", "subnet"
	ExporterIP        string  `json:"exporter_ip"`
	BandwidthCapMbps  float64 `json:"bandwidth_cap_mbps"`
	Format            string  `json:"format"` // "json", "csv", "html", "pdf"
}

// BillingReportRow holds aggregated 95th percentile & volume metrics for one business unit / site / subnet.
type BillingReportRow struct {
	Rank           int     `json:"rank"`
	GroupKey       string  `json:"group_key"`
	Department     string  `json:"department"`
	Site           string  `json:"site"`
	SubnetsSummary string  `json:"subnets_summary"`
	SampleBuckets  uint64  `json:"sample_buckets"`
	TotalBytes     uint64  `json:"total_bytes"`
	FormattedBytes string  `json:"formatted_bytes"`
	RxBytes        uint64  `json:"rx_bytes"`
	TxBytes        uint64  `json:"tx_bytes"`
	AvgMbps        float64 `json:"avg_mbps"`
	PeakMbps       float64 `json:"peak_mbps"`
	P95Mbps        float64 `json:"p95_mbps"`
	CapUtilization float64 `json:"cap_utilization,omitempty"`
}

// BillingReportResponse encapsulates the generated billing report.
type BillingReportResponse struct {
	GeneratedAt      string             `json:"generated_at"`
	Period           string             `json:"period"`
	StartTime        string             `json:"start_time"`
	EndTime          string             `json:"end_time"`
	GroupBy          string             `json:"group_by"`
	TotalBytes       uint64             `json:"total_bytes"`
	FormattedTotal   string             `json:"formatted_total"`
	TotalP95Mbps     float64            `json:"total_p95_mbps"`
	BandwidthCapMbps float64            `json:"bandwidth_cap_mbps"`
	QueryTimeMs      float64            `json:"query_time_ms"`
	Rows             []BillingReportRow `json:"rows"`
}

// BillingScheduleConfig persists periodic billing report push settings via Webhook.
type BillingScheduleConfig struct {
	Enabled          bool    `json:"enabled"`
	Frequency        string  `json:"frequency"` // "daily", "weekly", "monthly"
	GroupBy          string  `json:"group_by"`  // "department", "site", "subnet"
	BandwidthCapMbps float64 `json:"bandwidth_cap_mbps"`
	LastSentAt       string  `json:"last_sent_at,omitempty"`
	LastStatus       string  `json:"last_status,omitempty"`
}
