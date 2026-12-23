package repository

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"flow-analytics-backend/internal/model"
)

const (
	highRiskSweepPortsSQL    = "22,23,135,139,445,1433,3306,3389,5432,5900,5985,5986,6379,27017"
	highRiskExposurePortsSQL = "22,23,135,139,445,1433,1521,3306,3389,5432,5900,5985,5986,6379,9200,11211,27017"
	commonServerSrcPortsSQL  = "20,21,22,25,53,80,110,123,143,443,465,587,993,995,8080,8443"
)

// QueryHostSweepSources detects single sources contacting many distinct destination IPs
// on the same high-risk TCP management/database port within the last 15 minutes (slow horizontal spread).
func (r *ClickHouseRepo) QueryHostSweepSources(ctx context.Context, minTargets uint64, ignoreCIDRs string) ([]model.HostSweepHit, error) {
	if minTargets < 5 {
		minTargets = 5
	}
	whereParts := []string{
		"first_switched >= now() - INTERVAL 15 MINUTE",
		"proto = 6",
		fmt.Sprintf("dst_port IN (%s)", highRiskSweepPortsSQL),
		fmt.Sprintf("NOT (src_port IN (%s) AND dst_port >= 1024)", highRiskSweepPortsSQL),
		fmt.Sprintf("NOT (src_port IN (%s) AND dst_port >= 1024)", commonServerSrcPortsSQL),
	}
	if ignoreExpr := buildIgnoreIPPredicate("src_ip", ignoreCIDRs); ignoreExpr != "" {
		whereParts = append(whereParts, ignoreExpr)
	}

	query := fmt.Sprintf(`
		SELECT
			src_ip,
			dst_port,
			uniqExact(dst_ip) AS tgt_cnt,
			count() AS fl,
			sum(bytes) AS bytes_sum,
			any(exporter_ip) AS exp_ip,
			groupUniqArray(15)(dst_ip) AS sample_targets
		FROM ntopng.flows_raw
		WHERE %s
		GROUP BY src_ip, dst_port
		HAVING tgt_cnt >= %d
		ORDER BY tgt_cnt DESC, fl DESC
		LIMIT 20
		SETTINGS max_threads = 4
	`, strings.Join(whereParts, " AND "), minTargets)

	rows, err := r.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hits []model.HostSweepHit
	for rows.Next() {
		var h model.HostSweepHit
		var sampleTargets []string
		if err := rows.Scan(&h.SrcIP, &h.DstPort, &h.TargetCount, &h.FlowCount, &h.TotalBytes, &h.ExporterIP, &sampleTargets); err != nil {
			continue
		}
		h.Proto = 6
		portLabel := fmt.Sprintf("TCP/%d", h.DstPort)
		sort.Strings(sampleTargets)
		for _, tgtIP := range sampleTargets {
			h.Targets = append(h.Targets, model.PortScanTarget{
				TargetIP:     tgtIP,
				ScannedPorts: 1,
				SamplePorts:  []string{portLabel},
			})
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(hits) > 0 {
		subMap := r.fetchHostSweepSubnets(ctx, hits)
		for i := range hits {
			key := fmt.Sprintf("%s|%d", hits[i].SrcIP, hits[i].DstPort)
			if subs := subMap[key]; len(subs) > 0 {
				hits[i].TargetSubnets = subs
			}
		}
	}
	return hits, nil
}

func (r *ClickHouseRepo) fetchHostSweepSubnets(ctx context.Context, hits []model.HostSweepHit) map[string][]model.SubnetHit {
	out := make(map[string][]model.SubnetHit, len(hits))
	var tuples []string
	var args []interface{}
	for _, h := range hits {
		cleanIP, _, err := ValidateIPOrCIDR(h.SrcIP, false)
		if err != nil || cleanIP == "" {
			continue
		}
		tuples = append(tuples, "(?, ?)")
		args = append(args, cleanIP, h.DstPort)
	}
	if len(tuples) == 0 {
		return out
	}
	q := fmt.Sprintf(`
		SELECT
			src_ip,
			dst_port,
			extract(dst_ip, '^([0-9]+\\.[0-9]+\\.[0-9]+)\\.') AS slash24,
			uniqExact(dst_ip) AS host_cnt
		FROM ntopng.flows_raw
		WHERE first_switched >= now() - INTERVAL 15 MINUTE
		  AND proto = 6
		  AND (src_ip, dst_port) IN (%s)
		GROUP BY src_ip, dst_port, slash24
		HAVING slash24 != ''
		ORDER BY src_ip, dst_port, host_cnt DESC
		SETTINGS max_threads = 4
	`, strings.Join(tuples, ","))

	rows, err := r.conn.Query(ctx, q, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var srcIP, prefix string
		var dstPort uint16
		var cnt uint64
		if rows.Scan(&srcIP, &dstPort, &prefix, &cnt) != nil || prefix == "" {
			continue
		}
		key := fmt.Sprintf("%s|%d", srcIP, dstPort)
		if len(out[key]) >= 20 {
			continue
		}
		out[key] = append(out[key], model.SubnetHit{
			Subnet:    prefix + ".0/24",
			HostCount: cnt,
		})
	}
	return out
}

type exposureCandidate struct {
	srcIP    string
	srcPort  uint16
	dstIP    string
	dstPort  uint16
	flows    uint64
	bytesSum uint64
	expIP    string
}

func exposureTupleKey(srcIP string, srcPort uint16, dstIP string, dstPort uint16) string {
	return fmt.Sprintf("%s:%d|%s:%d", srcIP, srcPort, dstIP, dstPort)
}

func (r *ClickHouseRepo) fetchExposureReversePackets(ctx context.Context, cands []exposureCandidate) map[string]uint64 {
	out := make(map[string]uint64, len(cands))
	if len(cands) == 0 {
		return out
	}
	var tuples []string
	var args []interface{}
	seen := make(map[string]bool, len(cands))
	for _, c := range cands {
		revSrc, _, err1 := ValidateIPOrCIDR(c.dstIP, false)
		revDst, _, err2 := ValidateIPOrCIDR(c.srcIP, false)
		if err1 != nil || err2 != nil || revSrc == "" || revDst == "" {
			continue
		}
		key := exposureTupleKey(revSrc, c.dstPort, revDst, c.srcPort)
		if seen[key] {
			continue
		}
		seen[key] = true
		tuples = append(tuples, "(?, ?, ?, ?)")
		args = append(args, revSrc, c.dstPort, revDst, c.srcPort)
	}
	if len(tuples) == 0 {
		return out
	}
	revSQL := fmt.Sprintf(`
		SELECT src_ip, src_port, dst_ip, dst_port, sum(pkts) AS rev_pkts
		FROM ntopng.flows_raw
		WHERE first_switched >= now() - INTERVAL 6 MINUTE
		  AND proto = 6
		  AND (src_ip, src_port, dst_ip, dst_port) IN (%s)
		GROUP BY src_ip, src_port, dst_ip, dst_port
		SETTINGS max_threads = 4
	`, strings.Join(tuples, ","))

	rows, err := r.conn.Query(ctx, revSQL, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var sIP, dIP string
		var sPort, dPort uint16
		var revPkts uint64
		if rows.Scan(&sIP, &sPort, &dIP, &dPort, &revPkts) == nil {
			out[exposureTupleKey(sIP, sPort, dIP, dPort)] = revPkts
		}
	}
	return out
}

// fetchMultiPortServerReplies identifies (src_ip, src_port, dst_ip) triples replying to >=3 distinct
// ephemeral client dst_ports (e.g. non-standard external HTTPS/app servers returning packets to a client
// whose OS ephemeral port happened to land on 3389/5432/etc.).
func (r *ClickHouseRepo) fetchMultiPortServerReplies(ctx context.Context, cands []exposureCandidate) map[string]bool {
	out := make(map[string]bool)
	if len(cands) == 0 {
		return out
	}
	var tuples []string
	var args []interface{}
	seen := make(map[string]bool, len(cands))
	for _, c := range cands {
		sIP, _, err1 := ValidateIPOrCIDR(c.srcIP, false)
		dIP, _, err2 := ValidateIPOrCIDR(c.dstIP, false)
		if err1 != nil || err2 != nil || sIP == "" || dIP == "" {
			continue
		}
		key := fmt.Sprintf("%s:%d|%s", sIP, c.srcPort, dIP)
		if seen[key] {
			continue
		}
		seen[key] = true
		tuples = append(tuples, "(?, ?, ?)")
		args = append(args, sIP, c.srcPort, dIP)
	}
	if len(tuples) == 0 {
		return out
	}
	q := fmt.Sprintf(`
		SELECT src_ip, src_port, dst_ip, uniqExact(dst_port) AS dp_cnt
		FROM ntopng.flows_raw
		WHERE first_switched >= now() - INTERVAL 6 MINUTE
		  AND proto = 6
		  AND (src_ip, src_port, dst_ip) IN (%s)
		GROUP BY src_ip, src_port, dst_ip
		HAVING dp_cnt >= 3
		SETTINGS max_threads = 4
	`, strings.Join(tuples, ","))
	rows, err := r.conn.Query(ctx, q, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var sIP, dIP string
		var sPort uint16
		var cnt uint64
		if rows.Scan(&sIP, &sPort, &dIP, &cnt) == nil {
			out[fmt.Sprintf("%s:%d|%s", sIP, sPort, dIP)] = true
		}
	}
	return out
}

// filterConfirmedExposures keeps only exact 4-tuple bidirectional sessions and drops server->client
// ephemeral replies where one external (src_ip, src_port) replied to >=3 distinct dst_ports on dst_ip.
func filterConfirmedExposures(cands []exposureCandidate, revMap map[string]uint64, serverReplies map[string]bool) []model.ExposureHit {
	type expAgg struct {
		hit  model.ExposureHit
		srcs map[string]bool
	}
	grouped := make(map[string]*expAgg)
	for _, c := range cands {
		if serverReplies[fmt.Sprintf("%s:%d|%s", c.srcIP, c.srcPort, c.dstIP)] {
			continue
		}
		revPkts := revMap[exposureTupleKey(c.dstIP, c.dstPort, c.srcIP, c.srcPort)]
		if revPkts < 2 {
			continue // Filter out one-way blocked scans and single-packet RST drops
		}
		key := fmt.Sprintf("%s|%d", c.dstIP, c.dstPort)
		g, ok := grouped[key]
		if !ok {
			g = &expAgg{
				hit: model.ExposureHit{
					DstIP:      c.dstIP,
					DstPort:    c.dstPort,
					Proto:      6,
					ExporterIP: c.expIP,
				},
				srcs: make(map[string]bool),
			}
			grouped[key] = g
		}
		g.hit.FlowCount += c.flows
		g.hit.TotalBytes += c.bytesSum
		g.hit.RevPackets += revPkts
		if !g.srcs[c.srcIP] {
			g.srcs[c.srcIP] = true
			if len(g.hit.SampleSrcIPs) < 10 {
				g.hit.SampleSrcIPs = append(g.hit.SampleSrcIPs, c.srcIP)
			}
		}
	}
	var hits []model.ExposureHit
	for _, g := range grouped {
		g.hit.ExternalSrcCount = uint64(len(g.srcs))
		sort.Strings(g.hit.SampleSrcIPs)
		hits = append(hits, g.hit)
	}
	return hits
}

// QueryHighRiskExposures detects internal hosts/ports accepting bidirectional TCP sessions
// from public source IPs on high-risk ports (ignoring blocked one-way scans and server replies).
func (r *ClickHouseRepo) QueryHighRiskExposures(ctx context.Context, minExternalSrc uint64, extraCIDRs []string, ignoreCIDRs string) ([]model.ExposureHit, error) {
	if minExternalSrc < 1 {
		minExternalSrc = 1
	}
	intSrc := buildInternalIPPredicate("src_ip", extraCIDRs)
	intDst := buildInternalIPPredicate("dst_ip", extraCIDRs)
	whereParts := []string{
		"first_switched >= now() - INTERVAL 5 MINUTE",
		"proto = 6",
		fmt.Sprintf("NOT (%s)", intSrc),
		intDst,
		fmt.Sprintf("dst_port IN (%s)", highRiskExposurePortsSQL),
		// Exclude responses from standard public server ports when a client ephemeral port lands on 3389/5432/etc.
		fmt.Sprintf("src_port NOT IN (%s)", commonServerSrcPortsSQL),
	}
	if ignoreExpr := buildIgnoreIPPredicate("dst_ip", ignoreCIDRs); ignoreExpr != "" {
		whereParts = append(whereParts, ignoreExpr)
	}

	candSQL := fmt.Sprintf(`
		SELECT
			src_ip,
			src_port,
			dst_ip,
			dst_port,
			count() AS fl,
			sum(bytes) AS bytes_sum,
			any(exporter_ip) AS exp_ip
		FROM ntopng.flows_raw
		WHERE %s
		GROUP BY src_ip, src_port, dst_ip, dst_port
		ORDER BY fl DESC, bytes_sum DESC
		LIMIT 60
		SETTINGS max_threads = 4
	`, strings.Join(whereParts, " AND "))

	rows, err := r.conn.Query(ctx, candSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var cands []exposureCandidate
	for rows.Next() {
		var c exposureCandidate
		if rows.Scan(&c.srcIP, &c.srcPort, &c.dstIP, &c.dstPort, &c.flows, &c.bytesSum, &c.expIP) == nil {
			cands = append(cands, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(cands) == 0 {
		return nil, nil
	}

	revMap := r.fetchExposureReversePackets(ctx, cands)
	serverReplies := r.fetchMultiPortServerReplies(ctx, cands)
	rawHits := filterConfirmedExposures(cands, revMap, serverReplies)
	var hits []model.ExposureHit
	for _, h := range rawHits {
		if h.ExternalSrcCount < minExternalSrc {
			continue
		}
		hits = append(hits, h)
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].ExternalSrcCount != hits[j].ExternalSrcCount {
			return hits[i].ExternalSrcCount > hits[j].ExternalSrcCount
		}
		return hits[i].FlowCount > hits[j].FlowCount
	})
	if len(hits) > 20 {
		hits = hits[:20]
	}
	return hits, nil
}

// QueryExfiltrationUploads identifies internal hosts uploading disproportionately large traffic
// to external public IPs over the last 15 minutes (requiring upload >= minUploadBytes and upload >= download*minRatio).
func (r *ClickHouseRepo) QueryExfiltrationUploads(ctx context.Context, minUploadBytes uint64, minRatio float64, extraCIDRs []string, ignoreCIDRs string) ([]model.ExfiltrationHit, error) {
	if minUploadBytes == 0 {
		minUploadBytes = 1024 * 1024 * 1024 // 1 GiB default
	}
	if minRatio <= 0 {
		minRatio = 2.0
	}
	intSrc := buildInternalIPPredicate("src_ip", extraCIDRs)
	intDst := buildInternalIPPredicate("dst_ip", extraCIDRs)
	ignoreFilter := ""
	if expr := buildIgnoreIPPredicate("internal_ip", ignoreCIDRs); expr != "" {
		ignoreFilter = "WHERE " + expr
	}

	query := fmt.Sprintf(`
		SELECT
			internal_ip,
			sumIf(bytes, dir = 1) AS upload_bytes,
			sumIf(bytes, dir = 2) AS download_bytes,
			uniqExactIf(ext_ip, dir = 1) AS ext_peers,
			countIf(dir = 1) AS up_flows,
			anyIf(exporter_ip, dir = 1) AS exp_ip
		FROM (
			SELECT
				if(%s, src_ip, dst_ip) AS internal_ip,
				if(%s, dst_ip, src_ip) AS ext_ip,
				if(%s, 1, 2) AS dir,
				bytes,
				exporter_ip
			FROM ntopng.flows_raw
			WHERE first_switched >= now() - INTERVAL 15 MINUTE
			  AND (%s) != (%s)
		)
		%s
		GROUP BY internal_ip
		HAVING upload_bytes >= %d AND toFloat64(upload_bytes) >= toFloat64(download_bytes) * %.2f
		ORDER BY upload_bytes DESC
		LIMIT 15
		SETTINGS max_threads = 4
	`, intSrc, intSrc, intSrc, intSrc, intDst, ignoreFilter, minUploadBytes, minRatio)

	rows, err := r.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hits []model.ExfiltrationHit
	var srcIPs []string
	for rows.Next() {
		var h model.ExfiltrationHit
		if err := rows.Scan(&h.SrcIP, &h.UploadBytes, &h.DownloadBytes, &h.ExtPeerCount, &h.FlowCount, &h.ExporterIP); err != nil {
			continue
		}
		if h.DownloadBytes > 0 {
			h.Ratio = float64(h.UploadBytes) / float64(h.DownloadBytes)
		} else {
			h.Ratio = float64(h.UploadBytes)
		}
		hits = append(hits, h)
		srcIPs = append(srcIPs, h.SrcIP)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		return nil, nil
	}

	// Enrich top 5 external destinations per offending internal host
	placeholders := make([]string, 0, len(srcIPs))
	args := make([]interface{}, 0, len(srcIPs))
	for _, ip := range srcIPs {
		clean, _, err := ValidateIPOrCIDR(ip, false)
		if err != nil || clean == "" {
			continue
		}
		placeholders = append(placeholders, "?")
		args = append(args, clean)
	}
	if len(placeholders) > 0 {
		peerSQL := fmt.Sprintf(`
			SELECT src_ip, dst_ip, sum(bytes) AS b, count() AS fl
			FROM ntopng.flows_raw
			WHERE first_switched >= now() - INTERVAL 15 MINUTE
			  AND src_ip IN (%s)
			  AND NOT (%s)
			GROUP BY src_ip, dst_ip
			ORDER BY src_ip, b DESC
			LIMIT 5 BY src_ip
			SETTINGS max_threads = 4
		`, strings.Join(placeholders, ","), intDst)

		if pRows, pErr := r.conn.Query(ctx, peerSQL, args...); pErr == nil {
			defer pRows.Close()
			peerMap := make(map[string][]model.ExfilPeerItem, len(srcIPs))
			for pRows.Next() {
				var sIP, dIP string
				var b, fl uint64
				if pRows.Scan(&sIP, &dIP, &b, &fl) == nil {
					peerMap[sIP] = append(peerMap[sIP], model.ExfilPeerItem{IP: dIP, Bytes: b, Flows: fl})
				}
			}
			for i := range hits {
				hits[i].TopPeers = peerMap[hits[i].SrcIP]
			}
		}
	}
	return hits, nil
}

// QueryFloodAndTunnelSignals scans the last 2 minutes of flows_raw for three high-precision signals:
// SYN_FLOOD, UDP_AMPLIFICATION (external src_port 53/123/1900/11211/389/161 with avg >=350B), and ICMP_TUNNEL (avg >=250B).
func (r *ClickHouseRepo) QueryFloodAndTunnelSignals(ctx context.Context, warnPkts uint64, extraCIDRs []string, ignoreCIDRs string) ([]model.FloodTunnelHit, error) {
	if warnPkts < 100 {
		warnPkts = 100
	}
	icmpWarnPkts := warnPkts / 10
	if icmpWarnPkts < 200 {
		icmpWarnPkts = 200
	}
	var hits []model.FloodTunnelHit

	// 1. SYN Flood (pure SYN without ACK, small avg packet <= 120B)
	synWhere := []string{
		"first_switched >= now() - INTERVAL 2 MINUTE",
		"proto = 6",
		"bitAnd(tcp_flags, 2) = 2",
		"bitAnd(tcp_flags, 16) = 0",
	}
	if expr := buildIgnoreIPPredicate("dst_ip", ignoreCIDRs); expr != "" {
		synWhere = append(synWhere, expr)
	}
	synSQL := fmt.Sprintf(`
		SELECT dst_ip, dst_port, sum(pkts) AS pk, sum(bytes) AS b, count() AS fl, any(exporter_ip) AS exp_ip
		FROM ntopng.flows_raw
		WHERE %s
		GROUP BY dst_ip, dst_port
		HAVING pk >= %d AND (b / greatest(pk, 1)) <= 120
		ORDER BY pk DESC
		LIMIT 10
		SETTINGS max_threads = 4
	`, strings.Join(synWhere, " AND "), warnPkts)
	if rows, err := r.conn.Query(ctx, synSQL); err == nil {
		for rows.Next() {
			var h model.FloodTunnelHit
			if rows.Scan(&h.DstIP, &h.Port, &h.Packets, &h.Bytes, &h.FlowCount, &h.ExporterIP) == nil {
				h.SignalKind = "SYN_FLOOD"
				h.Proto = 6
				if h.Packets > 0 {
					h.AvgPktBytes = float64(h.Bytes) / float64(h.Packets)
				}
				hits = append(hits, h)
			}
		}
		_ = rows.Close()
	}

	// 2. UDP Amplification / Reflection (public responder -> internal host, oversized avg >= 350B)
	intSrc := buildInternalIPPredicate("src_ip", extraCIDRs)
	intDst := buildInternalIPPredicate("dst_ip", extraCIDRs)
	ampWhere := []string{
		"first_switched >= now() - INTERVAL 2 MINUTE",
		"proto = 17",
		"src_port IN (53,123,1900,11211,389,161)",
		fmt.Sprintf("NOT (%s)", intSrc),
		intDst,
	}
	if expr := buildIgnoreIPPredicate("dst_ip", ignoreCIDRs); expr != "" {
		ampWhere = append(ampWhere, expr)
	}
	ampSQL := fmt.Sprintf(`
		SELECT dst_ip, src_port, sum(pkts) AS pk, sum(bytes) AS b, count() AS fl, any(exporter_ip) AS exp_ip
		FROM ntopng.flows_raw
		WHERE %s
		GROUP BY dst_ip, src_port
		HAVING pk >= %d AND (b / greatest(pk, 1)) >= 350
		ORDER BY pk DESC
		LIMIT 10
		SETTINGS max_threads = 4
	`, strings.Join(ampWhere, " AND "), warnPkts)
	if rows, err := r.conn.Query(ctx, ampSQL); err == nil {
		for rows.Next() {
			var h model.FloodTunnelHit
			if rows.Scan(&h.DstIP, &h.Port, &h.Packets, &h.Bytes, &h.FlowCount, &h.ExporterIP) == nil {
				h.SignalKind = "UDP_AMPLIFICATION"
				h.Proto = 17
				if h.Packets > 0 {
					h.AvgPktBytes = float64(h.Bytes) / float64(h.Packets)
				}
				hits = append(hits, h)
			}
		}
		_ = rows.Close()
	}

	// 3. ICMP Tunnel / Oversized ICMP Flood (normal ping is ~64-98B; avg >= 250B indicates tunneling/payload abuse)
	icmpWhere := []string{
		"first_switched >= now() - INTERVAL 2 MINUTE",
		"proto = 1",
	}
	if expr := buildIgnoreIPPredicate("src_ip", ignoreCIDRs); expr != "" {
		icmpWhere = append(icmpWhere, expr)
	}
	if expr := buildIgnoreIPPredicate("dst_ip", ignoreCIDRs); expr != "" {
		icmpWhere = append(icmpWhere, expr)
	}
	icmpSQL := fmt.Sprintf(`
		SELECT src_ip, dst_ip, sum(pkts) AS pk, sum(bytes) AS b, count() AS fl, any(exporter_ip) AS exp_ip
		FROM ntopng.flows_raw
		WHERE %s
		GROUP BY src_ip, dst_ip
		HAVING pk >= %d AND (b / greatest(pk, 1)) >= 250
		ORDER BY pk DESC
		LIMIT 10
		SETTINGS max_threads = 4
	`, strings.Join(icmpWhere, " AND "), icmpWarnPkts)
	if rows, err := r.conn.Query(ctx, icmpSQL); err == nil {
		for rows.Next() {
			var h model.FloodTunnelHit
			if rows.Scan(&h.SrcIP, &h.DstIP, &h.Packets, &h.Bytes, &h.FlowCount, &h.ExporterIP) == nil {
				h.SignalKind = "ICMP_TUNNEL"
				h.Proto = 1
				if h.Packets > 0 {
					h.AvgPktBytes = float64(h.Bytes) / float64(h.Packets)
				}
				hits = append(hits, h)
			}
		}
		_ = rows.Close()
	}

	return hits, nil
}
