package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/segmentio/kafka-go"
)

// FlowRow matches the canonical JSON schema produced by flow_collector.py.
type FlowRow struct {
	FirstSwitched string `json:"first_switched"`
	LastSwitched  string `json:"last_switched"`
	SrcIP         string `json:"src_ip"`
	DstIP         string `json:"dst_ip"`
	SrcPort       uint16 `json:"src_port"`
	DstPort       uint16 `json:"dst_port"`
	Proto         uint8  `json:"proto"`
	TCPFlags      uint8  `json:"tcp_flags"`
	Bytes         uint64 `json:"bytes"`
	Pkts          uint64 `json:"pkts"`
	InSNMP        uint32 `json:"in_snmp"`
	OutSNMP       uint32 `json:"out_snmp"`
	TOS           uint8  `json:"tos"`
	ExporterIP    string `json:"exporter_ip"`
}

// ParsedTimestamps returns ClickHouse-ready local time.Time values with safe fallback.
func (r *FlowRow) ParsedTimestamps() (time.Time, time.Time) {
	now := time.Now()
	fs, err1 := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(r.FirstSwitched), time.Local)
	if err1 != nil {
		fs = now
	}
	ls, err2 := time.ParseInLocation("2006-01-02 15:04:05", strings.TrimSpace(r.LastSwitched), time.Local)
	if err2 != nil {
		ls = fs
	}
	if ls.Before(fs) {
		ls = fs
	}
	return fs, ls
}

// FlowBatchInserter abstracts ClickHouse batch insertion for decoupling & unit testing.
type FlowBatchInserter interface {
	InsertFlowBatch(ctx context.Context, rows []FlowRow) error
}

// MessageSource abstracts Kafka message fetching/committing for unit tests.
type MessageSource interface {
	FetchMessage(ctx context.Context) (kafka.Message, error)
	CommitMessages(ctx context.Context, msgs ...kafka.Message) error
	Close() error
}

// ConsumerStats reports real-time Kafka -> ClickHouse ingestion metrics.
type ConsumerStats struct {
	Enabled      bool      `json:"enabled"`
	Brokers      []string  `json:"brokers"`
	Topic        string    `json:"topic"`
	GroupID      string    `json:"group_id"`
	ConsumedMsgs uint64    `json:"consumed_msgs"`
	InsertedRows uint64    `json:"inserted_rows"`
	BatchErrors  uint64    `json:"batch_errors"`
	LastFlushAt  time.Time `json:"last_flush_at"`
	LastError    string    `json:"last_error,omitempty"`
}

// KafkaClickHouseConsumer consumes flow payloads from Kafka and batch-writes them into ClickHouse.
// Offsets are committed ONLY after ClickHouse confirms the batch write, ensuring zero loss across outages.
type KafkaClickHouseConsumer struct {
	brokers       []string
	topic         string
	groupID       string
	batchSize     int
	flushInterval time.Duration
	inserter      FlowBatchInserter
	sourceFactory func() MessageSource

	consumedMsgs uint64
	insertedRows uint64
	batchErrors  uint64

	errMu       sync.RWMutex
	lastFlushAt time.Time
	lastError   string

	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

// NewKafkaClickHouseConsumer builds a resilient Kafka consumer worker.
func NewKafkaClickHouseConsumer(brokers []string, topic, groupID string, inserter FlowBatchInserter) *KafkaClickHouseConsumer {
	var cleanBrokers []string
	for _, b := range brokers {
		b = strings.TrimSpace(b)
		if b != "" {
			cleanBrokers = append(cleanBrokers, b)
		}
	}
	if strings.TrimSpace(topic) == "" {
		topic = "netflow-raw"
	}
	if strings.TrimSpace(groupID) == "" {
		groupID = "flow-backend-clickhouse-ingestor"
	}
	c := &KafkaClickHouseConsumer{
		brokers:       cleanBrokers,
		topic:         topic,
		groupID:       groupID,
		batchSize:     4000,
		flushInterval: 1 * time.Second,
		inserter:      inserter,
		stopCh:        make(chan struct{}),
	}
	c.sourceFactory = func() MessageSource {
		return kafka.NewReader(kafka.ReaderConfig{
			Brokers:        c.brokers,
			Topic:          c.topic,
			GroupID:        c.groupID,
			MinBytes:       1e3,
			MaxBytes:       10e6,
			MaxWait:        1 * time.Second,
			CommitInterval: 0, // Explicit manual commit ONLY after ClickHouse insert succeeds
			StartOffset:    kafka.FirstOffset,
		})
	}
	return c
}

// DecodeFlowPayload decodes a Kafka message containing a single JSON object, JSON array, or NDJSON lines.
func DecodeFlowPayload(payload []byte) []FlowRow {
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '[' {
		var rows []FlowRow
		if err := json.Unmarshal(trimmed, &rows); err == nil {
			return filterValidFlowRows(rows)
		}
	}
	lines := bytes.Split(trimmed, []byte{'\n'})
	out := make([]FlowRow, 0, len(lines))
	for _, line := range lines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var row FlowRow
		if err := json.Unmarshal(line, &row); err == nil {
			if row.SrcIP != "" && row.DstIP != "" {
				out = append(out, row)
			}
		}
	}
	return out
}

