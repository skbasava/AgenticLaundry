-- ─── Migration 005: Audit Log Schema ──────────────────────────────────────────

-- ── Audit Logs (partitioned by month) ────────────────────────────────────────
CREATE TABLE audit_logs (
    id            UUID NOT NULL DEFAULT gen_random_uuid(),
    trace_id      UUID NOT NULL,
    actor_uid     VARCHAR(128),
    actor_role    VARCHAR(20),
    actor_store_id UUID,
    actor_org_id  UUID,
    auth_method   VARCHAR(20),
    action        VARCHAR(100) NOT NULL,
    resource_type VARCHAR(50),
    resource_id   UUID,
    old_value     JSONB,
    new_value     JSONB,
    diff          JSONB,
    ip_address    INET,
    user_agent    TEXT,
    endpoint      VARCHAR(255),
    status_code   SMALLINT,
    duration_ms   INTEGER,
    severity      audit_severity NOT NULL DEFAULT 'info',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
) PARTITION BY RANGE (created_at);

-- Create initial partitions
CREATE TABLE audit_logs_2026_01 PARTITION OF audit_logs
    FOR VALUES FROM ('2026-01-01') TO ('2026-02-01');

CREATE TABLE audit_logs_2026_02 PARTITION OF audit_logs
    FOR VALUES FROM ('2026-02-01') TO ('2026-03-01');

CREATE TABLE audit_logs_2026_03 PARTITION OF audit_logs
    FOR VALUES FROM ('2026-03-01') TO ('2026-04-01');

CREATE TABLE audit_logs_2026_04 PARTITION OF audit_logs
    FOR VALUES FROM ('2026-04-01') TO ('2026-05-01');

CREATE TABLE audit_logs_2026_05 PARTITION OF audit_logs
    FOR VALUES FROM ('2026-05-01') TO ('2026-06-01');

CREATE TABLE audit_logs_2026_06 PARTITION OF audit_logs
    FOR VALUES FROM ('2026-06-01') TO ('2026-07-01');

CREATE INDEX idx_audit_logs_actor_uid ON audit_logs(actor_uid);
CREATE INDEX idx_audit_logs_resource ON audit_logs(resource_type, resource_id);
CREATE INDEX idx_audit_logs_action ON audit_logs(action);
CREATE INDEX idx_audit_logs_created_at ON audit_logs(created_at);

-- ── Immutability enforcement ──────────────────────────────────────────────────
CREATE OR REPLACE FUNCTION deny_audit_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'Audit logs are immutable. UPDATE and DELETE are forbidden.';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_deny_audit_update
    BEFORE UPDATE ON audit_logs
    FOR EACH ROW EXECUTE FUNCTION deny_audit_mutation();

CREATE TRIGGER trg_deny_audit_delete
    BEFORE DELETE ON audit_logs
    FOR EACH ROW EXECUTE FUNCTION deny_audit_mutation();

-- ── Auth Events ───────────────────────────────────────────────────────────────
CREATE TABLE auth_events (
    id             UUID NOT NULL DEFAULT gen_random_uuid(),
    actor_uid      VARCHAR(128),
    event_type     VARCHAR(50) NOT NULL,
    ip_address     INET,
    user_agent     TEXT,
    success        BOOLEAN NOT NULL,
    failure_reason VARCHAR(100),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
) PARTITION BY RANGE (created_at);

CREATE TABLE auth_events_2026_01 PARTITION OF auth_events
    FOR VALUES FROM ('2026-01-01') TO ('2026-02-01');
CREATE TABLE auth_events_2026_02 PARTITION OF auth_events
    FOR VALUES FROM ('2026-02-01') TO ('2026-03-01');
CREATE TABLE auth_events_2026_03 PARTITION OF auth_events
    FOR VALUES FROM ('2026-03-01') TO ('2026-04-01');
CREATE TABLE auth_events_2026_04 PARTITION OF auth_events
    FOR VALUES FROM ('2026-04-01') TO ('2026-05-01');
CREATE TABLE auth_events_2026_05 PARTITION OF auth_events
    FOR VALUES FROM ('2026-05-01') TO ('2026-06-01');
CREATE TABLE auth_events_2026_06 PARTITION OF auth_events
    FOR VALUES FROM ('2026-06-01') TO ('2026-07-01');

-- ── API Tokens (for M2M / bot services) ──────────────────────────────────────
CREATE TABLE api_tokens (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name        VARCHAR(100) NOT NULL,
    token_hash  VARCHAR(64) UNIQUE NOT NULL,
    token_prefix VARCHAR(12) NOT NULL,
    org_id      UUID REFERENCES organisations(id),
    store_id    UUID REFERENCES stores(id),
    role        VARCHAR(20) NOT NULL DEFAULT 'bot',
    permissions TEXT[] NOT NULL DEFAULT '{}',
    last_used_at TIMESTAMPTZ,
    expires_at  TIMESTAMPTZ,
    revoked_at  TIMESTAMPTZ,
    created_by  UUID REFERENCES staff_members(id),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_api_tokens_hash ON api_tokens(token_hash);
