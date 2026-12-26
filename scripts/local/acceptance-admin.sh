#!/usr/bin/env bash
# Test-only deterministic takeover/admin/monitoring acceptance.
# Explicit override only:
#   deployments/compose/docker-compose.yml + docker-compose.waha-test.yml
# Runs a disposable Compose project/network/volumes/ports, never persistent alulum-local-core.
# No live WAHA/provider, no default stack changes.
# Requires integrated DLV-08/09 migration 000016, admin/monitoring API routes,
# Forge BFF allowlist entries, and Anvil DLV-07 whatsapp-worker. Until those
# land it exits 0 with a clear SKIP so CI never claims E2E completion.
# Stops preserving named volumes unless KEEP=1. ACCEPT_RESET=1 resets only the
# four acceptance-project volumes through guarded symbol checks first.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

ENV_FILE="$ROOT/.env.local"
GUARD_ONLY="${ACCEPT_ADMIN_GUARD_ONLY:-0}"
REDIS_STOPPED=0
PROJECT="${ALULUM_ACCEPT_PROJECT:-alulum-local-core-accept}"
WEB_PORT="${ALULUM_ACCEPT_WEB_PORT:-23000}"
API_PORT="${ALULUM_ACCEPT_API_PORT:-28080}"
PG_PORT="${ALULUM_ACCEPT_PG_PORT:-25432}"
REDIS_PORT="${ALULUM_ACCEPT_REDIS_PORT:-26379}"
WAHA_CONTROL_PORT="${ALULUM_ACCEPT_WAHA_CONTROL_PORT:-28081}"
[[ "$PROJECT" =~ ^[a-z0-9][a-z0-9_-]{0,62}$ ]] \
  || { echo "invalid ALULUM_ACCEPT_PROJECT: '$PROJECT'" >&2; exit 2; }
[ "$PROJECT" != "alulum-local-core" ] \
  || { echo "ALULUM_ACCEPT_PROJECT must not be the persistent alulum-local-core project" >&2; exit 2; }
for name in WEB_PORT API_PORT PG_PORT REDIS_PORT WAHA_CONTROL_PORT; do
  value="${!name}"
  [[ "$value" =~ ^[1-9][0-9]*$ ]] && [ "$value" -ge 1 ] && [ "$value" -le 65535 ] \
    || { echo "invalid $name: '$value'" >&2; exit 2; }
done
PORTS=("$WEB_PORT" "$API_PORT" "$PG_PORT" "$REDIS_PORT" "$WAHA_CONTROL_PORT")
[ "$(printf '%s\n' "${PORTS[@]}" | sort -u | wc -l)" = "${#PORTS[@]}" ] \
  || { echo "ALULUM_ACCEPT_* ports must be distinct: ${PORTS[*]}" >&2; exit 2; }
for port in "${PORTS[@]}"; do
  case "$port" in
    13000|18080|55432|56379|18081|18082)
      echo "ALULUM_ACCEPT_* port $port collides with the persistent local-stack default" >&2
      exit 2
      ;;
  esac
done
WEB_ORIGIN="http://localhost:$WEB_PORT"
API_ORIGIN="http://127.0.0.1:$API_PORT"
CONTROL_URL="http://127.0.0.1:$WAHA_CONTROL_PORT"
CONTROL_TOKEN=""
PROJECT_VOLUMES=("$PROJECT-pgdata" "$PROJECT-redisdata" "$PROJECT-agentdata" "$PROJECT-knowledgedata")
WAHA_SESSION_VOLUME="$PROJECT-wahasessiondata"
KEEP="${KEEP:-0}"
ACCEPT_RESET="${ACCEPT_RESET:-0}"
EVIDENCE_DIR="${EVIDENCE_DIR:-}"
export ALULUM_LOCAL_PROJECT="$PROJECT"
export ALULUM_LOCAL_WEB_PORT="$WEB_PORT"
export ALULUM_LOCAL_API_PORT="$API_PORT"
export ALULUM_LOCAL_PG_PORT="$PG_PORT"
export ALULUM_LOCAL_REDIS_PORT="$REDIS_PORT"
export ALULUM_LOCAL_WAHA_CONTROL_PORT="$WAHA_CONTROL_PORT"
HAS_EMBEDDING_WORKER=0
if [ -f "$ROOT/services/api/cmd/knowledge-embedding-worker/main.go" ]; then
  HAS_EMBEDDING_WORKER=1
fi
COMPOSE=(docker compose --project-name "$PROJECT" \
  -f deployments/compose/docker-compose.yml \
  -f deployments/compose/docker-compose.waha-test.yml \
  --env-file "$ENV_FILE")
LEGACY_CONTAINERS=(
  alulum-local-postgres
  alulum-local-redis
  alulum-p83g-pg
  alulum-p83g-cross-runtime
  alulum-p83i-pg
  alulum-p83i-full-runtime
  p84e1r4-devcheck
  waha
)
LEGACY_VOLUMES=(
  alulum-local-postgres-data
  alulum-local-redis-data
  alulum-agent-runtime-data
  alulum-p83g-cross-data
  alulum-p83g-envfile-data
  alulum-p83i-full-data
  alulum-p81-pgdata-20261203
)
# Only local test-only strings. Never include secrets in messages or evidence.
MESSAGE_MARKERS=(
  "Balasan web admin acceptance"
  "Balasan WhatsApp admin acceptance"
  "Halo admin waha awal"
  "Halo human mode admin"
  "Halo setelah kembali ai"
)
WAHA_CONTACT="628222222221@c.us"
UNIT_ID="21000000-0000-4000-8000-000000000001"

# Integration gate: do not start Docker or claim E2E before all owners' pieces
# exist in this checkout. Static file checks only, keyed on migration content
# and exact route/allowlist entries rather than a specific migration filename.
if [ "$GUARD_ONLY" != "1" ]; then
  if [ ! -d "$ROOT/services/api/migrations" ] \
    || ! grep -Rq --include='*.up.sql' -F 'ADD COLUMN handling_mode' "$ROOT/services/api/migrations" 2>/dev/null \
    || ! grep -Rq --include='*.up.sql' -F 'CREATE TABLE admin_idempotency_records' "$ROOT/services/api/migrations" 2>/dev/null \
    || [ ! -f "$ROOT/services/api/cmd/whatsapp-worker/main.go" ] \
    || ! grep -Fq 'v1.GET("/admin/conversations"' "$ROOT/services/api/internal/httpapi/router.go" 2>/dev/null \
    || ! grep -Fq 'v1.GET("/admin/monitoring/snapshot"' "$ROOT/services/api/internal/httpapi/router.go" 2>/dev/null \
    || ! grep -Fq 'admin\/conversations' "$ROOT/apps/web/lib/bff/policy.ts" 2>/dev/null \
    || ! grep -Fq 'admin\/monitoring\/snapshot' "$ROOT/apps/web/lib/bff/policy.ts" 2>/dev/null; then
    echo "SKIP: deterministic takeover/admin acceptance awaits integrated Anvil migration content, admin/monitoring routes, and Forge BFF allowlist"
    exit 0
  fi
fi

TMP="$(mktemp -d)"
chmod 700 "$TMP"
declare -A LEGACY_BEFORE

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

pass() {
  echo "ok: $*"
}

evidence() {
  if [ -n "$EVIDENCE_DIR" ]; then
    printf '%s\n' "$1" >> "$EVIDENCE_DIR/takeover-admin.txt"
  fi
}

legacy_state() {
  docker ps -a --filter "name=^/$1$" --format '{{.State}}' 2>/dev/null || true
}

