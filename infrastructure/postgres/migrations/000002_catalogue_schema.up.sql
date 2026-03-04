-- ─── Migration 002: Catalogue Schema ──────────────────────────────────────────

-- ── Fabric Types ──────────────────────────────────────────────────────────────
CREATE TABLE fabric_types (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name              VARCHAR(100) UNIQUE NOT NULL,
    code              VARCHAR(20) UNIQUE NOT NULL,
    is_delicate       BOOLEAN NOT NULL DEFAULT FALSE,
    dry_clean_only    BOOLEAN NOT NULL DEFAULT FALSE,
    requires_handwash BOOLEAN NOT NULL DEFAULT FALSE,
    max_temp_celsius  SMALLINT,
    care_notes        TEXT,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ── Article Categories ────────────────────────────────────────────────────────
CREATE TABLE article_categories (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name             VARCHAR(100) UNIQUE NOT NULL,
    code             VARCHAR(20) UNIQUE NOT NULL,
    emoji            VARCHAR(10),
    default_sla_hours SMALLINT NOT NULL DEFAULT 48,
    sort_order       SMALLINT NOT NULL DEFAULT 0,
    is_active        BOOLEAN NOT NULL DEFAULT TRUE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ── Laundry Articles ──────────────────────────────────────────────────────────
CREATE TABLE laundry_articles (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id              UUID NOT NULL REFERENCES organisations(id),
    category_id         UUID NOT NULL REFERENCES article_categories(id),
    fabric_type_id      UUID REFERENCES fabric_types(id),
    name                VARCHAR(150) NOT NULL,
    internal_code       VARCHAR(30),
    price_wash_fold     NUMERIC(6,2) NOT NULL DEFAULT 0.00,
    price_wash_iron     NUMERIC(6,2) NOT NULL DEFAULT 0.00,
    price_dry_clean     NUMERIC(6,2) NOT NULL DEFAULT 0.00,
    price_express       NUMERIC(6,2) NOT NULL DEFAULT 0.00,
    sla_hours           SMALLINT NOT NULL DEFAULT 48,
    requires_specialist BOOLEAN NOT NULL DEFAULT FALSE,
    priced_by_weight    BOOLEAN NOT NULL DEFAULT FALSE,
    price_per_kg        NUMERIC(6,2),
    vendor_notes        TEXT,
    is_active           BOOLEAN NOT NULL DEFAULT TRUE,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (org_id, category_id, fabric_type_id)
);

CREATE INDEX idx_articles_org_id ON laundry_articles(org_id);
CREATE INDEX idx_articles_category ON laundry_articles(category_id);

-- ── Article Care Rules ────────────────────────────────────────────────────────
CREATE TABLE article_care_rules (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    article_id        UUID NOT NULL REFERENCES laundry_articles(id) ON DELETE CASCADE,
    service_type      service_type NOT NULL,
    wash_temperature  SMALLINT,
    spin_speed        VARCHAR(20) CHECK (spin_speed IN ('gentle','normal','none')),
    drying_method     VARCHAR(30) CHECK (drying_method IN ('air_dry','tumble_low','flat_dry','hang')),
    iron_temperature  VARCHAR(20) CHECK (iron_temperature IN ('low','medium','high','no_iron')),
    bleach_allowed    BOOLEAN NOT NULL DEFAULT FALSE,
    softener_allowed  BOOLEAN NOT NULL DEFAULT TRUE,
    starch_allowed    BOOLEAN NOT NULL DEFAULT FALSE,
    inspect_for_damage BOOLEAN NOT NULL DEFAULT FALSE,
    photograph_before  BOOLEAN NOT NULL DEFAULT FALSE,
    bag_separately    BOOLEAN NOT NULL DEFAULT FALSE,
    staff_notes       TEXT,
    vendor_notes      TEXT,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (article_id, service_type)
);

CREATE INDEX idx_care_rules_article ON article_care_rules(article_id);

-- ── Pricing Rules (discounts, promotions) ─────────────────────────────────────
CREATE TABLE pricing_rules (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id           UUID NOT NULL REFERENCES organisations(id),
    store_id         UUID REFERENCES stores(id),
    name             VARCHAR(100) NOT NULL,
    code             VARCHAR(30) UNIQUE NOT NULL,
    service_type     service_type,
    article_id       UUID REFERENCES laundry_articles(id),
    min_order_amount NUMERIC(10,2) NOT NULL DEFAULT 0.00,
    discount_type    discount_type NOT NULL,
    discount_value   NUMERIC(8,2) NOT NULL,
    max_discount_cap NUMERIC(8,2),
    valid_from       DATE NOT NULL,
    valid_until      DATE,
    usage_limit      INTEGER,
    usage_count      INTEGER NOT NULL DEFAULT 0,
    is_exclusive     BOOLEAN NOT NULL DEFAULT FALSE,
    is_active        BOOLEAN NOT NULL DEFAULT TRUE,
    priority         SMALLINT NOT NULL DEFAULT 0,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_pricing_rules_org ON pricing_rules(org_id);
