#!/usr/bin/env bash
# Legacy WAHA app-wiring cutover (Gate 6, owner-approved step).
#
# Switches the preserved legacy host WAHA session webhook from the obsolete
# automation targets to the app's internal HMAC-signed endpoint
# (`http://api:8080/webhooks/whatsapp`, events message,message.ack,session.status),
# attaching the legacy container to the private production backend network when
# needed. A root-only snapshot of the prior session config is saved first so
# `rollback` restores the exact prior webhook state. The legacy container, its
# session, and its volumes are never stopped, deleted, or recreated.
#
# Usage:
#   PRODUCTION_DEPLOY_DIR=/owner/dir PRODUCTION_ENV_FILE=/owner/dir/production.env \
#     bash scripts/deploy/cutover-legacy-waha.sh preflight
#   CONFIRM_LEGACY_WAHA_CUTOVER=1 ... cutover-legacy-waha.sh apply
#   ... cutover-legacy-waha.sh verify
#   CONFIRM_LEGACY_WAHA_ROLLBACK=1 ... cutover-legacy-waha.sh rollback
#
# Never prints API keys, webhook secrets, webhook URLs, or session material.
set -euo pipefail
umask 077

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=production-common.sh
source "$SCRIPT_DIR/production-common.sh"

require_cmd docker
require_cmd jq
require_cmd curl
[[ "$#" -eq 1 ]] || fail "usage: cutover-legacy-waha.sh preflight|apply|verify|rollback"
ACTION="$1"

DEPLOY_DIR="${PRODUCTION_DEPLOY_DIR:-}"
BASE_ENV="${PRODUCTION_ENV_FILE:-}"
[[ -n "$DEPLOY_DIR" ]] || fail "PRODUCTION_DEPLOY_DIR is required"
[[ "$DEPLOY_DIR" == /* ]] || fail "PRODUCTION_DEPLOY_DIR must be an absolute path"
[[ -d "$DEPLOY_DIR" ]] || fail "production deploy directory does not exist"
[[ -n "$BASE_ENV" ]] || fail "PRODUCTION_ENV_FILE is required"
[[ "$BASE_ENV" == /* ]] || fail "PRODUCTION_ENV_FILE must be an absolute path"
validate_base_env "$BASE_ENV"

cutover_preflight() {
  local project container session key secret hash container_check tmp out code label state backend_check
  project="$(env_value "$BASE_ENV" PRODUCTION_PROJECT)"
  container="$(env_value "$BASE_ENV" LEGACY_WAHA_CONTAINER)"
  [ -n "$container" ] || container="waha"
  session="$(env_value "$BASE_ENV" WAHA_SESSION)"
  key="$(env_value "$BASE_ENV" WAHA_API_KEY)"
  secret="$(env_value "$BASE_ENV" WAHA_WEBHOOK_SECRET)"
  LEGACY_WAHA_CONTAINER_NAME="$container"
  if ! legacy_waha_container_validate "$container" "$project"; then
    echo "legacy_waha_cutover_preflight=container_${LEGACY_WAHA_CONTAINER_RESULT}"
    return 1
  fi
  tmp="$(mktemp -d)" || { echo "legacy_waha_cutover_preflight=temp_failed"; return 1; }
  chmod 700 "$tmp"
  out="$tmp/session.json"
  code="$(legacy_waha_api_request "$LEGACY_WAHA_API_URL" GET "/api/sessions/$session" "$key" "$out")"
  case "$code" in
    200) ;;
    401|403) echo "legacy_waha_cutover_preflight=api_key_mismatch"; rm -rf "$tmp"; return 1 ;;
    404) echo "legacy_waha_cutover_preflight=session_missing"; rm -rf "$tmp"; return 1 ;;
    *) echo "legacy_waha_cutover_preflight=waha_unreachable"; rm -rf "$tmp"; return 1 ;;
  esac
  label="$(legacy_waha_session_status_label "$out")"
  if [ "$label" != "WORKING" ]; then
    echo "legacy_waha_cutover_preflight=session_not_working:$label"
    rm -rf "$tmp"
    return 1
  fi
  hash="$(legacy_waha_secret_hash "$secret")"
  state="$(legacy_waha_webhook_state "$out" "$hash")"
  if [ "$state" = "ambiguous" ]; then
    echo "legacy_waha_cutover_preflight=webhooks_state_ambiguous"
    rm -rf "$tmp"
    return 1
  fi
  if ! backend_check="$(legacy_waha_backend_precheck "$project" "$container" "$LEGACY_WAHA_CONTAINER_ID")"; then
    echo "legacy_waha_cutover_preflight=backend_${backend_check}"
    rm -rf "$tmp"
    return 1
  fi
  echo "legacy_waha_cutover_preflight=ok webhooks_state=$state"
  rm -rf "$tmp"
  return 0
}

case "$ACTION" in
  preflight)
    cutover_preflight
    ;;
  apply)
    [[ "${CONFIRM_LEGACY_WAHA_CUTOVER:-}" == "1" ]] \
      || fail "refusing apply: set CONFIRM_LEGACY_WAHA_CUTOVER=1 after owner Gate 6 approval"
    legacy_waha_cutover_apply "$DEPLOY_DIR" "$BASE_ENV"
    ;;
  verify)
    legacy_waha_cutover_verify "$DEPLOY_DIR" "$BASE_ENV"
    ;;
  rollback)
    [[ "${CONFIRM_LEGACY_WAHA_ROLLBACK:-}" == "1" ]] \
      || fail "refusing rollback: set CONFIRM_LEGACY_WAHA_ROLLBACK=1 after owner approval"
    legacy_waha_cutover_rollback "$DEPLOY_DIR" "$BASE_ENV"
    ;;
  *) fail "usage: cutover-legacy-waha.sh preflight|apply|verify|rollback" ;;
esac