func filterValidFlowRows(rows []FlowRow) []FlowRow {
	out := make([]FlowRow, 0, len(rows))
	for _, r := range rows {
		if r.SrcIP != "" && r.DstIP != "" {
			out = append(out, r)
		}
	}
	return out
}

// EnsureTopic creates the target topic if missing using Kafka controller connection.
func (c *KafkaClickHouseConsumer) EnsureTopic(ctx context.Context) error {
	if len(c.brokers) == 0 {
		return errors.New("no kafka brokers configured")
	}
	dialer := &kafka.Dialer{Timeout: 5 * time.Second}
	var conn *kafka.Conn
	var err error
	for _, b := range c.brokers {
		conn, err = dialer.DialContext(ctx, "tcp", b)
		if err == nil {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("dial kafka broker: %w", err)
	}
	defer conn.Close()

	controller, err := conn.Controller()
	if err != nil {
		return fmt.Errorf("lookup controller: %w", err)
	}
	ctrlConn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(controller.Host, strconv.Itoa(controller.Port)))
	if err != nil {
		return fmt.Errorf("dial kafka controller: %w", err)
	}
	defer ctrlConn.Close()

	err = ctrlConn.CreateTopics(kafka.TopicConfig{
		Topic:             c.topic,
		NumPartitions:     4,
		ReplicationFactor: 1,
	})
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "already exists") {
		return err
	}
	return nil
}

// Start begins consuming Kafka messages in the background until Stop is called.
func (c *KafkaClickHouseConsumer) Start() {
	if len(c.brokers) == 0 || c.inserter == nil {
		return
	}
	c.wg.Add(1)
	go c.runLoop()
}

// Stop signals consumer shutdown and waits for in-flight flush completion.
func (c *KafkaClickHouseConsumer) Stop() {
	c.stopOnce.Do(func() {
		close(c.stopCh)
	})
	c.wg.Wait()
}

// Stats returns a thread-safe snapshot of consumer counters.
func (c *KafkaClickHouseConsumer) Stats() ConsumerStats {
	c.errMu.RLock()
	lastFlush := c.lastFlushAt
	lastErr := c.lastError
	c.errMu.RUnlock()

	return ConsumerStats{
		Enabled:      len(c.brokers) > 0,
		Brokers:      append([]string(nil), c.brokers...),
		Topic:        c.topic,
		GroupID:      c.groupID,
		ConsumedMsgs: atomic.LoadUint64(&c.consumedMsgs),
		InsertedRows: atomic.LoadUint64(&c.insertedRows),
		BatchErrors:  atomic.LoadUint64(&c.batchErrors),
		LastFlushAt:  lastFlush,
		LastError:    lastErr,
	}
}

func (c *KafkaClickHouseConsumer) setError(err error) {
	c.errMu.Lock()
	if err != nil {
		c.lastError = err.Error()
	} else {
		c.lastError = ""
		c.lastFlushAt = time.Now()
	}
	c.errMu.Unlock()
}

