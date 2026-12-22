#!/usr/bin/env python3
"""Unit tests for NetFlow v5/v9/IPFIX sampling rate scaling and sFlow v5 decoding."""

import socket
import struct
import time
import unittest
from flow_collector import FlowCollector, KafkaFlowWriter, clamp_flow_timestamps


def _build_eth_vlan_ipv4_tcp(src_ip, dst_ip, src_port, dst_port):
    eth_hdr = b"\xaa\xbb\xcc\xdd\xee\xff" + b"\x11\x22\x33\x44\x55\x66" + struct.pack("!H", 0x8100)
    vlan_tag = struct.pack("!HH", 100, 0x0800)  # VLAN 100 -> IPv4
    ip_hdr = struct.pack(
        "!BBHHHBBH4s4s",
        0x45, 0x00, 40, 1, 0, 64, 6, 0,
        socket.inet_aton(src_ip),
        socket.inet_aton(dst_ip),
    )
    tcp_hdr = struct.pack("!HHIIBBHHH", src_port, dst_port, 1, 0, 0x50, 0x18, 65535, 0, 0)
    return eth_hdr + vlan_tag + ip_hdr + tcp_hdr


class TestFlowCollectorPhase1(unittest.TestCase):
    def setUp(self):
        self.col = FlowCollector(bind_sockets=False)

    def test_netflow_v5_sampling_scaling(self):
        # Sampling mode=1 (0x4000) | interval=500 -> 0x41F4
        sampling_field = (1 << 14) | 500
        hdr = struct.pack("!HHIIIIBBH", 5, 1, 10000, 1700000000, 0, 1, 0, 0, sampling_field)
        rec = struct.pack(
            "!4s4s4sHHIIIIHHBBBBHHBBH",
            socket.inet_aton("10.40.6.86"),
            socket.inet_aton("8.8.8.8"),
            socket.inet_aton("10.3.255.1"),
            1, 6, 2, 3000, 9000, 10000, 54321, 443, 0, 0x18, 6, 0, 0, 0, 24, 24, 0,
        )
        flows = self.col.parse_v5(hdr + rec, "10.23.251.238")
        self.assertEqual(len(flows), 1)
        self.assertEqual(flows[0]["IN_BYTES"], 3000 * 500)
        self.assertEqual(flows[0]["IN_PKTS"], 2 * 500)
        self.assertEqual(flows[0]["IPV4_SRC_ADDR"], "10.40.6.86")

    def test_netflow_v9_options_template_sampling_and_override(self):
        # Packet 1: Options Template (FlowSet ID=1) + Template (FlowSet ID=0)
        # Options Template 256: scope_len=4 (SAMPLER_ID=48, len=1), opt_len=4 (SAMPLER_RANDOM_INTERVAL=50, len=4)
        opt_tpl_body = struct.pack("!HHH", 256, 4, 4) + struct.pack("!HH", 48, 1) + struct.pack("!HH", 50, 4)
        opt_fs = struct.pack("!HH", 1, 4 + len(opt_tpl_body)) + opt_tpl_body

        # Data Template 257: SRC_IP(4), DST_IP(4), L4_SRC(2), L4_DST(2), PROTO(1), BYTES(4), PKTS(4), SAMPLER_ID(1)
        tpl_fields = [(8, 4), (12, 4), (7, 2), (11, 2), (4, 1), (1, 4), (2, 4), (48, 1)]
        data_tpl_body = struct.pack("!HH", 257, len(tpl_fields)) + b"".join(struct.pack("!HH", t, l) for t, l in tpl_fields)
        tpl_fs = struct.pack("!HH", 0, 4 + len(data_tpl_body)) + data_tpl_body

        # Options Data Set 256: sampler_id=1, interval=100
        opt_data_rec = struct.pack("!BI", 1, 100)
        opt_data_fs = struct.pack("!HH", 256, 4 + len(opt_data_rec)) + opt_data_rec

        # Data Set 257
        data_rec = struct.pack(
            "!4s4sHHBIIB",
            socket.inet_aton("10.3.10.25"),
            socket.inet_aton("1.1.1.1"),
            50000, 443, 6, 1500, 1, 1,
        )
        data_fs = struct.pack("!HH", 257, 4 + len(data_rec)) + data_rec

        v9_hdr = struct.pack("!HHIIII", 9, 4, 20000, 1700000100, 1, 99)
        flows = self.col.parse_v9(v9_hdr + opt_fs + tpl_fs + opt_data_fs + data_fs, "10.3.255.225")
        self.assertEqual(len(flows), 1)
        self.assertEqual(flows[0]["IN_BYTES"], 1500 * 100)
        self.assertEqual(flows[0]["IN_PKTS"], 100)

        # Verify manual exporter override beats auto-detected packet interval
        class FakeLoader:
            def get_override(self, ip):
                return 500 if ip == "10.3.255.225" else 0
        self.col.sampling_loader = FakeLoader()
        flows_override = self.col.parse_v9(v9_hdr + data_fs, "10.3.255.225")
        self.assertEqual(flows_override[0]["IN_BYTES"], 1500 * 500)

    def test_sflow_v5_flow_sample_with_vlan(self):
        raw_frame = _build_eth_vlan_ipv4_tcp("10.40.6.10", "172.16.8.20", 41234, 3306)
        raw_pkt_hdr = struct.pack("!IIII", 1, 1400, 4, len(raw_frame)) + raw_frame
        flow_record = struct.pack("!II", 1, len(raw_pkt_hdr)) + raw_pkt_hdr
        # Format 1 Flow Sample: seq=1, src_id=1, sampling_rate=1000, pool=1000, drops=0, in_if=12, out_if=24, num_rec=1
        sample_body = struct.pack("!IIIIIIII", 1, 1, 1000, 1000, 0, 12, 24, 1) + flow_record
        sample_hdr = struct.pack("!II", 1, len(sample_body)) + sample_body
        # sFlow v5 Header: ver=5, addr_type=1(IPv4), agent_ip, sub_agent=0, seq=1, uptime=5000, num_samples=1
        sflow_hdr = struct.pack("!II4sIIII", 5, 1, socket.inet_aton("10.3.251.1"), 0, 1, 5000, 1)

        flows = self.col.process_packet(sflow_hdr + sample_hdr, "10.3.251.1", proto_hint="sflow")
        self.assertEqual(len(flows), 1)
        f = flows[0]
        self.assertEqual(f["IPV4_SRC_ADDR"], "10.40.6.10")
        self.assertEqual(f["IPV4_DST_ADDR"], "172.16.8.20")
        self.assertEqual(f["L4_SRC_PORT"], 41234)
        self.assertEqual(f["L4_DST_PORT"], 3306)
        self.assertEqual(f["PROTOCOL"], 6)
        self.assertEqual(f["INPUT_SNMP"], 12)
        self.assertEqual(f["OUTPUT_SNMP"], 24)
        self.assertEqual(f["IN_BYTES"], 1400 * 1000)
        self.assertEqual(f["IN_PKTS"], 1000)

    def test_timestamp_clamping_drops_future_and_stale(self):
        now_ts = 1797920000
        # Future clock drift (e.g. year 2032) must clamp to now
        fs, ls = clamp_flow_timestamps(1965308446, 1965308450, now_ts)
        self.assertEqual((fs, ls), (now_ts, now_ts))
        # Stale timestamp (>7d old) must clamp to now
        fs2, ls2 = clamp_flow_timestamps(now_ts - 30 * 86400, now_ts - 20, now_ts)
        self.assertEqual((fs2, ls2), (now_ts, now_ts))
        # Valid recent range must stay unchanged
        fs3, ls3 = clamp_flow_timestamps(now_ts - 60, now_ts - 5, now_ts)
        self.assertEqual((fs3, ls3), (now_ts - 60, now_ts - 5))
        # Reversed timestamps clamp last_switched >= first_switched
        fs4, ls4 = clamp_flow_timestamps(now_ts - 10, now_ts - 50, now_ts)
        self.assertEqual((fs4, ls4), (now_ts - 10, now_ts - 10))


