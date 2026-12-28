#!/usr/bin/env bash
# Regression tests for the host nginx <-> Compose Caddy proxy ingress cutover
# and the legacy host WAHA preservation path (non-persistent edge attachment).
# Uses fake docker/systemctl/ss/sudo binaries in a private temp directory: no
# host service, Docker daemon, production host, or legacy WAHA container is
# touched.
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
cmd="${1:-}"; shift || true
case "$cmd" in
  inspect)
    container="${1:-}"
    [ "$CONTAINER_EXISTS" = "1" ] && [ "$container" = "waha" ] || exit 1
    if [ "$LEGACY_ATTACHED" = "1" ]; then
      aliases='"waha"'
      [ "$LEGACY_ALIAS" = "1" ] && aliases='"waha","legacy-waha"'
      networks_json="{\"dummy-production-edge\":{\"IPAddress\":\"$LEGACY_IP\",\"Aliases\":[$aliases]}}"
    else
      networks_json='{"waha_default":{"IPAddress":"172.18.0.2","Aliases":["waha"]}}'
    fi
    printf '[{"Id":"waha-cid-0001","Name":"/waha","State":{"Status":"%s","Health":{"Status":"%s"}},"Config":{"Labels":{"com.docker.compose.project":"%s"}},"HostConfig":{"PortBindings":{"3000/tcp":[{"HostIp":"%s","HostPort":"%s"}]}},"NetworkSettings":{"Networks":%s}}]\n' \
      "$LEGACY_STATUS" "$LEGACY_HEALTH" "$LEGACY_PROJECT" "$LEGACY_BIND_IP" "$LEGACY_BIND_PORT" "$networks_json"
    ;;
  network)
    sub="${1:-}"; shift || true
    case "$sub" in
      inspect)
        net="${1:-}"
        shift || true
        fmt=""
        while [ "$#" -gt 0 ]; do
          case "$1" in
            --format|-f) fmt="${2:-}"; shift 2 ;;
            *) shift ;;
          esac
        done
        if [ "$NET_EXISTS" = "1" ] && [ "$net" = "dummy-production-edge" ]; then
          if [ -n "$fmt" ]; then
            echo "$net"
            exit 0
          fi
          containers=""
          if [ "$LEGACY_ATTACHED" = "1" ]; then
            containers="\"waha-cid-0001\":{\"Name\":\"waha\",\"IPv4Address\":\"$LEGACY_IP/24\"}"
          fi
          if [ -n "${OCCUPIED_IP:-}" ]; then
            [ -n "$containers" ] && containers="$containers,"
            containers="$containers\"other-cid-0002\":{\"Name\":\"other\",\"IPv4Address\":\"$OCCUPIED_IP/24\"}"
          fi
          printf '[{"Name":"%s","IPAM":{"Config":[{"Subnet":"%s","Gateway":"%s"}]},"Containers":{%s}}]\n' \
            "$net" "${EDGE_SUBNET-172.30.0.0/24}" "${EDGE_GATEWAY-172.30.0.1}" "$containers"
          exit 0
        fi
        exit 1
        ;;
      connect)
        alias=""; ip=""
        while [ "$#" -gt 0 ]; do
          case "$1" in
            --alias) alias="${2:-}"; shift 2 ;;
            --ip) ip="${2:-}"; shift 2 ;;
            *) break ;;
          esac
        done
        net="${1:-}"; container="${2:-}"
        printf 'docker network connect alias=%s net=%s container=%s ip=%s\n' "$alias" "$net" "$container" "$ip" >> "$FAKE_LOG"
        [ "$CONNECT_EXIT" = "0" ] || exit "$CONNECT_EXIT"
        [ "$alias" = "legacy-waha" ] && [ "$net" = "dummy-production-edge" ] && [ "$container" = "waha" ] \
          || { echo "fake docker: unexpected network connect" >&2; exit 94; }
        [ "$ip" = "172.30.0.10" ] \
          || { echo "fake docker: network connect must pin explicit legacy edge IP" >&2; exit 95; }
        [ "$NET_EXISTS" = "1" ] || { echo "fake docker: network missing" >&2; exit 1; }
        [ "${OCCUPIED_IP:-}" != "$ip" ] || { echo "fake docker: address already in use" >&2; exit 1; }
        set_state LEGACY_ATTACHED 1
        set_state LEGACY_ALIAS 1
        set_state LEGACY_IP "${CONNECT_IP_OVERRIDE:-$ip}"
        exit 0
        ;;
      disconnect)
        net="${1:-}"; container="${2:-}"
        printf 'docker network disconnect net=%s container=%s\n' "$net" "$container" >> "$FAKE_LOG"
        [ "$net" = "dummy-production-edge" ] && [ "$container" = "waha" ] \
          || { echo "fake docker: unexpected network disconnect" >&2; exit 94; }
        [ "$DISCONNECT_EXIT" = "0" ] || exit "$DISCONNECT_EXIT"
        set_state LEGACY_ATTACHED 0
        set_state LEGACY_ALIAS 0
        exit 0
        ;;
      *) exit 1 ;;
    esac
    ;;
  compose)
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
      exec)
        [ "${1:-}" = "-T" ] && shift
        [ "${1:-}" = "web" ] || { echo "fake docker: probe must run from web" >&2; exit 93; }
        shift
        [ "${1:-}" = "node" ] || { echo "fake docker: probe must use node" >&2; exit 92; }
        shift
        [ "${1:-}" = "-e" ] || { echo "fake docker: probe must use node -e" >&2; exit 92; }
        shift
        script="${1:-}"; shift
        [ -n "$script" ] || { echo "fake docker: empty probe script" >&2; exit 92; }
        ip="${1:-}"; alias="${2:-}"; port="${3:-}"
        [ "$alias" = "legacy-waha" ] && [ "$port" = "3000" ] && [ "$ip" = "$LEGACY_IP" ] \
          || { echo "fake docker: unexpected probe target" >&2; exit 91; }
        printf 'docker compose exec web node probe alias=%s port=%s\n' "$alias" "$port" >> "$FAKE_LOG"
        [ "$LEGACY_ATTACHED" = "1" ] || exit 90
        exit "$PROBE_EXIT"
        ;;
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
    ;;
  *) echo "fake docker: unsupported command: $cmd" >&2; exit 1 ;;
