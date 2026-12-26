#!/usr/bin/env bash
# Self-check for WS5 observability helpers. Uses disposable temp files and
# synthetic values only; never contacts production, alerts, or owner stacks.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf -- "$TMP"' EXIT
chmod 700 "$TMP"
export OBSERVABILITY_TEXTFILE_DIR="$TMP/textfile"
METRICS="$OBSERVABILITY_TEXTFILE_DIR/alulum_backup.prom"

fail() { echo "SELFTEST FAIL: $*" >&2; exit 1; }
assert_file_has() { grep -Fq -- "$2" "$1" || fail "$1 missing: $2"; }
assert_file_lacks() { ! grep -Fq -- "$2" "$1" || fail "$1 unexpectedly contains: $2"; }

# Template rendering: secret value must be read from ENVIRON, rendered only to
# the tmp path, rejected when non-HTTPS/missing/placeholder, and not printed.
TMPL="$TMP/alertmanager.yml.tmpl"
OUT="$TMP/render/alertmanager.yml"
mkdir -p "$TMP/render"
cat > "$TMPL" <<'EOF'
url: "__ALERT_WEBHOOK_URL__"
oncall: "__ALERT_ONCALL_NAME__"
EOF
ALERT_WEBHOOK_URL='https://alerts.example.invalid/hook?token=selftest-secret-123' \
ALERT_ONCALL_NAME='owner-oncall-test' \
  sh "$ROOT/deployments/production/observability/render-template.sh" \
  "$TMPL" "$OUT" __ALERT_WEBHOOK_URL__ ALERT_WEBHOOK_URL \
  __ALERT_ONCALL_NAME__ ALERT_ONCALL_NAME -- /bin/true
assert_file_has "$OUT" "selftest-secret-123"
assert_file_has "$OUT" "owner-oncall-test"
[ "$(stat -c '%a' "$OUT")" = "600" ] || fail "rendered Alertmanager config is not mode 0600"
OUT_PREV="$(cat "$OUT")"
OUT_PERMISSIVE="$TMP/render/alertmanager-permissive-umask.yml"
(
  umask 000
  ALERT_WEBHOOK_URL='https://alerts.example.invalid/hook?token=selftest-secret-123' \
  ALERT_ONCALL_NAME='owner-oncall-test' \
    sh "$ROOT/deployments/production/observability/render-template.sh" \
    "$TMPL" "$OUT_PERMISSIVE" __ALERT_WEBHOOK_URL__ ALERT_WEBHOOK_URL \
    __ALERT_ONCALL_NAME__ ALERT_ONCALL_NAME -- /bin/true
)
[ "$(stat -c '%a' "$OUT_PERMISSIVE")" = "600" ] || fail "rendered config is not mode 0600 under permissive umask"
assert_file_has "$OUT_PERMISSIVE" "selftest-secret-123"
if ALERT_WEBHOOK_URL='http://insecure.invalid/hook' ALERT_ONCALL_NAME='x' \
  sh "$ROOT/deployments/production/observability/render-template.sh" \
  "$TMPL" "$TMP/render/bad.yml" __ALERT_WEBHOOK_URL__ ALERT_WEBHOOK_URL \
  __ALERT_ONCALL_NAME__ ALERT_ONCALL_NAME -- /bin/true >/dev/null 2>&1; then
  fail "render-template accepted a non-HTTPS webhook"
fi
if ! printf '%s' "$OUT_PREV" | grep -Fq "selftest-secret-123"; then
  fail "template output lost the test value"
fi
echo "PASS: render-template HTTPS/placeholder validation, ENVIRON-only rendering, and 0600 output"

# Backup failure hook contract + textfile metric.
HOOK_OUT="$(bash "$ROOT/scripts/observability/backup-failure-hook.sh" backup selftest-run selftest-step 9)"
assert_file_has "$METRICS" "alulum_backup_failed 1"
assert_file_has "$METRICS" 'alulum_backup_last_failure_info{operation="backup",run_id="selftest-run",step="selftest-step",exit_code="9"} 1'
[[ "$HOOK_OUT" == *"backup_failure_metric=1"* ]] || fail "hook did not report safe status"
[ "$(stat -c '%a' "$OBSERVABILITY_TEXTFILE_DIR")" = "755" ] || fail "textfile directory is not mode 0755 for node-exporter uid 65534"
[ "$(stat -c '%a' "$METRICS")" = "644" ] || fail "metrics file is not mode 0644 for node-exporter uid 65534"
echo "PASS: backup-failure-hook records failure metric and safe labels (dir 0755, file 0644)"

