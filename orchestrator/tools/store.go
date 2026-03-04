package tools

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// Store is the unified tool store — wraps Postgres + Redis + external API clients.
// All agents receive a *Store and call methods on it. Methods are the "tools".
type Store struct {
	db    *pgxpool.Pool
	cache *redis.Client
	log   *zap.Logger

	// External API clients — injected
	Razorpay  RazorpayClient
	BillDesk  BillDeskClient
	WhatsApp  WhatsAppClient
	Telegram  TelegramClient
}

func NewStore(db *pgxpool.Pool, cache *redis.Client, log *zap.Logger) *Store {
	return &Store{db: db, cache: cache, log: log}
}

// ─── Order Tools ──────────────────────────────────────────────────────────────

func (s *Store) GetOrder(ctx context.Context, orderID string) (map[string]any, error) {
	row := s.db.QueryRow(ctx, `
		SELECT o.id, o.display_id, o.store_id, o.org_id, o.customer_id,
		       o.service_type, o.status, o.total_amount, o.tax_amount,
		       o.promised_date, o.notes,
		       c.name as customer_name, c.phone as customer_phone
		FROM orders o
		JOIN customers c ON c.id = o.customer_id
		WHERE o.id = $1`, orderID)

	var id, displayID, storeID, orgID, customerID, serviceType, status, customerName, customerPhone, notes string
	var totalAmount, taxAmount float64
	var promisedDate time.Time

	if err := row.Scan(&id, &displayID, &storeID, &orgID, &customerID,
		&serviceType, &status, &totalAmount, &taxAmount,
		&promisedDate, &notes, &customerName, &customerPhone); err != nil {
		return nil, fmt.Errorf("get order: %w", err)
	}

	return map[string]any{
		"id":            id,
		"display_id":    displayID,
		"store_id":      storeID,
		"org_id":        orgID,
		"customer_id":   customerID,
		"service_type":  serviceType,
		"status":        status,
		"total_amount":  totalAmount,
		"tax_amount":    taxAmount,
		"promised_date": promisedDate.Format(time.RFC3339),
		"notes":         notes,
		"customer_name":  customerName,
		"customer_phone": customerPhone,
	}, nil
}

func (s *Store) CreateOrder(ctx context.Context, params map[string]any) (map[string]any, error) {
	customerID, _ := params["customer_id"].(string)
	storeID, _ := params["store_id"].(string)
	orgID, _ := params["org_id"].(string)
	serviceType, _ := params["service_type"].(string)
	promisedDateStr, _ := params["promised_date"].(string)
	notes, _ := params["notes"].(string)
	totalAmount, _ := params["total_amount"].(float64)
	taxAmount, _ := params["tax_amount"].(float64)

	promisedDate, _ := time.Parse(time.RFC3339, promisedDateStr)
	if promisedDate.IsZero() {
		promisedDate = time.Now().Add(48 * time.Hour)
	}

	var orderID, displayID string
	err := s.db.QueryRow(ctx, `
		INSERT INTO orders
			(store_id, org_id, customer_id, service_type, status,
			 total_amount, tax_amount, promised_date, notes)
		VALUES ($1,$2,$3,$4,'new',$5,$6,$7,$8)
		RETURNING id,
		          'ORD-' || TO_CHAR(NOW(),'YYYYMMDD') || '-' || LPAD(nextval('order_display_seq')::text,4,'0')`,
		storeID, orgID, customerID, serviceType,
		totalAmount, taxAmount, promisedDate, notes,
	).Scan(&orderID, &displayID)
	if err != nil {
		return nil, fmt.Errorf("create order: %w", err)
	}

	return map[string]any{
		"id":         orderID,
		"display_id": displayID,
		"status":     "new",
	}, nil
}

