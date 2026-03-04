# LaundryOS v2 — Agentic Architecture

A production-grade laundry management system built around an **Orchestrator + Agents + Tools** pattern. All business workflows — order creation, payment resolution, escalation, end-of-day reconciliation — are driven by a durable orchestrator that survives crashes, retries failed steps, and resumes exactly where it left off.

```
Entry Points (REST · WhatsApp · Telegram · Cron · CDC)
                        │
              LAUNDRY ORCHESTRATOR
     receives goal → plans steps → calls agents
     → handles failures → retries → records trace
                        │
     ┌──────────┬───────┴──────┬──────────┐
  OrderAgent BillingAgent PaymentAgent NotifyAgent
     │              │              │          │
     └──────────────┴──────────────┴──────────┘
                        │
              TOOLS — INFRA
         Postgres · Redis · Redpanda
         Razorpay · BillDesk · WhatsApp · Telegram
```

---

## Prerequisites

| Tool | Version | Purpose |
|------|---------|---------|
| Docker Desktop | ≥ 4.28 | Run all services |
| Docker Compose | ≥ 2.24 | Orchestrate containers |
| Go | ≥ 1.22 | Local development |
| `make` | any | Dev shortcuts |

> Go is only required if you want to run locally without Docker. All commands below use Docker.

---

## Quick Start (5 minutes)

### 1. Clone and configure

```bash
git clone <your-repo-url> laundryos
cd laundryos

cp .env.example .env
```

Edit `.env` — the minimum required for local dev:

```dotenv
DB_PASSWORD=localdev          # already set in .env.example
REDIS_PASSWORD=localdev       # already set
RAZORPAY_KEY_SECRET=rzp_test_placeholder  # already set (non-functional)
```

All other env vars are optional for local development. Auth is disabled when `FIREBASE_PROJECT_ID` is empty.

### 2. Bootstrap secrets directory

```bash
make secrets
```

This creates `secrets/firebase-sa.json` as a placeholder. Replace it with your real Firebase service account JSON when you need auth.

### 3. Start the stack

```bash
make up
```

This starts: Postgres → runs migrations → Redis → Redpanda → creates topics → Debezium → Orchestrator → Kong.

Wait ~30 seconds for all services to become healthy, then:

```bash
make health
# {"status":"ok"}
```

### 4. Verify everything is running

```bash
make ps
```

Expected output:
```
NAME                    STATUS
laundry_postgres        Up (healthy)
laundry_redis           Up (healthy)
laundry_redpanda        Up (healthy)
laundry_debezium        Up
laundry_orchestrator    Up (healthy)
laundry_kong            Up (healthy)
```

---

## Directory Structure

```
laundryos-v2/
├── orchestrator/               ← single Go module (the whole system)
│   ├── cmd/server/main.go      ← entry point, wires everything together
│   ├── domain/types.go         ← Run, Step, AgentInput/Output, WorkflowStep
│   ├── engine/orchestrator.go  ← execution loop + crash recovery
│   ├── repository/             ← Postgres persistence for run state
│   ├── agents/                 ← OrderAgent, BillingAgent, PaymentAgent,
│   │                              NotifyAgent, CalendarAgent
│   ├── workflows/workflows.go  ← OrderFulfilment, PaymentResolution,
│   │                              EscalationFlow, EndOfDayReconciliation
│   ├── tools/store.go          ← all DB + external API calls (the "tool layer")
│   ├── adapters/               ← Razorpay, WhatsApp Cloud API, Telegram Bot API
│   └── entrypoints/            ← REST handler, CDC consumer, cron jobs
│
├── shared/                     ← shared Go module (config, db, auth, middleware)
│
├── infrastructure/
│   ├── postgres/
│   │   ├── migrations/         ← 000001–000008 SQL migrations
│   │   ├── init/               ← bootstrap SQL (roles, extensions)
│   │   └── seeds/              ← reference data (article types, etc.)
│   ├── redpanda/
│   │   └── debezium-connector.json
│   └── kong/kong.yml
│
├── Dockerfile
├── docker-compose.yml
├── Makefile
└── .env.example
```

