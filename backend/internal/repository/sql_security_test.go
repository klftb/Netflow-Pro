package repository

import (
	"testing"
	"time"

	"flow-analytics-backend/internal/model"
)

func TestValidateIPOrCIDR(t *testing.T) {
	validCases := []struct {
		raw       string
		allowCIDR bool
		wantNorm  string
		wantCIDR  bool
	}{
		{" 192.0.2.10 ", false, "192.0.2.10", false},
		{"192.0.2.0/24", true, "192.0.2.0/24", true},
		{"2001:db8::1", false, "2001:db8::1", false},
		{"", true, "", false},
	}

	for _, tc := range validCases {
		norm, isCIDR, err := ValidateIPOrCIDR(tc.raw, tc.allowCIDR)
		if err != nil {
			t.Errorf("ValidateIPOrCIDR(%q, %v) unexpected error: %v", tc.raw, tc.allowCIDR, err)
			continue
		}
		if norm != tc.wantNorm || isCIDR != tc.wantCIDR {
			t.Errorf("ValidateIPOrCIDR(%q, %v) = (%q, %v), want (%q, %v)", tc.raw, tc.allowCIDR, norm, isCIDR, tc.wantNorm, tc.wantCIDR)
		}
	}

	invalidPayloads := []struct {
		raw       string
		allowCIDR bool
	}{
		{"1.1.1.1\\' OR 1=1--", true},
		{"1.1.1.1'; DROP TABLE ntopng.flows_raw;--", true},
		{"192.0.2.1 OR 1=1", true},
		{"192.0.2.0/99", true},
		{"192.0.2.0/24", false},
		{"not-an-ip", false},
	}

	for _, tc := range invalidPayloads {
		if _, _, err := ValidateIPOrCIDR(tc.raw, tc.allowCIDR); err == nil {
			t.Errorf("expected error for invalid/SQLi input %q (allowCIDR=%v), got nil", tc.raw, tc.allowCIDR)
		}
	}
}

func TestAppendDirectionalFlowIPFilters(t *testing.T) {
	var conds []string
	var args []interface{}
	err := appendDirectionalFlowIPFilters("192.0.2.1", "198.51.100.0/24", "203.0.113.5", "all", &conds, &args)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(conds) != 2 {
		t.Fatalf("expected 2 filter clauses, got %d: %v", len(conds), conds)
	}
	if len(args) != 5 {
		t.Fatalf("expected 5 positional ? args (exporter + 4 directional src/dst), got %d: %v", len(args), args)
	}

	// Malicious injection attempt must fail immediately before building SQL
	var badConds []string
	var badArgs []interface{}
	if err := appendDirectionalFlowIPFilters("192.0.2.1\\'", "", "", "all", &badConds, &badArgs); err == nil {
		t.Fatal("expected SQL injection exporter_ip payload to be rejected")
	}
}

func TestBuildInternalAndIgnorePredicates(t *testing.T) {
	pred := buildInternalIPPredicate("src_ip", []string{
		"10.3.11.0/24",
		"172.16.5.0/24",
		"192.168.1.0/24",
		"100.64.10.0/24",
		"203.0.113.0/24",
		"203.0.113.128/25",
		"invalid-cidr'; DROP TABLE",
		"2001:db8::/32",
	})
	if pred == "" {
		t.Fatal("expected non-empty internal IP predicate")
	}
	if !containsAll(pred, []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "203.0.113.0/24"}) {
		t.Fatalf("missing expected CIDRs in predicate: %s", pred)
	}
	if containsAny(pred, []string{"10.3.11.0/24", "172.16.5.0/24", "192.168.1.0/24", "100.64.10.0/24", "203.0.113.128/25"}) {
		t.Fatalf("redundant covered subnets should be collapsed out of predicate: %s", pred)
	}
	if containsAny(pred, []string{"DROP TABLE", "invalid-cidr", "2001:db8"}) {
		t.Fatalf("unexpected invalid/IPv6 CIDR in IPv4 predicate: %s", pred)
	}

	ignore := buildIgnoreIPPredicate("src_ip", "10.3.10.50, 10.3.251.0/24, bad';--")
	if !containsAll(ignore, []string{"src_ip = '10.3.10.50'", "isIPAddressInRange(src_ip, '10.3.251.0/24')"}) {
		t.Fatalf("unexpected ignore predicate: %s", ignore)
	}
	if containsAny(ignore, []string{"bad", "--"}) {
		t.Fatalf("SQLi payload leaked into ignore predicate: %s", ignore)
	}
}

