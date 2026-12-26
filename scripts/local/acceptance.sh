#!/usr/bin/env bash
# Local core MVP acceptance gate. Test-only; binds loopback only.
# KEEP=1 leaves the stack running. ACCEPT_RESET=1 resets only this project's
# own volumes before starting. The default stop preserves named volumes.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

ENV_FILE="$ROOT/.env.local"
PROJECT=alulum-local-core
KEEP="${KEEP:-0}"
ACCEPT_RESET="${ACCEPT_RESET:-0}"
KNOWLEDGE_A38="${KNOWLEDGE_A38:-0}"
EVIDENCE_DIR="${EVIDENCE_DIR:-}"
COMPOSE_FILES=(-f deployments/compose/docker-compose.yml)
if [ "$KNOWLEDGE_A38" = "1" ]; then
  COMPOSE_FILES+=(-f deployments/compose/docker-compose.a38.yml)
fi
COMPOSE=(docker compose --project-name "$PROJECT" "${COMPOSE_FILES[@]}" --env-file "$ENV_FILE")
PROJECT_VOLUMES=(alulum-local-core-pgdata alulum-local-core-redisdata alulum-local-core-agentdata alulum-local-core-knowledgedata)
WAHA_SESSION_VOLUME=alulum-local-core-wahasessiondata
HAS_WAHA_WORKER=0
if [ -f "$ROOT/services/api/cmd/whatsapp-worker/main.go" ]; then
  HAS_WAHA_WORKER=1
fi
HAS_EMBEDDING_WORKER=0
if [ -f "$ROOT/services/api/cmd/knowledge-embedding-worker/main.go" ]; then
  HAS_EMBEDDING_WORKER=1
fi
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

A38_REVISION=""
A38_SSE_FILE=""
A38_ANSWER=""

a38_wait_pending_review() {
  local label=$1 doc_id=$2 version_id=$3 cookie=$4
  local status version_status
  A38_REVISION=""
  for _ in $(seq 1 60); do
    status="$(curl -sS -o "$TMP/a38-version-$label.json" -w '%{http_code}' -b "$cookie" \
      "http://localhost:13000/api/v1/knowledge/documents/$doc_id/versions/$version_id")"
    [ "$status" = "200" ] || a38_fail "A38 $label version read returned HTTP $status: $(a38_error_summary "$TMP/a38-version-$label.json")"
    version_status="$(jq -r '.data.status // empty' "$TMP/a38-version-$label.json")"
    if [ "$version_status" = "pending_review" ]; then
      A38_REVISION="$(jq -r '.data.revision // empty' "$TMP/a38-version-$label.json")"
      [[ "$A38_REVISION" =~ ^[0-9]+$ ]] || a38_fail "A38 $label version returned no revision"
      return 0
    fi
    if [ "$version_status" = "failed" ]; then
      a38_fail "A38 $label worker extraction failed: $(jq -r '.data.failure_code // empty' "$TMP/a38-version-$label.json")"
    fi
    sleep 2
  done
  a38_fail "A38 $label worker extraction did not reach pending_review in 120s"
}

a38_review_publish() {
  local label=$1 doc_id=$2 version_id=$3 revision=$4 cookie=$5
  local status review_revision published_status
  status="$(curl -sS -o "$TMP/a38-review-$label.json" -w '%{http_code}' -b "$cookie" \
    -X POST "http://localhost:13000/api/v1/knowledge/documents/$doc_id/versions/$version_id/review" \
    -H 'content-type: application/json' \
    -H 'origin: http://localhost:13000' \
    -H 'sec-fetch-site: same-origin' \
    --data "$(jq -nc --argjson rev "$revision" --arg notes "A38 $label self-review" '{expected_revision:$rev,decision:"approved",notes:$notes}')")"
  [ "$status" = "200" ] || a38_fail "A38 $label review returned HTTP $status: $(a38_error_summary "$TMP/a38-review-$label.json")"
  jq -e '.data.version.status == "approved"' "$TMP/a38-review-$label.json" >/dev/null \
    || a38_fail "A38 $label review status is $(jq -r '.data.version.status // empty' "$TMP/a38-review-$label.json")"
  review_revision="$(jq -r '.data.version.revision // empty' "$TMP/a38-review-$label.json")"
  [[ "$review_revision" =~ ^[0-9]+$ ]] || a38_fail "A38 $label review returned no revision"

  status="$(curl -sS -o "$TMP/a38-publish-$label.json" -w '%{http_code}' -b "$cookie" \
    -X POST "http://localhost:13000/api/v1/knowledge/documents/$doc_id/versions/$version_id/publish" \
    -H 'content-type: application/json' \
    -H 'origin: http://localhost:13000' \
    -H 'sec-fetch-site: same-origin' \
    --data "$(jq -nc --argjson rev "$review_revision" '{expected_revision:$rev}')")"
  [ "$status" = "200" ] || a38_fail "A38 $label publish returned HTTP $status: $(a38_error_summary "$TMP/a38-publish-$label.json")"
  published_status="$(jq -r '.data.version.status // empty' "$TMP/a38-publish-$label.json")"
  [ "$published_status" = "published" ] || a38_fail "A38 $label publish returned status $published_status"
}

