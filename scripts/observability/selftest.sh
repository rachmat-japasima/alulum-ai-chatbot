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

# Template rendering: SMTP values must be read from ENVIRON, rendered only to
# the tmp path, rejected when missing/placeholder/insecure, and never printed.
TMPL="$TMP/alertmanager.yml.tmpl"
OUT="$TMP/render/alertmanager.yml"
mkdir -p "$TMP/render"
cat > "$TMPL" <<'EOF'
host: "__ALERT_SMTP_HOST__"
port: "__ALERT_SMTP_PORT__"
from: "__ALERT_SMTP_FROM__"
to: "__ALERT_SMTP_TO__"
username: "__ALERT_SMTP_USERNAME__"
password: "__ALERT_SMTP_PASSWORD__"
require_tls: __ALERT_SMTP_REQUIRE_TLS__
oncall: "__ALERT_ONCALL_NAME__"
EOF
export ALERT_ONCALL_NAME='owner-oncall-test'
export ALERT_SMTP_HOST='smtp.example.invalid'
export ALERT_SMTP_PORT='587'
export ALERT_SMTP_FROM='alerts@example.invalid'
export ALERT_SMTP_TO='oncall@example.invalid'
export ALERT_SMTP_USERNAME='selftest-user'
export ALERT_SMTP_PASSWORD='selftest-secret-123'
export ALERT_SMTP_REQUIRE_TLS='true'
render_alertmanager() {
  sh "$ROOT/deployments/production/observability/render-template.sh" \
    "$TMPL" "$1" \
    __ALERT_ONCALL_NAME__ ALERT_ONCALL_NAME \
    __ALERT_SMTP_HOST__ ALERT_SMTP_HOST \
    __ALERT_SMTP_PORT__ ALERT_SMTP_PORT \
    __ALERT_SMTP_FROM__ ALERT_SMTP_FROM \
    __ALERT_SMTP_TO__ ALERT_SMTP_TO \
    __ALERT_SMTP_USERNAME__ ALERT_SMTP_USERNAME \
    __ALERT_SMTP_PASSWORD__ ALERT_SMTP_PASSWORD \
    __ALERT_SMTP_REQUIRE_TLS__ ALERT_SMTP_REQUIRE_TLS -- /bin/true
}
render_alertmanager "$OUT"
assert_file_has "$OUT" "selftest-secret-123"
assert_file_has "$OUT" "owner-oncall-test"
assert_file_has "$OUT" "require_tls: true"
[ "$(stat -c '%a' "$OUT")" = "600" ] || fail "rendered Alertmanager config is not mode 0600"
OUT_PERMISSIVE="$TMP/render/alertmanager-permissive-umask.yml"
(
  umask 000
  render_alertmanager "$OUT_PERMISSIVE"
)
[ "$(stat -c '%a' "$OUT_PERMISSIVE")" = "600" ] || fail "rendered config is not mode 0600 under permissive umask"
assert_file_has "$OUT_PERMISSIVE" "selftest-secret-123"
if ( ALERT_SMTP_REQUIRE_TLS=false; render_alertmanager "$TMP/render/bad-tls.yml" ) >/dev/null 2>&1; then
  fail "render-template accepted insecure TLS setting"
fi
if ( ALERT_SMTP_HOST='__OWNER_SMTP_HOST__'; render_alertmanager "$TMP/render/bad-host.yml" ) >/dev/null 2>&1; then
  fail "render-template accepted placeholder SMTP host"
fi
if ( ALERT_SMTP_PORT=abc; render_alertmanager "$TMP/render/bad-port.yml" ) >/dev/null 2>&1; then
  fail "render-template accepted non-numeric SMTP port"
fi
if ( ALERT_SMTP_USERNAME='selftest$user'; render_alertmanager "$TMP/render/bad-dollar-user.yml" ) >/dev/null 2>&1; then
  fail "render-template accepted dollar sign in SMTP username"
fi
if ( ALERT_SMTP_PASSWORD='selftest$secret'; render_alertmanager "$TMP/render/bad-dollar-pass.yml" ) >/dev/null 2>&1; then
  fail "render-template accepted dollar sign in SMTP password"
