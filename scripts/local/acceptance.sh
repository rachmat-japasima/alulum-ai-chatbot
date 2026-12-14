#!/usr/bin/env bash
# Local core MVP acceptance gate. Test-only; binds loopback only.
# KEEP=1 leaves the stack running. ACCEPT_RESET=1 resets only this project's
# own volumes before starting. The default stop preserves named volumes.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

ENV_FILE="$ROOT/.env.local"
PROJECT=alulum-local-core
COMPOSE=(docker compose --project-name "$PROJECT" -f deployments/compose/docker-compose.yml --env-file "$ENV_FILE")
PROJECT_VOLUMES=(alulum-local-core-pgdata alulum-local-core-redisdata alulum-local-core-agentdata alulum-local-core-knowledgedata)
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
KNOWLEDGE_A38="${KNOWLEDGE_A38:-0}"
EVIDENCE_DIR="${EVIDENCE_DIR:-}"
TMP="$(mktemp -d)"
if [ -n "$EVIDENCE_DIR" ]; then
  mkdir -p "$EVIDENCE_DIR"
fi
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

a38_evidence() {
  if [ -n "$EVIDENCE_DIR" ]; then
    printf '%s\n' "$1" >> "$EVIDENCE_DIR/knowledge-a38.txt"
  fi
}

a38_fail() {
  a38_evidence "knowledge-a38=failed"
  a38_evidence "reason=$1"
  fail "$1"
}

a38_error_summary() {
  local file=$1
  jq -r '[(.error.code // empty), (.error.message // empty), (.error.details.required_permission // empty)] | map(select(. != "")) | join("; ")' "$file" 2>/dev/null || true
}

