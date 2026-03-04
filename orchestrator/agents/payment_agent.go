package agents

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"github.com/laundryos/orchestrator/domain"
	"github.com/laundryos/orchestrator/tools"
)

// PaymentAgent handles payment intents, gateway webhooks, and refunds.
// Actions: create_intent | verify_webhook | reconcile | confirm_cash | refund
type PaymentAgent struct {
	store *tools.Store
	log   *zap.Logger
}

func NewPaymentAgent(store *tools.Store, log *zap.Logger) *PaymentAgent {
	return &PaymentAgent{store: store, log: log}
}

func (a *PaymentAgent) Name() string { return "PaymentAgent" }

func (a *PaymentAgent) Execute(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	action, _ := in.Params["action"].(string)
	a.log.Info("PaymentAgent", zap.String("run_id", in.RunID), zap.String("action", action))

	switch action {
	case "create_intent":
		return a.createIntent(ctx, in)
	case "verify_webhook":
		return a.verifyWebhook(ctx, in)
	case "reconcile":
		return a.reconcile(ctx, in)
	case "confirm_cash":
		return a.confirmCash(ctx, in)
	case "refund":
		return a.refund(ctx, in)
	default:
		return fail("UNKNOWN_ACTION", fmt.Sprintf("PaymentAgent: unknown action %q", action)), nil
	}
}

func (a *PaymentAgent) createIntent(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	invoiceID, _ := in.Context["invoice_id"].(string)
	orderID, _ := in.Context["order_id"].(string)
	storeID, _ := in.Params["store_id"].(string)
	provider, _ := in.Params["provider"].(string)
	if provider == "" {
		provider = "cash"
	}
	totalAmount, _ := in.Context["total_amount"].(float64)

	// Idempotency — don't double-create
	idempKey := fmt.Sprintf("intent:%s:%s", invoiceID, provider)
	exists, _ := a.store.CheckIdempotency(ctx, idempKey)
	if exists {
		return ok(map[string]any{
			"payment_intent_created": false,
			"reason":                 "already_exists",
			"idempotency_key":        idempKey,
		}), nil
	}

	intent, err := a.store.CreatePaymentIntent(ctx, invoiceID, orderID, storeID, provider, totalAmount)
	if err != nil {
		return fail("INTENT_FAILED", err.Error()), nil
	}

	return ok(map[string]any{
		"payment_intent_id":      intent["id"],
		"payment_intent_created": true,
		"provider":               provider,
		"checkout_url":           intent["checkout_url"],
		"gateway_order_id":       intent["gateway_order_id"],
	}), nil
}

func (a *PaymentAgent) verifyWebhook(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	provider, _ := in.Params["provider"].(string)
	payload, _ := in.Params["payload"].([]byte)
	signature, _ := in.Params["signature"].(string)

	txn, err := a.store.VerifyAndParseWebhook(ctx, provider, payload, signature)
	if err != nil {
		return fail("INVALID_SIGNATURE", err.Error()), nil
	}

	// Check idempotency — webhook may be retried by gateway
	gatewayTxnID, _ := txn["gateway_txn_id"].(string)
	idempKey := fmt.Sprintf("webhook:%s:%s", provider, gatewayTxnID)
	exists, _ := a.store.CheckIdempotency(ctx, idempKey)
	if exists {
		return ok(map[string]any{
			"duplicate": true,
			"skipped":   true,
		}), nil
	}

	// Mark as processed
	a.store.MarkIdempotencyKey(ctx, idempKey)

	return ok(map[string]any{
		"verified_txn":    txn,
		"gateway_txn_id":  gatewayTxnID,
		"invoice_id":      txn["invoice_id"],
		"order_id":        txn["order_id"],
		"customer_id":     txn["customer_id"],
		"amount":          txn["amount"],
		"provider":        provider,
		"duplicate":       false,
	}), nil
}

func (a *PaymentAgent) reconcile(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	invoiceID, _ := in.Context["invoice_id"].(string)
	paidAmount, _ := in.Context["amount"].(float64)

	invoice, err := a.store.GetInvoice(ctx, invoiceID)
	if err != nil {
		return fail("INVOICE_NOT_FOUND", err.Error()), nil
	}

	totalDue, _ := invoice["total_amount"].(float64)
	alreadyPaid, _ := invoice["amount_paid"].(float64)
	outstanding := totalDue - alreadyPaid - paidAmount

	var paymentStatus string
	switch {
	case outstanding <= 0:
		paymentStatus = "paid"
	case outstanding < totalDue:
		paymentStatus = "partial"
	default:
		paymentStatus = "pending"
	}

	return ok(map[string]any{
		"invoice_id":     invoiceID,
		"paid_amount":    paidAmount,
		"total_due":      totalDue,
		"outstanding":    outstanding,
		"payment_status": paymentStatus,
	}), nil
}

func (a *PaymentAgent) confirmCash(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	intentID, _ := in.Params["intent_id"].(string)
	amount, _ := in.Params["amount"].(float64)
	collectedBy, _ := in.Params["collected_by"].(string) // staff user ID

	txn, err := a.store.ConfirmPayment(ctx, intentID, amount, fmt.Sprintf("cash:%s", collectedBy))
	if err != nil {
		return fail("CONFIRM_FAILED", err.Error()), nil
	}

	return ok(map[string]any{
		"transaction_id": txn["transaction_id"],
		"invoice_id":     txn["invoice_id"],
		"amount":         amount,
		"payment_status": "paid",
	}), nil
}

func (a *PaymentAgent) refund(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	transactionID, _ := in.Params["transaction_id"].(string)
	amount, _ := in.Params["amount"].(float64)
	reason, _ := in.Params["reason"].(string)

	refund, err := a.store.InitiateRefund(ctx, transactionID, amount, reason)
	if err != nil {
		return fail("REFUND_FAILED", err.Error()), nil
	}

	return ok(map[string]any{
		"refund_id":     refund["id"],
		"amount":        amount,
		"status":        refund["status"],
		"provider_ref":  refund["provider_ref"],
	}), nil
}