---

## Architecture Deep Dive

### Orchestrator Engine

Every workflow execution creates an `orchestration_run` row in Postgres **before** any agent is called. Each step creates an `orchestration_step` row with status `running` **before** the agent executes.

**Crash recovery guarantee:**

```
Step 3 checkpoint written  ← crash happens here
Step 3 agent called        ← never reached
Step 3 output written

On restart:
  FindResumable() → run is 'running', step 3 is 'running'
  Execute() sees step 1,2 completed → skips them
  Resumes from step 3
```

Recovery runs every 30 seconds via cron and on startup.

### Workflow: Order Fulfilment

```
1. validate     → OrderAgent    checks customer, articles, store capacity
2. price        → BillingAgent  fetches pricing rules, calculates with loyalty
3. allocate     → CalendarAgent finds next available slot (skipped if date given)
4. create_order → OrderAgent    atomically creates order row
5. create_inv   → BillingAgent  creates invoice + line items
6. pay_intent   → PaymentAgent  creates Razorpay/cash payment intent
7. notify       → NotifyAgent   WhatsApp/Telegram confirmation (non-fatal on failure)
```

### Workflow: Payment Resolution

Triggered by Razorpay/BillDesk webhook or cash confirmation:

```
1. verify    → PaymentAgent  HMAC-SHA256 signature check + idempotency
2. reconcile → PaymentAgent  match payment to invoice, detect partial
3. update    → BillingAgent  mark invoice paid/partial
4. advance   → OrderAgent    if paid in full → status = 'processing' (skipped if partial)
5. notify    → NotifyAgent   payment receipt
```

### Workflow: Escalation

Triggered by CDC event when `promised_date` is exceeded, or by cron scan:

```
1. assess      → OrderAgent   calculates severity (low/medium/high/critical)
2. compensate  → BillingAgent credit loyalty points (skipped if low severity)
3. notify_cust → NotifyAgent  delay message with revised date
4. staff_alert → NotifyAgent  Telegram alert to store (skipped if low severity)
```

### Tool Layer

Agents never touch Postgres or HTTP directly. All infrastructure access goes through `tools.Store`. This makes agents testable (mock the store), and keeps business logic separate from I/O.

```go
// Agent calls tool
validatedItems, err := a.store.ValidateItems(ctx, items, serviceType)

// Tool talks to Postgres
func (s *Store) ValidateItems(...) ([]map[string]any, error) {
    rows, _ := s.db.Query(ctx, `SELECT name, price FROM laundry_articles ...`)
    ...
}
```

---

## Database Migrations

Migrations run automatically on `make up` via the `migrate` container.

| File | Contents |
|------|----------|
| `000001_core_schema` | organisations, stores, customers, roles |
| `000002_catalogue_schema` | laundry_articles, service types |
| `000003_orders_schema` | orders, order_items |
| `000004_billing_schema` | invoices, line_items, payment_intents, payment_transactions |
| `000005_audit_schema` | audit_log |
| `000006_pricing_rules` | pricing_rules, loyalty_config |
| `000007_orchestration` | orchestration_runs, orchestration_steps, agent_tool_calls |
| `000008_sequences` | display ID sequences for orders and invoices |

Run migrations manually:

```bash
make migrate
```

---

## API Reference

All routes are proxied through Kong on port `8000`. Direct orchestrator is on `8080`.

### Create Order

```bash
curl -X POST http://localhost:8080/v1/orders \
  -H "Content-Type: application/json" \
  -d '{
    "customer_id": "uuid",
    "service_type": "wash_fold",
    "items": [
      {"article_id": "uuid", "quantity": 3}
    ],
    "payment_provider": "razorpay",
    "loyalty_points": 50
  }'

# Response (202 Accepted)
{
  "run_id": "019123ab-...",
  "message": "order creation in progress",
  "status_url": "/v1/runs/019123ab-..."
}
```

### Poll Run Status

