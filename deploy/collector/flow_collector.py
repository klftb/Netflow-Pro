#!/usr/bin/env python3
"""
NetFlow / IPFIX / sFlow v5 Collector Bridge for NetFlow Pro
Listens for NetFlow v5/v9, IPFIX (UDP 2055) and sFlow v5 (UDP 6343),
applies automatic & per-exporter sampling rate scaling, and writes to ClickHouse / ZeroMQ.
"""

import sys
import os
import time
import struct
import socket
import selectors
import json
import logging
import argparse
import signal
import queue
import threading
import collections
import urllib.request
import urllib.parse
import urllib.error
try:
    import zmq
except ImportError:
    zmq = None
try:
    from kafka import KafkaProducer
except ImportError:
    KafkaProducer = None

# Field IDs for NetFlow v9, IPFIX, and Cisco ASA/Firepower NSEL
NF9_IN_BYTES = 1
NF9_IN_PKTS = 2
NF9_PROTOCOL = 4
NF9_SRC_TOS = 5
NF9_TCP_FLAGS = 6
NF9_L4_SRC_PORT = 7
NF9_IPV4_SRC_ADDR = 8
NF9_INPUT_SNMP = 10
NF9_L4_DST_PORT = 11
NF9_IPV4_DST_ADDR = 12
NF9_OUTPUT_SNMP = 14
NF9_LAST_SWITCHED = 21
NF9_FIRST_SWITCHED = 22
NF9_IPV6_SRC_ADDR = 27
NF9_IPV6_DST_ADDR = 28
NF9_SAMPLING_INTERVAL = 34
NF9_SAMPLING_ALGORITHM = 35
NF9_FLOW_SAMPLER_ID = 48
NF9_FLOW_SAMPLER_MODE = 49
NF9_FLOW_SAMPLER_RANDOM_INTERVAL = 50
NF9_IP_PROTOCOL_VERSION = 60
NF9_IN_PERMANENT_BYTES = 85
NF9_FLOW_START_MSEC = 152
NF9_FLOW_END_MSEC = 153
NF9_POST_NAT_SRC_IPV4 = 225
NF9_POST_NAT_DST_IPV4 = 226
NF9_POST_NAT_SRC_PORT = 227
NF9_POST_NAT_DST_PORT = 228
NF9_INITIATOR_OCTETS = 231
NF9_RESPONDER_OCTETS = 232
NF9_FW_EVENT = 233
IPFIX_SELECTOR_ALGORITHM = 304
IPFIX_SAMPLING_PACKET_INTERVAL = 305
IPFIX_SAMPLING_SIZE = 309
IPFIX_SAMPLING_POPULATION = 310
NF9_EVENT_TIME_MSEC = 323

FIELD_NAMES = {
    NF9_IN_BYTES: "IN_BYTES",
    NF9_IN_PKTS: "IN_PKTS",
    NF9_PROTOCOL: "PROTOCOL",
    NF9_SRC_TOS: "SRC_TOS",
    NF9_TCP_FLAGS: "TCP_FLAGS",
    NF9_L4_SRC_PORT: "L4_SRC_PORT",
    NF9_IPV4_SRC_ADDR: "IPV4_SRC_ADDR",
    NF9_INPUT_SNMP: "INPUT_SNMP",
    NF9_L4_DST_PORT: "L4_DST_PORT",
    NF9_IPV4_DST_ADDR: "IPV4_DST_ADDR",
    NF9_OUTPUT_SNMP: "OUTPUT_SNMP",
    NF9_LAST_SWITCHED: "LAST_SWITCHED",
    NF9_FIRST_SWITCHED: "FIRST_SWITCHED",
    NF9_IPV6_SRC_ADDR: "IPV6_SRC_ADDR",
    NF9_IPV6_DST_ADDR: "IPV6_DST_ADDR",
    NF9_SAMPLING_INTERVAL: "SAMPLING_INTERVAL",
    NF9_FLOW_SAMPLER_ID: "FLOW_SAMPLER_ID",
    NF9_FLOW_SAMPLER_RANDOM_INTERVAL: "FLOW_SAMPLER_RANDOM_INTERVAL",
    NF9_POST_NAT_SRC_IPV4: "POST_NAT_SRC_IPV4_ADDR",
    NF9_POST_NAT_DST_IPV4: "POST_NAT_DST_IPV4_ADDR",
    NF9_POST_NAT_SRC_PORT: "POST_NAPT_SRC_TRANSPORT_PORT",
    NF9_POST_NAT_DST_PORT: "POST_NAPT_DST_TRANSPORT_PORT",
    IPFIX_SAMPLING_PACKET_INTERVAL: "SAMPLING_PACKET_INTERVAL",
    IPFIX_SAMPLING_SIZE: "SAMPLING_SIZE",
    IPFIX_SAMPLING_POPULATION: "SAMPLING_POPULATION",
}


MAX_FUTURE_SKEW_SEC = 600        # 10 minutes
MAX_PAST_SKEW_SEC = 7 * 86400    # 7 days


def clamp_flow_timestamps(first_sw, last_sw, now_ts, max_future=MAX_FUTURE_SKEW_SEC, max_past=MAX_PAST_SKEW_SEC):
    """Clamp corrupted/clock-drifted exporter timestamps into [now-7d, now+10m] to prevent bogus partitions."""
    lo = now_ts - max_past
    hi = now_ts + max_future
    try:
        fs = int(first_sw) if first_sw else 0
    except (TypeError, ValueError):
        fs = 0
    try:
        ls = int(last_sw) if last_sw else 0
    except (TypeError, ValueError):
        ls = 0

    if fs < lo or fs > hi:
        fs = now_ts
    if ls < lo or ls > hi:
        ls = now_ts
    if ls < fs:
        ls = fs
    return fs, ls


