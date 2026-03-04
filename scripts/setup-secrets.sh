#!/bin/bash
# setup-secrets.sh — creates ./secrets/ files required by docker-compose
# Safe to re-run. Pass --reset to overwrite existing files.
#
# Usage:
#   ./scripts/setup-secrets.sh          # create missing files
#   ./scripts/setup-secrets.sh --reset  # wipe and recreate everything

set -euo pipefail

RESET=false
[[ "${1:-}" == "--reset" ]] && RESET=true

mkdir -p secrets
chmod 700 secrets

write_secret() {
  local file="$1"
  local value="$2"

  if [[ "$RESET" == "true" ]] || [[ ! -f "$file" ]]; then
    printf '%s' "$value" > "$file"
    chmod 600 "$file"
    echo "  ✅ wrote  $file"
  else
    existing=$(cat "$file" 2>/dev/null || true)
    if [[ -z "$existing" ]]; then
      printf '%s' "$value" > "$file"
      echo "  ✅ fixed  $file (was empty)"
    else
      echo "  ⏭️  skip   $file (exists)"
    fi
  fi
}

echo ""
echo "━━━ LaundryOS Secrets Setup ━━━━━━━━━━━━━━━━━━━━"

write_secret "secrets/db_password.txt" "${DB_PASSWORD:-laundry_dev_password}"

if [[ "$RESET" == "true" ]] || [[ ! -f "secrets/firebase-sa.json" ]]; then
  cat > secrets/firebase-sa.json << 'JSON'
{
  "type": "service_account",
  "project_id": "REPLACE_WITH_YOUR_PROJECT_ID",
  "private_key_id": "replace",
  "private_key": "replace",
  "client_email": "replace@replace.iam.gserviceaccount.com",
  "client_id": "replace",
  "auth_uri": "https://accounts.google.com/o/oauth2/auth",
  "token_uri": "https://oauth2.googleapis.com/token"
}
JSON
  chmod 600 secrets/firebase-sa.json
  echo "  ⚠️  wrote  secrets/firebase-sa.json — REPLACE with real key"
else
  echo "  ⏭️  skip   secrets/firebase-sa.json"
fi

write_secret "secrets/razorpay_secret.txt" "${RAZORPAY_KEY_SECRET:-test_secret_replace_me}"
write_secret "secrets/telegram_token.txt"  "${TELEGRAM_BOT_TOKEN:-placeholder}"
write_secret "secrets/whatsapp_token.txt"  "${WHATSAPP_ACCESS_TOKEN:-placeholder}"

if [[ "$RESET" == "true" ]] || [[ ! -f "secrets/gcal-sa.json" ]]; then
  printf '{"type":"service_account","project_id":"replace"}' > secrets/gcal-sa.json
  chmod 600 secrets/gcal-sa.json
  echo "  ✅ wrote  secrets/gcal-sa.json"
else
  echo "  ⏭️  skip   secrets/gcal-sa.json"
fi

echo ""
echo "━━━ Done ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
echo ""
echo "  ⚠️  Replace secrets/firebase-sa.json with your real Firebase service account"
echo "     Firebase Console → Project Settings → Service Accounts → Generate new key"
echo ""
echo "  DB password is now set via DB_PASSWORD in .env (default: laundry_dev_password)"
echo "  No need to put a password in secrets/db_password.txt for local dev."
echo ""
echo "  Next: make bootstrap"
echo ""
