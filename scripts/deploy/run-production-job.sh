#!/usr/bin/env bash
# Run an explicitly approved production one-shot profile against the currently
# active immutable release. Only bootstrap and recovery are allowed; local seed
# and deterministic test harnesses are never available here.
# Usage:
#   CONFIRM_PRODUCTION_BOOTSTRAP=1 \
#   PRODUCTION_DEPLOY_DIR=/owner/dir \
#   PRODUCTION_ENV_FILE=/owner/dir/production.env \
#   bash scripts/deploy/run-production-job.sh bootstrap
set -euo pipefail
umask 077

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=production-common.sh
source "$SCRIPT_DIR/production-common.sh"

require_cmd docker
[[ "$#" -eq 1 ]] || fail "usage: run-production-job.sh <bootstrap|recovery>"
PROFILE="$1"
case "$PROFILE" in
  bootstrap)
    [[ "${CONFIRM_PRODUCTION_BOOTSTRAP:-}" == "1" ]] \
      || fail "refusing bootstrap: set CONFIRM_PRODUCTION_BOOTSTRAP=1 after owner approval"
    ;;
  recovery)
    [[ "${CONFIRM_PRODUCTION_RECOVERY:-}" == "1" ]] \
      || fail "refusing recovery: set CONFIRM_PRODUCTION_RECOVERY=1 after owner approval"
    ;;
  *) fail "unsupported production profile: $PROFILE" ;;
esac

DEPLOY_DIR="${PRODUCTION_DEPLOY_DIR:-}"
BASE_ENV="${PRODUCTION_ENV_FILE:-}"
[[ -n "$BASE_ENV" ]] || fail "PRODUCTION_ENV_FILE is required"
[[ "$BASE_ENV" == /* ]] || fail "PRODUCTION_ENV_FILE must be an absolute path"
prepare_deploy_paths "$DEPLOY_DIR"
validate_base_env "$BASE_ENV"

CURRENT="$DEPLOY_DIR/releases/current.env"
[[ -f "$CURRENT" ]] || fail "no active release manifest at $CURRENT"
validate_release_manifest "$CURRENT"

WORK="$(mktemp -d "$DEPLOY_DIR/releases/.job.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
chmod 700 "$WORK"
MERGED="$WORK/active.env"
render_merged_env "$BASE_ENV" "$CURRENT" "$MERGED"
compose_in_dir "$DEPLOY_DIR" "$MERGED" --profile "$PROFILE" config --quiet >/dev/null
compose_in_dir "$DEPLOY_DIR" "$MERGED" --profile "$PROFILE" run --rm "$PROFILE"
