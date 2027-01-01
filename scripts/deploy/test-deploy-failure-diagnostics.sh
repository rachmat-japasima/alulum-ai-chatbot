#!/usr/bin/env bash
# Regression tests for bounded, redacted deploy failure diagnostics.
# Uses fake docker/timeout fixtures only; no Docker daemon, host service,
# production host, or release manifest is touched.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=production-common.sh
source "$SCRIPT_DIR/production-common.sh"

TMP="$(mktemp -d)"
chmod 700 "$TMP"
trap 'rm -rf "$TMP"' EXIT
BIN="$TMP/bin"
mkdir -p "$BIN"
export PATH="$BIN:$PATH"
FAKE_LOG="$TMP/docker.log"
export FAKE_LOG
: > "$FAKE_LOG"

cat > "$BIN/docker" <<'EOF'
#!/usr/bin/env bash
cmd="${1:-}"; shift || true
printf 'docker %s %s\n' "$cmd" "$*" >> "${FAKE_LOG:?}"
case "$cmd" in
  ps)
    [ -n "${FAKE_PS_SLEEP:-}" ] && sleep "$FAKE_PS_SLEEP"
    [ "${FAKE_PS_FAIL:-0}" = "1" ] && exit 1
    cat "${FAKE_PS_FILE:?}"
    ;;
  inspect)
    cat "${FAKE_INSPECT_JSON:?}"
    ;;
  logs)
    [ "${FAKE_LOGS_FAIL:-0}" = "1" ] && exit 1
    cat "${FAKE_LOGS_FILE:?}"
    ;;
  *) exit 99 ;;
esac
EOF
chmod 700 "$BIN/docker"

fail() {
  echo "FAIL: $*" >&2
  exit 1
}
expect_contains() {
  grep -Fq -- "$2" "$1" || fail "output missing [$2]: $(cat "$1")"
}
expect_not_contains() {
  if grep -Fq -- "$2" "$1"; then fail "output leaked forbidden value [$2]"; fi
}

ENV_FILE="$TMP/production.env"
cat > "$ENV_FILE" <<'EOF'
PRODUCTION_PROJECT=dummy-production
VOYAGE_API_KEY=local-key-secret-987654
WAHA_WEBHOOK_SECRET=webhook-secret-value-123456
AUTH_EMAIL_WEBHOOK_SECRET=email-secret-value-123456
KNOWLEDGE_R2_SECRET_ACCESS_KEY=r2-secret-value-123456
KNOWLEDGE_R2_ACCESS_KEY_ID=r2-access-key-id-123456
DATABASE_URL=postgres://appuser:urlpass-secret-123@db:5432/app
REDIS_URL=redis://:redispass-secret-123@redis:6379/0
ALERT_SMTP_PASSWORD=health-secret-888888
EOF
chmod 600 "$ENV_FILE"
CANDIDATE_SHA=0123456789abcdef0123456789abcdef01234567

PS_FILE="$TMP/ps.txt"
cat > "$PS_FILE" <<'EOF'
1111111111111111111111111111111111111111
2222222222222222222222222222222222222222
3333333333333333333333333333333333333333
EOF
export FAKE_PS_FILE="$PS_FILE"

INSPECT_JSON="$TMP/inspect.json"
cat > "$INSPECT_JSON" <<'JSON'
[
  {
    "Id": "1111111111111111111111111111111111111111",
    "Name": "/dummy-api-1",
    "RestartCount": 1,
    "Config": {"Labels": {"com.docker.compose.project": "dummy-production", "com.docker.compose.service": "api"}},
    "State": {
      "Status": "exited",
      "ExitCode": 1,
      "OOMKilled": true,
      "Error": "startup failed local-key-secret-987654 content=pesan-rahasia-secret password=\"two word inspect password\" {\"message\":\"inspect nested note\",\"email\":\"inspect-nested@example.test\"}",
      "Health": {
        "Status": "unhealthy",
        "FailingStreak": 3,
        "Log": [{"Output": "health failed password=health-secret-888888"}]
      }
    }
  },
  {
    "Id": "2222222222222222222222222222222222222222",
    "Name": "/dummy-web-1",
    "RestartCount": 0,
    "Config": {"Labels": {"com.docker.compose.project": "dummy-production", "com.docker.compose.service": "web"}},
    "State": {"Status": "running", "ExitCode": 0, "OOMKilled": false, "Health": {"Status": "healthy", "FailingStreak": 0}}
  },
  {
    "Id": "3333333333333333333333333333333333333333",
    "Name": "/dummy-migrate-1",
    "RestartCount": 0,
    "Config": {"Labels": {"com.docker.compose.project": "dummy-production", "com.docker.compose.service": "migrate"}},
    "State": {"Status": "exited", "ExitCode": 2, "OOMKilled": false, "Error": "migration failed Bearer abcdefghijklmnopqrstuvwxyz", "Health": {"Status": "none", "FailingStreak": 0}}
  }
]
JSON
export FAKE_INSPECT_JSON="$INSPECT_JSON"

