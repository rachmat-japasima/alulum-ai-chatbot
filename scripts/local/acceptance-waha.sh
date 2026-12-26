#!/usr/bin/env bash
# Test-only deterministic WAHA acceptance. Explicit override only:
#   deployments/compose/docker-compose.yml + docker-compose.waha-test.yml
# No live WAHA/provider, no host port changes, no default stack changes.
# Requires the integrated Anvil DLV-07 binary services/api/cmd/whatsapp-worker.
# Stops preserving named volumes unless KEEP=1. ACCEPT_RESET=1 resets only the
# four project-owned core volumes through guarded symbol checks first.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

ENV_FILE="$ROOT/.env.local"
PROJECT=alulum-local-core
KEEP="${KEEP:-0}"
ACCEPT_RESET="${ACCEPT_RESET:-0}"
EVIDENCE_DIR="${EVIDENCE_DIR:-}"
CONTROL_URL="http://127.0.0.1:18081"
CONTROL_TOKEN=""
PROJECT_VOLUMES=(alulum-local-core-pgdata alulum-local-core-redisdata alulum-local-core-agentdata alulum-local-core-knowledgedata)
WAHA_SESSION_VOLUME=alulum-local-core-wahasessiondata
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
FIXTURE_MARKERS=(
  "Halo"
  "Halo terminal"
  "Pesan retry"
  "Pesan timeout"
  "Apa syarat PPDB?"
  "Jawaban deterministic untuk:"
  "Berdasarkan sumber resmi"
  "waha-knowledge-published-token"
  "waha-knowledge-unpublished-token"
  "waha-knowledge-archived-token"
  "waha-knowledge-future-token"
  "waha-knowledge-expired-token"
)
PUBLISHED_TOKEN="waha-knowledge-published-token"
UNPUBLISHED_TOKEN="waha-knowledge-unpublished-token"
ARCHIVED_TOKEN="waha-knowledge-archived-token"
FUTURE_TOKEN="waha-knowledge-future-token"
EXPIRED_TOKEN="waha-knowledge-expired-token"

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
    printf '%s\n' "$1" >> "$EVIDENCE_DIR/waha.txt"
  fi
}

legacy_state() {
  docker ps -a --filter "name=^/$1$" --format '{{.State}}' 2>/dev/null || true
}