```bash
curl http://localhost:8080/v1/runs/019123ab-...

# Response
{
  "id": "019123ab-...",
  "workflow": "order_fulfilment",
  "status": "completed",
  "current_step": 7,
  "context": {
    "order_id": "...",
    "display_id": "ORD-20240315-1001",
    "invoice_id": "...",
    "total_amount": 531.0,
    "promised_date": "2024-03-17T10:00:00Z"
  }
}
```

### Update Order Status (staff)

```bash
curl -X PATCH http://localhost:8080/v1/orders/{id}/status \
  -H "Content-Type: application/json" \
  -d '{"status": "ready", "notes": "Ready for pickup"}'
```

### Confirm Cash Payment (staff)

```bash
curl -X POST http://localhost:8080/v1/payments/intents/{id}/confirm-cash \
  -H "Content-Type: application/json" \
  -d '{"amount": 531.0, "collected_by": "staff-user-id"}'
```

### Initiate Refund

```bash
curl -X POST http://localhost:8080/v1/payments/intents/{id}/refund \
  -H "Content-Type: application/json" \
  -d '{"amount": 531.0, "reason": "customer_request"}'
```

### Webhooks

```
POST /v1/webhooks/razorpay       Razorpay payment events
POST /v1/webhooks/billdesk       BillDesk payment events
POST /v1/webhooks/whatsapp       WhatsApp Cloud API messages
GET  /v1/webhooks/whatsapp       Meta webhook verification challenge
POST /v1/webhooks/telegram       Telegram bot updates
```

Webhooks use signature verification instead of Firebase auth — no `Authorization` header needed.

---

## Adding a New Workflow

### 1. Define the workflow steps

In `orchestrator/workflows/workflows.go`:

```go
func PickupReminder() []domain.WorkflowStep {
    return []domain.WorkflowStep{
        {
            Number: 1,
            Name:   "check_uncollected",
            Agent:  "OrderAgent",
            BuildInput: func(ctx, raw map[string]any) map[string]any {
                return map[string]any{
                    "action":   "get",
                    "order_id": raw["order_id"],
                }
            },
        },
        {
            Number: 2,
            Name:   "send_reminder",
            Agent:  "NotifyAgent",
            BuildInput: func(ctx, raw map[string]any) map[string]any {
                return map[string]any{
                    "action":   "send",
                    "template": "order.ready",
                }
            },
        },
    }
}
```

### 2. Register in main.go

```go
orch.RegisterWorkflow("pickup_reminder", workflows.PickupReminder())
```

### 3. Trigger it

```go
orch.Trigger(ctx, engine.TriggerRequest{
    Workflow:    "pickup_reminder",
    TriggerType: "cron",
    TriggerRef:  orderID,
    Input:       map[string]any{"order_id": orderID},
})
```

No new tables, no new services, no new Kafka topics.

---

## Adding a New Agent

```go
// orchestrator/agents/vendor_agent.go
package agents

type VendorAgent struct {
    store *tools.Store
    log   *zap.Logger
}

func (a *VendorAgent) Name() string { return "VendorAgent" }

func (a *VendorAgent) Execute(ctx context.Context, in domain.AgentInput) (domain.AgentOutput, error) {
    action, _ := in.Params["action"].(string)
    switch action {
    case "dispatch":
        // call store.DispatchToVendor(...)
        return ok(map[string]any{"dispatched": true}), nil
    }
    return fail("UNKNOWN_ACTION", action), nil
}
```

Register in `main.go`:
```go
orch.RegisterAgent(agents.NewVendorAgent(store, log))
```

Use in any workflow step:
```go
{Number: 3, Name: "dispatch", Agent: "VendorAgent", ...}
```

---

## Connecting Real APIs

### Firebase Authentication

1. Go to Firebase Console → Project Settings → Service Accounts
2. Click "Generate new private key" → download JSON
3. Copy to `secrets/firebase-sa.json`
4. Set `FIREBASE_PROJECT_ID` in `.env`

Auth is enforced on all routes except `/v1/webhooks/*` and `/v1/health`.

### Razorpay

