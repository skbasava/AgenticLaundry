-- ─── Orchestration State ──────────────────────────────────────────────────────
-- Durable state store for the Laundry Orchestrator.
-- Enables crash recovery: if the process dies mid-workflow, it resumes
-- from the last completed step — not from the beginning.

CREATE TYPE orchestration_status AS ENUM (
    'pending',      -- created, not yet started
    'running',      -- actively executing
    'suspended',    -- waiting for external event (e.g. payment webhook)
    'completed',    -- all steps finished successfully
    'failed',       -- terminal failure, no more retries
    'compensating', -- rolling back completed steps
    'compensated'   -- rollback complete
);

CREATE TYPE step_status AS ENUM (
    'pending',
    'running',
    'completed',
    'failed',
    'skipped',      -- conditional step that was not applicable
    'compensated'   -- rolled back
);

-- ── orchestration_runs ────────────────────────────────────────────────────────
-- One row per workflow execution. The orchestrator checks this table on startup
-- to resume any 'running' or 'suspended' runs that were interrupted.

CREATE TABLE orchestration_runs (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id          UUID NOT NULL,
    store_id        UUID NOT NULL,

    -- What workflow is running and why it was triggered
    workflow        TEXT NOT NULL,          -- 'order_fulfilment' | 'payment_resolution' | 'escalation'
    trigger_type    TEXT NOT NULL,          -- 'api' | 'event' | 'cron' | 'webhook'
    trigger_ref     TEXT,                   -- order_id, payment_id, etc. for correlation

    -- Current state
    status          orchestration_status NOT NULL DEFAULT 'pending',
    current_step    INT NOT NULL DEFAULT 0,

    -- Full input that started this run (needed for resume/retry)
    input           JSONB NOT NULL DEFAULT '{}',

    -- Accumulated output from completed steps (agents write here)
    context         JSONB NOT NULL DEFAULT '{}',

    -- Error details on failure
    error_code      TEXT,
    error_message   TEXT,
    error_step      INT,

    -- Retry tracking
    attempt         INT NOT NULL DEFAULT 1,
    max_attempts    INT NOT NULL DEFAULT 3,
    next_retry_at   TIMESTAMPTZ,

    -- Timing
    started_at      TIMESTAMPTZ,
    completed_at    TIMESTAMPTZ,
    suspended_until TIMESTAMPTZ,    -- for timed waits (e.g. retry in 10 min)
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ── orchestration_steps ───────────────────────────────────────────────────────
-- One row per step per run. This is the checkpoint log.
-- On resume, the orchestrator reads completed steps and skips them.

CREATE TABLE orchestration_steps (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id          UUID NOT NULL REFERENCES orchestration_runs(id) ON DELETE CASCADE,

    -- Step identity
    step_number     INT NOT NULL,
    step_name       TEXT NOT NULL,          -- 'validation', 'pricing', 'persist', 'notify'
    agent           TEXT NOT NULL,          -- 'OrderAgent' | 'BillingAgent' | 'PaymentAgent'

    -- Execution
    status          step_status NOT NULL DEFAULT 'pending',
    input           JSONB NOT NULL DEFAULT '{}',    -- what was passed to the agent
    output          JSONB,                           -- what the agent returned
    tool_calls      JSONB,                           -- list of tool calls made by agent

    -- Timing and error
    started_at      TIMESTAMPTZ,
    completed_at    TIMESTAMPTZ,
    duration_ms     INT,
    error_message   TEXT,
    attempt         INT NOT NULL DEFAULT 1,

    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    UNIQUE(run_id, step_number, attempt)
);

-- ── agent_tool_calls ─────────────────────────────────────────────────────────
-- Granular log of every tool invocation by every agent.
-- Critical for debugging: "which DB query did BillingAgent run?"

CREATE TABLE agent_tool_calls (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    step_id         UUID NOT NULL REFERENCES orchestration_steps(id) ON DELETE CASCADE,
    run_id          UUID NOT NULL,  -- denormalised for fast queries

    tool_name       TEXT NOT NULL,          -- 'get_order' | 'create_invoice' | 'razorpay_create_order'
    tool_input      JSONB NOT NULL DEFAULT '{}',
    tool_output     JSONB,
    success         BOOLEAN NOT NULL DEFAULT FALSE,
    error_message   TEXT,

    called_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    duration_ms     INT
);

-- ── Indexes ──────────────────────────────────────────────────────────────────

-- Orchestrator startup: find interrupted runs to resume
CREATE INDEX idx_orch_runs_resume
    ON orchestration_runs(status, next_retry_at)
    WHERE status IN ('running', 'suspended', 'pending');

-- Correlation: find run by the entity that triggered it
CREATE INDEX idx_orch_runs_trigger
    ON orchestration_runs(trigger_ref, workflow);

-- Tenant-scoped queries
CREATE INDEX idx_orch_runs_store
    ON orchestration_runs(store_id, status, created_at DESC);

-- Step lookup by run (for resume logic)
CREATE INDEX idx_orch_steps_run
    ON orchestration_steps(run_id, step_number);

-- Tool call lookup by run (for debugging)
CREATE INDEX idx_tool_calls_run
    ON agent_tool_calls(run_id, called_at DESC);

-- ── Updated_at trigger ───────────────────────────────────────────────────────
CREATE TRIGGER trg_orchestration_runs_updated_at
    BEFORE UPDATE ON orchestration_runs
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
