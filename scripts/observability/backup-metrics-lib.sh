#!/usr/bin/env bash
# Shared atomic Prometheus textfile metric writer for WS5 backup instrumentation.
# Writes only safe identifiers/timestamps; never prints or stores secrets,
# backup contents, or environment values.
set -euo pipefail

backup_metrics_dir() {
  printf '%s\n' "${OBSERVABILITY_TEXTFILE_DIR:-/var/lib/alulum/observability/textfile}"
}

backup_metric_escape_label() {
  local value="$1"
  value="${value//\\/\\\\}"
  value="${value//\"/\\\"}"
  value="${value//$'\n'/ }"
  printf '%s' "$value"
}

backup_metric_sanitize_label() {
  local value="$1"
  value="${value//[^A-Za-z0-9_.:-]/_}"
  [ -n "$value" ] || value="unknown"
  printf '%s' "${value:0:96}"
}

backup_metric_existing() {
  local file="$1" metric="$2"
  [ -f "$file" ] || { printf ''; return 0; }
  awk -v metric="$metric" '$1 == metric { print $2; exit }' "$file" 2>/dev/null || true
}

write_backup_metrics() {
  local state="$1" ts="$2" operation="${3:-}" run_id="${4:-}" step="${5:-}" exit_code="${6:-}" failed="${7:-}"
  case "$state" in
    failure) [ "$failed" = "1" ] || { echo "backup metrics: failure requires failed=1" >&2; return 2; } ;;
    success) [ "$failed" = "0" ] || { echo "backup metrics: success requires failed=0" >&2; return 2; } ;;
    *) echo "backup metrics: unknown state: $state" >&2; return 2 ;;
  esac
  [[ "$ts" =~ ^[0-9]+$ ]] || { echo "backup metrics: invalid timestamp" >&2; return 2; }

  local dir file lock tmp
  dir="$(backup_metrics_dir)"
  [[ "$dir" == /* ]] || { echo "backup metrics: OBSERVABILITY_TEXTFILE_DIR must be absolute" >&2; return 2; }
  file="$dir/alulum_backup.prom"
  if [ -d "$dir" ]; then
    :
  else
    install -d -m 755 "$dir" 2>/dev/null || { echo "backup metrics: cannot create textfile directory" >&2; return 1; }
  fi
  # node-exporter runs as uid/gid 65534 and must traverse the textfile mount;
  # metrics contain only safe aggregate labels/timestamps (never secrets).
  chmod 755 "$dir" 2>/dev/null || { echo "backup metrics: cannot make textfile directory readable" >&2; return 1; }
  [ -w "$dir" ] || { echo "backup metrics: textfile directory is not writable" >&2; return 1; }
  lock="$dir/.backup-metrics.lock"
  exec 9>"$lock"
  if command -v flock >/dev/null 2>&1; then
    flock -x 9
  fi

  local last_success last_failure=""
  last_success="$(backup_metric_existing "$file" alulum_backup_last_success_timestamp_seconds)"
  [[ "$last_success" =~ ^[0-9]+$ ]] || last_success=""
  last_failure="$(backup_metric_existing "$file" alulum_backup_last_failure_timestamp_seconds)"
  [[ "$last_failure" =~ ^[0-9]+$ ]] || last_failure=""

  tmp="$(mktemp "$dir/.alulum_backup.prom.XXXXXX")" || { echo "backup metrics: cannot create temporary file" >&2; return 1; }
  trap 'rm -f -- "$tmp"' RETURN
  chmod 600 "$tmp"
  {
    echo '# HELP alulum_backup_failed Last backup result; 1 means failure, 0 means success.'
    echo '# TYPE alulum_backup_failed gauge'
    echo "alulum_backup_failed $failed"
    if [ "$state" = "success" ]; then
      echo '# HELP alulum_backup_last_success_timestamp_seconds Unix time of the last successful backup.'
      echo '# TYPE alulum_backup_last_success_timestamp_seconds gauge'
      echo "alulum_backup_last_success_timestamp_seconds $ts"
    elif [ -n "$last_success" ]; then
      echo '# HELP alulum_backup_last_success_timestamp_seconds Unix time of the last successful backup.'
      echo '# TYPE alulum_backup_last_success_timestamp_seconds gauge'
      echo "alulum_backup_last_success_timestamp_seconds $last_success"
    fi
    if [ "$state" = "failure" ]; then
      local op_safe run_safe step_safe
      op_safe="$(backup_metric_sanitize_label "$operation")"
      run_safe="$(backup_metric_sanitize_label "$run_id")"
      step_safe="$(backup_metric_sanitize_label "$step")"
      echo '# HELP alulum_backup_last_failure_timestamp_seconds Unix time of the last failed backup.'
      echo '# TYPE alulum_backup_last_failure_timestamp_seconds gauge'
      echo "alulum_backup_last_failure_timestamp_seconds $ts"
      echo '# HELP alulum_backup_last_failure_info Safe identifiers for the last failed backup.'
      echo '# TYPE alulum_backup_last_failure_info gauge'
      echo "alulum_backup_last_failure_info{operation=\"$(backup_metric_escape_label "$op_safe")\",run_id=\"$(backup_metric_escape_label "$run_safe")\",step=\"$(backup_metric_escape_label "$step_safe")\",exit_code=\"$exit_code\"} 1"
    elif [ -n "$last_failure" ]; then
      echo '# HELP alulum_backup_last_failure_timestamp_seconds Unix time of the last failed backup.'
      echo '# TYPE alulum_backup_last_failure_timestamp_seconds gauge'
      echo "alulum_backup_last_failure_timestamp_seconds $last_failure"
    fi
  } > "$tmp"
  chmod 644 "$tmp"
  mv -f "$tmp" "$file"
  trap - RETURN
  chmod 644 "$file"
}
