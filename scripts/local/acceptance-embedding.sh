#!/usr/bin/env bash
# Test-only deterministic Gate 3A embedding acceptance (local only).
# Requires integrated Anvil binaries services/api/cmd/knowledge-embedding-worker
# and services/api/cmd/knowledge-embed plus migration 000015. Uses the local
# deterministic embedding harness, never a live provider, and never prints
# provider keys or fixture content. Stops preserving named volumes unless
# KEEP=1. ACCEPT_RESET=1 resets only this project's guarded resources first.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

ENV_FILE="$ROOT/.env.local"
PROJECT=alulum-local-core
KEEP="${KEEP:-0}"
ACCEPT_RESET="${ACCEPT_RESET:-0}"
EVIDENCE_DIR="${EVIDENCE_DIR:-}"
PROJECT_VOLUMES=(alulum-local-core-pgdata alulum-local-core-redisdata alulum-local-core-agentdata alulum-local-core-knowledgedata)
WAHA_SESSION_VOLUME=alulum-local-core-wahasessiondata
PROFILE_ID="11111111-1111-4111-8111-111111111111"
FIXTURE_DOC_ID="39000000-0000-4000-8000-000000000021"
FIXTURE_VERSION_ID="39000000-0000-4000-8000-000000000022"
FIXTURE_CHUNK_ID="39000000-0000-4000-8000-000000000023"
FIXTURE_CONVERSATION_ID="39000000-0000-4000-8000-000000000024"
FIXTURE_MESSAGE_ID="39000000-0000-4000-8000-000000000025"
FIXTURE_RUN_ID="39000000-0000-4000-8000-000000000026"
FIXTURE_REQUEST_ID="gate3a-embedding-fixture-run-1"
FIXTURE_OWNER_ID="31000000-0000-4000-8000-000000000001"
FIXTURE_UNIT_ID="21000000-0000-4000-8000-000000000001"
FIXTURE_CHUNK_TEXT="alpha gamma gate3a embedding fixture document"
FIXTURE_QUERY="alpha delta"

COMPOSE=(docker compose --project-name "$PROJECT" \
  -f deployments/compose/docker-compose.yml \
  --env-file "$ENV_FILE")
TMP="$(mktemp -d)"
chmod 700 "$TMP"

if [ ! -f "$ROOT/services/api/cmd/knowledge-embedding-worker/main.go" ] ||
   [ ! -f "$ROOT/services/api/cmd/knowledge-embed/main.go" ]; then
  echo "SKIP: deterministic embedding acceptance awaits integrated services/api/cmd/knowledge-embedding-worker and cmd/knowledge-embed"
  rm -rf "$TMP"
  exit 0
fi

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

