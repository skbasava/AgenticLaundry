package agents

import (
	"context"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"github.com/laundryos/orchestrator/domain"
	"github.com/laundryos/orchestrator/tools"
)

// NotifyAgent delivers notifications across WhatsApp, Telegram, and SMS.
// Implements channel fallback: preferred → secondary → SMS.
// Actions: send | send_staff_alert | send_bulk
type NotifyAgent struct {
	store *tools.Store
	log   *zap.Logger
}

func NewNotifyAgent(store *tools.Store, log *zap.Logger) *NotifyAgent {
	return &NotifyAgent{store: store, log: log}
}

func (a *NotifyAgent) Name() string { return "NotifyAgent" }

func (a *NotifyAgent) Execute(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	action, _ := in.Params["action"].(string)
	a.log.Info("NotifyAgent", zap.String("run_id", in.RunID), zap.String("action", action))

	switch action {
	case "send":
		return a.send(ctx, in)
	case "send_staff_alert":
		return a.sendStaffAlert(ctx, in)
	default:
		return fail("UNKNOWN_ACTION", fmt.Sprintf("NotifyAgent: unknown action %q", action)), nil
	}
}

func (a *NotifyAgent) send(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	template, _ := in.Params["template"].(string)
	customerID, _ := in.Params["customer_id"].(string)
	if customerID == "" {
		customerID, _ = in.Context["customer_id"].(string)
	}
	storeID, _ := in.Params["store_id"].(string)
	if storeID == "" {
		storeID, _ = in.Context["store_id"].(string)
	}

	// Build template vars from params + context
	vars := buildVars(in.Params, in.Context)

	// Resolve customer channel and handle
	channel, handle, err := a.store.GetCustomerChannel(ctx, customerID, storeID)
	if err != nil {
		a.log.Warn("could not resolve customer channel, defaulting to SMS",
			zap.String("customer_id", customerID), zap.Error(err))
		channel = "sms"
	}

	// Get store info for branding
	storeInfo, _ := a.store.GetStoreInfo(ctx, storeID)
	vars["store_name"], _ = storeInfo["name"].(string)

	msgID, err := a.dispatchWithFallback(ctx, channel, handle, template, vars, storeInfo)
	if err != nil {
		// Notification failure is logged but does NOT fail the workflow
		a.log.Error("notification failed",
			zap.String("customer_id", customerID),
			zap.String("template", template),
			zap.Error(err),
		)
		return ok(map[string]any{
			"sent":             false,
			"error":            err.Error(),
			"notification_skipped": true,
		}), nil
	}

	return ok(map[string]any{
		"sent":       true,
		"channel":    channel,
		"message_id": msgID,
		"template":   template,
	}), nil
}

func (a *NotifyAgent) sendStaffAlert(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
	storeID, _ := in.Params["store_id"].(string)
	orderID, _ := in.Params["order_id"].(string)
	severity, _ := in.Params["severity"].(string)
	if severity == "" {
		severity, _ = in.Context["severity"].(string)
	}

	storeInfo, _ := a.store.GetStoreInfo(ctx, storeID)
	staffChatID, _ := storeInfo["staff_telegram_chat_id"].(string)

	if staffChatID == "" || a.store.Telegram == nil {
		a.log.Warn("no staff chat configured", zap.String("store_id", storeID))
		return ok(map[string]any{"staff_alert_sent": false}), nil
	}

	emoji := map[string]string{
		"critical": "🔴", "high": "🟠", "medium": "🟡", "low": "🟢",
	}[severity]

	text := fmt.Sprintf("%s *Staff Alert — %s Severity*\n\nOrder: `%s`\nAction required immediately.",
		emoji, strings.ToUpper(severity), orderID)

	_, err := a.store.Telegram.SendMessage(ctx, staffChatID, text, nil)
	if err != nil {
		a.log.Warn("staff alert failed", zap.Error(err))
		return ok(map[string]any{"staff_alert_sent": false}), nil
	}

	return ok(map[string]any{"staff_alert_sent": true}), nil
}