cleanup() {
  local code=$?
  if [ "$REDIS_STOPPED" = "1" ] && [ "$KEEP" = "1" ]; then
    ALULUM_LOCAL_PROJECT="$PROJECT" "${COMPOSE[@]}" start redis >/dev/null 2>&1 || true
  fi
  if [ "$GUARD_ONLY" != "1" ] && [ "$KEEP" != "1" ]; then
    ALULUM_LOCAL_PROJECT="$PROJECT" "${COMPOSE[@]}" down --remove-orphans >/dev/null 2>&1 || true
  fi
  rm -rf "$TMP"
  exit "$code"
}
trap cleanup EXIT

project_reset() {
  echo "ACCEPT_RESET=1: removing only project $PROJECT resources and core volumes"
  "${COMPOSE[@]}" down --remove-orphans >/dev/null 2>&1 || true
  local volume label
  for volume in "${PROJECT_VOLUMES[@]}"; do
    if docker volume inspect "$volume" >/dev/null 2>&1; then
      label="$(docker volume inspect -f '{{ index .Labels "com.docker.compose.project" }}' "$volume")"
      [ "$label" = "$PROJECT" ] || fail "refusing to remove $volume: project label '$label'"
      [[ "$volume" == "$PROJECT"-* ]] || fail "unexpected volume name $volume"
      docker volume rm "$volume" >/dev/null
      echo "removed volume $volume"
    fi
  done
}

wait_http() {
  local url=$1 name=$2
  for _ in $(seq 1 90); do
    if curl -fsS -o /dev/null --max-time 3 "$url" 2>/dev/null; then
      pass "$name"
      return 0
    fi
    sleep 2
  done
  fail "$name did not become reachable: $url"
}

wait_service_healthy() {
  local service=$1 cid health
  for _ in $(seq 1 60); do
    cid="$("${COMPOSE[@]}" ps -a -q "$service")"
    if [ -n "$cid" ]; then
      health="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{end}}' "$cid")"
      if [ "$health" = "healthy" ]; then
        pass "service $service healthy"
        return 0
      fi
    fi
    sleep 2
  done
  fail "service $service did not become healthy"
}

assert_service_healthy() {
  local service=$1 cid state health
  cid="$("${COMPOSE[@]}" ps -a -q "$service")"
  [ -n "$cid" ] || fail "service $service has no container"
  state="$(docker inspect -f '{{.State.Status}}' "$cid")"
  [ "$state" = "running" ] || fail "service $service state is $state"
  health="$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{end}}' "$cid")"
  [ "$health" = "healthy" ] || fail "service $service health is '$health'"
}

assert_job_success() {
  local service=$1 cid state code
  cid="$("${COMPOSE[@]}" ps -a -q "$service")"
  [ -n "$cid" ] || fail "one-shot service $service has no container"
  state="$(docker inspect -f '{{.State.Status}}' "$cid")"
  code="$(docker inspect -f '{{.State.ExitCode}}' "$cid")"
  [ "$state" = "exited" ] || fail "one-shot service $service state is $state"
  [ "$code" = "0" ] || fail "one-shot service $service exited with $code"
  pass "one-shot $service completed"
}

psql_scalar() {
  "${COMPOSE[@]}" exec -T postgres psql -v ON_ERROR_STOP=1 \
    -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "$1" | tr -d '\r\n'
}

psql_exec() {
  "${COMPOSE[@]}" exec -T postgres psql -v ON_ERROR_STOP=1 \
    -U "$POSTGRES_USER" -d "$POSTGRES_DB" >/dev/null
}

wait_sql_for() {
  local label=$1 expected=$2 tries=$3 query=$4
  local i value=""
  for i in $(seq 1 "$tries"); do
    value="$(psql_scalar "$query")"
    if [ "$value" = "$expected" ]; then
      pass "$label"
      return 0
    fi
    sleep 1
  done
  fail "$label: expected '$expected' after ${tries}s, got '${value:-empty}'"
}

wait_sql_nonempty() {
  local label=$1 tries=$2 query=$3
  local i value=""
  for i in $(seq 1 "$tries"); do
    value="$(psql_scalar "$query")"
    if [ -n "$value" ]; then
      printf '%s' "$value"
      return 0
    fi
    sleep 1
  done
  fail "$label: query returned empty after ${tries}s"
}

harness_state() {
  curl -fsS -H "X-WAHA-Control-Token: $CONTROL_TOKEN" "$CONTROL_URL/__control/state"
}

control_reset() {
  local status
  status="$(curl -sS -o "$TMP/control.json" -w '%{http_code}' \
    -X POST "$CONTROL_URL/__control/reset" -H "X-WAHA-Control-Token: $CONTROL_TOKEN" \
    -H 'content-type: application/json' --data '{}')"
  [ "$status" = "200" ] || fail "harness reset returned HTTP $status"
  jq -e '.ok == true' "$TMP/control.json" >/dev/null || fail "harness reset did not return ok"
}

harness_emit() {
  local payload_file=$1 status
  status="$(curl -sS -o "$TMP/emit.json" -w '%{http_code}' \
    -X POST "$CONTROL_URL/__control/emit" -H "X-WAHA-Control-Token: $CONTROL_TOKEN" \
    -H 'content-type: application/json' --data-binary @"$payload_file")"
  [ "$status" = "200" ] || fail "harness emit returned control HTTP $status"
  jq -e '.ok == true and .httpStatus == 200' "$TMP/emit.json" >/dev/null \
    || fail "harness emit failed: $(jq -c '{httpStatus, result}' "$TMP/emit.json")"
}

emit_assert() {
  local expected=$1 result
  result="$(jq -r '.result // empty' "$TMP/emit.json")"
  [ "$result" = "$expected" ] || fail "webhook result was '${result:-empty}', expected '$expected'"
}

emit_session() {
  local event_id=$1 status=$2
  jq -nc --arg eventId "$event_id" --arg session "$WAHA_SESSION" --arg status "$status" \
    '{fixture:"session.status",eventId:$eventId,session:$session,status:$status}' \
    > "$TMP/emit-payload.json"
  chmod 600 "$TMP/emit-payload.json"
  harness_emit "$TMP/emit-payload.json"
}

emit_message() {
  local event_id=$1 provider_id=$2 body=$3 from="$WAHA_CONTACT"
  jq -nc --arg eventId "$event_id" --arg session "$WAHA_SESSION" \
    --arg providerMessageId "$provider_id" --arg from "$from" --arg body "$body" \
    '{fixture:"message",eventId:$eventId,session:$session,providerMessageId:$providerMessageId,from:$from,timestamp:1700000000,fromMe:false,body:$body}' \
    > "$TMP/emit-payload.json"
  chmod 600 "$TMP/emit-payload.json"
  harness_emit "$TMP/emit-payload.json"
}

emit_ack() {
  local event_id=$1 provider_id=$2 ack_name=$3
  jq -nc --arg eventId "$event_id" --arg session "$WAHA_SESSION" \
    --arg providerMessageId "$provider_id" --arg ackName "$ack_name" \
    '{fixture:"message.ack",eventId:$eventId,session:$session,providerMessageId:$providerMessageId,ackName:$ackName}' \
    > "$TMP/emit-payload.json"
  chmod 600 "$TMP/emit-payload.json"
  harness_emit "$TMP/emit-payload.json"
}

outbound_count() {
  psql_scalar "SELECT count(*) FROM messages m JOIN channels ch ON ch.id = m.channel_id WHERE ch.key = 'whatsapp' AND m.direction = 'outbound'"
}

