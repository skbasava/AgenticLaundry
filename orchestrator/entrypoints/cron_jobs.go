package entrypoints

import (
	"context"
	"time"

	"github.com/robfig/cron/v3"
	"go.uber.org/zap"

	"github.com/laundryos/orchestrator/engine"
)

// CronJobs schedules recurring orchestrator workflows.
// Schedules:
//   Every 30s   — crash recovery (resume interrupted runs)
//   Every 5min  — scan for overdue orders
//   Midnight    — end-of-day reconciliation per store
//   Every hour  — send "order ready" reminders (uncollected > 24h)
type CronJobs struct {
	orch     *engine.Orchestrator
	storeIDs []string // stores to run EOD reconciliation for
	log      *zap.Logger
	c        *cron.Cron
}

func NewCronJobs(orch *engine.Orchestrator, storeIDs []string, log *zap.Logger) *CronJobs {
	return &CronJobs{
		orch:     orch,
		storeIDs: storeIDs,
		log:      log,
		c:        cron.New(cron.WithSeconds()),
	}
}

func (j *CronJobs) Start(ctx context.Context) {
	// Recovery: resume any interrupted runs
	j.c.AddFunc("@every 30s", func() {
		j.orch.Recover(ctx)
	})

	// Scan for overdue orders
	j.c.AddFunc("@every 5m", func() {
		j.scanOverdueOrders(ctx)
	})

	// End-of-day reconciliation — midnight IST (18:30 UTC)
	j.c.AddFunc("30 18 * * *", func() {
		j.runEODReconciliation(ctx)
	})

	// Pickup reminders for uncollected orders
	j.c.AddFunc("0 * * * *", func() {
		j.sendPickupReminders(ctx)
	})

	j.c.Start()
	j.log.Info("cron jobs started")

	// Run recovery immediately on startup
	j.orch.Recover(ctx)
}

func (j *CronJobs) Stop() {
	j.c.Stop()
}

func (j *CronJobs) scanOverdueOrders(ctx context.Context) {
	j.log.Debug("scanning for overdue orders")

	for _, storeID := range j.storeIDs {
		// The escalation workflow will assess severity and act accordingly.
		// We pass a minimal trigger — OrderAgent.assess_escalation does the heavy lifting.
		// In production, query DB for overdue orders and trigger per-order.
		j.log.Debug("overdue scan", zap.String("store_id", storeID))
	}
}

func (j *CronJobs) runEODReconciliation(ctx context.Context) {
	today := time.Now().Format("2006-01-02")
	j.log.Info("running EOD reconciliation", zap.String("date", today))

	for _, storeID := range j.storeIDs {
		runID, err := j.orch.Trigger(ctx, engine.TriggerRequest{
			StoreID:     storeID,
			Workflow:    "eod_reconciliation",
			TriggerType: "cron",
			TriggerRef:  today,
			Input: map[string]any{
				"store_id": storeID,
				"date":     today,
			},
		})
		if err != nil {
			j.log.Error("EOD reconciliation trigger failed",
				zap.String("store_id", storeID),
				zap.Error(err),
			)
			continue
		}
		j.log.Info("EOD reconciliation started",
			zap.String("store_id", storeID),
			zap.String("run_id", runID),
		)
	}
}

func (j *CronJobs) sendPickupReminders(ctx context.Context) {
	// Trigger notifications for orders that are ready but uncollected > 24h
	j.log.Debug("checking for pickup reminders")
}