esac
EOF

chmod 700 "$BIN/sudo" "$BIN/systemctl" "$BIN/ss" "$BIN/docker"

reset_state() {
  {
    echo "UNIT_PRESENT=$1"
    echo "NGINX_ACTIVE=$2"
    echo "NGINX_ENABLED=$3"
    echo "PORTS_BUSY=$4"
    echo "UP1_EXIT=$5"
    echo "UP2_EXIT=$6"
    echo "UP2_BIND=$7"
    echo "NET_EXISTS=1"
    echo "CONTAINER_EXISTS=1"
    echo "LEGACY_STATUS=running"
    echo "LEGACY_HEALTH=healthy"
    echo "LEGACY_PROJECT=waha"
    echo "LEGACY_BIND_IP=127.0.0.1"
    echo "LEGACY_BIND_PORT=3000"
    echo "LEGACY_ATTACHED=0"
    echo "LEGACY_ALIAS=0"
    echo "LEGACY_IP=172.30.0.10"
    echo "EDGE_SUBNET=172.30.0.0/24"
    echo "EDGE_GATEWAY=172.30.0.1"
    echo "OCCUPIED_IP="
    echo "CONNECT_EXIT=0"
    echo "CONNECT_IP_OVERRIDE="
    echo "DISCONNECT_EXIT=0"
    echo "PROBE_EXIT=0"
  } > "$FAKE_STATE"
  : > "$FAKE_LOG"
}

state_get() {
  sed -n "s/^$1=//p" "$FAKE_STATE"
}

