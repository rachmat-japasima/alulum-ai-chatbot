#!/usr/bin/env bash
# Scan production Compose logs for secret values from the root-only runtime env
# file and for raw session_id/secret-shaped patterns. Never prints matching
# lines, secret values, or env values; only safe counts and pass/fail status.
# Usage:
#   scan-logs.sh --env-file <root-only-env> --logs-file <captured-logs>
#   PRODUCTION_DEPLOY_DIR=/owner/dir PRODUCTION_ENV_FILE=/owner/dir/prod.env \
#     bash scripts/observability/scan-logs.sh
set -euo pipefail
umask 077

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
ENV_FILE=""
LOGS_FILE=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --env-file) [ "$#" -ge 2 ] || { echo "scan-logs: --env-file requires a path" >&2; exit 2; }; ENV_FILE="$2"; shift 2 ;;
    --logs-file) [ "$#" -ge 2 ] || { echo "scan-logs: --logs-file requires a path" >&2; exit 2; }; LOGS_FILE="$2"; shift 2 ;;
    --deploy-dir) [ "$#" -ge 2 ] || { echo "scan-logs: --deploy-dir requires a path" >&2; exit 2; }; DEPLOY_DIR="$2"; shift 2 ;;
    *) echo "scan-logs: unknown argument" >&2; exit 2 ;;
  esac
done

WORK="$(mktemp -d)"
chmod 700 "$WORK"
cleanup() { rm -rf -- "$WORK"; }
trap cleanup EXIT

if [ -z "$LOGS_FILE" ]; then
  [ -n "${DEPLOY_DIR:-}" ] || DEPLOY_DIR="${PRODUCTION_DEPLOY_DIR:-}"
  [ -n "$ENV_FILE" ] || ENV_FILE="${PRODUCTION_ENV_FILE:-}"
  [ -n "$DEPLOY_DIR" ] || { echo "scan-logs: set PRODUCTION_DEPLOY_DIR or pass --deploy-dir" >&2; exit 2; }
  [ -n "$ENV_FILE" ] || { echo "scan-logs: set PRODUCTION_ENV_FILE or pass --env-file" >&2; exit 2; }
  [[ "$DEPLOY_DIR" == /* && "$ENV_FILE" == /* ]] || { echo "scan-logs: production paths must be absolute" >&2; exit 2; }
  [[ "$DEPLOY_DIR" != *[[:space:]]* && "$ENV_FILE" != *[[:space:]]* ]] || { echo "scan-logs: paths must not contain whitespace" >&2; exit 2; }
  # shellcheck source=../deploy/production-common.sh
  source "$ROOT/scripts/deploy/production-common.sh"
  [ -f "$ENV_FILE" ] || fail "production env file is not readable"
  [ -f "$DEPLOY_DIR/docker-compose.yml" ] || fail "production compose file is missing"
  MERGED="$WORK/merged.env"
  CURRENT="$DEPLOY_DIR/releases/current.env"
  if [ -f "$CURRENT" ]; then
    render_merged_env "$ENV_FILE" "$CURRENT" "$MERGED"
  else
    cp "$ENV_FILE" "$MERGED"
    chmod 600 "$MERGED"
  fi
  if ! compose_in_dir "$DEPLOY_DIR" "$MERGED" logs --no-color --timestamps > "$WORK/logs.txt" 2>"$WORK/compose.err"; then
    rm -f "$WORK/compose.err"
    echo "FAIL: could not read production compose logs" >&2
    exit 1
  fi
  rm -f "$WORK/compose.err"
  LOGS_FILE="$WORK/logs.txt"
  ENV_FILE="$MERGED"
fi

[ -r "$ENV_FILE" ] || { echo "FAIL: env file is not readable" >&2; exit 1; }
[ -r "$LOGS_FILE" ] || { echo "FAIL: logs input is not readable" >&2; exit 1; }

# Logs are scanned in awk without emitting any matched line/value. Secrets are
# loaded from the env file by the reader itself, not passed in argv.
awk -v envfile="$ENV_FILE" '
  BEGIN {
    secret_count = 0
    hit_count = 0
    raw_secret_count = 0
    # Keys whose values are secret-bearing runtime configuration. Exclude
    # non-secret thresholds/URLs and blank/placeholder values.
    secret_re = "(SECRET|SECRETS|PASSWORD|PASS|TOKEN|API_KEY|PRIVATE_KEY|CREDENTIAL|DATABASE_URL|REDIS_URL|WAHA_API_KEY|WEBHOOK_SECRET|WEBHOOK_URL)"
    while ((getline line < envfile) > 0) {
      sub(/\r$/, "", line)
      if (line ~ /^[[:space:]]*#/ || line !~ /^[A-Za-z_][A-Za-z0-9_]*=/) continue
      key = line
      sub(/=.*/, "", key)
      val = substr(line, length(key) + 2)
      # Values are unquoted in the production runtime contract. Strip one pair
      # of surrounding quotes defensively without displaying them.
      if ((val ~ /^".*"$/) || (val ~ /^'\''.*'\''$/)) val = substr(val, 2, length(val) - 2)
      if (val == "") continue
      if (val ~ /^__OWNER_/) continue
      if (length(val) < 4) continue
      if (key ~ secret_re) {
        secret_count++
        secrets[secret_count] = val
        # DATABASE_URL/REDIS_URL may appear in logs only as the password
        # portion rather than the whole URL; include it as a secret value too.
        if ((key == "DATABASE_URL" || key == "REDIS_URL") && val ~ /\/\/[^:@\/]+:[^@]+@/) {
          tmp = val
          sub(/^[^\/]*\/\//, "", tmp)
          split(tmp, urlparts, "@")
          if (length(urlparts) > 1) {
            cred = urlparts[1]
            sub(/^[^:]*:/, "", cred)
            if (length(cred) >= 4) {
              secret_count++
              secrets[secret_count] = cred
            }
          }
        }
      }
    }
    close(envfile)
  }
  {
    line = $0
    for (i = 1; i <= secret_count; i++) {
      if (secrets[i] != "" && index(line, secrets[i]) > 0) {
        hit_count++
        secret_hits[i] = 1
      }
    }
    # Raw session/auth secret-shaped patterns, independent of env values.
    if (line ~ /(^|[^A-Za-z0-9_])(session_id|sessionId|session-id)[[:space:]"'\'']*[:=][[:space:]"'\'']*[A-Za-z0-9._~+\/-]{12,}/) {
      raw_secret_count++
    } else if (line ~ /(^|[^A-Za-z0-9_])(Bearer|Basic)[[:space:]]+[A-Za-z0-9._~+\/-]{16,}/) {
      raw_secret_count++
    } else if (line ~ /(^|[^A-Za-z0-9_])(password|passwd|api[_-]?key|secret|token)[[:space:]"'\'']*[:=][[:space:]"'\'']*[A-Za-z0-9._~+\/-]{12,}/) {
      raw_secret_count++
    }
  }
  END {
    total_hits = hit_count + raw_secret_count
    if (total_hits > 0) {
      printf "FAIL: log scan found hits (env_secret_matches=%d raw_pattern_matches=%d secrets_loaded=%d)\n", hit_count, raw_secret_count, secret_count
      exit 1
    }
    printf "PASS: log scan found no secret/session_id matches (lines_scanned=%d secrets_loaded=%d)\n", NR, secret_count
  }
' "$LOGS_FILE" || exit 1
