package events

import "time"

// Operation represents the type of database change.
type Operation string

const (
	OperationCreate Operation = "create"
	OperationUpdate Operation = "update"
	OperationDelete Operation = "delete"
)

// CDCEvent is the normalised event emitted by the Debezium consumer relay.
// All services consume this struct — never the raw Debezium JSON directly.
type CDCEvent struct {
	// Identity
	EventID   string    `json:"event_id"`
	Topic     string    `json:"topic"`
	Partition int32     `json:"partition"`
	Offset    int64     `json:"offset"`

	// WAL metadata
	LSN         int64     `json:"lsn"`          // Idempotency key
	TxID        int64     `json:"tx_id"`
	CommittedAt time.Time `json:"committed_at"`

	// Change details
	Operation   Operation      `json:"op"`
	Table       string         `json:"table"`
	Before      map[string]any `json:"before"` // nil on INSERT
	After       map[string]any `json:"after"`  // nil on DELETE
	ChangedKeys []string       `json:"changed_keys"` // fields that changed on UPDATE

	// Tenant context (extracted from after/before row)
	StoreID string `json:"store_id"`
	OrgID   string `json:"org_id"`
}

// AfterString safely extracts a string field from After map.
func (e *CDCEvent) AfterString(key string) string {
	if e.After == nil {
		return ""
	}
	v, _ := e.After[key].(string)
	return v
}

// BeforeString safely extracts a string field from Before map.
func (e *CDCEvent) BeforeString(key string) string {
	if e.Before == nil {
		return ""
	}
	v, _ := e.Before[key].(string)
	return v
}

// HasChanged returns true if the given key is in ChangedKeys.
func (e *CDCEvent) HasChanged(key string) bool {
	for _, k := range e.ChangedKeys {
		if k == key {
			return true
		}
	}
	return false
}

// ─── Topic Constants ──────────────────────────────────────────────────────────

const (
	TopicOrders              = "laundry.public.orders"
	TopicOrderItems          = "laundry.public.order_items"
	TopicInvoices            = "laundry.public.invoices"
	TopicPayments            = "laundry.public.payment_transactions"
	TopicPaymentTransactions = "laundry.public.payment_transactions" // alias
	TopicCustomers           = "laundry.public.customers"
	TopicVendorDispatches    = "laundry.public.vendor_dispatches"
	TopicSchemaChanges       = "laundry.schema-changes"

	TopicDLQCalendar     = "laundry.dlq.calendar"
	TopicDLQBot          = "laundry.dlq.bot"
	TopicDLQAudit        = "laundry.dlq.audit"
	TopicDLQNotification = "laundry.dlq.notification"

	TopicBulkImportCommands = "laundry.commands.bulk_import"
)

// ─── Notification Event (published by notification-service after sending) ─────

// NotificationEvent is published after a notification is sent or failed.
type NotificationEvent struct {
	EventID       string    `json:"event_id"`
	CustomerID    string    `json:"customer_id"`
	OrderID       string    `json:"order_id"`
	Channel       string    `json:"channel"` // telegram | whatsapp | sms
	TemplateName  string    `json:"template_name"`
	Status        string    `json:"status"` // sent | failed | opted_out
	ProviderMsgID string    `json:"provider_msg_id"`
	Error         string    `json:"error,omitempty"`
	SentAt        time.Time `json:"sent_at"`
}