wait_harness_requests() {
  local label=$1 expected=$2 tries=${3:-20} i value=""
  for i in $(seq 1 "$tries"); do
    value="$(harness_state | jq -r '.outbound.requests')"
    if [ "$value" = "$expected" ]; then
      pass "$label"
      return 0
    fi
    sleep 1
  done
  fail "$label: harness outbound.requests expected '$expected' after ${tries}s, got '${value:-empty}'"
}

wait_outbound_content() {
  local label=$1 expected=$2 tries=${3:-40} i content=""
  for i in $(seq 1 "$tries"); do
    content="$(psql_scalar "SELECT content FROM messages m JOIN channels ch ON ch.id = m.channel_id WHERE ch.key = 'whatsapp' AND m.direction = 'outbound' ORDER BY m.created_at DESC, m.id DESC LIMIT 1")"
    if [[ "$content" == *"$expected"* ]]; then
      pass "$label"
      return 0
    fi
    sleep 1
  done
  fail "$label: no outbound content containing expected marker after ${tries}s"
}

bff_status() {
  # usage: bff_status <output-file> <curl args...>
  local output=$1
  shift
  curl -sS -o "$output" -w '%{http_code}' "$@"
}

assert_no_secrets_in_file() {
  local file=$1 label=$2 name value
  for name in BETTER_AUTH_SECRET AUTH_INGRESS_SECRET AGENT_RUNTIME_SERVICE_TOKEN AGENT_GO_INTERNAL_TOKEN POSTGRES_PASSWORD DATABASE_URL AUTH_BOOTSTRAP_PASSWORD AUTH_BOOTSTRAP_TOKEN_EXPECTED AUTH_BOOTSTRAP_TOKEN_SUPPLIED LOCAL_SEED_STAFF_PASSWORD LOCAL_SEED_ADMIN_PASSWORD WAHA_API_KEY WAHA_WEBHOOK_SECRET WAHA_CONTROL_TOKEN VOYAGE_API_KEY NEURALWATT_API_KEY; do
    value="${!name:-}"
    [ -n "$value" ] || continue
    if grep -Fq -- "$value" "$file"; then
      fail "$label contains secret $name"
    fi
  done
}

assert_no_message_markers_in_file() {
  local file=$1 label=$2 marker
  for marker in "${MESSAGE_MARKERS[@]}"; do
    if grep -Fq -- "$marker" "$file"; then
      fail "$label contains fixture message content"
    fi
  done
}

[ -f "$ENV_FILE" ] || fail "missing .env.local; run 'make local-config'"
set -a
# shellcheck disable=SC1090
. "$ENV_FILE"
set +a
# Re-assert disposable interpolation after sourcing the owner env file: a
# stray ALULUM_LOCAL_* entry in .env.local must not redirect Compose project,
# ports, volumes, or cleanup to the persistent stack.
export ALULUM_LOCAL_PROJECT="$PROJECT"
export ALULUM_LOCAL_WEB_PORT="$WEB_PORT"
export ALULUM_LOCAL_API_PORT="$API_PORT"
export ALULUM_LOCAL_PG_PORT="$PG_PORT"
export ALULUM_LOCAL_REDIS_PORT="$REDIS_PORT"
export ALULUM_LOCAL_WAHA_CONTROL_PORT="$WAHA_CONTROL_PORT"
WAHA_BASE_URL="${WAHA_BASE_URL:-http://waha-harness:3000}"
WAHA_WEBHOOK_URL="${WAHA_WEBHOOK_URL:-http://api:8080/webhooks/whatsapp}"
[ "$WAHA_BASE_URL" = "http://waha-harness:3000" ] \
  || fail "WAHA_BASE_URL must be http://waha-harness:3000 for deterministic acceptance; refusing live/custom WAHA base URL"
[ "$WAHA_WEBHOOK_URL" = "http://api:8080/webhooks/whatsapp" ] \
  || fail "WAHA_WEBHOOK_URL must be http://api:8080/webhooks/whatsapp for deterministic acceptance; refusing custom webhook URL"
export WAHA_BASE_URL WAHA_WEBHOOK_URL
MONITORING_QUEUE_AGE_WARN_SECONDS="${MONITORING_QUEUE_AGE_WARN_SECONDS:-300}"
MONITORING_WAHA_STALE_SECONDS="${MONITORING_WAHA_STALE_SECONDS:-120}"
[[ "$MONITORING_QUEUE_AGE_WARN_SECONDS" =~ ^[1-9][0-9]*$ ]] \
  || fail "MONITORING_QUEUE_AGE_WARN_SECONDS must be a positive integer"
[[ "$MONITORING_WAHA_STALE_SECONDS" =~ ^[1-9][0-9]*$ ]] \
  || fail "MONITORING_WAHA_STALE_SECONDS must be a positive integer"
export MONITORING_QUEUE_AGE_WARN_SECONDS MONITORING_WAHA_STALE_SECONDS
BETTER_AUTH_URL="$WEB_ORIGIN"
AUTH_JWT_ISSUER="$WEB_ORIGIN"
CORS_ALLOWED_ORIGINS="$WEB_ORIGIN"
export BETTER_AUTH_URL AUTH_JWT_ISSUER CORS_ALLOWED_ORIGINS
POSTGRES_USER="${POSTGRES_USER:-alulum}"
POSTGRES_DB="${POSTGRES_DB:-alulum}"
WAHA_SESSION="${WAHA_SESSION:-default}"
LOCAL_SEED_ADMIN_EMAIL="${LOCAL_SEED_ADMIN_EMAIL:-local-admin@example.test}"
LOCAL_SEED_ADMIN_PASSWORD="${LOCAL_SEED_ADMIN_PASSWORD:-local-test-only-admin-password-12345}"
LOCAL_SEED_STAFF_EMAIL="${LOCAL_SEED_STAFF_EMAIL:-local-staff@example.test}"
LOCAL_SEED_STAFF_PASSWORD="${LOCAL_SEED_STAFF_PASSWORD:-local-test-only-staff-password-12345}"
[ -n "${WAHA_API_KEY:-}" ] || fail "WAHA_API_KEY is missing from .env.local; run make local-config"
[ -n "${WAHA_WEBHOOK_SECRET:-}" ] || fail "WAHA_WEBHOOK_SECRET is missing from .env.local; run make local-config"
[ -n "${WAHA_CONTROL_TOKEN:-}" ] || fail "WAHA_CONTROL_TOKEN is missing from .env.local; run make local-config"
CONTROL_TOKEN="$WAHA_CONTROL_TOKEN"
umask 077
if [ -n "$EVIDENCE_DIR" ]; then
  mkdir -p "$EVIDENCE_DIR"
  : > "$EVIDENCE_DIR/takeover-admin.txt"
fi
evidence "takeover-admin=running"

for name in "${LEGACY_CONTAINERS[@]}"; do
  LEGACY_BEFORE["$name"]="$(legacy_state "$name")"
done
if docker volume inspect "$WAHA_SESSION_VOLUME" >/dev/null 2>&1; then
  fail "optional real-WAHA volume $WAHA_SESSION_VOLUME exists; deterministic acceptance requires it absent"