LOGS_FILE="$TMP/logs.txt"
{
  for i in $(seq 1 30); do echo "2026-12-30T14:35:33Z ERROR repeated safe diagnostic line $i"; done
  cat <<'EOF'
2026-12-30T14:35:31Z ERROR leaked local-key-secret-987654
2026-12-30T14:35:31Z ERROR Authorization: Bearer abcdefghijklmnopqrstuvwxyz
2026-12-30T14:35:31Z ERROR url postgres://appuser:urlpass-secret-123@db:5432/app
2026-12-30T14:35:31Z ERROR webhook-secret-value-123456 email-secret-value-123456 r2-secret-value-123456 r2-access-key-id-123456 redispass-secret-123
2026-12-30T14:35:31Z ERROR health password=health-secret-888888
2026-12-30T14:35:31Z ERROR message=isi pesan nonjson email=pii@example.test name=nama-nonjson
2026-12-30T14:35:31Z ERROR message="multi word secret equals"
2026-12-30T14:35:31Z ERROR message: "multi word secret colon"
2026-12-30T14:35:31Z ERROR body=two word unquoted equals
2026-12-30T14:35:31Z ERROR body: two word unquoted colon
2026-12-30T14:35:31Z ERROR password="two word quoted equals"
2026-12-30T14:35:31Z ERROR password: "two word quoted colon"
{"content":"hello \"quoted\" private text","message":"isi pesan rahasia","caption":"caption rahasia","prompt":"prompt rahasia","query":"query rahasia","answer":"jawaban rahasia","email":"pengguna@example.test","nama":"nama rahasia","name":"name rahasia"}
{"password":"json password with spaces","api_key":"json api key with spaces"}
{"error":"{\"message\":\"very private note\",\"email\":\"nested@example.test\"}"}
EOF
} > "$LOGS_FILE"
export FAKE_LOGS_FILE="$LOGS_FILE"

OUT="$TMP/capture.out"
capture_failed_release_diagnostics "$TMP" "$ENV_FILE" "$CANDIDATE_SHA" "$TMP" > "$OUT" 2>&1
expect_contains "$OUT" "deploy_failure_diagnostics=available"
expect_contains "$OUT" "deploy_failure_diagnostics_candidate_sha=$CANDIDATE_SHA"
expect_contains "$OUT" "deploy_failure_diagnostics_selected=2"
expect_contains "$OUT" "deploy_failure_container service=api container=dummy-api-1 state=exited exit_code=1 oom_killed=true restart_count=1 health=unhealthy failing_streak=3"
expect_contains "$OUT" "deploy_failure_container service=migrate container=dummy-migrate-1 state=exited exit_code=2 oom_killed=false restart_count=0"
expect_contains "$OUT" "deploy_failure_logs_begin service=api"
expect_contains "$OUT" "[REDACTED]"
expect_contains "$OUT" "[REDACTED_FIELD]"
for secret in local-key-secret-987654 webhook-secret-value-123456 email-secret-value-123456 \
  r2-secret-value-123456 r2-access-key-id-123456 urlpass-secret-123 redispass-secret-123 health-secret-888888 \
  abcdefghijklmnopqrstuvwxyz 'hello "quoted" private text' 'quoted\" private' isi-dokumen-rahasia \
  'isi pesan rahasia' 'caption rahasia' 'prompt rahasia' 'query rahasia' \
  'jawaban rahasia' 'pengguna@example.test' 'nama rahasia' 'name rahasia' 'isi pesan nonjson' \
  pii@example.test nama-nonjson pesan-rahasia-secret \
  'multi word secret equals' 'multi word secret colon' 'word secret' \
  'two word unquoted equals' 'two word unquoted colon' \
  'two word quoted equals' 'two word quoted colon' 'two word inspect password' \
  'json password with spaces' 'api key with spaces' 'with spaces' \
  'very private note' 'private note' 'nested@example.test' \
  'inspect nested note' 'inspect-nested@example.test' \
  pesan nonjson multi two 'word secret' 'word unquoted' 'word quoted' 'word inspect'; do
  expect_not_contains "$OUT" "$secret"
