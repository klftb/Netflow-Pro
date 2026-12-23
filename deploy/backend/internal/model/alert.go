package model

// AlertRule defines a persisted practical alerting policy
type AlertRule struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	RuleType          string  `json:"rule_type"`          // BANDWIDTH_UTILIZATION, TRAFFIC_SPIKE, PORT_SCAN_ATTACK, DEVICE_SILENCE
	Enabled           bool    `json:"enabled"`
	ExporterIP              string  `json:"exporter_ip"`                        // Comma-separated included exporter IPs (empty = all)
	MatchDeviceGroups       string  `json:"match_device_groups"`                // Comma-separated included device groups (type:X / location:Y)
	ExcludeExporterIPs      string  `json:"exclude_exporter_ips"`               // Comma-separated excluded exporter IPs (exclude always wins)
	ExcludeDeviceGroups     string  `json:"exclude_device_groups"`              // Comma-separated excluded device groups (type:X / location:Y)
	IfIndex                 uint32  `json:"if_index"`                           // 0 = all monitored interfaces
	Direction         string  `json:"direction"`          // max, inbound, outbound, total
	MetricUnit        string  `json:"metric_unit"`        // percent, mbps, multiplier, ports, minutes
	WarningThreshold  float64 `json:"warning_threshold"`  // Warning threshold
	CriticalThreshold float64 `json:"critical_threshold"` // Critical threshold
	MinBaselineMbps   float64 `json:"min_baseline_mbps"`  // Floor filter to avoid low-rate false positives
	DurationChecks    uint8   `json:"duration_checks"`    // Consecutive hits before triggering
	CooldownMinutes   uint32  `json:"cooldown_minutes"`   // Notification cooldown interval
	IgnoreCIDRs             string  `json:"ignore_cidrs"`                       // Comma-separated allowlist CIDRs/IPs
	NotifyEnabled           bool    `json:"notify_enabled"`                     // Whether external webhook notification is enabled
	EmailEnabled            bool    `json:"email_enabled"`                      // Whether SMTP email notification is enabled for this rule
	EmailSeverities         string  `json:"email_severities"`                   // Comma-separated severities (e.g. CRITICAL,HIGH); empty = inherit global default
	EmailNotifyOnResolve    string  `json:"email_notify_on_resolve"`            // "" = inherit global, "true" = send recovery, "false" = mute recovery
	EmailGroupIDs           string  `json:"email_group_ids"`                    // Comma-separated email_notify_groups IDs; empty = all matching enabled groups
	EmailTemplateID         string  `json:"email_template_id"`                  // Trigger email template ID; empty = default enabled TRIGGER template
	EmailRecoveryTemplateID string  `json:"email_recovery_template_id"`         // Recovery email template ID; empty = default enabled RECOVERY template
	Description             string  `json:"description"`
	UpdatedAt               string  `json:"updated_at,omitempty"`
}

// TopInternalIPItem captures an internal host attributing most bandwidth during a line alert
type TopInternalIPItem struct {
	IP              string  `json:"ip"`
	Hostname        string  `json:"hostname,omitempty"`
	SubnetName      string  `json:"subnet_name,omitempty"`
	RxBytes         uint64  `json:"rx_bytes"`
	TxBytes         uint64  `json:"tx_bytes"`
	TotalBytes      uint64  `json:"total_bytes"`
	FormattedBytes  string  `json:"formatted_bytes"`
	RxBps           float64 `json:"rx_bps"`
	TxBps           float64 `json:"tx_bps"`
	TotalBps        float64 `json:"total_bps"`
	FormattedRate   string  `json:"formatted_rate"`
	SharePct        float64 `json:"share_pct"`
	TopPeersSummary string  `json:"top_peers_summary,omitempty"`
}

// PortScanTarget captures a victim IP and sampled destination ports targeted by a scanner.
type PortScanTarget struct {
	TargetIP         string   `json:"target_ip"`
	TargetHostname   string   `json:"target_hostname,omitempty"`
	TargetSubnet     string   `json:"target_subnet,omitempty"`
	TargetIsInternal bool     `json:"target_is_internal"`
	ScannedPorts     uint64   `json:"scanned_ports"`
	FlowCount        uint64   `json:"flow_count"`
	TotalBytes       uint64   `json:"total_bytes"`
	SamplePorts      []string `json:"sample_ports,omitempty"`
}

// PortScanSourceHit represents one scanning source aggregated with its top targeted hosts and ports.
type PortScanSourceHit struct {
	SrcIP        string
	ScannedPorts uint64
	TargetCount  uint64
	FlowCount    uint64
	TotalBytes   uint64
	ExporterIP   string
	Targets      []PortScanTarget
}

// SubnetHit summarizes how many unique targets were hit inside one /24 subnet.
type SubnetHit struct {
	Subnet    string `json:"subnet"`
	HostCount uint64 `json:"host_count"`
}

