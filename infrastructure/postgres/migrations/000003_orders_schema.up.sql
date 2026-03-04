-- ─── Migration 003: Orders Schema ─────────────────────────────────────────────

-- ── Vendors ───────────────────────────────────────────────────────────────────
CREATE TABLE vendors (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id             UUID NOT NULL REFERENCES organisations(id),
    name               VARCHAR(255) NOT NULL,
    code               VARCHAR(30) UNIQUE NOT NULL,
    contact_name       VARCHAR(255),
    phone              VARCHAR(20) NOT NULL,
    email              VARCHAR(255),
    address            TEXT,
    notify_channel     notify_channel NOT NULL DEFAULT 'whatsapp',
    notify_handle      VARCHAR(255),
    standard_sla_hours SMALLINT NOT NULL DEFAULT 48,
    express_sla_hours  SMALLINT NOT NULL DEFAULT 24,
    total_orders_sent  INTEGER NOT NULL DEFAULT 0,
    avg_turnaround_hrs NUMERIC(5,2),
    on_time_rate_pct   NUMERIC(5,2),
    rating             NUMERIC(3,2),
    status             vendor_status NOT NULL DEFAULT 'active',
    notes              TEXT,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_vendors_org_id ON vendors(org_id);

-- ── Store Vendors (many-to-many) ──────────────────────────────────────────────
CREATE TABLE store_vendors (
    store_id            UUID NOT NULL REFERENCES stores(id),
    vendor_id           UUID NOT NULL REFERENCES vendors(id),
    is_preferred        BOOLEAN NOT NULL DEFAULT FALSE,
    contracted_rate_pct NUMERIC(5,2),
    PRIMARY KEY (store_id, vendor_id)
);

-- ── Orders ────────────────────────────────────────────────────────────────────
CREATE TABLE orders (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    store_id             UUID NOT NULL REFERENCES stores(id),
    org_id               UUID NOT NULL REFERENCES organisations(id),
    display_id           VARCHAR(30) UNIQUE NOT NULL,
    customer_id          UUID NOT NULL REFERENCES customers(id),
    created_by           UUID NOT NULL REFERENCES staff_members(id),
    assigned_to          UUID REFERENCES staff_members(id),
    service_type         service_type NOT NULL,
    priority             VARCHAR(20) NOT NULL DEFAULT 'normal'
                         CHECK (priority IN ('normal','express','urgent')),
    status               order_status NOT NULL DEFAULT 'new',
    order_date           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    promised_date        DATE NOT NULL,
    actual_ready_at      TIMESTAMPTZ,
    collected_at         TIMESTAMPTZ,
    subtotal             NUMERIC(10,2) NOT NULL DEFAULT 0.00,
    discount_amount      NUMERIC(10,2) NOT NULL DEFAULT 0.00,
    tax_amount           NUMERIC(10,2) NOT NULL DEFAULT 0.00,
    total_amount         NUMERIC(10,2) NOT NULL DEFAULT 0.00,
    vendor_id            UUID REFERENCES vendors(id),
    vendor_dispatched_at TIMESTAMPTZ,
    vendor_returned_at   TIMESTAMPTZ,
    ical_uid             VARCHAR(255) UNIQUE NOT NULL,
    ical_data            TEXT NOT NULL DEFAULT '',
    tag_number           VARCHAR(50),
    bag_count            SMALLINT NOT NULL DEFAULT 1,
    notes                TEXT,
    internal_notes       TEXT,
    cancelled_at         TIMESTAMPTZ,
    cancel_reason        TEXT,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_orders_store_id ON orders(store_id);
CREATE INDEX idx_orders_customer_id ON orders(customer_id);
CREATE INDEX idx_orders_status ON orders(status);
CREATE INDEX idx_orders_promised_date ON orders(promised_date);
CREATE INDEX idx_orders_store_status ON orders(store_id, status);

-- REPLICA IDENTITY FULL required for Debezium to capture before+after on UPDATE
ALTER TABLE orders REPLICA IDENTITY FULL;

-- ── Order Items ───────────────────────────────────────────────────────────────
CREATE TABLE order_items (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    order_id           UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    article_id         UUID NOT NULL REFERENCES laundry_articles(id),
    quantity           SMALLINT NOT NULL CHECK (quantity > 0),
    unit_price         NUMERIC(6,2) NOT NULL,
    discount_pct       NUMERIC(5,2) NOT NULL DEFAULT 0.00,
    subtotal           NUMERIC(8,2) GENERATED ALWAYS AS (
                           ROUND(quantity * unit_price * (1 - discount_pct / 100), 2)
                       ) STORED,
    status             VARCHAR(30) NOT NULL DEFAULT 'received'
                       CHECK (status IN ('received','processing','ready','delivered')),
    condition_in       TEXT,
    condition_out      TEXT,
    damage_noted       BOOLEAN NOT NULL DEFAULT FALSE,
    tag_label          VARCHAR(50),
    photo_before_url   TEXT,
    photo_after_url    TEXT,
    care_rule_snapshot JSONB,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_order_items_order_id ON order_items(order_id);
ALTER TABLE order_items REPLICA IDENTITY FULL;

-- ── Order Status History ──────────────────────────────────────────────────────
CREATE TABLE order_status_history (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    order_id     UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    from_status  order_status,
    to_status    order_status NOT NULL,
    changed_by   UUID REFERENCES staff_members(id),
    change_source VARCHAR(30) NOT NULL DEFAULT 'staff_ui'
                  CHECK (change_source IN ('staff_ui','customer_bot','cron','api')),
    notes        TEXT,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_status_history_order_id ON order_status_history(order_id);

-- ── Trigger: Auto-record status changes ───────────────────────────────────────
CREATE OR REPLACE FUNCTION record_status_change()
RETURNS TRIGGER AS $$
BEGIN
    IF OLD.status IS DISTINCT FROM NEW.status THEN
        INSERT INTO order_status_history (order_id, from_status, to_status, change_source)
        VALUES (NEW.id, OLD.status, NEW.status, 'api');
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_record_status_change
    AFTER UPDATE OF status ON orders
    FOR EACH ROW EXECUTE FUNCTION record_status_change();

-- ── Trigger: Update updated_at ────────────────────────────────────────────────
CREATE OR REPLACE FUNCTION update_updated_at()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_orders_updated_at
    BEFORE UPDATE ON orders
    FOR EACH ROW EXECUTE FUNCTION update_updated_at();

-- ── Vendor Dispatches ─────────────────────────────────────────────────────────
CREATE TABLE vendor_dispatches (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    vendor_id        UUID NOT NULL REFERENCES vendors(id),
    store_id         UUID NOT NULL REFERENCES stores(id),
    dispatched_by    UUID NOT NULL REFERENCES staff_members(id),
    dispatched_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expected_return  TIMESTAMPTZ NOT NULL,
    actual_return    TIMESTAMPTZ,
    item_count       SMALLINT NOT NULL,
    status           VARCHAR(20) NOT NULL DEFAULT 'dispatched'
                     CHECK (status IN ('dispatched','in_progress','returned','overdue')),
    dispatch_notes   TEXT,
    return_notes     TEXT,
    notified_at      TIMESTAMPTZ,
    notification_ref VARCHAR(255)
);

CREATE INDEX idx_dispatches_vendor_id ON vendor_dispatches(vendor_id);
CREATE INDEX idx_dispatches_store_id ON vendor_dispatches(store_id);
ALTER TABLE vendor_dispatches REPLICA IDENTITY FULL;

-- ── Vendor Dispatch Items (bridge) ────────────────────────────────────────────
CREATE TABLE vendor_dispatch_items (
    dispatch_id   UUID NOT NULL REFERENCES vendor_dispatches(id) ON DELETE CASCADE,
    order_item_id UUID NOT NULL REFERENCES order_items(id),
    vendor_cost   NUMERIC(6,2) NOT NULL DEFAULT 0.00,
    PRIMARY KEY (dispatch_id, order_item_id)
);

-- ── RLS on Orders ─────────────────────────────────────────────────────────────
ALTER TABLE orders ENABLE ROW LEVEL SECURITY;
CREATE POLICY order_store_isolation ON orders
    USING (store_id::text = current_setting('app.current_store_id', true));

-- ── CDC Publication ───────────────────────────────────────────────────────────
CREATE PUBLICATION laundryos_cdc FOR TABLE
    orders, order_items, customers, vendor_dispatches;