set_var() {
  sed -i "s|^$1=.*|$1=$2|" "$FAKE_STATE"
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
cat > "$BASE_ENV" <<'EOF'
PRODUCTION_PROJECT=dummy-production
PRODUCTION_HOSTNAME=app.dummy.invalid
WAHA_LEGACY_HOSTNAME=waha.dummy.invalid
LEGACY_WAHA_CONTAINER=waha
KNOWLEDGE_STORAGE_DRIVER=fs
EOF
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
#    change: host nginx keeps serving, nothing is attached or stopped.
reset_state 1 1 1 1 1 0 0
rc="$(run_apply)"
expect_eq "phase1-failure rc" "$rc" "1"
expect_contains "phase1-failure output" "compose_up=non_proxy_services_failed"
expect_log "phase1-failure docker" "docker compose up agent-runtime alertmanager api auth-migrate"
expect_no_log "phase1-failure legacy attach" "docker network connect"
expect_no_log "phase1-failure probe" "docker compose exec"
expect_no_log "phase1-failure stop" "systemctl stop nginx"
expect_no_log "phase1-failure start" "systemctl start nginx"
expect_eq "phase1-failure nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "phase1-failure nginx enabled" "$(state_get NGINX_ENABLED)" "1"
expect_eq "phase1-failure ports busy" "$(state_get PORTS_BUSY)" "1"
echo "PASS: ingress cutover phase-1 failure leaves host nginx serving"

# 2. Legacy WAHA upstream unreachable/unsafe at preflight: fail closed before
#    host nginx is stopped, and undo the non-persistent attachment.
reset_state 1 1 1 1 0 0 0
set_var PROBE_EXIT 1
rc="$(run_apply)"
expect_eq "legacy-unreachable rc" "$rc" "1"
expect_contains "legacy-unreachable attach" "legacy_waha_attach=attached"
expect_contains "legacy-unreachable probe" "legacy_waha_preflight=upstream_unreachable_or_unsafe"
expect_contains "legacy-unreachable abort" "legacy_waha_preflight=cutover_aborted"
expect_contains "legacy-unreachable detach" "legacy_waha_detach=disconnected"
expect_log "legacy-unreachable connect" "docker network connect alias=legacy-waha net=dummy-production-edge container=waha"
expect_log "legacy-unreachable probe log" "docker compose exec web node probe alias=legacy-waha port=3000"
expect_log "legacy-unreachable disconnect" "docker network disconnect net=dummy-production-edge container=waha"
expect_no_log "legacy-unreachable nginx stop" "systemctl stop nginx"
expect_no_log "legacy-unreachable nginx disable" "systemctl disable nginx"
expect_no_log "legacy-unreachable proxy" "docker compose up proxy"
expect_eq "legacy-unreachable nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "legacy-unreachable nginx enabled" "$(state_get NGINX_ENABLED)" "1"
expect_eq "legacy-unreachable attached" "$(state_get LEGACY_ATTACHED)" "0"
echo "PASS: legacy WAHA preflight failure fails closed and leaves host nginx active"

# 3. Legacy WAHA container stopped/unsafe identity also fails closed before the
#    cutover and never attaches.
reset_state 1 1 1 1 0 0 0
set_var LEGACY_STATUS exited
rc="$(run_apply)"
expect_eq "legacy-stopped rc" "$rc" "1"
expect_contains "legacy-stopped output" "legacy_waha_preflight=container_not_running"
expect_no_log "legacy-stopped connect" "docker network connect"
expect_no_log "legacy-stopped stop" "systemctl stop nginx"
expect_eq "legacy-stopped nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "legacy-stopped attached" "$(state_get LEGACY_ATTACHED)" "0"
echo "PASS: stopped legacy WAHA container fails closed before cutover"

# 4. Edge attach failure fails closed before the cutover and leaves nginx up.
reset_state 1 1 1 1 0 0 0
set_var CONNECT_EXIT 1
rc="$(run_apply)"
expect_eq "attach-failure rc" "$rc" "1"
expect_contains "attach-failure output" "legacy_waha_preflight=edge_attach_failed"
expect_no_log "attach-failure stop" "systemctl stop nginx"
expect_no_log "attach-failure probe" "docker compose exec"
expect_eq "attach-failure nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "attach-failure attached" "$(state_get LEGACY_ATTACHED)" "0"
echo "PASS: legacy WAHA edge attach failure fails closed before cutover"

# 5. Proxy failure after the cutover restores the recorded nginx state and
#    removes the legacy attachment so host state matches the restored ingress.
reset_state 1 1 1 1 0 1 0
rc="$(run_apply)"
expect_eq "proxy-failure rc" "$rc" "1"
expect_contains "proxy-failure output" "compose_up=proxy_failed"
expect_contains "proxy-failure preflight" "legacy_waha_preflight=ok"
expect_contains "proxy-failure cutover" "ingress_cutover=host_nginx_stopped_disabled"
expect_contains "proxy-failure restore" "ingress_restore=host_nginx_restored"
expect_contains "proxy-failure detach" "legacy_waha_detach=disconnected"
expect_log "proxy-failure connect" "docker network connect alias=legacy-waha"
expect_log "proxy-failure stop" "systemctl stop nginx"
expect_log "proxy-failure disable" "systemctl disable nginx"
expect_log "proxy-failure enable" "systemctl enable nginx"
expect_log "proxy-failure start" "systemctl start nginx"
expect_log "proxy-failure disconnect" "docker network disconnect net=dummy-production-edge container=waha"
expect_eq "proxy-failure nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "proxy-failure nginx enabled" "$(state_get NGINX_ENABLED)" "1"
 expect_eq "proxy-failure attached" "$(state_get LEGACY_ATTACHED)" "0"
 echo "PASS: ingress cutover proxy failure restores host nginx and detaches legacy WAHA"

# 5b. If the reverse edge detach fails during a proxy-failure restore, host
#     nginx is still restored and the detach failure is reported clearly (the
#     alias remains for manual cleanup; nothing is hidden).
reset_state 1 1 1 1 0 1 0
set_var DISCONNECT_EXIT 1
rc="$(run_apply)"
expect_eq "detach-failure rc" "$rc" "1"
expect_contains "detach-failure restore" "ingress_restore=host_nginx_restored"
expect_contains "detach-failure error" "legacy_waha_detach=disconnect_failed"
expect_eq "detach-failure nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "detach-failure nginx enabled" "$(state_get NGINX_ENABLED)" "1"
expect_eq "detach-failure attached" "$(state_get LEGACY_ATTACHED)" "1"
echo "PASS: legacy WAHA detach failure still restores host nginx and reports the failure"

# 6. Success: legacy attach verified first, nginx stopped+disabled, Caddy owns
#    80/443, nginx stays down, and the legacy attachment stays for Caddy.
reset_state 1 1 1 1 0 0 1
rc="$(run_apply)"
expect_eq "success rc" "$rc" "0"
expect_contains "success preflight" "legacy_waha_attach=attached"
expect_contains "success probe" "legacy_waha_preflight=ok"
expect_contains "success cutover" "ingress_cutover=host_nginx_stopped_disabled"
expect_contains "success ingress" "ingress_after=compose_proxy"
expect_log "success explicit legacy edge IP" "docker network connect alias=legacy-waha net=dummy-production-edge container=waha ip=172.30.0.10"
expect_log "success stop" "systemctl stop nginx"
expect_log "success disable" "systemctl disable nginx"
expect_no_log "success enable" "systemctl enable nginx"
expect_no_log "success start" "systemctl start nginx"
expect_no_log "success disconnect" "docker network disconnect"
expect_eq "success nginx active" "$(state_get NGINX_ACTIVE)" "0"
expect_eq "success nginx enabled" "$(state_get NGINX_ENABLED)" "0"
expect_eq "success ports busy" "$(state_get PORTS_BUSY)" "1"
expect_eq "success attached" "$(state_get LEGACY_ATTACHED)" "1"
expect_eq "success alias" "$(state_get LEGACY_ALIAS)" "1"
echo "PASS: ingress cutover success leaves Caddy owning 80/443 with legacy WAHA attached"

# 7. Proxy reported ready without binding 80/443: restore nginx, detach legacy,
#    and fail closed.
reset_state 1 1 1 1 0 0 0
rc="$(run_apply)"
expect_eq "unbound-ports rc" "$rc" "1"
expect_contains "unbound-ports output" "ingress_commit_failed=ports_not_bound"
expect_contains "unbound-ports restore" "ingress_restore=host_nginx_restored"
expect_log "unbound-ports disconnect" "docker network disconnect net=dummy-production-edge container=waha"
expect_eq "unbound-ports nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "unbound-ports nginx enabled" "$(state_get NGINX_ENABLED)" "1"
expect_eq "unbound-ports attached" "$(state_get LEGACY_ATTACHED)" "0"
echo "PASS: ingress cutover rejects proxy that did not bind 80/443 and restores nginx"

# 8. Ports stay owned by a partially started Caddy after a failed proxy batch:
#    host nginx is never started on top of an existing listener.
reset_state 1 1 1 1 0 1 1
rc="$(run_apply)"
expect_eq "caddy-owned-failure rc" "$rc" "1"
expect_contains "caddy-owned-failure skip" "ingress_restore=skipped reason=ports_still_bound ports=80 443"
expect_no_log "caddy-owned-failure start" "systemctl start nginx"
expect_no_log "caddy-owned-failure enable" "systemctl enable nginx"
expect_eq "caddy-owned-failure nginx active" "$(state_get NGINX_ACTIVE)" "0"
echo "PASS: ingress cutover never starts host nginx while 80/443 remain bound"

# 9. Later release/rollback with nginx already stopped and Caddy serving, and
#    the legacy alias already attached from the successful cutover: no systemctl
#    mutation, no re-attach/disconnect, deploy still succeeds.
reset_state 1 0 0 1 0 0 1
set_var LEGACY_ATTACHED 1
set_var LEGACY_ALIAS 1
rc="$(run_apply)"
expect_eq "already-cutover rc" "$rc" "0"
expect_contains "already-cutover attach" "legacy_waha_attach=already_attached"
expect_contains "already-cutover output" "ingress_cutover=host_nginx_not_active"
expect_contains "already-cutover after" "ingress_after=unchanged"
expect_no_log "already-cutover stop" "systemctl stop nginx"
expect_no_log "already-cutover start" "systemctl start nginx"
expect_no_log "already-cutover enable" "systemctl enable nginx"
expect_no_log "already-cutover disable" "systemctl disable nginx"
expect_no_log "already-cutover connect" "docker network connect"
expect_no_log "already-cutover disconnect" "docker network disconnect"
expect_eq "already-cutover attached" "$(state_get LEGACY_ATTACHED)" "1"
echo "PASS: ingress cutover leaves an already-cut-over host untouched"

# 10. No existing host nginx unit (fresh host): preflight/attach still runs,
#     proxy starts and binds 80/443, no systemctl mutation, attachment stays.
reset_state 0 0 0 0 0 0 1
rc="$(run_apply)"
expect_eq "no-nginx rc" "$rc" "0"
expect_contains "no-nginx output" "ingress_cutover=no_host_nginx"
expect_contains "no-nginx preflight" "legacy_waha_preflight=ok"
expect_contains "no-nginx after" "ingress_after=unchanged"
expect_log "no-nginx connect" "docker network connect alias=legacy-waha"
expect_no_log "no-nginx stop" "systemctl stop nginx"
expect_no_log "no-nginx start" "systemctl start nginx"
expect_no_log "no-nginx enable" "systemctl enable nginx"
expect_no_log "no-nginx disable" "systemctl disable nginx"
expect_eq "no-nginx ports busy" "$(state_get PORTS_BUSY)" "1"
expect_eq "no-nginx attached" "$(state_get LEGACY_ATTACHED)" "1"
echo "PASS: no host nginx unit starts Caddy with legacy WAHA attached and no systemctl change"

# 11. Abrupt exit while nginx is stopped (EXIT trap pattern used by
#     deploy-production.sh and rollback-production.sh) restores nginx and drops
#     the non-persistent legacy attachment.
reset_state 1 1 1 1 0 0 1
rc="$(bash -c '
  set -euo pipefail
  source "$1"
  cleanup() {
    local r=$?
    trap - EXIT
    ingress_cutover_restore >/dev/null 2>&1 || true
    if [ "${LEGACY_WAHA_ATTACHED:-0}" = "1" ] && [ "${LEGACY_WAHA_CUTOVER_ACTIVE:-0}" != "1" ]; then
      legacy_waha_detach >/dev/null 2>&1 || true
    fi
    exit "$r"
  }
  trap cleanup EXIT
  legacy_waha_preflight "$2" "$3" >/dev/null
  ingress_cutover_prepare >/dev/null
  exit 9
' _ "$SCRIPT_DIR/production-common.sh" "$DEPLOY" "$BASE_ENV" >"$OUT_FILE" 2>&1 || printf '%s' "$?")"
expect_eq "exit-trap rc" "$rc" "9"
expect_eq "exit-trap nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "exit-trap nginx enabled" "$(state_get NGINX_ENABLED)" "1"
expect_eq "exit-trap attached" "$(state_get LEGACY_ATTACHED)" "0"
expect_log "exit-trap disconnect" "docker network disconnect net=dummy-production-edge container=waha"
echo "PASS: ingress cutover EXIT trap restores host nginx after an abrupt exit and detaches legacy WAHA"

# 12. rollback-production.sh over an active Caddy ingress (legacy already
#     attached) restores the previous manifest, keeps Caddy ingress, keeps the
#     legacy alias, and never touches host nginx.
ROLLBACK_DEPLOY="$TMP/rollback-deploy"
mkdir -p "$ROLLBACK_DEPLOY/observability" "$ROLLBACK_DEPLOY/releases" \
  "$ROLLBACK_DEPLOY/scripts/observability"
printf 'name: dummy-production\n' > "$ROLLBACK_DEPLOY/docker-compose.yml"
printf 'name: dummy-production\nservices: {}\n' > "$ROLLBACK_DEPLOY/docker-compose.r2.yml"
printf '# dummy caddyfile\n' > "$ROLLBACK_DEPLOY/Caddyfile"
for rel in observability/prometheus.yml observability/alerts.yml \
  observability/blackbox.yml.tmpl observability/alertmanager.yml.tmpl \
  observability/render-template.sh \
  scripts/observability/backup-metrics-lib.sh scripts/observability/backup-failure-hook.sh \
  scripts/observability/backup-with-metrics.sh scripts/observability/alert-test-lib.sh \
  scripts/observability/scan-logs.sh scripts/observability/test-alert.sh; do
  printf '# dummy\n' > "$ROLLBACK_DEPLOY/$rel"
done
ROLLBACK_ENV="$TMP/rollback-base.env"
cat > "$ROLLBACK_ENV" <<EOF
PRODUCTION_PROJECT=dummy-production
PRODUCTION_HOSTNAME=app.dummy.invalid
WAHA_LEGACY_HOSTNAME=waha.dummy.invalid
LEGACY_WAHA_CONTAINER=waha
CADDY_IMAGE=dummy.invalid/caddy@sha256:$DUMMY_DIGEST
POSTGRES_IMAGE=dummy.invalid/postgres@sha256:$DUMMY_DIGEST
REDIS_IMAGE=dummy.invalid/redis@sha256:$DUMMY_DIGEST
WAHA_IMAGE=dummy.invalid/waha@sha256:$DUMMY_DIGEST
PROMETHEUS_IMAGE=dummy.invalid/prometheus@sha256:$DUMMY_DIGEST
ALERTMANAGER_IMAGE=dummy.invalid/alertmanager@sha256:$DUMMY_DIGEST
NODE_EXPORTER_IMAGE=dummy.invalid/node-exporter@sha256:$DUMMY_DIGEST
BLACKBOX_EXPORTER_IMAGE=dummy.invalid/blackbox-exporter@sha256:$DUMMY_DIGEST
ALERT_ONCALL_NAME=owner-oncall-dummy
ALERT_SMTP_HOST=smtp.gmail.com
ALERT_SMTP_PORT=587
ALERT_SMTP_FROM=alerts@dummy.invalid
ALERT_SMTP_TO=oncall@dummy.invalid
ALERT_SMTP_USERNAME=dummy-user
ALERT_SMTP_PASSWORD=dummy-pass-not-real
ALERT_SMTP_REQUIRE_TLS=true
AUTH_EMAIL_WEBHOOK_URL=https://app.dummy.invalid/_email/send
AUTH_EMAIL_WEBHOOK_SECRET=dummy-auth-email-secret-1234567890
AUTH_EMAIL_FROM=security@dummy.invalid
KNOWLEDGE_STORAGE_DRIVER=fs
EOF
CURRENT_SHA=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
PREVIOUS_SHA=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
make_manifest() {
  local sha="$1" path="$2"
  cat > "$path" <<EOF
RELEASE_CANDIDATE_SHA=$sha
API_IMAGE=dummy.invalid/api@sha256:$DUMMY_DIGEST
WEB_IMAGE=dummy.invalid/web@sha256:$DUMMY_DIGEST
WEB_TOOLS_IMAGE=dummy.invalid/web-tools@sha256:$DUMMY_DIGEST
AGENT_RUNTIME_IMAGE=dummy.invalid/agent-runtime@sha256:$DUMMY_DIGEST
EMAIL_RELAY_IMAGE=dummy.invalid/email-relay@sha256:$DUMMY_DIGEST
EOF
}
make_manifest "$CURRENT_SHA" "$ROLLBACK_DEPLOY/releases/current.env"
make_manifest "$PREVIOUS_SHA" "$ROLLBACK_DEPLOY/releases/previous.env"
reset_state 1 0 0 1 0 0 1
set_var LEGACY_ATTACHED 1
set_var LEGACY_ALIAS 1
rc=0
CONFIRM_PRODUCTION_ROLLBACK=1 PRODUCTION_DEPLOY_DIR="$ROLLBACK_DEPLOY" \
  PRODUCTION_ENV_FILE="$ROLLBACK_ENV" \
  bash "$SCRIPT_DIR/rollback-production.sh" >"$OUT_FILE" 2>&1 || rc=$?
expect_eq "rollback rc" "$rc" "0"
expect_contains "rollback from sha" "rolled_back_from_candidate_sha=$CURRENT_SHA"
expect_contains "rollback to sha" "rollback_candidate_sha=$PREVIOUS_SHA"
expect_contains "rollback attach" "legacy_waha_attach=already_attached"
expect_contains "rollback after" "ingress_after=unchanged"
expect_no_log "rollback stop" "systemctl stop nginx"
expect_no_log "rollback start" "systemctl start nginx"
expect_no_log "rollback connect" "docker network connect"
expect_no_log "rollback disconnect" "docker network disconnect"
expect_eq "rollback current sha" \
  "$(sed -n 's/^RELEASE_CANDIDATE_SHA=//p' "$ROLLBACK_DEPLOY/releases/current.env")" "$PREVIOUS_SHA"
expect_eq "rollback attached" "$(state_get LEGACY_ATTACHED)" "1"
expect_eq "rollback alias" "$(state_get LEGACY_ALIAS)" "1"
echo "PASS: rollback preserves Caddy ingress and legacy WAHA attachment while rotating manifests"

# 13. Pre-existing legacy attachment on a reserved Compose static address (the
#     original dynamic-allocation failure mode, e.g. proxy's .2): fail closed,
#     never detach an attachment this deploy did not create, keep nginx active.
reset_state 1 1 1 1 0 0 0
set_var LEGACY_ATTACHED 1
set_var LEGACY_ALIAS 1
set_var LEGACY_IP 172.30.0.2
rc="$(run_apply)"
expect_eq "reserved-attached rc" "$rc" "1"
expect_contains "reserved-attached output" "legacy_waha_preflight=edge_attachment_conflict"
expect_contains "reserved-attached abort" "legacy_waha_preflight=cutover_aborted"
expect_no_log "reserved-attached connect" "docker network connect"
expect_no_log "reserved-attached disconnect" "docker network disconnect"
expect_no_log "reserved-attached stop" "systemctl stop nginx"
expect_eq "reserved-attached nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "reserved-attached attached" "$(state_get LEGACY_ATTACHED)" "1"
expect_eq "reserved-attached ip" "$(state_get LEGACY_IP)" "172.30.0.2"
echo "PASS: pre-existing reserved/static-range legacy attachment fails closed without detach"

# 14. The chosen legacy address is already used by another edge endpoint: fail
#     closed before attach and leave host nginx active.
reset_state 1 1 1 1 0 0 0
set_var OCCUPIED_IP 172.30.0.10
rc="$(run_apply)"
expect_eq "address-conflict rc" "$rc" "1"
expect_contains "address-conflict output" "legacy_waha_preflight=edge_address_conflict"
expect_contains "address-conflict abort" "legacy_waha_preflight=cutover_aborted"
expect_no_log "address-conflict connect" "docker network connect"
expect_no_log "address-conflict disconnect" "docker network disconnect"
expect_no_log "address-conflict stop" "systemctl stop nginx"
expect_eq "address-conflict nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "address-conflict attached" "$(state_get LEGACY_ATTACHED)" "0"
echo "PASS: occupied static legacy edge address fails closed before attach"

# 15. Post-attach verification: if the container ends up on a different address
#     (for example Docker allocated a reserved static-range address), abort,
#     detach the deploy-created attachment, and keep host nginx active.
reset_state 1 1 1 1 0 0 0
set_var CONNECT_IP_OVERRIDE 172.30.0.2
rc="$(run_apply)"
expect_eq "attach-verify rc" "$rc" "1"
expect_contains "attach-verify output" "legacy_waha_preflight=edge_attach_verification_failed"
expect_contains "attach-verify abort" "legacy_waha_preflight=cutover_aborted"
expect_contains "attach-verify detach" "legacy_waha_detach=disconnected"
expect_log "attach-verify disconnect" "docker network disconnect net=dummy-production-edge container=waha"
expect_no_log "attach-verify stop" "systemctl stop nginx"
expect_eq "attach-verify nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "attach-verify attached" "$(state_get LEGACY_ATTACHED)" "0"
echo "PASS: post-attach wrong legacy edge address aborts and detaches the deploy-created attachment"

# 16. Non-loopback legacy WAHA port binding: fail closed before attach.
reset_state 1 1 1 1 0 0 0
set_var LEGACY_BIND_IP 0.0.0.0
rc="$(run_apply)"
expect_eq "non-loopback rc" "$rc" "1"
expect_contains "non-loopback output" "legacy_waha_preflight=unexpected_loopback_binding"
expect_no_log "non-loopback connect" "docker network connect"
expect_no_log "non-loopback stop" "systemctl stop nginx"
expect_eq "non-loopback nginx active" "$(state_get NGINX_ACTIVE)" "1"
echo "PASS: non-loopback legacy WAHA binding fails closed before attach"

# 17. Legacy WAHA labelled with the production Compose project: fail closed.
reset_state 1 1 1 1 0 0 0
set_var LEGACY_PROJECT dummy-production
rc="$(run_apply)"
expect_eq "prod-project rc" "$rc" "1"
expect_contains "prod-project output" "legacy_waha_preflight=container_in_production_project"
expect_no_log "prod-project connect" "docker network connect"
expect_no_log "prod-project stop" "systemctl stop nginx"
expect_eq "prod-project nginx active" "$(state_get NGINX_ACTIVE)" "1"
echo "PASS: legacy WAHA in the production Compose project fails closed before attach"

# 18. Already-attached legacy container missing the legacy-waha alias: fail
#     closed, never detach the pre-existing attachment, keep nginx active.
reset_state 1 1 1 1 0 0 0
set_var LEGACY_ATTACHED 1
set_var LEGACY_ALIAS 0
rc="$(run_apply)"
expect_eq "missing-alias rc" "$rc" "1"
expect_contains "missing-alias output" "legacy_waha_preflight=edge_alias_missing"
expect_no_log "missing-alias connect" "docker network connect"
expect_no_log "missing-alias disconnect" "docker network disconnect"
expect_no_log "missing-alias stop" "systemctl stop nginx"
expect_eq "missing-alias nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "missing-alias attached" "$(state_get LEGACY_ATTACHED)" "1"
echo "PASS: already-attached legacy container without legacy-waha alias fails closed without detach"

# 19. Unexpected edge subnet: fail closed before attach.
reset_state 1 1 1 1 0 0 0
set_var EDGE_SUBNET 172.31.0.0/24
rc="$(run_apply)"
expect_eq "edge-subnet rc" "$rc" "1"
expect_contains "edge-subnet output" "legacy_waha_preflight=edge_network_unexpected"
expect_no_log "edge-subnet connect" "docker network connect"
expect_no_log "edge-subnet stop" "systemctl stop nginx"
expect_eq "edge-subnet nginx active" "$(state_get NGINX_ACTIVE)" "1"
echo "PASS: unexpected edge subnet fails closed before attach"

# 20. Unexpected explicit edge gateway: fail closed before attach.
reset_state 1 1 1 1 0 0 0
set_var EDGE_GATEWAY 172.30.0.99
rc="$(run_apply)"
expect_eq "edge-gateway rc" "$rc" "1"
expect_contains "edge-gateway output" "legacy_waha_preflight=edge_network_unexpected"
expect_no_log "edge-gateway connect" "docker network connect"
expect_no_log "edge-gateway stop" "systemctl stop nginx"
expect_eq "edge-gateway nginx active" "$(state_get NGINX_ACTIVE)" "1"
echo "PASS: unexpected edge gateway fails closed before attach"

# 21. Missing edge network: fail closed before attach.
reset_state 1 1 1 1 0 0 0
set_var NET_EXISTS 0
rc="$(run_apply)"
expect_eq "missing-edge-network rc" "$rc" "1"
expect_contains "missing-edge-network output" "legacy_waha_preflight=edge_network_missing"
expect_no_log "missing-edge-network connect" "docker network connect"
expect_no_log "missing-edge-network stop" "systemctl stop nginx"
expect_eq "missing-edge-network nginx active" "$(state_get NGINX_ACTIVE)" "1"
echo "PASS: missing edge network fails closed before attach"

# 22. Compose-created edge network without an explicit IPAM gateway (Docker
#     omits the default .1 gateway from network inspect): attach still pins the
#     explicit legacy address and the cutover succeeds.
reset_state 1 1 1 1 0 0 1
set_var EDGE_GATEWAY ""
rc="$(run_apply)"
expect_eq "default-gateway rc" "$rc" "0"
expect_contains "default-gateway attach" "legacy_waha_attach=attached"
expect_contains "default-gateway preflight" "legacy_waha_preflight=ok"
expect_contains "default-gateway ingress" "ingress_after=compose_proxy"
expect_log "default-gateway connect" "docker network connect alias=legacy-waha net=dummy-production-edge container=waha ip=172.30.0.10"
expect_eq "default-gateway attached" "$(state_get LEGACY_ATTACHED)" "1"
echo "PASS: subnet-only Compose edge network default gateway is accepted with explicit legacy IP"

echo "PASS: ingress cutover tests (23 cases) passed"