fi
pass "optional real-WAHA session volume absent"
"${COMPOSE[@]}" config --quiet || fail "compose config is invalid"
jq -e --arg project "$PROJECT" --arg web "$WEB_PORT" --arg api "$API_PORT" \
  --arg pg "$PG_PORT" --arg redis "$REDIS_PORT" --arg waha "$WAHA_CONTROL_PORT" \
  --arg queueWarn "$MONITORING_QUEUE_AGE_WARN_SECONDS" \
  --arg wahaStale "$MONITORING_WAHA_STALE_SECONDS" '
  .name == $project and
  .networks.internal.name == ($project + "-internal") and
  .volumes.pgdata.name == ($project + "-pgdata") and
  .volumes.redisdata.name == ($project + "-redisdata") and
  .volumes.agentdata.name == ($project + "-agentdata") and
  .volumes.knowledgedata.name == ($project + "-knowledgedata") and
  (.volumes | length == 4) and
  ((.volumes | has("wahasessiondata")) | not) and
  ((.services | has("waha-real")) | not) and
  ((.services.api.depends_on | has("redis")) | not) and
  (.services.api.stop_grace_period == "20s") and
  (.services.api.environment.REDIS_URL != "") and
  ((.services["agent-runtime"].healthcheck.test | tostring) | contains("/health/ready")) and
  (.services["whatsapp-worker"].stop_grace_period == "30s") and
  (.services.postgres.ports[0].host_ip == "127.0.0.1") and
  ((.services.postgres.ports[0].published | tostring) == $pg) and
  (.services.redis.ports[0].host_ip == "127.0.0.1") and
  ((.services.redis.ports[0].published | tostring) == $redis) and
  (.services.api.ports[0].host_ip == "127.0.0.1") and
  ((.services.api.ports[0].published | tostring) == $api) and
  (.services.web.ports[0].host_ip == "127.0.0.1") and
  ((.services.web.ports[0].published | tostring) == $web) and
  (.services["waha-harness"].ports[0].host_ip == "127.0.0.1") and
  ((.services["waha-harness"].ports[0].published | tostring) == $waha) and
  (.services["agent-runtime"].command | index("/test-e2e/deterministic_adk.py") != null) and
  (.services.api.environment.KNOWLEDGE_EMBEDDING_ENABLED == "false") and
  (.services.api.environment.MONITORING_QUEUE_AGE_WARN_SECONDS == $queueWarn) and
  (.services.api.environment.MONITORING_WAHA_STALE_SECONDS == $wahaStale) and
  (.services.api.environment.CORS_ALLOWED_ORIGINS == ("http://localhost:" + $web)) and
  (.services.web.environment.BETTER_AUTH_URL == ("http://localhost:" + $web)) and
  ((.services.api.environment | has("WAHA_API_KEY")) | not) and
  ((.services.api.environment | has("WAHA_BASE_URL")) | not) and
  ((.services.web.environment | with_entries(select(.key | startswith("WAHA_"))) | length) == 0) and
  (.services["whatsapp-worker"].environment.WAHA_BASE_URL == "http://waha-harness:3000") and
  (.services["waha-harness"].environment.WAHA_WEBHOOK_URL == "http://api:8080/webhooks/whatsapp")
' < <("${COMPOSE[@]}" config --format json) >/dev/null \
  || fail "takeover/admin disposable compose shape drifted (project/ports/volumes, embedding OFF, FTS-only, WAHA isolation, monitoring thresholds, deterministic ADK required)"
pass "compose renders disposable project/ports/volumes with deterministic ADK + harness-locked WAHA, embedding OFF, and monitoring thresholds"
"${COMPOSE[@]}" config > "$TMP/rendered.yml"
for name in "${LEGACY_VOLUMES[@]}"; do
  if grep -Fq -- "$name" "$TMP/rendered.yml"; then
    fail "rendered config references legacy volume $name"
  fi
done
pass "rendered config references no legacy volume"
if [ "$GUARD_ONLY" = "1" ]; then
  evidence "takeover-admin=guard-only"
  echo "PASS: takeover-admin acceptance guard checks"
  exit 0
fi

existing=0
for volume in "${PROJECT_VOLUMES[@]}"; do
  docker volume inspect "$volume" >/dev/null 2>&1 && existing=1
done
if [ "$existing" = "1" ]; then
  if [ "$ACCEPT_RESET" = "1" ]; then
    project_reset
  else
    fail "project volumes already exist; run with ACCEPT_RESET=1 only for disposable acceptance project $PROJECT or remove those acceptance volumes manually"
  fi
fi
pass "starting from fresh project volumes"

"${COMPOSE[@]}" build api >/dev/null
pass "built API image with integrated Anvil binaries"
UP_SERVICES=(postgres redis migrate auth-migrate api agent-runtime web seed knowledge-worker whatsapp-worker waha-harness embedding-harness)
if [ "$HAS_EMBEDDING_WORKER" = "1" ]; then
  UP_SERVICES+=(knowledge-embedding-worker)
fi
"${COMPOSE[@]}" up -d --wait --wait-timeout 600 "${UP_SERVICES[@]}"
pass "compose up -d --wait completed (base + docker-compose.waha-test.yml)"
if [ -n "$EVIDENCE_DIR" ]; then
  "${COMPOSE[@]}" ps -a > "$EVIDENCE_DIR/takeover-admin-compose-status.txt"
fi

for service in postgres redis api agent-runtime web knowledge-worker whatsapp-worker waha-harness embedding-harness; do
  assert_service_healthy "$service"
done
if [ "$HAS_EMBEDDING_WORKER" = "1" ]; then
  assert_service_healthy knowledge-embedding-worker
fi
for service in migrate auth-migrate seed; do
  assert_job_success "$service"
done

# 1. Health/readiness contract: existing endpoints only, no new ports/services.
wait_http "$API_ORIGIN/health/live" "API /health/live"
curl -fsS "$API_ORIGIN/health/live" | jq -e '.status == "ok"' >/dev/null \
  || fail "API /health/live body drifted"
wait_http "$API_ORIGIN/health/ready" "API /health/ready"
curl -fsS "$API_ORIGIN/health/ready" | jq -e '.status == "ready"' >/dev/null \
  || fail "API /health/ready body drifted"
wait_http "$WEB_ORIGIN/api/health/live" "web /api/health/live"
curl -fsS "$WEB_ORIGIN/api/health/live" | jq -e '. == {"status":"ok"}' >/dev/null \
  || fail "web /api/health/live body drifted"
wait_http "$WEB_ORIGIN/api/health/ready" "web /api/health/ready"
curl -fsS "$WEB_ORIGIN/api/health/ready" | jq -e '. == {"status":"ok"}' >/dev/null \
  || fail "web /api/health/ready body drifted"
"${COMPOSE[@]}" exec -T agent-runtime python -c \
  'import urllib.request; print(urllib.request.urlopen("http://127.0.0.1:8081/health/live", timeout=3).read().decode())' \
  > "$TMP/adk-live.json"
jq -e '.status == "ok" and .service == "agent-runtime"' "$TMP/adk-live.json" >/dev/null \
  || fail "ADK /health/live body drifted"
"${COMPOSE[@]}" exec -T agent-runtime python -c \
  'import urllib.request; print(urllib.request.urlopen("http://127.0.0.1:8081/health/ready", timeout=3).read().decode())' \
  > "$TMP/adk-ready.json"
jq -e '.status == "ready"' "$TMP/adk-ready.json" >/dev/null \
  || fail "ADK /health/ready body drifted"
evidence "health_live=ok"
evidence "health_live_web=ok"
evidence "health_ready_api=ok"
evidence "health_ready_web=ok"
evidence "health_ready_adk=ok"
pass "API/ADK/web liveness and readiness endpoints pass on existing paths"

curl -fsS -o /dev/null --max-time 3 -H "X-WAHA-Control-Token: $CONTROL_TOKEN" \
  "$CONTROL_URL/__control/state" || fail "waha harness control did not become ready"