def flow_to_ch_row(f):
    src_ip = f.get("IPV4_SRC_ADDR") or f.get("IPV6_SRC_ADDR") or ""
    dst_ip = f.get("IPV4_DST_ADDR") or f.get("IPV6_DST_ADDR") or ""
    if not src_ip or not dst_ip:
        return None

    now_ts = int(time.time())
    first_sw, last_sw = clamp_flow_timestamps(f.get("FIRST_SWITCHED"), f.get("LAST_SWITCHED"), now_ts)

    def to_dt(ts):
        try:
            return time.strftime('%Y-%m-%d %H:%M:%S', time.localtime(ts))
        except Exception:
            return time.strftime('%Y-%m-%d %H:%M:%S', time.localtime(now_ts))

    return {
        "first_switched": to_dt(first_sw),
        "last_switched": to_dt(last_sw),
        "src_ip": src_ip,
        "dst_ip": dst_ip,
        "src_port": int(f.get("L4_SRC_PORT", 0)),
        "dst_port": int(f.get("L4_DST_PORT", 0)),
        "proto": int(f.get("PROTOCOL", 0)),
        "tcp_flags": int(f.get("TCP_FLAGS", 0)),
        "bytes": int(f.get("IN_BYTES", 0)),
        "pkts": int(f.get("IN_PKTS", 0)),
        "in_snmp": int(f.get("INPUT_SNMP", 0)),
        "out_snmp": int(f.get("OUTPUT_SNMP", 0)),
        "tos": int(f.get("SRC_TOS", f.get("TOS", 0))),
        "exporter_ip": f.get("EXPORTER_IPV4_ADDRESS", "")
    }


def extract_clickhouse_base_url(ch_endpoint):
    if not ch_endpoint:
        return ""
    parsed = urllib.parse.urlsplit(ch_endpoint)
    if not parsed.scheme or not parsed.netloc:
        return ""
    return f"{parsed.scheme}://{parsed.netloc}/"


class SamplingConfigLoader:
    """Periodically syncs manual sampling_rate overrides from ClickHouse ntopng.exporter_devices."""

    def __init__(self, ch_endpoint, refresh_interval=30.0):
        self.base_url = extract_clickhouse_base_url(ch_endpoint)
        self.refresh_interval = refresh_interval
        self.lock = threading.RLock()
        self.overrides = {}  # exporter_ip -> int sampling_rate
        self.running = bool(self.base_url)
        self.worker = None
        if self.running:
            self.refresh_once()
            self.worker = threading.Thread(target=self._run, daemon=True, name="SamplingConfigLoader")
            self.worker.start()

    def refresh_once(self):
        if not self.base_url:
            return
        query = urllib.parse.quote("SELECT exporter_ip, ifNull(sampling_rate, 0) AS sr FROM ntopng.exporter_devices FINAL WHERE sampling_rate > 0 FORMAT JSONEachRow")
        url = f"{self.base_url}?query={query}"
        try:
            with urllib.request.urlopen(url, timeout=3) as resp:
                if resp.status != 200:
                    return
                raw = resp.read().decode("utf-8", errors="ignore")
            new_map = {}
            for line in raw.splitlines():
                line = line.strip()
                if not line:
                    continue
                obj = json.loads(line)
                ip = str(obj.get("exporter_ip", "")).strip()
                sr = int(obj.get("sr", 0) or 0)
                if ip and sr > 0:
                    new_map[ip] = sr
            with self.lock:
                self.overrides = new_map
        except Exception:
            # Keep previous cached overrides if ClickHouse is momentarily unreachable
            pass

    def _run(self):
        while self.running:
            time.sleep(self.refresh_interval)
            if self.running:
                self.refresh_once()

    def get_override(self, exporter_ip):
        with self.lock:
            return self.overrides.get(exporter_ip, 0)

    def stop(self):
        self.running = False


class ClickHouseWriter:
    def __init__(self, endpoint="http://127.0.0.1:8123/?query=INSERT+INTO+ntopng.flows_raw+FORMAT+JSONEachRow", max_batch=2000, flush_interval=2.0):
        self.endpoint = endpoint
        self.max_batch = max_batch
        self.flush_interval = flush_interval
        self.queue = queue.Queue(maxsize=100000)
        self.running = True
        self.total_inserted = 0
        self.worker = threading.Thread(target=self._run, daemon=True, name="ClickHouseWriter")
        self.worker.start()
        logging.info(f"ClickHouse batch writer started (endpoint: {self.endpoint})")

    def enqueue(self, flows):
        for f in flows:
            row = flow_to_ch_row(f)
            if row:
                try:
                    self.queue.put_nowait(row)
                except queue.Full:
                    pass

    def _flush_batch(self, batch):
        if not batch:
            return
        lines = [json.dumps(r) for r in batch]
        payload = "\n".join(lines).encode('utf-8')
        try:
            req = urllib.request.Request(self.endpoint, data=payload, headers={"Content-Type": "application/json"})
            with urllib.request.urlopen(req, timeout=5) as resp:
                if resp.status == 200:
                    self.total_inserted += len(batch)
        except Exception as e:
            logging.error(f"ClickHouse insert error ({len(batch)} rows): {e}")

    def _run(self):
        batch = []
        last_flush = time.time()
        while self.running or not self.queue.empty():
            try:
                row = self.queue.get(timeout=0.5)
                batch.append(row)
            except queue.Empty:
                pass

            now = time.time()
            if len(batch) >= self.max_batch or (batch and (now - last_flush) >= self.flush_interval):
                self._flush_batch(batch)
                batch = []
                last_flush = now

    def stop(self):
        self.running = False
        if self.worker.is_alive():
            self.worker.join(timeout=2.0)


