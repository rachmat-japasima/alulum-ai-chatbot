#!/bin/sh
# Render a placeholder-bearing config template inside the container tmpfs/root,
# then exec the target process. Values are read from the container environment
# and are never printed, written to the repository, or passed on a command line.
set -eu
# Keep rendered files and temporary writes private before any output is made.
umask 077

[ "$#" -ge 4 ] || {
  echo "usage: render-template.sh <template> <output> <placeholder> <env-key> [<placeholder> <env-key> ...] -- <command> [args...]" >&2
  exit 2
}
template=$1
output=$2
shift 2
[ -r "$template" ] || { echo "template is not readable: $template" >&2; exit 1; }
case "$output" in
  /tmp/*) ;;
  *) echo "rendered output must be under /tmp" >&2; exit 2 ;;
esac

cp "$template" "$output"
chmod 600 "$output"

while [ "$#" -gt 0 ] && [ "$1" != "--" ]; do
  [ "$#" -ge 2 ] || { echo "placeholder/env pair is incomplete" >&2; exit 2; }
  placeholder=$1
  key=$2
  shift 2
  case "$placeholder" in
    __[A-Z0-9_]*__) ;;
    *) echo "invalid placeholder" >&2; exit 2 ;;
  esac
  case "$key" in
    ''|*[!A-Z0-9_]*) echo "invalid environment key" >&2; exit 2 ;;
  esac
  # Indirect expansion of a validated shell variable name; the value stays out
  # of argv/process titles and is only exposed to awk through ENVIRON.
  eval "value=\${$key-}"
  [ -n "$value" ] || { echo "required environment value is missing: $key" >&2; exit 1; }
  case "$value" in
    __OWNER_*|__ALERT_*|__PRODUCTION_*|__SMTP_*)
      echo "placeholder value is not configured: $key" >&2
      exit 1
      ;;
  esac
  if printf '%s' "$value" | grep -q '[[:cntrl:][:space:]]'; then
    echo "environment value must be single-line without control characters: $key" >&2
    exit 1
  fi
  case "$key" in
    ALERT_ONCALL_NAME)
      case "$value" in
        *[!A-Za-z0-9._-]*) echo "ALERT_ONCALL_NAME must be a simple slug" >&2; exit 1 ;;
      esac
      ;;
    ALERT_SMTP_HOST)
      case "$value" in
        *[!A-Za-z0-9._-]*|.*|*..*|*.) echo "ALERT_SMTP_HOST must be a hostname or IPv4 address" >&2; exit 1 ;;
      esac
      ;;
    ALERT_SMTP_PORT)
      case "$value" in
        ''|*[!0-9]*) echo "ALERT_SMTP_PORT must be a numeric TCP port" >&2; exit 1 ;;
      esac
      [ "$value" -ge 1 ] && [ "$value" -le 65535 ] \
        || { echo "ALERT_SMTP_PORT must be between 1 and 65535" >&2; exit 1; }
      ;;
    ALERT_SMTP_FROM|ALERT_SMTP_TO)
      printf '%s' "$value" | grep -Eq '^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$' \
        || { echo "$key must be a bare email address (name@domain)" >&2; exit 1; }
      ;;
    ALERT_SMTP_USERNAME|ALERT_SMTP_PASSWORD|AGENT_RUNTIME_SERVICE_TOKEN|AGENT_GO_INTERNAL_TOKEN)
      case "$value" in
        *'"'*|*'\'*|*'$'*)
          echo "$key must not contain double quotes, backslashes, or dollar signs" >&2
          exit 1
          ;;
      esac
      ;;
    ALERT_SMTP_REQUIRE_TLS)
      [ "$value" = "true" ] || { echo "ALERT_SMTP_REQUIRE_TLS must be true" >&2; exit 1; }
      ;;
    PRODUCTION_HOSTNAME)
      case "$value" in
        *[!A-Za-z0-9._-]*) echo "PRODUCTION_HOSTNAME must be a simple hostname" >&2; exit 1 ;;
      esac
      ;;
  esac
  PH="$placeholder" KEY="$key" awk '
    BEGIN {
      ph = ENVIRON["PH"]
      key = ENVIRON["KEY"]
      val = ENVIRON[key]
      if (ph == "" || val == "") exit 2
    }
    {
      line = $0
      while ((i = index(line, ph)) > 0) {
        line = substr(line, 1, i - 1) val substr(line, i + length(ph))
      }
      print line
    }
  ' "$output" > "$output.tmp"
  mv "$output.tmp" "$output"
  chmod 600 "$output"
done

[ "${1:-}" = "--" ] || { echo "missing -- before target command" >&2; exit 2; }
shift
[ "$#" -gt 0 ] || { echo "missing target command" >&2; exit 2; }
exec "$@"