done
if grep -Fq 'container=dummy-web-1' "$OUT"; then fail "healthy container was captured"; fi
lines=$(wc -l < "$OUT")
[ "$lines" -le 80 ] || fail "diagnostics line cap exceeded: $lines"
maxline=$(awk '{ if (length($0) > m) m = length($0) } END { print m+0 }' "$OUT")
[ "$maxline" -le 240 ] || fail "diagnostics per-line cap exceeded: $maxline"
bytes=$(wc -c < "$OUT")
[ "$bytes" -le 16384 ] || fail "diagnostics byte cap exceeded: $bytes"
echo "PASS: failure diagnostics capture state/health/logs with redaction and bounds"

# Logs failure is best-effort: metadata is still emitted and capture succeeds.
OUT_LOGS_FAIL="$TMP/logs-fail.out"
FAKE_LOGS_FAIL=1 capture_failed_release_diagnostics "$TMP" "$ENV_FILE" "$CANDIDATE_SHA" "$TMP" > "$OUT_LOGS_FAIL" 2>&1
expect_contains "$OUT_LOGS_FAIL" "deploy_failure_container service=api"
expect_contains "$OUT_LOGS_FAIL" "deploy_failure_logs_status=unavailable_1 service=api"
echo "PASS: diagnostics log failure does not drop container metadata"

# Total byte cap test: six captured containers with maximum log lines/length.
HUGE_JSON="$TMP/inspect-huge.json"
jq -n '[range(1;7) as $i | {
  Id: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  Name: ("/dummy-svc-" + ($i|tostring) + "-1"),
  RestartCount: 2,
  Config: {Labels: {"com.docker.compose.project": "dummy-production", "com.docker.compose.service": ("svc" + ($i|tostring))}},
  State: {Status: "restarting", ExitCode: 1, OOMKilled: false, Error: ("restart loop " + ($i|tostring)), Health: {Status: "unhealthy", FailingStreak: 4}}
}]' > "$HUGE_JSON"
HUGE_LOG="$TMP/logs-huge.txt"
for i in $(seq 1 30); do printf 'E%.0s' {1..400}; echo " line-$i"; done > "$HUGE_LOG"
OUT_HUGE="$TMP/huge.out"
FAKE_INSPECT_JSON="$HUGE_JSON" FAKE_LOGS_FILE="$HUGE_LOG" \
  capture_failed_release_diagnostics "$TMP" "$ENV_FILE" "$CANDIDATE_SHA" "$TMP" > "$OUT_HUGE" 2>&1
expect_contains "$OUT_HUGE" "deploy_failure_diagnostics_selected=6"
expect_contains "$OUT_HUGE" "[diagnostics truncated]"
bytes=$(wc -c < "$OUT_HUGE")
[ "$bytes" -le 16384 ] || fail "diagnostics total byte cap exceeded: $bytes"
echo "PASS: failure diagnostics total output is byte-bounded"

# Malformed inspect JSON is reported without blocking capture/rollback.
BAD_INSPECT="$TMP/inspect-bad.json"
printf 'not-json' > "$BAD_INSPECT"
OUT_BAD_INSPECT="$TMP/bad-inspect.out"
FAKE_INSPECT_JSON="$BAD_INSPECT" capture_failed_release_diagnostics "$TMP" "$ENV_FILE" "$CANDIDATE_SHA" "$TMP" > "$OUT_BAD_INSPECT" 2>&1
expect_contains "$OUT_BAD_INSPECT" "deploy_failure_diagnostics=inspect_parse_unavailable"
echo "PASS: malformed inspect JSON reports inspect_parse_unavailable"