func (s *Store) UpdateOrderStatus(ctx context.Context, orderID, status, notes string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE orders SET status=$2, notes=COALESCE(NULLIF($3,''),notes), updated_at=NOW()
		WHERE id=$1`, orderID, status, notes)
	return err
}

func (s *Store) ValidateCustomer(ctx context.Context, customerID, storeID string) (map[string]any, error) {
	var id, name, phone string
	var active bool
	err := s.db.QueryRow(ctx, `
		SELECT id, name, phone, active FROM customers
		WHERE id=$1 AND (store_id=$2 OR store_id IS NULL)`, customerID, storeID,
	).Scan(&id, &name, &phone, &active)
	if err != nil {
		return nil, fmt.Errorf("customer not found: %w", err)
	}
	if !active {
		return nil, fmt.Errorf("customer account is inactive")
	}
	return map[string]any{"id": id, "name": name, "phone": phone}, nil
}

func (s *Store) ValidateItems(ctx context.Context, items []map[string]any, serviceType string) ([]map[string]any, error) {
	validated := make([]map[string]any, 0, len(items))
	for _, item := range items {
		articleID, _ := item["article_id"].(string)
		quantity, _ := item["quantity"].(float64)

		var name, priceCol string
		switch serviceType {
		case "wash_fold":
			priceCol = "price_wash_fold"
		case "wash_iron":
			priceCol = "price_wash_iron"
		case "dry_clean":
			priceCol = "price_dry_clean"
		case "express":
			priceCol = "price_express"
		default:
			priceCol = "price_wash_fold"
		}

		var unitPrice float64
		err := s.db.QueryRow(ctx, fmt.Sprintf(
			`SELECT name, %s FROM laundry_articles WHERE id=$1 AND active=true`, priceCol),
			articleID,
		).Scan(&name, &unitPrice)
		if err != nil {
			return nil, fmt.Errorf("article %s not found or not available for %s", articleID, serviceType)
		}

		validated = append(validated, map[string]any{
			"article_id":  articleID,
			"name":        name,
			"quantity":    int(quantity),
			"unit_price":  unitPrice,
			"subtotal":    unitPrice * quantity,
			"care_notes":  item["care_notes"],
		})
	}
	return validated, nil
}

func (s *Store) CheckStoreCapacity(ctx context.Context, storeID, serviceType string) (bool, error) {
	var activeOrders int
	s.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM orders
		WHERE store_id=$1 AND service_type=$2 AND status IN ('new','processing')`,
		storeID, serviceType,
	).Scan(&activeOrders)
	return activeOrders < 200, nil // configurable threshold
}

// ─── Billing Tools ────────────────────────────────────────────────────────────

func (s *Store) GetPricingRules(ctx context.Context, storeID, orgID string) ([]map[string]any, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, rule_type, discount_type, discount_value, min_quantity,
		       service_types, priority, name
		FROM pricing_rules
		WHERE (store_id=$1 OR org_id=$2 OR (store_id IS NULL AND org_id IS NULL))
		  AND active=true
		  AND (valid_from IS NULL OR valid_from <= NOW())
		  AND (valid_until IS NULL OR valid_until >= NOW())
		ORDER BY priority DESC`, storeID, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []map[string]any
	for rows.Next() {
		var id, ruleType, discountType, name string
		var discountValue float64
		var minQuantity int
		var serviceTypes []string
		var priority int
		rows.Scan(&id, &ruleType, &discountType, &discountValue, &minQuantity,
			&serviceTypes, &priority, &name)
		rules = append(rules, map[string]any{
			"id": id, "rule_type": ruleType, "discount_type": discountType,
			"discount_value": discountValue, "min_quantity": minQuantity,
			"service_types": serviceTypes, "priority": priority, "name": name,
		})
	}
	return rules, nil
}

func (s *Store) CalculatePrice(items []map[string]any, serviceType string, rules []map[string]any, loyaltyPoints int) map[string]any {
	var subtotal float64
	for _, item := range items {
		subtotal += item["subtotal"].(float64)
	}

	// Apply pricing rules
	var discount float64
	for _, rule := range rules {
		serviceTypes, _ := rule["service_types"].([]any)
		applicable := len(serviceTypes) == 0
		for _, st := range serviceTypes {
			if st.(string) == serviceType {
				applicable = true
				break
			}
		}
		if !applicable {
			continue
		}

		discountType, _ := rule["discount_type"].(string)
		discountValue, _ := rule["discount_value"].(float64)

		switch discountType {
		case "percentage":
			discount += subtotal * (discountValue / 100)
		case "flat":
			discount += discountValue
		}
	}

	// Loyalty points: 1 point = ₹1 discount, max 20% of subtotal
	loyaltyDiscount := float64(loyaltyPoints)
	maxLoyaltyDiscount := subtotal * 0.20
	if loyaltyDiscount > maxLoyaltyDiscount {
		loyaltyDiscount = maxLoyaltyDiscount
	}
	discount += loyaltyDiscount

	taxableAmount := subtotal - discount
	if taxableAmount < 0 {
		taxableAmount = 0
	}
	taxAmount := taxableAmount * 0.18 // 18% GST
	total := taxableAmount + taxAmount

	return map[string]any{
		"subtotal":         subtotal,
		"discount_amount":  discount,
		"taxable_amount":   taxableAmount,
		"tax_amount":       taxAmount,
		"total_amount":     total,
		"loyalty_redeemed": loyaltyPoints,
		"loyalty_earned":   int(total / 100), // 1 point per ₹100
	}
}

func (s *Store) CreateInvoice(ctx context.Context, params map[string]any) (map[string]any, error) {
	orderID, _ := params["order_id"].(string)
	storeID, _ := params["store_id"].(string)
	orgID, _ := params["org_id"].(string)
	pricing, _ := params["pricing_result"].(map[string]any)

	subtotal, _ := pricing["subtotal"].(float64)
	discountAmount, _ := pricing["discount_amount"].(float64)
	taxAmount, _ := pricing["tax_amount"].(float64)
	totalAmount, _ := pricing["total_amount"].(float64)
	loyaltyEarned, _ := pricing["loyalty_earned"].(int)

	var invoiceID, invoiceNumber string
	err := s.db.QueryRow(ctx, `
		INSERT INTO invoices
			(order_id, store_id, org_id, status,
			 subtotal, discount_amount, tax_amount, total_amount,
			 loyalty_points_earned, issued_at)
		VALUES ($1,$2,$3,'issued',$4,$5,$6,$7,$8,NOW())
		RETURNING id,
		          'INV-' || TO_CHAR(NOW(),'YYYYMMDD') || '-' || substring(id::text,1,8)`,
		orderID, storeID, orgID,
		subtotal, discountAmount, taxAmount, totalAmount, loyaltyEarned,
	).Scan(&invoiceID, &invoiceNumber)
	if err != nil {
		return nil, fmt.Errorf("create invoice: %w", err)
	}

	// Insert line items
	items, _ := params["items"].([]map[string]any)
	for _, item := range items {
		s.db.Exec(ctx, `
			INSERT INTO invoice_line_items
				(invoice_id, article_id, description, quantity, unit_price, line_total, tax_amount)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			invoiceID, item["article_id"],
			fmt.Sprintf("%s (%s)", item["name"], params["service_type"]),
			item["quantity"], item["unit_price"], item["subtotal"],
			taxAmount/float64(len(items)),
		)
	}

	return map[string]any{
		"id":             invoiceID,
		"invoice_number": invoiceNumber,
		"total_amount":   totalAmount,
	}, nil
}

