#!/bin/bash
# Creates all required Redpanda topics with correct partition count and retention
# Usage: ./scripts/create-redpanda-topics.sh

set -euo pipefail

REDPANDA="${REDPANDA_BROKER:-localhost:19092}"

create_topic() {
  local name=$1 partitions=$2 retention_ms=$3
  echo "Creating topic: $name (partitions=$partitions, retention=${retention_ms}ms)"
  rpk topic create "$name" \
    --brokers "$REDPANDA" \
    --partitions "$partitions" \
    --replicas 1 \
    --config "retention.ms=$retention_ms" \
    --config "cleanup.policy=delete" \
    2>/dev/null && echo "  ✅ created" || echo "  ⚠️  already exists"
}

# CDC topics (7-day retention)
WEEK_MS=$((7 * 24 * 60 * 60 * 1000))
MONTH_MS=$((30 * 24 * 60 * 60 * 1000))
FOREVER=-1

create_topic "laundry.public.orders"               6  $WEEK_MS
create_topic "laundry.public.order_items"          6  $WEEK_MS
create_topic "laundry.public.order_status_history" 3  $WEEK_MS
create_topic "laundry.public.invoices"             3  $MONTH_MS
create_topic "laundry.public.payment_transactions" 3  $MONTH_MS
create_topic "laundry.public.customers"            3  $WEEK_MS
create_topic "laundry.public.vendor_dispatches"    2  $WEEK_MS
create_topic "laundry.schema-changes"              1  $FOREVER

# DLQ topics (30-day retention)
create_topic "laundry.dlq.calendar"               2  $MONTH_MS
create_topic "laundry.dlq.bot"                    2  $MONTH_MS
create_topic "laundry.dlq.audit"                  2  $MONTH_MS
create_topic "laundry.dlq.debezium"               1  $MONTH_MS

# Kafka Connect internal topics
create_topic "laundry.connect.configs"  1 $FOREVER
create_topic "laundry.connect.offsets"  1 $FOREVER
create_topic "laundry.connect.status"   1 $FOREVER

echo ""
echo "✅ All topics created"
rpk topic list --brokers "$REDPANDA"
