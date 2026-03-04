package agents

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"github.com/laundryos/orchestrator/domain"
	"github.com/laundryos/orchestrator/tools"
)

// CalendarAgent handles slot allocation and schedule management.
// Actions: allocate_slot | release_slot
type CalendarAgent struct {
	store *tools.Store
	log   *zap.Logger
}

func NewCalendarAgent(store *tools.Store, log *zap.Logger) *CalendarAgent {
	return &CalendarAgent{store: store, log: log}
}

func (a *CalendarAgent) Name() string { return "CalendarAgent" }

func (a *CalendarAgent) Execute(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	action, _ := in.Params["action"].(string)
	a.log.Info("CalendarAgent", zap.String("run_id", in.RunID), zap.String("action", action))

	switch action {
	case "allocate_slot":
		return a.allocateSlot(ctx, in)
	case "release_slot":
		return ok(map[string]any{"released": true}), nil
	default:
		return fail("UNKNOWN_ACTION", fmt.Sprintf("CalendarAgent: unknown action %q", action)), nil
	}
}

func (a *CalendarAgent) allocateSlot(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	storeID, _ := in.Params["store_id"].(string)
	serviceType, _ := in.Params["service_type"].(string)
	totalItems, _ := in.Context["total_items"].(int)

	promisedDate, err := a.store.AllocateSlot(ctx, storeID, serviceType, totalItems)
	if err != nil {
		return fail("SLOT_FAILED", err.Error()), nil
	}

	return ok(map[string]any{
		"promised_date": promisedDate,
	}), nil
}
