#!/usr/bin/env bash
# Local core MVP acceptance gate. Test-only; binds loopback only.
# KEEP=1 leaves the stack running. ACCEPT_RESET=1 resets only this project's
# own volumes before starting. The default stop preserves named volumes.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

ENV_FILE="$ROOT/.env.local"
COMPOSE=(docker compose -f deployments/compose/docker-compose.yml --env-file "$ENV_FILE")
PROJECT=alulum-local-core
PROJECT_VOLUMES=(alulum-local-core-pgdata alulum-local-core-redisdata alulum-local-core-agentdata)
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
KEEP="${KEEP:-0}"
ACCEPT_RESET="${ACCEPT_RESET:-0}"
TMP="$(mktemp -d)"
declare -A LEGACY_BEFORE

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

pass() {
  echo "ok: $*"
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
  echo "ACCEPT_RESET=1: removing only project $PROJECT resources and volumes"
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

[ -f "$ENV_FILE" ] || fail "missing .env.local; run 'make local-config'"
# shellcheck disable=SC1090
set -a
. "$ENV_FILE"
set +a

for name in "${LEGACY_CONTAINERS[@]}"; do
  LEGACY_BEFORE["$name"]="$(legacy_state "$name")"
done
pass "recorded legacy container states"

"${COMPOSE[@]}" config --quiet || fail "compose config is invalid"
"${COMPOSE[@]}" config > "$TMP/rendered.yml"
jq -e '.name == "alulum-local-core"' < <("${COMPOSE[@]}" config --format json) >/dev/null \
  || fail "compose project name is not alulum-local-core"
pass "compose config is valid and project name is explicit"

for name in "${LEGACY_VOLUMES[@]}"; do
  if grep -Fq -- "$name" "$TMP/rendered.yml"; then
    fail "rendered config references legacy volume $name"
  fi
done
pass "rendered config references no legacy volume"

jq -e '
  ([.services[] | .ports[]?] | all(.host_ip == "127.0.0.1")) and
  (.services.web.ports | length == 1) and (.services.web.ports[0].published == "13000") and
  (.services.api.ports | length == 1) and (.services.api.ports[0].published == "18080") and
  (.services.postgres.ports | length == 1) and (.services.postgres.ports[0].published == "55432") and
  (.services.redis.ports | length == 1) and (.services.redis.ports[0].published == "56379") and
  ((.services["agent-runtime"].ports // []) | length == 0)
' < <("${COMPOSE[@]}" config --format json) >/dev/null \
  || fail "published ports are not loopback-only or ADK has a host port"
pass "published ports are loopback-only; ADK has no host port"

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

"${COMPOSE[@]}" up -d --wait --wait-timeout 600
pass "compose up -d --wait completed"

for service in postgres redis api agent-runtime web; do
  assert_service_healthy "$service"
done
for service in migrate auth-migrate seed; do
  assert_job_success "$service"
done

printf 'PING\r\n' | nc -w 3 127.0.0.1 56379 | tr -d '\r' | grep -qx '+PONG' \
  || fail "redis did not return PONG on 127.0.0.1:56379"
nc -z 127.0.0.1 55432 >/dev/null || fail "postgres is not accepting connections on 127.0.0.1:55432"
"${COMPOSE[@]}" exec -T postgres pg_isready -U "$POSTGRES_USER" -d "$POSTGRES_DB" >/dev/null \
  || fail "pg_isready failed inside postgres"
pass "PostgreSQL and Redis host ports respond"

version="$("${COMPOSE[@]}" exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc 'SELECT version FROM schema_migrations' | tr -d '[:space:]')"
[ "$version" = "11" ] || fail "Go migration version is '$version', expected 11"
tables="$("${COMPOSE[@]}" exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'auth' AND table_name IN ('account','jwks','session','twoFactor','user','verification')" | tr -d '[:space:]')"
[ "$tables" = "6" ] || fail "Better Auth tables found: $tables/6"
pass "Go migrations are at version 11 and Better Auth schema exists"

wait_http http://127.0.0.1:18080/health/live "API /health/live"
wait_http http://127.0.0.1:18080/health/ready "API /health/ready"
"${COMPOSE[@]}" exec -T api wget -qO- http://agent-runtime:8081/health/live | jq -e '.status == "ok"' >/dev/null \
  || fail "ADK /health/live via the Compose network failed"
"${COMPOSE[@]}" exec -T api wget -qO- http://agent-runtime:8081/health/ready | jq -e '.status == "ready"' >/dev/null \
  || fail "ADK /health/ready via the Compose network failed"
pass "ADK liveness/readiness reachable from Go over the Compose network"
wait_http http://127.0.0.1:13000/api/health "web /api/health -> Go API"

super_admins="$("${COMPOSE[@]}" exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "SELECT count(*) FROM user_role_assignments a JOIN users u ON u.id = a.user_id JOIN roles r ON r.id = a.role_id WHERE lower(u.email) = lower('$AUTH_BOOTSTRAP_EMAIL') AND r.key = 'super_admin' AND a.status = 'active' AND u.deleted_at IS NULL" | tr -d '[:space:]')"
[ "${super_admins:-0}" -ge 1 ] || fail "deterministic super-admin seed role is missing"
pass "deterministic super-admin seed identity and role exist (MFA-gated by design)"

COOKIE="$TMP/cookies"
status="$(curl -sS -o "$TMP/signin.json" -w '%{http_code}' -c "$COOKIE" \
  -X POST http://localhost:13000/api/auth/sign-in/email \
  -H 'content-type: application/json' \
  -H 'origin: http://localhost:13000' \
  -H 'sec-fetch-site: same-origin' \
  --data "$(jq -nc --arg email "$LOCAL_SEED_STAFF_EMAIL" --arg password "$LOCAL_SEED_STAFF_PASSWORD" '{email:$email,password:$password}')")"
[ "$status" = "200" ] || fail "scoped seed identity sign-in returned HTTP $status"
curl -fsS -b "$COOKIE" http://localhost:13000/api/v1/auth/me \
  | jq -e --arg email "$LOCAL_SEED_STAFF_EMAIL" '.data.user.email == $email' >/dev/null \
  || fail "scoped seed identity cannot read /api/v1/auth/me through the BFF"
pass "scoped seed identity authenticates and reads /api/v1/auth/me through the BFF"

status="$(curl -sS -o "$TMP/create.json" -w '%{http_code}' -b "$COOKIE" \
  -X POST http://localhost:13000/api/v1/conversations \
  -H 'content-type: application/json' \
  -H 'origin: http://localhost:13000' \
  -H 'sec-fetch-site: same-origin' \
  --data '{"education_unit_id":"21000000-0000-4000-8000-000000000001","title":"Local acceptance marker"}')"
[ "$status" = "201" ] || fail "create conversation returned HTTP $status: $(cat "$TMP/create.json")"
CONVERSATION_ID="$(jq -r '.data.id // empty' "$TMP/create.json")"
[[ "$CONVERSATION_ID" =~ ^[0-9a-f-]{36}$ ]] || fail "create conversation returned no UUID"
status="$(curl -sS -o "$TMP/read.json" -w '%{http_code}' -b "$COOKIE" \
  "http://localhost:13000/api/v1/conversations/$CONVERSATION_ID")"
[ "$status" = "200" ] || fail "read conversation returned HTTP $status"
jq -e --arg id "$CONVERSATION_ID" '.data.id == $id' "$TMP/read.json" >/dev/null \
  || fail "read conversation did not return the created marker"
pass "create/read conversation round-trip works through the web BFF"

"${COMPOSE[@]}" restart api agent-runtime web >/dev/null
wait_http http://127.0.0.1:18080/health/ready "API readiness after restart"
wait_http http://127.0.0.1:13000/api/health "web health after restart"
curl -fsS -b "$COOKIE" "http://localhost:13000/api/v1/conversations/$CONVERSATION_ID" \
  | jq -e --arg id "$CONVERSATION_ID" '.data.id == $id' >/dev/null \
  || fail "conversation marker did not survive restart"
pass "marker survives docker compose restart"

"${COMPOSE[@]}" stop >/dev/null
"${COMPOSE[@]}" start >/dev/null
wait_http http://127.0.0.1:18080/health/ready "API readiness after stop/start"
wait_http http://127.0.0.1:13000/api/health "web health after stop/start"
curl -fsS -b "$COOKIE" "http://localhost:13000/api/v1/conversations/$CONVERSATION_ID" \
  | jq -e --arg id "$CONVERSATION_ID" '.data.id == $id' >/dev/null \
  || fail "conversation marker did not survive stop/start"
pass "marker survives stop/start"

"${COMPOSE[@]}" logs --no-color > "$TMP/logs"
[ -s "$TMP/logs" ] || fail "compose logs were empty"
for name in BETTER_AUTH_SECRET AUTH_INGRESS_SECRET AGENT_RUNTIME_SERVICE_TOKEN AGENT_GO_INTERNAL_TOKEN POSTGRES_PASSWORD AUTH_BOOTSTRAP_PASSWORD LOCAL_SEED_STAFF_PASSWORD; do
  value="${!name:-}"
  [ -n "$value" ] || fail "environment variable $name is empty"
  if grep -Fq -- "$value" "$TMP/logs"; then
    fail "logs contain secret $name"
  fi
done
pass "logs are retrievable and contain no test secrets"

for name in "${LEGACY_CONTAINERS[@]}"; do
  after="$(legacy_state "$name")"
  [ "$after" = "${LEGACY_BEFORE[$name]}" ] || fail "legacy container $name changed state: '${LEGACY_BEFORE[$name]}' -> '$after'"
done
pass "no legacy container was started or stopped"

echo "PASS: local core MVP stack acceptance"