fi
if ( ALERT_SMTP_FROM=not-an-email; render_alertmanager "$TMP/render/bad-from.yml" ) >/dev/null 2>&1; then
  fail "render-template accepted invalid SMTP from address"
fi
LEAK_OUT="$( ( unset ALERT_SMTP_PASSWORD; render_alertmanager "$TMP/render/bad-missing.yml" ) 2>&1 || true )"
[[ "$LEAK_OUT" != *"selftest-secret-123"* ]] || fail "render-template leaked SMTP password in error output"
if ( unset ALERT_SMTP_PASSWORD; render_alertmanager "$TMP/render/bad-missing.yml" ) >/dev/null 2>&1; then
  fail "render-template accepted missing SMTP password"
fi
echo "PASS: render-template SMTP validation, ENVIRON-only rendering, and 0600 output"

# Production alert-contract validation: valid dummy SMTP passes; insecure,
# placeholder, or malformed values fail closed without printing values.
ALERT_VALID="$TMP/alert-valid.env"
cat > "$ALERT_VALID" <<'EOF'
ALERT_ONCALL_NAME=Rachmat
ALERT_SMTP_HOST=smtp.gmail.com
ALERT_SMTP_PORT=587
ALERT_SMTP_FROM=alerts@dummy.invalid
ALERT_SMTP_TO=oncall@dummy.invalid
ALERT_SMTP_USERNAME=dummy-user
ALERT_SMTP_PASSWORD=dummy-pass-not-real
ALERT_SMTP_REQUIRE_TLS=true
EOF
chmod 600 "$ALERT_VALID"
if ! ( source "$ROOT/scripts/deploy/production-common.sh"; validate_alert_contract "$ALERT_VALID" ); then
  fail "production alert validator rejected valid dummy SMTP contract"
fi
sed 's/^ALERT_SMTP_REQUIRE_TLS=true$/ALERT_SMTP_REQUIRE_TLS=false/' "$ALERT_VALID" > "$TMP/alert-insecure.env"
if ( source "$ROOT/scripts/deploy/production-common.sh"; validate_alert_contract "$TMP/alert-insecure.env" ) >/dev/null 2>&1; then
  fail "production alert validator accepted insecure SMTP TLS=false"
fi
sed 's/^ALERT_SMTP_HOST=.*/ALERT_SMTP_HOST=__OWNER_SMTP_HOST__/' "$ALERT_VALID" > "$TMP/alert-placeholder.env"
if ( source "$ROOT/scripts/deploy/production-common.sh"; validate_alert_contract "$TMP/alert-placeholder.env" ) >/dev/null 2>&1; then
  fail "production alert validator accepted placeholder SMTP host"
fi
sed 's/^ALERT_SMTP_HOST=.*/ALERT_SMTP_HOST=smtp.example.test/' "$ALERT_VALID" > "$TMP/alert-host.env"
if ( source "$ROOT/scripts/deploy/production-common.sh"; validate_alert_contract "$TMP/alert-host.env" ) >/dev/null 2>&1; then
  fail "production alert validator accepted non-Gmail SMTP host"
fi
sed 's/^ALERT_SMTP_PORT=.*/ALERT_SMTP_PORT=465/' "$ALERT_VALID" > "$TMP/alert-port.env"
if ( source "$ROOT/scripts/deploy/production-common.sh"; validate_alert_contract "$TMP/alert-port.env" ) >/dev/null 2>&1; then
  fail "production alert validator accepted non-587 SMTP port"
fi
sed 's/^ALERT_SMTP_USERNAME=.*/ALERT_SMTP_USERNAME=selftest$user/' "$ALERT_VALID" > "$TMP/alert-dollar-user.env"
chmod 600 "$TMP/alert-dollar-user.env"
if ( source "$ROOT/scripts/deploy/production-common.sh"; validate_alert_contract "$TMP/alert-dollar-user.env" ) >/dev/null 2>&1; then
  fail "production alert validator accepted dollar sign in SMTP username"
fi
sed 's/^ALERT_SMTP_PASSWORD=.*/ALERT_SMTP_PASSWORD=selftest$secret/' "$ALERT_VALID" > "$TMP/alert-dollar-pass.env"
chmod 600 "$TMP/alert-dollar-pass.env"
if ( source "$ROOT/scripts/deploy/production-common.sh"; validate_alert_contract "$TMP/alert-dollar-pass.env" ) >/dev/null 2>&1; then
  fail "production alert validator accepted dollar sign in SMTP password"