func (s *Store) UpdateInvoicePayment(ctx context.Context, invoiceID string, amount float64, status string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE invoices SET
			amount_paid = COALESCE(amount_paid,0) + $2,
			status      = $3,
			paid_at     = CASE WHEN $3='paid' THEN NOW() ELSE paid_at END,
			updated_at  = NOW()
		WHERE id=$1`, invoiceID, amount, status)
	return err
}

// ─── Payment Tools ────────────────────────────────────────────────────────────

func (s *Store) CreatePaymentIntent(ctx context.Context, invoiceID, orderID, storeID, provider string, amount float64) (map[string]any, error) {
	idempKey := fmt.Sprintf("pay:init:%s:%s", invoiceID, provider)

	var intentID string
	err := s.db.QueryRow(ctx, `
		INSERT INTO payment_intents
			(invoice_id, store_id, provider, amount, status,
			 idempotency_key, expires_at)
		VALUES ($1,$2,$3,$4,'created',$5,NOW()+INTERVAL '24 hours')
		ON CONFLICT (idempotency_key) DO UPDATE SET updated_at=NOW()
		RETURNING id`,
		invoiceID, storeID, provider, amount, idempKey,
	).Scan(&intentID)
	if err != nil {
		return nil, fmt.Errorf("create intent: %w", err)
	}

	result := map[string]any{
		"id":           intentID,
		"provider":     provider,
		"amount":       amount,
		"status":       "created",
		"checkout_url": "",
	}

	// For gateway providers, create the gateway order
	switch provider {
	case "razorpay":
		if s.Razorpay != nil {
			gwOrder, err := s.Razorpay.CreateOrder(ctx, intentID, amount)
			if err != nil {
				s.log.Warn("razorpay order creation failed", zap.Error(err))
			} else {
				result["gateway_order_id"] = gwOrder["id"]
			}
		}
	case "billdesk":
		if s.BillDesk != nil {
			gwOrder, err := s.BillDesk.CreateOrder(ctx, intentID, amount, storeID)
			if err != nil {
				s.log.Warn("billdesk order creation failed", zap.Error(err))
			} else {
				result["checkout_url"] = gwOrder["checkout_url"]
			}
		}
	}

	return result, nil
}

func (s *Store) ConfirmPayment(ctx context.Context, intentID string, amount float64, gatewayTxnID string) (map[string]any, error) {
	var invoiceID string
	s.db.QueryRow(ctx, `
		UPDATE payment_intents SET status='succeeded', updated_at=NOW()
		WHERE id=$1 RETURNING invoice_id`, intentID,
	).Scan(&invoiceID)

	var txnID string
	err := s.db.QueryRow(ctx, `
		INSERT INTO payment_transactions
			(intent_id, invoice_id, txn_type, amount, status, gateway_txn_id, processed_at)
		VALUES ($1,$2,'charge',$3,'succeeded',$4,NOW())
		RETURNING id`,
		intentID, invoiceID, amount, gatewayTxnID,
	).Scan(&txnID)
	if err != nil {
		return nil, fmt.Errorf("record transaction: %w", err)
	}

	return map[string]any{
		"transaction_id": txnID,
		"invoice_id":     invoiceID,
		"amount":         amount,
		"status":         "succeeded",
	}, nil
}

func (s *Store) CheckIdempotency(ctx context.Context, key string) (bool, error) {
	exists, err := s.cache.Exists(ctx, "idempotent:"+key).Result()
	if err != nil {
		// Fall back to DB check
		var count int
		s.db.QueryRow(ctx, `
			SELECT COUNT(*) FROM payment_intents WHERE idempotency_key=$1`, key,
		).Scan(&count)
		return count > 0, nil
	}
	return exists > 0, nil
}

// ─── Calendar Tools ───────────────────────────────────────────────────────────

func (s *Store) AllocateSlot(ctx context.Context, storeID, serviceType string, itemCount int) (string, error) {
	// Find next available slot based on store capacity and existing bookings
	var slotTime time.Time
	err := s.db.QueryRow(ctx, `
		SELECT promised_date FROM orders
		WHERE store_id=$1 AND service_type=$2
		  AND status IN ('new','processing')
		ORDER BY promised_date DESC LIMIT 1`, storeID, serviceType,
	).Scan(&slotTime)

	if err != nil || slotTime.IsZero() {
		// No existing orders — use SLA default
		slaHours := map[string]int{
			"wash_fold": 48, "wash_iron": 48, "dry_clean": 72, "express": 24,
		}
		hours := slaHours[serviceType]
		if hours == 0 {
			hours = 48
		}
		slotTime = time.Now().Add(time.Duration(hours) * time.Hour)
	} else {
		// Add 2 hours buffer after last order
		slotTime = slotTime.Add(2 * time.Hour)
	}

	return slotTime.Format(time.RFC3339), nil
}

// ─── Notification Tools ───────────────────────────────────────────────────────

func (s *Store) GetCustomerChannel(ctx context.Context, customerID, storeID string) (string, string, error) {
	// Returns channel ("whatsapp"|"telegram"|"sms") and handle (phone or chat_id)
	var channel, handle string
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(preferred_channel,'whatsapp'), 
		       COALESCE(telegram_chat_id::text, phone)
		FROM customers WHERE id=$1`, customerID,
	).Scan(&channel, &handle)
	if err != nil {
		return "sms", "", err
	}
	return channel, handle, nil
}