control_reset
channel_before="$(psql_scalar "SELECT extract(epoch FROM updated_at)::text FROM channels WHERE key = 'whatsapp'")"
emit_session evt-admin-session-working-1 WORKING
emit_assert accepted
wait_sql_for "whatsapp channel refreshed active after session WORKING" "active/refreshed" 15 \
  "SELECT status || '/' || CASE WHEN extract(epoch FROM updated_at) > $channel_before THEN 'refreshed' ELSE 'unchanged' END FROM channels WHERE key = 'whatsapp'"
pass "deterministic WAHA harness session WORKING updates the WAHA channel to active"

# 2. Seed sign-in: admin (unit-scoped administrator) with real TOTP enrollment,
# and authorized_staff for unit-scoped conversation creation.
ADMIN_COOKIE="$TMP/admin-cookies"
STAFF_COOKIE="$TMP/staff-cookies"
ADMIN_EMAIL="$LOCAL_SEED_ADMIN_EMAIL" ADMIN_PASSWORD="$LOCAL_SEED_ADMIN_PASSWORD" node -e \
  'process.stdout.write(JSON.stringify({email: process.env.ADMIN_EMAIL, password: process.env.ADMIN_PASSWORD}))' \
  > "$TMP/admin-signin-payload.json"
status="$(bff_status "$TMP/admin-signin.json" -c "$ADMIN_COOKIE" \
  -X POST "$WEB_ORIGIN/api/auth/sign-in/email" \
  -H 'content-type: application/json' -H "origin: $WEB_ORIGIN" -H 'sec-fetch-site: same-origin' \
  --data-binary @"$TMP/admin-signin-payload.json")"
rm -f "$TMP/admin-signin-payload.json"
[ "$status" = "200" ] || fail "local admin sign-in returned HTTP $status"
status="$(bff_status "$TMP/admin-pre-mfa.json" -b "$ADMIN_COOKIE" "$WEB_ORIGIN/api/v1/auth/me")"
[ "$status" = "403" ] || fail "admin pre-MFA gate returned HTTP $status, expected 403"
[ "$(jq -r '.error.code // empty' "$TMP/admin-pre-mfa.json")" = "MFA_REQUIRED" ] \
  || fail "admin pre-MFA gate did not return MFA_REQUIRED"
ADMIN_PASSWORD="$LOCAL_SEED_ADMIN_PASSWORD" node -e \
  'process.stdout.write(JSON.stringify({password: process.env.ADMIN_PASSWORD, method: "totp"}))' \
  > "$TMP/admin-mfa-enable-payload.json"
status="$(bff_status "$TMP/admin-mfa-enable.json" -b "$ADMIN_COOKIE" -c "$ADMIN_COOKIE" \
  -X POST "$WEB_ORIGIN/api/auth/two-factor/enable" \
  -H 'content-type: application/json' -H "origin: $WEB_ORIGIN" -H 'sec-fetch-site: same-origin' \
  --data-binary @"$TMP/admin-mfa-enable-payload.json")"
rm -f "$TMP/admin-mfa-enable-payload.json"
chmod 600 "$TMP/admin-mfa-enable.json" 2>/dev/null || true
[ "$status" = "200" ] || { rm -f "$TMP/admin-mfa-enable.json"; fail "admin MFA enrollment returned HTTP $status"; }
totp_code="$(node "$ROOT/scripts/local/totp.mjs" "$TMP/admin-mfa-enable.json" 2>/dev/null || true)"
rm -f "$TMP/admin-mfa-enable.json"
[[ "$totp_code" =~ ^[0-9]{6}$ ]] || fail "admin MFA enrollment did not return a usable TOTP code"
ADMIN_TOTP_CODE="$totp_code" node -e \
  'process.stdout.write(JSON.stringify({code: process.env.ADMIN_TOTP_CODE, trustDevice: false}))' \
  > "$TMP/admin-mfa-verify-payload.json"
totp_code=""
status="$(bff_status "$TMP/admin-mfa-verify.json" -b "$ADMIN_COOKIE" -c "$ADMIN_COOKIE" \
  -X POST "$WEB_ORIGIN/api/auth/two-factor/verify-totp" \
  -H 'content-type: application/json' -H "origin: $WEB_ORIGIN" -H 'sec-fetch-site: same-origin' \
  --data-binary @"$TMP/admin-mfa-verify-payload.json")"
rm -f "$TMP/admin-mfa-verify-payload.json" "$TMP/admin-mfa-verify.json"
[ "$status" = "200" ] || fail "admin TOTP verification returned HTTP $status"
status="$(bff_status "$TMP/admin-me.json" -b "$ADMIN_COOKIE" "$WEB_ORIGIN/api/v1/auth/me")"
[ "$status" = "200" ] || fail "admin /auth/me returned HTTP $status after MFA"
jq -e --arg email "$LOCAL_SEED_ADMIN_EMAIL" '.data.user.email == $email' "$TMP/admin-me.json" >/dev/null \
  || fail "admin /auth/me returned unexpected identity"
jq -e '
  [ "conversations.admin_read", "conversations.takeover", "conversations.reassign",
    "conversations.return_to_ai", "conversations.admin_reply", "conversations.assign_unit",
    "monitoring.read", "audit.read", "users.read" ] as $needed |
  .data.permissions as $have |
  $needed | all(. as $p | ($have | index($p) != null))
' "$TMP/admin-me.json" >/dev/null \
  || fail "admin /auth/me lacks required DLV-08/09 permissions"
ADMIN_USER_ID="$(psql_scalar "SELECT id FROM users WHERE lower(email) = lower('$LOCAL_SEED_ADMIN_EMAIL') AND deleted_at IS NULL")"
[[ "$ADMIN_USER_ID" =~ ^[0-9a-f-]{36}$ ]] || fail "seeded local admin application user is missing"
evidence "admin_mfa_enroll=ok"
evidence "admin_permissions=ok"
pass "local admin enrolls TOTP and has takeover/admin/monitoring permissions"

LOCAL_SEED_STAFF_EMAIL="$LOCAL_SEED_STAFF_EMAIL" LOCAL_SEED_STAFF_PASSWORD="$LOCAL_SEED_STAFF_PASSWORD" node -e \
  'process.stdout.write(JSON.stringify({email: process.env.LOCAL_SEED_STAFF_EMAIL, password: process.env.LOCAL_SEED_STAFF_PASSWORD}))' \
  > "$TMP/staff-signin-payload.json"
status="$(bff_status "$TMP/staff-signin.json" -c "$STAFF_COOKIE" \
  -X POST "$WEB_ORIGIN/api/auth/sign-in/email" \
  -H 'content-type: application/json' -H "origin: $WEB_ORIGIN" -H 'sec-fetch-site: same-origin' \
  --data-binary @"$TMP/staff-signin-payload.json")"
rm -f "$TMP/staff-signin-payload.json"
[ "$status" = "200" ] || fail "local staff sign-in returned HTTP $status"
status="$(bff_status "$TMP/staff-me.json" -b "$STAFF_COOKIE" "$WEB_ORIGIN/api/v1/auth/me")"
[ "$status" = "200" ] || fail "local staff /auth/me returned HTTP $status"
pass "local authorized_staff sign-in succeeds"

# 3. Web-channel AI -> human -> web staff reply (delivery null) -> AI.
status="$(bff_status "$TMP/web-conversation.json" -b "$STAFF_COOKIE" \
  -X POST "$WEB_ORIGIN/api/v1/conversations" \
  -H 'content-type: application/json' -H "origin: $WEB_ORIGIN" -H 'sec-fetch-site: same-origin' \
  --data '{"education_unit_id":"'"$UNIT_ID"'","title":"Admin takeover acceptance web"}')"
[ "$status" = "201" ] || fail "create web conversation returned HTTP $status"
WEB_CONV_ID="$(jq -r '.data.id // empty' "$TMP/web-conversation.json")"
[[ "$WEB_CONV_ID" =~ ^[0-9a-f-]{36}$ ]] || fail "create web conversation returned no UUID"

