package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// ─── Payment tools (continued) ────────────────────────────────────────────────

func (s *Store) GetInvoice(ctx context.Context, invoiceID string) (map[string]any, error) {
	var id, orderID, status string
	var totalAmount, amountPaid float64
	err := s.db.QueryRow(ctx, `
		SELECT id, order_id, status, total_amount, COALESCE(amount_paid,0)
		FROM invoices WHERE id=$1`, invoiceID,
	).Scan(&id, &orderID, &status, &totalAmount, &amountPaid)
	if err != nil {
		return nil, fmt.Errorf("invoice not found: %w", err)
	}
	return map[string]any{
		"id":           id,
		"order_id":     orderID,
		"status":       status,
		"total_amount": totalAmount,
		"amount_paid":  amountPaid,
	}, nil
}

// VerifyAndParseWebhook dispatches to the correct adapter based on provider.
func (s *Store) VerifyAndParseWebhook(ctx context.Context, provider string, payload []byte, signature string) (map[string]any, error) {
	switch provider {
	case "razorpay":
		if s.Razorpay == nil {
			return nil, fmt.Errorf("razorpay not configured")
		}
		if err := s.Razorpay.VerifyWebhook(payload, []byte(signature), ""); err != nil {
			return nil, err
		}
		return parseRazorpayPayload(payload)

	case "billdesk":
		if s.BillDesk == nil {
			return nil, fmt.Errorf("billdesk not configured")
		}
		return s.BillDesk.VerifyWebhook(payload, map[string]string{"bd-signature": signature})

	case "cash", "internal_cdc":
		// No signature verification needed
		return map[string]any{
			"provider": provider,
			"status":   "succeeded",
		}, nil

	default:
		return nil, fmt.Errorf("unknown payment provider: %s", provider)
	}
}

func parseRazorpayPayload(payload []byte) (map[string]any, error) {
	var event struct {
		Event   string `json:"event"`
		Payload struct {
			Payment struct {
				Entity struct {
					ID          string  `json:"id"`
					OrderID     string  `json:"order_id"`
					Amount      int     `json:"amount"` // in paise
					Status      string  `json:"status"`
					Description string  `json:"description"`
				} `json:"entity"`
			} `json:"payment"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(payload, &event); err != nil {
		return nil, err
	}

	return map[string]any{
		"gateway_txn_id": event.Payload.Payment.Entity.ID,
		"gateway_ref":    event.Payload.Payment.Entity.OrderID,
		"amount":         float64(event.Payload.Payment.Entity.Amount) / 100,
		"status":         event.Payload.Payment.Entity.Status,
		"event_type":     event.Event,
	}, nil
}

func (s *Store) MarkIdempotencyKey(ctx context.Context, key string) {
	s.cache.Set(ctx, "idempotent:"+key, "1", 7*24*time.Hour)
}

func (s *Store) InitiateRefund(ctx context.Context, transactionID string, amount float64, reason string) (map[string]any, error) {
	// Look up the transaction to get gateway details
	var gatewayTxnID, provider string
	err := s.db.QueryRow(ctx, `
		SELECT gateway_txn_id, provider FROM payment_transactions
		JOIN payment_intents ON payment_intents.id = payment_transactions.intent_id
		WHERE payment_transactions.id=$1`, transactionID,
	).Scan(&gatewayTxnID, &provider)
	if err != nil {
		return nil, fmt.Errorf("transaction not found: %w", err)
	}

	var refundProviderRef string
	if provider == "razorpay" && s.Razorpay != nil {
		refundProviderRef, err = s.Razorpay.CreateRefund(ctx, gatewayTxnID, amount)
		if err != nil {
			return nil, fmt.Errorf("razorpay refund: %w", err)
		}
	}

	// Record the refund transaction
	var refundID string
	s.db.QueryRow(ctx, `
		INSERT INTO payment_transactions
			(intent_id, invoice_id, txn_type, amount, status, gateway_txn_id, notes, processed_at)
		SELECT intent_id, invoice_id, 'refund', $2, 'succeeded', $3, $4, NOW()
		FROM payment_transactions WHERE id=$1
		RETURNING id`,
		transactionID, amount, refundProviderRef, reason,
	).Scan(&refundID)

	return map[string]any{
		"id":           refundID,
		"status":       "succeeded",
		"provider_ref": refundProviderRef,
	}, nil
}

// ─── Billing tools (continued) ────────────────────────────────────────────────

func (s *Store) CreditLoyaltyPoints(ctx context.Context, customerID string, points int, note string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE customers SET
			loyalty_points = loyalty_points + $2,
			updated_at = NOW()
		WHERE id=$1`, customerID, points)
	if err != nil {
		return err
	}

	// Audit entry
	s.db.Exec(ctx, `
		INSERT INTO audit_log (entity_type, entity_id, action, payload, created_at)
		VALUES ('customer', $1, 'loyalty_credit', $2, NOW())`,
		customerID, fmt.Sprintf(`{"points":%d,"note":"%s"}`, points, note),
	)
	return nil
}

// ─── Audit ────────────────────────────────────────────────────────────────────

func (s *Store) WriteAuditEvent(ctx context.Context, orgID, storeID, entityType, entityID, action string, payload map[string]any) error {
	payloadJSON, _ := json.Marshal(payload)
	_, err := s.db.Exec(ctx, `
		INSERT INTO audit_log
			(org_id, store_id, entity_type, entity_id, action, payload, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,NOW())`,
		orgID, storeID, entityType, entityID, action, payloadJSON)
	return err
}