func (s *Store) GetStoreInfo(ctx context.Context, storeID string) (map[string]any, error) {
	var name, phone, waPhoneID, waToken, ownershipModel string
	s.db.QueryRow(ctx, `
		SELECT name, phone, 
		       COALESCE(wa_phone_number_id,''),
		       COALESCE(wa_access_token,''),
		       COALESCE(wa_ownership_model,'shared')
		FROM stores WHERE id=$1`, storeID,
	).Scan(&name, &phone, &waPhoneID, &waToken, &ownershipModel)
	return map[string]any{
		"name": name, "phone": phone,
		"wa_phone_id": waPhoneID, "wa_token": waToken,
		"ownership_model": ownershipModel,
	}, nil
}

// ─── Audit Tools ─────────────────────────────────────────────────────────────

func (s *Store) WriteAuditEvent(ctx context.Context, orgID, storeID, entityType, entityID, action string, payload map[string]any) error {
	payloadJSON, _ := json.Marshal(payload)
	_, err := s.db.Exec(ctx, `
		INSERT INTO audit_log
			(org_id, store_id, entity_type, entity_id, action, payload, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,NOW())`,
		orgID, storeID, entityType, entityID, action, payloadJSON)
	return err
}

// ─── External API interfaces ──────────────────────────────────────────────────

type RazorpayClient interface {
	CreateOrder(ctx context.Context, ref string, amount float64) (map[string]any, error)
	VerifyWebhook(payload, signature []byte, secret string) error
	CreateRefund(ctx context.Context, paymentID string, amount float64) (string, error)
}

type BillDeskClient interface {
	CreateOrder(ctx context.Context, ref string, amount float64, storeID string) (map[string]any, error)
	VerifyWebhook(payload []byte, headers map[string]string) (map[string]any, error)
}

type WhatsAppClient interface {
	SendTemplate(ctx context.Context, to, template string, params map[string]string, phoneID, token string) (string, error)
	VerifyWebhook(payload []byte, signature, secret string) error
}

type TelegramClient interface {
	SendMessage(ctx context.Context, chatID, text string, buttons [][]map[string]string) (int, error)
	AnswerCallback(ctx context.Context, callbackID string) error
}
