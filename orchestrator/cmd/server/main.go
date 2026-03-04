package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/laundryos/orchestrator/adapters"
	"github.com/laundryos/orchestrator/agents"
	"github.com/laundryos/orchestrator/engine"
	"github.com/laundryos/orchestrator/entrypoints"
	"github.com/laundryos/orchestrator/repository"
	"github.com/laundryos/orchestrator/tools"
	"github.com/laundryos/orchestrator/workflows"
	"github.com/laundryos/shared/auth"
	"github.com/laundryos/shared/config"
	"github.com/laundryos/shared/database"
	"github.com/laundryos/shared/logger"
	"github.com/laundryos/shared/middleware"
)

func main() {
	cfg, err := config.Load("laundryos-orchestrator")
	if err != nil {
		panic(fmt.Sprintf("config: %v", err))
	}

	log, err := logger.New("laundryos-orchestrator", cfg.Env)
	if err != nil {
		panic(err)
	}
	defer log.Sync()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// ── Infrastructure ────────────────────────────────────────────────
	db, err := database.NewPool(ctx, cfg.DB, log)
	if err != nil {
		log.Fatal("db connect", zap.Error(err))
	}
	defer db.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.Redis.Addr,
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	})
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Warn("redis ping failed — idempotency uses DB", zap.Error(err))
	}

	// ── Adapters ──────────────────────────────────────────────────────
	rzp := adapters.NewRazorpayAdapter(cfg.Razorpay.KeyID, cfg.Razorpay.KeySecret, cfg.Razorpay.WebhookSecret)
	wa  := adapters.NewWhatsAppAdapter(cfg.WhatsApp.PhoneNumberID, cfg.WhatsApp.AccessToken, cfg.WhatsApp.AppSecret)
	tg  := adapters.NewTelegramAdapter(cfg.Telegram.BotToken)

	if cfg.Telegram.WebhookURL != "" {
		if err := tg.SetWebhook(ctx, cfg.Telegram.WebhookURL); err != nil {
			log.Warn("telegram webhook set failed", zap.Error(err))
		}
	}

	// ── Tool store ────────────────────────────────────────────────────
	store := tools.NewStore(db, rdb, log)
	store.Razorpay = rzp
	store.WhatsApp = wa
	store.Telegram = tg

	// ── Engine ────────────────────────────────────────────────────────
	repo := repository.NewRunRepository(db, log)
	orch := engine.New(repo, log)

	orch.RegisterAgent(agents.NewOrderAgent(store, log))
	orch.RegisterAgent(agents.NewBillingAgent(store, log))
	orch.RegisterAgent(agents.NewPaymentAgent(store, log))
	orch.RegisterAgent(agents.NewNotifyAgent(store, log))
	orch.RegisterAgent(agents.NewCalendarAgent(store, log))

	orch.RegisterWorkflow("order_fulfilment",    workflows.OrderFulfilment())
	orch.RegisterWorkflow("payment_resolution",  workflows.PaymentResolution())
	orch.RegisterWorkflow("escalation",          workflows.EscalationFlow())
	orch.RegisterWorkflow("eod_reconciliation",  workflows.EndOfDayReconciliation())
	orch.RegisterWorkflow("order_status_update", workflows.OrderStatusUpdate())
	orch.RegisterWorkflow("order_cancel",        workflows.OrderCancel())
	orch.RegisterWorkflow("payment_refund",      workflows.PaymentRefund())

	// ── CDC consumer ──────────────────────────────────────────────────
	if cfg.Redpanda.Brokers[0] != "" {
		cdc, err := entrypoints.NewCDCConsumer(cfg.Redpanda.Brokers, orch, log)
		if err != nil {
			log.Warn("CDC consumer disabled", zap.Error(err))
		} else {
			go cdc.Start(ctx)
			defer cdc.Close()
		}
	}

	// ── Cron ─────────────────────────────────────────────────────────
	crons := entrypoints.NewCronJobs(orch, loadStoreIDs(ctx, db), log)
	go crons.Start(ctx)
	defer crons.Stop()

	// ── Auth ──────────────────────────────────────────────────────────
	firebaseClient, fbErr := auth.NewFirebaseClient(ctx, cfg.Firebase)
	if fbErr != nil {
		log.Warn("Firebase unavailable — auth disabled in dev", zap.Error(fbErr))
	}

	// ── Router ────────────────────────────────────────────────────────
	if cfg.Env == "production" {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(middleware.RequestID())
	r.Use(middleware.Logger(log))
	r.Use(middleware.CORS())

	if firebaseClient != nil {
		authMw := middleware.Auth(firebaseClient, false, log)
		r.Use(func(c *gin.Context) {
			if middleware.IsWebhookPath(c.FullPath()) || c.FullPath() == "/v1/health" {
				c.Next()
				return
			}
			authMw(c)
		})
		r.Use(middleware.Tenant())
	}

	entrypoints.NewRESTHandler(orch, log).Register(r)

	srv := &http.Server{
		Addr:         fmt.Sprintf(":%d", cfg.HTTPPort),
		Handler:      r,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	go func() {
		log.Info("server started", zap.Int("port", cfg.HTTPPort))
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal("server error", zap.Error(err))
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig

	log.Info("shutting down")
	cancel()
	shutCtx, sc := context.WithTimeout(context.Background(), 30*time.Second)
	defer sc()
	srv.Shutdown(shutCtx)
	log.Info("bye")
}

func loadStoreIDs(ctx context.Context, db *pgxpool.Pool) []string {
	rows, err := db.Query(ctx, `SELECT id FROM stores WHERE active = true`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	return ids
}
