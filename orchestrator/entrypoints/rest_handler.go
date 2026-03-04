package entrypoints

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/laundryos/orchestrator/engine"
)

// RESTHandler exposes the orchestrator to HTTP clients (staff portal, mobile app).
// Routes:
//   POST /v1/orders                     → OrderFulfilment workflow
//   POST /v1/orders/:id/cancel          → cancel order
//   POST /v1/orders/:id/status          → update status
//   POST /v1/payments/intents/:id/confirm-cash → PaymentResolution (cash)
//   GET  /v1/runs/:id                   → poll orchestration run status
//   POST /v1/webhooks/razorpay          → PaymentResolution (Razorpay)
//   POST /v1/webhooks/billdesk          → PaymentResolution (BillDesk)
//   GET  /v1/health                     → liveness probe
type RESTHandler struct {
	orch *engine.Orchestrator
	log  *zap.Logger
}

func NewRESTHandler(orch *engine.Orchestrator, log *zap.Logger) *RESTHandler {
	return &RESTHandler{orch: orch, log: log}
}

func (h *RESTHandler) Register(r *gin.Engine) {
	v1 := r.Group("/v1")

	v1.GET("/health", h.health)

	// Orders
	orders := v1.Group("/orders")
	orders.POST("", h.createOrder)
	orders.GET("/:id", h.getOrder)
	orders.POST("/:id/cancel", h.cancelOrder)
	orders.PATCH("/:id/status", h.updateStatus)

	// Payments
	payments := v1.Group("/payments")
	payments.POST("/intents/:id/confirm-cash", h.confirmCash)
	payments.POST("/intents/:id/refund", h.initiateRefund)

	// Webhooks
	webhooks := v1.Group("/webhooks")
	webhooks.POST("/razorpay", h.webhookRazorpay)
	webhooks.POST("/billdesk", h.webhookBillDesk)
	webhooks.POST("/whatsapp", h.webhookWhatsApp)
	webhooks.GET("/whatsapp", h.verifyWhatsApp)
	webhooks.POST("/telegram", h.webhookTelegram)

	// Run status (for polling async workflows)
	v1.GET("/runs/:id", h.getRunStatus)
}