func (c *KafkaClickHouseConsumer) runLoop() {
	defer c.wg.Done()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-c.stopCh
		cancel()
	}()

	// Retry topic creation softly so startup order with flow-kafka doesn't fail
	for i := 0; i < 10; i++ {
		if ctx.Err() != nil {
			return
		}
		tCtx, tCancel := context.WithTimeout(ctx, 4*time.Second)
		err := c.EnsureTopic(tCtx)
		tCancel()
		if err == nil {
			break
		}
		log.Printf("[WARN] [KafkaConsumer] EnsureTopic retry %d/10 (%s): %v", i+1, c.topic, err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}

	log.Printf("[*] [KafkaConsumer] Started (brokers=%v, topic=%s, group=%s, batchSize=%d)", c.brokers, c.topic, c.groupID, c.batchSize)
	src := c.sourceFactory()
	defer src.Close()

	_ = c.ProcessMessages(ctx, src, false)
	log.Println("[*] [KafkaConsumer] Stopped cleanly")
}

// ProcessMessages pulls messages from src in batches and flushes them reliably to ClickHouse.
// If stopOnEOF is true (used in unit tests), returns immediately once src returns an error/EOF after flushing.
func (c *KafkaClickHouseConsumer) ProcessMessages(ctx context.Context, src MessageSource, stopOnEOF bool) error {
	pendingRows := make([]FlowRow, 0, c.batchSize)
	pendingMsgs := make([]kafka.Message, 0, 512)
	lastFlush := time.Now()

	flush := func() bool {
		if len(pendingMsgs) == 0 {
			return true
		}
		if len(pendingRows) > 0 {
			wCtx, wCancel := context.WithTimeout(context.Background(), 8*time.Second)
			err := c.inserter.InsertFlowBatch(wCtx, pendingRows)
			wCancel()
			if err != nil {
				atomic.AddUint64(&c.batchErrors, 1)
				c.setError(err)
				log.Printf("[WARN] [KafkaConsumer] ClickHouse batch write failed (%d rows, holding %d uncommitted Kafka msgs for retry): %v", len(pendingRows), len(pendingMsgs), err)
				return false
			}
			atomic.AddUint64(&c.insertedRows, uint64(len(pendingRows)))
		}
		cCtx, cCancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := src.CommitMessages(cCtx, pendingMsgs...); err != nil {
			log.Printf("[WARN] [KafkaConsumer] Kafka offset commit error: %v", err)
		}
		cCancel()
		c.setError(nil)
		pendingRows = pendingRows[:0]
		pendingMsgs = pendingMsgs[:0]
		lastFlush = time.Now()
		return true
	}

	backoff := 1 * time.Second
	for {
		if ctx.Err() != nil && len(pendingMsgs) == 0 {
			return nil
		}
		// If we already have buffered rows waiting to flush (due to time trigger or previous DB outage), flush with retry
		if len(pendingRows) >= c.batchSize || (len(pendingMsgs) > 0 && time.Since(lastFlush) >= c.flushInterval) {
			if flush() {
				backoff = 1 * time.Second
			} else {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(backoff):
				}
				if backoff < 5*time.Second {
					backoff += time.Second
				}
				continue
			}
		}

		if ctx.Err() != nil {
			// Final flush on shutdown
			_ = flush()
			return nil
		}

		fetchWait := c.flushInterval
		if fetchWait <= 0 {
			fetchWait = 500 * time.Millisecond
		}
		fCtx, fCancel := context.WithTimeout(ctx, fetchWait)
		msg, err := src.FetchMessage(fCtx)
		fCancel()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && !stopOnEOF {
				continue
			}
			if errors.Is(err, context.Canceled) {
				_ = flush()
				return nil
			}
			if stopOnEOF {
				// Retry flush until inserter recovers in outage tests or ctx cancelled
				for len(pendingMsgs) > 0 {
					if flush() {
						break
					}
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(20 * time.Millisecond):
					}
				}
				return nil
			}
			log.Printf("[WARN] [KafkaConsumer] FetchMessage error (retrying): %v", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(1 * time.Second):
			}
			continue
		}

		atomic.AddUint64(&c.consumedMsgs, 1)
		pendingMsgs = append(pendingMsgs, msg)
		if rows := DecodeFlowPayload(msg.Value); len(rows) > 0 {
			pendingRows = append(pendingRows, rows...)
		}
	}
}