class KafkaFlowWriter:
    """Bounded-memory asynchronous Kafka flow producer with automatic reconnect & retry backoff."""

    def __init__(
        self,
        brokers,
        topic="netflow-raw",
        max_batch=200,
        flush_interval=0.5,
        max_buffer=200000,
        producer_factory=None,
    ):
        if isinstance(brokers, str):
            self.brokers = [b.strip() for b in brokers.split(",") if b.strip()]
        else:
            self.brokers = [str(b).strip() for b in (brokers or []) if str(b).strip()]
        self.topic = topic or "netflow-raw"
        self.max_batch = max(1, int(max_batch))
        self.flush_interval = float(flush_interval)
        self.max_buffer = max(100, int(max_buffer))
        self.buffer = collections.deque(maxlen=self.max_buffer)
        self.cond = threading.Condition()
        self.running = True
        self.total_sent = 0
        self.total_dropped = 0
        self.total_retries = 0
        self._last_err_log = 0.0
        self._producer = None
        self._producer_factory = producer_factory or self._default_producer_factory
        self.worker = threading.Thread(target=self._run, daemon=True, name="KafkaFlowWriter")
        self.worker.start()
        logging.info(f"Kafka flow producer started (brokers={self.brokers}, topic={self.topic}, max_buffer={self.max_buffer})")

    def _default_producer_factory(self):
        if KafkaProducer is None:
            raise RuntimeError("kafka-python package not installed")
        return KafkaProducer(
            bootstrap_servers=self.brokers,
            acks="all",
            retries=2,
            max_in_flight_requests_per_connection=2,
            linger_ms=50,
            api_version_auto_timeout_ms=5000,
        )

    def _ensure_producer(self):
        if self._producer is None:
            self._producer = self._producer_factory()
        return self._producer

    def _close_producer(self):
        if self._producer is not None:
            try:
                self._producer.close(timeout=2)
            except Exception:
                pass
            self._producer = None

    def enqueue(self, flows):
        rows = []
        for f in flows:
            row = flow_to_ch_row(f)
            if row:
                rows.append(row)
        if not rows:
            return
        with self.cond:
            overflow = max(0, (len(self.buffer) + len(rows)) - self.max_buffer)
            if overflow > 0:
                self.total_dropped += overflow
            self.buffer.extend(rows)
            self.cond.notify()

    def _pop_batch(self):
        with self.cond:
            if not self.buffer and self.running:
                self.cond.wait(timeout=self.flush_interval)
            batch = []
            while self.buffer and len(batch) < self.max_batch:
                batch.append(self.buffer.popleft())
            return batch

    def _requeue_front(self, batch):
        if not batch:
            return
        with self.cond:
            space = max(0, self.max_buffer - len(self.buffer))
            to_push = batch[-space:] if space > 0 else []
            dropped = len(batch) - len(to_push)
            if dropped > 0:
                self.total_dropped += dropped
            for row in reversed(to_push):
                self.buffer.appendleft(row)

    def flush_batch(self, batch):
        if not batch:
            return True
        payload = "\n".join(json.dumps(r) for r in batch).encode("utf-8")
        key_str = str(batch[0].get("exporter_ip", "")).encode("utf-8")
        try:
            prod = self._ensure_producer()
            fut = prod.send(self.topic, value=payload, key=key_str if key_str else None)
            fut.get(timeout=5)
            self.total_sent += len(batch)
            return True
        except Exception as e:
            self.total_retries += 1
            now = time.time()
            if now - self._last_err_log >= 5.0:
                logging.warning(f"Kafka produce error ({len(batch)} rows buffered for retry): {e}")
                self._last_err_log = now
            self._close_producer()
            return False

    def _run(self):
        backoff = 0.5
        while self.running or len(self.buffer) > 0:
            batch = self._pop_batch()
            if not batch:
                continue
            if self.flush_batch(batch):
                backoff = 0.5
            else:
                self._requeue_front(batch)
                if not self.running:
                    break
                time.sleep(backoff)
                backoff = min(5.0, backoff * 2.0)

        self._close_producer()

    def stop(self):
        with self.cond:
            self.running = False
            self.cond.notify_all()
        if self.worker.is_alive():
            self.worker.join(timeout=3.0)