// HostSweepHit represents one source scanning the same high-risk TCP port across many hosts.
type HostSweepHit struct {
	SrcIP         string
	Proto         uint8
	DstPort       uint16
	TargetCount   uint64
	FlowCount     uint64
	TotalBytes    uint64
	ExporterIP    string
	Targets       []PortScanTarget
	TargetSubnets []SubnetHit
}

// ExposureHit represents an internal host/port accepting bidirectional traffic from external IPs.
type ExposureHit struct {
	DstIP            string
	DstPort          uint16
	Proto            uint8
	ExternalSrcCount uint64
	FlowCount        uint64
	TotalBytes       uint64
	RevPackets       uint64
	ExporterIP       string
	SampleSrcIPs     []string
}

// ExfilPeerItem summarizes an external destination receiving large uploads from an internal host.
type ExfilPeerItem struct {
	IP    string `json:"ip"`
	Bytes uint64 `json:"bytes"`
	Flows uint64 `json:"flows"`
}

// ExfiltrationHit represents an internal host with abnormal outbound upload volume to public IPs.
type ExfiltrationHit struct {
	SrcIP         string
	UploadBytes   uint64
	DownloadBytes uint64
	Ratio         float64
	ExtPeerCount  uint64
	FlowCount     uint64
	ExporterIP    string
	TopPeers      []ExfilPeerItem
}

// FloodTunnelHit captures a SYN flood, UDP amplification, or oversized ICMP tunnel signal.
type FloodTunnelHit struct {
	SignalKind  string // SYN_FLOOD, UDP_AMPLIFICATION, ICMP_TUNNEL
	SrcIP       string
	DstIP       string
	Port        uint16
	Proto       uint8
	Packets     uint64
	Bytes       uint64
	AvgPktBytes float64
	FlowCount   uint64
	ExporterIP  string
}

// AlertEvent represents a persisted alert instance with lifecycle state & Top Internal IP attribution
type AlertEvent struct {
	ID              string                 `json:"id"`
	DedupKey        string                 `json:"dedup_key"`
	RuleID          string                 `json:"rule_id"`
	RuleName        string                 `json:"rule_name"`
	Type            string                 `json:"type"`     // BANDWIDTH_UTILIZATION, TRAFFIC_SPIKE, PORT_SCAN_ATTACK, DEVICE_SILENCE
	Severity        string                 `json:"severity"` // CRITICAL, HIGH, MEDIUM, LOW
	Status          string                 `json:"status"`   // OPEN, ACKED, RESOLVED
	ExporterIP      string                 `json:"exporter_ip,omitempty"`
	DeviceName      string                 `json:"device_name,omitempty"`
	IfIndex         uint32                 `json:"if_index,omitempty"`
	IfName          string                 `json:"if_name,omitempty"`
	Source          string                 `json:"source"`
	Title           string                 `json:"title"`
	Description     string                 `json:"description"`
	MetricValue     float64                `json:"metric_value"`
	ThresholdValue  float64                `json:"threshold_value"`
	Unit            string                 `json:"unit"`
	TopInternalIPs  []TopInternalIPItem    `json:"top_internal_ips,omitempty"`
	Metrics         map[string]interface{} `json:"metrics,omitempty"`
	HitCount        uint32                 `json:"hit_count"`
	Notified        bool                   `json:"notified"`
	AckedBy         string                 `json:"acked_by,omitempty"`
	AckNote         string                 `json:"ack_note,omitempty"`
	FirstSeen       string                 `json:"first_seen"`
	LastSeen        string                 `json:"last_seen"`
	Timestamp       string                 `json:"timestamp"` // Alias for LastSeen for UI compatibility
	AckedAt         string                 `json:"acked_at,omitempty"`
	ResolvedAt      string                 `json:"resolved_at,omitempty"`
}

// AlertAckRequest is the request payload for acknowledging or resolving an alert
type AlertAckRequest struct {
	Status string `json:"status"` // ACKED or RESOLVED or OPEN
	Note   string `json:"note"`
}

// AlertSummary encapsulates counts & active events returned to the UI
type AlertSummaryResponse struct {
	TotalActive   int          `json:"total_active"`
	CriticalCount int          `json:"critical_count"`
	HighCount     int          `json:"high_count"`
	MediumCount   int          `json:"medium_count"`
	AckedCount    int          `json:"acked_count"`
	ResolvedCount int          `json:"resolved_count"`
	Events        []AlertEvent `json:"events"`
}

// NotifySettings defines alert notification webhook and SMTP email preferences
type NotifySettings struct {
	Enabled         bool   `json:"enabled"`
	Channel         string `json:"channel"` // wecom, feishu, dingtalk, slack, webhook
	WebhookURL      string `json:"webhook_url"`
	WebhookSecret   string `json:"webhook_secret"`
	NotifyOnResolve bool   `json:"notify_on_resolve"`
	PublicBaseURL   string `json:"public_base_url"`

	// SMTP Email alerting (can be enabled independently or alongside Webhook)
	EmailEnabled bool   `json:"email_enabled"`
	SMTPHost     string `json:"smtp_host"`
	SMTPPort     int    `json:"smtp_port"`
	SMTPUser     string `json:"smtp_user"`
	SMTPPassword string `json:"smtp_password"`
	SMTPTLS      string `json:"smtp_tls"` // none, starttls, ssl
	SMTPFrom     string `json:"smtp_from"`
	EmailTo      string `json:"email_to"` // Comma or semicolon separated recipients
}

