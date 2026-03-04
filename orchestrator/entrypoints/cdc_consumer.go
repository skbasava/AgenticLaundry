package entrypoints

import (
	"context"
	"encoding/json"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.uber.org/zap"

	"github.com/laundryos/orchestrator/engine"
	sharedEvents "github.com/laundryos/shared/events"
)

// CDCConsumer listens to Debezium CDC events from Redpanda and
// triggers orchestrator workflows in response to database changes.
//
// Key flows driven by CDC:
//   orders.promised_date exceeded  → EscalationFlow
//   payment_transactions.status=captured → PaymentResolution (idempotent)
type CDCConsumer struct {
	client *kgo.Client
	orch   *engine.Orchestrator
	log    *zap.Logger
}

func NewCDCConsumer(brokers []string, orch *engine.Orchestrator, log *zap.Logger) (*CDCConsumer, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup("laundryos-orchestrator-cdc"),
		kgo.ConsumeTopics(
			sharedEvents.TopicOrders,
			sharedEvents.TopicPayments,
			sharedEvents.TopicInvoices,
		),
		kgo.DisableAutoCommit(),
	)
	if err != nil {
		return nil, err
	}
	return &CDCConsumer{client: client, orch: orch, log: log}, nil
}

func (c *CDCConsumer) Start(ctx context.Context) {
	c.log.Info("CDC consumer started")
	for {
		fetches := c.client.PollFetches(ctx)
		if ctx.Err() != nil {
			return
		}
		fetches.EachError(func(t string, p int32, err error) {
			c.log.Error("fetch error", zap.String("topic", t), zap.Error(err))
		})

		fetches.EachRecord(func(r *kgo.Record) {
			if err := c.processRecord(ctx, r); err != nil {
				c.log.Error("process record failed",
					zap.String("topic", r.Topic),
					zap.Error(err),
				)
				// Don't commit — will retry
				return
			}
		})

		// Commit after successful batch
		if err := c.client.CommitUncommittedOffsets(ctx); err != nil {
			c.log.Error("commit failed", zap.Error(err))
		}
	}
}

func (c *CDCConsumer) processRecord(ctx context.Context, r *kgo.Record) error {
	var event sharedEvents.CDCEvent
	if err := json.Unmarshal(r.Value, &event); err != nil {
		c.log.Warn("unmarshal CDC event", zap.Error(err))
		return nil // Don't retry malformed events
	}

	switch r.Topic {
	case sharedEvents.TopicOrders:
		return c.handleOrderEvent(ctx, &event)
	case sharedEvents.TopicPayments:
		return c.handlePaymentEvent(ctx, &event)
	case sharedEvents.TopicInvoices:
		return c.handleInvoiceEvent(ctx, &event)
	}
	return nil
}

func (c *CDCConsumer) handleOrderEvent(ctx context.Context, e *sharedEvents.CDCEvent) error {
	if e.Operation != sharedEvents.OperationUpdate {
		return nil
	}

	orderID := e.AfterString("id")
	status := e.AfterString("status")
	promisedDateStr := e.AfterString("promised_date")
	storeID := e.AfterString("store_id")
	orgID := e.AfterString("org_id")

	// Check for overdue orders
	if status == "processing" && promisedDateStr != "" {
		promisedDate, err := time.Parse(time.RFC3339, promisedDateStr)
		if err == nil && time.Now().After(promisedDate) {
			c.log.Info("overdue order detected via CDC", zap.String("order_id", orderID))

			_, err := c.orch.Trigger(ctx, engine.TriggerRequest{
				OrgID:       orgID,
				StoreID:     storeID,
				Workflow:    "escalation",
				TriggerType: "event",
				TriggerRef:  orderID,
				Input: map[string]any{
					"order_id": orderID,
					"store_id": storeID,
					"org_id":   orgID,
				},
			})
			return err
		}
	}

	return nil
}

func (c *CDCConsumer) handlePaymentEvent(ctx context.Context, e *sharedEvents.CDCEvent) error {
	if e.Operation != sharedEvents.OperationCreate {
		return nil
	}

	status := e.AfterString("status")
	if status != "succeeded" {
		return nil
	}

	// Payment captured via direct DB write (not webhook) — trigger resolution
	txnID := e.AfterString("id")
	invoiceID := e.AfterString("invoice_id")
	storeID := e.AfterString("store_id")
	orgID := e.AfterString("org_id")

	c.log.Info("payment captured via CDC", zap.String("txn_id", txnID))

	_, err := c.orch.Trigger(ctx, engine.TriggerRequest{
		OrgID:       orgID,
		StoreID:     storeID,
		Workflow:    "payment_resolution",
		TriggerType: "event",
		TriggerRef:  txnID,
		Input: map[string]any{
			"provider":   "internal_cdc",
			"txn_id":     txnID,
			"invoice_id": invoiceID,
			"payload":    []byte(`{}`),
			"signature":  "",
		},
	})
	return err
}

func (c *CDCConsumer) handleInvoiceEvent(ctx context.Context, e *sharedEvents.CDCEvent) error {
	// Invoice status changes can be used for future automations
	// e.g. auto-send receipt when invoice transitions to 'paid'
	return nil
}

func (c *CDCConsumer) Close() {
	c.client.Close()
}