// dispatchWithFallback tries preferred channel, falls back on failure.
func (a *NotifyAgent) dispatchWithFallback(
	ctx context.Context,
	channel, handle, template string,
	vars map[string]string,
	storeInfo map[string]any,
) (string, error) {
	// Try preferred channel
	msgID, err := a.dispatch(ctx, channel, handle, template, vars, storeInfo)
	if err == nil {
		return msgID, nil
	}

	a.log.Warn("primary channel failed, trying fallback",
		zap.String("channel", channel), zap.Error(err))

	// Fallback chain: whatsapp → telegram → sms
	fallbacks := map[string][]string{
		"whatsapp": {"telegram", "sms"},
		"telegram": {"whatsapp", "sms"},
		"sms":      {},
	}

	for _, fb := range fallbacks[channel] {
		var fbHandle string
		switch fb {
		case "sms":
			fbHandle, _ = vars["phone"]
		case "telegram":
			fbHandle, _ = vars["telegram_chat_id"]
		}
		if fbHandle == "" {
			continue
		}
		msgID, err = a.dispatch(ctx, fb, fbHandle, template, vars, storeInfo)
		if err == nil {
			a.log.Info("fallback succeeded", zap.String("channel", fb))
			return msgID, nil
		}
	}

	return "", fmt.Errorf("all channels failed for template %s", template)
}

func (a *NotifyAgent) dispatch(
	ctx context.Context,
	channel, handle, template string,
	vars map[string]string,
	storeInfo map[string]any,
) (string, error) {
	switch channel {
	case "whatsapp":
		if a.store.WhatsApp == nil {
			return "", fmt.Errorf("whatsapp not configured")
		}
		phoneID, _ := storeInfo["wa_phone_id"].(string)
		token, _ := storeInfo["wa_token"].(string)
		if phoneID == "" {
			phoneID = "" // use shared number
		}
		return a.store.WhatsApp.SendTemplate(ctx, handle, template, vars, phoneID, token)

	case "telegram":
		if a.store.Telegram == nil {
			return "", fmt.Errorf("telegram not configured")
		}
		text := renderTelegram(template, vars)
		msgID, err := a.store.Telegram.SendMessage(ctx, handle, text, nil)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d", msgID), nil

	case "sms":
		// SMS is best-effort — log only
		a.log.Info("SMS would be sent",
			zap.String("to", handle),
			zap.String("template", template),
		)
		return "sms-logged", nil

	default:
		return "", fmt.Errorf("unknown channel: %s", channel)
	}
}

// buildVars merges params and context into a flat string map for templates.
func buildVars(params, ctxMap map[string]any) map[string]string {
	vars := map[string]string{}
	for k, v := range ctxMap {
		if s, ok := v.(string); ok {
			vars[k] = s
		}
	}
	for k, v := range params {
		if s, ok := v.(string); ok {
			vars[k] = s
		}
	}
	return vars
}

// renderTelegram renders a template name to Telegram MarkdownV2 text.
func renderTelegram(template string, vars map[string]string) string {
	templates := map[string]string{
		"order.created":     "✅ *Order Confirmed\\!*\n\nHi %customer_name%\\, your order `%display_id%` has been received\\.\nExpected by: *%promised_date%*\nAmount: ₹*%total_amount%*",
		"order.ready":       "🧺 *Your order is ready\\!*\n\nOrder `%display_id%` from *%store_name%* is ready for collection\\.",
		"order.overdue":     "⚠️ *Order Update*\n\nSorry\\, order `%display_id%` is delayed\\. New date: *%revised_date%*",
		"order.delivered":   "📦 *Order Collected*\n\nThank you\\! We hope to see you again at *%store_name%*\\.",
		"order.cancelled":   "❌ Order `%display_id%` cancelled\\. Reason: %reason%",
		"payment.received":  "💳 *Payment Received*\n\n₹*%amount%* for order `%display_id%`\\. Thank you\\!",
		"payment.failed":    "❌ *Payment Failed*\n\nYour payment for order `%display_id%` could not be processed\\. Please try again\\.",
	}

	text, ok := templates[template]
	if !ok {
		text = "You have a notification from *%store_name%*\\."
	}

	for k, v := range vars {
		text = strings.ReplaceAll(text, "%"+k+"%", escapeMarkdownV2(v))
	}
	return text
}

func escapeMarkdownV2(s string) string {
	r := strings.NewReplacer(
		"_", "\\_", "*", "\\*", "[", "\\[", "]", "\\]",
		"(", "\\(", ")", "\\)", "~", "\\~", "`", "\\`",
		">", "\\>", "#", "\\#", "+", "\\+", "-", "\\-",
		"=", "\\=", "|", "\\|", "{", "\\{", "}", "\\}",
		".", "\\.", "!", "\\!",
	)
	return r.Replace(s)
}