status="$(bff_status "$TMP/web-takeover.json" -b "$ADMIN_COOKIE" \
  -X POST "$WEB_ORIGIN/api/v1/admin/conversations/$WEB_CONV_ID/takeover" \
  -H 'content-type: application/json' -H "origin: $WEB_ORIGIN" -H 'sec-fetch-site: same-origin' \
  -H 'Idempotency-Key: acceptance-admin-taking-web-1' \
  --data '{"expected_handling_revision":1}')"
[ "$status" = "200" ] || fail "web takeover returned HTTP $status: $(jq -c '.error // {}' "$TMP/web-takeover.json")"
jq -e --arg uid "$ADMIN_USER_ID" '
  .data.handling_mode == "human" and .data.assigned_user_id == $uid and
  .data.handling_revision == 2 and .data.changed == true
' "$TMP/web-takeover.json" >/dev/null || fail "web takeover response semantics drifted"

status="$(bff_status "$TMP/web-reply.json" -b "$ADMIN_COOKIE" \
  -X POST "$WEB_ORIGIN/api/v1/admin/conversations/$WEB_CONV_ID/messages" \
  -H 'content-type: application/json' -H "origin: $WEB_ORIGIN" -H 'sec-fetch-site: same-origin' \
  -H 'Idempotency-Key: acceptance-admin-web-reply-1' \
  --data '{"message":"Balasan web admin acceptance"}')"
[ "$status" = "201" ] || fail "web staff reply returned HTTP $status: $(jq -c '.error // {}' "$TMP/web-reply.json")"
WEB_REPLY_ID="$(jq -r '.data.id // empty' "$TMP/web-reply.json")"
[[ "$WEB_REPLY_ID" =~ ^[0-9a-f-]{36}$ ]] || fail "web staff reply returned no message UUID"
jq -e '
  .data.sender_type == "admin" and
  .data.status == "sent" and
  (.data | has("delivery")) and .data.delivery == null
' "$TMP/web-reply.json" >/dev/null || fail "web staff reply response semantics drifted"
[ "$(psql_scalar "SELECT count(*) FROM messages WHERE id = '$WEB_REPLY_ID' AND sender_type = 'admin' AND sender_user_id = '$ADMIN_USER_ID' AND status = 'sent'")" = "1" ] \
  || fail "web staff reply sender/status was not persisted as admin sent"
[ "$(psql_scalar "SELECT count(*) FROM message_outbox WHERE message_id = '$WEB_REPLY_ID'")" = "0" ] \
  || fail "web staff reply created a WAHA outbox row"

bff_status "$TMP/web-reply-replay.json" -D "$TMP/web-reply-replay.headers" -b "$ADMIN_COOKIE" \
  -X POST "$WEB_ORIGIN/api/v1/admin/conversations/$WEB_CONV_ID/messages" \
  -H 'content-type: application/json' -H "origin: $WEB_ORIGIN" -H 'sec-fetch-site: same-origin' \
  -H 'Idempotency-Key: acceptance-admin-web-reply-1' \
  --data '{"message":"Balasan web admin acceptance"}' >/dev/null
grep -qi '^x-idempotency-replay: *true' "$TMP/web-reply-replay.headers" \
  || fail "web staff reply idempotent replay header missing"
[ "$(psql_scalar "SELECT count(*) FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE c.id = '$WEB_CONV_ID' AND m.sender_type = 'admin' AND m.content = 'Balasan web admin acceptance'")" = "1" ] \
  || fail "web staff reply replay created a duplicate message"

status="$(bff_status "$TMP/web-return.json" -b "$ADMIN_COOKIE" \
  -X POST "$WEB_ORIGIN/api/v1/admin/conversations/$WEB_CONV_ID/return-to-ai" \
  -H 'content-type: application/json' -H "origin: $WEB_ORIGIN" -H 'sec-fetch-site: same-origin' \
  -H 'Idempotency-Key: acceptance-admin-return-web-1' \
  --data '{"expected_handling_revision":2}')"
[ "$status" = "200" ] || fail "web return-to-ai returned HTTP $status: $(jq -c '.error // {}' "$TMP/web-return.json")"
jq -e '
  .data.handling_mode == "ai" and (.data | has("assigned_user_id")) and
  .data.assigned_user_id == null and .data.handling_revision == 3
' "$TMP/web-return.json" >/dev/null || fail "web return-to-ai response semantics drifted"
evidence "web_human_flow=ok"
evidence "web_staff_reply_delivery=null"
pass "web AI -> human takeover -> staff reply delivery null with replay -> return-to-ai"

# 4. Unresolved WAHA conversation fixture + deterministic AI reply.
control_reset
emit_session evt-admin-session-working-2 WORKING
emit_assert accepted
outbound_before="$(outbound_count)"
emit_message evt-admin-waha-1 wamid-admin-waha-1 "Halo admin waha awal"
emit_assert accepted
WAHA_CONV_ID="$(wait_sql_nonempty "unresolved WAHA conversation persisted" 15 \
  "SELECT c.id FROM conversations c JOIN contacts ct ON ct.id = c.contact_id JOIN channels ch ON ch.id = c.channel_id WHERE ch.key = 'whatsapp' AND ct.provider_address = '$WAHA_CONTACT' AND c.education_unit_id IS NULL ORDER BY c.created_at DESC LIMIT 1")"
[[ "$WAHA_CONV_ID" =~ ^[0-9a-f-]{36}$ ]] || fail "unresolved WAHA conversation ID is invalid"
[ "$(psql_scalar "SELECT education_unit_id IS NULL FROM conversations WHERE id = '$WAHA_CONV_ID'")" = "t" ] \
  || fail "WAHA fixture conversation is not unresolved (education_unit_id NULL)"
[ "$(psql_scalar "SELECT handling_mode FROM conversations WHERE id = '$WAHA_CONV_ID'")" = "ai" ] \
  || fail "new WAHA fixture conversation is not AI mode"
wait_outbound_content "WAHA unresolved fixture AI reply" "Jawaban deterministic untuk: Halo admin waha awal" 40
[ "$(outbound_count)" = "$((outbound_before + 1))" ] \
  || fail "WAHA unresolved fixture did not create exactly one AI reply"
evidence "waha_unresolved_conversation=ok"
pass "unresolved-unit WAHA conversation fixture reaches deterministic AI reply"

# 5. Human-mode inbound WAHA fixture: SQL fixture flips the deterministic
# conversation to human mode assigned to the seeded admin. This tests worker
# skip semantics only; production transitions use the admin API.
psql_exec <<SQL
UPDATE conversations
SET education_unit_id = '$UNIT_ID',
    handling_mode = 'human',
    assigned_user_id = '$ADMIN_USER_ID',
    handling_revision = handling_revision + 1
WHERE id = '$WAHA_CONV_ID' AND handling_mode = 'ai';
SQL
[ "$(psql_scalar "SELECT handling_mode || '/' || assigned_user_id || '/' || handling_revision FROM conversations WHERE id = '$WAHA_CONV_ID'")" = "human/$ADMIN_USER_ID/2" ] \
  || fail "human-mode WAHA fixture update did not apply cleanly"
