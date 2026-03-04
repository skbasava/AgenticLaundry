package agents

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"github.com/laundryos/orchestrator/domain"
	"github.com/laundryos/orchestrator/tools"
)

// BillingAgent handles invoice creation, pricing calculation, and loyalty.
// Actions: calculate_price | create_invoice | update_payment_status | apply_compensation | get_invoice
type BillingAgent struct {
	store *tools.Store
	log   *zap.Logger
}

func NewBillingAgent(store *tools.Store, log *zap.Logger) *BillingAgent {
	return &BillingAgent{store: store, log: log}
}

func (a *BillingAgent) Name() string { return "BillingAgent" }

func (a *BillingAgent) Execute(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	action, _ := in.Params["action"].(string)
	a.log.Info("BillingAgent", zap.String("run_id", in.RunID), zap.String("action", action))

	switch action {
	case "calculate_price":
		return a.calculatePrice(ctx, in)
	case "create_invoice":
		return a.createInvoice(ctx, in)
	case "update_payment_status":
		return a.updatePaymentStatus(ctx, in)
	case "apply_compensation":
		return a.applyCompensation(ctx, in)
	default:
		return fail("UNKNOWN_ACTION", fmt.Sprintf("BillingAgent: unknown action %q", action)), nil
	}
}

func (a *BillingAgent) calculatePrice(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	storeID, _ := in.Params["store_id"].(string)
	orgID, _ := in.Params["org_id"].(string)
	serviceType, _ := in.Params["service_type"].(string)
	loyaltyPoints, _ := in.Params["loyalty_points"].(int)

	// Items come from context (set by OrderAgent.validate)
	rawItems, _ := in.Context["validated_items"].([]any)
	items := toMapSlice(rawItems)
	if len(items) == 0 {
		// Also check params directly
		rawItems2, _ := in.Params["items"].([]any)
		items = toMapSlice(rawItems2)
	}

	rules, err := a.store.GetPricingRules(ctx, storeID, orgID)
	if err != nil {
		return fail("RULES_FETCH_FAILED", err.Error()), nil
	}

	pricing := a.store.CalculatePrice(items, serviceType, rules, loyaltyPoints)

	return ok(map[string]any{
		"pricing_result":  pricing,
		"subtotal":        pricing["subtotal"],
		"discount_amount": pricing["discount_amount"],
		"tax_amount":      pricing["tax_amount"],
		"total_amount":    pricing["total_amount"],
		"loyalty_earned":  pricing["loyalty_earned"],
	}), nil
}

func (a *BillingAgent) createInvoice(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	orderID, _ := in.Context["order_id"].(string)
	storeID, _ := in.Params["store_id"].(string)
	orgID, _ := in.Params["org_id"].(string)
	serviceType, _ := in.Params["service_type"].(string)
	pricingResult, _ := in.Context["pricing_result"].(map[string]any)
	rawItems, _ := in.Context["validated_items"].([]any)
	items := toMapSlice(rawItems)

	params := map[string]any{
		"order_id":       orderID,
		"store_id":       storeID,
		"org_id":         orgID,
		"service_type":   serviceType,
		"pricing_result": pricingResult,
		"items":          items,
	}

	invoice, err := a.store.CreateInvoice(ctx, params)
	if err != nil {
		return fail("CREATE_INVOICE_FAILED", err.Error()), nil
	}

	return ok(map[string]any{
		"invoice_id":     invoice["id"],
		"invoice_number": invoice["invoice_number"],
		"total_amount":   invoice["total_amount"],
	}), nil
}

func (a *BillingAgent) updatePaymentStatus(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	invoiceID, _ := in.Params["invoice_id"].(string)
	if invoiceID == "" {
		invoiceID, _ = in.Context["invoice_id"].(string)
	}
	amount, _ := in.Params["amount"].(float64)
	status, _ := in.Params["status"].(string)

	if err := a.store.UpdateInvoicePayment(ctx, invoiceID, amount, status); err != nil {
		return fail("UPDATE_INVOICE_FAILED", err.Error()), nil
	}

	return ok(map[string]any{
		"invoice_id":     invoiceID,
		"payment_status": status,
		"amount_paid":    amount,
	}), nil
}

func (a *BillingAgent) applyCompensation(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	customerID, _ := in.Context["customer_id"].(string)
	orderID, _ := in.Params["order_id"].(string)
	severity, _ := in.Context["severity"].(string)

	// Compensation policy: low=50pts, medium=100pts+10%disc, high=200pts+free, critical=full refund
	var loyaltyPoints int
	var discountCode string
	var action string

	switch severity {
	case "critical":
		loyaltyPoints = 500
		action = "full_refund_initiated"
	case "high":
		loyaltyPoints = 200
		discountCode = "SORRY20"
		action = "free_delivery_added"
	case "medium":
		loyaltyPoints = 100
		discountCode = "SORRY10"
		action = "discount_applied"
	default: // low
		loyaltyPoints = 50
		action = "points_credited"
	}

	if loyaltyPoints > 0 && customerID != "" {
		a.store.CreditLoyaltyPoints(ctx, customerID, loyaltyPoints, fmt.Sprintf("compensation:%s", orderID))
	}

	return ok(map[string]any{
		"compensation_action": action,
		"loyalty_points":      loyaltyPoints,
		"discount_code":       discountCode,
		"severity":            severity,
	}), nil
}
