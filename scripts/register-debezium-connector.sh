#!/bin/bash
# Register the Debezium connector with Kafka Connect after all services are up
# Usage: ./scripts/register-debezium-connector.sh

set -euo pipefail

CONNECT_URL="${KAFKA_CONNECT_URL:-http://localhost:8083}"
CONNECTOR_FILE="./infrastructure/redpanda/debezium-connector.json"

echo "⏳ Waiting for Kafka Connect to be ready..."
until curl -sf "$CONNECT_URL/connectors" > /dev/null; do
  sleep 3
done
echo "✅ Kafka Connect ready"

# Check if connector already exists
if curl -sf "$CONNECT_URL/connectors/laundryos-postgres-connector" > /dev/null 2>&1; then
  echo "🔄 Connector exists — updating..."
  curl -X PUT "$CONNECT_URL/connectors/laundryos-postgres-connector/config" \
    -H "Content-Type: application/json" \
    -d "$(jq '.config' $CONNECTOR_FILE)"
else
  echo "➕ Registering new connector..."
  curl -X POST "$CONNECT_URL/connectors" \
    -H "Content-Type: application/json" \
    -d @$CONNECTOR_FILE
fi

echo ""
echo "✅ Connector registered. Checking status..."
sleep 3
curl -s "$CONNECT_URL/connectors/laundryos-postgres-connector/status" | jq '.connector.state'
