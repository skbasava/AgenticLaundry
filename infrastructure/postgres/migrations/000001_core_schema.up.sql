-- ─── Migration 001: Core Schema ───────────────────────────────────────────────

-- ── Organisations ─────────────────────────────────────────────────────────────
CREATE TABLE organisations (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name        VARCHAR(255) NOT NULL,
    slug        VARCHAR(100) UNIQUE NOT NULL,
    plan        VARCHAR(20) NOT NULL DEFAULT 'starter' CHECK (plan IN ('starter','pro','enterprise')),
    owner_uid   VARCHAR(128) NOT NULL,
    is_active   BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ── Stores ────────────────────────────────────────────────────────────────────
CREATE TABLE stores (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id                UUID NOT NULL REFERENCES organisations(id),
    name                  VARCHAR(255) NOT NULL,
    code                  VARCHAR(20) UNIQUE NOT NULL,
    address               TEXT,
    phone                 VARCHAR(20),
    timezone              VARCHAR(50) NOT NULL DEFAULT 'Asia/Kolkata',
    google_cal_id         VARCHAR(255),
    whatsapp_number       VARCHAR(20),
    whatsapp_account_id   VARCHAR(255),
    whatsapp_token_enc    TEXT,
    wa_ownership_model    wa_ownership_model NOT NULL DEFAULT 'shared',
    is_active             BOOLEAN NOT NULL DEFAULT TRUE,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_stores_org_id ON stores(org_id);

-- ── Staff Members ─────────────────────────────────────────────────────────────
CREATE TABLE staff_members (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    store_id     UUID NOT NULL REFERENCES stores(id),
    org_id       UUID NOT NULL REFERENCES organisations(id),
    firebase_uid VARCHAR(128) UNIQUE NOT NULL,
    name         VARCHAR(255) NOT NULL,
    email        VARCHAR(255),
    role         VARCHAR(20) NOT NULL DEFAULT 'staff'
                 CHECK (role IN ('staff','manager','admin','bot')),
    is_active    BOOLEAN NOT NULL DEFAULT TRUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_staff_store_id ON staff_members(store_id);
CREATE INDEX idx_staff_firebase_uid ON staff_members(firebase_uid);

-- ── Customers ─────────────────────────────────────────────────────────────────
CREATE TABLE customers (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id               UUID NOT NULL REFERENCES organisations(id),
    firebase_uid         VARCHAR(128) UNIQUE,
    name                 VARCHAR(255) NOT NULL,
    phone                VARCHAR(20) NOT NULL,
    email                VARCHAR(255),
    preferred_name       VARCHAR(100),
    notify_channel       notify_channel NOT NULL DEFAULT 'none',
    notify_handle        VARCHAR(255),
    notify_verified      BOOLEAN NOT NULL DEFAULT FALSE,
    notify_opted_out     BOOLEAN NOT NULL DEFAULT FALSE,
    total_orders         INTEGER NOT NULL DEFAULT 0,
    total_spend          NUMERIC(10,2) NOT NULL DEFAULT 0.00,
    loyalty_points       INTEGER NOT NULL DEFAULT 0,
    special_instructions TEXT,
    is_active            BOOLEAN NOT NULL DEFAULT TRUE,
    deleted_at           TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (org_id, phone)
);

CREATE INDEX idx_customers_org_id ON customers(org_id);
CREATE INDEX idx_customers_phone ON customers(phone);
CREATE INDEX idx_customers_firebase_uid ON customers(firebase_uid);

-- ── Customer Link Tokens ──────────────────────────────────────────────────────
CREATE TABLE customer_link_tokens (
    token       UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id UUID NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    channel     notify_channel NOT NULL,
    expires_at  TIMESTAMPTZ NOT NULL DEFAULT NOW() + INTERVAL '15 minutes',
    used_at     TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_link_tokens_customer ON customer_link_tokens(customer_id);

-- ── Row-Level Security ────────────────────────────────────────────────────────
ALTER TABLE stores      ENABLE ROW LEVEL SECURITY;
ALTER TABLE customers   ENABLE ROW LEVEL SECURITY;
ALTER TABLE staff_members ENABLE ROW LEVEL SECURITY;

CREATE POLICY store_isolation ON stores
    USING (org_id::text = current_setting('app.current_org_id', true));

CREATE POLICY customer_isolation ON customers
    USING (org_id::text = current_setting('app.current_org_id', true));

CREATE POLICY staff_isolation ON staff_members
    USING (org_id::text = current_setting('app.current_org_id', true));