run_knowledge_a38() {
  local email="${KNOWLEDGE_A38_EMAIL:-$LOCAL_SEED_STAFF_EMAIL}"
  local password="${KNOWLEDGE_A38_PASSWORD:-$LOCAL_SEED_STAFF_PASSWORD}"
  local unit_id="21000000-0000-4000-8000-000000000001"
  local cookie="$TMP/a38-cookies" status code permission doc_id version_id version_status revision
  local source_text="A38 workflow fixture unique retrieval token k9-a38-published-workflow"
  local request_id="${KNOWLEDGE_A38_REQUEST_ID:-}"
  [ -n "$email" ] && [ -n "$password" ] \
    || a38_fail "A38 blocked: set KNOWLEDGE_A38_EMAIL/KNOWLEDGE_A38_PASSWORD or LOCAL_SEED_STAFF_EMAIL/PASSWORD"
  if [ -n "$EVIDENCE_DIR" ]; then
    : > "$EVIDENCE_DIR/knowledge-a38.txt"
  fi
  a38_evidence "knowledge-a38=running"

  status="$(curl -sS -o "$TMP/a38-signin.json" -w '%{http_code}' -c "$cookie" \
    -X POST http://localhost:13000/api/auth/sign-in/email \
    -H 'content-type: application/json' \
    -H 'origin: http://localhost:13000' \
    -H 'sec-fetch-site: same-origin' \
    --data "$(jq -nc --arg email "$email" --arg password "$password" '{email:$email,password:$password}')")"
  [ "$status" = "200" ] || a38_fail "A38 blocked: BFF sign-in returned HTTP $status for $email"
  a38_evidence "sign_in=ok"

  printf '%s' "$source_text" > "$TMP/a38-source.txt"
  status="$(curl -sS -o "$TMP/a38-upload.json" -w '%{http_code}' -b "$cookie" \
    -X POST http://localhost:13000/api/v1/knowledge/documents \
    -H 'origin: http://localhost:13000' \
    -H 'sec-fetch-site: same-origin' \
    -H 'Idempotency-Key: k9-a38-upload-1' \
    -H 'Knowledge-Upload-Attempt: 1' \
    -F 'title=K9 A38 workflow fixture' \
    -F 'category=acceptance' \
    -F "education_unit_id=$unit_id" \
    -F "file=@$TMP/a38-source.txt;type=text/plain")"
  if [ "$status" != "201" ]; then
    code="$(jq -r '.error.code // empty' "$TMP/a38-upload.json" 2>/dev/null || true)"
    permission="$(jq -r '.error.details.required_permission // empty' "$TMP/a38-upload.json" 2>/dev/null || true)"
    if [ "$status" = "403" ] && [ -z "$permission" ] \
      && { [ "$code" = "FORBIDDEN" ] || [ "$code" = "SCOPE_FORBIDDEN" ]; }; then
      permission="knowledge.create"
    fi
    a38_fail "A38 blocked at upload: HTTP $status ${code}${permission:+ (required_permission=$permission)} for $email; $(a38_error_summary "$TMP/a38-upload.json")"
  fi
  doc_id="$(jq -r '.data.document.id // empty' "$TMP/a38-upload.json")"
  version_id="$(jq -r '.data.version.id // empty' "$TMP/a38-upload.json")"
  [[ "$doc_id" =~ ^[0-9a-f-]{36}$ ]] || a38_fail "A38 upload returned no document UUID"
  [[ "$version_id" =~ ^[0-9a-f-]{36}$ ]] || a38_fail "A38 upload returned no version UUID"
  a38_evidence "upload=ok document_id=$doc_id version_id=$version_id"

  revision=""
  for _ in $(seq 1 60); do
    status="$(curl -sS -o "$TMP/a38-version.json" -w '%{http_code}' -b "$cookie" \
      "http://localhost:13000/api/v1/knowledge/documents/$doc_id/versions/$version_id")"
    [ "$status" = "200" ] || a38_fail "A38 blocked reading version: HTTP $status $(a38_error_summary "$TMP/a38-version.json")"
    version_status="$(jq -r '.data.status // empty' "$TMP/a38-version.json")"
    if [ "$version_status" = "pending_review" ]; then
      revision="$(jq -r '.data.revision // empty' "$TMP/a38-version.json")"
      break
    fi
    if [ "$version_status" = "failed" ]; then
      a38_fail "A38 worker extraction failed: $(jq -r '.data.failure_code // empty' "$TMP/a38-version.json")"
    fi
    sleep 2
  done
  [ -n "$revision" ] || a38_fail "A38 blocked: worker extraction did not reach pending_review in 120s"
  a38_evidence "worker_extraction=pending_review"

  status="$(curl -sS -o "$TMP/a38-review.json" -w '%{http_code}' -b "$cookie" \
    -X POST "http://localhost:13000/api/v1/knowledge/documents/$doc_id/versions/$version_id/review" \
    -H 'content-type: application/json' \
    -H 'origin: http://localhost:13000' \
    -H 'sec-fetch-site: same-origin' \
    --data "$(jq -nc --argjson rev "$revision" '{expected_revision:$rev,decision:"approved",notes:"K9 A38 self-review"}')")"
  if [ "$status" != "200" ]; then
    permission=""
    if [ "$status" = "403" ]; then
      permission="; required_permission=knowledge.review"
    fi
    a38_fail "A38 blocked at review: HTTP $status $(a38_error_summary "$TMP/a38-review.json")$permission"
  fi
  revision="$(jq -r '.data.version.revision // empty' "$TMP/a38-review.json")"
  a38_evidence "self_review=approved"

  status="$(curl -sS -o "$TMP/a38-publish.json" -w '%{http_code}' -b "$cookie" \
    -X POST "http://localhost:13000/api/v1/knowledge/documents/$doc_id/versions/$version_id/publish" \
    -H 'content-type: application/json' \
    -H 'origin: http://localhost:13000' \
    -H 'sec-fetch-site: same-origin' \
    --data "$(jq -nc --argjson rev "$revision" '{expected_revision:$rev}')")"
  if [ "$status" != "200" ]; then
    permission=""
    if [ "$status" = "403" ]; then
      permission="; required_permission=knowledge.publish"
    fi
    a38_fail "A38 blocked at publish: HTTP $status $(a38_error_summary "$TMP/a38-publish.json")$permission"
  fi
  jq -e '.data.version.status == "published"' "$TMP/a38-publish.json" >/dev/null \
    || a38_fail "A38 publish returned status $(jq -r '.data.version.status // empty' "$TMP/a38-publish.json")"
  a38_evidence "publish=published"

  status="$(curl -sS -D "$TMP/a38-source.headers" -o "$TMP/a38-downloaded.txt" -w '%{http_code}' -b "$cookie" \
    "http://localhost:13000/api/v1/knowledge/documents/$doc_id/versions/$version_id/source")"
  [ "$status" = "200" ] || a38_fail "A38 blocked at source download: HTTP $status"
  cmp -s "$TMP/a38-source.txt" "$TMP/a38-downloaded.txt" \
    || a38_fail "A38 source download bytes differ from upload"
  grep -qi '^content-type: *text/plain' "$TMP/a38-source.headers" \
    || a38_fail "A38 source download Content-Type is not text/plain"
  grep -qi '^content-disposition: *attachment' "$TMP/a38-source.headers" \
    || a38_fail "A38 source download Content-Disposition is not attachment"
  a38_evidence "source_download=ok"

  if [ -z "$request_id" ]; then
    a38_fail "A38 blocked at published-only FTS retrieval: /internal/v1/knowledge/search requires an active running execution request_id; K9 base has no API-only active-run seam. Set KNOWLEDGE_A38_REQUEST_ID from a committed active run to complete retrieval"
  fi
  status="$(curl -sS -o "$TMP/a38-search.json" -w '%{http_code}' \
    -X POST http://127.0.0.1:18080/internal/v1/knowledge/search \
    -H "authorization: Bearer $AGENT_GO_INTERNAL_TOKEN" \
    -H 'content-type: application/json' \
    --data "$(jq -nc --arg request_id "$request_id" --arg query "A38 workflow fixture unique retrieval token" '{request_id:$request_id,query:$query,limit:5}')")"
  [ "$status" = "200" ] || a38_fail "A38 blocked at published-only FTS retrieval: HTTP $status $(a38_error_summary "$TMP/a38-search.json")"
  jq -e --arg doc "$doc_id" '.results | map(.document_id) | index($doc) != null' "$TMP/a38-search.json" >/dev/null \
    || a38_fail "A38 published-only FTS retrieval did not return the published document"
  a38_evidence "fts_retrieval=ok"
  a38_evidence "knowledge-a38=passed"
  pass "A38 full knowledge workflow passed without manual SQL"
}

