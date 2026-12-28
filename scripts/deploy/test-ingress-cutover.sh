#!/usr/bin/env bash
# Regression tests for the host nginx <-> Compose Caddy proxy ingress cutover.
# Uses fake docker/systemctl/ss/sudo binaries in a private temp directory: no
# host service, Docker daemon, or production access is touched.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=production-common.sh
source "$SCRIPT_DIR/production-common.sh"

TMP="$(mktemp -d)"
chmod 700 "$TMP"
trap 'rm -rf "$TMP"' EXIT
BIN="$TMP/bin"
FAKE_STATE="$TMP/state"
FAKE_LOG="$TMP/log"
OUT_FILE="$TMP/out"
export FAKE_STATE FAKE_LOG
mkdir -p "$BIN"
export PATH="$BIN:$PATH"

cat > "$BIN/sudo" <<'EOF'
#!/usr/bin/env bash
if [ "${1:-}" = "-n" ]; then shift; fi
exec "$@"
EOF

cat > "$BIN/systemctl" <<'EOF'
#!/usr/bin/env bash
. "$FAKE_STATE"
set_state() { sed -i "s/^$1=.*/$1=$2/" "$FAKE_STATE"; }
cmd="${1:-}"; shift || true
case "$cmd" in
  cat)
    printf 'systemctl %s %s\n' "$cmd" "$*" >> "$FAKE_LOG"
    [ "$UNIT_PRESENT" = "1" ] && exit 0
    exit 1
    ;;
  is-active)
    printf 'systemctl is-active %s\n' "$*" >> "$FAKE_LOG"
    if [ "$NGINX_ACTIVE" = "1" ]; then echo active; exit 0; else echo inactive; exit 3; fi
    ;;
  is-enabled)
    printf 'systemctl is-enabled %s\n' "$*" >> "$FAKE_LOG"
    if [ "$NGINX_ENABLED" = "1" ]; then echo enabled; exit 0; else echo disabled; exit 1; fi
    ;;
  stop)
    printf 'systemctl stop %s\n' "$*" >> "$FAKE_LOG"
    set_state NGINX_ACTIVE 0
    set_state PORTS_BUSY 0
    exit 0
    ;;
  disable)
    printf 'systemctl disable %s\n' "$*" >> "$FAKE_LOG"
    set_state NGINX_ENABLED 0
    exit 0
    ;;
  enable)
    printf 'systemctl enable %s\n' "$*" >> "$FAKE_LOG"
    set_state NGINX_ENABLED 1
    exit 0
    ;;
  start)
    if [ "$PORTS_BUSY" = "1" ]; then
      printf 'systemctl start %s refused (ports busy)\n' "$*" >> "$FAKE_LOG"
      exit 1
    fi
    printf 'systemctl start %s\n' "$*" >> "$FAKE_LOG"
    set_state NGINX_ACTIVE 1
    set_state PORTS_BUSY 1
    exit 0
    ;;
  *) exit 1 ;;
esac
EOF

cat > "$BIN/ss" <<'EOF'
#!/usr/bin/env bash
. "$FAKE_STATE"
printf 'State Recv-Q Send-Q Local Address:Port Peer Address:Port Process\n'
if [ "$PORTS_BUSY" = "1" ]; then
  printf 'LISTEN 0 511 0.0.0.0:80 0.0.0.0:*\n'
  printf 'LISTEN 0 511 0.0.0.0:443 0.0.0.0:*\n'
fi
EOF

cat > "$BIN/docker" <<'EOF'
#!/usr/bin/env bash
. "$FAKE_STATE"
set_state() { sed -i "s/^$1=.*/$1=$2/" "$FAKE_STATE"; }
[ "${1:-}" = "compose" ] || { echo "fake docker: only compose is supported" >&2; exit 1; }
shift
sub=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -f|--env-file|-p|--profile) shift 2 ;;
    -*) shift ;;
    *) sub="$1"; shift; break ;;
  esac
