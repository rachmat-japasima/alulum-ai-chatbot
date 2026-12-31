#!/usr/bin/env bash
# Generate .env.local atomically from the test-only template.
set -euo pipefail
umask 077

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

# K9 non-secret knowledge intake/worker defaults. Secrets never live here.
K9_DEFAULTS=(
  "KNOWLEDGE_STORAGE_DRIVER=fs"
  "KNOWLEDGE_STORAGE_LOCAL_ROOT=/var/lib/alulum/knowledge"
  "KNOWLEDGE_MAX_FILE_BYTES=25000000"
  "KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES=27000000"
  "KNOWLEDGE_MAX_EXTRACTION_BYTES=5242880"
  "KNOWLEDGE_MAX_EXTRACTION_RUNES=1200000"
  "KNOWLEDGE_MAX_EXTRACTION_JSON_BYTES=12582912"
  "KNOWLEDGE_MAX_UPLOAD_ATTEMPTS=3"
  "KNOWLEDGE_MAX_CHUNK_RUNES=1200"
  "KNOWLEDGE_MAX_CHUNKS=1000"
  "KNOWLEDGE_MAX_DOCX_ENTRIES=500"
  "KNOWLEDGE_MAX_DOCX_ENTRY_BYTES=20971520"
  "KNOWLEDGE_MAX_DOCX_TOTAL_BYTES=52428800"
  "KNOWLEDGE_BODY_READ_TIMEOUT=120s"
  "KNOWLEDGE_JOB_ATTENTION_AFTER=10m"
  "KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL=130s"
  "KNOWLEDGE_WORKER_OWNER=local-core-knowledge-worker"
  "KNOWLEDGE_WORKER_BATCH=5"
  "KNOWLEDGE_WORKER_INTERVAL=2s"
  "KNOWLEDGE_WORKER_LEASE=60s"
  "KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT=10s"
)

# DLV-07 non-secret local WAHA/harness/worker defaults. WAHA secrets are
# generated below and never written as literal placeholder values.
WHATSAPP_DEFAULTS=(
  "WAHA_SESSION=default"
  "WAHA_BASE_URL=http://waha-harness:3000"
  "WAHA_WEBHOOK_URL=http://api:8080/webhooks/whatsapp"
  "WAHA_HTTP_TIMEOUT=10s"
  "WHATSAPP_WORKER_OWNER=local-core-whatsapp-worker"
  "WHATSAPP_WORKER_BATCH=5"
  "WHATSAPP_WORKER_INTERVAL=2s"
  "WHATSAPP_WORKER_LEASE=30s"
  "WHATSAPP_WORKER_RETRY_INTERVAL=5s"
  "WHATSAPP_WORKER_SHUTDOWN_TIMEOUT=25s"
  "WHATSAPP_WORKER_MAX_ATTEMPTS=5"
)
WHATSAPP_SECRET_KEYS=(WAHA_API_KEY WAHA_WEBHOOK_SECRET WAHA_CONTROL_TOKEN)

# Gate 3A non-secret local embedding harness defaults. Provider API keys stay
# blank/unset unless the owner supplies them for explicit evaluation; generated
# local env never writes or generates real provider secrets.
EMBEDDING_DEFAULTS=(
  "KNOWLEDGE_EMBEDDING_ENABLED=false"
  "KNOWLEDGE_EMBEDDING_VECTOR_BUDGET=2s"
  "KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT=10s"
  "KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS=3"
  "KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE=200ms"
  "KNOWLEDGE_EMBEDDING_WORKER_OWNER=local-core-embedding-worker"
  "KNOWLEDGE_EMBEDDING_BATCH=16"
  "KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS=5"
  "KNOWLEDGE_EMBEDDING_LEASE=60s"
  "KNOWLEDGE_EMBEDDING_INTERVAL=2s"
  "KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT=10s"
  "VOYAGE_API_BASE_URL=http://embedding-harness:8090/voyage"
  "NEURALWATT_API_BASE_URL=http://embedding-harness:8090/neuralwatt"
  "VOYAGE_API_KEY="
  "NEURALWATT_API_KEY="
)
# Gate 3A media/PDF OCR local defaults. Dark by default; only the fake OCR
# harness URL and a non-real local placeholder key are configured.
OCR_DEFAULTS=(
  "KNOWLEDGE_OCR_ENABLED=false"
  "KNOWLEDGE_OCR_PROVIDER=deepseek"
  "KNOWLEDGE_OCR_BASE_URL=http://ocr-harness:8091"
  "KNOWLEDGE_OCR_API_KEY=local-test-only-not-a-real-ocr-key"
  "KNOWLEDGE_OCR_PAGE_TIMEOUT=30s"
  "KNOWLEDGE_OCR_JOB_TIMEOUT=10m"
  "KNOWLEDGE_OCR_CONCURRENCY=4"
  "KNOWLEDGE_OCR_MAX_RESPONSE_BYTES=8388608"
)

