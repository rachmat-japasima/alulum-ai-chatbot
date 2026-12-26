#!/usr/bin/env bash
# Scheduled-backup wrapper for WS2 scripts/backup/backup.sh. It preserves the
# backup script's exit status and records safe Prometheus textfile metrics:
#   success: alulum_backup_failed=0 + alulum_backup_last_success_timestamp_seconds
#   failure: alulum_backup_failed=1 + safe failure info via the hook contract
# Configure BACKUP_FAILURE_HOOK=/path/to/scripts/observability/backup-failure-hook.sh
# in the root-only backup env so WS2 backup.sh invokes the same hook directly.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=backup-metrics-lib.sh
source "$SCRIPT_DIR/backup-metrics-lib.sh"

BACKUP_SCRIPT="${BACKUP_SCRIPT:-$ROOT/scripts/backup/backup.sh}"
BACKUP_FAILURE_HOOK="${BACKUP_FAILURE_HOOK:-$ROOT/scripts/observability/backup-failure-hook.sh}"
RUN_ID="${RUN_ID:-$(date -u +%Y%m%dT%H%M%SZ)-$$}"
START_TS="$(date -u +%s)"

if [ ! -f "$BACKUP_SCRIPT" ]; then
  rc=127
  "$BACKUP_FAILURE_HOOK" backup "$RUN_ID" backup_script_missing "$rc" || true
  echo "backup wrapper: backup script is missing: $BACKUP_SCRIPT" >&2
  exit "$rc"
fi

set +e
"$BACKUP_SCRIPT" "$@"
rc=$?
set -e

if [ "$rc" -eq 0 ]; then
  write_backup_metrics success "$(date -u +%s)" backup "$RUN_ID" complete 0 0
  echo "backup_wrapper_metrics=success run_id=$(backup_metric_sanitize_label "$RUN_ID")"
  exit 0
fi

# Idempotent with a hook invoked by WS2 backup.sh: if WS2's hook already wrote
# a current failure timestamp/step, preserve its more specific safe detail;
# otherwise guarantee a fail-closed metric (interrupted backup/unconfigured hook).
METRICS_FILE="$(backup_metrics_dir)/alulum_backup.prom"
existing_failed="$(backup_metric_existing "$METRICS_FILE" alulum_backup_failed)"
existing_failed_ts="$(backup_metric_existing "$METRICS_FILE" alulum_backup_last_failure_timestamp_seconds)"
if [ "$existing_failed" = "1" ] && [[ "$existing_failed_ts" =~ ^[0-9]+$ ]] && [ "$existing_failed_ts" -ge "$START_TS" ]; then
  echo "backup_wrapper_metrics=failure run_id=$(backup_metric_sanitize_label "$RUN_ID") exit_code=$rc hook_recorded=1" >&2
else
  "$BACKUP_FAILURE_HOOK" backup "$RUN_ID" backup_script_exit "$rc" || true
  echo "backup_wrapper_metrics=failure run_id=$(backup_metric_sanitize_label "$RUN_ID") exit_code=$rc hook_recorded=0" >&2
fi
exit "$rc"