func (h *RESTHandler) health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// POST /v1/orders
func (h *RESTHandler) createOrder(c *gin.Context) {
	var req struct {
		CustomerID      string         `json:"customer_id" binding:"required"`
		ServiceType     string         `json:"service_type" binding:"required"`
		Items           []map[string]any `json:"items" binding:"required"`
		Notes           string         `json:"notes"`
		LoyaltyPoints   int            `json:"loyalty_points"`
		PaymentProvider string         `json:"payment_provider"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Extract tenant context from JWT (set by auth middleware)
	orgID := c.GetString("org_id")
	storeID := c.GetString("store_id")
	if orgID == "" || storeID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing tenant context"})
		return
	}

	runID, err := h.orch.Trigger(c.Request.Context(), engine.TriggerRequest{
		OrgID:       orgID,
		StoreID:     storeID,
		Workflow:    "order_fulfilment",
		TriggerType: "api",
		TriggerRef:  req.CustomerID,
		Input: map[string]any{
			"customer_id":      req.CustomerID,
			"store_id":         storeID,
			"org_id":           orgID,
			"service_type":     req.ServiceType,
			"items":            req.Items,
			"notes":            req.Notes,
			"loyalty_points":   req.LoyaltyPoints,
			"payment_provider": req.PaymentProvider,
		},
	})
	if err != nil {
		h.log.Error("create order failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"run_id":  runID,
		"message": "order creation in progress",
		"status_url": "/v1/runs/" + runID,
	})
}

// GET /v1/orders/:id
func (h *RESTHandler) getOrder(c *gin.Context) {
	// Direct DB lookup bypasses orchestrator for read operations
	c.JSON(http.StatusOK, gin.H{"order_id": c.Param("id"), "note": "direct DB lookup"})
}

// POST /v1/orders/:id/cancel
func (h *RESTHandler) cancelOrder(c *gin.Context) {
	var req struct {
		Reason string `json:"reason"`
	}
	c.ShouldBindJSON(&req)

	orgID := c.GetString("org_id")
	storeID := c.GetString("store_id")

	runID, err := h.orch.Trigger(c.Request.Context(), engine.TriggerRequest{
		OrgID:       orgID,
		StoreID:     storeID,
		Workflow:    "order_cancel",
		TriggerType: "api",
		TriggerRef:  c.Param("id"),
		Input: map[string]any{
			"order_id": c.Param("id"),
			"reason":   req.Reason,
		},
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{"run_id": runID})
}

// PATCH /v1/orders/:id/status
func (h *RESTHandler) updateStatus(c *gin.Context) {
	var req struct {
		Status string `json:"status" binding:"required"`
		Notes  string `json:"notes"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	orgID := c.GetString("org_id")
	storeID := c.GetString("store_id")

	runID, err := h.orch.Trigger(c.Request.Context(), engine.TriggerRequest{
		OrgID:       orgID,
		StoreID:     storeID,
		Workflow:    "order_status_update",
		TriggerType: "api",
		TriggerRef:  c.Param("id"),
		Input: map[string]any{
			"order_id": c.Param("id"),
			"status":   req.Status,
			"notes":    req.Notes,
		},
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{"run_id": runID})
}

// POST /v1/payments/intents/:id/confirm-cash
func (h *RESTHandler) confirmCash(c *gin.Context) {
	var req struct {
		Amount      float64 `json:"amount" binding:"required"`
		CollectedBy string  `json:"collected_by"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	orgID := c.GetString("org_id")
	storeID := c.GetString("store_id")

	run, err := h.orch.TriggerSync(c.Request.Context(), engine.TriggerRequest{
		OrgID:       orgID,
		StoreID:     storeID,
		Workflow:    "payment_resolution",
		TriggerType: "api",
		TriggerRef:  c.Param("id"),
		Input: map[string]any{
			"provider":     "cash",
			"intent_id":    c.Param("id"),
			"amount":       req.Amount,
			"collected_by": req.CollectedBy,
			// For cash: build a synthetic verified txn directly
			"payload":   []byte(`{}`),
			"signature": "",
		},
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"run_id":         run.ID,
		"status":         run.Status,
		"payment_status": run.Context["payment_status"],
	})
}

// POST /v1/payments/intents/:id/refund
func (h *RESTHandler) initiateRefund(c *gin.Context) {
	var req struct {
		Amount float64 `json:"amount" binding:"required"`
		Reason string  `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	orgID := c.GetString("org_id")
	storeID := c.GetString("store_id")

	runID, err := h.orch.Trigger(c.Request.Context(), engine.TriggerRequest{
		OrgID:       orgID,
		StoreID:     storeID,
		Workflow:    "payment_refund",
		TriggerType: "api",
		TriggerRef:  c.Param("id"),
		Input: map[string]any{
			"intent_id": c.Param("id"),
			"amount":    req.Amount,
			"reason":    req.Reason,
		},
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusAccepted, gin.H{"run_id": runID})
}

// POST /v1/webhooks/razorpay
func (h *RESTHandler) webhookRazorpay(c *gin.Context) {
	body, _ := c.GetRawData()
	signature := c.GetHeader("X-Razorpay-Signature")

	orgID := c.GetString("org_id")
	storeID := c.GetString("store_id")

	// Fire and forget — webhook processing is async
	runID, err := h.orch.Trigger(c.Request.Context(), engine.TriggerRequest{
		OrgID:       orgID,
		StoreID:     storeID,
		Workflow:    "payment_resolution",
		TriggerType: "webhook",
		TriggerRef:  "razorpay",
		Input: map[string]any{
			"provider":  "razorpay",
			"payload":   body,
			"signature": signature,
		},
	})
	if err != nil {
		h.log.Error("webhook trigger failed", zap.Error(err))
		// Return 200 anyway — gateway will retry, we don't want retry storms
	}

	h.log.Info("razorpay webhook received", zap.String("run_id", runID))
	c.JSON(http.StatusOK, gin.H{"status": "accepted"})
}

// POST /v1/webhooks/billdesk
func (h *RESTHandler) webhookBillDesk(c *gin.Context) {
	body, _ := c.GetRawData()
	headers := map[string]string{
		"bd-timestamp": c.GetHeader("bd-timestamp"),
		"bd-signature": c.GetHeader("bd-signature"),
	}

	orgID := c.GetString("org_id")
	storeID := c.GetString("store_id")

	runID, _ := h.orch.Trigger(c.Request.Context(), engine.TriggerRequest{
		OrgID:       orgID,
		StoreID:     storeID,
		Workflow:    "payment_resolution",
		TriggerType: "webhook",
		TriggerRef:  "billdesk",
		Input: map[string]any{
			"provider":  "billdesk",
			"payload":   body,
			"signature": headers["bd-signature"],
			"headers":   headers,
		},
	})

	h.log.Info("billdesk webhook received", zap.String("run_id", runID))
	c.JSON(http.StatusOK, gin.H{"status": "accepted"})
}

// POST /v1/webhooks/whatsapp
func (h *RESTHandler) webhookWhatsApp(c *gin.Context) {
	body, _ := c.GetRawData()
	signature := c.GetHeader("X-Hub-Signature-256")

	orgID := c.GetString("org_id")
	storeID := c.GetString("store_id")

	runID, _ := h.orch.Trigger(c.Request.Context(), engine.TriggerRequest{
		OrgID:       orgID,
		StoreID:     storeID,
		Workflow:    "bot_message",
		TriggerType: "webhook",
		TriggerRef:  "whatsapp",
		Input: map[string]any{
			"channel":   "whatsapp",
			"payload":   body,
			"signature": signature,
		},
	})

	h.log.Info("whatsapp webhook received", zap.String("run_id", runID))
	c.JSON(http.StatusOK, gin.H{"status": "accepted"})
}

// GET /v1/webhooks/whatsapp — Meta webhook verification challenge
func (h *RESTHandler) verifyWhatsApp(c *gin.Context) {
	if c.Query("hub.mode") == "subscribe" {
		c.String(http.StatusOK, c.Query("hub.challenge"))
		return
	}
	c.Status(http.StatusForbidden)
}

// POST /v1/webhooks/telegram
func (h *RESTHandler) webhookTelegram(c *gin.Context) {
	body, _ := c.GetRawData()

	orgID := c.GetString("org_id")
	storeID := c.GetString("store_id")

	h.orch.Trigger(c.Request.Context(), engine.TriggerRequest{
		OrgID:       orgID,
		StoreID:     storeID,
		Workflow:    "bot_message",
		TriggerType: "webhook",
		TriggerRef:  "telegram",
		Input: map[string]any{
			"channel": "telegram",
			"payload": body,
		},
	})

	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// GET /v1/runs/:id
func (h *RESTHandler) getRunStatus(c *gin.Context) {
	run, err := h.orch.GetRun(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "run not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"id":           run.ID,
		"workflow":     run.Workflow,
		"status":       run.Status,
		"current_step": run.CurrentStep,
		"context":      run.Context,
		"error":        run.ErrorMsg,
		"created_at":   run.CreatedAt,
		"updated_at":   run.UpdatedAt,
	})
}