# A loaded secret that is a substring of the redaction token must terminate.
SUB_ENV="$TMP/subsecret.env"
printf 'TEST_TOKEN=DACT\n' > "$SUB_ENV"
OUT_SUB="$TMP/subsecret.out"
printf 'value DACT end\n' | redact_diagnostics_stream "$SUB_ENV" 240 > "$OUT_SUB"
expect_contains "$OUT_SUB" "value [REDACTED] end"
[ "$(wc -l < "$OUT_SUB")" -eq 1 ] || fail "substring redaction output line count unexpected"
echo "PASS: secret substring of [REDACTED] terminates and redacts"

# Multi-word values (quoted/unquoted, = and :), JSON secret fields with
# spaces, and nested escaped JSON must be redacted completely.
PROBE_IN="$TMP/redact-probes.txt"
PROBE_EXPECT="$TMP/redact-probes.expected"
PROBE_OUT="$TMP/redact-probes.out"
cat > "$PROBE_IN" <<'EOF'
message=isi pesan nonjson email=pii@example.test name=nama-nonjson
message: "multi word secret"
message="quoted equals multi word"
message: unquoted colon multi word
body=two word secret
body: two word colon secret
password: "two word password"
password=two word unquoted password
message=please note: private tail
message: visit https://example.test/private, then call me
body=Hello, note: private detail
body=hello } private tail
password=prefix note: secret part
{"password":"json password with spaces","api_key":"json api key with spaces"}
{"error":"{\"message\":\"very private note\",\"email\":\"nested@example.test\"}"}
EOF
cat > "$PROBE_EXPECT" <<'EOF'
message=[REDACTED_FIELD] email=[REDACTED_FIELD] name=[REDACTED_FIELD]
message: "[REDACTED_FIELD]"
message="[REDACTED_FIELD]"
message: [REDACTED_FIELD]
body=[REDACTED_FIELD]
body: [REDACTED_FIELD]
password: "[REDACTED]"
password=[REDACTED]
message=[REDACTED_FIELD]
message: [REDACTED_FIELD]
body=[REDACTED_FIELD]
body=[REDACTED_FIELD]
password=[REDACTED]
{"password":"[REDACTED]","api_key":"[REDACTED]"}
{"error":"[REDACTED_FIELD]"}
EOF
redact_diagnostics_stream "$ENV_FILE" 240 < "$PROBE_IN" > "$PROBE_OUT"
diff -u "$PROBE_EXPECT" "$PROBE_OUT" || fail "multi-word/nested JSON redaction probe mismatch"
for leaked in 'private tail' 'private detail' 'secret part' 'https://example.test/private' \
  'then call me' 'note:' '} private tail'; do
  expect_not_contains "$PROBE_OUT" "$leaked"
done
echo "PASS: multi-word and nested JSON redaction probes match exact output"