fi
echo "PASS: selftest rejects dollar signs in SMTP auth values"
echo "PASS: production alert validator accepts dummy SMTP and fails closed on insecure/placeholder config"

# Alert email-path settle race regression: deterministic fake metrics provider
# (no container/network). A late email failed_total increment must fail closed,
# and output must never include receiver labels, synthetic credentials, or
# addresses. Unrelated integration counters must be ignored.
# shellcheck source=alert-test-lib.sh
source "$ROOT/scripts/observability/alert-test-lib.sh"
ALERT_TEST_SECRET='selftest-alert-secret-987654321'
ALERT_TEST_ADDRESS='oncall-selftest@example.invalid'
EMAIL_COUNTER_OUT="$(alert_email_counter alertmanager_notifications_total \
  "$(printf 'alertmanager_notifications_total{integration="email",receiver="%s",secret="%s"} 2\nalertmanager_notifications_total{integration="webhook",receiver="%s"} 9\n' \
    "$ALERT_TEST_ADDRESS" "$ALERT_TEST_SECRET" "$ALERT_TEST_ADDRESS")")"
[ "$EMAIL_COUNTER_OUT" = "2" ] || fail "email counter filter included unrelated integration or missed email integration"

ALERT_TEST_CALLS="$TMP/alert-test-calls"
printf '0\n' > "$ALERT_TEST_CALLS"
selftest_alert_metrics_late_fail() {
  local n
  n="$(cat "$ALERT_TEST_CALLS")"
  n=$((n + 1))
  printf '%s\n' "$n" > "$ALERT_TEST_CALLS"
  printf 'alertmanager_notifications_total{integration="email",receiver="%s",secret="%s"} 1\n' \
    "$ALERT_TEST_ADDRESS" "$ALERT_TEST_SECRET"
  if [ "$n" -ge 2 ]; then
    printf 'alertmanager_notifications_failed_total{integration="email",receiver="%s",secret="%s"} 1\n' \
      "$ALERT_TEST_ADDRESS" "$ALERT_TEST_SECRET"
  else
    printf 'alertmanager_notifications_failed_total{integration="email",receiver="%s",secret="%s"} 0\n' \
      "$ALERT_TEST_ADDRESS" "$ALERT_TEST_SECRET"
  fi
  printf 'alertmanager_notifications_total{integration="webhook",receiver="%s"} 9\n' "$ALERT_TEST_ADDRESS"
  printf 'alertmanager_notifications_failed_total{integration="webhook",receiver="%s"} 9\n' "$ALERT_TEST_ADDRESS"
}
set +e
LATE_FAIL_OUT="$(alert_wait_email_attempt selftest_alert_metrics_late_fail 1 1 0 0 2>&1)"
LATE_FAIL_RC=$?
set -e
[ "$LATE_FAIL_RC" -ne 0 ] || fail "late email failed_total increment did not fail the settle window"
[[ "$LATE_FAIL_OUT" == *"during the 1s post-attempt settle window"* ]] || fail "late-failure output missing settle-window reason"
[[ "$LATE_FAIL_OUT" != *"$ALERT_TEST_SECRET"* ]] || fail "late-failure output leaked synthetic credential"
[[ "$LATE_FAIL_OUT" != *"$ALERT_TEST_ADDRESS"* ]] || fail "late-failure output leaked synthetic address"

selftest_alert_metrics_settled() {
  printf 'alertmanager_notifications_total{integration="email",receiver="%s",secret="%s"} 1\n' \
    "$ALERT_TEST_ADDRESS" "$ALERT_TEST_SECRET"
  printf 'alertmanager_notifications_failed_total{integration="email",receiver="%s",secret="%s"} 0\n' \
    "$ALERT_TEST_ADDRESS" "$ALERT_TEST_SECRET"
  printf 'alertmanager_notifications_total{integration="webhook",receiver="%s"} 9\n' "$ALERT_TEST_ADDRESS"
  printf 'alertmanager_notifications_failed_total{integration="webhook",receiver="%s"} 0\n' "$ALERT_TEST_ADDRESS"
}
SETTLED_OUT="$(alert_wait_email_attempt selftest_alert_metrics_settled 1 1 0 0 2>&1)" \
  || fail "email attempt with unchanged failed_total failed during settle window"