[ -f "$ENV_FILE" ] || fail "missing .env.local; run 'make local-config'"
set -a
# shellcheck disable=SC1090
. "$ENV_FILE"
set +a
KNOWLEDGE_ROOT="${KNOWLEDGE_STORAGE_LOCAL_ROOT:-/var/lib/alulum/knowledge}"

for name in "${LEGACY_CONTAINERS[@]}"; do
  LEGACY_BEFORE["$name"]="$(legacy_state "$name")"
done
if [ -n "$EVIDENCE_DIR" ]; then
  for name in "${LEGACY_CONTAINERS[@]}"; do
    printf '%s=%s\n' "$name" "${LEGACY_BEFORE[$name]:-}"
  done > "$EVIDENCE_DIR/legacy-state-before.txt"
fi

"${COMPOSE[@]}" config --quiet || fail "compose config is invalid"
"${COMPOSE[@]}" config > "$TMP/rendered.yml"
jq -e '
  .name == "alulum-local-core" and
  .networks.internal.name == "alulum-local-core-internal" and
  .volumes.pgdata.name == "alulum-local-core-pgdata" and
  .volumes.redisdata.name == "alulum-local-core-redisdata" and
  .volumes.agentdata.name == "alulum-local-core-agentdata" and
  .volumes.knowledgedata.name == "alulum-local-core-knowledgedata"
' < <("${COMPOSE[@]}" config --format json) >/dev/null \
  || fail "compose project, network, or volume names are not explicit"
