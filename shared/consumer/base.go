package consumer

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.uber.org/zap"

	"github.com/laundryos/shared/events"
)

// Handler processes a single CDC event.
type Handler func(ctx context.Context, event events.CDCEvent) error

// Consumer is the base Redpanda consumer with LSN idempotency and DLQ support.
type Consumer struct {
	client    *kgo.Client
	rdb       *redis.Client
	dlqTopic  string
	groupID   string
	topics    []string
	handlers  map[string]Handler // table → handler
	log       *zap.Logger
}

// Config holds consumer configuration.
type Config struct {
	Brokers   []string
	GroupID   string
	Topics    []string
	DLQTopic  string
}

// New creates a new CDC consumer.
func New(cfg Config, rdb *redis.Client, log *zap.Logger) (*Consumer, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(cfg.Brokers...),
		kgo.ConsumerGroup(cfg.GroupID),
		kgo.ConsumeTopics(cfg.Topics...),
		kgo.DisableAutoCommit(),
		kgo.FetchMaxBytes(10*1024*1024), // 10MB max batch
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka client: %w", err)
	}

	return &Consumer{
		client:   client,
		rdb:      rdb,
		dlqTopic: cfg.DLQTopic,
		groupID:  cfg.GroupID,
		topics:   cfg.Topics,
		handlers: make(map[string]Handler),
		log:      log,
	}, nil
}

// Register registers a handler for a specific table name.
func (c *Consumer) Register(table string, h Handler) {
	c.handlers[table] = h
}

// Run starts the consume loop. Blocks until ctx is cancelled.
func (c *Consumer) Run(ctx context.Context) error {
	c.log.Info("consumer starting",
		zap.String("group", c.groupID),
		zap.Strings("topics", c.topics),
	)

	for {
		select {
		case <-ctx.Done():
			c.client.Close()
			return ctx.Err()
		default:
		}

		fetches := c.client.PollFetches(ctx)
		if fetches.IsClientClosed() {
			return nil
		}

		fetches.EachError(func(t string, p int32, err error) {
			c.log.Error("fetch error", zap.String("topic", t), zap.Int32("partition", p), zap.Error(err))
		})

		var commitRecords []*kgo.Record
		fetches.EachRecord(func(r *kgo.Record) {
			if err := c.processRecord(ctx, r); err != nil {
				c.log.Error("process record failed",
					zap.String("topic", r.Topic),
					zap.Int64("offset", r.Offset),
					zap.Error(err),
				)
				// Send to DLQ — do not block the main loop
				go c.sendToDLQ(context.Background(), r)
			}
			commitRecords = append(commitRecords, r)
		})

		if len(commitRecords) > 0 {
			if err := c.client.CommitRecords(ctx, commitRecords...); err != nil {
				c.log.Error("commit error", zap.Error(err))
			}
		}
	}
}

// processRecord normalises the Debezium JSON envelope and dispatches to a handler.
func (c *Consumer) processRecord(ctx context.Context, r *kgo.Record) error {
	// Parse Debezium envelope
	var envelope struct {
		Payload struct {
			Op     string         `json:"op"`
			Before map[string]any `json:"before"`
			After  map[string]any `json:"after"`
			Source struct {
				LSN       int64  `json:"lsn"`
				TxID      int64  `json:"txId"`
				Table     string `json:"table"`
				Timestamp int64  `json:"ts_ms"`
			} `json:"source"`
		} `json:"payload"`
	}

	if err := json.Unmarshal(r.Value, &envelope); err != nil {
		return fmt.Errorf("parse debezium envelope: %w", err)
	}

	p := envelope.Payload
	if p.Source.Table == "" {
		return nil // skip schema-change events
	}

	// ── LSN-based idempotency ─────────────────────────────────────────────────
	lsnKey := fmt.Sprintf("%s:lsn:%d", c.groupID, p.Source.LSN)
	exists, err := c.rdb.Exists(ctx, lsnKey).Result()
	if err == nil && exists > 0 {
		c.log.Debug("duplicate event skipped", zap.Int64("lsn", p.Source.LSN))
		return nil
	}

	// Build normalised event
	event := events.CDCEvent{
		EventID:     fmt.Sprintf("%s-%d-%d", p.Source.Table, p.Source.LSN, r.Offset),
		Topic:       r.Topic,
		Partition:   r.Partition,
		Offset:      r.Offset,
		LSN:         p.Source.LSN,
		TxID:        p.Source.TxID,
		CommittedAt: time.UnixMilli(p.Source.Timestamp),
		Operation:   opFromDebezium(p.Op),
		Table:       p.Source.Table,
		Before:      p.Before,
		After:       p.After,
		ChangedKeys: diffKeys(p.Before, p.After),
	}

	// Extract tenant context from row
	row := p.After
	if row == nil {
		row = p.Before
	}
	if storeID, ok := row["store_id"].(string); ok {
		event.StoreID = storeID
	}
	if orgID, ok := row["org_id"].(string); ok {
		event.OrgID = orgID
	}

	// Dispatch to registered handler
	handler, ok := c.handlers[p.Source.Table]
	if !ok {
		return nil // no handler registered — skip
	}

	if err := handler(ctx, event); err != nil {
		return err
	}

	// Mark LSN as processed (24h TTL)
	c.rdb.Set(ctx, lsnKey, "1", 24*time.Hour)
	return nil
}

// sendToDLQ publishes a failed record to the dead letter topic.
func (c *Consumer) sendToDLQ(ctx context.Context, r *kgo.Record) {
	if c.dlqTopic == "" {
		return
	}
	dlqRecord := &kgo.Record{
		Topic: c.dlqTopic,
		Key:   r.Key,
		Value: r.Value,
		Headers: append(r.Headers,
			kgo.RecordHeader{Key: "dlq_source_topic", Value: []byte(r.Topic)},
			kgo.RecordHeader{Key: "dlq_group_id", Value: []byte(c.groupID)},
			kgo.RecordHeader{Key: "dlq_timestamp", Value: []byte(time.Now().Format(time.RFC3339))},
		),
	}
	if err := c.client.ProduceSync(ctx, dlqRecord).FirstErr(); err != nil {
		c.log.Error("send to DLQ failed", zap.String("dlq_topic", c.dlqTopic), zap.Error(err))
	} else {
		c.log.Warn("record sent to DLQ", zap.String("source_topic", r.Topic))
	}
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func opFromDebezium(op string) events.Operation {
	switch op {
	case "c":
		return events.OperationCreate
	case "u":
		return events.OperationUpdate
	case "d":
		return events.OperationDelete
	default:
		return events.OperationCreate
	}
}

// diffKeys returns the list of keys that changed between before and after.
func diffKeys(before, after map[string]any) []string {
	var changed []string
	for k, av := range after {
		bv, ok := before[k]
		if !ok || fmt.Sprintf("%v", bv) != fmt.Sprintf("%v", av) {
			changed = append(changed, k)
		}
	}
	return changed
}