pass() {
  echo "ok: $*"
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

[ -f "$ENV_FILE" ] || fail "missing .env.local; run 'make local-config'"
set -a
# shellcheck disable=SC1090
. "$ENV_FILE"
set +a
POSTGRES_USER="${POSTGRES_USER:-alulum}"
POSTGRES_DB="${POSTGRES_DB:-alulum}"
[ -n "${AGENT_GO_INTERNAL_TOKEN:-}" ] || fail "AGENT_GO_INTERNAL_TOKEN is missing from .env.local"

# This acceptance always uses the deterministic local harness and ephemeral
# test-only bearer tokens, overriding any local evaluation values in-process
# without modifying .env.local and without printing the values.
VOYAGE_API_KEY="$(openssl rand -hex 16)"
NEURALWATT_API_KEY="$(openssl rand -hex 16)"
while [ "$NEURALWATT_API_KEY" = "$VOYAGE_API_KEY" ]; do
  NEURALWATT_API_KEY="$(openssl rand -hex 16)"
done
VOYAGE_API_BASE_URL="http://embedding-harness:8090/voyage"
NEURALWATT_API_BASE_URL="http://embedding-harness:8090/neuralwatt"
KNOWLEDGE_EMBEDDING_ENABLED="true"
export VOYAGE_API_KEY NEURALWATT_API_KEY VOYAGE_API_BASE_URL NEURALWATT_API_BASE_URL KNOWLEDGE_EMBEDDING_ENABLED

psql_scalar() {
  "${COMPOSE[@]}" exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "$1" | tr -d '[:space:]'
}

wait_job_success() {
  local service=$1 cid state code
  for _ in $(seq 1 90); do
    cid="$("${COMPOSE[@]}" ps -a -q "$service")"
    if [ -n "$cid" ]; then
      state="$(docker inspect -f '{{.State.Status}}' "$cid")"
      code="$(docker inspect -f '{{.State.ExitCode}}' "$cid")"
      if [ "$state" = "exited" ] && [ "$code" = "0" ]; then
        pass "one-shot $service completed"
        return 0
      fi
      if [ "$state" = "exited" ] && [ "$code" != "0" ]; then
        fail "one-shot $service exited with code $code"
      fi
    fi
    sleep 2
  done
  fail "one-shot $service did not complete"
}

wait_service_healthy() {
  local service=$1 cid health
  for _ in $(seq 1 90); do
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

if docker volume inspect "$WAHA_SESSION_VOLUME" >/dev/null 2>&1; then
  fail "optional real-WAHA volume $WAHA_SESSION_VOLUME exists; embedding acceptance requires it absent"
fi
existing=0
for volume in "${PROJECT_VOLUMES[@]}"; do
  docker volume inspect "$volume" >/dev/null 2>&1 && existing=1
done
if [ "$existing" = "1" ]; then
  if [ "$ACCEPT_RESET" = "1" ]; then
    COMPOSE_PROJECT_NAME=hostile CONFIRM=1 make local-reset >/dev/null \
      || fail "guarded project reset failed"
    pass "guarded reset cleared previous project volumes"
  else
    fail "project volumes already exist; run ACCEPT_RESET=1 or 'make local-reset CONFIRM=1' first"
  fi
fi
pass "starting from fresh project volumes"

"${COMPOSE[@]}" config --quiet || fail "embedding acceptance compose config is invalid"
UP_SERVICES=(postgres redis migrate auth-migrate seed api knowledge-embedding-worker embedding-harness)
"${COMPOSE[@]}" up -d --wait --wait-timeout 600 "${UP_SERVICES[@]}"
pass "compose up -d --wait completed for embedding acceptance"
wait_job_success migrate
wait_job_success auth-migrate
wait_job_success seed
wait_service_healthy postgres
wait_service_healthy redis
wait_service_healthy api
wait_service_healthy knowledge-embedding-worker
wait_service_healthy embedding-harness

for _ in $(seq 1 90); do
  if curl -fsS -o /dev/null --max-time 3 http://127.0.0.1:18080/health/ready 2>/dev/null; then
    break
  fi
  sleep 2
done
curl -fsS http://127.0.0.1:18080/health/ready >/dev/null \
  || fail "API /health/ready did not become ready"

owner_exists="$(psql_scalar "SELECT count(*) FROM users WHERE id = '$FIXTURE_OWNER_ID'")"
[ "$owner_exists" = "1" ] || fail "seeded local staff user $FIXTURE_OWNER_ID is missing"
pass "seeded local staff identity exists"

"${COMPOSE[@]}" exec -T postgres psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" >/dev/null <<SQL
UPDATE embedding_configs
SET status = 'active'
WHERE id = '$PROFILE_ID' AND status <> 'retired';

INSERT INTO knowledge_documents
  (id, title, education_unit_id, category, status, created_by)
VALUES
  ('$FIXTURE_DOC_ID', 'Gate 3A embedding acceptance fixture',
   '$FIXTURE_UNIT_ID', 'acceptance', 'published', '$FIXTURE_OWNER_ID');

INSERT INTO knowledge_document_versions
  (id, document_id, version_number, status, source_object_key,
   original_filename, mime_type, extraction, extraction_metadata,
   size_bytes, created_by, language, approved_at, published_by, published_at,
   valid_from, valid_until)
VALUES
  ('$FIXTURE_VERSION_ID', '$FIXTURE_DOC_ID', 1, 'published',
   'knowledge/$FIXTURE_UNIT_ID/$FIXTURE_DOC_ID/v1/gate3a-fixture.txt',
   'gate3a-fixture.txt', 'text/plain', '$FIXTURE_CHUNK_TEXT',
   '{"extractor":"rig-embedding-fixture"}', ${#FIXTURE_CHUNK_TEXT},
   '$FIXTURE_OWNER_ID', 'id', now(), '$FIXTURE_OWNER_ID', now(),
   CURRENT_DATE, NULL);

INSERT INTO knowledge_chunks
  (id, version_id, sequence, content)
VALUES
  ('$FIXTURE_CHUNK_ID', '$FIXTURE_VERSION_ID', 0, '$FIXTURE_CHUNK_TEXT');

INSERT INTO conversations
  (id, channel_id, owner_user_id, education_unit_id, title, status)
SELECT '$FIXTURE_CONVERSATION_ID', channels.id, '$FIXTURE_OWNER_ID',
       '$FIXTURE_UNIT_ID', 'Gate 3A embedding acceptance fixture', 'active'
FROM channels WHERE channels.key = 'web';

INSERT INTO messages
  (id, conversation_id, channel_id, direction, sender_type, content_type, content, status)
SELECT '$FIXTURE_MESSAGE_ID', '$FIXTURE_CONVERSATION_ID', channels.id,
       'inbound', 'contact', 'text', '$FIXTURE_QUERY', 'received'
FROM channels WHERE channels.key = 'web';

INSERT INTO agent_runs
  (id, conversation_id, trigger_message_id, request_id, trace_id, status, tool_policy, metadata)
VALUES
  ('$FIXTURE_RUN_ID', '$FIXTURE_CONVERSATION_ID', '$FIXTURE_MESSAGE_ID',
   '$FIXTURE_REQUEST_ID', 'gate3a-embedding-fixture-trace', 'running',
   '{"allowed_tools":["search_knowledge"]}'::jsonb, '{}'::jsonb);
SQL
pass "created published embedding fixture and active execution"

status_json="$("${COMPOSE[@]}" exec -T knowledge-embedding-worker /app/knowledge-embed status)"
jq -e --arg profile "$PROFILE_ID" '
  .profiles | any(.profile_id == $profile and .status == "active" and .eligible_chunks >= 1 and .vectorized_chunks == 0)
' <<<"$status_json" >/dev/null \
  || fail "embedding status did not report the active primary profile with an unvectorized eligible chunk"

search_before="$TMP/search-before.json"
before_status="$(curl -sS -o "$search_before" -w '%{http_code}' \
  -X POST http://127.0.0.1:18080/internal/v1/knowledge/search \
  -H "Authorization: Bearer $AGENT_GO_INTERNAL_TOKEN" \
  -H 'content-type: application/json' \
  --data "$(jq -nc --arg request_id "$FIXTURE_REQUEST_ID" --arg query "$FIXTURE_QUERY" '{request_id:$request_id,query:$query,limit:5}')")"
[ "$before_status" = "200" ] || fail "pre-backfill internal search returned HTTP $before_status"
jq -e '.results | length == 0' "$search_before" >/dev/null \
  || fail "pre-backfill FTS-only query unexpectedly returned results"
pass "pre-backfill query returns no results (FTS-only fallback, no vectors yet)"

dry_json="$("${COMPOSE[@]}" exec -T knowledge-embedding-worker /app/knowledge-embed backfill --profile "$PROFILE_ID" --dry-run)"
jq -e --arg profile "$PROFILE_ID" '
  .profile_id == $profile and .dry_run == true and .eligible_chunks >= 1 and .pending_chunks >= 1 and .enqueued == 0
' <<<"$dry_json" >/dev/null || fail "backfill dry-run did not report pending fixture work without enqueueing"
[ "$(psql_scalar "SELECT count(*) FROM knowledge_embedding_jobs WHERE chunk_id = '$FIXTURE_CHUNK_ID' AND embedding_config_id = '$PROFILE_ID'")" = "0" ] \
  || fail "backfill dry-run created an embedding job"
[ "$(psql_scalar "SELECT count(*) FROM knowledge_chunk_embeddings WHERE chunk_id = '$FIXTURE_CHUNK_ID' AND embedding_config_id = '$PROFILE_ID'")" = "0" ] \
  || fail "backfill dry-run created a vector"
pass "backfill dry-run enqueued nothing and created no vectors"

backfill_json="$("${COMPOSE[@]}" exec -T knowledge-embedding-worker /app/knowledge-embed backfill --profile "$PROFILE_ID")"
jq -e --arg profile "$PROFILE_ID" '
  .profile_id == $profile and .dry_run == false and .enqueued >= 1
' <<<"$backfill_json" >/dev/null || fail "backfill did not enqueue the fixture job"

job_state=""
for _ in $(seq 1 90); do
  job_state="$(psql_scalar "SELECT state FROM knowledge_embedding_jobs WHERE chunk_id = '$FIXTURE_CHUNK_ID' AND embedding_config_id = '$PROFILE_ID' ORDER BY created_at DESC LIMIT 1")"
  if [ "$job_state" = "succeeded" ]; then
    break
  fi
  if [ "$job_state" = "failed" ] || [ "$job_state" = "cancelled" ]; then
    fail "embedding job ended as $job_state"
  fi
  sleep 2
done
[ "$job_state" = "succeeded" ] || fail "embedding job did not succeed (state '$job_state')"

vector_row="$(psql_scalar "SELECT count(*) FROM knowledge_chunk_embeddings e JOIN knowledge_chunks c ON c.id = e.chunk_id WHERE e.chunk_id = '$FIXTURE_CHUNK_ID' AND e.embedding_config_id = '$PROFILE_ID' AND e.embedding IS NOT NULL AND e.content_sha256 = encode(sha256(convert_to(c.content, 'UTF8')), 'hex')")"
[ "$vector_row" = "1" ] || fail "stored embedding row missing, null, or content hash mismatch"
vector_dims="$(psql_scalar "SELECT array_length(string_to_array(trim(both '[]' from embedding::text), ','), 1) FROM knowledge_chunk_embeddings WHERE chunk_id = '$FIXTURE_CHUNK_ID' AND embedding_config_id = '$PROFILE_ID'")"
[ "$vector_dims" = "1024" ] || fail "stored embedding has $vector_dims dimensions, expected 1024"
[ "$(psql_scalar "SELECT status FROM knowledge_documents WHERE id = '$FIXTURE_DOC_ID'")" = "published" ] \
  || fail "document status changed during embedding processing"
[ "$(psql_scalar "SELECT status FROM knowledge_document_versions WHERE id = '$FIXTURE_VERSION_ID'")" = "published" ] \
  || fail "version status changed during embedding processing"
pass "worker processed the fake-provider job into a 1024-dimensional stored vector"

search_after="$TMP/search-after.json"
after_status="$(curl -sS -o "$search_after" -w '%{http_code}' \
  -X POST http://127.0.0.1:18080/internal/v1/knowledge/search \
  -H "Authorization: Bearer $AGENT_GO_INTERNAL_TOKEN" \
  -H 'content-type: application/json' \
  --data "$(jq -nc --arg request_id "$FIXTURE_REQUEST_ID" --arg query "$FIXTURE_QUERY" '{request_id:$request_id,query:$query,limit:5}')")"
[ "$after_status" = "200" ] || fail "post-backfill internal search returned HTTP $after_status"
jq -e --arg chunk "$FIXTURE_CHUNK_ID" '.results | any(.chunk_id == $chunk)' "$search_after" >/dev/null \
  || fail "hybrid retrieval did not return the vector-matched fixture chunk"
pass "hybrid retrieval returned the fixture chunk via the local fake provider"

"${COMPOSE[@]}" logs --no-color api knowledge-embedding-worker embedding-harness > "$TMP/embedding-logs.txt"
for value in "$VOYAGE_API_KEY" "$NEURALWATT_API_KEY" "$FIXTURE_CHUNK_TEXT" "$FIXTURE_QUERY"; do
  if grep -Fq -- "$value" "$TMP/embedding-logs.txt"; then
    fail "embedding service logs leaked a provider key or fixture content"
  fi
done
pass "embedding service logs contain no provider key or fixture content"

if [ -n "$EVIDENCE_DIR" ]; then
  mkdir -p "$EVIDENCE_DIR"
  {
    printf 'embedding_acceptance=passed\n'
    printf 'embedding_dry_run=passed\n'
    printf 'embedding_job_state=%s\n' "$job_state"
    printf 'embedding_vector_dimensions=%s\n' "$vector_dims"
    printf 'embedding_hybrid_retrieval=passed\n'
    printf 'embedding_log_secret_leak=false\n'
    printf 'embedding_log_content_leak=false\n'
  } > "$EVIDENCE_DIR/embedding-acceptance.txt"
fi

echo "PASS: deterministic Gate 3A embedding acceptance"