class TestKafkaFlowWriter(unittest.TestCase):
    def test_kafka_retry_requeue_and_recovery(self):
        sent_batches = []
        state = {"fail_times": 2}

        class FakeFuture:
            def __init__(self, should_fail):
                self.should_fail = should_fail

            def get(self, timeout=5):
                if self.should_fail:
                    raise RuntimeError("broker temporarily unreachable")
                return True

        class FakeProducer:
            def send(self, topic, value=None, key=None):
                if state["fail_times"] > 0:
                    state["fail_times"] -= 1
                    return FakeFuture(True)
                sent_batches.append((topic, value.decode("utf-8"), key.decode("utf-8") if key else ""))
                return FakeFuture(False)

            def close(self, timeout=2):
                pass

        writer = KafkaFlowWriter(
            "127.0.0.1:9092",
            topic="netflow-raw",
            max_batch=10,
            flush_interval=0.05,
            max_buffer=50,
            producer_factory=FakeProducer,
        )
        try:
            writer.enqueue([
                {"IPV4_SRC_ADDR": "10.1.1.1", "IPV4_DST_ADDR": "8.8.8.8", "IN_BYTES": 1200, "IN_PKTS": 2, "EXPORTER_IPV4_ADDRESS": "10.3.255.254"},
                {"IPV4_SRC_ADDR": "10.1.1.2", "IPV4_DST_ADDR": "1.1.1.1", "IN_BYTES": 2400, "IN_PKTS": 4, "EXPORTER_IPV4_ADDRESS": "10.3.255.254"},
            ])
            deadline = time.time() + 4.0
            while writer.total_sent < 2 and time.time() < deadline:
                time.sleep(0.05)
            self.assertEqual(writer.total_sent, 2)
            self.assertEqual(writer.total_retries, 2)
            self.assertEqual(len(sent_batches), 1)
            self.assertEqual(sent_batches[0][0], "netflow-raw")
            self.assertEqual(len(sent_batches[0][1].splitlines()), 2)
        finally:
            writer.stop()


if __name__ == "__main__":
    unittest.main()
