-- ─── LaundryOS Bootstrap ──────────────────────────────────────────────────────
-- Runs once on first container start (docker-entrypoint-initdb.d)

-- Enable UUID generation
CREATE EXTENSION IF NOT EXISTS "pgcrypto";
CREATE EXTENSION IF NOT EXISTS "uuid-ossp";

-- ── Debezium CDC role ─────────────────────────────────────────────────────────
CREATE ROLE debezium_cdc LOGIN REPLICATION PASSWORD 'debezium_secret';

-- Grant read on all current and future tables
GRANT SELECT ON ALL TABLES IN SCHEMA public TO debezium_cdc;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO debezium_cdc;

-- ── Heartbeat table for Debezium monitoring ───────────────────────────────────
CREATE TABLE IF NOT EXISTS debezium_heartbeat (
    id         SERIAL PRIMARY KEY,
    heartbeat  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ── Custom ENUM types ─────────────────────────────────────────────────────────
CREATE TYPE service_type AS ENUM (
    'wash_fold', 'wash_iron', 'dry_clean', 'express'
);

CREATE TYPE order_status AS ENUM (
    'new', 'processing', 'ready', 'overdue', 'stalled', 'delivered', 'cancelled'
);

CREATE TYPE invoice_status AS ENUM (
    'draft', 'issued', 'partial', 'paid', 'void', 'refunded'
);

CREATE TYPE payment_provider AS ENUM (
    'cash', 'razorpay', 'billdesk', 'upi_manual', 'card_manual', 'loyalty_points'
);

CREATE TYPE payment_intent_status AS ENUM (
    'created', 'processing', 'succeeded', 'failed', 'cancelled', 'expired'
);

CREATE TYPE txn_type AS ENUM (
    'charge', 'refund', 'chargeback', 'chargeback_reversal'
);

CREATE TYPE notify_channel AS ENUM (
    'telegram', 'whatsapp', 'sms', 'none'
);

CREATE TYPE vendor_status AS ENUM (
    'active', 'suspended', 'inactive'
);

CREATE TYPE audit_severity AS ENUM (
    'debug', 'info', 'warning', 'critical'
);

CREATE TYPE discount_type AS ENUM (
    'percentage', 'fixed_amount', 'free_item'
);

CREATE TYPE wa_ownership_model AS ENUM (
    'shared', 'store_owned', 'bsp'
);