LOCAL_SEED_DEFAULTS=(
  "LOCAL_SEED_ADMIN_EMAIL=local-admin@example.test"
  "LOCAL_SEED_ADMIN_PASSWORD=local-test-only-admin-password-12345"
)

# DLV-08/09 non-secret monitoring thresholds. Snapshot component status uses
# these without exposing secrets or live WAHA/provider calls.
MONITORING_DEFAULTS=(
  "MONITORING_QUEUE_AGE_WARN_SECONDS=300"
  "MONITORING_WAHA_STALE_SECONDS=120"
)

append_block() {
  local target=$1
  local heading=$2
  shift 2
  {
    printf '\n# --- %s ---\n' "$heading"
    printf '%s\n' "$@"
  } >> "$target"
}

generate_secret() {
  openssl rand -hex 32
}

if [ -f .env.local ]; then
  if grep -q '__GENERATED_[A-Z][A-Z_]*__' .env.local; then
    echo "error: .env.local still contains an unreplaced generated placeholder; fix or remove it before upgrading" >&2
    exit 1
  fi
  declare -A existing_set=()
  while IFS= read -r key; do
    [ -n "$key" ] && existing_set["$key"]=1
  done < <(
    sed -n 's/^[[:space:]]*\(export[[:space:]]\{1,\}\)\{0,1\}\([A-Za-z_][A-Za-z0-9_]*\)=.*/\2/p' .env.local
  )

  missing_k9=()
  missing_embedding=()
  missing_ocr=()
  missing_monitoring=()
  missing_seed=()
  missing_waha=()
  missing_waha_secrets=()

  for entry in "${K9_DEFAULTS[@]}"; do
    key="${entry%%=*}"
    [ -n "${existing_set[$key]:-}" ] || missing_k9+=("$entry")
  done
  for entry in "${EMBEDDING_DEFAULTS[@]}"; do
    key="${entry%%=*}"
    [ -n "${existing_set[$key]:-}" ] || missing_embedding+=("$entry")
  done
  for entry in "${OCR_DEFAULTS[@]}"; do
    key="${entry%%=*}"
    [ -n "${existing_set[$key]:-}" ] || missing_ocr+=("$entry")
  done
  for entry in "${MONITORING_DEFAULTS[@]}"; do
    key="${entry%%=*}"
    [ -n "${existing_set[$key]:-}" ] || missing_monitoring+=("$entry")
  done
  for entry in "${LOCAL_SEED_DEFAULTS[@]}"; do
    key="${entry%%=*}"
    [ -n "${existing_set[$key]:-}" ] || missing_seed+=("$entry")
  done
  for entry in "${WHATSAPP_DEFAULTS[@]}"; do
    key="${entry%%=*}"
    [ -n "${existing_set[$key]:-}" ] || missing_waha+=("$entry")
  done
  for key in "${WHATSAPP_SECRET_KEYS[@]}"; do
    if [ -z "${existing_set[$key]:-}" ]; then
      missing_waha_secrets+=("$key")
    fi
  done

  if [ "${#missing_k9[@]}" -eq 0 ] && [ "${#missing_embedding[@]}" -eq 0 ] &&
     [ "${#missing_ocr[@]}" -eq 0 ] &&
     [ "${#missing_monitoring[@]}" -eq 0 ] && [ "${#missing_seed[@]}" -eq 0 ] &&
     [ "${#missing_waha[@]}" -eq 0 ] && [ "${#missing_waha_secrets[@]}" -eq 0 ]; then
    chmod 600 .env.local
    echo ".env.local already defines all K9 knowledge defaults, Gate 3A embedding/OCR defaults, monitoring defaults, local seed defaults, and WAHA defaults/secrets; leaving it unchanged"
    exit 0
  fi

  tmp="$(mktemp "$ROOT/.env.local.XXXXXX")"
  cleanup() { rm -f "$tmp"; }
  trap cleanup EXIT
  cat .env.local > "$tmp"
  if [ "${#missing_k9[@]}" -gt 0 ]; then
    append_block "$tmp" "K9 knowledge intake and worker defaults (non-secret)" "${missing_k9[@]}"
  fi
  if [ "${#missing_embedding[@]}" -gt 0 ]; then
    append_block "$tmp" "Gate 3A embedding local defaults (non-secret; provider API keys blank/unset)" "${missing_embedding[@]}"
  fi
  if [ "${#missing_ocr[@]}" -gt 0 ]; then
    append_block "$tmp" "Gate 3A OCR local defaults (dark; fake local OCR harness only)" "${missing_ocr[@]}"
  fi
  if [ "${#missing_monitoring[@]}" -gt 0 ]; then
    append_block "$tmp" "DLV-08/09 monitoring defaults (non-secret)" "${missing_monitoring[@]}"
  fi
  if [ "${#missing_seed[@]}" -gt 0 ]; then
    append_block "$tmp" "Local seed test-only identity defaults" "${missing_seed[@]}"
  fi
  waha_entries=("${missing_waha[@]}")
  generated_api_key=""
  generated_webhook_secret=""
  generated_control_token=""
  if [ "${#missing_waha_secrets[@]}" -gt 0 ]; then
    for key in "${missing_waha_secrets[@]}"; do
      case "$key" in
        WAHA_API_KEY)
          generated_api_key="$(generate_secret)"
          waha_entries+=("WAHA_API_KEY=$generated_api_key")
          ;;
         WAHA_WEBHOOK_SECRET)
          generated_webhook_secret="$(generate_secret)"
          while [ -n "$generated_api_key" ] && [ "$generated_webhook_secret" = "$generated_api_key" ]; do
            generated_webhook_secret="$(generate_secret)"
          done
          waha_entries+=("WAHA_WEBHOOK_SECRET=$generated_webhook_secret")
          ;;
        WAHA_CONTROL_TOKEN)
          generated_control_token="$(generate_secret)"
          while { [ -n "$generated_api_key" ] && [ "$generated_control_token" = "$generated_api_key" ]; } ||
                { [ -n "$generated_webhook_secret" ] && [ "$generated_control_token" = "$generated_webhook_secret" ]; }; do
            generated_control_token="$(generate_secret)"
          done
          waha_entries+=("WAHA_CONTROL_TOKEN=$generated_control_token")
          ;;
      esac
    done
  fi
  if [ "${#waha_entries[@]}" -gt 0 ]; then
    append_block "$tmp" "DLV-07 WAHA local defaults (non-secret) and generated test-only secrets" "${waha_entries[@]}"
  fi
  if grep -q '__GENERATED_[A-Z][A-Z_]*__' "$tmp"; then
    echo "error: .env.local still contains an unreplaced generated placeholder" >&2
    exit 1
  fi
  chmod 600 "$tmp"
  mv "$tmp" .env.local
  trap - EXIT
  echo "appended ${#missing_k9[@]} K9 knowledge defaults, ${#missing_embedding[@]} Gate 3A embedding defaults, ${#missing_ocr[@]} Gate 3A OCR defaults, ${#missing_monitoring[@]} monitoring defaults, ${#missing_seed[@]} local seed defaults, ${#missing_waha[@]} WAHA defaults, and ${#missing_waha_secrets[@]} generated WAHA secrets to .env.local (existing values preserved, mode 600)"
  exit 0
