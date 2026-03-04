package workflows

import "github.com/laundryos/orchestrator/domain"

// ─── Order Fulfilment ─────────────────────────────────────────────────────────
// Triggered by: REST API (staff creates order), WhatsApp/Telegram (customer request)
//
// Context keys built up as steps complete:
//   validated_items, customer_name, customer_phone, total_items  ← step 1
//   pricing_result, total_amount, tax_amount, loyalty_earned     ← step 2
//   promised_date                                                 ← step 3
//   order_id, display_id                                          ← step 4
//   invoice_id, invoice_number                                    ← step 5
//   payment_intent_id, checkout_url                               ← step 6
//   (notification sent)                                           ← step 7

func OrderFulfilment() []domain.WorkflowStep {
	return []domain.WorkflowStep{
		{
			Number: 1,
			Name:   "validate",
			Agent:  "OrderAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":       "validate",
					"customer_id":  raw["customer_id"],
					"store_id":     raw["store_id"],
					"org_id":       raw["org_id"],
					"service_type": raw["service_type"],
					"items":        raw["items"],
				}
			},
		},
		{
			Number: 2,
			Name:   "calculate_price",
			Agent:  "BillingAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":         "calculate_price",
					"store_id":       raw["store_id"],
					"org_id":         raw["org_id"],
					"service_type":   raw["service_type"],
					"loyalty_points": raw["loyalty_points"],
					// validated_items comes from context
				}
			},
		},
		{
			Number: 3,
			Name:   "allocate_slot",
			Agent:  "CalendarAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":       "allocate_slot",
					"store_id":     raw["store_id"],
					"service_type": raw["service_type"],
					// total_items comes from context
				}
			},
			// Skip if customer already specified a promised date
			ShouldSkip: func(ctx map[string]any) bool {
				_, has := ctx["promised_date"]
				return has
			},
		},
		{
			Number: 4,
			Name:   "create_order",
			Agent:  "OrderAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":       "create",
					"customer_id":  raw["customer_id"],
					"store_id":     raw["store_id"],
					"org_id":       raw["org_id"],
					"service_type": raw["service_type"],
					"notes":        raw["notes"],
					// pricing_result and promised_date come from context
				}
			},
		},
		{
			Number: 5,
			Name:   "create_invoice",
			Agent:  "BillingAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":       "create_invoice",
					"store_id":     raw["store_id"],
					"org_id":       raw["org_id"],
					"service_type": raw["service_type"],
					// order_id, validated_items, pricing_result from context
				}
			},
		},
		{
			Number: 6,
			Name:   "create_payment_intent",
			Agent:  "PaymentAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				provider, _ := raw["payment_provider"].(string)
				if provider == "" {
					provider = "cash"
				}
				return map[string]any{
					"action":   "create_intent",
					"store_id": raw["store_id"],
					"provider": provider,
					// invoice_id, order_id, total_amount from context
				}
			},
		},
		{
			Number: 7,
			Name:   "notify_customer",
			Agent:  "NotifyAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":      "send",
					"template":    "order.created",
					"customer_id": raw["customer_id"],
					"store_id":    raw["store_id"],
					// display_id, promised_date, total_amount from context
				}
			},
		},
	}
}

// ─── Payment Resolution ───────────────────────────────────────────────────────
// Triggered by: Razorpay/BillDesk webhook, cash confirmation from staff

func PaymentResolution() []domain.WorkflowStep {
	return []domain.WorkflowStep{
		{
			Number: 1,
			Name:   "verify_webhook",
			Agent:  "PaymentAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":    "verify_webhook",
					"provider":  raw["provider"],
					"payload":   raw["payload"],
					"signature": raw["signature"],
				}
			},
		},
		{
			// Short-circuit if duplicate webhook
			Number: 2,
			Name:   "reconcile",
			Agent:  "PaymentAgent",
			ShouldSkip: func(ctx map[string]any) bool {
				dup, _ := ctx["duplicate"].(bool)
				return dup
			},
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action": "reconcile",
					// invoice_id, amount from verified_txn in context
				}
			},
		},
		{
			Number: 3,
			Name:   "update_invoice",
			Agent:  "BillingAgent",
			ShouldSkip: func(ctx map[string]any) bool {
				dup, _ := ctx["duplicate"].(bool)
				return dup
			},
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action": "update_payment_status",
					// invoice_id, amount, payment_status from context
				}
			},
		},
		{
			Number: 4,
			Name:   "advance_order",
			Agent:  "OrderAgent",
			// Only advance if fully paid
			ShouldSkip: func(ctx map[string]any) bool {
				status, _ := ctx["payment_status"].(string)
				dup, _ := ctx["duplicate"].(bool)
				return dup || status != "paid"
			},
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action": "update_status",
					"status": "processing",
					// order_id from context
				}
			},
		},
		{
			Number: 5,
			Name:   "notify_payment",
			Agent:  "NotifyAgent",
			ShouldSkip: func(ctx map[string]any) bool {
				dup, _ := ctx["duplicate"].(bool)
				return dup
			},
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":   "send",
					"template": "payment.received",
					// customer_id, amount, order_id, display_id from context
				}
			},
		},
	}
}

