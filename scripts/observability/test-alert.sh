#!/usr/bin/env bash
# Owner-approved synthetic Gate 6 alert delivery test through production
# Alertmanager. Requires CONFIRM_ALERT_TEST=1. Never prints SMTP credentials,
# recipient addresses, env values, or Alertmanager receiver config. Production
# email receipt must be confirmed by the owner in the configured inbox; this
# script verifies acceptance and that Alertmanager attempted a successful SMTP
# email notification.
set -euo pipefail
umask 077

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
# shellcheck source=../deploy/production-common.sh
source "$ROOT/scripts/deploy/production-common.sh"

[[ "${CONFIRM_ALERT_TEST:-}" == "1" ]] \
  || fail "refusing alert test: set CONFIRM_ALERT_TEST=1 only after owner approval and SMTP recipient confirmation"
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

# Baseline notification counters (sum across all integrations) without
# printing any metric labels that might identify a receiver/channel.
metrics() {
  compose_in_dir "$DEPLOY_DIR" "$MERGED" exec -T alertmanager \
    /bin/wget -q -O - http://127.0.0.1:9093/metrics 2>/dev/null
}
counter() {
  local name="$1" output="$2"
  awk -v n="$name" '{ key = $1; sub(/\{.*/, "", key); if (key == n) sum += $2 } END { printf "%.0f\n", sum + 0 }' <<< "$output"
}
BEFORE="$(metrics)" || fail "could not read Alertmanager metrics before test"
BEFORE_TOTAL="$(counter alertmanager_notifications_total "$BEFORE")"
BEFORE_FAILED="$(counter alertmanager_notifications_failed_total "$BEFORE")"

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

# Alertmanager group_wait is 30s by default; wait for an email notification
# attempt. A failed counter increase fails closed (SMTP/receiver problem).
WAIT_SECONDS="${ALERT_TEST_WAIT_SECONDS:-90}"
[[ "$WAIT_SECONDS" =~ ^[1-9][0-9]*$ ]] || fail "ALERT_TEST_WAIT_SECONDS must be a positive integer"
NOTIFIED=0
for _ in $(seq 1 "$WAIT_SECONDS"); do
  sleep 1
  NOW="$(metrics)" || continue
  NOW_TOTAL="$(counter alertmanager_notifications_total "$NOW")"
  NOW_FAILED="$(counter alertmanager_notifications_failed_total "$NOW")"
  if [ "$NOW_TOTAL" -gt "$BEFORE_TOTAL" ]; then
    if [ "$NOW_FAILED" -gt "$BEFORE_FAILED" ]; then
      fail "Alertmanager attempted a notification but failed counter increased; check SMTP/receiver config without printing credentials"
    fi
    NOTIFIED=1
    break
  fi
done
[ "$NOTIFIED" = "1" ] || fail "no Alertmanager email notification attempt observed within ${WAIT_SECONDS}s; owner must confirm SMTP receiver config"

echo "PASS: Alertmanager accepted synthetic alert and recorded a successful email notification attempt"
echo "PASS: owner must confirm receipt in the configured inbox; no SMTP credential or secret was printed"