// IPProfileRequest queries comprehensive traffic profile for a specific IP address
type IPProfileRequest struct {
	IP         string `json:"ip"`
	StartTime  string `json:"start_time"`
	EndTime    string `json:"end_time"`
	ExporterIP string `json:"exporter_ip"`
}

// IPPeerStat represents a peer IP communicating with the inspected IP
type IPPeerStat struct {
	PeerIP         string  `json:"peer_ip"`
	PeerHostname   string  `json:"peer_hostname,omitempty"`
	RxBytes        uint64  `json:"rx_bytes"` // Inbound to inspected IP
	TxBytes        uint64  `json:"tx_bytes"` // Outbound from inspected IP
	TotalBytes     uint64  `json:"total_bytes"`
	FormattedBytes string  `json:"formatted_bytes"`
	AvgBps         float64 `json:"avg_bps"`
	FormattedRate  string  `json:"formatted_rate"`
	Flows          uint64  `json:"flows"`
	TopPort        uint16  `json:"top_port"`
	TopApp         string  `json:"top_app"`
	Percentage     float64 `json:"percentage"`
}

// IPInterfaceStat summarizes traffic traversing each exporter interface for the inspected IP
type IPInterfaceStat struct {
	ExporterIP     string  `json:"exporter_ip"`
	DeviceName     string  `json:"device_name"`
	IfIndex        uint32  `json:"if_index"`
	IfName         string  `json:"if_name"`
	RxBytes        uint64  `json:"rx_bytes"`
	TxBytes        uint64  `json:"tx_bytes"`
	TotalBytes     uint64  `json:"total_bytes"`
	FormattedBytes string  `json:"formatted_bytes"`
	AvgBps         float64 `json:"avg_bps"`
	FormattedRate  string  `json:"formatted_rate"`
	Percentage     float64 `json:"percentage"`
}

// IPAppStat summarizes protocols & destination ports used by the inspected IP
type IPAppStat struct {
	AppName        string  `json:"app_name"`
	Proto          string  `json:"proto"`
	Port           uint16  `json:"port"`
	TotalBytes     uint64  `json:"total_bytes"`
	FormattedBytes string  `json:"formatted_bytes"`
	Flows          uint64  `json:"flows"`
	Percentage     float64 `json:"percentage"`
}

// IPProfileResponse is the complete diagnostic profile for a typed IP address
type IPProfileResponse struct {
	IP                string            `json:"ip"`
	Hostname          string            `json:"hostname,omitempty"`
	HostSource        string            `json:"host_source,omitempty"`
	SubnetName        string            `json:"subnet_name,omitempty"`
	Department        string            `json:"department,omitempty"`
	IsInternal        bool              `json:"is_internal"`
	DataSource        string            `json:"data_source"`
	QueryTimeMs       float64           `json:"query_time_ms"`
	TotalBytes        uint64            `json:"total_bytes"`
	FormattedTotal    string            `json:"formatted_total"`
	RxBytes           uint64            `json:"rx_bytes"`
	FormattedRx       string            `json:"formatted_rx"`
	TxBytes           uint64            `json:"tx_bytes"`
	FormattedTx       string            `json:"formatted_tx"`
	TotalPackets      uint64            `json:"total_packets"`
	TotalFlows        uint64            `json:"total_flows"`
	AvgRxBps          float64           `json:"avg_rx_bps"`
	AvgTxBps          float64           `json:"avg_tx_bps"`
	AvgTotalBps       float64           `json:"avg_total_bps"`
	PeakTotalBps      float64           `json:"peak_total_bps"`
	PeakRxBps         float64           `json:"peak_rx_bps"`
	PeakTxBps         float64           `json:"peak_tx_bps"`
	TrendPoints       []TrendPoint      `json:"trend_points"`
	TopInterfaces     []IPInterfaceStat `json:"top_interfaces"`
	TopPeers          []IPPeerStat      `json:"top_peers"`
	TopApps           []IPAppStat       `json:"top_apps"`
	RecentSessions      []SessionItem     `json:"recent_sessions"`
	SessionsNotice      string            `json:"sessions_notice,omitempty"`
	MultiExporterCount  int               `json:"multi_exporter_count,omitempty"`
	MultiExporterNotice string            `json:"multi_exporter_notice,omitempty"`
}

// IPSuggestItem represents an autocomplete match for IP / Hostname quick lookup
type IPSuggestItem struct {
	IP         string `json:"ip"`
	Hostname   string `json:"hostname,omitempty"`
	Source     string `json:"source,omitempty"`
	SubnetName string `json:"subnet_name,omitempty"`
}
