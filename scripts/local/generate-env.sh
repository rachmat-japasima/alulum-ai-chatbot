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

LOCAL_SEED_DEFAULTS=(
  "LOCAL_SEED_ADMIN_EMAIL=local-admin@example.test"
  "LOCAL_SEED_ADMIN_PASSWORD=local-test-only-admin-password-12345"
)

append_k9_block() {
  local target=$1
  shift
  {
    printf '\n# --- K9 knowledge intake and worker defaults (non-secret) ---\n'
    printf '%s\n' "$@"
  } >> "$target"
}

append_local_seed_block() {
  local target=$1
  shift
  {
    printf '\n# --- Local seed test-only identity defaults ---\n'
    printf '%s\n' "$@"
  } >> "$target"
}

if [ -f .env.local ]; then
  mapfile -t existing_keys < <(
    sed -n 's/^[[:space:]]*\(export[[:space:]]\{1,\}\)\{0,1\}\([A-Za-z_][A-Za-z0-9_]*\)=.*/\2/p' .env.local |
      sort -u
  )
  missing_k9=()
  missing_seed=()
  for entry in "${K9_DEFAULTS[@]}"; do
    key="${entry%%=*}"
    found=0
    for existing in "${existing_keys[@]}"; do
      if [ "$existing" = "$key" ]; then
        found=1
        break
      fi
    done
    if [ "$found" != "1" ]; then
      missing_k9+=("$entry")
    fi
  done
  for entry in "${LOCAL_SEED_DEFAULTS[@]}"; do
    key="${entry%%=*}"
    found=0
    for existing in "${existing_keys[@]}"; do
      if [ "$existing" = "$key" ]; then
        found=1
        break
      fi
    done
    if [ "$found" != "1" ]; then
      missing_seed+=("$entry")
    fi
  done
  if [ "${#missing_k9[@]}" -eq 0 ] && [ "${#missing_seed[@]}" -eq 0 ]; then
    echo ".env.local already defines all K9 knowledge defaults and local seed defaults; leaving it unchanged"
    exit 0
  fi
  tmp="$(mktemp "$ROOT/.env.local.XXXXXX")"
  cleanup() { rm -f "$tmp"; }
  trap cleanup EXIT
  cat .env.local > "$tmp"
  if [ "${#missing_k9[@]}" -gt 0 ]; then
    append_k9_block "$tmp" "${missing_k9[@]}"
  fi
  if [ "${#missing_seed[@]}" -gt 0 ]; then
    append_local_seed_block "$tmp" "${missing_seed[@]}"
  fi
  chmod 600 "$tmp"
  mv "$tmp" .env.local
  trap - EXIT
  echo "appended ${#missing_k9[@]} missing K9 knowledge defaults and ${#missing_seed[@]} local seed defaults to .env.local (existing values preserved, mode 600)"
  exit 0
fi

tmp="$(mktemp "$ROOT/.env.local.XXXXXX")"
cleanup() { rm -f "$tmp"; }
trap cleanup EXIT

pg="$(openssl rand -hex 16)"
better="$(openssl rand -hex 32)"
ingress="$(openssl rand -hex 32)"
runtime="$(openssl rand -hex 32)"
go="$(openssl rand -hex 32)"
bootstrap="$(openssl rand -hex 32)"

sed \
  -e "s/__GENERATED_PG_PASSWORD__/$pg/g" \
  -e "s/__GENERATED_BETTER_AUTH_SECRET__/$better/g" \
  -e "s/__GENERATED_INGRESS_SECRET__/$ingress/g" \
  -e "s/__GENERATED_RUNTIME_TOKEN__/$runtime/g" \
  -e "s/__GENERATED_GO_INTERNAL_TOKEN__/$go/g" \
  -e "s/__GENERATED_BOOTSTRAP_TOKEN__/$bootstrap/g" \
  .env.local.example > "$tmp"

append_k9_block "$tmp" "${K9_DEFAULTS[@]}"
if ! grep -q '^LOCAL_SEED_ADMIN_EMAIL=' "$tmp" || ! grep -q '^LOCAL_SEED_ADMIN_PASSWORD=' "$tmp"; then
  append_local_seed_block "$tmp" "${LOCAL_SEED_DEFAULTS[@]}"
fi

if grep -q '__GENERATED_[A-Z][A-Z_]*__' "$tmp"; then
  echo "error: .env.local still contains an unreplaced generated placeholder" >&2
  exit 1
fi

chmod 600 "$tmp"
mv "$tmp" .env.local
trap - EXIT
echo "created .env.local (untracked, mode 600)"