runs_before="$(psql_scalar "SELECT count(*) FROM agent_runs")"
outbox_before="$(psql_scalar "SELECT count(*) FROM message_outbox")"
outbound_before_human="$(outbound_count)"
emit_message evt-admin-waha-human-1 wamid-admin-waha-human-1 "Halo human mode admin"
emit_assert accepted
wait_sql_for "human-mode WAHA inbound job skipped" "skipped/HUMAN_MODE" 20 \
  "SELECT j.status || '/' || COALESCE(j.skip_reason, '') FROM whatsapp_inbound_jobs j JOIN messages m ON m.id = j.message_id WHERE m.provider_message_id = 'wamid-admin-waha-human-1' ORDER BY j.created_at DESC LIMIT 1"
[ "$(psql_scalar "SELECT count(*) FROM messages WHERE provider_message_id = 'wamid-admin-waha-human-1' AND content = 'Halo human mode admin' AND sender_type = 'contact'")" = "1" ] \
  || fail "human-mode WAHA inbound message was not persisted"
sleep 2
[ "$(psql_scalar "SELECT count(*) FROM agent_runs")" = "$runs_before" ] \
  || fail "human-mode WAHA inbound created an AI run"
[ "$(psql_scalar "SELECT count(*) FROM message_outbox")" = "$outbox_before" ] \
  || fail "human-mode WAHA inbound created an outbox row"
[ "$(outbound_count)" = "$outbound_before_human" ] \
  || fail "human-mode WAHA inbound triggered an AI reply"
evidence "waha_human_mode_inbound_skip=ok"
pass "human-mode WAHA inbound persisted with job skipped and no AI run/outbox/reply"

# 6. WAHA human mode staff reply -> outbox -> fake WAHA send + ACK -> replay;
# then return-to-AI and confirm a new inbound produces exactly one AI reply.
outbound_requests_before="$(harness_state | jq -r '.outbound.requests')"
status="$(bff_status "$TMP/waha-reply.json" -b "$ADMIN_COOKIE" \
  -X POST "$WEB_ORIGIN/api/v1/admin/conversations/$WAHA_CONV_ID/messages" \
  -H 'content-type: application/json' -H "origin: $WEB_ORIGIN" -H 'sec-fetch-site: same-origin' \
  -H 'Idempotency-Key: acceptance-admin-wa-reply-1' \
  --data '{"message":"Balasan WhatsApp admin acceptance"}')"
[ "$status" = "201" ] || fail "WhatsApp staff reply returned HTTP $status: $(jq -c '.error // {}' "$TMP/waha-reply.json")"
WA_REPLY_ID="$(jq -r '.data.id // empty' "$TMP/waha-reply.json")"
[[ "$WA_REPLY_ID" =~ ^[0-9a-f-]{36}$ ]] || fail "WhatsApp staff reply returned no message UUID"
jq -e '.data.sender_type == "admin"' "$TMP/waha-reply.json" >/dev/null \
  || fail "WhatsApp staff reply response sender drifted"
[ "$(psql_scalar "SELECT count(*) FROM messages WHERE id = '$WA_REPLY_ID' AND sender_type = 'admin' AND sender_user_id = '$ADMIN_USER_ID'")" = "1" ] \
  || fail "WhatsApp staff reply was not persisted with admin sender_user_id"
wait_sql_for "WhatsApp staff reply outbox sent" "sent" 25 \
  "SELECT o.status FROM message_outbox o WHERE o.message_id = '$WA_REPLY_ID'"
wait_sql_for "WhatsApp staff reply delivery accepted" "accepted" 25 \
  "SELECT d.status FROM message_deliveries d JOIN message_outbox o ON o.id = d.outbox_id WHERE o.message_id = '$WA_REPLY_ID' ORDER BY d.attempted_at DESC, d.id DESC LIMIT 1"
wait_harness_requests "harness observed one WhatsApp staff send" "$((outbound_requests_before + 1))" 15
PROVIDER_ID="$(harness_state | jq -r '.outboundCalls[-1].providerMessageId // empty')"
[[ "$PROVIDER_ID" =~ ^[A-Za-z0-9._:-]+$ ]] || fail "harness did not report provider ID for staff reply"
[ "$(psql_scalar "SELECT count(*) FROM message_deliveries WHERE provider_message_id = '$PROVIDER_ID' AND status = 'accepted'")" = "1" ] \
  || fail "staff reply delivery provider ID mismatch"
emit_ack evt-admin-waha-ack-device "$PROVIDER_ID" DEVICE
emit_assert accepted
wait_sql_for "WhatsApp staff reply DEVICE ACK delivered" "delivered" 15 \
  "SELECT d.status FROM message_deliveries d JOIN message_outbox o ON o.id = d.outbox_id WHERE o.message_id = '$WA_REPLY_ID' ORDER BY d.attempted_at DESC, d.id DESC LIMIT 1"

bff_status "$TMP/waha-reply-replay.json" -D "$TMP/waha-reply-replay.headers" -b "$ADMIN_COOKIE" \
  -X POST "$WEB_ORIGIN/api/v1/admin/conversations/$WAHA_CONV_ID/messages" \
  -H 'content-type: application/json' -H "origin: $WEB_ORIGIN" -H 'sec-fetch-site: same-origin' \
  -H 'Idempotency-Key: acceptance-admin-wa-reply-1' \
  --data '{"message":"Balasan WhatsApp admin acceptance"}' >/dev/null
grep -qi '^x-idempotency-replay: *true' "$TMP/waha-reply-replay.headers" \
  || fail "WhatsApp staff reply idempotent replay header missing"
[ "$(psql_scalar "SELECT count(*) FROM message_outbox o JOIN messages m ON m.id = o.message_id WHERE m.conversation_id = '$WAHA_CONV_ID' AND m.content = 'Balasan WhatsApp admin acceptance'")" = "1" ] \
  || fail "WhatsApp staff reply replay created a duplicate outbox row"

status="$(bff_status "$TMP/waha-return.json" -b "$ADMIN_COOKIE" \
  -X POST "$WEB_ORIGIN/api/v1/admin/conversations/$WAHA_CONV_ID/return-to-ai" \
  -H 'content-type: application/json' -H "origin: $WEB_ORIGIN" -H 'sec-fetch-site: same-origin' \
  -H 'Idempotency-Key: acceptance-admin-return-wa-1' \
  --data '{"expected_handling_revision":2}')"
[ "$status" = "200" ] || fail "WAHA return-to-ai returned HTTP $status: $(jq -c '.error // {}' "$TMP/waha-return.json")"
jq -e '
  .data.handling_mode == "ai" and (.data | has("assigned_user_id")) and
  .data.assigned_user_id == null and .data.handling_revision == 3
' "$TMP/waha-return.json" >/dev/null || fail "WAHA return-to-ai response semantics drifted"
outbound_before_return="$(outbound_count)"
runs_before_return="$(psql_scalar "SELECT count(*) FROM agent_runs")"
sleep 1
[ "$(outbound_count)" = "$outbound_before_return" ] || fail "return-to-ai replayed an old message"
[ "$(psql_scalar "SELECT count(*) FROM agent_runs")" = "$runs_before_return" ] || fail "return-to-ai created an old-message AI run"
emit_message evt-admin-waha-after-return wamid-admin-waha-after-return "Halo setelah kembali ai"
emit_assert accepted
wait_outbound_content "WAHA post-return AI reply" "Jawaban deterministic untuk: Halo setelah kembali ai" 40
[ "$(outbound_count)" = "$((outbound_before_return + 1))" ] \
  || fail "post-return WAHA inbound did not create exactly one AI reply"
evidence "waha_staff_reply_outbox=ok"
evidence "waha_return_to_ai=ok"
pass "WAHA human staff reply/outbox/ACK, idempotent replay, return-to-AI, and new AI reply"