cleanup() {
  local code=$?
  if [ "$KEEP" != "1" ]; then
    "${COMPOSE[@]}" down --remove-orphans >/dev/null 2>&1 || true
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

harness_state() {
  curl -fsS -H "X-WAHA-Control-Token: $CONTROL_TOKEN" "$CONTROL_URL/__control/state"
}

state_num() {
  harness_state | jq -r "$1"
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
  jq -e '.ok == true' "$TMP/emit.json" >/dev/null || fail "harness emit reported WEBHOOK_DELIVERY_FAILED"
  [ "$(jq -r '.httpStatus // 0' "$TMP/emit.json")" = "200" ] \
    || fail "harness emit webhook HTTP status was $(jq -r '.httpStatus // 0' "$TMP/emit.json")"
}

emit_assert() {
  local expected=$1
  local result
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

emit_ack() {
  local event_id=$1 provider_id=$2 ack_name=$3
  jq -nc --arg eventId "$event_id" --arg session "$WAHA_SESSION" \
    --arg providerMessageId "$provider_id" --arg ackName "$ack_name" \
    '{fixture:"message.ack",eventId:$eventId,session:$session,providerMessageId:$providerMessageId,ackName:$ackName}' \
    > "$TMP/emit-payload.json"
  chmod 600 "$TMP/emit-payload.json"
  harness_emit "$TMP/emit-payload.json"
}

emit_message() {
  local event_id=$1 provider_id=$2 body=$3
  local from="${4:-628111111111@c.us}"
  # Deterministic fixture mirrors real WAHA GOWS inbound shape: payload.to is null.
  jq -nc --arg eventId "$event_id" --arg session "$WAHA_SESSION" \
    --arg providerMessageId "$provider_id" --arg from "$from" \
    --arg body "$body" \
    '{fixture:"message",eventId:$eventId,session:$session,providerMessageId:$providerMessageId,from:$from,timestamp:1700000000,fromMe:false,body:$body}' \
    > "$TMP/emit-payload.json"
  chmod 600 "$TMP/emit-payload.json"
  harness_emit "$TMP/emit-payload.json"
}

outbound_count() {
  psql_scalar "SELECT count(*) FROM messages m JOIN channels ch ON ch.id = m.channel_id WHERE ch.key = 'whatsapp' AND m.direction = 'outbound'"
}

latest_outbound_content() {
  psql_scalar "SELECT content FROM messages m JOIN channels ch ON ch.id = m.channel_id WHERE ch.key = 'whatsapp' AND m.direction = 'outbound' ORDER BY m.created_at DESC, m.id DESC LIMIT 1"
}

wait_new_outbound() {
  local label=$1 before=$2 expected=$3 tries=${4:-40}
  local i count content=""
  for i in $(seq 1 "$tries"); do
    count="$(outbound_count)"
    if [ "${count:-0}" -ge $((before + 1)) ]; then
      content="$(latest_outbound_content)"
      if [[ "$content" == *"$expected"* ]]; then
        pass "$label"
        return 0
      fi
    fi
    sleep 1
  done
  fail "$label: no expected outbound reply after ${tries}s (count=${count:-0}, before=$before)"
}

delivery_status_for() {
  psql_scalar "SELECT d.status FROM message_deliveries d WHERE d.provider_message_id = '$1' ORDER BY d.attempted_at DESC, d.id DESC LIMIT 1"
}

outbound_message_status_for() {
  psql_scalar "SELECT m.status FROM messages m JOIN message_outbox o ON o.message_id = m.id JOIN message_deliveries d ON d.outbox_id = o.id WHERE d.provider_message_id = '$1' ORDER BY d.attempted_at DESC, d.id DESC LIMIT 1"
}

assert_delivery_state() {
  local provider_id=$1 delivery=$2 message=$3 context=$4
  [ "$(delivery_status_for "$provider_id")" = "$delivery" ] \
    || fail "$context: delivery status is $(delivery_status_for "$provider_id"), expected $delivery"
  [ "$(outbound_message_status_for "$provider_id")" = "$message" ] \
    || fail "$context: outbound message status is $(outbound_message_status_for "$provider_id"), expected $message"
}

scan_file_for_secrets_and_markers() {
  local file=$1 label=$2 name value marker
  for name in WAHA_API_KEY WAHA_CONTROL_TOKEN WAHA_WEBHOOK_SECRET; do
    value="${!name:-}"
    [ -n "$value" ] || continue
    if grep -Fq -- "$value" "$file"; then
      fail "$label leaks $name"
    fi
  done
  for marker in "${FIXTURE_MARKERS[@]}"; do
    if grep -Fq -- "$marker" "$file"; then
      fail "$label leaks fixture message text marker"
    fi
  done
}

[ -f "$ENV_FILE" ] || fail "missing .env.local; run 'make local-config'"
[ -f "$ROOT/services/api/cmd/whatsapp-worker/main.go" ] \
  || fail "deterministic WAHA acceptance requires integrated services/api/cmd/whatsapp-worker (Anvil DLV-07); not runnable on this base"

set -a
# shellcheck disable=SC1090
. "$ENV_FILE"
set +a

POSTGRES_USER="${POSTGRES_USER:-alulum}"
POSTGRES_DB="${POSTGRES_DB:-alulum}"
WAHA_SESSION="${WAHA_SESSION:-default}"
[ -n "${WAHA_API_KEY:-}" ] || fail "WAHA_API_KEY is missing from .env.local; run make local-config"
[ -n "${WAHA_WEBHOOK_SECRET:-}" ] || fail "WAHA_WEBHOOK_SECRET is missing from .env.local; run make local-config"
[ -n "${WAHA_CONTROL_TOKEN:-}" ] || fail "WAHA_CONTROL_TOKEN is missing from .env.local; run make local-config"
CONTROL_TOKEN="$WAHA_CONTROL_TOKEN"

if [ -n "$EVIDENCE_DIR" ]; then
  mkdir -p "$EVIDENCE_DIR"
  : > "$EVIDENCE_DIR/waha.txt"
  printf 'waha_acceptance=started\n' >> "$EVIDENCE_DIR/waha.txt"
fi

for name in "${LEGACY_CONTAINERS[@]}"; do
  LEGACY_BEFORE["$name"]="$(legacy_state "$name")"
done

if docker volume inspect "$WAHA_SESSION_VOLUME" >/dev/null 2>&1; then
  fail "optional real-WAHA volume $WAHA_SESSION_VOLUME exists; deterministic acceptance requires it absent"
fi
pass "optional real-WAHA session volume absent"

"${COMPOSE[@]}" config --quiet || fail "WAHA test compose config is invalid"
jq -e --arg script "$ROOT/services/api/test/e2e/deterministic_adk.py" --arg contracts "$ROOT/packages/contracts" '
  . as $root |
  .name == "alulum-local-core" and
  (.volumes | length == 4) and
  ((.volumes | has("wahasessiondata")) | not) and
  ((.services | has("waha-real")) | not) and
  (.services["agent-runtime"].command | index("/test-e2e/deterministic_adk.py") != null) and
  (.services["agent-runtime"].environment.AGENT_CONTRACTS_DIR == "/contracts") and
  (.services["agent-runtime"].environment.PYTHONPATH == "/app") and
  (.services["agent-runtime"].environment.E2E_ADK_HOST == "0.0.0.0") and
  (.services["agent-runtime"].environment.E2E_ADK_PORT == "8081") and
  (.services["agent-runtime"].environment.AGENT_LLM_API_KEY == "deterministic-unused") and
  ((.services["agent-runtime"].ports // []) | length == 0) and
  ((.services["agent-runtime"].volumes // []) | any(.type == "bind" and .source == $script and .target == "/test-e2e/deterministic_adk.py" and .read_only == true)) and
  ((.services["agent-runtime"].volumes // []) | any(.type == "bind" and .source == $contracts and .target == "/contracts" and .read_only == true)) and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_OWNER == "local-core-whatsapp-worker") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_BATCH == "5") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_INTERVAL == "1s") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_LEASE == "10s") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_RETRY_INTERVAL == "1s") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_SHUTDOWN_TIMEOUT == "5s") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_MAX_ATTEMPTS == "5") and
  (.services["whatsapp-worker"].environment.WAHA_HTTP_TIMEOUT == "2s") and
  (.services["whatsapp-worker"].stop_grace_period == "30s") and
  ((.services["agent-runtime"].healthcheck.test | tostring) | contains("/health/ready")) and
  (.services["whatsapp-worker"].environment.AGENT_RUNTIME_URL == "http://agent-runtime:8081") and
  (.services["whatsapp-worker"].environment.DATABASE_URL != "") and
  (.services["whatsapp-worker"].environment.AGENT_RUNTIME_SERVICE_TOKEN != "") and
  (.services["whatsapp-worker"].environment.AGENT_GO_INTERNAL_TOKEN != "") and
  ((.services["whatsapp-worker"].ports // []) | length == 0) and
  ((.services["whatsapp-worker"].environment | has("WAHA_WEBHOOK_SECRET")) | not) and
  (.services.api.environment.WAHA_WEBHOOK_SECRET != "") and
  (.services.api.environment.MONITORING_QUEUE_AGE_WARN_SECONDS != "") and
  (.services.api.environment.MONITORING_WAHA_STALE_SECONDS != "") and
  ((.services.api.environment | has("WAHA_API_KEY")) | not) and
  ((.services.web.environment | with_entries(select(.key | startswith("WAHA_"))) | length) == 0) and
  (.services["waha-harness"].ports[0].host_ip == "127.0.0.1") and
  (.services["waha-harness"].ports[0].published == "18081") and
  ((.services["waha-harness"].ports | length == 1)) and
  (.services["waha-harness"].environment.WAHA_CONTROL_TOKEN != "") and
  ((.services.api.environment | has("WAHA_CONTROL_TOKEN")) | not) and
  ((.services["whatsapp-worker"].environment | has("WAHA_CONTROL_TOKEN")) | not) and
  ((.services.web.environment | has("WAHA_CONTROL_TOKEN")) | not) and
  (.services.api.environment.KNOWLEDGE_EMBEDDING_ENABLED == "false")
' < <("${COMPOSE[@]}" config --format json) >/dev/null \
  || fail "WAHA test override shape drifted from the deterministic contract"
pass "WAHA test override mounts deterministic ADK/contracts read-only and applies exact worker overrides"
# Prove the test-only 5s/2s values do not redefine the base production/default
# worker contract (25s shutdown timeout, 10s WAHA HTTP, 30s grace).
docker compose --project-name "$PROJECT" \
  -f deployments/compose/docker-compose.yml \
  --env-file "$ENV_FILE" config --format json | jq -e '
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_SHUTDOWN_TIMEOUT == "25s") and
  (.services["whatsapp-worker"].environment.WAHA_HTTP_TIMEOUT == "10s") and
  (.services["whatsapp-worker"].stop_grace_period == "30s") and
  ((.services.api.depends_on | has("redis")) | not) and
  (.services.api.stop_grace_period == "20s") and
  ((.services["agent-runtime"].healthcheck.test | tostring) | contains("/health/ready"))
' >/dev/null || fail "base Compose default shutdown/readiness contract drifted"
pass "base Compose keeps production/default worker timeout and grace separate from test overlay"

for name in "${LEGACY_VOLUMES[@]}"; do
  if "${COMPOSE[@]}" config | grep -Fq -- "$name"; then
    fail "WAHA test rendered config references legacy volume $name"
  fi
done

existing=0
for volume in "${PROJECT_VOLUMES[@]}"; do
  docker volume inspect "$volume" >/dev/null 2>&1 && existing=1
done
if [ "$existing" = "1" ]; then
  if [ "$ACCEPT_RESET" = "1" ]; then
    project_reset
  else
    fail "project volumes already exist; run 'make local-reset CONFIRM=1' or ACCEPT_RESET=1"
  fi
fi
pass "starting from fresh project volumes"

"${COMPOSE[@]}" build api >/dev/null
pass "built API image with integrated whatsapp-worker"
UP_SERVICES=(postgres redis migrate auth-migrate api agent-runtime web seed knowledge-worker whatsapp-worker waha-harness embedding-harness)
if [ "$HAS_EMBEDDING_WORKER" = "1" ]; then
  UP_SERVICES+=(knowledge-embedding-worker)
fi
"${COMPOSE[@]}" up -d --wait --wait-timeout 600 "${UP_SERVICES[@]}"
pass "compose up -d --wait completed (base + docker-compose.waha-test.yml)"
if [ -n "$EVIDENCE_DIR" ]; then
  "${COMPOSE[@]}" ps -a > "$EVIDENCE_DIR/waha-compose-status.txt"
fi

for service in postgres redis api agent-runtime web knowledge-worker whatsapp-worker waha-harness embedding-harness; do
  assert_service_healthy "$service"
done
if [ "$HAS_EMBEDDING_WORKER" = "1" ]; then
  assert_service_healthy knowledge-embedding-worker
else
  echo "SKIP: runtime knowledge-embedding-worker check awaits integrated services/api/cmd/knowledge-embedding-worker"
fi
for service in migrate auth-migrate seed; do
  assert_job_success "$service"
done
wait_http http://127.0.0.1:18080/health/live "API /health/live"
curl -fsS http://127.0.0.1:18080/health/live | jq -e '.status == "ok"' >/dev/null \
  || fail "API /health/live body drifted"
wait_http http://127.0.0.1:18080/health/ready "API /health/ready"
curl -fsS http://127.0.0.1:18080/health/ready | jq -e '.status == "ready"' >/dev/null \
  || fail "API /health/ready body drifted"
wait_http http://127.0.0.1:13000/api/health/live "web /api/health/live"
curl -fsS http://127.0.0.1:13000/api/health/live | jq -e '. == {"status":"ok"}' >/dev/null \
  || fail "web /api/health/live body drifted"
wait_http http://127.0.0.1:13000/api/health/ready "web /api/health/ready"
curl -fsS http://127.0.0.1:13000/api/health/ready | jq -e '. == {"status":"ok"}' >/dev/null \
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
pass "API/ADK/web liveness and readiness endpoints pass"
for _ in $(seq 1 90); do
  if curl -fsS -o /dev/null --max-time 3 -H "X-WAHA-Control-Token: $CONTROL_TOKEN" \
    "$CONTROL_URL/__control/state" 2>/dev/null; then
    pass "waha harness control (authenticated)"
    break
  fi
  sleep 2
done
curl -fsS -o /dev/null --max-time 3 -H "X-WAHA-Control-Token: $CONTROL_TOKEN" \
  "$CONTROL_URL/__control/state" || fail "waha harness control did not become ready"

if [ "$(psql_scalar "SELECT count(*) FROM channels WHERE key = 'whatsapp' AND type = 'whatsapp' AND provider = 'waha'")" != "1" ]; then
  fail "seeded whatsapp/waha channel row is missing"
fi
pass "seeded whatsapp/waha channel row exists"

# Negative isolation/auth: control endpoints reject missing/wrong token without
# mutating state or emitting webhooks.
control_unauthorized() {
  local name=$1 method=$2 path=$3 token=$4 payload=${5:-}
  local status
  local -a args=(-sS -o "$TMP/control-auth.json" -w '%{http_code}' -X "$method")
  if [ -n "$token" ]; then
    args+=(-H "X-WAHA-Control-Token: $token")
  fi
  if [ "$method" = "POST" ]; then
    args+=(-H 'content-type: application/json' --data-binary "$payload")
  fi
  status="$(curl "${args[@]}" "$CONTROL_URL$path")"
  [ "$status" = "401" ] || fail "$name returned HTTP $status, expected 401"
  jq -e '.error == "unauthorized"' "$TMP/control-auth.json" >/dev/null \
    || fail "$name did not return unauthorized error"
}

harness_state > "$TMP/state-before-control-auth.json"
for token in "" "wrong-control-token"; do
  label="${token:+wrong token}${token:-missing token}"
  control_unauthorized "state $label" GET /__control/state "$token"
  control_unauthorized "reset $label" POST /__control/reset "$token" '{}'
  control_unauthorized "outbound-sequence $label" POST /__control/outbound-sequence "$token" '{"steps":[]}'
  control_unauthorized "emit $label" POST /__control/emit "$token" \
    '{"fixture":"session.status","eventId":"evt-control-unauth","session":"default","status":"WORKING"}'
  control_unauthorized "probe-auth $label" POST /__control/probe-auth "$token" '{}'
done
harness_state > "$TMP/state-after-control-auth.json"
jq -e --slurpfile before "$TMP/state-before-control-auth.json" '. == $before[0]' \
  "$TMP/state-after-control-auth.json" >/dev/null \
  || fail "unauthorized control requests mutated harness state"
evidence "waha_control_auth_required=true"
evidence "waha_control_auth_rejections=10"
pass "control endpoints reject missing/wrong token without mutating state or emitting webhooks"

# 1. Reset harness and assert exact safe state.
control_reset
harness_state > "$TMP/state-reset.json"
jq -e --arg session "$WAHA_SESSION" '
  .session == {name: $session, status: "STOPPED"} and
  .apiKeyRejections == 0 and
  .outbound == {requests: 0, succeeded: 0, failed: 0, timeouts: 0} and
  .outboundCalls == [] and
  .sequenceRemaining == 0 and
  .fixturesDelivered == 0 and
  .inboundMessages == {total: 0, nullTo: 0}
' "$TMP/state-reset.json" >/dev/null || fail "harness state after reset drifted from contract"
pass "harness reset state matches contract"

# 2. session.status WORKING active, STARTING disconnected, WORKING restore.
emit_session evt-session-1 WORKING
emit_assert accepted
[ "$(psql_scalar "SELECT status FROM channels WHERE key = 'whatsapp'")" = "active" ] \
  || fail "channel is not active after WORKING session.status"
[ "$(harness_state | jq -r '.session.status')" = "WORKING" ] \
  || fail "harness state session status is not WORKING"
emit_session evt-session-1b STARTING
emit_assert accepted
[ "$(psql_scalar "SELECT status FROM channels WHERE key = 'whatsapp'")" = "disconnected" ] \
  || fail "channel is not disconnected after STARTING session.status"
emit_session evt-session-2 WORKING
emit_assert accepted
[ "$(psql_scalar "SELECT status FROM channels WHERE key = 'whatsapp'")" = "active" ] \
  || fail "channel is not active after restoring WORKING session.status"
pass "session.status updates channel and harness state deterministically"

# 3. Persist-before-AI, replay duplicate, duplicate provider message, worker reply.
"${COMPOSE[@]}" stop whatsapp-worker >/dev/null
outbound_before="$(outbound_count)"
emit_message evt-msg-1 wamid-in-1 "Halo"
emit_assert accepted
jq -e '.inboundMessages.total == 1 and .inboundMessages.nullTo == 1' \
  <(harness_state) >/dev/null || fail "inbound message fixture did not emit payload.to=null"
evidence "waha_inbound_fixture_to_null=true"
[ "$(psql_scalar "SELECT status FROM webhook_events WHERE provider = 'waha' AND provider_event_id = 'evt-msg-1'")" = "processed" ] \
  || fail "evt-msg-1 webhook event was not processed"
[ "$(psql_scalar "SELECT count(*) FROM contacts ct JOIN channels ch ON ch.id = ct.channel_id WHERE ch.key = 'whatsapp' AND ct.provider_address = '628111111111@c.us' AND ct.deleted_at IS NULL")" = "1" ] \
  || fail "inbound contact was not upserted"
[ "$(psql_scalar "SELECT count(*) FROM conversations c JOIN channels ch ON ch.id = c.channel_id JOIN contacts ct ON ct.id = c.contact_id WHERE ch.key = 'whatsapp' AND ct.provider_address = '628111111111@c.us' AND c.owner_user_id IS NULL AND c.education_unit_id IS NULL")" = "1" ] \
  || fail "contact conversation shape is wrong"
[ "$(psql_scalar "SELECT count(*) FROM messages m JOIN channels ch ON ch.id = m.channel_id WHERE ch.key = 'whatsapp' AND m.provider_message_id = 'wamid-in-1' AND m.direction = 'inbound' AND m.sender_type = 'contact' AND m.content_type = 'text' AND m.content = 'Halo' AND m.status = 'queued'")" = "1" ] \
  || fail "inbound queued message was not persisted"
[ "$(psql_scalar "SELECT count(*) FROM whatsapp_inbound_jobs j JOIN messages m ON m.id = j.message_id WHERE m.provider_message_id = 'wamid-in-1' AND j.status = 'queued'")" = "1" ] \
  || fail "inbound job was not queued"
[ "$(state_num '.outbound.requests')" = "0" ] || fail "harness saw an outbound request before AI"
evidence "waha_inbound_before_ai=true"
pass "webhook persisted event/contact/conversation/message/job before AI with no outbound call"

emit_message evt-msg-1 wamid-in-1 "Halo"
emit_assert duplicate
[ "$(psql_scalar "SELECT count(*) FROM webhook_events WHERE provider = 'waha' AND provider_event_id = 'evt-msg-1'")" = "1" ] \
  || fail "duplicate event inserted another webhook row"
[ "$(psql_scalar "SELECT count(*) FROM messages WHERE provider_message_id = 'wamid-in-1'")" = "1" ] \
  || fail "duplicate event inserted another inbound message"
[ "$(psql_scalar "SELECT count(*) FROM whatsapp_inbound_jobs j JOIN messages m ON m.id = j.message_id WHERE m.provider_message_id = 'wamid-in-1'")" = "1" ] \
  || fail "duplicate event inserted another inbound job"
[ "$(outbound_count)" = "$outbound_before" ] || fail "duplicate event triggered an outbound reply"
pass "exact duplicate event returned duplicate with no new rows or reply"

emit_message evt-msg-1b wamid-in-1 "Halo"
emit_assert ignored
[ "$(psql_scalar "SELECT status || '/' || COALESCE(error_code, '') FROM webhook_events WHERE provider = 'waha' AND provider_event_id = 'evt-msg-1b'")" = "ignored/DUPLICATE_MESSAGE" ] \
  || fail "new event ID for duplicate provider message was not recorded ignored/DUPLICATE_MESSAGE"
[ "$(psql_scalar "SELECT count(*) FROM messages WHERE provider_message_id = 'wamid-in-1'")" = "1" ] \
  || fail "duplicate provider message inserted another message"
[ "$(outbound_count)" = "$outbound_before" ] || fail "duplicate provider message triggered an outbound reply"
evidence "waha_duplicate_reply=false"
pass "new event ID for same provider message returned ignored with no duplicate reply"

"${COMPOSE[@]}" up -d --wait --wait-timeout 120 whatsapp-worker >/dev/null
wait_service_healthy whatsapp-worker
wait_new_outbound "deterministic ADK reply" "$outbound_before" "Jawaban deterministic untuk: Halo" 40
wait_sql_for "deterministic reply outbox sent" 1 20 \
  "SELECT count(*) FROM message_outbox o JOIN messages m ON m.id = o.message_id WHERE m.direction = 'outbound' AND o.status = 'sent' AND m.content = 'Jawaban deterministic untuk: Halo'"
wait_sql_for "deterministic reply accepted delivery" 1 10 \
  "SELECT count(*) FROM message_deliveries d JOIN message_outbox o ON o.id = d.outbox_id JOIN messages m ON m.id = o.message_id WHERE m.direction = 'outbound' AND m.content = 'Jawaban deterministic untuk: Halo' AND d.status = 'accepted' AND COALESCE(d.provider_message_id, '') <> ''"
PROVIDER_ID_1="$(harness_state | jq -r '.outboundCalls[-1].providerMessageId // empty')"
[[ "$PROVIDER_ID_1" =~ ^[A-Za-z0-9._:-]+$ ]] || fail "harness did not report a safe provider message ID"
[ "$(psql_scalar "SELECT count(*) FROM message_deliveries WHERE provider_message_id = '$PROVIDER_ID_1' AND status = 'accepted'")" = "1" ] \
  || fail "delivery provider ID does not match harness response"
[ "$(psql_scalar "SELECT o.status FROM message_outbox o JOIN message_deliveries d ON d.outbox_id = o.id WHERE d.provider_message_id = '$PROVIDER_ID_1' LIMIT 1")" = "sent" ] \
  || fail "outbox status is not sent"
[ "$(harness_state | jq -r '.outbound.requests')" = "1" ] || fail "harness outbound.requests is not 1"
[ "$(harness_state | jq -r '.outbound.succeeded')" = "1" ] || fail "harness outbound.succeeded is not 1"
[ "$(psql_scalar "SELECT count(*) FROM messages m JOIN conversations c ON c.id = m.conversation_id JOIN contacts ct ON ct.id = c.contact_id JOIN channels ch ON ch.id = c.channel_id WHERE ch.key = 'whatsapp' AND m.direction = 'outbound' AND m.content = 'Jawaban deterministic untuk: Halo' AND ct.provider_address = '628111111111@c.us'")" = "1" ] \
  || fail "deterministic reply was not routed to the inbound sender conversation"
evidence "waha_reply_routed_to_sender=true"
pass "worker produced deterministic reply with one sent outbox and one accepted delivery"

# 4. ACK monotonicity and ERROR terminal rule.
emit_ack evt-ack-server-1 "$PROVIDER_ID_1" SERVER
emit_assert accepted
assert_delivery_state "$PROVIDER_ID_1" sent sent "SERVER ACK"
emit_ack evt-ack-device-1 "$PROVIDER_ID_1" DEVICE
emit_assert accepted
assert_delivery_state "$PROVIDER_ID_1" delivered delivered "DEVICE ACK"
emit_ack evt-ack-read-1 "$PROVIDER_ID_1" READ
emit_assert accepted
assert_delivery_state "$PROVIDER_ID_1" read read "READ ACK"
emit_ack evt-ack-read-1 "$PROVIDER_ID_1" READ
emit_assert duplicate
assert_delivery_state "$PROVIDER_ID_1" read read "duplicate READ ACK"
emit_ack evt-ack-device-2 "$PROVIDER_ID_1" DEVICE
emit_assert ignored
assert_delivery_state "$PROVIDER_ID_1" read read "out-of-order DEVICE ACK"
evidence "waha_ack_monotonic=true"
pass "delivery ACK statuses are monotonic with duplicate and out-of-order handling"

outbound_before2="$(outbound_count)"
emit_message evt-msg-2 wamid-in-2 "Halo terminal"
emit_assert accepted
wait_new_outbound "terminal scenario reply" "$outbound_before2" "Jawaban deterministic untuk: Halo terminal" 40
wait_sql_for "terminal scenario outbox sent" 1 20 \
  "SELECT count(*) FROM message_outbox o JOIN messages m ON m.id = o.message_id WHERE m.direction = 'outbound' AND o.status = 'sent' AND m.content = 'Jawaban deterministic untuk: Halo terminal'"
PROVIDER_ID_2="$(harness_state | jq -r '.outboundCalls[-1].providerMessageId // empty')"
[[ "$PROVIDER_ID_2" =~ ^[A-Za-z0-9._:-]+$ ]] || fail "harness did not report provider ID for terminal scenario"
wait_sql_for "terminal scenario accepted delivery" 1 20 \
  "SELECT count(*) FROM message_deliveries WHERE provider_message_id = '$PROVIDER_ID_2' AND status = 'accepted'"
assert_delivery_state "$PROVIDER_ID_2" accepted sent "terminal scenario before ERROR"
emit_ack evt-ack-error-1 "$PROVIDER_ID_2" ERROR
emit_assert accepted
assert_delivery_state "$PROVIDER_ID_2" failed failed "ERROR ACK before sent"
evidence "waha_error_terminal=true"
emit_ack evt-ack-error-device "$PROVIDER_ID_2" DEVICE
emit_assert ignored
[ "$(psql_scalar "SELECT status || '/' || COALESCE(error_code, '') FROM webhook_events WHERE provider = 'waha' AND provider_event_id = 'evt-ack-error-device'")" = "ignored/ACK_AFTER_ERROR" ] \
  || fail "post-ERROR DEVICE ACK was not recorded ignored/ACK_AFTER_ERROR"
assert_delivery_state "$PROVIDER_ID_2" failed failed "post-ERROR DEVICE ACK"
emit_ack evt-ack-error-read "$PROVIDER_ID_2" READ
emit_assert ignored
[ "$(psql_scalar "SELECT status || '/' || COALESCE(error_code, '') FROM webhook_events WHERE provider = 'waha' AND provider_event_id = 'evt-ack-error-read'")" = "ignored/ACK_AFTER_ERROR" ] \
  || fail "post-ERROR READ ACK was not recorded ignored/ACK_AFTER_ERROR"
assert_delivery_state "$PROVIDER_ID_2" failed failed "post-ERROR READ ACK"
emit_ack evt-ack-error-1 "$PROVIDER_ID_2" ERROR
emit_assert duplicate
[ "$(psql_scalar "SELECT count(*) FROM webhook_events WHERE provider = 'waha' AND provider_event_id = 'evt-ack-error-1'")" = "1" ] \
  || fail "duplicate ERROR event inserted another webhook row"
assert_delivery_state "$PROVIDER_ID_2" failed failed "duplicate ERROR ACK"
emit_ack evt-ack-error-2 "$PROVIDER_ID_2" ERROR
emit_assert ignored
[ "$(psql_scalar "SELECT status || '/' || COALESCE(error_code, '') FROM webhook_events WHERE provider = 'waha' AND provider_event_id = 'evt-ack-error-2'")" = "ignored/ACK_AFTER_ERROR" ] \
  || fail "later ERROR ACK was not recorded ignored/ACK_AFTER_ERROR"
assert_delivery_state "$PROVIDER_ID_2" failed failed "later ERROR ACK"
evidence "waha_ack_after_error_no_upgrade=true"
pass "ERROR before sent is terminal; later ACKs and ERRORs cannot upgrade; duplicates stay duplicate"

# 5. Explicit 503 retry then success.
jq -nc '{steps:[{kind:"status",status:503},{kind:"success",providerMessageId:"wamid-out-retry-1"}]}' > "$TMP/sequence.json"
status="$(curl -sS -o "$TMP/control.json" -w '%{http_code}' -X POST "$CONTROL_URL/__control/outbound-sequence" \
  -H "X-WAHA-Control-Token: $CONTROL_TOKEN" -H 'content-type: application/json' --data-binary @"$TMP/sequence.json")"
[ "$status" = "200" ] || fail "outbound-sequence returned HTTP $status"
jq -e '.ok == true and .remaining == 2' "$TMP/control.json" >/dev/null || fail "outbound-sequence response drifted"
harness_state > "$TMP/state-before-retry.json"
req_before_retry="$(jq -r '.outbound.requests' "$TMP/state-before-retry.json")"
suc_before_retry="$(jq -r '.outbound.succeeded' "$TMP/state-before-retry.json")"
fail_before_retry="$(jq -r '.outbound.failed' "$TMP/state-before-retry.json")"
outbound_before3="$(outbound_count)"
emit_message evt-msg-retry wamid-in-retry "Pesan retry"
emit_assert accepted
wait_sql_for "retry delivery accepted with scripted ID" 1 25 \
  "SELECT count(*) FROM message_deliveries WHERE provider_message_id = 'wamid-out-retry-1' AND status = 'accepted'"
harness_state > "$TMP/state-after-retry.json"
[ "$(jq -r '.outbound.requests' "$TMP/state-after-retry.json")" = "$((req_before_retry + 2))" ] \
  || fail "retry scenario did not make exactly two outbound requests"
[ "$(jq -r '.outbound.succeeded' "$TMP/state-after-retry.json")" = "$((suc_before_retry + 1))" ] \
  || fail "retry scenario succeeded counter drifted"
[ "$(jq -r '.outbound.failed' "$TMP/state-after-retry.json")" = "$((fail_before_retry + 1))" ] \
  || fail "retry scenario failed counter drifted"
jq -e '
  (.outboundCalls[-2].outcome == "status" and .outboundCalls[-2].httpStatus == 503) and
  (.outboundCalls[-1].outcome == "success" and .outboundCalls[-1].httpStatus == 200 and .outboundCalls[-1].providerMessageId == "wamid-out-retry-1")
' "$TMP/state-after-retry.json" >/dev/null || fail "retry outbound call outcomes drifted"
RETRY_OUTBOX_ID="$(psql_scalar "SELECT d.outbox_id FROM message_deliveries d WHERE d.provider_message_id = 'wamid-out-retry-1' AND d.status = 'accepted' ORDER BY d.attempted_at DESC LIMIT 1")"
[[ "$RETRY_OUTBOX_ID" =~ ^[0-9a-f-]{36}$ ]] || fail "retry accepted delivery has no outbox row"
[ "$(psql_scalar "SELECT count(*) FROM message_deliveries WHERE outbox_id = '$RETRY_OUTBOX_ID' AND status = 'failed' AND COALESCE(error_code, '') <> ''")" -ge 1 ] \
  || fail "retry scenario did not record a failed first delivery attempt with a safe code"
[ "$(psql_scalar "SELECT count(*) FROM message_deliveries WHERE outbox_id = '$RETRY_OUTBOX_ID' AND status = 'accepted'")" = "1" ] \
  || fail "retry scenario recorded duplicate accepted deliveries"
wait_sql_for "retry outbox sent" 1 10 \
  "SELECT count(*) FROM message_outbox WHERE id = '$RETRY_OUTBOX_ID' AND status = 'sent'"
[ "$(psql_scalar "SELECT count(*) FROM messages m JOIN message_outbox o ON o.message_id = m.id WHERE o.id = '$RETRY_OUTBOX_ID' AND m.direction = 'outbound' AND m.status = 'sent'")" = "1" ] \
  || fail "retry outbound message is not sent exactly once"
[ "$(outbound_count)" = "$((outbound_before3 + 1))" ] \
  || fail "retry scenario created duplicate outbound messages"
evidence "waha_503_retry_attempts=2"
pass "explicit 503 retried after 1s then succeeded once with one outbox row"

# 6. Ambiguous timeout after write: dead_lettered, no resend.
jq -nc '{steps:[{kind:"timeout",holdMs:5000}]}' > "$TMP/sequence.json"
status="$(curl -sS -o "$TMP/control.json" -w '%{http_code}' -X POST "$CONTROL_URL/__control/outbound-sequence" \
  -H "X-WAHA-Control-Token: $CONTROL_TOKEN" -H 'content-type: application/json' --data-binary @"$TMP/sequence.json")"
[ "$status" = "200" ] || fail "timeout outbound-sequence returned HTTP $status"
jq -e '.ok == true and .remaining == 1' "$TMP/control.json" >/dev/null || fail "timeout outbound-sequence response drifted"
harness_state > "$TMP/state-before-timeout.json"
req_before_timeout="$(jq -r '.outbound.requests' "$TMP/state-before-timeout.json")"
timeouts_before_timeout="$(jq -r '.outbound.timeouts' "$TMP/state-before-timeout.json")"
outbound_before4="$(outbound_count)"
emit_message evt-msg-timeout wamid-in-timeout "Pesan timeout"
emit_assert accepted
wait_sql_for "timeout outbox dead_lettered" 1 20 \
  "SELECT count(*) FROM message_outbox o JOIN messages m ON m.id = o.message_id WHERE m.direction = 'outbound' AND m.content = 'Jawaban deterministic untuk: Pesan timeout' AND o.status = 'dead_lettered'"
OUTBOX_TIMEOUT_ID="$(psql_scalar "SELECT o.id FROM message_outbox o JOIN messages m ON m.id = o.message_id WHERE m.direction = 'outbound' AND m.content = 'Jawaban deterministic untuk: Pesan timeout' ORDER BY m.created_at DESC LIMIT 1")"
[[ "$OUTBOX_TIMEOUT_ID" =~ ^[0-9a-f-]{36}$ ]] || fail "timeout outbox row ID is invalid"
for _ in $(seq 1 10); do
  if [ "$(harness_state | jq -r '.outbound.requests')" -ge "$((req_before_timeout + 1))" ]; then
    break
  fi
  sleep 1
done
harness_state > "$TMP/state-after-timeout.json"
[ "$(jq -r '.outbound.requests' "$TMP/state-after-timeout.json")" = "$((req_before_timeout + 1))" ] \
  || fail "timeout scenario did not make exactly one outbound request"
[ "$(jq -r '.outbound.timeouts' "$TMP/state-after-timeout.json")" = "$((timeouts_before_timeout + 1))" ] \
  || fail "timeout scenario timeout counter drifted"
jq -e '.outboundCalls[-1].outcome == "timeout" and .outboundCalls[-1].httpStatus == null' \
  "$TMP/state-after-timeout.json" >/dev/null || fail "timeout outbound call record drifted"
[ "$(psql_scalar "SELECT status || '/' || COALESCE(last_error, '') FROM message_outbox WHERE id = '$OUTBOX_TIMEOUT_ID'")" = "dead_lettered/DELIVERY_AMBIGUOUS" ] \
  || fail "timeout outbox did not record dead_lettered/DELIVERY_AMBIGUOUS"
[ "$(psql_scalar "SELECT count(*) FROM messages m JOIN message_outbox o ON o.message_id = m.id WHERE o.id = '$OUTBOX_TIMEOUT_ID' AND m.status = 'failed'")" = "1" ] \
  || fail "timeout outbound message is not failed"
[ "$(psql_scalar "SELECT count(*) FROM message_deliveries WHERE outbox_id = '$OUTBOX_TIMEOUT_ID' AND status = 'accepted'")" = "0" ] \
  || fail "ambiguous timeout recorded an accepted delivery"
[ "$(outbound_count)" = "$((outbound_before4 + 1))" ] \
  || fail "timeout scenario created duplicate outbound messages"
sleep 10
harness_state > "$TMP/state-after-timeout-wait.json"
[ "$(jq -r '.outbound.requests' "$TMP/state-after-timeout-wait.json")" = "$((req_before_timeout + 1))" ] \
  || fail "ambiguous timeout resent outbound request after retry window"
[ "$(psql_scalar "SELECT status FROM message_outbox WHERE id = '$OUTBOX_TIMEOUT_ID'")" = "dead_lettered" ] \
  || fail "ambiguous timeout outbox changed after retry window"
evidence "waha_timeout_resend=false"
evidence "waha_timeout_outbox=dead_lettered/DELIVERY_AMBIGUOUS"
pass "ambiguous timeout dead-lettered as DELIVERY_AMBIGUOUS with no resend after retry window"

# 7. API-key rejection precedence and invalid sendText isolation.
jq -nc '{steps:[{kind:"success",providerMessageId:"wamid-probe-sentinel"}]}' > "$TMP/sequence.json"
status="$(curl -sS -o "$TMP/control.json" -w '%{http_code}' -X POST "$CONTROL_URL/__control/outbound-sequence" \
  -H "X-WAHA-Control-Token: $CONTROL_TOKEN" -H 'content-type: application/json' --data-binary @"$TMP/sequence.json")"
[ "$status" = "200" ] || fail "probe sequence returned HTTP $status"
jq -e '.ok == true and .remaining == 1' "$TMP/control.json" >/dev/null || fail "probe sequence response drifted"
harness_state > "$TMP/state-before-probe.json"
jq -nc '{path:"/api/sendText",apiKey:"wrong"}' > "$TMP/probe.json"
status="$(curl -sS -o "$TMP/control.json" -w '%{http_code}' -X POST "$CONTROL_URL/__control/probe-auth" \
  -H "X-WAHA-Control-Token: $CONTROL_TOKEN" -H 'content-type: application/json' --data-binary @"$TMP/probe.json")"
[ "$status" = "200" ] || fail "probe-auth wrong key returned control HTTP $status"
jq -e '.status == 401' "$TMP/control.json" >/dev/null || fail "probe-auth wrong key did not return 401"
jq -nc '{path:"/api/sendText"}' > "$TMP/probe.json"
status="$(curl -sS -o "$TMP/control.json" -w '%{http_code}' -X POST "$CONTROL_URL/__control/probe-auth" \
  -H "X-WAHA-Control-Token: $CONTROL_TOKEN" -H 'content-type: application/json' --data-binary @"$TMP/probe.json")"
[ "$status" = "200" ] || fail "probe-auth missing key returned control HTTP $status"
jq -e '.status == 401' "$TMP/control.json" >/dev/null || fail "probe-auth missing key did not return 401"
harness_state > "$TMP/state-after-probes.json"
[ "$(jq -r '.apiKeyRejections' "$TMP/state-after-probes.json")" = "2" ] \
  || fail "probe-auth apiKeyRejections is not 2"
jq -e --slurpfile before "$TMP/state-before-probe.json" '
  .sequenceRemaining == 1 and
  .outbound == $before[0].outbound and
  .outboundCalls == $before[0].outboundCalls
' "$TMP/state-after-probes.json" >/dev/null || fail "probe-auth consumed sequence or outbound state"
evidence "waha_api_key_rejections=2"

DIRECT_STATUSES="$("${COMPOSE[@]}" exec -T waha-harness node -e '
  const key = process.env.WAHA_API_KEY;
  const session = process.env.WAHA_SESSION || "default";
  const endpoint = "http://127.0.0.1:3000/api/sendText";
  const post = async (headers, body) => {
    const response = await fetch(endpoint, {
      method: "POST",
      headers: { "content-type": "application/json", ...headers },
      body,
    });
    await response.text();
    return response.status;
  };
  (async () => {
    const valid = JSON.stringify({ session, chatId: "628111111111@c.us", text: "invalid-probe" });
    const out = {};
    out.wrong = await post({ "X-Api-Key": "wrong" }, valid);
    out.missing = await post({}, valid);
    out.badjson = await post({ "X-Api-Key": key }, "{");
    out.wrongsession = await post({ "X-Api-Key": key }, JSON.stringify({ session: "wrong", chatId: "628111111111@c.us", text: "invalid-probe" }));
    out.missingsession = await post({ "X-Api-Key": key }, JSON.stringify({ chatId: "628111111111@c.us", text: "invalid-probe" }));
    out.missingtext = await post({ "X-Api-Key": key }, JSON.stringify({ session, chatId: "628111111111@c.us" }));
    console.log(JSON.stringify(out));
  })().catch(() => {
    console.error("DIRECT_SENDTEXT_PROBE_FAILED");
    process.exit(1);
  });
')"
echo "$DIRECT_STATUSES" | jq -e '
  .wrong == 401 and .missing == 401 and
  .badjson == 400 and .wrongsession == 400 and .missingsession == 400 and .missingtext == 400
' >/dev/null || fail "direct sendText rejection precedence drifted"
harness_state > "$TMP/state-after-invalid.json"
[ "$(jq -r '.apiKeyRejections' "$TMP/state-after-invalid.json")" = "4" ] \
  || fail "direct sendText key rejections did not increment only apiKeyRejections"
jq -e --slurpfile before "$TMP/state-before-probe.json" '
  .sequenceRemaining == 1 and
  .outbound == $before[0].outbound and
  .outboundCalls == $before[0].outboundCalls
' "$TMP/state-after-invalid.json" >/dev/null || fail "invalid sendText consumed sequence or outbound state"
evidence "waha_invalid_sendtext_no_sequence_consume=true"
pass "API-key rejections and invalid sendText consume no sequence or outbound counters"
status="$(curl -sS -o "$TMP/control.json" -w '%{http_code}' -X POST "$CONTROL_URL/__control/outbound-sequence" \
  -H "X-WAHA-Control-Token: $CONTROL_TOKEN" -H 'content-type: application/json' --data '{"steps":[]}')"
[ "$status" = "200" ] || fail "failed to clear harness outbound sequence"
jq -e '.ok == true and .remaining == 0' "$TMP/control.json" >/dev/null || fail "clear sequence response drifted"

# 8. Deterministic knowledge trigger with published/dated/archived filters.
"${COMPOSE[@]}" exec -T postgres psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" >/dev/null <<SQL
BEGIN;
INSERT INTO knowledge_documents (id, title, education_unit_id, category, status, created_by, archived_at)
VALUES
  ('4a000000-0000-4000-8000-000000000001', 'WAHA PPDB published fixture', '21000000-0000-4000-8000-000000000001', 'acceptance', 'published', (SELECT id FROM users ORDER BY created_at LIMIT 1), NULL),
  ('4a000000-0000-4000-8000-000000000002', 'WAHA PPDB unpublished fixture', '21000000-0000-4000-8000-000000000001', 'acceptance', 'draft', (SELECT id FROM users ORDER BY created_at LIMIT 1), NULL),
  ('4a000000-0000-4000-8000-000000000003', 'WAHA PPDB archived fixture', '21000000-0000-4000-8000-000000000001', 'acceptance', 'archived', (SELECT id FROM users ORDER BY created_at LIMIT 1), now()),
  ('4a000000-0000-4000-8000-000000000004', 'WAHA PPDB future fixture', '21000000-0000-4000-8000-000000000001', 'acceptance', 'published', (SELECT id FROM users ORDER BY created_at LIMIT 1), NULL),
  ('4a000000-0000-4000-8000-000000000005', 'WAHA PPDB expired fixture', '21000000-0000-4000-8000-000000000001', 'acceptance', 'published', (SELECT id FROM users ORDER BY created_at LIMIT 1), NULL)
ON CONFLICT (id) DO NOTHING;
INSERT INTO knowledge_document_versions (
  id, document_id, version_number, status, source_object_key, original_filename,
  mime_type, created_by, published_at, approved_at, extracted_at, extraction,
  valid_from, valid_until, size_bytes, language
) VALUES
  ('4b000000-0000-4000-8000-000000000001', '4a000000-0000-4000-8000-000000000001', 1, 'published',
   'knowledge/waha-published.txt', 'waha-published.txt', 'text/plain', (SELECT id FROM users ORDER BY created_at LIMIT 1),
   now() - interval '1 day', now() - interval '1 day', now() - interval '1 day',
   'Apa syarat PPDB wajib menyiapkan akta kelahiran. Token ${PUBLISHED_TOKEN}.',
   CURRENT_DATE - 1, CURRENT_DATE + 30, 100, 'id'),
  ('4b000000-0000-4000-8000-000000000002', '4a000000-0000-4000-8000-000000000002', 1, 'pending_review',
   'knowledge/waha-unpublished.txt', 'waha-unpublished.txt', 'text/plain', (SELECT id FROM users ORDER BY created_at LIMIT 1),
   NULL, NULL, now() - interval '1 day',
   'Apa syarat PPDB draf tersembunyi. Token ${UNPUBLISHED_TOKEN}.',
   NULL, NULL, 100, 'id'),
  ('4b000000-0000-4000-8000-000000000003', '4a000000-0000-4000-8000-000000000003', 1, 'published',
   'knowledge/waha-archived.txt', 'waha-archived.txt', 'text/plain', (SELECT id FROM users ORDER BY created_at LIMIT 1),
   now() - interval '1 day', now() - interval '1 day', now() - interval '1 day',
   'Apa syarat PPDB arsip lama. Token ${ARCHIVED_TOKEN}.',
   NULL, NULL, 100, 'id'),
  ('4b000000-0000-4000-8000-000000000004', '4a000000-0000-4000-8000-000000000004', 1, 'published',
   'knowledge/waha-future.txt', 'waha-future.txt', 'text/plain', (SELECT id FROM users ORDER BY created_at LIMIT 1),
   now() - interval '1 day', now() - interval '1 day', now() - interval '1 day',
   'Apa syarat PPDB masa depan. Token ${FUTURE_TOKEN}.',
   CURRENT_DATE + 10, NULL, 100, 'id'),
  ('4b000000-0000-4000-8000-000000000005', '4a000000-0000-4000-8000-000000000005', 1, 'published',
   'knowledge/waha-expired.txt', 'waha-expired.txt', 'text/plain', (SELECT id FROM users ORDER BY created_at LIMIT 1),
   now() - interval '1 day', now() - interval '1 day', now() - interval '1 day',
   'Apa syarat PPDB sudah kedaluwarsa. Token ${EXPIRED_TOKEN}.',
   CURRENT_DATE - 10, CURRENT_DATE - 1, 100, 'id')
ON CONFLICT (id) DO NOTHING;
INSERT INTO knowledge_chunks (id, version_id, sequence, content)
VALUES
  ('4c000000-0000-4000-8000-000000000001', '4b000000-0000-4000-8000-000000000001', 0, 'Apa syarat PPDB wajib menyiapkan akta kelahiran. Token ${PUBLISHED_TOKEN}.'),
  ('4c000000-0000-4000-8000-000000000003', '4b000000-0000-4000-8000-000000000002', 0, 'Apa syarat PPDB draf tersembunyi. Token ${UNPUBLISHED_TOKEN}.'),
  ('4c000000-0000-4000-8000-000000000004', '4b000000-0000-4000-8000-000000000003', 0, 'Apa syarat PPDB arsip lama. Token ${ARCHIVED_TOKEN}.'),
  ('4c000000-0000-4000-8000-000000000005', '4b000000-0000-4000-8000-000000000004', 0, 'Apa syarat PPDB masa depan. Token ${FUTURE_TOKEN}.'),
  ('4c000000-0000-4000-8000-000000000006', '4b000000-0000-4000-8000-000000000005', 0, 'Apa syarat PPDB sudah kedaluwarsa. Token ${EXPIRED_TOKEN}.')
ON CONFLICT (id) DO NOTHING;
COMMIT;
SQL

"${COMPOSE[@]}" exec -T agent-runtime python -c \
  'import urllib.request; urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:8081/test/reset", data=b"{}", method="POST"), timeout=5).read()' \
  >/dev/null
outbound_before5="$(outbound_count)"
emit_message evt-msg-knowledge wamid-in-knowledge "Apa syarat PPDB?"
emit_assert accepted
wait_new_outbound "knowledge deterministic reply" "$outbound_before5" "Berdasarkan sumber resmi" 40
KNOWLEDGE_ANSWER="$(latest_outbound_content)"
[[ "$KNOWLEDGE_ANSWER" == *"Berdasarkan sumber resmi"* ]] \
  || fail "knowledge reply lacks grounded citation prefix"
[[ "$KNOWLEDGE_ANSWER" == *"$PUBLISHED_TOKEN"* ]] \
  || fail "knowledge reply lacks published fixture token"
[[ "$KNOWLEDGE_ANSWER" != *"$UNPUBLISHED_TOKEN"* ]] \
  || fail "knowledge reply leaked unpublished fixture token"
[[ "$KNOWLEDGE_ANSWER" != *"$ARCHIVED_TOKEN"* ]] \
  || fail "knowledge reply leaked archived fixture token"
[[ "$KNOWLEDGE_ANSWER" != *"$FUTURE_TOKEN"* ]] \
  || fail "knowledge reply leaked future-valid fixture token"
[[ "$KNOWLEDGE_ANSWER" != *"$EXPIRED_TOKEN"* ]] \
  || fail "knowledge reply leaked expired-valid fixture token"
wait_sql_for "knowledge reply sent once" 1 25 \
  "SELECT count(*) FROM message_outbox o JOIN messages m ON m.id = o.message_id JOIN message_deliveries d ON d.outbox_id = o.id WHERE m.direction = 'outbound' AND m.content LIKE 'Berdasarkan sumber resmi%' AND o.status = 'sent' AND d.status = 'accepted'"
[ "$(outbound_count)" = "$((outbound_before5 + 1))" ] \
  || fail "knowledge scenario created duplicate outbound messages"
"${COMPOSE[@]}" exec -T agent-runtime python -c \
  'import urllib.request; print(urllib.request.urlopen("http://127.0.0.1:8081/test/stats", timeout=5).read().decode())' \
  > "$TMP/adk-stats.json"
jq -e '
  (.counters.knowledge_calls // 0) == 1 and
  ([.runs[] | select(.status == "failed")] | length == 0) and
  ((.runs | length) >= 1)
' "$TMP/adk-stats.json" >/dev/null || fail "deterministic knowledge search did not succeed with knowledge_calls=1"
evidence "waha_knowledge_search=ok"
evidence "waha_knowledge_published_cited=true"
evidence "waha_knowledge_unpublished_excluded=true"
evidence "waha_knowledge_archived_excluded=true"
evidence "waha_knowledge_invalid_dates_excluded=true"
pass "knowledge trigger cited published fixture and excluded unpublished/archived/invalid-date fixtures"

# 9. Session STOP and leak inspection.
emit_session evt-session-stop STOPPED
emit_assert accepted
[ "$(psql_scalar "SELECT status FROM channels WHERE key = 'whatsapp'")" = "disconnected" ] \
  || fail "channel is not disconnected after STOPPED session.status"
[ "$(harness_state | jq -r '.session.status')" = "STOPPED" ] \
  || fail "harness session status is not STOPPED"
evidence "waha_session_status=pass"

# Read-only session status API (WAHA shape) for monitoring/cached-health
# consumers; API-key protected like real WAHA and never exposes secrets.
SESSION_API="$("${COMPOSE[@]}" exec -T waha-harness node -e '
  const key = process.env.WAHA_API_KEY;
  const session = process.env.WAHA_SESSION;
  (async () => {
    const base = "http://127.0.0.1:3000/api/sessions";
    const listRes = await fetch(base, { headers: { "X-Api-Key": key } });
    const list = await listRes.json();
    const getRes = await fetch(`${base}/${encodeURIComponent(session)}`, { headers: { "X-Api-Key": key } });
    const get = await getRes.json();
    const wrongRes = await fetch(base, { headers: { "X-Api-Key": "wrong" } });
    await wrongRes.text();
    console.log(JSON.stringify({
      listStatus: listRes.status,
      list,
      getStatus: getRes.status,
      get,
      wrongStatus: wrongRes.status,
    }));
  })().catch(() => process.exit(1));
')"
jq -e --arg session "$WAHA_SESSION" '
  .listStatus == 200 and (.list | length) == 1 and
  .list[0].name == $session and .list[0].status == "STOPPED" and
  .getStatus == 200 and .get.name == $session and .get.status == "STOPPED" and
  .wrongStatus == 401
' <<< "$SESSION_API" >/dev/null || fail "WAHA session status API shape/auth drifted"
evidence "waha_session_status_api=ok"
pass "WAHA-compatible session status API returns current state and rejects wrong key"

harness_state > "$TMP/harness-state-final.json"
jq -e 'keys == ["apiKeyRejections", "fixturesDelivered", "inboundMessages", "outbound", "outboundCalls", "sequenceRemaining", "session"]' \
  "$TMP/harness-state-final.json" >/dev/null || fail "harness state exposes unexpected fields"
jq -e '.inboundMessages.total == 7 and .inboundMessages.nullTo == .inboundMessages.total' \
  "$TMP/harness-state-final.json" >/dev/null || fail "not every inbound message fixture used payload.to=null"
evidence "waha_inbound_fixtures_to_null=$(( $(jq -r '.inboundMessages.nullTo' "$TMP/harness-state-final.json") ))/$(( $(jq -r '.inboundMessages.total' "$TMP/harness-state-final.json") ))"
scan_file_for_secrets_and_markers "$TMP/harness-state-final.json" "harness state"
"${COMPOSE[@]}" logs --no-color > "$TMP/logs"
[ -s "$TMP/logs" ] || fail "compose logs are empty"
scan_file_for_secrets_and_markers "$TMP/logs" "service logs"
if [ -n "$EVIDENCE_DIR" ]; then
  cp "$TMP/logs" "$EVIDENCE_DIR/waha-service-logs.txt"
fi
evidence "secret_log_leak=false"
pass "harness state and service logs contain no WAHA secrets or fixture message text"

for name in "${LEGACY_CONTAINERS[@]}"; do
  after="$(legacy_state "$name")"
  [ "$after" = "${LEGACY_BEFORE[$name]}" ] \
    || fail "legacy container $name changed state: '${LEGACY_BEFORE[$name]}' -> '$after'"
done
if docker volume inspect "$WAHA_SESSION_VOLUME" >/dev/null 2>&1; then
  fail "deterministic WAHA acceptance unexpectedly created optional real-WAHA volume"
fi
pass "legacy containers unchanged and optional real-WAHA session volume absent"

if [ -n "$EVIDENCE_DIR" ]; then
  printf 'waha_acceptance=passed\n' >> "$EVIDENCE_DIR/waha.txt"
fi
echo "PASS: deterministic WAHA acceptance (test-only override; no live provider)"