# Compound secret/content/PII field names (dot/underscore/hyphen/camelCase)
# must use the same key classification for quoted, unquoted, JSON direct and
# escaped JSON values.
COMPOUND_IN="$TMP/compound-probes.txt"
COMPOUND_EXPECT="$TMP/compound-probes.expected"
COMPOUND_OUT="$TMP/compound-probes.out"
cat > "$COMPOUND_IN" <<'EOF'
user.password="dotted secret password"
request.email=user@example.test
payload.content="private dotted content"
{"user.password":"json dotted password with spaces","request.email":"dotted@example.test","payload.content":"json private content"}
user_email=prefixed@example.test sender_name=Prefixed Name chat_message="prefixed message secret"
userEmail=camel@example.test senderName="Camel Name" messageText="camel message secret"
data.user.password=deep secret value
{"error":"{\"user.password\":\"escaped dotted password\",\"request.email\":\"escaped_dotted@example.test\",\"payload.content\":\"escaped private content\"}"}
account.token="compound token secret"
app.secret="compound app secret"
client_api_key="compound api key secret"
r2-accessKey="compound access key secret"
contact.nama="Nama Compound"
nomor_phone="+628000000000"
wa.msisdn=628111111111
chat.body="compound body secret"
user.text="compound text secret"
user.prompt="compound prompt secret"
search.query="compound query secret"
reply.answer="compound answer secret"
media_caption="compound caption secret"
article.title="compound title secret"
documentContent="compound document content"
chunkText="compound chunk text"
sessionId="compound session id"
EOF
cat > "$COMPOUND_EXPECT" <<'EOF'
user.password="[REDACTED]"
request.email=[REDACTED_FIELD]
payload.content="[REDACTED_FIELD]"
{"user.password":"[REDACTED]","request.email":"[REDACTED_FIELD]","payload.content":"[REDACTED_FIELD]"}
user_email=[REDACTED_FIELD] sender_name=[REDACTED_FIELD] chat_message="[REDACTED_FIELD]"
userEmail=[REDACTED_FIELD] senderName="[REDACTED_FIELD]" messageText="[REDACTED_FIELD]"
data.user.password=[REDACTED]
{"error":"[REDACTED_FIELD]"}
account.token="[REDACTED]"
app.secret="[REDACTED]"
client_api_key="[REDACTED]"
r2-accessKey="[REDACTED]"
contact.nama="[REDACTED_FIELD]"
nomor_phone="[REDACTED_FIELD]"
wa.msisdn=[REDACTED_FIELD]
chat.body="[REDACTED_FIELD]"
user.text="[REDACTED_FIELD]"
user.prompt="[REDACTED_FIELD]"
search.query="[REDACTED_FIELD]"
reply.answer="[REDACTED_FIELD]"
media_caption="[REDACTED_FIELD]"
article.title="[REDACTED_FIELD]"
documentContent="[REDACTED_FIELD]"
chunkText="[REDACTED_FIELD]"
sessionId="[REDACTED_FIELD]"
EOF
redact_diagnostics_stream "$ENV_FILE" 240 < "$COMPOUND_IN" > "$COMPOUND_OUT"
diff -u "$COMPOUND_EXPECT" "$COMPOUND_OUT" || fail "compound key redaction probe mismatch"
for leaked in 'dotted secret password' 'user@example.test' 'private dotted content' \
  'json dotted password with spaces' 'dotted@example.test' 'json private content' \
  'prefixed@example.test' 'Prefixed Name' 'prefixed message secret' \
  'camel@example.test' 'Camel Name' 'camel message secret' 'deep secret value' \
  'escaped dotted password' 'escaped_dotted@example.test' 'escaped private content' \
  'compound token secret' 'compound app secret' 'compound api key secret' \
  'compound access key secret' 'Nama Compound' '+628000000000' '628111111111' \
  'compound body secret' 'compound text secret' 'compound prompt secret' \
  'compound query secret' 'compound answer secret' 'compound caption secret' \
  'compound title secret' 'compound document content' 'compound chunk text' \
  'compound session id'; do
  expect_not_contains "$COMPOUND_OUT" "$leaked"
done
echo "PASS: compound secret/PII key redaction probes match exact output"

# Handler integration: diagnostics run before automatic rollback and rollback
# proceeds when capture succeeds.
CURRENT="$TMP/current.env"
printf 'RELEASE_CANDIDATE_SHA=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\n' > "$CURRENT"
ROLLBACK_LOG="$TMP/rollback.log"
: > "$ROLLBACK_LOG"
apply_release() {
  printf 'apply_release %s\n' "$*" >> "$ROLLBACK_LOG"
  return 0
}
rollback_release_with_files() {
  printf 'rollback_release_with_files %s\n' "$*" >> "$ROLLBACK_LOG"
  return 0
}
OUT_HANDLER="$TMP/handler.out"
handle_candidate_release_failure "$TMP/deploy" "$ENV_FILE" "$CANDIDATE_SHA" "$ENV_FILE" "$TMP" "$CURRENT" "$TMP/prior.env" > "$OUT_HANDLER" 2>&1
expect_contains "$OUT_HANDLER" "deploy_failed_candidate_sha=$CANDIDATE_SHA"
expect_contains "$OUT_HANDLER" "deploy_failure_diagnostics_begin=1"
expect_contains "$OUT_HANDLER" "automatic_rollback_starting=current.env"
expect_contains "$OUT_HANDLER" "automatic_rollback_succeeded_candidate_sha=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
dline=$(grep -n 'deploy_failure_diagnostics_begin=1' "$OUT_HANDLER" | head -1 | cut -d: -f1)
rline=$(grep -n 'automatic_rollback_starting=current.env' "$OUT_HANDLER" | head -1 | cut -d: -f1)
[ "$dline" -lt "$rline" ] || fail "diagnostics were not captured before automatic rollback"
grep -Fq "rollback_release_with_files $TMP/deploy $ENV_FILE $ENV_FILE $CURRENT $TMP/prior.env $TMP/auto-rollback" "$ROLLBACK_LOG" \
  || fail "automatic rollback did not run"
