#!/usr/bin/env bash
# WS2 BACKUP_FAILURE_HOOK contract implementation:
#   backup-failure-hook.sh <operation> <run_id> <step> <exit_code>
# Atomically records fail-closed backup failure metrics for node-exporter's
# textfile collector. Never receives or prints backup data or secret values.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=backup-metrics-lib.sh
source "$SCRIPT_DIR/backup-metrics-lib.sh"

if [ "$#" -ne 4 ]; then
  echo "usage: backup-failure-hook.sh <operation> <run_id> <step> <exit_code>" >&2
  exit 2
fi
operation="$1"
run_id="$2"
step="$3"
exit_code="$4"
[[ "$exit_code" =~ ^[0-9]{1,3}$ ]] || { echo "backup failure hook: exit_code must be a small non-negative integer" >&2; exit 2; }
case "$operation" in
  backup|restore|restore_drill) ;;
  *) echo "backup failure hook: unsupported operation" >&2; exit 2 ;;
esac
# The identifiers are expected to be safe short tokens; reject whitespace and
# control characters so they cannot become multi-line Prometheus text.
for value in "$run_id" "$step"; do
  [ -n "$value" ] || { echo "backup failure hook: run_id/step must not be empty" >&2; exit 2; }
  if printf '%s' "$value" | grep -Eq '[[:cntrl:][:space:]]'; then
    echo "backup failure hook: run_id/step must not contain whitespace/control characters" >&2
    exit 2
  fi
done

now="$(date -u +%s)"
write_backup_metrics failure "$now" "$operation" "$run_id" "$step" "$exit_code" 1
printf 'backup_failure_metric=1 operation=%s step=%s exit_code=%s\n' \
  "$(backup_metric_sanitize_label "$operation")" \
  "$(backup_metric_sanitize_label "$step")" "$exit_code"
