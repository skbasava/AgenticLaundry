package events

import "time"

// EventEnvelope wraps any event with routing metadata.
type EventEnvelope struct {
	EventID   string    `json:"event_id"`
	EventType string    `json:"event_type"` // "order.status_updated", "payment.captured"
	Source    string    `json:"source"`     // "debezium" | "service"
	Timestamp time.Time `json:"timestamp"`
	TraceID   string    `json:"trace_id"`
	Payload   []byte    `json:"payload"` // JSON-encoded domain event
}

// OrderEvent is the domain event for order state changes.
type OrderEvent struct {
	OrderID      string `json:"order_id"`
	StoreID      string `json:"store_id"`
	OrgID        string `json:"org_id"`
	CustomerID   string `json:"customer_id"`
	FromStatus   string `json:"from_status,omitempty"`
	ToStatus     string `json:"to_status"`
	ServiceType  string `json:"service_type"`
	DisplayID    string `json:"display_id"`
	CustomerName string `json:"customer_name"`
	PromisedDate string `json:"promised_date"`
	EventType    string `json:"event_type"` // "created" | "status_updated" | "cancelled"
}

// PaymentEvent is the domain event for payment state changes.
type PaymentEvent struct {
	TransactionID string  `json:"transaction_id"`
	IntentID      string  `json:"intent_id"`
	InvoiceID     string  `json:"invoice_id"`
	OrderID       string  `json:"order_id"`
	CustomerID    string  `json:"customer_id"`
	Amount        float64 `json:"amount"`
	Provider      string  `json:"provider"`
	TxnType       string  `json:"txn_type"` // charge | refund
	GatewayTxnID  string  `json:"gateway_txn_id"`
	EventType     string  `json:"event_type"` // "captured" | "failed" | "refunded"
}

// SendNotificationRequest is published by order/payment services to request
// a notification be sent to a customer. Consumed by notification-service.
type SendNotificationRequest struct {
	CustomerID    string            `json:"customer_id"`
	Channel       string            `json:"channel"` // telegram | whatsapp | sms
	Handle        string            `json:"handle"`  // chat_id or phone number
	Template      string            `json:"template"` // "order.ready" | "order.overdue"
	StoreID       string            `json:"store_id"`
	WaOwnership   string            `json:"wa_ownership_model"` // shared | store_owned
	WaPhoneNumber string            `json:"wa_phone_number"`
	Vars          map[string]string `json:"vars"`
}