# 7. Monitoring snapshot: healthy, stale (cached observation backdated),
# partial (Redis down), degraded (WAHA disconnected).
channel_before="$(psql_scalar "SELECT extract(epoch FROM updated_at)::text FROM channels WHERE key = 'whatsapp'")"
emit_session evt-admin-session-working-3 WORKING
emit_assert accepted
wait_sql_for "whatsapp channel refreshed active before monitoring snapshot" "active/refreshed" 15 \
  "SELECT status || '/' || CASE WHEN extract(epoch FROM updated_at) > $channel_before THEN 'refreshed' ELSE 'unchanged' END FROM channels WHERE key = 'whatsapp'"
status="$(bff_status "$TMP/snapshot-ok.json" -b "$ADMIN_COOKIE" \
  "$WEB_ORIGIN/api/v1/admin/monitoring/snapshot")"
[ "$status" = "200" ] || fail "monitoring snapshot returned HTTP $status"
jq -e --argjson stale "$MONITORING_WAHA_STALE_SECONDS" '
  .data.status == "ok" and
  .data.components.postgres.status == "ok" and
  .data.components.redis.status == "ok" and
  .data.components.waha.status == "ok" and
  .data.components.waha.session_status == "connected" and
  .data.components.waha.stale_after_seconds == $stale and
  .data.components.embedding.status == "disabled" and
  .data.components.embedding.enabled == false and
  .data.components.embedding.mode == "fts_only"
' "$TMP/snapshot-ok.json" >/dev/null || fail "healthy monitoring snapshot shape/semantics drifted"
assert_no_secrets_in_file "$TMP/snapshot-ok.json" "monitoring snapshot"
evidence "monitoring_snapshot_ok=ok"

# Stale fixture: backdate only the local channels observation timestamp while
# keeping the channel active; bypass the updated_at trigger in this test DB.
psql_exec <<'SQL'
BEGIN;
SET LOCAL session_replication_role = replica;
UPDATE channels
SET updated_at = now() - interval '1 hour'
WHERE key = 'whatsapp' AND type = 'whatsapp' AND provider = 'waha';
COMMIT;
SQL
status="$(bff_status "$TMP/snapshot-stale.json" -b "$ADMIN_COOKIE" \
  "$WEB_ORIGIN/api/v1/admin/monitoring/snapshot")"
[ "$status" = "200" ] || fail "stale monitoring snapshot returned HTTP $status"
jq -e --argjson stale "$MONITORING_WAHA_STALE_SECONDS" '
  .data.components.waha.status == "stale" and
  .data.components.waha.stale_after_seconds == $stale and
  .data.components.embedding.status == "disabled"
' "$TMP/snapshot-stale.json" >/dev/null || fail "stale monitoring snapshot semantics drifted"
stale_channel_before="$(psql_scalar "SELECT extract(epoch FROM updated_at)::text FROM channels WHERE key = 'whatsapp'")"
emit_session evt-admin-session-working-3b WORKING
emit_assert accepted
wait_sql_for "whatsapp channel refreshed after stale fixture" "active/refreshed" 15 \
  "SELECT status || '/' || CASE WHEN extract(epoch FROM updated_at) > $stale_channel_before THEN 'refreshed' ELSE 'unchanged' END FROM channels WHERE key = 'whatsapp'"
evidence "monitoring_snapshot_stale=ok"

"${COMPOSE[@]}" stop redis >/dev/null
REDIS_STOPPED=1
status="$(bff_status "$TMP/snapshot-partial.json" -b "$ADMIN_COOKIE" \
  "$WEB_ORIGIN/api/v1/admin/monitoring/snapshot")"
# Redis is stopped: auth-first canonical readiness must remain 200.
wait_http "$API_ORIGIN/health/ready" "API /health/ready while Redis stopped"
curl -fsS "$API_ORIGIN/health/ready" | jq -e '.status == "ready"' >/dev/null \
  || fail "API /health/ready body drifted while Redis stopped"
wait_http "$WEB_ORIGIN/api/health/ready" "web /api/health/ready while Redis stopped"
curl -fsS "$WEB_ORIGIN/api/health/ready" | jq -e '. == {"status":"ok"}' >/dev/null \
  || fail "web /api/health/ready body drifted while Redis stopped"
evidence "readiness_while_redis_stopped=ok"
"${COMPOSE[@]}" start redis >/dev/null
REDIS_STOPPED=0
wait_service_healthy redis
[ "$status" = "200" ] || fail "partial monitoring snapshot returned HTTP $status"
jq -e --argjson stale "$MONITORING_WAHA_STALE_SECONDS" '
  .data.status == "partial" and
  .data.components.redis.status == "unavailable" and
  .data.components.waha.stale_after_seconds == $stale and
  .data.components.embedding.status == "disabled"
' "$TMP/snapshot-partial.json" >/dev/null || fail "partial monitoring snapshot semantics drifted"
wait_http "$API_ORIGIN/health/ready" "API readiness after Redis restore"
evidence "monitoring_snapshot_partial=ok"

emit_session evt-admin-session-stop-1 STOPPED
emit_assert accepted
wait_sql_for "whatsapp channel disconnected before degraded snapshot" "disconnected" 15 \
  "SELECT status FROM channels WHERE key = 'whatsapp'"
status="$(bff_status "$TMP/snapshot-degraded.json" -b "$ADMIN_COOKIE" \
  "$WEB_ORIGIN/api/v1/admin/monitoring/snapshot")"
[ "$status" = "200" ] || fail "degraded monitoring snapshot returned HTTP $status"
jq -e --argjson stale "$MONITORING_WAHA_STALE_SECONDS" '
  .data.status == "degraded" and
  .data.components.waha.status == "degraded" and
  .data.components.waha.session_status == "disconnected" and
  .data.components.waha.stale_after_seconds == $stale and
  .data.components.embedding.status == "disabled"
' "$TMP/snapshot-degraded.json" >/dev/null || fail "degraded monitoring snapshot semantics drifted"
emit_session evt-admin-session-working-4 WORKING
emit_assert accepted
wait_sql_for "whatsapp channel active after monitoring restore" "active" 15 \
  "SELECT status FROM channels WHERE key = 'whatsapp'"
evidence "monitoring_snapshot_degraded=ok"
pass "monitoring snapshot healthy, partial on Redis outage, degraded on WAHA disconnect, embedding OFF/FTS-only"

# 8. Secret/content log scan and guards.
"${COMPOSE[@]}" logs --no-color > "$TMP/logs"
[ -s "$TMP/logs" ] || fail "compose logs are empty"
assert_no_secrets_in_file "$TMP/logs" "service logs"
assert_no_message_markers_in_file "$TMP/logs" "service logs"
assert_no_secrets_in_file "$TMP/admin-me.json" "admin /auth/me response"
if [ -n "$EVIDENCE_DIR" ]; then
  cp "$TMP/logs" "$EVIDENCE_DIR/takeover-admin-service-logs.txt"
fi
evidence "secret_log_leak=false"
evidence "message_content_log_leak=false"
pass "service logs contain no asserted secrets or fixture message content"

for name in "${LEGACY_CONTAINERS[@]}"; do
  after="$(legacy_state "$name")"
  [ "$after" = "${LEGACY_BEFORE[$name]}" ] \
    || fail "legacy container $name changed state: '${LEGACY_BEFORE[$name]}' -> '$after'"
done
if docker volume inspect "$WAHA_SESSION_VOLUME" >/dev/null 2>&1; then
  fail "deterministic admin acceptance unexpectedly created optional real-WAHA volume"
fi
pass "legacy containers unchanged and optional real-WAHA session volume absent"

evidence "takeover-admin=passed"
echo "PASS: deterministic takeover/admin/monitoring acceptance (test-only override; no live provider)"