func TestIPResolverIsInternalAndDetail(t *testing.T) {
	res := NewIPResolver()
	res.netboxMap["10.40.6.86"] = "build-srv01"
	if !res.IsInternalIP("10.40.6.86") {
		t.Fatal("expected 10.40.6.86 to be internal")
	}
	if res.IsInternalIP("172.1.10.5") {
		t.Fatal("172.1.10.5 is NOT RFC1918 and must not be marked internal")
	}
	if !res.IsInternalIP("172.16.5.4") {
		t.Fatal("expected 172.16.5.4 to be internal RFC1918")
	}
	_, hn, src, _, _ := res.ResolveDetail("10.40.6.86")
	if hn != "build-srv01" || src != "Netbox" {
		t.Fatalf("unexpected ResolveDetail: hn=%q src=%q", hn, src)
	}
}

func TestPadTrendPoints(t *testing.T) {
	loc := time.Local
	start := time.Date(2026, 12, 18, 14, 0, 0, 0, loc)
	end := time.Date(2026, 12, 18, 14, 4, 0, 0, loc)
	pts := []model.TrendPoint{
		{Timestamp: "2026-12-18 14:01:00", RxBps: 8000, TxBps: 2000, TotalBps: 10000},
		{Timestamp: "2026-12-18 14:03:00", RxBps: 4000, TxBps: 1000, TotalBps: 5000},
	}
	filled := padTrendPoints(pts, start, end, 60)
	if len(filled) != 5 {
		t.Fatalf("expected 5 filled buckets (14:00..14:04), got %d: %+v", len(filled), filled)
	}
	if filled[0].TotalBps != 0 || filled[2].TotalBps != 0 || filled[4].TotalBps != 0 {
		t.Fatalf("expected zero-filled idle buckets, got %+v", filled)
	}
	if filled[1].RxBps != 8000 || filled[3].RxBps != 4000 {
		t.Fatalf("expected preserved real points, got %+v", filled)
	}
}

func TestBuildSessionOrderClause_Whitelist(t *testing.T) {
	if got := buildSessionOrderClause("duration", "asc"); got != "(toUnixTimestamp(last_switched) - toUnixTimestamp(first_switched)) ASC" {
		t.Fatalf("unexpected duration asc order clause: %q", got)
	}
	if got := buildSessionOrderClause("bytes; DROP TABLE flows_raw", "desc"); got != "bytes DESC" {
		t.Fatalf("SQLi payload in sort_by was not neutralized: %q", got)
	}
	if got := buildSessionOrderClause("pkts", "DESC"); got != "pkts DESC" {
		t.Fatalf("unexpected pkts order clause: %q", got)
	}
}

func TestBuildAppFilterCondition_DynamicAppMapping(t *testing.T) {
	apps := []model.AppMappingItem{
		{Proto: 6, Port: 443, AppName: "HTTPS", Category: "Web / Encrypted"},
		{Proto: 6, Port: 9443, AppName: "GitLab-Custom", Category: "DevOps"},
	}
	cond := buildAppFilterCondition("GitLab-Custom", apps)
	if cond != "((proto = 6 AND (dst_port = 9443 OR src_port = 9443)))" {
		t.Fatalf("unexpected dynamic app filter clause: %q", cond)
	}
	webCond := buildAppFilterCondition("web", apps)
	if !containsAll(webCond, []string{"proto = 6", "443"}) {
		t.Fatalf("expected web alias to match app_mapping HTTPS: %q", webCond)
	}
}

func TestTrendSQL_NoPrefix172(t *testing.T) {
	sql := buildTrendQuerySQL(true, "2026-12-18 10:00:00", "2026-12-18 11:00:00", 60, model.TrendRequest{}, nil, []string{"172.16.0.0/12", "198.51.100.0/24"})
	if containsAny(sql, []string{"startsWith(dst_ip, '172.')", "startsWith(src_ip, '172.')"}) {
		t.Fatalf("trend SQL still uses unsafe startsWith('172.'): %s", sql)
	}
	if !containsAll(sql, []string{"isIPAddressInRange(dst_ip, '172.16.0.0/12')", "isIPAddressInRange(src_ip, '198.51.100.0/24')"}) {
		t.Fatalf("trend SQL missing CIDR range checks: %s", sql)
	}
}