fi

tmp="$(mktemp "$ROOT/.env.local.XXXXXX")"
cleanup() { rm -f "$tmp"; }
trap cleanup EXIT

pg="$(generate_secret)"
better="$(generate_secret)"
ingress="$(generate_secret)"
runtime="$(generate_secret)"
go="$(generate_secret)"
bootstrap="$(generate_secret)"
waha_api_key="$(generate_secret)"
while [ "$waha_api_key" = "$pg" ]; do
  waha_api_key="$(generate_secret)"
done
waha_webhook_secret="$(generate_secret)"
while [ "$waha_webhook_secret" = "$pg" ] || [ "$waha_webhook_secret" = "$waha_api_key" ]; do
  waha_webhook_secret="$(generate_secret)"
done
waha_control_token="$(generate_secret)"
while [ "$waha_control_token" = "$pg" ] || [ "$waha_control_token" = "$waha_api_key" ] || [ "$waha_control_token" = "$waha_webhook_secret" ]; do
  waha_control_token="$(generate_secret)"
done

sed \
  -e "s/__GENERATED_PG_PASSWORD__/$pg/g" \
  -e "s/__GENERATED_BETTER_AUTH_SECRET__/$better/g" \
  -e "s/__GENERATED_INGRESS_SECRET__/$ingress/g" \
  -e "s/__GENERATED_RUNTIME_TOKEN__/$runtime/g" \
  -e "s/__GENERATED_GO_INTERNAL_TOKEN__/$go/g" \
  -e "s/__GENERATED_BOOTSTRAP_TOKEN__/$bootstrap/g" \
  -e "s/__GENERATED_WAHA_API_KEY__/$waha_api_key/g" \
  -e "s/__GENERATED_WAHA_WEBHOOK_SECRET__/$waha_webhook_secret/g" \
  -e "s/__GENERATED_WAHA_CONTROL_TOKEN__/$waha_control_token/g" \
  .env.local.example > "$tmp"