echo "PASS: diagnostics run before automatic rollback and rollback proceeds"

# Diagnostics timeout/failure must not block rollback or hide original failure.
rm -f "$ROLLBACK_LOG"; : > "$ROLLBACK_LOG"
OUT_TIMEOUT="$TMP/timeout.out"
export FAKE_PS_SLEEP=2
export RELEASE_FAILURE_DIAGNOSTICS_TIMEOUT_SECONDS=1
handle_candidate_release_failure "$TMP/deploy" "$ENV_FILE" "$CANDIDATE_SHA" "$ENV_FILE" "$TMP" "$CURRENT" "$TMP/prior.env" > "$OUT_TIMEOUT" 2>&1
unset FAKE_PS_SLEEP RELEASE_FAILURE_DIAGNOSTICS_TIMEOUT_SECONDS
expect_contains "$OUT_TIMEOUT" "deploy_failed_candidate_sha=$CANDIDATE_SHA"
expect_contains "$OUT_TIMEOUT" "deploy_failure_diagnostics=timeout_or_failed"
expect_contains "$OUT_TIMEOUT" "automatic_rollback_succeeded_candidate_sha=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
grep -Fq "rollback_release_with_files $TMP/deploy $ENV_FILE $ENV_FILE $CURRENT $TMP/prior.env $TMP/auto-rollback" "$ROLLBACK_LOG" \
  || fail "rollback did not proceed after diagnostics timeout"
echo "PASS: diagnostics timeout/failure does not block automatic rollback"

# Docker unavailable/failure is best-effort and still allows rollback.
rm -f "$ROLLBACK_LOG"; : > "$ROLLBACK_LOG"
OUT_PS_FAIL="$TMP/ps-fail.out"
export FAKE_PS_FAIL=1
handle_candidate_release_failure "$TMP/deploy" "$ENV_FILE" "$CANDIDATE_SHA" "$ENV_FILE" "$TMP" "$CURRENT" "$TMP/prior.env" > "$OUT_PS_FAIL" 2>&1
unset FAKE_PS_FAIL
expect_contains "$OUT_PS_FAIL" "deploy_failure_diagnostics=ps_unavailable"
expect_contains "$OUT_PS_FAIL" "automatic_rollback_succeeded_candidate_sha=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
grep -Fq "rollback_release_with_files $TMP/deploy $ENV_FILE $ENV_FILE $CURRENT $TMP/prior.env $TMP/auto-rollback" "$ROLLBACK_LOG" \
  || fail "rollback did not proceed after diagnostics docker failure"
echo "PASS: diagnostics docker failure does not block automatic rollback"

# Absent current.env still reports original failure and does not call rollback.
rm -f "$ROLLBACK_LOG"; : > "$ROLLBACK_LOG"
OUT_NO_CURRENT="$TMP/no-current.out"
handle_candidate_release_failure "$TMP/deploy" "$ENV_FILE" "$CANDIDATE_SHA" "$ENV_FILE" "$TMP" "$TMP/missing-current.env" "$TMP/prior.env" > "$OUT_NO_CURRENT" 2>&1
expect_contains "$OUT_NO_CURRENT" "deploy_failed_candidate_sha=$CANDIDATE_SHA"
expect_contains "$OUT_NO_CURRENT" "automatic_rollback_unavailable=no_previous_release"
[ ! -s "$ROLLBACK_LOG" ] || fail "rollback ran without current.env"
echo "PASS: absent current.env keeps failure and skips automatic rollback"

echo "PASS: deploy failure diagnostics tests passed"
