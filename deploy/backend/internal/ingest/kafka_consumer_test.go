package ingest

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
)

type mockKafkaSource struct {
	mu        sync.Mutex
	msgs      []kafka.Message
	idx       int
	committed []int64
}

func (m *mockKafkaSource) FetchMessage(ctx context.Context) (kafka.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.idx >= len(m.msgs) {
		return kafka.Message{}, io.EOF
	}
	msg := m.msgs[m.idx]
	m.idx++
	return msg, nil
}

func (m *mockKafkaSource) CommitMessages(ctx context.Context, msgs ...kafka.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, msg := range msgs {
		m.committed = append(m.committed, msg.Offset)
	}
	return nil
}

func (m *mockKafkaSource) Close() error { return nil }

type mockFlakyClickHouse struct {
	mu            sync.Mutex
	failCountLeft int
	inserted      []FlowRow
}

func (m *mockFlakyClickHouse) InsertFlowBatch(ctx context.Context, rows []FlowRow) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failCountLeft > 0 {
		m.failCountLeft--
		return errors.New("simulated ClickHouse downtime")
	}
	m.inserted = append(m.inserted, rows...)
	return nil
}

func TestDecodeFlowPayload_NDJSONAndArray(t *testing.T) {
	ndjson := `{"first_switched":"2026-12-18 15:00:00","last_switched":"2026-12-18 15:00:05","src_ip":"10.3.11.10","dst_ip":"8.8.8.8","src_port":54321,"dst_port":443,"proto":6,"bytes":12000,"pkts":10,"in_snmp":1,"out_snmp":2,"exporter_ip":"10.3.255.254"}
{"src_ip":"","dst_ip":"1.1.1.1"}
{"first_switched":"2026-12-18 15:00:01","last_switched":"2026-12-18 15:00:02","src_ip":"10.40.6.1","dst_ip":"10.3.11.251","src_port":33333,"dst_port":3128,"proto":6,"bytes":6400,"pkts":8,"in_snmp":3,"out_snmp":4,"exporter_ip":"10.4.1.254"}`

	rows := DecodeFlowPayload([]byte(ndjson))
	if len(rows) != 2 {
		t.Fatalf("expected 2 valid flow rows, got %d", len(rows))
	}
	if rows[0].Bytes != 12000 || rows[1].DstPort != 3128 {
		t.Fatalf("unexpected decoded row values: %+v", rows)
	}
}

func TestKafkaConsumer_ZeroLossAcrossClickHouseOutage(t *testing.T) {
	src := &mockKafkaSource{
		msgs: []kafka.Message{
			{Offset: 100, Value: []byte(`{"src_ip":"10.1.1.1","dst_ip":"10.2.2.2","bytes":500,"pkts":1}`)},
			{Offset: 101, Value: []byte(`{"src_ip":"10.1.1.2","dst_ip":"10.2.2.3","bytes":900,"pkts":2}`)},
			{Offset: 102, Value: []byte(`{"src_ip":"10.1.1.3","dst_ip":"10.2.2.4","bytes":1500,"pkts":3}` + "\n" + `{"src_ip":"10.1.1.4","dst_ip":"10.2.2.5","bytes":2100,"pkts":4}`)},
		},
	}
	inserter := &mockFlakyClickHouse{failCountLeft: 3}

	consumer := NewKafkaClickHouseConsumer([]string{"127.0.0.1:9092"}, "netflow-raw", "test-group", inserter)
	consumer.flushInterval = 5 * time.Millisecond

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := consumer.ProcessMessages(ctx, src, true); err != nil {
		t.Fatalf("ProcessMessages returned error: %v", err)
	}

	if len(inserter.inserted) != 4 {
		t.Fatalf("expected all 4 rows recovered with zero loss after ClickHouse restart, got %d", len(inserter.inserted))
	}
	if len(src.committed) != 3 {
		t.Fatalf("expected all 3 Kafka offsets committed after ClickHouse recovery, got %v", src.committed)
	}
	stats := consumer.Stats()
	if stats.BatchErrors != 3 || stats.InsertedRows != 4 || stats.ConsumedMsgs != 3 {
		t.Fatalf("unexpected stats after outage recovery: %+v", stats)
	}
}