1. Razorpay Dashboard → API Keys → Create Test Key
2. Set `RAZORPAY_KEY_ID`, `RAZORPAY_KEY_SECRET` in `.env`
3. For webhooks: Dashboard → Webhooks → Add URL: `https://your-domain/v1/webhooks/razorpay`
4. Copy webhook secret to `RAZORPAY_WEBHOOK_SECRET`

### WhatsApp Cloud API

1. Meta Developer Console → Create App → WhatsApp product
2. Phone Numbers → Add test number
3. Set `WHATSAPP_PHONE_NUMBER_ID`, `WHATSAPP_ACCESS_TOKEN`, `WHATSAPP_APP_SECRET`
4. Configure webhook URL: `https://your-domain/v1/webhooks/whatsapp`
5. Set `WHATSAPP_WEBHOOK_VERIFY_TOKEN` (any string — must match Meta console)

**Note:** WhatsApp requires HTTPS. For local testing, use [ngrok](https://ngrok.com):
```bash
ngrok http 8080
# Use the https URL in Meta console
```

### Telegram Bot

1. Message @BotFather → `/newbot` → copy token
2. Set `TELEGRAM_BOT_TOKEN` in `.env`
3. Set `TELEGRAM_WEBHOOK_URL=https://your-domain/v1/webhooks/telegram`
4. The orchestrator registers the webhook automatically on startup

---

## Observability

### Logs

```bash
make logs                          # orchestrator logs
docker compose logs -f postgres    # DB logs
docker compose logs -f redpanda    # streaming logs
```

Structured JSON in production, coloured console in local.

### Orchestration traces

Every run is fully queryable in Postgres:

```sql
-- See all runs for an order
SELECT r.id, r.workflow, r.status, r.current_step,
       r.created_at, r.completed_at
FROM orchestration_runs r
WHERE r.trigger_ref = 'your-order-id';

-- See full step trace for a run
SELECT s.step_number, s.step_name, s.agent,
       s.status, s.duration_ms, s.error_message
FROM orchestration_steps s
WHERE s.run_id = 'your-run-id'
ORDER BY s.step_number;

-- See every tool call an agent made
SELECT t.tool_name, t.tool_input, t.tool_output,
       t.success, t.duration_ms
FROM agent_tool_calls t
WHERE t.run_id = 'your-run-id';
```

---

## Common Issues

### `DB_PASSWORD required` on startup

```bash
# Make sure .env exists and is loaded
cp .env.example .env
# Docker Compose automatically reads .env in the same directory
make up
```

### Migrations fail with `relation already exists`

The migrate container is idempotent — re-running is safe. If it errors:

```bash
docker compose logs migrate
# Usually a syntax error in a migration file
```

### CDC events not flowing

```bash
# Check Debezium connector status
curl http://localhost:8083/connectors/laundry-postgres/status | jq .

# Re-register if needed
make register-debezium

# Check topics exist
make check-topics
```

### Orchestrator shows `firebase unavailable`

This is expected in local dev when `FIREBASE_PROJECT_ID` is not set. All routes will work without authentication. Set up Firebase only when you need real auth.

### Redis connection refused

```bash
docker compose restart redis
# Orchestrator will automatically reconnect — idempotency falls back to DB
```

---

## Running Tests

```bash
make test
```

For testing agents without infra, mock `tools.Store` — all agents depend on the store interface, not concrete types.

---

## Production Checklist

- [ ] Replace `RAZORPAY_KEY_SECRET=rzp_test_*` with live keys
- [ ] Set `ENV=production` (enables JSON logging, gin release mode)
- [ ] Replace `secrets/firebase-sa.json` with real service account
- [ ] Set `DB_SSLMODE=require` and configure SSL cert
- [ ] Configure WhatsApp message templates in Meta Business Manager
- [ ] Set a real `WHATSAPP_WEBHOOK_VERIFY_TOKEN`
- [ ] Restrict `Access-Control-Allow-Origin` in `middleware.CORS()`
- [ ] Enable Postgres WAL configuration for CDC (`wal_level=logical`)
- [ ] Scale Redpanda partition count for production volume
- [ ] Add Prometheus metrics endpoint (instrument agent durations)
