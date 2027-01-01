#!/usr/bin/env bash
# Apply one immutable production release manifest on the target VPS.
# Requires explicit owner activation confirmation; never prints secrets.
# Usage:
#   CONFIRM_PRODUCTION_DEPLOY=1 \
#   PRODUCTION_DEPLOY_DIR=/owner/dir \
#   PRODUCTION_ENV_FILE=/owner/dir/production.env \
#   bash scripts/deploy/deploy-production.sh /owner/dir/releases/<sha>.env
set -euo pipefail
umask 077

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=production-common.sh
source "$SCRIPT_DIR/production-common.sh"

require_cmd docker
require_cmd jq
require_cmd curl
[[ "${CONFIRM_PRODUCTION_DEPLOY:-}" == "1" ]] \
  || fail "refusing deploy: set CONFIRM_PRODUCTION_DEPLOY=1 after owner activation approval"
[[ "$#" -eq 1 ]] || fail "usage: deploy-production.sh <release-manifest.env>"

DEPLOY_DIR="${PRODUCTION_DEPLOY_DIR:-}"
BASE_ENV="${PRODUCTION_ENV_FILE:-}"
RELEASE_FILE="$1"
[[ -n "$BASE_ENV" ]] || fail "PRODUCTION_ENV_FILE is required"
[[ "$BASE_ENV" == /* ]] || fail "PRODUCTION_ENV_FILE must be an absolute path"
[[ -f "$RELEASE_FILE" ]] || fail "release manifest does not exist: $RELEASE_FILE"

prepare_deploy_paths "$DEPLOY_DIR"
validate_base_env "$BASE_ENV"
validate_release_manifest "$RELEASE_FILE"

TARGET_SHA="$(env_value "$RELEASE_FILE" RELEASE_CANDIDATE_SHA)"
CURRENT="$DEPLOY_DIR/releases/current.env"
PREVIOUS="$DEPLOY_DIR/releases/previous.env"
if [ -f "$CURRENT" ]; then
  PRIOR_SHA="$(env_value "$CURRENT" RELEASE_CANDIDATE_SHA)"
  verify_deployment_snapshot "$DEPLOY_DIR" "$PRIOR_SHA" \
    || fail "refusing deploy: prior deployment snapshot is missing or invalid; snapshot active files before applying candidate files"
fi
WORK="$(mktemp -d "$DEPLOY_DIR/releases/.deploy.XXXXXX")"
# Safety net: if the script exits while host nginx is stopped for the ingress
# cutover (SIGINT, unexpected error), restore nginx unless the Compose proxy
# already owns 80/443.
cleanup() {
  local rc=$?
  trap - EXIT
  ingress_cutover_restore >/dev/null 2>&1 || true
  # If a failed run left the legacy WAHA attached without a committed Caddy
  # ingress, drop the non-persistent attachment so host state is unchanged.
  if [ "${LEGACY_WAHA_CUTOVER_ACTIVE:-0}" != "1" ]; then
    if [ "${LEGACY_WAHA_BACKEND_ATTACHED:-0}" = "1" ] || [ "${LEGACY_WAHA_ATTACHED:-0}" = "1" ]; then
      legacy_waha_detach >/dev/null 2>&1 || true
    fi
  fi
  rm -rf "$WORK"
  exit "$rc"
}
trap cleanup EXIT
chmod 700 "$WORK"
MERGED="$WORK/new.env"
PRIOR_MERGED="$WORK/prior.env"

# Apply the exact new manifest. Keep current/previous unchanged until success.
# Capture bounded redacted diagnostics before automatic rollback replaces the
# failed candidate containers; diagnostics failure must never block rollback.
if ! apply_release "$DEPLOY_DIR" "$BASE_ENV" "$RELEASE_FILE" "$MERGED"; then
  handle_candidate_release_failure \
    "$DEPLOY_DIR" "$BASE_ENV" "$TARGET_SHA" "$MERGED" "$WORK" "$CURRENT" "$PRIOR_MERGED"
  exit 1
fi

# Record the new active release and retain the prior known-good manifest.
if [[ -f "$CURRENT" ]]; then
  install -m 600 "$CURRENT" "$PREVIOUS"
fi
install -m 600 "$RELEASE_FILE" "$CURRENT.new"
mv "$CURRENT.new" "$CURRENT"

echo "deployed_candidate_sha=$TARGET_SHA"
echo "current_release_manifest=$CURRENT"
if [[ -f "$PREVIOUS" ]]; then
  echo "previous_release_candidate_sha=$(env_value "$PREVIOUS" RELEASE_CANDIDATE_SHA)"
fi
