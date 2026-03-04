-- ─── Migration 004: Billing & Payments Schema ──────────────────────────────────

-- ── Invoices ──────────────────────────────────────────────────────────────────
CREATE TABLE invoices (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    order_id               UUID UNIQUE NOT NULL REFERENCES orders(id),
    store_id               UUID NOT NULL REFERENCES stores(id),
    org_id                 UUID NOT NULL REFERENCES organisations(id),
    customer_id            UUID NOT NULL REFERENCES customers(id),
    invoice_number         VARCHAR(30) UNIQUE NOT NULL,
    status                 invoice_status NOT NULL DEFAULT 'draft',
    subtotal               NUMERIC(10,2) NOT NULL DEFAULT 0.00,
    discount_amount        NUMERIC(10,2) NOT NULL DEFAULT 0.00,
    taxable_amount         NUMERIC(10,2) NOT NULL DEFAULT 0.00,
    tax_rate               NUMERIC(5,2) NOT NULL DEFAULT 18.00,
    tax_amount             NUMERIC(10,2) NOT NULL DEFAULT 0.00,
    total_amount           NUMERIC(10,2) NOT NULL DEFAULT 0.00,
    amount_paid            NUMERIC(10,2) NOT NULL DEFAULT 0.00,
    amount_due             NUMERIC(10,2) GENERATED ALWAYS AS (total_amount - amount_paid) STORED,
    loyalty_points_earned  INTEGER NOT NULL DEFAULT 0,
    loyalty_points_redeemed INTEGER NOT NULL DEFAULT 0,
    loyalty_discount       NUMERIC(8,2) NOT NULL DEFAULT 0.00,
    pdf_url                TEXT,
    issued_at              TIMESTAMPTZ,
    paid_at                TIMESTAMPTZ,
    due_date               DATE,
    notes                  TEXT,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_invoices_order_id ON invoices(order_id);
CREATE INDEX idx_invoices_customer_id ON invoices(customer_id);
CREATE INDEX idx_invoices_store_id ON invoices(store_id);
CREATE INDEX idx_invoices_status ON invoices(status);
ALTER TABLE invoices REPLICA IDENTITY FULL;

-- ── Invoice Line Items ────────────────────────────────────────────────────────
CREATE TABLE invoice_line_items (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id    UUID NOT NULL REFERENCES invoices(id) ON DELETE CASCADE,
    order_item_id UUID REFERENCES order_items(id),
    description   VARCHAR(255) NOT NULL,
    service_type  service_type,
    quantity      SMALLINT NOT NULL,
    unit_price    NUMERIC(6,2) NOT NULL,
    discount_pct  NUMERIC(5,2) NOT NULL DEFAULT 0.00,
    discount_amount NUMERIC(8,2) NOT NULL DEFAULT 0.00,
    line_total    NUMERIC(8,2) NOT NULL,
    tax_rate      NUMERIC(5,2) NOT NULL DEFAULT 18.00,
    tax_amount    NUMERIC(8,2) NOT NULL DEFAULT 0.00
);

CREATE INDEX idx_line_items_invoice_id ON invoice_line_items(invoice_id);

-- ── Applied Discounts ─────────────────────────────────────────────────────────
CREATE TABLE applied_discounts (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id      UUID NOT NULL REFERENCES invoices(id) ON DELETE CASCADE,
    rule_id         UUID REFERENCES pricing_rules(id),
    rule_code       VARCHAR(30) NOT NULL,
    description     VARCHAR(255) NOT NULL,
    discount_amount NUMERIC(8,2) NOT NULL
);

-- ── Payment Intents ───────────────────────────────────────────────────────────
CREATE TABLE payment_intents (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id       UUID NOT NULL REFERENCES invoices(id),
    order_id         UUID NOT NULL REFERENCES orders(id),
    store_id         UUID NOT NULL REFERENCES stores(id),
    provider         payment_provider NOT NULL,
    amount           NUMERIC(10,2) NOT NULL,
    currency         CHAR(3) NOT NULL DEFAULT 'INR',
    status           payment_intent_status NOT NULL DEFAULT 'created',
    gateway_order_id VARCHAR(100),
    gateway_ref      VARCHAR(100),
    gateway_status   VARCHAR(50),
    gateway_response JSONB,
    upi_vpa          VARCHAR(100),
    upi_txn_id       VARCHAR(100),
    checkout_url     TEXT,
    idempotency_key  VARCHAR(100) UNIQUE NOT NULL,
    expires_at       TIMESTAMPTZ,
    initiated_by     UUID REFERENCES staff_members(id),
    completed_at     TIMESTAMPTZ,
    failed_reason    TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_intents_invoice_id ON payment_intents(invoice_id);
CREATE INDEX idx_intents_order_id ON payment_intents(order_id);
CREATE INDEX idx_intents_status ON payment_intents(status);

-- ── Payment Transactions ──────────────────────────────────────────────────────
CREATE TABLE payment_transactions (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    intent_id        UUID NOT NULL REFERENCES payment_intents(id),
    invoice_id       UUID NOT NULL REFERENCES invoices(id),
    order_id         UUID NOT NULL REFERENCES orders(id),
    store_id         UUID NOT NULL REFERENCES stores(id),
    txn_type         txn_type NOT NULL DEFAULT 'charge',
    provider         payment_provider NOT NULL,
    amount           NUMERIC(10,2) NOT NULL CHECK (amount > 0),
    currency         CHAR(3) NOT NULL DEFAULT 'INR',
    gateway_txn_id   VARCHAR(150) UNIQUE,
    gateway_method   VARCHAR(50),
    gateway_fee      NUMERIC(8,2),
    gateway_response JSONB,
    card_last4       CHAR(4),
    card_network     VARCHAR(20),
    upi_vpa          VARCHAR(100),
    upi_txn_id       VARCHAR(100),
    refunds_txn_id   UUID REFERENCES payment_transactions(id),
    processed_by     UUID REFERENCES staff_members(id),
    processed_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    notes            TEXT
);

CREATE INDEX idx_txns_invoice_id ON payment_transactions(invoice_id);
CREATE INDEX idx_txns_order_id ON payment_transactions(order_id);
CREATE INDEX idx_txns_store_id ON payment_transactions(store_id);
CREATE INDEX idx_txns_processed_at ON payment_transactions(processed_at);
ALTER TABLE payment_transactions REPLICA IDENTITY FULL;

-- ── Trigger: sync invoice.amount_paid on new transaction ─────────────────────
CREATE OR REPLACE FUNCTION sync_invoice_payment()
RETURNS TRIGGER AS $$
DECLARE
    v_total_charged  NUMERIC(10,2);
    v_total_refunded NUMERIC(10,2);
    v_net_paid       NUMERIC(10,2);
    v_invoice        invoices%ROWTYPE;
BEGIN
    SELECT COALESCE(SUM(amount), 0)
    INTO v_total_charged
    FROM payment_transactions
    WHERE invoice_id = NEW.invoice_id AND txn_type = 'charge';

    SELECT COALESCE(SUM(amount), 0)
    INTO v_total_refunded
    FROM payment_transactions
    WHERE invoice_id = NEW.invoice_id AND txn_type = 'refund';

    v_net_paid := v_total_charged - v_total_refunded;

    SELECT * INTO v_invoice FROM invoices WHERE id = NEW.invoice_id;

    UPDATE invoices
    SET amount_paid = v_net_paid,
        status = CASE
            WHEN v_net_paid >= total_amount THEN 'paid'::invoice_status
            WHEN v_net_paid > 0            THEN 'partial'::invoice_status
            ELSE status
        END,
        paid_at = CASE
            WHEN v_net_paid >= total_amount AND paid_at IS NULL THEN NOW()
            ELSE paid_at
        END,
        updated_at = NOW()
    WHERE id = NEW.invoice_id;

    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_sync_invoice_payment
    AFTER INSERT ON payment_transactions
    FOR EACH ROW EXECUTE FUNCTION sync_invoice_payment();

-- ── Reconciliation Runs ───────────────────────────────────────────────────────
CREATE TABLE reconciliation_runs (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    store_id          UUID NOT NULL REFERENCES stores(id),
    provider          payment_provider NOT NULL,
    period_date       DATE NOT NULL,
    total_txns_ours   INTEGER NOT NULL DEFAULT 0,
    total_txns_gw     INTEGER NOT NULL DEFAULT 0,
    total_amount_ours NUMERIC(12,2) NOT NULL DEFAULT 0.00,
    total_amount_gw   NUMERIC(12,2) NOT NULL DEFAULT 0.00,
    discrepancy_count INTEGER NOT NULL DEFAULT 0,
    discrepancy_amount NUMERIC(12,2) NOT NULL DEFAULT 0.00,
    status            VARCHAR(20) NOT NULL DEFAULT 'pending'
                      CHECK (status IN ('pending','running','completed','failed')),
    run_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (store_id, provider, period_date)
);

-- ── RLS on financial tables ───────────────────────────────────────────────────
ALTER TABLE invoices ENABLE ROW LEVEL SECURITY;
CREATE POLICY invoice_store_isolation ON invoices
    USING (store_id::text = current_setting('app.current_store_id', true));

ALTER TABLE payment_transactions ENABLE ROW LEVEL SECURITY;
CREATE POLICY txn_store_isolation ON payment_transactions
    USING (store_id::text = current_setting('app.current_store_id', true));

-- Add invoices and payment_transactions to CDC publication
ALTER PUBLICATION laundryos_cdc ADD TABLE invoices, payment_transactions;