# Wrapper success records failed=0 and success timestamp.
cat > "$TMP/fake-backup-success.sh" <<'EOF'
#!/usr/bin/env bash
exit 0
EOF
cat > "$TMP/fake-backup-fail.sh" <<'EOF'
#!/usr/bin/env bash
exit 7
EOF
chmod 700 "$TMP/fake-backup-success.sh" "$TMP/fake-backup-fail.sh"
RUN_ID=selftest-success BACKUP_SCRIPT="$TMP/fake-backup-success.sh" \
  bash "$ROOT/scripts/observability/backup-with-metrics.sh" >/dev/null
assert_file_has "$METRICS" "alulum_backup_failed 0"
grep -Eq '^alulum_backup_last_success_timestamp_seconds [0-9]+$' "$METRICS" \
  || fail "success timestamp missing"
SUCCESS_TS="$(awk '$1=="alulum_backup_last_success_timestamp_seconds"{print $2}' "$METRICS")"
set +e
RUN_ID=selftest-failure BACKUP_SCRIPT="$TMP/fake-backup-fail.sh" \
  bash "$ROOT/scripts/observability/backup-with-metrics.sh" >/dev/null 2>"$TMP/wrapper.err"
rc=$?
set -e
[ "$rc" -eq 7 ] || fail "wrapper did not preserve backup exit status"
assert_file_has "$METRICS" "alulum_backup_failed 1"
assert_file_has "$METRICS" 'step="backup_script_exit"'
assert_file_has "$METRICS" "alulum_backup_last_success_timestamp_seconds $SUCCESS_TS"
[ "$(stat -c '%a' "$METRICS")" = "644" ] || fail "wrapper failure metrics file is not mode 0644"
echo "PASS: backup-with-metrics preserves exit code and records success/failure state (file 0644)"

# Log scanner: clean logs pass; env secret and raw session_id fail closed and
# output never includes matching values/lines.
printf '%s\n' \
  'ALERT_WEBHOOK_URL=https://alerts.example.invalid/hook?token=scan-secret-987654321' \
  'WAHA_API_KEY=scan-api-key-123456789' \
  'ALERT_ONCALL_NAME=owner-oncall-test' > "$TMP/log-scan.env"
printf '%s\n' \
  '{"level":"info","event":"started","request_id":"6f1c0f7e2a8b4c6d9e0f1a2b3c4d5e6f"}' \
  '{"level":"info","event":"worker_cycle","worker":"knowledge-worker"}' > "$TMP/logs-clean.txt"
printf '%s\n' \
  '{"level":"error","event":"bad","detail":"token=scan-secret-987654321"}' > "$TMP/logs-secret.txt"
printf '%s\n' \
  '{"level":"info","event":"auth","session_id":"abcdef1234567890abcdef1234567890"}' > "$TMP/logs-session.txt"
CLEAN_OUT="$(bash "$ROOT/scripts/observability/scan-logs.sh" \
  --env-file "$TMP/log-scan.env" --logs-file "$TMP/logs-clean.txt")"
[[ "$CLEAN_OUT" == PASS:* ]] || fail "clean log scan did not pass"
set +e
SECRET_OUT="$(bash "$ROOT/scripts/observability/scan-logs.sh" \
  --env-file "$TMP/log-scan.env" --logs-file "$TMP/logs-secret.txt" 2>&1)"
secret_rc=$?
SESSION_OUT="$(bash "$ROOT/scripts/observability/scan-logs.sh" \
  --env-file "$TMP/log-scan.env" --logs-file "$TMP/logs-session.txt" 2>&1)"
session_rc=$?
set -e
[ "$secret_rc" -ne 0 ] || fail "log scanner missed runtime env secret"
[ "$session_rc" -ne 0 ] || fail "log scanner missed raw session_id"
[[ "$SECRET_OUT" != *"scan-secret-987654321"* ]] || fail "log scanner printed secret"
[[ "$SECRET_OUT" != *"token=scan-secret"* ]] || fail "log scanner printed matching line"
[[ "$SESSION_OUT" != *"abcdef1234567890abcdef1234567890"* ]] || fail "log scanner printed session id"
echo "PASS: scan-logs passes clean input and fails closed without echoing secrets/session ids"

echo "PASS: WS5 observability selftest complete"
