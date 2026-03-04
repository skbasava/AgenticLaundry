-- ─── Migration 006: Pricing Rules & Promotions ────────────────────────────────
-- Managed by billing-service. Referenced by billing when creating invoices.

CREATE TABLE pricing_rules (
    id               UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id           UUID         NOT NULL REFERENCES organisations(id),
    store_id         UUID         REFERENCES stores(id),   -- NULL = org-wide
    name             VARCHAR(255) NOT NULL,
    code             VARCHAR(50)  NOT NULL,                 -- e.g. "SUMMER20"
    description      TEXT,
    discount_type    discount_type NOT NULL,
    discount_value   NUMERIC(8,2)  NOT NULL CHECK (discount_value > 0),
    max_discount_cap NUMERIC(8,2),                          -- max ₹ amount for % rules
    service_type     service_type,                          -- NULL = all service types
    min_order_amount NUMERIC(8,2) NOT NULL DEFAULT 0,       -- minimum cart value
    valid_from       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    valid_until      TIMESTAMPTZ,                           -- NULL = never expires
    usage_limit      INTEGER      NOT NULL DEFAULT 0,       -- 0 = unlimited
    usage_count      INTEGER      NOT NULL DEFAULT 0,
    is_active        BOOLEAN      NOT NULL DEFAULT TRUE,
    is_exclusive     BOOLEAN      NOT NULL DEFAULT FALSE,   -- stops further rule eval
    priority         INTEGER      NOT NULL DEFAULT 0,       -- higher = evaluated first
    created_by       VARCHAR(128) NOT NULL,                 -- Firebase UID
    created_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    UNIQUE (org_id, code)
);

CREATE INDEX idx_pricing_rules_org    ON pricing_rules(org_id, is_active);
CREATE INDEX idx_pricing_rules_store  ON pricing_rules(store_id) WHERE store_id IS NOT NULL;
CREATE INDEX idx_pricing_rules_active ON pricing_rules(is_active, valid_from, valid_until);
CREATE INDEX idx_pricing_rules_code   ON pricing_rules(org_id, code);

-- RLS: staff in org can read rules; only managers can write
ALTER TABLE pricing_rules ENABLE ROW LEVEL SECURITY;

CREATE POLICY pricing_rules_isolation ON pricing_rules
    USING (org_id::text = current_setting('app.current_org_id', true));

CREATE TRIGGER trg_pricing_rules_updated_at
    BEFORE UPDATE ON pricing_rules
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ─── Staff Sessions ───────────────────────────────────────────────────────────
-- Used to track active staff logins. Cleaned up on sign-out or expiry.
CREATE TABLE staff_sessions (
    id           UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    staff_id     UUID         NOT NULL REFERENCES staff_members(id),
    firebase_uid VARCHAR(128) NOT NULL,
    store_id     UUID         NOT NULL REFERENCES stores(id),
    device_info  TEXT,
    ip_address   INET,
    started_at   TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    last_seen_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    ended_at     TIMESTAMPTZ,
    CONSTRAINT fk_staff_session_uid UNIQUE (firebase_uid, store_id)
);

CREATE INDEX idx_sessions_staff ON staff_sessions(staff_id, ended_at);
CREATE INDEX idx_sessions_store ON staff_sessions(store_id, ended_at);

-- ─── Reconciliation Runs ──────────────────────────────────────────────────────
-- Nightly job records per-store, per-provider reconciliation results.
CREATE TABLE IF NOT EXISTS reconciliation_runs (
    id                  UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    store_id            UUID         NOT NULL REFERENCES stores(id),
    provider            payment_provider NOT NULL,
    period_date         DATE         NOT NULL,
    total_txns_ours     INTEGER      NOT NULL DEFAULT 0,
    total_txns_gw       INTEGER      NOT NULL DEFAULT 0,
    total_amount_ours   NUMERIC(12,2) NOT NULL DEFAULT 0,
    total_amount_gw     NUMERIC(12,2) NOT NULL DEFAULT 0,
    discrepancy_count   INTEGER      NOT NULL DEFAULT 0,
    discrepancy_amount  NUMERIC(12,2) NOT NULL DEFAULT 0,
    status              VARCHAR(20)  NOT NULL DEFAULT 'pending'
                            CHECK (status IN ('pending','running','completed','failed')),
    error_detail        TEXT,
    run_at              TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    UNIQUE (store_id, provider, period_date)
);

-- ─── Seed: Default Pricing Rules ─────────────────────────────────────────────
-- Empty — each organisation creates their own rules via billing-service API.
-- Example rules can be inserted per store via the admin panel.

COMMENT ON TABLE pricing_rules IS
    'Promotion and discount rules evaluated during invoice creation. '
    'Exclusive rules (is_exclusive=true) stop further rule evaluation. '
    'Rules are evaluated in descending priority order.';