a38_send_message() {
  local label=$1 message=$2 key=$3 cookie=$4 conversation_id=$5
  local status payload="$TMP/a38-$label-payload.json" sse="$TMP/a38-$label.sse" headers="$TMP/a38-$label.headers"
  jq -nc --arg message "$message" '{message:$message}' > "$payload"
  chmod 600 "$payload"
  if ! status="$(curl -sS -N --max-time 90 -D "$headers" -o "$sse" -w '%{http_code}' -b "$cookie" \
    -X POST "http://localhost:13000/api/v1/conversations/$conversation_id/messages" \
    -H 'content-type: application/json' \
    -H 'origin: http://localhost:13000' \
    -H 'sec-fetch-site: same-origin' \
    -H "Idempotency-Key: $key" \
    --data-binary @"$payload")"; then
    rm -f "$payload"
    a38_fail "A38 $label message SSE request failed"
  fi
  rm -f "$payload"
  [ "$status" = "200" ] || a38_fail "A38 $label message returned HTTP $status"
  grep -qi '^content-type: *text/event-stream' "$headers" || a38_fail "A38 $label response is not text/event-stream"
  A38_SSE_FILE="$sse"
}

a38_parse_sse() {
  local label=$1 file=$2
  local events="$TMP/a38-$label.events.jsonl"
  A38_ANSWER=""
  sed -n 's/^data: //p' "$file" > "$events"
  [ -s "$events" ] || a38_fail "A38 $label SSE stream had no JSON events"
  jq -s -e 'any(.[]; .type == "finish") and (all(.[]; .type != "error"))' "$events" >/dev/null \
    || a38_fail "A38 $label SSE stream did not complete with finish"
  A38_ANSWER="$(jq -rs '[.[] | select(.type == "text-delta") | .delta] | join("")' "$events")"
}

a38_adk_stats() {
  "${COMPOSE[@]}" exec -T agent-runtime python -c \
    'import urllib.request; print(urllib.request.urlopen("http://127.0.0.1:8081/test/stats", timeout=5).read().decode())'
}