done
case "$sub" in
  config)
    for arg in "$@"; do
      if [ "$arg" = "--services" ]; then
        printf '%s\n' agent-runtime alertmanager api auth-migrate blackbox-exporter \
          email-relay knowledge-embedding-worker knowledge-worker migrate node-exporter \
          postgres prometheus proxy redis waha web whatsapp-worker
        exit 0
      fi
    done
    exit 0
    ;;
  pull) exit 0 ;;
  up)
    services=()
    while [ "$#" -gt 0 ]; do
      case "$1" in
        -d|--wait) shift ;;
        --wait-timeout) shift 2 ;;
        *) services+=("$1"); shift ;;
      esac
    done
    printf 'docker compose up %s\n' "${services[*]}" >> "$FAKE_LOG"
    has_proxy=0
    for s in "${services[@]}"; do
      [ "$s" = "proxy" ] && has_proxy=1
    done
    if [ "$has_proxy" = "1" ]; then
      [ "${#services[@]}" = "1" ] || { echo "proxy batch must only start proxy" >&2; exit 97; }
      [ "$UP2_BIND" = "1" ] && set_state PORTS_BUSY 1
      exit "$UP2_EXIT"
    fi
    for s in "${services[@]}"; do
      case "$s" in
        agent-runtime|alertmanager|api|auth-migrate|blackbox-exporter|email-relay|\
        knowledge-embedding-worker|knowledge-worker|migrate|node-exporter|postgres|\
        prometheus|redis|waha|web|whatsapp-worker) ;;
        *) echo "unexpected service in non-proxy batch: $s" >&2; exit 96 ;;
      esac
    done
    exit "$UP1_EXIT"
    ;;
  *) exit 1 ;;
esac
EOF

chmod 700 "$BIN/sudo" "$BIN/systemctl" "$BIN/ss" "$BIN/docker"

set_state() {
  {
    echo "UNIT_PRESENT=$1"
    echo "NGINX_ACTIVE=$2"
    echo "NGINX_ENABLED=$3"
    echo "PORTS_BUSY=$4"
    echo "UP1_EXIT=$5"
    echo "UP2_EXIT=$6"
    echo "UP2_BIND=$7"
  } > "$FAKE_STATE"
  : > "$FAKE_LOG"
}

state_get() {
  sed -n "s/^$1=//p" "$FAKE_STATE"
}

expect_eq() {
  [ "$2" = "$3" ] || fail "$1: expected [$3], got [$2]"
}

expect_contains() {
  grep -Fq -- "$2" "$OUT_FILE" || fail "$1: output missing [$2]"
}

expect_log() {
  grep -Fq -- "$2" "$FAKE_LOG" || fail "$1: systemctl/docker log missing [$2]"
}

expect_no_log() {
  if grep -Fq -- "$2" "$FAKE_LOG"; then fail "$1: unexpected log [$2]"; fi
}

DEPLOY="$TMP/deploy"
mkdir -p "$DEPLOY"
printf 'name: dummy-production\n' > "$DEPLOY/docker-compose.yml"
printf '# dummy caddyfile\n' > "$DEPLOY/Caddyfile"
BASE_ENV="$TMP/base.env"
printf 'PRODUCTION_PROJECT=dummy-production\nKNOWLEDGE_STORAGE_DRIVER=fs\n' > "$BASE_ENV"
DUMMY_DIGEST="$(printf 'a%.0s' {1..64})"
MANIFEST="$TMP/release.env"
cat > "$MANIFEST" <<EOF
RELEASE_CANDIDATE_SHA=0123456789abcdef0123456789abcdef01234567
API_IMAGE=dummy.invalid/api@sha256:$DUMMY_DIGEST
WEB_IMAGE=dummy.invalid/web@sha256:$DUMMY_DIGEST
WEB_TOOLS_IMAGE=dummy.invalid/web-tools@sha256:$DUMMY_DIGEST
AGENT_RUNTIME_IMAGE=dummy.invalid/agent-runtime@sha256:$DUMMY_DIGEST
EMAIL_RELAY_IMAGE=dummy.invalid/email-relay@sha256:$DUMMY_DIGEST
EOF

run_apply() {
  local rc=0
  apply_release "$DEPLOY" "$BASE_ENV" "$MANIFEST" "$TMP/merged.env" >"$OUT_FILE" 2>&1 || rc=$?
  printf '%s' "$rc"
}

# 1. Phase-1 failure (for example an unhealthy API) happens before any ingress
#    change: host nginx keeps serving and was never stopped.
set_state 1 1 1 1 1 0 0
rc="$(run_apply)"
expect_eq "phase1-failure rc" "$rc" "1"
expect_contains "phase1-failure output" "compose_up=non_proxy_services_failed"
expect_log "phase1-failure docker" "docker compose up agent-runtime alertmanager api auth-migrate"
expect_no_log "phase1-failure stop" "systemctl stop nginx"
expect_no_log "phase1-failure start" "systemctl start nginx"
expect_eq "phase1-failure nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "phase1-failure nginx enabled" "$(state_get NGINX_ENABLED)" "1"
expect_eq "phase1-failure ports busy" "$(state_get PORTS_BUSY)" "1"
echo "PASS: ingress cutover phase-1 failure leaves host nginx serving"