class FlowCollector:
    def __init__(
        self,
        udp_host="0.0.0.0",
        udp_port=2055,
        sflow_port=6343,
        zmq_endpoint="tcp://127.0.0.1:5556",
        ch_endpoint=None,
        default_sampling_rate=1,
        bind_sockets=True,
        kafka_brokers="",
        kafka_topic="netflow-raw",
        kafka_max_buffer=200000,
    ):
        self.udp_host = udp_host
        self.udp_port = udp_port
        self.sflow_port = sflow_port
        self.zmq_endpoint = zmq_endpoint
        self.default_sampling_rate = max(1, int(default_sampling_rate or 1))
        self.kafka_brokers = (kafka_brokers or "").strip()
        self.kafka_writer = (
            KafkaFlowWriter(self.kafka_brokers, topic=kafka_topic, max_buffer=kafka_max_buffer)
            if self.kafka_brokers
            else None
        )
        # When Kafka buffering is enabled, ClickHouse ingestion runs asynchronously via Kafka Consumer Worker
        self.ch_writer = ClickHouseWriter(ch_endpoint) if (ch_endpoint and not self.kafka_writer) else None
        self.sampling_loader = SamplingConfigLoader(ch_endpoint) if ch_endpoint else None
        self.running = True
        self.templates = {}          # (exporter_ip, source_id, template_id) -> [(type, len), ...]
        self.options_templates = {}  # (exporter_ip, source_id, template_id) -> [(type, len), ...]
        self.samplers = {}           # (exporter_ip, source_id, sampler_id|None) -> int sampling_interval
        self.msg_id = 1
        self.total_pkts = 0
        self.total_flows = 0

        self.context = None
        self.pub_socket = None
        self.udp_sock = None
        self.sflow_sock = None
        self.selector = None

        if bind_sockets:
            # Setup ZeroMQ PUB Socket
            if zmq is not None:
                self.context = zmq.Context()
                self.pub_socket = self.context.socket(zmq.PUB)
                self.pub_socket.bind(self.zmq_endpoint)
                logging.info(f"ZeroMQ PUB bound to {self.zmq_endpoint}")
            else:
                logging.warning("pyzmq not installed; ZeroMQ PUB forwarding disabled")

            self.selector = selectors.DefaultSelector()

            # Setup NetFlow / IPFIX UDP Socket
            if self.udp_port and self.udp_port > 0:
                self.udp_sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
                self.udp_sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
                self.udp_sock.bind((self.udp_host, self.udp_port))
                self.udp_sock.setblocking(False)
                self.selector.register(self.udp_sock, selectors.EVENT_READ, data="netflow")
                logging.info(f"UDP NetFlow/IPFIX listener bound to {self.udp_host}:{self.udp_port}")

            # Setup sFlow v5 UDP Socket
            if self.sflow_port and self.sflow_port > 0:
                self.sflow_sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
                self.sflow_sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
                self.sflow_sock.bind((self.udp_host, self.sflow_port))
                self.sflow_sock.setblocking(False)
                self.selector.register(self.sflow_sock, selectors.EVENT_READ, data="sflow")
                logging.info(f"UDP sFlow v5 listener bound to {self.udp_host}:{self.sflow_port}")

    def stop(self):
        self.running = False
        if self.sampling_loader:
            self.sampling_loader.stop()
        if self.kafka_writer:
            self.kafka_writer.stop()
        if self.ch_writer:
            self.ch_writer.stop()

    def resolve_sampling_rate(self, exporter_ip, packet_rate=1):
        override = self.sampling_loader.get_override(exporter_ip) if self.sampling_loader else 0
        if override and override > 0:
            return int(override)
        if packet_rate and packet_rate > 1:
            return int(packet_rate)
        if self.default_sampling_rate > 1:
            return self.default_sampling_rate
        return 1

    def send_to_zmq(self, flows):
        if not flows or not self.pub_socket:
            return
        payload = json.dumps(flows)
        payload_bytes = payload.encode('utf-8')

        url = b"flow\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"
        hdr = struct.pack("!16sBBHI", url, 1, 0, min(len(payload_bytes), 65535), self.msg_id)
        self.msg_id = (self.msg_id + 1) & 0xFFFFFFFF

        try:
            self.pub_socket.send_multipart([hdr, payload_bytes], zmq.NOBLOCK)
            self.total_flows += len(flows)
        except Exception as e:
            logging.warning(f"Failed to publish to ZMQ: {e}")

    def parse_v5(self, data, exporter_ip):
        if len(data) < 24:
            return []
        version, count, sys_uptime, unix_secs, unix_nsecs, flow_seq, engine_type, engine_id, sampling = struct.unpack(
            "!HHIIIIBBH", data[:24]
        )
        sample_mode = (sampling >> 14) & 0x03
        sample_interval = sampling & 0x3FFF
        detected_rate = sample_interval if (sample_mode != 0 and sample_interval > 1) else 1
        eff_rate = self.resolve_sampling_rate(exporter_ip, detected_rate)

        flows = []
        offset = 24
        for _ in range(count):
            if offset + 48 > len(data):
                break
            (
                src, dst, nexthop, in_snmp, out_snmp, pkts, octets,
                first, last, src_port, dst_port, pad, flags, proto,
                tos, src_as, dst_as, src_mask, dst_mask, pad2
            ) = struct.unpack("!4s4s4sHHIIIIHHBBBBHHBBH", data[offset:offset + 48])
            offset += 48

            src_ip = socket.inet_ntoa(src)
            dst_ip = socket.inet_ntoa(dst)

            first_switched = unix_secs - (sys_uptime - first) // 1000 if sys_uptime >= first else unix_secs
            last_switched = unix_secs - (sys_uptime - last) // 1000 if sys_uptime >= last else unix_secs
            if last_switched < first_switched:
                last_switched = first_switched

            flows.append({
                "IPV4_SRC_ADDR": src_ip,
                "IPV4_DST_ADDR": dst_ip,
                "L4_SRC_PORT": src_port,
                "L4_DST_PORT": dst_port,
                "PROTOCOL": proto,
                "IN_BYTES": octets * eff_rate,
                "IN_PKTS": pkts * eff_rate,
                "TCP_FLAGS": flags,
                "SRC_TOS": tos,
                "FIRST_SWITCHED": first_switched,
                "LAST_SWITCHED": last_switched,
                "INPUT_SNMP": in_snmp,
                "OUTPUT_SNMP": out_snmp,
                "EXPORTER_IPV4_ADDRESS": exporter_ip
            })
        return flows

    def _unpack_int(self, raw):
        length = len(raw)
        if length == 1:
            return raw[0]
        elif length == 2:
            return struct.unpack("!H", raw)[0]
        elif length == 4:
            return struct.unpack("!I", raw)[0]
        elif length == 8:
            return struct.unpack("!Q", raw)[0]
        return 0

    def _record_options_sampling(self, raw, template, exporter_ip, domain_id):
        offset = 0
        fields = {}
        for f_type, f_len in template:
            if offset + f_len > len(raw):
                break
            val_bytes = raw[offset:offset + f_len]
            offset += f_len
            if f_type in (NF9_FLOW_SAMPLER_ID, NF9_FLOW_SAMPLER_RANDOM_INTERVAL, NF9_SAMPLING_INTERVAL,
                          IPFIX_SAMPLING_PACKET_INTERVAL, IPFIX_SAMPLING_SIZE, IPFIX_SAMPLING_POPULATION):
                fields[f_type] = self._unpack_int(val_bytes)

        interval = 0
        for key in (NF9_FLOW_SAMPLER_RANDOM_INTERVAL, NF9_SAMPLING_INTERVAL, IPFIX_SAMPLING_PACKET_INTERVAL):
            if fields.get(key, 0) > 1:
                interval = fields[key]
                break
        if interval <= 1 and fields.get(IPFIX_SAMPLING_SIZE, 0) > 0 and fields.get(IPFIX_SAMPLING_POPULATION, 0) > fields[IPFIX_SAMPLING_SIZE]:
            interval = max(1, fields[IPFIX_SAMPLING_POPULATION] // fields[IPFIX_SAMPLING_SIZE])

        if interval > 1:
            sampler_id = fields.get(NF9_FLOW_SAMPLER_ID)
            if sampler_id is not None:
                self.samplers[(exporter_ip, domain_id, sampler_id)] = interval
            self.samplers[(exporter_ip, domain_id, None)] = interval
            self.samplers[(exporter_ip, None, None)] = interval

    def _parse_flow_record(self, raw, template, base_time, sys_uptime, exporter_ip, domain_id=0):
        offset = 0
        flow = {
            "EXPORTER_IPV4_ADDRESS": exporter_ip,
            "FIRST_SWITCHED": base_time,
            "LAST_SWITCHED": base_time,
            "IN_BYTES": 0,
            "IN_PKTS": 0
        }
        nsel_perm_bytes = 0
        nsel_init_bytes = 0
        nsel_resp_bytes = 0
        nsel_fw_event = 0

        for f_type, f_len in template:
            if offset + f_len > len(raw):
                break
            val_bytes = raw[offset:offset + f_len]
            offset += f_len

            if f_type == NF9_IPV4_SRC_ADDR and f_len == 4:
                flow["IPV4_SRC_ADDR"] = socket.inet_ntoa(val_bytes)
            elif f_type == NF9_IPV4_DST_ADDR and f_len == 4:
                flow["IPV4_DST_ADDR"] = socket.inet_ntoa(val_bytes)
            elif f_type == NF9_IPV6_SRC_ADDR and f_len == 16:
                flow["IPV6_SRC_ADDR"] = socket.inet_ntop(socket.AF_INET6, val_bytes)
            elif f_type == NF9_IPV6_DST_ADDR and f_len == 16:
                flow["IPV6_DST_ADDR"] = socket.inet_ntop(socket.AF_INET6, val_bytes)
            elif f_type in (NF9_L4_SRC_PORT, NF9_L4_DST_PORT, NF9_PROTOCOL, NF9_SRC_TOS, NF9_IN_BYTES,
                            NF9_IN_PKTS, NF9_TCP_FLAGS, NF9_INPUT_SNMP, NF9_OUTPUT_SNMP,
                            NF9_SAMPLING_INTERVAL, NF9_FLOW_SAMPLER_ID, NF9_FLOW_SAMPLER_RANDOM_INTERVAL,
                            NF9_POST_NAT_SRC_PORT, NF9_POST_NAT_DST_PORT,
                            IPFIX_SAMPLING_PACKET_INTERVAL, IPFIX_SAMPLING_SIZE, IPFIX_SAMPLING_POPULATION):
                name = FIELD_NAMES.get(f_type)
                if name:
                    flow[name] = self._unpack_int(val_bytes)
            elif f_type == NF9_IN_PERMANENT_BYTES:
                nsel_perm_bytes = self._unpack_int(val_bytes)
            elif f_type == NF9_INITIATOR_OCTETS:
                nsel_init_bytes = self._unpack_int(val_bytes)
            elif f_type == NF9_RESPONDER_OCTETS:
                nsel_resp_bytes = self._unpack_int(val_bytes)
            elif f_type == NF9_FW_EVENT:
                nsel_fw_event = self._unpack_int(val_bytes)
            elif f_type == NF9_POST_NAT_SRC_IPV4 and f_len == 4:
                flow["POST_NAT_SRC_IPV4_ADDR"] = socket.inet_ntoa(val_bytes)
            elif f_type == NF9_POST_NAT_DST_IPV4 and f_len == 4:
                flow["POST_NAT_DST_IPV4_ADDR"] = socket.inet_ntoa(val_bytes)
            elif f_type in (NF9_FIRST_SWITCHED, NF9_LAST_SWITCHED):
                raw_time = self._unpack_int(val_bytes)
                if sys_uptime is not None and sys_uptime >= raw_time:
                    converted = base_time - (sys_uptime - raw_time) // 1000
                elif raw_time > 1000000000:
                    converted = raw_time // 1000 if raw_time > 20000000000 else raw_time
                else:
                    converted = base_time
                if f_type == NF9_FIRST_SWITCHED:
                    flow["FIRST_SWITCHED"] = converted
                else:
                    flow["LAST_SWITCHED"] = converted
            elif f_type == NF9_FLOW_START_MSEC:
                raw_ms = self._unpack_int(val_bytes)
                if raw_ms > 1000000000000:
                    flow["FIRST_SWITCHED"] = raw_ms // 1000
            elif f_type in (NF9_FLOW_END_MSEC, NF9_EVENT_TIME_MSEC):
                raw_ms = self._unpack_int(val_bytes)
                if raw_ms > 1000000000000:
                    flow["LAST_SWITCHED"] = raw_ms // 1000

        if flow["IN_BYTES"] == 0:
            if (nsel_init_bytes + nsel_resp_bytes) > 0:
                flow["IN_BYTES"] = nsel_init_bytes + nsel_resp_bytes
            elif nsel_perm_bytes > 0:
                flow["IN_BYTES"] = nsel_perm_bytes

        if nsel_fw_event in (1, 3) and flow["IN_BYTES"] == 0:
            return None

        if flow["IN_BYTES"] > 0 and flow["IN_PKTS"] == 0:
            flow["IN_PKTS"] = max(1, flow["IN_BYTES"] // 1000)

        # Resolve sampling rate: record-level -> Options sampler cache -> exporter override / default
        pkt_rate = 1
        for k in ("FLOW_SAMPLER_RANDOM_INTERVAL", "SAMPLING_INTERVAL", "SAMPLING_PACKET_INTERVAL"):
            if flow.get(k, 0) > 1:
                pkt_rate = flow[k]
                break
        if pkt_rate <= 1 and flow.get("SAMPLING_SIZE", 0) > 0 and flow.get("SAMPLING_POPULATION", 0) > flow["SAMPLING_SIZE"]:
            pkt_rate = max(1, flow["SAMPLING_POPULATION"] // flow["SAMPLING_SIZE"])
        if pkt_rate <= 1:
            sid = flow.get("FLOW_SAMPLER_ID")
            if sid is not None and (exporter_ip, domain_id, sid) in self.samplers:
                pkt_rate = self.samplers[(exporter_ip, domain_id, sid)]
            elif (exporter_ip, domain_id, None) in self.samplers:
                pkt_rate = self.samplers[(exporter_ip, domain_id, None)]
            elif (exporter_ip, None, None) in self.samplers:
                pkt_rate = self.samplers[(exporter_ip, None, None)]

        eff_rate = self.resolve_sampling_rate(exporter_ip, pkt_rate)
        if eff_rate > 1:
            flow["IN_BYTES"] *= eff_rate
            flow["IN_PKTS"] *= eff_rate

        if "IPV4_SRC_ADDR" in flow or "IPV6_SRC_ADDR" in flow:
            return flow
        return None

    def parse_v9(self, data, exporter_ip):
        if len(data) < 20:
            return []
        version, count, sys_uptime, unix_secs, seq_num, source_id = struct.unpack("!HHIIII", data[:20])
        offset = 20
        flows = []
        while offset + 4 <= len(data):
            flowset_id, flowset_len = struct.unpack("!HH", data[offset:offset + 4])
            if flowset_len < 4 or offset + flowset_len > len(data):
                break
            fs_data = data[offset + 4:offset + flowset_len]
            offset += flowset_len

            if flowset_id == 0:  # Template FlowSet
                t_off = 0
                while t_off + 4 <= len(fs_data):
                    t_id, f_count = struct.unpack("!HH", fs_data[t_off:t_off + 4])
                    t_off += 4
                    t_fields = []
                    for _ in range(f_count):
                        if t_off + 4 > len(fs_data):
                            break
                        f_type, f_len = struct.unpack("!HH", fs_data[t_off:t_off + 4])
                        t_fields.append((f_type, f_len))
                        t_off += 4
                    self.templates[(exporter_ip, source_id, t_id)] = t_fields
            elif flowset_id == 1:  # Options Template FlowSet
                t_off = 0
                while t_off + 6 <= len(fs_data):
                    t_id, scope_len, opt_len = struct.unpack("!HHH", fs_data[t_off:t_off + 6])
                    t_off += 6
                    field_count = (scope_len + opt_len) // 4
                    t_fields = []
                    for _ in range(field_count):
                        if t_off + 4 > len(fs_data):
                            break
                        f_type, f_len = struct.unpack("!HH", fs_data[t_off:t_off + 4])
                        t_fields.append((f_type, f_len))
                        t_off += 4
                    if t_fields:
                        self.options_templates[(exporter_ip, source_id, t_id)] = t_fields
            elif flowset_id >= 256:  # Data or Options Data FlowSet
                tpl = self.templates.get((exporter_ip, source_id, flowset_id))
                if tpl:
                    rec_len = sum(f[1] for f in tpl)
                    if rec_len > 0:
                        d_off = 0
                        while d_off + rec_len <= len(fs_data):
                            f = self._parse_flow_record(fs_data[d_off:d_off + rec_len], tpl, unix_secs, sys_uptime, exporter_ip, source_id)
                            if f:
                                flows.append(f)
                            d_off += rec_len
                else:
                    opt_tpl = self.options_templates.get((exporter_ip, source_id, flowset_id))
                    if opt_tpl:
                        rec_len = sum(f[1] for f in opt_tpl)
                        if rec_len > 0:
                            d_off = 0
                            while d_off + rec_len <= len(fs_data):
                                self._record_options_sampling(fs_data[d_off:d_off + rec_len], opt_tpl, exporter_ip, source_id)
                                d_off += rec_len
        return flows

    def parse_ipfix(self, data, exporter_ip):
        if len(data) < 16:
            return []
        version, length, export_time, seq_num, obs_domain_id = struct.unpack("!HHIII", data[:16])
        offset = 16
        flows = []
        while offset + 4 <= len(data):
            set_id, set_len = struct.unpack("!HH", data[offset:offset + 4])
            if set_len < 4 or offset + set_len > len(data):
                break
            s_data = data[offset + 4:offset + set_len]
            offset += set_len

            if set_id == 2:  # Template Set
                t_off = 0
                while t_off + 4 <= len(s_data):
                    t_id, f_count = struct.unpack("!HH", s_data[t_off:t_off + 4])
                    t_off += 4
                    t_fields = []
                    for _ in range(f_count):
                        if t_off + 4 > len(s_data):
                            break
                        f_type, f_len = struct.unpack("!HH", s_data[t_off:t_off + 4])
                        t_off += 4
                        if f_type & 0x8000:
                            f_type &= 0x7FFF
                            if t_off + 4 <= len(s_data):
                                t_off += 4
                        t_fields.append((f_type, f_len))
                    self.templates[(exporter_ip, obs_domain_id, t_id)] = t_fields
            elif set_id == 3:  # Options Template Set
                t_off = 0
                while t_off + 6 <= len(s_data):
                    t_id, f_count, scope_count = struct.unpack("!HHH", s_data[t_off:t_off + 6])
                    t_off += 6
                    t_fields = []
                    for _ in range(f_count):
                        if t_off + 4 > len(s_data):
                            break
                        f_type, f_len = struct.unpack("!HH", s_data[t_off:t_off + 4])
                        t_off += 4
                        if f_type & 0x8000:
                            f_type &= 0x7FFF
                            if t_off + 4 <= len(s_data):
                                t_off += 4
                        t_fields.append((f_type, f_len))
                    if t_fields:
                        self.options_templates[(exporter_ip, obs_domain_id, t_id)] = t_fields
            elif set_id >= 256:  # Data or Options Data Set
                tpl = self.templates.get((exporter_ip, obs_domain_id, set_id))
                if tpl:
                    rec_len = sum(f[1] for f in tpl)
                    if rec_len > 0:
                        d_off = 0
                        while d_off + rec_len <= len(s_data):
                            f = self._parse_flow_record(s_data[d_off:d_off + rec_len], tpl, export_time, None, exporter_ip, obs_domain_id)
                            if f:
                                flows.append(f)
                            d_off += rec_len
                else:
                    opt_tpl = self.options_templates.get((exporter_ip, obs_domain_id, set_id))
                    if opt_tpl:
                        rec_len = sum(f[1] for f in opt_tpl)
                        if rec_len > 0:
                            d_off = 0
                            while d_off + rec_len <= len(s_data):
                                self._record_options_sampling(s_data[d_off:d_off + rec_len], opt_tpl, exporter_ip, obs_domain_id)
                                d_off += rec_len
        return flows

    def _decode_ethernet_header(self, hdr_bytes):
        """Decodes L2/L3/L4 tuple from an sFlow raw Ethernet frame sample."""
        if len(hdr_bytes) < 14:
            return None
        pos = 12
        ethertype = struct.unpack("!H", hdr_bytes[pos:pos + 2])[0]
        pos += 2
        while ethertype in (0x8100, 0x88A8, 0x9100) and pos + 4 <= len(hdr_bytes):
            ethertype = struct.unpack("!H", hdr_bytes[pos + 2:pos + 4])[0]
            pos += 4

        if ethertype == 0x0800 and len(hdr_bytes) >= pos + 20:
            ip_pkt = hdr_bytes[pos:]
            ihl = (ip_pkt[0] & 0x0F) * 4
            if ihl < 20 or len(ip_pkt) < ihl:
                return None
            tos = ip_pkt[1]
            proto = ip_pkt[9]
            src_ip = socket.inet_ntoa(ip_pkt[12:16])
            dst_ip = socket.inet_ntoa(ip_pkt[16:20])
            src_port, dst_port, tcp_flags = 0, 0, 0
            if proto == 6 and len(ip_pkt) >= ihl + 4:
                src_port, dst_port = struct.unpack("!HH", ip_pkt[ihl:ihl + 4])
                if len(ip_pkt) >= ihl + 14:
                    tcp_flags = ip_pkt[ihl + 13] & 0x3F
            elif proto == 17 and len(ip_pkt) >= ihl + 4:
                src_port, dst_port = struct.unpack("!HH", ip_pkt[ihl:ihl + 4])
            return {
                "IPV4_SRC_ADDR": src_ip,
                "IPV4_DST_ADDR": dst_ip,
                "L4_SRC_PORT": src_port,
                "L4_DST_PORT": dst_port,
                "PROTOCOL": proto,
                "TCP_FLAGS": tcp_flags,
                "SRC_TOS": tos,
            }

        if ethertype == 0x86DD and len(hdr_bytes) >= pos + 40:
            ip_pkt = hdr_bytes[pos:]
            next_hdr = ip_pkt[6]
            src_ip = socket.inet_ntop(socket.AF_INET6, ip_pkt[8:24])
            dst_ip = socket.inet_ntop(socket.AF_INET6, ip_pkt[24:40])
            l4_off = 40
            for _ in range(4):
                if next_hdr in (0, 43, 60) and len(ip_pkt) >= l4_off + 2:
                    next_hdr = ip_pkt[l4_off]
                    ext_len = (ip_pkt[l4_off + 1] + 1) * 8
                    l4_off += ext_len
                else:
                    break
            src_port, dst_port, tcp_flags = 0, 0, 0
            if next_hdr == 6 and len(ip_pkt) >= l4_off + 4:
                src_port, dst_port = struct.unpack("!HH", ip_pkt[l4_off:l4_off + 4])
                if len(ip_pkt) >= l4_off + 14:
                    tcp_flags = ip_pkt[l4_off + 13] & 0x3F
            elif next_hdr == 17 and len(ip_pkt) >= l4_off + 4:
                src_port, dst_port = struct.unpack("!HH", ip_pkt[l4_off:l4_off + 4])
            return {
                "IPV6_SRC_ADDR": src_ip,
                "IPV6_DST_ADDR": dst_ip,
                "L4_SRC_PORT": src_port,
                "L4_DST_PORT": dst_port,
                "PROTOCOL": next_hdr,
                "TCP_FLAGS": tcp_flags,
                "SRC_TOS": 0,
            }
        return None

    def parse_sflow_v5(self, data, exporter_ip):
        """Parses sFlow v5 Flow Samples (Format 1) and Expanded Flow Samples (Format 3)."""
        if len(data) < 28:
            return []
        version, addr_type = struct.unpack("!II", data[:8])
        if version != 5:
            return []

        offset = 8
        if addr_type == 1:
            if offset + 4 > len(data):
                return []
            offset += 4
        elif addr_type == 2:
            if offset + 16 > len(data):
                return []
            offset += 16
        else:
            return []

        if offset + 16 > len(data):
            return []
        sub_agent_id, seq_num, uptime, num_samples = struct.unpack("!IIII", data[offset:offset + 16])
        offset += 16

        now_ts = int(time.time())
        flows = []
        for _ in range(num_samples):
            if offset + 8 > len(data):
                break
            sample_type, sample_len = struct.unpack("!II", data[offset:offset + 8])
            offset += 8
            if offset + sample_len > len(data):
                break
            s_data = data[offset:offset + sample_len]
            offset += sample_len

            enterprise = sample_type >> 12
            sample_fmt = sample_type & 0xFFF
            if enterprise != 0 or sample_fmt not in (1, 3):
                continue

            if sample_fmt == 1:
                if len(s_data) < 32:
                    continue
                _, _, sampling_rate, _, _, raw_in_if, raw_out_if, num_records = struct.unpack("!IIIIIIII", s_data[:32])
                in_if = raw_in_if & 0x3FFFFFFF if (raw_in_if >> 30) == 0 else 0
                out_if = raw_out_if & 0x3FFFFFFF if (raw_out_if >> 30) == 0 else 0
                rec_off = 32
            else:
                if len(s_data) < 44:
                    continue
                _, _, _, sampling_rate, _, _, in_fmt, in_val, out_fmt, out_val, num_records = struct.unpack("!IIIIIIIIIII", s_data[:44])
                in_if = in_val if in_fmt == 0 else 0
                out_if = out_val if out_fmt == 0 else 0
                rec_off = 44

            eff_rate = self.resolve_sampling_rate(exporter_ip, max(1, sampling_rate))

            for _ in range(num_records):
                if rec_off + 8 > len(s_data):
                    break
                rec_fmt, rec_len = struct.unpack("!II", s_data[rec_off:rec_off + 8])
                rec_off += 8
                if rec_off + rec_len > len(s_data):
                    break
                rec_data = s_data[rec_off:rec_off + rec_len]
                rec_off += rec_len

                rec_ent = rec_fmt >> 12
                rec_type = rec_fmt & 0xFFF
                if rec_ent == 0 and rec_type == 1 and len(rec_data) >= 16:
                    hdr_proto, frame_len, stripped, hdr_size = struct.unpack("!IIII", rec_data[:16])
                    if hdr_proto == 1 and len(rec_data) >= 16 + hdr_size:
                        l3l4 = self._decode_ethernet_header(rec_data[16:16 + hdr_size])
                        if l3l4:
                            pkt_bytes = max(frame_len, hdr_size) * eff_rate
                            l3l4.update({
                                "IN_BYTES": pkt_bytes,
                                "IN_PKTS": eff_rate,
                                "FIRST_SWITCHED": now_ts,
                                "LAST_SWITCHED": now_ts,
                                "INPUT_SNMP": in_if,
                                "OUTPUT_SNMP": out_if,
                                "EXPORTER_IPV4_ADDRESS": exporter_ip,
                            })
                            flows.append(l3l4)
        return flows

    def process_packet(self, data, exporter_ip, proto_hint="netflow"):
        flows = []
        if proto_hint == "sflow":
            if len(data) >= 4 and struct.unpack("!I", data[:4])[0] == 5:
                flows = self.parse_sflow_v5(data, exporter_ip)
            return flows

        if len(data) < 2:
            return []
        version = struct.unpack("!H", data[:2])[0]
        if version == 5:
            flows = self.parse_v5(data, exporter_ip)
        elif version == 9:
            flows = self.parse_v9(data, exporter_ip)
        elif version == 10:
            flows = self.parse_ipfix(data, exporter_ip)
        elif len(data) >= 4 and struct.unpack("!I", data[:4])[0] == 5:
            flows = self.parse_sflow_v5(data, exporter_ip)
        return flows

    def run(self):
        logging.info("Starting Flow Collector loop (NetFlow v5/v9, IPFIX & sFlow v5)...")
        last_stat_time = time.time()
        stat_flows = 0

        while self.running:
            events = self.selector.select(timeout=1.0)
            for key, _ in events:
                sock = key.fileobj
                proto_hint = key.data
                while True:
                    try:
                        data, addr = sock.recvfrom(65535)
                    except BlockingIOError:
                        break
                    except Exception as e:
                        if self.running:
                            logging.error(f"Socket error ({proto_hint}): {e}")
                        break

                    exporter_ip = addr[0]
                    self.total_pkts += 1
                    flows = self.process_packet(data, exporter_ip, proto_hint=proto_hint)
                    if flows:
                        self.send_to_zmq(flows)
                        if self.kafka_writer:
                            self.kafka_writer.enqueue(flows)
                        if self.ch_writer:
                            self.ch_writer.enqueue(flows)
                        stat_flows += len(flows)

            now = time.time()
            if now - last_stat_time >= 10.0:
                if stat_flows > 0:
                    ch_cnt = self.ch_writer.total_inserted if self.ch_writer else 0
                    kafka_cnt = self.kafka_writer.total_sent if self.kafka_writer else 0
                    logging.info(f"Stats: processed {stat_flows} flows in last 10s (total: {self.total_flows} ZMQ, {kafka_cnt} Kafka, {ch_cnt} ClickHouse, {self.total_pkts} pkts)")
                stat_flows = 0
                last_stat_time = now

        logging.info("Flow Collector shutting down...")
        self.selector.close()
        if self.pub_socket:
            self.pub_socket.close()
        if self.context:
            self.context.term()
        if self.udp_sock:
            self.udp_sock.close()
        if self.sflow_sock:
            self.sflow_sock.close()


def send_test_flows(zmq_endpoint="tcp://127.0.0.1:5556", count=5):
    """Utility to inject synthetic flows for end-to-end dashboard verification"""
    ctx = zmq.Context()
    sock = ctx.socket(zmq.PUB)
    sock.connect(zmq_endpoint)
    logging.info(f"Connecting test sender to {zmq_endpoint}...")
    time.sleep(0.5)

    now = int(time.time())
    test_flows = [
        {
            "IPV4_SRC_ADDR": f"192.168.10.{10 + i}",
            "IPV4_DST_ADDR": "10.3.11.78" if i % 2 == 0 else "8.8.8.8",
            "L4_SRC_PORT": 40000 + i,
            "L4_DST_PORT": 443 if i % 2 == 0 else 53,
            "PROTOCOL": 6 if i % 2 == 0 else 17,
            "IN_BYTES": 1500 * (i + 1),
            "IN_PKTS": 10 * (i + 1),
            "TCP_FLAGS": 24,
            "FIRST_SWITCHED": now - 30,
            "LAST_SWITCHED": now,
            "INPUT_SNMP": 1,
            "OUTPUT_SNMP": 2,
            "EXPORTER_IPV4_ADDRESS": "10.3.11.1"
        }
        for i in range(count)
    ]

    payload = json.dumps(test_flows).encode('utf-8')
    url = b"flow\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"
    hdr = struct.pack("!16sBBHI", url, 1, 0, min(len(payload), 65535), 1)

    sock.send_multipart([hdr, payload])
    logging.info(f"Successfully sent {len(test_flows)} synthetic test flows to ZMQ!")
    time.sleep(0.5)
    sock.close()
    ctx.term()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="NetFlow/IPFIX/sFlow v5 Collector Bridge")
    parser.add_argument("--udp-host", default="0.0.0.0", help="UDP listen IP (default: 0.0.0.0)")
    parser.add_argument("--udp-port", type=int, default=2055, help="UDP NetFlow/IPFIX port (default: 2055)")
    parser.add_argument("--sflow-port", type=int, default=6343, help="UDP sFlow v5 port, 0 to disable (default: 6343)")
    parser.add_argument("--default-sampling-rate", type=int, default=int(os.environ.get("DEFAULT_SAMPLING_RATE", "1")), help="Fallback sampling rate multiplier when not present in flow/device config (default: 1)")
    parser.add_argument("--zmq-endpoint", default="tcp://127.0.0.1:5556", help="ZMQ PUB endpoint (default: tcp://127.0.0.1:5556)")
    parser.add_argument("--ch-endpoint", default="http://127.0.0.1:8123/?query=INSERT+INTO+ntopng.flows_raw+FORMAT+JSONEachRow", help="ClickHouse HTTP insert endpoint")
    parser.add_argument("--kafka-brokers", default=os.environ.get("KAFKA_BROKERS", ""), help="Comma-separated Kafka bootstrap brokers (e.g. 127.0.0.1:9092)")
    parser.add_argument("--kafka-topic", default=os.environ.get("KAFKA_TOPIC", "netflow-raw"), help="Kafka topic for ingested flows (default: netflow-raw)")
    parser.add_argument("--kafka-max-buffer", type=int, default=200000, help="Max in-memory flow buffer during Kafka outage (default: 200000)")
    parser.add_argument("--no-ch", action="store_true", help="Disable ClickHouse writer")
    parser.add_argument("--test", action="store_true", help="Send synthetic test flows and exit")
    args = parser.parse_args()

    logging.basicConfig(level=logging.INFO, format="%(asctime)s [%(levelname)s] %(message)s")

    if args.test:
        send_test_flows(args.zmq_endpoint)
        sys.exit(0)

    ch_ep = None if args.no_ch else args.ch_endpoint
    collector = FlowCollector(
        args.udp_host,
        args.udp_port,
        sflow_port=args.sflow_port,
        zmq_endpoint=args.zmq_endpoint,
        ch_endpoint=ch_ep,
        default_sampling_rate=args.default_sampling_rate,
        kafka_brokers=args.kafka_brokers,
        kafka_topic=args.kafka_topic,
        kafka_max_buffer=args.kafka_max_buffer,
    )

    def sig_handler(signum, frame):
        logging.info(f"Received signal {signum}, stopping...")
        collector.stop()

    signal.signal(signal.SIGINT, sig_handler)
    signal.signal(signal.SIGTERM, sig_handler)

    collector.run()