// ─── Escalation Flow ──────────────────────────────────────────────────────────
// Triggered by: CDC event (order.promised_date exceeded), manual staff action, cron

func EscalationFlow() []domain.WorkflowStep {
	return []domain.WorkflowStep{
		{
			Number: 1,
			Name:   "assess",
			Agent:  "OrderAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":   "assess_escalation",
					"order_id": raw["order_id"],
				}
			},
		},
		{
			Number: 2,
			Name:   "compensate",
			Agent:  "BillingAgent",
			ShouldSkip: func(ctx map[string]any) bool {
				severity, _ := ctx["severity"].(string)
				return severity == "low"
			},
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":   "apply_compensation",
					"order_id": raw["order_id"],
					// customer_id, severity from context
				}
			},
		},
		{
			Number: 3,
			Name:   "notify_customer_delay",
			Agent:  "NotifyAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":   "send",
					"template": "order.overdue",
					"order_id": raw["order_id"],
					// customer_id, revised_date from context
				}
			},
		},
		{
			Number: 4,
			Name:   "alert_staff",
			Agent:  "NotifyAgent",
			ShouldSkip: func(ctx map[string]any) bool {
				severity, _ := ctx["severity"].(string)
				return severity == "low"
			},
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":   "send_staff_alert",
					"order_id": raw["order_id"],
					"store_id": raw["store_id"],
					// severity from context
				}
			},
		},
	}
}

// ─── End-of-Day Reconciliation ────────────────────────────────────────────────
// Triggered by: cron at midnight
// Compares all payment_transactions against expected amounts, flags gaps.

func EndOfDayReconciliation() []domain.WorkflowStep {
	return []domain.WorkflowStep{
		{
			Number: 1,
			Name:   "collect_transactions",
			Agent:  "PaymentAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":   "reconcile_eod",
					"store_id": raw["store_id"],
					"date":     raw["date"],
				}
			},
		},
		{
			Number: 2,
			Name:   "flag_discrepancies",
			Agent:  "BillingAgent",
			ShouldSkip: func(ctx map[string]any) bool {
				count, _ := ctx["discrepancy_count"].(int)
				return count == 0
			},
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action": "flag_discrepancies",
					// discrepancies from context
				}
			},
		},
		{
			Number: 3,
			Name:   "notify_manager",
			Agent:  "NotifyAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{
					"action":   "send_staff_alert",
					"store_id": raw["store_id"],
					// summary from context
				}
			},
		},
	}
}

// ─── Simple single-step workflows ─────────────────────────────────────────────

func OrderStatusUpdate() []domain.WorkflowStep {
	return []domain.WorkflowStep{{
		Number: 1, Name: "update_status", Agent: "OrderAgent",
		BuildInput: func(ctx, raw map[string]any) map[string]any {
			return map[string]any{"action": "update_status", "order_id": raw["order_id"], "status": raw["status"], "notes": raw["notes"]}
		},
	}}
}

func OrderCancel() []domain.WorkflowStep {
	return []domain.WorkflowStep{
		{
			Number: 1, Name: "cancel_order", Agent: "OrderAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{"action": "cancel", "order_id": raw["order_id"], "reason": raw["reason"]}
			},
		},
		{
			Number: 2, Name: "notify_cancellation", Agent: "NotifyAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{"action": "send", "template": "order.cancelled", "order_id": raw["order_id"]}
			},
		},
	}
}

func PaymentRefund() []domain.WorkflowStep {
	return []domain.WorkflowStep{
		{
			Number: 1, Name: "refund", Agent: "PaymentAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{"action": "refund", "transaction_id": raw["transaction_id"], "amount": raw["amount"], "reason": raw["reason"]}
			},
		},
		{
			Number: 2, Name: "notify_refund", Agent: "NotifyAgent",
			BuildInput: func(ctx, raw map[string]any) map[string]any {
				return map[string]any{"action": "send", "template": "payment.refunded"}
			},
		},
	}
}