jq -e --arg backend "$KNOWLEDGE_ROOT" '
  . as $root |
  (.services["knowledge-worker"] != null) and
  (.services["knowledge-worker"].image == .services.api.image) and
  ((.services["knowledge-worker"].entrypoint // []) == ["/app/knowledge-worker"]) and
  (.services["knowledge-worker"].depends_on.postgres.condition == "service_healthy") and
  (.services["knowledge-worker"].depends_on.migrate.condition == "service_completed_successfully") and
  ((.services["knowledge-worker"].depends_on | has("redis")) | not) and
  ((.services["knowledge-worker"].environment | has("REDIS_URL")) | not) and
  (((.services["knowledge-worker"].ports // []) | length) == 0) and
  (.services["knowledge-worker"].stop_grace_period == "15s") and
  (.services["knowledge-worker"].healthcheck != null) and
  ((.services.api.volumes // []) | any(.source == "knowledgedata" and .target == $backend)) and
  ((.services["knowledge-worker"].volumes // []) | any(.source == "knowledgedata" and .target == $backend)) and
  (.services["knowledge-worker"].environment.KNOWLEDGE_WORKER_OWNER != "") and
  (.services["knowledge-worker"].environment.KNOWLEDGE_WORKER_BATCH != "") and
  (.services["knowledge-worker"].environment.KNOWLEDGE_WORKER_INTERVAL != "") and
  (.services["knowledge-worker"].environment.KNOWLEDGE_WORKER_LEASE != "") and
  (.services["knowledge-worker"].environment.KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT != "") and
  (["KNOWLEDGE_STORAGE_DRIVER", "KNOWLEDGE_STORAGE_LOCAL_ROOT",
    "KNOWLEDGE_MAX_FILE_BYTES", "KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES",
    "KNOWLEDGE_MAX_EXTRACTION_BYTES", "KNOWLEDGE_MAX_EXTRACTION_RUNES",
    "KNOWLEDGE_MAX_EXTRACTION_JSON_BYTES", "KNOWLEDGE_MAX_UPLOAD_ATTEMPTS",
    "KNOWLEDGE_MAX_CHUNK_RUNES", "KNOWLEDGE_MAX_CHUNKS",
    "KNOWLEDGE_MAX_DOCX_ENTRIES", "KNOWLEDGE_MAX_DOCX_ENTRY_BYTES",
    "KNOWLEDGE_MAX_DOCX_TOTAL_BYTES", "KNOWLEDGE_BODY_READ_TIMEOUT",
    "KNOWLEDGE_JOB_ATTENTION_AFTER", "KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL"] as $shared |
   $shared | all(. as $key |
     (($root.services.api.environment[$key] // "") != "") and
     ($root.services.api.environment[$key] == $root.services["knowledge-worker"].environment[$key])))
' < <("${COMPOSE[@]}" config --format json) >/dev/null \
  || fail "knowledge-worker wiring or shared knowledge environment drifted from the contract"
pass "knowledge-worker shares the API image, database dependency, volume, and knowledge environment; no Redis"
hostile_name="$(COMPOSE_PROJECT_NAME=hostile "${COMPOSE[@]}" config --format json | jq -r '.name')"
[ "$hostile_name" = "$PROJECT" ] \
  || fail "COMPOSE_PROJECT_NAME=hostile redirected project to '$hostile_name'"
pass "compose config is valid; CLI project/network/volume names beat COMPOSE_PROJECT_NAME"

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
  ((.services["agent-runtime"].ports // []) | length == 0) and
  ((.services["knowledge-worker"].ports // []) | length == 0)
' < <("${COMPOSE[@]}" config --format json) >/dev/null \
  || fail "published ports are not loopback-only or a backend service has a host port"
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
if [ -n "$EVIDENCE_DIR" ]; then
  "${COMPOSE[@]}" ps -a > "$EVIDENCE_DIR/compose-status.txt"
fi

for service in postgres redis api agent-runtime web knowledge-worker; do
  assert_service_healthy "$service"
done
for service in migrate auth-migrate seed; do
  assert_job_success "$service"
done

redis_ping="$("${COMPOSE[@]}" exec -T redis redis-cli ping | tr -d '\r')" \
  || fail "redis did not respond inside the Compose network"
[ "$redis_ping" = "PONG" ] || fail "redis ping returned '$redis_ping'"
"${COMPOSE[@]}" exec -T postgres pg_isready -U "$POSTGRES_USER" -d "$POSTGRES_DB" >/dev/null \
  || fail "pg_isready failed inside postgres"
pass "PostgreSQL and Redis are ready inside the Compose network"

version="$("${COMPOSE[@]}" exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc 'SELECT version FROM schema_migrations' | tr -d '[:space:]')"
[[ "$version" =~ ^[0-9]+$ ]] || fail "Go migration version is '$version', expected an integer of at least 12"
[ "$version" -ge 12 ] || fail "Go migration version is '$version', expected at least 12"
knowledge_jobs_table="$("${COMPOSE[@]}" exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name = 'knowledge_ingestion_jobs'" | tr -d '[:space:]')"
[ "$knowledge_jobs_table" = "1" ] || fail "knowledge_ingestion_jobs table is missing"
tables="$("${COMPOSE[@]}" exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'auth' AND table_name IN ('account','jwks','session','twoFactor','user','verification')" | tr -d '[:space:]')"
[ "$tables" = "6" ] || fail "Better Auth tables found: $tables/6"
if [ -n "$EVIDENCE_DIR" ]; then
  printf 'go_migration_version=%s\nauth_tables=%s\nknowledge_ingestion_jobs=%s\n' "$version" "$tables" "$knowledge_jobs_table" > "$EVIDENCE_DIR/migration.txt"
fi

wait_http http://127.0.0.1:18080/health/live "API /health/live"
wait_http http://127.0.0.1:18080/health/ready "API /health/ready"
"${COMPOSE[@]}" exec -T api wget -qO- http://agent-runtime:8081/health/live | jq -e '.status == "ok"' >/dev/null \
  || fail "ADK /health/live via the Compose network failed"
"${COMPOSE[@]}" exec -T api wget -qO- http://agent-runtime:8081/health/ready | jq -e '.status == "ready"' >/dev/null \
  || fail "ADK /health/ready via the Compose network failed"
pass "ADK liveness/readiness reachable from Go over the Compose network"
if [ -n "$EVIDENCE_DIR" ]; then
  {
    printf 'api_live: '; curl -fsS http://127.0.0.1:18080/health/live || echo unavailable
    printf 'api_ready: '; curl -fsS http://127.0.0.1:18080/health/ready || echo unavailable
    printf 'adk_live: '; "${COMPOSE[@]}" exec -T api wget -qO- http://agent-runtime:8081/health/live || echo unavailable
    printf 'adk_ready: '; "${COMPOSE[@]}" exec -T api wget -qO- http://agent-runtime:8081/health/ready || echo unavailable
    printf 'web: '; curl -fsS http://127.0.0.1:13000/api/health || echo unavailable
  } > "$EVIDENCE_DIR/health.txt"
fi

api_uid="$("${COMPOSE[@]}" exec -T api id -u | tr -d '[:space:]')"
api_gid="$("${COMPOSE[@]}" exec -T api id -g | tr -d '[:space:]')"
worker_uid="$("${COMPOSE[@]}" exec -T knowledge-worker id -u | tr -d '[:space:]')"
worker_gid="$("${COMPOSE[@]}" exec -T knowledge-worker id -g | tr -d '[:space:]')"
[ "$api_uid" = "65532" ] && [ "$api_gid" = "65532" ] \
  || fail "api runs as $api_uid:$api_gid, expected 65532:65532"
[ "$worker_uid" = "65532" ] && [ "$worker_gid" = "65532" ] \
  || fail "knowledge-worker runs as $worker_uid:$worker_gid, expected 65532:65532"
pass "api and knowledge-worker run as 65532:65532"

SHARED_MARKER_NAME=".k9-shared-volume-marker"
SHARED_MARKER_CONTENT="k9-shared-volume-marker-content"
"${COMPOSE[@]}" exec -T api sh -c 'printf "%s" "$1" > "$KNOWLEDGE_STORAGE_LOCAL_ROOT/$2"' sh "$SHARED_MARKER_CONTENT" "$SHARED_MARKER_NAME"
worker_marker="$("${COMPOSE[@]}" exec -T knowledge-worker sh -c 'cat "$KNOWLEDGE_STORAGE_LOCAL_ROOT/$1"' sh "$SHARED_MARKER_NAME" | tr -d '\r\n')"
[ "$worker_marker" = "$SHARED_MARKER_CONTENT" ] \
  || fail "knowledge-worker cannot read the marker written by api on the shared volume"
pass "api and knowledge-worker share the writable knowledge named volume"

"${COMPOSE[@]}" up -d --force-recreate --no-deps --wait --wait-timeout 120 knowledge-worker >/dev/null
wait_service_healthy knowledge-worker
worker_marker_after="$("${COMPOSE[@]}" exec -T knowledge-worker sh -c 'cat "$KNOWLEDGE_STORAGE_LOCAL_ROOT/$1"' sh "$SHARED_MARKER_NAME" | tr -d '\r\n')"
[ "$worker_marker_after" = "$SHARED_MARKER_CONTENT" ] \
  || fail "shared volume marker did not survive knowledge-worker replacement"
"${COMPOSE[@]}" exec -T api sh -c 'rm -f "$KNOWLEDGE_STORAGE_LOCAL_ROOT/$1"' sh "$SHARED_MARKER_NAME"
pass "shared volume marker survives knowledge-worker replacement and is cleaned"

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

wait_service_healthy knowledge-worker

# K9 readiness fixture: proves the PostgreSQL worker claim/lease/complete contract.
# This is NOT the final A38 workflow, which requires an identity with
# knowledge.create, knowledge.review, and knowledge.publish.
FIXTURE_DOC_ID="39000000-0000-4000-8000-000000000001"
FIXTURE_VERSION_ID="39000000-0000-4000-8000-000000000002"
FIXTURE_OBJECT_UUID="39000000-0000-4000-8000-000000000003"
FIXTURE_UNIT_ID="21000000-0000-4000-8000-000000000001"
FIXTURE_USER_ID="31000000-0000-4000-8000-000000000001"
FIXTURE_KEY="knowledge/$FIXTURE_UNIT_ID/$FIXTURE_DOC_ID/v1/$FIXTURE_OBJECT_UUID.txt"
FIXTURE_TEXT="K9 worker readiness fixture token $FIXTURE_VERSION_ID"
FIXTURE_SIZE="${#FIXTURE_TEXT}"
"${COMPOSE[@]}" exec -T api sh -c '
  target="$KNOWLEDGE_STORAGE_LOCAL_ROOT/$1"
  mkdir -p "$(dirname "$target")"
  printf "%s" "$2" > "$target"
  chmod 0640 "$target"
' sh "$FIXTURE_KEY" "$FIXTURE_TEXT"
"${COMPOSE[@]}" exec -T postgres psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" >/dev/null <<SQL
INSERT INTO knowledge_documents (id, title, education_unit_id, category, status, created_by)
VALUES ('$FIXTURE_DOC_ID', 'K9 worker readiness fixture (not A38)', '$FIXTURE_UNIT_ID', 'acceptance', 'processing', '$FIXTURE_USER_ID');
INSERT INTO knowledge_document_versions (
  id, document_id, version_number, status, source_object_key, original_filename,
  mime_type, size_bytes, created_by, language
) VALUES (
  '$FIXTURE_VERSION_ID', '$FIXTURE_DOC_ID', 1, 'processing', '$FIXTURE_KEY',
  'k9-readiness.txt', 'text/plain', $FIXTURE_SIZE, '$FIXTURE_USER_ID', 'id'
);
INSERT INTO knowledge_ingestion_jobs (version_id, job_kind, state)
VALUES ('$FIXTURE_VERSION_ID', 'extract', 'queued');
SQL
fixture_job_state=""
for _ in $(seq 1 60); do
  fixture_job_state="$("${COMPOSE[@]}" exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "SELECT state FROM knowledge_ingestion_jobs WHERE version_id = '$FIXTURE_VERSION_ID'" | tr -d '[:space:]')"
  [ "$fixture_job_state" = "succeeded" ] && break
  if [ "$fixture_job_state" = "failed" ] || [ "$fixture_job_state" = "cancelled" ]; then
    break
  fi
  sleep 2
done
fixture_row="$("${COMPOSE[@]}" exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tA -F '|' -c "SELECT jobs.state, COALESCE(jobs.last_error_code, ''), versions.status, COALESCE(versions.extraction, ''), jobs.attempts, jobs.fencing_generation FROM knowledge_ingestion_jobs jobs JOIN knowledge_document_versions versions ON versions.id = jobs.version_id WHERE jobs.version_id = '$FIXTURE_VERSION_ID'" | tr -d '\r')"
IFS='|' read -r fixture_state fixture_error fixture_version_state fixture_extraction fixture_attempts fixture_fencing <<< "$fixture_row"
[ "$fixture_state" = "succeeded" ] || fail "K9 readiness fixture job state is '$fixture_state' ($fixture_error), expected succeeded"
[ -z "$fixture_error" ] || fail "K9 readiness fixture job recorded error code '$fixture_error'"
[ "$fixture_version_state" = "pending_review" ] || fail "K9 readiness fixture version state is '$fixture_version_state', expected pending_review"
[[ "$fixture_extraction" == *"$FIXTURE_TEXT"* ]] \
  || fail "K9 readiness fixture extraction does not contain the fixture text"
if [ -n "$EVIDENCE_DIR" ]; then
  {
    printf 'fixture_kind=k9-worker-readiness-not-a38\n'
    printf 'document_id=%s\n' "$FIXTURE_DOC_ID"
    printf 'version_id=%s\n' "$FIXTURE_VERSION_ID"
    printf 'job_state=%s\n' "$fixture_state"
    printf 'last_error_code=%s\n' "$fixture_error"
    printf 'version_status=%s\n' "$fixture_version_state"
    printf 'attempts=%s\n' "$fixture_attempts"
    printf 'fencing_generation=%s\n' "$fixture_fencing"
    printf 'extraction_contains_fixture_text=true\n'
  } > "$EVIDENCE_DIR/knowledge-worker-fixture.txt"
fi
pass "K9 readiness fixture: worker claimed and completed extraction to pending_review (not A38)"

"${COMPOSE[@]}" logs --no-color knowledge-worker > "$TMP/worker-logs"
grep -Fq 'knowledge_worker_started' "$TMP/worker-logs" \
  || fail "knowledge-worker logs do not include knowledge_worker_started"
if grep -Fq -- "$FIXTURE_KEY" "$TMP/worker-logs"; then
  fail "knowledge-worker logs leak the source object key"
fi
if grep -Fq -- "$FIXTURE_TEXT" "$TMP/worker-logs"; then
  fail "knowledge-worker logs leak fixture content"
fi
pass "knowledge-worker logs include startup and leak neither source key nor content"

if [ -n "$EVIDENCE_DIR" ]; then
  {
    printf 'knowledge_worker_healthy=ok\n'
    printf 'knowledge_worker_image_matches_api=ok\n'
    printf 'knowledge_worker_depends_postgres_migrate_no_redis=ok\n'
    printf 'knowledge_worker_no_host_port=true\n'
    printf 'api_uid=%s\napi_gid=%s\n' "$api_uid" "$api_gid"
    printf 'knowledge_worker_uid=%s\nknowledge_worker_gid=%s\n' "$worker_uid" "$worker_gid"
    printf 'shared_volume_marker=ok\n'
    printf 'worker_recreate_marker=ok\n'
    printf 'worker_log_started=ok\n'
    printf 'worker_log_source_key_leak=false\n'
    printf 'worker_log_content_leak=false\n'
    printf 'k9_readiness_fixture=passed-not-a38\n'
  } > "$EVIDENCE_DIR/knowledge.txt"
fi

"${COMPOSE[@]}" logs --no-color > "$TMP/logs"
[ -s "$TMP/logs" ] || fail "compose logs were empty"
for name in BETTER_AUTH_SECRET AUTH_INGRESS_SECRET AGENT_RUNTIME_SERVICE_TOKEN AGENT_GO_INTERNAL_TOKEN POSTGRES_PASSWORD DATABASE_URL AUTH_BOOTSTRAP_PASSWORD LOCAL_SEED_STAFF_PASSWORD AUTH_BOOTSTRAP_TOKEN_EXPECTED AUTH_BOOTSTRAP_TOKEN_SUPPLIED; do
  value="${!name:-}"
  if [ -z "$value" ]; then
    echo "skipping empty secret variable $name"
    continue
  fi
  if grep -Fq -- "$value" "$TMP/logs"; then
    fail "logs contain secret $name"
  fi
done
if [ -n "$EVIDENCE_DIR" ]; then
  cp "$TMP/logs" "$EVIDENCE_DIR/service-logs.txt"
fi
pass "logs are retrievable and contain none of the non-empty asserted secrets"

for name in "${LEGACY_CONTAINERS[@]}"; do
  after="$(legacy_state "$name")"
  [ "$after" = "${LEGACY_BEFORE[$name]}" ] || fail "legacy container $name changed state: '${LEGACY_BEFORE[$name]}' -> '$after'"
done
if [ -n "$EVIDENCE_DIR" ]; then
  for name in "${LEGACY_CONTAINERS[@]}"; do
    printf '%s=%s\n' "$name" "$(legacy_state "$name")"
  done > "$EVIDENCE_DIR/legacy-state-after.txt"
fi

if [ "$KNOWLEDGE_A38" != "1" ]; then
  echo "SKIP: A38 full workflow not run"
  if [ -n "$EVIDENCE_DIR" ]; then
    printf 'knowledge-a38=not-run\n' > "$EVIDENCE_DIR/knowledge-a38.txt"
  fi
else
  run_knowledge_a38
fi

echo "PASS: local core MVP stack acceptance"