run_knowledge_a38() {
  local admin_email="${LOCAL_SEED_ADMIN_EMAIL:-local-admin@example.test}"
  local admin_password="${LOCAL_SEED_ADMIN_PASSWORD:-local-test-only-admin-password-12345}"
  local unit_id="21000000-0000-4000-8000-000000000001"
  local cookie="$TMP/a38-cookies" status code revision
  local doc_id v1_id v2_id conv_id v1_chunks calls empty_count stats_json
  local admin_permissions totp_code run_key v1_token v2_token v1_text v2_text
  local v1_source="$TMP/a38-source-v1.txt" v2_source="$TMP/a38-source-v2.txt"
  local expected_no_source="Tidak ditemukan sumber resmi yang relevan."

  umask 077
  [ "${#admin_password}" -ge 12 ] || a38_fail "A38 admin seed password must be at least 12 characters"
  if [ -n "$EVIDENCE_DIR" ]; then
    : > "$EVIDENCE_DIR/knowledge-a38.txt"
  fi
  a38_evidence "knowledge-a38=running"

  A38_ADMIN_EMAIL="$admin_email" A38_ADMIN_PASSWORD="$admin_password" node -e \
    'process.stdout.write(JSON.stringify({email: process.env.A38_ADMIN_EMAIL, password: process.env.A38_ADMIN_PASSWORD}))' \
    > "$TMP/a38-admin-signin-payload.json"
  status="$(curl -sS -o "$TMP/a38-admin-signin-response.json" -w '%{http_code}' -c "$cookie" \
    -X POST http://localhost:13000/api/auth/sign-in/email \
    -H 'content-type: application/json' \
    -H 'origin: http://localhost:13000' \
    -H 'sec-fetch-site: same-origin' \
    --data-binary @"$TMP/a38-admin-signin-payload.json")"
  rm -f "$TMP/a38-admin-signin-payload.json"
  [ "$status" = "200" ] || a38_fail "A38 admin sign-in returned HTTP $status"
  a38_evidence "sign_in=ok"

  status="$(curl -sS -o "$TMP/a38-pre-mfa.json" -w '%{http_code}' -b "$cookie" \
    http://localhost:13000/api/v1/auth/me)"
  [ "$status" = "403" ] || a38_fail "A38 pre-MFA gate returned HTTP $status, expected 403"
  code="$(jq -r '.error.code // empty' "$TMP/a38-pre-mfa.json")"
  [ "$code" = "MFA_REQUIRED" ] || a38_fail "A38 pre-MFA gate code is '${code:-empty}', expected MFA_REQUIRED"
  a38_evidence "pre_mfa_gate=403 $code"
  a38_evidence "pre_mfa_gate_code=$code"

  A38_ADMIN_PASSWORD="$admin_password" node -e \
    'process.stdout.write(JSON.stringify({password: process.env.A38_ADMIN_PASSWORD, method: "totp"}))' \
    > "$TMP/a38-mfa-enable-payload.json"
  status="$(curl -sS -o "$TMP/a38-mfa-enable.json" -w '%{http_code}' -b "$cookie" -c "$cookie" \
    -X POST http://localhost:13000/api/auth/two-factor/enable \
    -H 'content-type: application/json' \
    -H 'origin: http://localhost:13000' \
    -H 'sec-fetch-site: same-origin' \
    --data-binary @"$TMP/a38-mfa-enable-payload.json")"
  rm -f "$TMP/a38-mfa-enable-payload.json"
  chmod 600 "$TMP/a38-mfa-enable.json" 2>/dev/null || true
  if [ "$status" != "200" ]; then
    rm -f "$TMP/a38-mfa-enable.json"
    a38_fail "A38 MFA enrollment returned HTTP $status"
  fi
  if ! totp_code="$(node "$ROOT/scripts/local/totp.mjs" "$TMP/a38-mfa-enable.json")"; then
    rm -f "$TMP/a38-mfa-enable.json"
    a38_fail "A38 MFA enrollment response did not contain a usable TOTP URI"
  fi
  rm -f "$TMP/a38-mfa-enable.json"
  [ -n "$totp_code" ] || a38_fail "A38 TOTP helper returned no code"

  A38_TOTP_CODE="$totp_code" node -e \
    'process.stdout.write(JSON.stringify({code: process.env.A38_TOTP_CODE, trustDevice: false}))' \
    > "$TMP/a38-mfa-verify-payload.json"
  totp_code=""
  status="$(curl -sS -o "$TMP/a38-mfa-verify.json" -w '%{http_code}' -b "$cookie" -c "$cookie" \
    -X POST http://localhost:13000/api/auth/two-factor/verify-totp \
    -H 'content-type: application/json' \
    -H 'origin: http://localhost:13000' \
    -H 'sec-fetch-site: same-origin' \
    --data-binary @"$TMP/a38-mfa-verify-payload.json")"
  rm -f "$TMP/a38-mfa-verify-payload.json" "$TMP/a38-mfa-verify.json"
  [ "$status" = "200" ] || a38_fail "A38 TOTP verification returned HTTP $status"
  a38_evidence "mfa_enrolled=ok"

  status="$(curl -sS -o "$TMP/a38-me.json" -w '%{http_code}' -b "$cookie" \
    http://localhost:13000/api/v1/auth/me)"
  [ "$status" = "200" ] || a38_fail "A38 post-MFA /auth/me returned HTTP $status: $(a38_error_summary "$TMP/a38-me.json")"
  jq -e --arg email "$admin_email" '.data.user.email == $email' "$TMP/a38-me.json" >/dev/null \
    || a38_fail "A38 admin /auth/me returned an unexpected identity"
  jq -e '
    (.data.permissions | index("knowledge.create") != null) and
    (.data.permissions | index("knowledge.review") != null) and
    (.data.permissions | index("knowledge.publish") != null)
  ' "$TMP/a38-me.json" >/dev/null || a38_fail "A38 admin lacks knowledge permissions"
  jq -e --arg unit "$unit_id" '
    [.data.roles[] | select(.role_key == "administrator" and .scope_type == "unit" and ((.education_unit_ids // []) | index($unit) != null))] | length > 0
  ' "$TMP/a38-me.json" >/dev/null || a38_fail "A38 admin lacks the active unit-scoped administrator assignment"
  admin_permissions="$(jq -r '[.data.permissions[] | select(. == "knowledge.create" or . == "knowledge.review" or . == "knowledge.publish")] | join(",")' "$TMP/a38-me.json")"
  a38_evidence "admin_permissions=$admin_permissions"
  a38_evidence "unit_scope=$unit_id role=administrator scope_type=unit"

  run_key="$(openssl rand -hex 6)"
  v1_token="a38v1token${run_key}"
  v2_token="a38v2token${run_key}"
  v1_text="Syarat PPDB pendaftaran versi satu ${v1_token}"
  v2_text="Syarat PPDB pendaftaran versi dua ${v2_token}"
  printf '%s' "$v1_text" > "$v1_source"

  status="$(curl -sS -o "$TMP/a38-upload-v1.json" -w '%{http_code}' -b "$cookie" \
    -X POST http://localhost:13000/api/v1/knowledge/documents \
    -H 'origin: http://localhost:13000' \
    -H 'sec-fetch-site: same-origin' \
    -H "Idempotency-Key: a38-${run_key}-v1-upload" \
    -H 'Knowledge-Upload-Attempt: 1' \
    -F 'title=A38 published knowledge workflow fixture' \
    -F 'category=acceptance' \
    -F 'language=id' \
    -F "education_unit_id=$unit_id" \
    -F "file=@$v1_source;type=text/plain;filename=a38-v1.txt")"
  [ "$status" = "201" ] || a38_fail "A38 v1 upload returned HTTP $status: $(a38_error_summary "$TMP/a38-upload-v1.json")"
  doc_id="$(jq -r '.data.document.id // empty' "$TMP/a38-upload-v1.json")"
  v1_id="$(jq -r '.data.version.id // empty' "$TMP/a38-upload-v1.json")"
  [[ "$doc_id" =~ ^[0-9a-f-]{36}$ ]] || a38_fail "A38 v1 upload returned no document UUID"
  [[ "$v1_id" =~ ^[0-9a-f-]{36}$ ]] || a38_fail "A38 v1 upload returned no version UUID"
  a38_evidence "upload=ok document_id=$doc_id version_id=$v1_id"
  a38_evidence "v1_upload=ok document_id=$doc_id version_id=$v1_id"

  a38_wait_pending_review v1 "$doc_id" "$v1_id" "$cookie"
  revision="$A38_REVISION"
  a38_evidence "worker_extraction=pending_review"
  a38_evidence "v1_worker_extraction=pending_review"
  a38_review_publish v1 "$doc_id" "$v1_id" "$revision" "$cookie"
  a38_evidence "self_review=approved"
  a38_evidence "v1_self_review=approved"
  a38_evidence "publish=published"
  a38_evidence "v1_publish=published"

  status="$(curl -sS -o "$TMP/a38-version-v1-published.json" -w '%{http_code}' -b "$cookie" \
    "http://localhost:13000/api/v1/knowledge/documents/$doc_id/versions/$v1_id")"
  [ "$status" = "200" ] || a38_fail "A38 v1 published confirmation returned HTTP $status"
  jq -e '.data.status == "published"' "$TMP/a38-version-v1-published.json" >/dev/null \
    || a38_fail "A38 v1 status is $(jq -r '.data.status // empty' "$TMP/a38-version-v1-published.json"), expected published"

  printf '%s' "$v2_text" > "$v2_source"
  status="$(curl -sS -o "$TMP/a38-upload-v2.json" -w '%{http_code}' -b "$cookie" \
    -X POST "http://localhost:13000/api/v1/knowledge/documents/$doc_id/versions" \
    -H 'origin: http://localhost:13000' \
    -H 'sec-fetch-site: same-origin' \
    -H "Idempotency-Key: a38-${run_key}-v2-upload" \
    -H 'Knowledge-Upload-Attempt: 1' \
    -F 'version_notes=A38 version two' \
    -F 'language=id' \
    -F "file=@$v2_source;type=text/plain;filename=a38-v2.txt")"
  [ "$status" = "201" ] || a38_fail "A38 v2 upload returned HTTP $status: $(a38_error_summary "$TMP/a38-upload-v2.json")"
  v2_id="$(jq -r '.data.version.id // empty' "$TMP/a38-upload-v2.json")"
  [[ "$v2_id" =~ ^[0-9a-f-]{36}$ ]] || a38_fail "A38 v2 upload returned no version UUID"
  [ "$v2_id" != "$v1_id" ] || a38_fail "A38 v2 upload reused the v1 version UUID"
  jq -e '.data.version.version_number == 2' "$TMP/a38-upload-v2.json" >/dev/null \
    || a38_fail "A38 v2 upload did not create version number 2"
  a38_evidence "v2_upload=ok document_id=$doc_id version_id=$v2_id"

  a38_wait_pending_review v2 "$doc_id" "$v2_id" "$cookie"
  revision="$A38_REVISION"
  a38_evidence "worker_extraction=pending_review"
  a38_evidence "v2_worker_extraction=pending_review"
  a38_review_publish v2 "$doc_id" "$v2_id" "$revision" "$cookie"
  a38_evidence "self_review=approved"
  a38_evidence "v2_self_review=approved"
  a38_evidence "publish=published"
  a38_evidence "v2_publish=published"

  status="$(curl -sS -o "$TMP/a38-version-v1-after-v2.json" -w '%{http_code}' -b "$cookie" \
    "http://localhost:13000/api/v1/knowledge/documents/$doc_id/versions/$v1_id")"
  [ "$status" = "200" ] || a38_fail "A38 v1 superseded check returned HTTP $status"
  jq -e '.data.status == "superseded"' "$TMP/a38-version-v1-after-v2.json" >/dev/null \
    || a38_fail "A38 v1 status is $(jq -r '.data.status // empty' "$TMP/a38-version-v1-after-v2.json"), expected superseded"
  a38_evidence "v1_superseded=true"

  status="$(curl -sS -o "$TMP/a38-version-v2-published.json" -w '%{http_code}' -b "$cookie" \
    "http://localhost:13000/api/v1/knowledge/documents/$doc_id/versions/$v2_id")"
  [ "$status" = "200" ] || a38_fail "A38 v2 published check returned HTTP $status"
  jq -e '.data.status == "published"' "$TMP/a38-version-v2-published.json" >/dev/null \
    || a38_fail "A38 v2 status is $(jq -r '.data.status // empty' "$TMP/a38-version-v2-published.json"), expected published"
  a38_evidence "v2_published=true"

  v1_chunks="$("${COMPOSE[@]}" exec -T postgres psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc \
    "SELECT count(*) FROM knowledge_chunks WHERE version_id = '$v1_id'" | tr -d '[:space:]')"
  [[ "$v1_chunks" =~ ^[0-9]+$ ]] || a38_fail "A38 v1 chunk count query returned '$v1_chunks'"
  [ "$v1_chunks" -gt 0 ] || a38_fail "A38 v1 chunks are missing after supersede"
  a38_evidence "v1_chunks_exist=true count=$v1_chunks"

  status="$(curl -sS -D "$TMP/a38-source-v2.headers" -o "$TMP/a38-downloaded-v2.txt" -w '%{http_code}' -b "$cookie" \
    "http://localhost:13000/api/v1/knowledge/documents/$doc_id/versions/$v2_id/source")"
  [ "$status" = "200" ] || a38_fail "A38 v2 source download returned HTTP $status"
  cmp -s "$v2_source" "$TMP/a38-downloaded-v2.txt" \
    || a38_fail "A38 v2 source download bytes differ from upload"
  grep -qi '^content-type: *text/plain' "$TMP/a38-source-v2.headers" \
    || a38_fail "A38 v2 source download Content-Type is not text/plain"
  grep -qi '^content-disposition: *attachment' "$TMP/a38-source-v2.headers" \
    || a38_fail "A38 v2 source download Content-Disposition is not attachment"
  a38_evidence "source_download=ok"

  "${COMPOSE[@]}" exec -T agent-runtime python -c \
    'import urllib.request; urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:8081/test/reset", data=b"{}", method="POST"), timeout=5).read()' \
    >/dev/null
  status="$(curl -sS -o "$TMP/a38-conversation.json" -w '%{http_code}' -b "$cookie" \
    -X POST http://localhost:13000/api/v1/conversations \
    -H 'content-type: application/json' \
    -H 'origin: http://localhost:13000' \
    -H 'sec-fetch-site: same-origin' \
    --data "$(jq -nc --arg unit "$unit_id" '{education_unit_id:$unit,title:"A38 published-only retrieval"}')")"
  [ "$status" = "201" ] || a38_fail "A38 conversation create returned HTTP $status: $(a38_error_summary "$TMP/a38-conversation.json")"
  conv_id="$(jq -r '.data.id // empty' "$TMP/a38-conversation.json")"
  [[ "$conv_id" =~ ^[0-9a-f-]{36}$ ]] || a38_fail "A38 conversation create returned no UUID"

  a38_send_message v2 "syarat $v2_token" "a38-${run_key}-msg-v2" "$cookie" "$conv_id"
  a38_parse_sse v2 "$A38_SSE_FILE"
  [ -n "$A38_ANSWER" ] || a38_fail "A38 published retrieval returned an empty answer"
  [[ "$A38_ANSWER" == *"versi dua"* && "$A38_ANSWER" == *"$v2_token"* ]] \
    || a38_fail "A38 published retrieval answer did not contain v2 content and token"
  calls="$(a38_adk_stats | jq -r '.counters.knowledge_calls // 0')"
  [ "$calls" = "1" ] || a38_fail "A38 published retrieval knowledge_calls is $calls, expected 1"
  a38_evidence "published_retrieval=ok"
  a38_evidence "knowledge_calls_after_published=$calls"

  a38_send_message superseded "syarat $v1_token" "a38-${run_key}-msg-v1" "$cookie" "$conv_id"
  a38_parse_sse superseded "$A38_SSE_FILE"
  [ "$A38_ANSWER" = "$expected_no_source" ] \
    || a38_fail "A38 superseded retrieval did not return the fixed no-source answer"
  [[ "$A38_ANSWER" != *"$v1_token"* ]] || a38_fail "A38 superseded retrieval leaked the v1 token"
  stats_json="$(a38_adk_stats)"
  calls="$(jq -r '.counters.knowledge_calls // 0' <<< "$stats_json")"
  empty_count="$(jq -r '.counters.knowledge_empty // 0' <<< "$stats_json")"
  [ "$calls" = "2" ] || a38_fail "A38 superseded retrieval knowledge_calls is $calls, expected 2"
  [ "$empty_count" = "1" ] || a38_fail "A38 superseded retrieval knowledge_empty is $empty_count, expected 1"
  a38_evidence "superseded_exclusion=ok"
  a38_evidence "no_source=ok"
  a38_evidence "knowledge_empty=$empty_count"
  a38_evidence "knowledge_calls=$calls"

  if "${COMPOSE[@]}" logs --no-color | grep -Fq -- "$admin_password"; then
    a38_fail "A38 logs contain the admin seed password"
  fi
  a38_evidence "knowledge-a38=passed"
  pass "A38 full knowledge workflow passed without manual SQL"
}

[ -f "$ENV_FILE" ] || fail "missing .env.local; run 'make local-config'"
set -a
# shellcheck disable=SC1090
. "$ENV_FILE"
set +a
KNOWLEDGE_ROOT="${KNOWLEDGE_STORAGE_LOCAL_ROOT:-/var/lib/alulum/knowledge}"
LOCAL_SEED_ADMIN_EMAIL="${LOCAL_SEED_ADMIN_EMAIL:-local-admin@example.test}"
LOCAL_SEED_ADMIN_PASSWORD="${LOCAL_SEED_ADMIN_PASSWORD:-local-test-only-admin-password-12345}"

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
  .volumes.knowledgedata.name == "alulum-local-core-knowledgedata" and
  (.volumes | length == 4) and
  ((.volumes | has("wahasessiondata")) | not) and
  ((.services | has("waha-real")) | not) and
  ((.services.web.healthcheck.test | tostring) | contains("/api/health/live")) and
  (((.services.web.healthcheck.test | tostring) | contains("/api/health/ready")) | not) and
  ((.services.api.depends_on | has("redis")) | not) and
  (.services.api.stop_grace_period == "20s") and
  ((.services.api.healthcheck.test | tostring) | contains("/health/ready")) and
  (.services.api.environment.REDIS_URL != "") and
  (.services.redis.healthcheck != null) and
  ((.services["agent-runtime"].healthcheck.test | tostring) | contains("/health/ready")) and
  (((.services["agent-runtime"].healthcheck.test | tostring) | contains("/health/live")) | not)
' < <("${COMPOSE[@]}" config --format json) >/dev/null \
  || fail "compose project, network, volume names, API Redis/grace, ADK readiness, or web liveness healthcheck drifted"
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
  (.services["knowledge-worker"].stop_grace_period == "60s" or .services["knowledge-worker"].stop_grace_period == "1m0s") and
  (.services["knowledge-worker"].healthcheck.test == ["CMD", "/app/knowledge-worker", "healthcheck"]) and
  (.services["knowledge-worker"].healthcheck.timeout == "10s") and
  ((.services.api.volumes // []) | any(.source == "knowledgedata" and .target == $backend)) and
  ((.services["knowledge-worker"].volumes // []) | any(.source == "knowledgedata" and .target == $backend)) and
  (.services["knowledge-worker"].environment.KNOWLEDGE_WORKER_OWNER != "") and
  (.services["knowledge-worker"].environment.KNOWLEDGE_WORKER_BATCH == "5") and
  (.services["knowledge-worker"].environment.KNOWLEDGE_WORKER_INTERVAL != "") and
  (.services["knowledge-worker"].environment.KNOWLEDGE_WORKER_LEASE != "") and
  (.services["knowledge-worker"].environment.KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT == "10s") and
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
jq -e '
  . as $root |
  (.services["knowledge-embedding-worker"] != null) and
  (.services["knowledge-embedding-worker"].image == .services.api.image) and
  ((.services["knowledge-embedding-worker"].entrypoint // []) == ["/app/knowledge-embedding-worker"]) and
  (.services["knowledge-embedding-worker"].restart == "unless-stopped") and
  (.services["knowledge-embedding-worker"].depends_on.postgres.condition == "service_healthy") and
  (.services["knowledge-embedding-worker"].depends_on.migrate.condition == "service_completed_successfully") and
  ((.services["knowledge-embedding-worker"].depends_on | has("redis")) | not) and
  ((.services["knowledge-embedding-worker"].environment | has("REDIS_URL")) | not) and
  ((.services["knowledge-embedding-worker"].volumes // []) | length == 0) and
  ((.services["knowledge-embedding-worker"].ports // []) | length == 0) and
  (.services["knowledge-embedding-worker"].stop_grace_period == "170s" or .services["knowledge-embedding-worker"].stop_grace_period == "2m50s") and
  (.services["knowledge-embedding-worker"].healthcheck.test == ["CMD", "/app/knowledge-embedding-worker", "healthcheck"]) and
  (.services["knowledge-embedding-worker"].healthcheck.timeout == "10s") and
  (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_ENABLED == "false") and
  (.services.api.environment.KNOWLEDGE_EMBEDDING_ENABLED == "false") and
  (.services.api.environment.KNOWLEDGE_EMBEDDING_VECTOR_BUDGET == "2s") and
  (.services.api.environment.KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT == "10s") and
  (.services.api.environment.KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS == "3") and
  (.services.api.environment.KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE == "200ms") and
  (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_WORKER_OWNER == "local-core-embedding-worker") and
  (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_BATCH == "16") and
  (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS == "5") and
  (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_LEASE == "60s") and
  (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_INTERVAL == "2s") and
  (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT == "10s") and
  (.services.api.environment.VOYAGE_API_BASE_URL == "http://embedding-harness:8090/voyage") and
  (.services.api.environment.NEURALWATT_API_BASE_URL == "http://embedding-harness:8090/neuralwatt") and
  (.services["knowledge-embedding-worker"].environment.VOYAGE_API_BASE_URL == "http://embedding-harness:8090/voyage") and
  (.services["knowledge-embedding-worker"].environment.NEURALWATT_API_BASE_URL == "http://embedding-harness:8090/neuralwatt") and
  (.services.api.environment.VOYAGE_API_KEY == "") and
  (.services.api.environment.NEURALWATT_API_KEY == "") and
  (.services["knowledge-embedding-worker"].environment.VOYAGE_API_KEY == "") and
  (.services["knowledge-embedding-worker"].environment.NEURALWATT_API_KEY == "") and
  ([ "VOYAGE_API_KEY", "VOYAGE_API_BASE_URL", "NEURALWATT_API_KEY", "NEURALWATT_API_BASE_URL", "KNOWLEDGE_EMBEDDING_ENABLED" ] as $sensitive |
    [ "web", "knowledge-worker", "whatsapp-worker" ] | all(. as $svc |
      $sensitive | all(. as $key | (($root.services[$svc].environment | has($key)) | not)))) and
  (.services["embedding-harness"] != null) and
  (.services["embedding-harness"].image == "alulum-local-core-web-tools:local") and
  ((.services["embedding-harness"].ports // []) | length == 0) and
  ((.services["embedding-harness"].expose // []) | map(tostring) | index("8090") != null) and
  (.services["embedding-harness"].environment.EMBEDDING_HARNESS_PORT == "8090") and
  ((.services["embedding-harness"].healthcheck.test | tostring) | contains("/ping")) and
  (((.services["embedding-harness"].volumes // []) | all(.type == "bind" and .read_only == true))) and
  ((.services["embedding-harness"].volumes // []) | any(.target == "/scripts/fake-embedding.mjs")) and
  ((.services["embedding-harness"].environment | has("DATABASE_URL")) | not) and
  ((.services["embedding-harness"].environment | has("REDIS_URL")) | not) and
  ((.services["embedding-harness"].environment | has("VOYAGE_API_KEY")) | not) and
  ((.services["embedding-harness"].environment | has("NEURALWATT_API_KEY")) | not) and
  (((.services["embedding-harness"].depends_on // {}) | length) == 0)
' < <("${COMPOSE[@]}" config --format json) >/dev/null \
  || fail "knowledge-embedding-worker or embedding-harness wiring drifted from the Gate 3A dark contract"
pass "knowledge-embedding-worker and embedding-harness match the dark local Gate 3A contract; provider keys stay empty"
jq -e '
  . as $root |
  (.services["whatsapp-worker"] != null) and
  (.services["whatsapp-worker"].image == .services.api.image) and
  ((.services["whatsapp-worker"].entrypoint // []) == ["/app/whatsapp-worker"]) and
  (.services["whatsapp-worker"].depends_on.postgres.condition == "service_healthy") and
  (.services["whatsapp-worker"].depends_on.migrate.condition == "service_completed_successfully") and
  ((.services["whatsapp-worker"].depends_on | has("redis")) | not) and
  ((.services["whatsapp-worker"].environment | has("REDIS_URL")) | not) and
  ((.services["whatsapp-worker"].environment | has("WAHA_WEBHOOK_SECRET")) | not) and
  ((.services["whatsapp-worker"].environment | has("WAHA_CONTROL_TOKEN")) | not) and
  (((.services["whatsapp-worker"].ports // []) | length) == 0) and
  (.services["whatsapp-worker"].stop_grace_period == "30s") and
  (.services["whatsapp-worker"].healthcheck.test == ["CMD", "/app/whatsapp-worker", "healthcheck"]) and
  (.services.api.environment.WAHA_WEBHOOK_SECRET != "") and
  (.services.api.environment.WAHA_SESSION == "default") and
  ((.services.api.environment | has("WAHA_API_KEY")) | not) and
  ((.services.api.environment | has("WAHA_CONTROL_TOKEN")) | not) and
  ((.services.api.environment | has("WAHA_BASE_URL")) | not) and
  ((.services.api.environment | has("WAHA_HTTP_TIMEOUT")) | not) and
  (["DATABASE_URL", "APP_ENV", "LOG_LEVEL", "AGENT_RUNTIME_URL",
    "AGENT_RUNTIME_SERVICE_TOKEN", "AGENT_GO_INTERNAL_TOKEN", "AGENT_RUNTIME_TIMEOUT",
    "WAHA_BASE_URL", "WAHA_API_KEY", "WAHA_SESSION", "WAHA_HTTP_TIMEOUT",
    "WHATSAPP_WORKER_OWNER", "WHATSAPP_WORKER_BATCH", "WHATSAPP_WORKER_INTERVAL",
    "WHATSAPP_WORKER_LEASE", "WHATSAPP_WORKER_RETRY_INTERVAL",
    "WHATSAPP_WORKER_SHUTDOWN_TIMEOUT", "WHATSAPP_WORKER_MAX_ATTEMPTS"] as $keys |
   $keys | all(. as $key | (($root.services["whatsapp-worker"].environment[$key] // "") != ""))) and
  (.services["whatsapp-worker"].environment.WAHA_BASE_URL == "http://waha-harness:3000") and
  (.services["whatsapp-worker"].environment.AGENT_RUNTIME_URL == "http://agent-runtime:8081") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_OWNER == "local-core-whatsapp-worker") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_BATCH == "5") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_INTERVAL == "2s") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_LEASE == "30s") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_RETRY_INTERVAL == "5s") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_SHUTDOWN_TIMEOUT == "25s") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_MAX_ATTEMPTS == "5") and
  (.services["whatsapp-worker"].environment.WAHA_HTTP_TIMEOUT == "10s") and
  ((.services.web.environment | with_entries(select(.key | startswith("WAHA_"))) | length) == 0) and
  (.services["waha-harness"] != null) and
  (.services["waha-harness"].image == "alulum-local-core-web-tools:local") and
  ((.services["waha-harness"].ports // []) | length == 1) and
  (.services["waha-harness"].ports[0].host_ip == "127.0.0.1") and
  (.services["waha-harness"].ports[0].published == "18081") and
  (.services["waha-harness"].ports[0].target == 18081) and
  ((.services["waha-harness"].expose // []) | map(tostring) | index("3000") != null) and
  (.services["waha-harness"].environment.WAHA_API_KEY != "") and
  (.services["waha-harness"].environment.WAHA_WEBHOOK_SECRET != "") and
  (.services["waha-harness"].environment.WAHA_CONTROL_TOKEN != "") and
  (.services["waha-harness"].environment.WAHA_WEBHOOK_URL == "http://api:8080/webhooks/whatsapp") and
  (.services["waha-harness"].environment.WAHA_SESSION == "default") and
  ((.services["waha-harness"].environment | has("DATABASE_URL")) | not) and
  ((.services["waha-harness"].environment | has("REDIS_URL")) | not) and
  ((.services["waha-harness"].healthcheck.test | tostring) | contains("/ping")) and
  (((.services["waha-harness"].volumes // []) | all(.type == "bind" and .read_only == true))) and
  ((.services["waha-harness"].volumes // []) | any(.target == "/scripts/fake-waha.mjs")) and
  (((.services["waha-harness"].depends_on // {}) | length) == 0)
' < <("${COMPOSE[@]}" config --format json) >/dev/null \
  || fail "whatsapp-worker or waha-harness wiring drifted from the DLV-07 contract"
pass "whatsapp-worker and waha-harness match the DLV-07 contract; API/worker/web WAHA env is isolated"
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
  (.services["waha-harness"].ports | length == 1) and (.services["waha-harness"].ports[0].published == "18081") and
  ((.services["agent-runtime"].ports // []) | length == 0) and
  ((.services["knowledge-worker"].ports // []) | length == 0) and
  ((.services["whatsapp-worker"].ports // []) | length == 0) and
  ((.services["knowledge-embedding-worker"].ports // []) | length == 0) and
  ((.services["embedding-harness"].ports // []) | length == 0)
' < <("${COMPOSE[@]}" config --format json) >/dev/null \
  || fail "published ports are not loopback-only or a backend service has a host port"
pass "published ports are loopback-only; ADK, WAHA worker, and embedding services have no host port"

if [ "$KNOWLEDGE_A38" = "1" ]; then
  jq -e --arg script "$ROOT/services/api/test/e2e/deterministic_adk.py" --arg contracts "$ROOT/packages/contracts" '
    (.services["agent-runtime"].volumes // []) as $volumes |
    (.services["agent-runtime"].command // []) as $command |
    ($volumes | any(.type == "bind" and .source == $script and .target == "/test-e2e/deterministic_adk.py" and .read_only == true)) and
    ($volumes | any(.type == "bind" and .source == $contracts and .target == "/contracts" and .read_only == true)) and
    ($command | index("/test-e2e/deterministic_adk.py") != null) and
    (.services["agent-runtime"].environment.AGENT_CONTRACTS_DIR == "/contracts") and
    (.services["agent-runtime"].environment.PYTHONPATH == "/app") and
    (.services["agent-runtime"].environment.E2E_ADK_HOST == "0.0.0.0") and
    (.services["agent-runtime"].environment.E2E_ADK_PORT == "8081") and
    ((.services["agent-runtime"].ports // []) | length == 0)
  ' < <("${COMPOSE[@]}" config --format json) >/dev/null \
    || fail "A38 compose override wiring drifted from the deterministic ADK contract"
  pass "A38 override mounts deterministic ADK and contracts read-only with no host port"
else
  jq -e '
    ((.services["agent-runtime"].volumes // []) | all(.target != "/contracts" and .target != "/test-e2e/deterministic_adk.py")) and
    ((.services["agent-runtime"].environment.AGENT_CONTRACTS_DIR // "") == "")
  ' < <("${COMPOSE[@]}" config --format json) >/dev/null \
    || fail "default compose config must not mount A38 deterministic ADK or contracts"
  pass "default compose config has no A38 mounts"
fi

if docker volume inspect "$WAHA_SESSION_VOLUME" >/dev/null 2>&1; then
  fail "optional real-WAHA volume $WAHA_SESSION_VOLUME exists; default acceptance requires it absent (run guarded make local-reset CONFIRM=1 after manual smoke)"
fi
pass "optional real-WAHA session volume absent"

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

if [ "$KNOWLEDGE_A38" = "1" ]; then
  "${COMPOSE[@]}" build >/dev/null
  pass "built images for A38 acceptance"
fi

UP_SERVICES=(postgres redis migrate auth-migrate api agent-runtime web seed knowledge-worker waha-harness embedding-harness)
if [ "$HAS_WAHA_WORKER" = "1" ]; then
  UP_SERVICES+=(whatsapp-worker)
fi
if [ "$HAS_EMBEDDING_WORKER" = "1" ]; then
  UP_SERVICES+=(knowledge-embedding-worker)
fi
"${COMPOSE[@]}" up -d --wait --wait-timeout 600 "${UP_SERVICES[@]}"
pass "compose up -d --wait completed"
for volume in "${PROJECT_VOLUMES[@]}"; do
  docker volume inspect "$volume" >/dev/null 2>&1 || fail "project volume $volume is missing after start"
  label="$(docker volume inspect -f '{{ index .Labels "com.docker.compose.project" }}' "$volume")"
  [ "$label" = "$PROJECT" ] || fail "project volume $volume has label '$label', expected $PROJECT"
done
pass "all four core project volumes exist with the project label"
if [ -n "$EVIDENCE_DIR" ]; then
  "${COMPOSE[@]}" ps -a > "$EVIDENCE_DIR/compose-status.txt"
fi

for service in postgres redis api agent-runtime web knowledge-worker waha-harness embedding-harness; do
  assert_service_healthy "$service"
done
if [ "$HAS_WAHA_WORKER" = "1" ]; then
  assert_service_healthy whatsapp-worker
else
  echo "SKIP: runtime whatsapp-worker check awaits integrated services/api/cmd/whatsapp-worker"
fi
if [ "$HAS_EMBEDDING_WORKER" = "1" ]; then
  assert_service_healthy knowledge-embedding-worker
else
  echo "SKIP: runtime knowledge-embedding-worker check awaits integrated services/api/cmd/knowledge-embedding-worker"
fi
if [ -n "$EVIDENCE_DIR" ]; then
  {
    printf 'embedding_enabled=false\n'
    printf 'embedding_provider_base_urls=local-harness\n'
    printf 'embedding_provider_keys_empty=true\n'
    printf 'embedding_harness_no_host_port=true\n'
    printf 'embedding_harness_healthy=ok\n'
    printf 'embedding_worker_present=%s\n' "$HAS_EMBEDDING_WORKER"
    printf 'embedding_worker_no_redis=true\n'
    printf 'embedding_worker_no_storage_mount=true\n'
  } > "$EVIDENCE_DIR/embedding.txt"
fi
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
wait_http http://127.0.0.1:13000/api/health/live "web /api/health/live"
curl -fsS http://127.0.0.1:13000/api/health/live | jq -e '. == {"status":"ok"}' >/dev/null \
  || fail "web /api/health/live body drifted"
wait_http http://127.0.0.1:13000/api/health/ready "web /api/health/ready"
curl -fsS http://127.0.0.1:13000/api/health/ready | jq -e '. == {"status":"ok"}' >/dev/null \
  || fail "web /api/health/ready body drifted"
pass "web liveness and readiness endpoints pass"
if [ -n "$EVIDENCE_DIR" ]; then
  {
    printf 'api_live: '; curl -fsS http://127.0.0.1:18080/health/live || echo unavailable
    printf 'api_ready: '; curl -fsS http://127.0.0.1:18080/health/ready || echo unavailable
    printf 'adk_live: '; "${COMPOSE[@]}" exec -T api wget -qO- http://agent-runtime:8081/health/live || echo unavailable
    printf 'adk_ready: '; "${COMPOSE[@]}" exec -T api wget -qO- http://agent-runtime:8081/health/ready || echo unavailable
    printf 'web_live: '; curl -fsS http://127.0.0.1:13000/api/health/live || echo unavailable
    printf 'web_ready: '; curl -fsS http://127.0.0.1:13000/api/health/ready || echo unavailable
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
wait_http http://127.0.0.1:13000/api/health/ready "web readiness after restart"
curl -fsS http://127.0.0.1:13000/api/health/ready | jq -e '. == {"status":"ok"}' >/dev/null \
  || fail "web /api/health/ready body drifted after restart"
curl -fsS -b "$COOKIE" "http://localhost:13000/api/v1/conversations/$CONVERSATION_ID" \
  | jq -e --arg id "$CONVERSATION_ID" '.data.id == $id' >/dev/null \
  || fail "conversation marker did not survive restart"
pass "marker survives docker compose restart"

"${COMPOSE[@]}" stop >/dev/null
"${COMPOSE[@]}" start >/dev/null
wait_http http://127.0.0.1:18080/health/ready "API readiness after stop/start"
wait_http http://127.0.0.1:13000/api/health/ready "web readiness after stop/start"
curl -fsS http://127.0.0.1:13000/api/health/ready | jq -e '. == {"status":"ok"}' >/dev/null \
  || fail "web /api/health/ready body drifted after stop/start"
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
for name in BETTER_AUTH_SECRET AUTH_INGRESS_SECRET AGENT_RUNTIME_SERVICE_TOKEN AGENT_GO_INTERNAL_TOKEN POSTGRES_PASSWORD DATABASE_URL AUTH_BOOTSTRAP_PASSWORD LOCAL_SEED_STAFF_PASSWORD LOCAL_SEED_ADMIN_PASSWORD AUTH_BOOTSTRAP_TOKEN_EXPECTED AUTH_BOOTSTRAP_TOKEN_SUPPLIED WAHA_API_KEY WAHA_WEBHOOK_SECRET WAHA_CONTROL_TOKEN VOYAGE_API_KEY NEURALWATT_API_KEY; do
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

if docker volume inspect "$WAHA_SESSION_VOLUME" >/dev/null 2>&1; then
  fail "default acceptance unexpectedly created optional real-WAHA volume $WAHA_SESSION_VOLUME"
fi
pass "optional real-WAHA session volume remains absent after default acceptance"

echo "PASS: local core MVP stack acceptance"
