#!/usr/bin/env bash
# Snapshot the active production deployment inputs before candidate files are
# uploaded. Usage:
#   bash scripts/deploy/snapshot-deployment-files.sh <deploy-dir> [release-manifest]
# The manifest defaults to <deploy-dir>/releases/current.env. Never prints
# environment values or secrets.
set -euo pipefail
umask 077

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=production-common.sh
source "$SCRIPT_DIR/production-common.sh"

DEPLOY_DIR="${1:-${PRODUCTION_DEPLOY_DIR:-}}"
MANIFEST="${2:-$DEPLOY_DIR/releases/current.env}"
[[ -n "$DEPLOY_DIR" && "$DEPLOY_DIR" == /* ]] || fail "deploy directory must be an absolute path"
[[ -f "$MANIFEST" ]] || fail "active release manifest is missing"
SHA="$(env_value "$MANIFEST" RELEASE_CANDIDATE_SHA)"
[[ "$SHA" =~ ^[0-9a-f]{40}$ ]] || fail "active release manifest has no valid candidate SHA"

snapshot_deployment_files "$DEPLOY_DIR" "$SHA"
