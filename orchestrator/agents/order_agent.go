package agents

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"

	"github.com/laundryos/orchestrator/domain"
	"github.com/laundryos/orchestrator/tools"
)

// OrderAgent handles all order lifecycle operations.
// Actions: validate | create | update_status | cancel | assess_escalation | get
type OrderAgent struct {
	store *tools.Store
	log   *zap.Logger
}

func NewOrderAgent(store *tools.Store, log *zap.Logger) *OrderAgent {
	return &OrderAgent{store: store, log: log}
}

func (a *OrderAgent) Name() string { return "OrderAgent" }

func (a *OrderAgent) Execute(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	action, _ := in.Params["action"].(string)
	a.log.Info("OrderAgent", zap.String("run_id", in.RunID), zap.String("action", action))

	switch action {
	case "validate":
		return a.validate(ctx, in)
	case "create":
		return a.create(ctx, in)
	case "update_status":
		return a.updateStatus(ctx, in)
	case "cancel":
		return a.cancel(ctx, in)
	case "assess_escalation":
		return a.assessEscalation(ctx, in)
	case "get":
		return a.get(ctx, in)
	default:
		return fail("UNKNOWN_ACTION", fmt.Sprintf("OrderAgent: unknown action %q", action)), nil
	}
}

func (a *OrderAgent) validate(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	customerID, _ := in.Params["customer_id"].(string)
	storeID, _ := in.Params["store_id"].(string)
	serviceType, _ := in.Params["service_type"].(string)
	rawItems, _ := in.Params["items"].([]any)

	items := toMapSlice(rawItems)

	customer, err := a.store.ValidateCustomer(ctx, customerID, storeID)
	if err != nil {
		return fail("INVALID_CUSTOMER", err.Error()), nil
	}

	validatedItems, err := a.store.ValidateItems(ctx, items, serviceType)
	if err != nil {
		return fail("INVALID_ITEMS", err.Error()), nil
	}

	hasCapacity, err := a.store.CheckStoreCapacity(ctx, storeID, serviceType)
	if err != nil || !hasCapacity {
		return fail("NO_CAPACITY", "store cannot accept more orders for this service type"), nil
	}

	totalItems := 0
	for _, item := range validatedItems {
		qty, _ := item["quantity"].(int)
		totalItems += qty
	}

	return ok(map[string]any{
		"validated_items": validatedItems,
		"customer":        customer,
		"customer_name":   customer["name"],
		"customer_phone":  customer["phone"],
		"total_items":     totalItems,
	}), nil
}

func (a *OrderAgent) create(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	pricing, _ := in.Context["pricing_result"].(map[string]any)
	promisedDate, _ := in.Context["promised_date"].(string)

	totalAmount, _ := pricing["total_amount"].(float64)
	taxAmount, _ := pricing["tax_amount"].(float64)

	params := map[string]any{
		"customer_id":   in.Params["customer_id"],
		"store_id":      in.Params["store_id"],
		"org_id":        in.Params["org_id"],
		"service_type":  in.Params["service_type"],
		"notes":         in.Params["notes"],
		"total_amount":  totalAmount,
		"tax_amount":    taxAmount,
		"promised_date": promisedDate,
	}

	order, err := a.store.CreateOrder(ctx, params)
	if err != nil {
		return fail("CREATE_FAILED", err.Error()), nil
	}

	return ok(map[string]any{
		"order_id":   order["id"],
		"display_id": order["display_id"],
		"status":     "new",
	}), nil
}

func (a *OrderAgent) updateStatus(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	orderID, _ := in.Params["order_id"].(string)
	// Fall back to context order_id if not in params
	if orderID == "" {
		orderID, _ = in.Context["order_id"].(string)
	}
	status, _ := in.Params["status"].(string)
	notes, _ := in.Params["notes"].(string)

	if err := a.store.UpdateOrderStatus(ctx, orderID, status, notes); err != nil {
		return fail("UPDATE_FAILED", err.Error()), nil
	}

	return ok(map[string]any{
		"order_id":       orderID,
		"status_updated": status,
	}), nil
}

func (a *OrderAgent) cancel(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	orderID, _ := in.Params["order_id"].(string)
	if orderID == "" {
		orderID, _ = in.Context["order_id"].(string)
	}
	reason, _ := in.Params["reason"].(string)

	if err := a.store.UpdateOrderStatus(ctx, orderID, "cancelled", reason); err != nil {
		return fail("CANCEL_FAILED", err.Error()), nil
	}

	return ok(map[string]any{
		"order_id":  orderID,
		"cancelled": true,
		"reason":    reason,
	}), nil
}

func (a *OrderAgent) assessEscalation(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	orderID, _ := in.Params["order_id"].(string)

	order, err := a.store.GetOrder(ctx, orderID)
	if err != nil {
		return fail("ORDER_NOT_FOUND", err.Error()), nil
	}

	severity := "low"
	revisedDate := time.Now().Add(24 * time.Hour).Format(time.RFC3339)

	if promisedStr, ok := order["promised_date"].(string); ok {
		promised, err := time.Parse(time.RFC3339, promisedStr)
		if err == nil {
			overdue := time.Since(promised)
			switch {
			case overdue > 48*time.Hour:
				severity = "critical"
				revisedDate = time.Now().Add(4 * time.Hour).Format(time.RFC3339)
			case overdue > 24*time.Hour:
				severity = "high"
				revisedDate = time.Now().Add(8 * time.Hour).Format(time.RFC3339)
			case overdue > 4*time.Hour:
				severity = "medium"
				revisedDate = time.Now().Add(12 * time.Hour).Format(time.RFC3339)
			}
		}
	}

	return ok(map[string]any{
		"order_id":     orderID,
		"severity":     severity,
		"customer_id":  order["customer_id"],
		"customer_name": order["customer_name"],
		"revised_date": revisedDate,
		"order_status": order["status"],
		"store_id":     order["store_id"],
	}), nil
}

func (a *OrderAgent) get(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	orderID, _ := in.Params["order_id"].(string)
	order, err := a.store.GetOrder(ctx, orderID)
	if err != nil {
		return fail("NOT_FOUND", err.Error()), nil
	}
	return ok(order), nil
}