func containsAll(s string, subs []string) bool {
	for _, sub := range subs {
		found := false
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
	}
	return false
}

func TestAggregateSubnetsByIPStats(t *testing.T) {
	groups := []model.BusinessGroup{
		{GroupID: 1, GroupName: "CQIDC-Server", CIDR: "10.36.6.0/24", Department: "CQIDC_DC", Source: "Netbox", Site: "CQIDC", Role: "CQIDC_DC"},
		{GroupID: 2, GroupName: "Office", CIDR: "10.3.11.0/24", Department: "IT", Source: "Local"},
	}
	stats := []ipTrafficStat{
		{ip: "10.36.6.13", bytes: 1000, flows: 5},
		{ip: "10.36.6.20", bytes: 3000, flows: 10},
		{ip: "10.3.11.44", bytes: 4000, flows: 20},
		{ip: "8.8.8.8", bytes: 9999, flows: 99},
	}
	out := aggregateSubnetsByIPStats(groups, stats)
	if len(out) != 2 {
		t.Fatalf("expected 2 items, got %d", len(out))
	}
	if out[0].Source != "Netbox" || out[0].Site != "CQIDC" || out[0].Role != "CQIDC_DC" {
		t.Fatalf("missing source/site/role metadata: %+v", out[0])
	}
	if out[0].Bytes != 4000 || out[0].ActiveIPCount != 2 || out[0].Percentage != 50.0 {
		t.Fatalf("unexpected group 0 aggregation: %+v", out[0])
	}
	if out[1].Bytes != 4000 || out[1].ActiveIPCount != 1 || out[1].Percentage != 50.0 {
		t.Fatalf("unexpected group 1 aggregation: %+v", out[1])
	}
}

func TestSortPortLabels(t *testing.T) {
	sorted := sortPortLabels([]string{"TCP/443", "UDP/53", "TCP/22", "TCP/135", "UDP/161", "TCP/22"})
	want := []string{"TCP/22", "TCP/22", "UDP/53", "TCP/135", "UDP/161", "TCP/443"}
	for i, w := range want {
		if sorted[i] != w {
			t.Fatalf("index %d: got %q, want %q (all=%v)", i, sorted[i], w, sorted)
		}
	}
}

func TestIsReverseReplyTraffic(t *testing.T) {
	// 1. Server->client mirrored reply on high ports (real false positive pattern) -> must suppress
	replyFwd := scanPairStats{
		srcIP: "203.0.113.67", dstIP: "10.0.10.44",
		dpCnt: 261, spCnt: 132, flows: 263, pkts: 6113,
		medSrcPort: 35130, medDstPort: 59915,
	}
	replyRev := reversePairStats{dpCnt: 132, spCnt: 261, flows: 263, pkts: 5552}
	if !isReverseReplyTraffic(replyFwd, replyRev) {
		t.Fatal("expected mirrored high-port server->client reply traffic to be suppressed")
	}

	// 2. Original client->server initiator direction -> must NOT be suppressed as a reply
	initFwd := scanPairStats{
		srcIP: "10.0.10.44", dstIP: "203.0.113.67",
		dpCnt: 132, spCnt: 261, flows: 263, pkts: 5552,
		medSrcPort: 59915, medDstPort: 35130,
	}
	initRev := reversePairStats{dpCnt: 261, spCnt: 132, flows: 263, pkts: 6113}
	if isReverseReplyTraffic(initFwd, initRev) {
		t.Fatal("client->server initiator direction must not be suppressed as reverse reply")
	}

	// 3. Real one-way SYN scan (no reverse flows) -> must NOT be suppressed
	synScan := scanPairStats{
		srcIP: "203.0.113.88", dstIP: "10.0.1.5",
		dpCnt: 500, spCnt: 20, flows: 500, pkts: 500,
		medSrcPort: 45000, medDstPort: 48000,
	}
	if isReverseReplyTraffic(synScan, reversePairStats{}) {
		t.Fatal("one-way scan with no reverse traffic must never be suppressed")
	}

	// 4. High-port scan receiving only 1-pkt RST replies -> must NOT be suppressed
	rstRev := reversePairStats{dpCnt: 20, spCnt: 500, flows: 500, pkts: 500}
	if isReverseReplyTraffic(synScan, rstRev) {
		t.Fatal("scan receiving only 1-pkt RST responses must not be suppressed")
	}
}