append_block "$tmp" "K9 knowledge intake and worker defaults (non-secret)" "${K9_DEFAULTS[@]}"
missing_embedding=()
for entry in "${EMBEDDING_DEFAULTS[@]}"; do
  key="${entry%%=*}"
  if ! grep -q "^[[:space:]]*\(export[[:space:]]\{1,\}\)\{0,1\}$key=" "$tmp"; then
    missing_embedding+=("$entry")
  fi
done
if [ "${#missing_embedding[@]}" -gt 0 ]; then
  append_block "$tmp" "Gate 3A embedding local defaults (non-secret; provider API keys blank/unset)" "${missing_embedding[@]}"
fi
missing_ocr=()
for entry in "${OCR_DEFAULTS[@]}"; do
  key="${entry%%=*}"
  if ! grep -q "^[[:space:]]*\(export[[:space:]]\{1,\}\)\{0,1\}$key=" "$tmp"; then
    missing_ocr+=("$entry")
  fi
done
if [ "${#missing_ocr[@]}" -gt 0 ]; then
  append_block "$tmp" "Gate 3A OCR local defaults (dark; fake local OCR harness only)" "${missing_ocr[@]}"
fi
missing_waha=()
for entry in "${WHATSAPP_DEFAULTS[@]}"; do
  key="${entry%%=*}"
  if ! grep -q "^[[:space:]]*\(export[[:space:]]\{1,\}\)\{0,1\}$key=" "$tmp"; then
    missing_waha+=("$entry")
  fi
done
if [ "${#missing_waha[@]}" -gt 0 ]; then
  append_block "$tmp" "DLV-07 WAHA local defaults (non-secret)" "${missing_waha[@]}"
fi
if ! grep -q '^LOCAL_SEED_ADMIN_EMAIL=' "$tmp" || ! grep -q '^LOCAL_SEED_ADMIN_PASSWORD=' "$tmp"; then
  append_block "$tmp" "Local seed test-only identity defaults" "${LOCAL_SEED_DEFAULTS[@]}"
fi
missing_monitoring=()
for entry in "${MONITORING_DEFAULTS[@]}"; do
  key="${entry%%=*}"
  if ! grep -q "^[[:space:]]*\(export[[:space:]]\{1,\}\)\{0,1\}$key=" "$tmp"; then
    missing_monitoring+=("$entry")
  fi
done
if [ "${#missing_monitoring[@]}" -gt 0 ]; then
  append_block "$tmp" "DLV-08/09 monitoring defaults (non-secret)" "${missing_monitoring[@]}"
fi

if grep -q '__GENERATED_[A-Z][A-Z_]*__' "$tmp"; then
  echo "error: .env.local still contains an unreplaced generated placeholder" >&2
  exit 1
fi

chmod 600 "$tmp"
mv "$tmp" .env.local
trap - EXIT
echo "created .env.local (untracked, mode 600)"