# 2. Proxy failure after the cutover restores the recorded nginx state.
set_state 1 1 1 1 0 1 0
rc="$(run_apply)"
expect_eq "proxy-failure rc" "$rc" "1"
expect_contains "proxy-failure output" "compose_up=proxy_failed"
expect_contains "proxy-failure cutover" "ingress_cutover=host_nginx_stopped_disabled"
expect_contains "proxy-failure restore" "ingress_restore=host_nginx_restored"
expect_log "proxy-failure stop" "systemctl stop nginx"
expect_log "proxy-failure disable" "systemctl disable nginx"
expect_log "proxy-failure enable" "systemctl enable nginx"
expect_log "proxy-failure start" "systemctl start nginx"
expect_eq "proxy-failure nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "proxy-failure nginx enabled" "$(state_get NGINX_ENABLED)" "1"
echo "PASS: ingress cutover proxy failure restores host nginx"

# 3. Success: nginx stopped+disabled, Caddy owns 80/443, nginx stays down.
set_state 1 1 1 1 0 0 1
rc="$(run_apply)"
expect_eq "success rc" "$rc" "0"
expect_contains "success cutover" "ingress_cutover=host_nginx_stopped_disabled"
expect_contains "success ingress" "ingress_after=compose_proxy"
expect_log "success stop" "systemctl stop nginx"
expect_log "success disable" "systemctl disable nginx"
expect_no_log "success enable" "systemctl enable nginx"
expect_no_log "success start" "systemctl start nginx"
expect_eq "success nginx active" "$(state_get NGINX_ACTIVE)" "0"
expect_eq "success nginx enabled" "$(state_get NGINX_ENABLED)" "0"
expect_eq "success ports busy" "$(state_get PORTS_BUSY)" "1"
echo "PASS: ingress cutover success leaves Caddy owning 80/443 with nginx stopped+disabled"

# 4. Proxy reported ready without binding 80/443: restore nginx and fail closed.
set_state 1 1 1 1 0 0 0
rc="$(run_apply)"
expect_eq "unbound-ports rc" "$rc" "1"
expect_contains "unbound-ports output" "ingress_commit_failed=ports_not_bound"
expect_contains "unbound-ports restore" "ingress_restore=host_nginx_restored"
expect_eq "unbound-ports nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "unbound-ports nginx enabled" "$(state_get NGINX_ENABLED)" "1"
echo "PASS: ingress cutover rejects proxy that did not bind 80/443 and restores nginx"

# 5. Ports stay owned by a partially started Caddy after a failed proxy batch:
#    host nginx is never started on top of an existing listener.
set_state 1 1 1 1 0 1 1
rc="$(run_apply)"
expect_eq "caddy-owned-failure rc" "$rc" "1"
expect_contains "caddy-owned-failure skip" "ingress_restore=skipped reason=ports_still_bound ports=80 443"
expect_no_log "caddy-owned-failure start" "systemctl start nginx"
expect_no_log "caddy-owned-failure enable" "systemctl enable nginx"
expect_eq "caddy-owned-failure nginx active" "$(state_get NGINX_ACTIVE)" "0"
echo "PASS: ingress cutover never starts host nginx while 80/443 remain bound"

# 6. Later release/rollback with nginx already stopped and Caddy serving:
#    no systemctl mutation, deploy still succeeds.
set_state 1 0 0 1 0 0 1
rc="$(run_apply)"
expect_eq "already-cutover rc" "$rc" "0"
expect_contains "already-cutover output" "ingress_cutover=host_nginx_not_active"
expect_contains "already-cutover after" "ingress_after=unchanged"
expect_no_log "already-cutover stop" "systemctl stop nginx"
expect_no_log "already-cutover start" "systemctl start nginx"
expect_no_log "already-cutover enable" "systemctl enable nginx"
expect_no_log "already-cutover disable" "systemctl disable nginx"
echo "PASS: ingress cutover leaves an already-cut-over host untouched"

# 7. Abrupt exit while nginx is stopped (EXIT trap pattern used by
#    deploy-production.sh and rollback-production.sh) restores nginx.
set_state 1 1 1 1 0 0 1
rc="$(bash -c '
  set -euo pipefail
  source "$1"
  cleanup() {
    local r=$?
    trap - EXIT
    ingress_cutover_restore >/dev/null 2>&1 || true
    exit "$r"
  }
  trap cleanup EXIT
  ingress_cutover_prepare >/dev/null
  exit 9
' _ "$SCRIPT_DIR/production-common.sh" >"$OUT_FILE" 2>&1 || printf '%s' "$?")"
expect_eq "exit-trap rc" "$rc" "9"
expect_eq "exit-trap nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "exit-trap nginx enabled" "$(state_get NGINX_ENABLED)" "1"
echo "PASS: ingress cutover EXIT trap restores host nginx after an abrupt exit"

echo "PASS: ingress cutover tests (7 cases) passed"