func TestApplyDeviceOverviewTotals_NoDoubleCount(t *testing.T) {
	dev := &model.DeviceOverviewItem{
		ExporterIP: "198.51.100.1",
		Interfaces: []model.DeviceInterfaceStat{
			{IfIndex: 6, IfName: "port13", HasFlow: true, TotalBytes: 1000, FlowCount: 10, RxBps: 800, TxBps: 200},
			{IfIndex: 18, IfName: "Vlan-901", HasFlow: true, TotalBytes: 1000, FlowCount: 10, RxBps: 200, TxBps: 800},
			{IfIndex: 17, IfName: "Vlan-12", HasFlow: false, TotalBytes: 500, FlowCount: 5, RxBps: 999, TxBps: 999},
		},
	}
	applyDeviceOverviewTotals(dev, 1000, 10, true)
	if dev.TotalIfCount != 3 || dev.SamplingIfCount != 2 {
		t.Fatalf("unexpected interface counts: total=%d sampling=%d", dev.TotalIfCount, dev.SamplingIfCount)
	}
	if dev.TotalBytes != 1000 || dev.TotalFlows != 10 {
		t.Fatalf("expected deduplicated totals (1000, 10), got (%d, %d)", dev.TotalBytes, dev.TotalFlows)
	}
	if dev.TotalRxBps != 1000 || dev.TotalTxBps != 1000 {
		t.Fatalf("expected active rx/tx sum (1000, 1000), got (%.0f, %.0f)", dev.TotalRxBps, dev.TotalTxBps)
	}

	applyDeviceOverviewTotals(dev, 0, 0, false)
	if dev.TotalBytes != 0 || dev.TotalFlows != 0 {
		t.Fatalf("expected zero totals when hasDedup=false, got (%d, %d)", dev.TotalBytes, dev.TotalFlows)
	}
}

func TestFilterConfirmedExposures_ExactTupleAndServerReply(t *testing.T) {
	// 1. Real external RDP hit with exact 4-tuple reverse reply -> must trigger
	realRDP := exposureCandidate{srcIP: "203.0.113.10", srcPort: 54321, dstIP: "10.0.10.5", dstPort: 3389, flows: 3, bytesSum: 9000, expIP: "198.51.100.1"}
	// 2. Unrelated HTTPS reply must NOT count as reverse packets for 3389 (only exact 4-tuple matches)
	oneWayScan := exposureCandidate{srcIP: "203.0.113.20", srcPort: 45678, dstIP: "10.0.10.6", dstPort: 3389, flows: 1, bytesSum: 60, expIP: "198.51.100.1"}
	// 3. Non-standard external app server replying to >=3 ephemeral ports on internal client -> must suppress
	nonStdReply := exposureCandidate{srcIP: "203.0.113.30", srcPort: 9443, dstIP: "10.0.10.7", dstPort: 3389, flows: 1, bytesSum: 9400, expIP: "198.51.100.1"}

	revMap := map[string]uint64{
		exposureTupleKey("10.0.10.5", 3389, "203.0.113.10", 54321): 24,
		exposureTupleKey("10.0.10.6", 443, "203.0.113.20", 12345):  805, // wrong port pair
		exposureTupleKey("10.0.10.7", 3389, "203.0.113.30", 9443):  13,
	}
	serverReplies := map[string]bool{
		"203.0.113.30:9443|10.0.10.7": true,
	}

	hits := filterConfirmedExposures([]exposureCandidate{realRDP, oneWayScan, nonStdReply}, revMap, serverReplies)
	if len(hits) != 1 || hits[0].DstIP != "10.0.10.5" || hits[0].RevPackets != 24 {
		t.Fatalf("expected only realRDP (24 rev pkts), got: %+v", hits)
	}
}
