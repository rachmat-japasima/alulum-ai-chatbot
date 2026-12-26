#!/usr/bin/env bash
# Owner-approved synthetic Gate 6 alert delivery test through production
# Alertmanager. Requires CONFIRM_ALERT_TEST=1. Never prints SMTP credentials,
# recipient addresses, env values, metric labels, or Alertmanager receiver
# config. Alertmanager counters prove only an accepted alert and an observed
# email notification attempt; production email receipt must be confirmed by
# the owner in the configured inbox.
set -euo pipefail
umask 077

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
# shellcheck source=../deploy/production-common.sh
source "$ROOT/scripts/deploy/production-common.sh"
# shellcheck source=alert-test-lib.sh
source "$ROOT/scripts/observability/alert-test-lib.sh"

[[ "${CONFIRM_ALERT_TEST:-}" == "1" ]] \
  || fail "refusing alert test: set CONFIRM_ALERT_TEST=1 only after owner approval and SMTP recipient confirmation"
WAIT_SECONDS="${ALERT_TEST_WAIT_SECONDS:-90}"
[[ "$WAIT_SECONDS" =~ ^[1-9][0-9]*$ ]] || fail "ALERT_TEST_WAIT_SECONDS must be a positive integer"
SETTLE_SECONDS="${ALERT_TEST_SETTLE_SECONDS:-30}"
[[ "$SETTLE_SECONDS" =~ ^[1-9][0-9]*$ ]] || fail "ALERT_TEST_SETTLE_SECONDS must be a positive integer"
require_cmd docker

DEPLOY_DIR="${PRODUCTION_DEPLOY_DIR:-}"
BASE_ENV="${PRODUCTION_ENV_FILE:-}"
[[ -n "$DEPLOY_DIR" && -n "$BASE_ENV" ]] || fail "PRODUCTION_DEPLOY_DIR and PRODUCTION_ENV_FILE are required"
[[ "$DEPLOY_DIR" == /* && "$BASE_ENV" == /* ]] || fail "production paths must be absolute"
prepare_deploy_paths "$DEPLOY_DIR"
validate_base_env "$BASE_ENV"
CURRENT="$DEPLOY_DIR/releases/current.env"
[[ -f "$CURRENT" ]] || fail "active release manifest is missing: $CURRENT"
validate_release_manifest "$CURRENT"

WORK="$(mktemp -d "$DEPLOY_DIR/releases/.alert-test.XXXXXX")"
trap 'rm -rf -- "$WORK"' EXIT
chmod 700 "$WORK"
MERGED="$WORK/merged.env"
render_merged_env "$BASE_ENV" "$CURRENT" "$MERGED"

amtool_cmd() {
  compose_in_dir "$DEPLOY_DIR" "$MERGED" exec -T alertmanager \
    /bin/amtool --alertmanager.url=http://127.0.0.1:9093 "$@"
}
ALERT_NAME="Gate6AlertPathTest-$RANDOM-$$"
END_TIME="$(date -u -d '+5 minutes' '+%Y-%m-%dT%H:%M:%SZ')"
START_TIME="$(date -u '+%Y-%m-%dT%H:%M:%SZ')"

# Baseline notification counters for the email integration only, without
# printing any metric labels that might identify a receiver/channel.
metrics() {
  compose_in_dir "$DEPLOY_DIR" "$MERGED" exec -T alertmanager \
    /bin/wget -q -O - http://127.0.0.1:9093/metrics 2>/dev/null
}
BEFORE="$(metrics)" || fail "could not read Alertmanager metrics before test"
BEFORE_TOTAL="$(alert_email_counter alertmanager_notifications_total "$BEFORE")"
BEFORE_FAILED="$(alert_email_counter alertmanager_notifications_failed_total "$BEFORE")"

# Add an alert with an automatic 5-minute expiry so it resolves promptly.
amtool_cmd alert add alertname="$ALERT_NAME" gate6_test=synthetic severity=warning \
  --annotation=summary="Gate 6 synthetic alert delivery test" \
  --annotation=description="Owner-approved synthetic delivery test; no production data." \
  --annotation=runbook="deployments/production/OBSERVABILITY.md#activation-and-synthetic-alert-test" \
  --generator-url="https://alulum.invalid/gate6-synthetic" \
  --start="$START_TIME" --end="$END_TIME" >/dev/null \
  || fail "Alertmanager rejected the synthetic alert"

# Verify acceptance in the Alertmanager alert API.
ACCEPTED=0
for _ in $(seq 1 15); do
  if amtool_cmd alert query gate6_test=synthetic alertname="$ALERT_NAME" >/dev/null 2>&1; then
    ACCEPTED=1
    break
  fi
  sleep 1
done
[ "$ACCEPTED" = "1" ] || fail "synthetic alert was not visible in Alertmanager after submission"

# Alertmanager group_wait is 30s by default. Wait for an email notification
# attempt, then enforce the pre-validated post-attempt settle window so a late
# failed counter increment within that window cannot produce a false PASS. Only
# integration="email" is observed.
alert_wait_email_attempt metrics "$WAIT_SECONDS" "$SETTLE_SECONDS" "$BEFORE_TOTAL" "$BEFORE_FAILED"