[[ "$SETTLED_OUT" == *"PASS_ATTEMPT"* && "$SETTLED_OUT" == *"PENDING_OWNER_RECEIPT"* ]] \
  || fail "settled output did not distinguish observed attempt from owner-confirmed receipt"
[[ "$SETTLED_OUT" != *"$ALERT_TEST_SECRET"* && "$SETTLED_OUT" != *"$ALERT_TEST_ADDRESS"* ]] \
  || fail "settled output leaked synthetic credential or address"
echo "PASS: alert test settle race fails closed on late email failed_total increment without leaking labels/secrets"

# Invalid test timings must fail before any path setup or docker/alert submission.
FAKEBIN="$TMP/fakebin"
DOCKER_MARKER="$TMP/docker-called"
mkdir -p "$FAKEBIN"
printf '#!/usr/bin/env bash\ntouch "$SELFTEST_DOCKER_MARKER"\nexit 99\n' > "$FAKEBIN/docker"
chmod 700 "$FAKEBIN/docker"
for setting in ALERT_TEST_WAIT_SECONDS ALERT_TEST_SETTLE_SECONDS; do
  rm -f "$DOCKER_MARKER"
  set +e
  BAD_TIMING_OUT="$(env CONFIRM_ALERT_TEST=1 "$setting=0" \
    PATH="$FAKEBIN:$PATH" SELFTEST_DOCKER_MARKER="$DOCKER_MARKER" \
    bash "$ROOT/scripts/observability/test-alert.sh" 2>&1)"
  BAD_TIMING_RC=$?
  set -e
  [ "$BAD_TIMING_RC" -ne 0 ] || fail "invalid $setting did not fail closed"
  [[ "$BAD_TIMING_OUT" == *"$setting must be a positive integer"* ]] \
    || fail "invalid $setting failed after other work instead of at env validation"
  [ ! -e "$DOCKER_MARKER" ] || fail "invalid $setting invoked docker before failing"
done
echo "PASS: invalid alert test timings fail before submission without docker side effects"

# Egress exposure check: backend stays internal; only alertmanager,
# blackbox-exporter, api, and knowledge-worker join the non-internal egress
# bridge (alertmanager SMTP, blackbox TLS probe, api/knowledge-worker R2).
COMPOSE="$ROOT/deployments/production/docker-compose.yml"
NET_MEMBERSHIP="$(awk '
  /^  [A-Za-z0-9_-]+:$/ { svc=$1; sub(/:$/, "", svc); next }
  /^    networks: \[/ {
    line=$0
    sub(/^    networks: \[/, "", line)
    sub(/\].*/, "", line)
    n=split(line, nets, /, */)
    for (i=1; i<=n; i++) print svc " " nets[i]
  }
' "$COMPOSE" | sort -u)"
for required_egress in alertmanager api blackbox-exporter knowledge-worker; do
  grep -qx "$required_egress egress" <<<"$NET_MEMBERSHIP" \
    || fail "egress network is missing $required_egress"
done
if [ "$(grep ' egress$' <<<"$NET_MEMBERSHIP" | awk '{print $1}' | sort | tr '\n' ' ')" != "alertmanager api blackbox-exporter knowledge-worker " ]; then
  fail "egress network has unexpected service membership"
fi
if ! awk '/^  backend:$/{in_backend=1; next} in_backend && /^  [a-z]/ {exit} in_backend && /internal: true/ {found=1} END {exit !found}' "$COMPOSE"; then
  fail "backend network is not internal: true"
fi
if awk '/^  egress:$/{in_egress=1; next} in_egress && /^  [a-z]/ {exit} in_egress && /internal: true/ {found=1} END {exit found?0:1}' "$COMPOSE"; then
  fail "egress network must not be internal"
fi
echo "PASS: selftest confirms limited egress membership and internal backend"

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
  'ALERT_SMTP_PASSWORD=scan-secret-987654321' \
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
