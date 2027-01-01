#!/usr/bin/env bash
# Roll back production application containers to releases/previous.env.
# Requires explicit owner confirmation; never prints secrets, never deletes data.
# Usage:
#   CONFIRM_PRODUCTION_ROLLBACK=1 \
#   PRODUCTION_DEPLOY_DIR=/owner/dir \
#   PRODUCTION_ENV_FILE=/owner/dir/production.env \
#   bash scripts/deploy/rollback-production.sh
set -euo pipefail
umask 077

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=production-common.sh
source "$SCRIPT_DIR/production-common.sh"

require_cmd docker
require_cmd jq
require_cmd curl
[[ "${CONFIRM_PRODUCTION_ROLLBACK:-}" == "1" ]] \
  || fail "refusing rollback: set CONFIRM_PRODUCTION_ROLLBACK=1 after owner activation approval"

DEPLOY_DIR="${PRODUCTION_DEPLOY_DIR:-}"
BASE_ENV="${PRODUCTION_ENV_FILE:-}"
[[ -n "$BASE_ENV" ]] || fail "PRODUCTION_ENV_FILE is required"
[[ "$BASE_ENV" == /* ]] || fail "PRODUCTION_ENV_FILE must be an absolute path"
prepare_deploy_paths "$DEPLOY_DIR"
validate_base_env "$BASE_ENV"

CURRENT="$DEPLOY_DIR/releases/current.env"
PREVIOUS="$DEPLOY_DIR/releases/previous.env"
[[ -f "$CURRENT" ]] || fail "no active release manifest at $CURRENT"
[[ -f "$PREVIOUS" ]] || fail "no previous release manifest at $PREVIOUS"
validate_release_manifest "$CURRENT"
validate_release_manifest "$PREVIOUS"

CURRENT_SHA="$(env_value "$CURRENT" RELEASE_CANDIDATE_SHA)"
TARGET_SHA="$(env_value "$PREVIOUS" RELEASE_CANDIDATE_SHA)"
WORK="$(mktemp -d "$DEPLOY_DIR/releases/.rollback.XXXXXX")"
# Safety net: if the script exits while host nginx is stopped for the ingress
# cutover (SIGINT, unexpected error), restore nginx unless the Compose proxy
# already owns 80/443.
cleanup() {
  local rc=$?
  trap - EXIT
  ingress_cutover_restore >/dev/null 2>&1 || true
  # If a failed rollback left the legacy WAHA attached without a committed
  # Caddy ingress, drop the non-persistent attachment so host state is unchanged.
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
CURRENT_MERGED="$WORK/current.env"
MERGED="$WORK/previous.env"
render_merged_env "$BASE_ENV" "$CURRENT" "$CURRENT_MERGED"

if ! rollback_release_with_files \
  "$DEPLOY_DIR" "$BASE_ENV" "$CURRENT_MERGED" "$PREVIOUS" "$MERGED" "$WORK"; then
  echo "rollback_release_failed=1" >&2
  exit 1
fi

# Rollback succeeded: preserve the rolled-back manifest for audit, then make
# the previous verified manifest active.
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
ARCHIVE="$DEPLOY_DIR/releases/rolled-back-${STAMP}.env"
install -m 600 "$CURRENT" "$ARCHIVE"
install -m 600 "$PREVIOUS" "$CURRENT.new"
mv "$CURRENT.new" "$CURRENT"
rm -f "$PREVIOUS"

echo "rolled_back_from_candidate_sha=$CURRENT_SHA"
echo "rollback_candidate_sha=$TARGET_SHA"
echo "archived_manifest=$ARCHIVE"
