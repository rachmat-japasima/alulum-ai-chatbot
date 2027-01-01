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
FAKE_SESSION_FILE="$TMP/waha-session.json"
FAKE_PUT_COUNT="$TMP/waha-put-count"
export FAKE_STATE FAKE_LOG FAKE_SESSION_FILE FAKE_PUT_COUNT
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
    [ "${SYSTEMCTL_STOP_EXIT:-0}" = "0" ] || exit "$SYSTEMCTL_STOP_EXIT"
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
  image)
    [ "${1:-}" = "inspect" ] || { echo "fake docker: unsupported image command" >&2; exit 1; }
    [ "${IMAGE_MISSING:-0}" = "0" ] && exit 0
    exit 1
    ;;
  inspect)
    container="${1:-}"
    if [ "$container" = "waha" ] || [ "$container" = "waha-cid-0001" ]; then
      [ "$CONTAINER_EXISTS" = "1" ] || exit 1
      networks_json='{"waha_default":{"IPAddress":"172.18.0.2","Aliases":["waha"]}'
      if [ "$LEGACY_ATTACHED" = "1" ]; then
        aliases='"waha"'
        [ "$LEGACY_ALIAS" = "1" ] && aliases='"waha","legacy-waha"'
        networks_json="$networks_json,\"dummy-production-edge\":{\"IPAddress\":\"$LEGACY_IP\",\"Aliases\":[$aliases]}"
      fi
      if [ "$LEGACY_BACKEND_ATTACHED" = "1" ]; then
        baliases=''
        [ "$LEGACY_BACKEND_ALIAS" = "1" ] && baliases='"legacy-waha-internal"'
        networks_json="$networks_json,\"dummy-production-backend\":{\"IPAddress\":\"172.30.0.20\",\"Aliases\":[$baliases]}"
      fi
      networks_json="$networks_json}"
      printf '[{"Id":"waha-cid-0001","Name":"/waha","State":{"Status":"%s","Health":{"Status":"%s"}},"Config":{"Labels":{"com.docker.compose.project":"%s"}},"HostConfig":{"PortBindings":{"3000/tcp":[{"HostIp":"%s","HostPort":"%s"}]}},"NetworkSettings":{"Networks":%s}}]\n' \
        "$LEGACY_STATUS" "$LEGACY_HEALTH" "$LEGACY_PROJECT" "$LEGACY_BIND_IP" "$LEGACY_BIND_PORT" "$networks_json"
      exit 0
    fi
    if [ "$container" = "other-cid-0002" ]; then
      if [ "$BACKEND_ALIAS_CONFLICT" = "1" ]; then
        printf '[{"Id":"other-cid-0002","Name":"/other","NetworkSettings":{"Networks":{"dummy-production-backend":{"Aliases":["legacy-waha-internal"]}}}}]\n'
      else
        printf '[{"Id":"other-cid-0002","Name":"/other","NetworkSettings":{"Networks":{"dummy-production-backend":{"Aliases":["worker"]}}}}]\n'
      fi
      exit 0
    fi
    exit 1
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
        if [ "$BACKEND_NET_EXISTS" = "1" ] && [ "$net" = "dummy-production-backend" ]; then
          if [ -n "$fmt" ]; then
            echo "$net"
            exit 0
          fi
          containers=""
          if [ "$LEGACY_BACKEND_ATTACHED" = "1" ]; then
            containers="\"waha-cid-0001\":{\"Name\":\"waha\"}"
          fi
          if [ "$BACKEND_ALIAS_CONFLICT" = "1" ]; then
            [ -n "$containers" ] && containers="$containers,"
            containers="$containers\"other-cid-0002\":{\"Name\":\"other\"}"
          fi
          printf '[{"Name":"%s","Containers":{%s}}]\n' "$net" "$containers"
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
        if [ "$net" = "dummy-production-backend" ]; then
          [ "$BACKEND_NET_EXISTS" = "1" ] || exit 1
          [ "$alias" = "legacy-waha-internal" ] && [ "$container" = "waha" ] \
            || { echo "fake docker: unexpected backend connect" >&2; exit 94; }
          [ -z "$ip" ] || { echo "fake docker: backend attach must not pin an IP" >&2; exit 95; }
          set_state LEGACY_BACKEND_ATTACHED 1
          set_state LEGACY_BACKEND_ALIAS 1
          exit 0
        fi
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
        [ "$DISCONNECT_EXIT" = "0" ] || exit "$DISCONNECT_EXIT"
        if [ "$net" = "dummy-production-backend" ]; then
          [ "$container" = "waha" ] || { echo "fake docker: unexpected backend disconnect" >&2; exit 94; }
          set_state LEGACY_BACKEND_ATTACHED 0
          set_state LEGACY_BACKEND_ALIAS 0
          exit 0
        fi
        [ "$net" = "dummy-production-edge" ] && [ "$container" = "waha" ] \
          || { echo "fake docker: unexpected network disconnect" >&2; exit 94; }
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
              postgres prometheus proxy redis web whatsapp-worker
            exit 0
          fi
        done
        exit 0
        ;;
      pull) exit 0 ;;
      exec)
        [ "${1:-}" = "-T" ] && shift
        svc="${1:-}"; shift
        case "$svc" in
          web)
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
          whatsapp-worker)
            [ "${1:-}" = "wget" ] || { echo "fake docker: worker probe must use wget" >&2; exit 92; }
            case "$*" in
              *"http://legacy-waha-internal:3000/ping"*) ;;
              *) echo "fake docker: unexpected worker probe target" >&2; exit 91 ;;
            esac
            printf 'docker compose exec whatsapp-worker wget probe alias=legacy-waha port=3000\n' >> "$FAKE_LOG"
            [ "$LEGACY_BACKEND_ATTACHED" = "1" ] && [ "$LEGACY_BACKEND_ALIAS" = "1" ] || exit 90
            exit "${WORKER_PROBE_EXIT:-0}"
            ;;
          postgres)
            [ "${1:-}" = "sh" ] || { echo "fake docker: postgres exec must use sh" >&2; exit 92; }
            shift
            [ "${1:-}" = "-eu" ] || { echo "fake docker: postgres exec must use sh -eu" >&2; exit 92; }
            shift
            [ "${1:-}" = "-c" ] || { echo "fake docker: postgres exec must use sh -c" >&2; exit 92; }
            shift
            script="${1:-}"; shift || true
            [ "$#" -eq 0 ] || { echo "fake docker: unexpected postgres exec args" >&2; exit 92; }
            for required in \
              'PGPASSWORD="$POSTGRES_PASSWORD"' \
              'exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -A -t -F "|" -v ON_ERROR_STOP=1' \
              'SELECT version, dirty::text' \
              'knowledge_ingestion_jobs' \
              "job_kind = 'ocr'"; do
              case "$script" in
                *"$required"*) ;;
                *) echo "fake docker: postgres exec missing psql env/args: $required" >&2; exit 92 ;;
              esac
            done
            printf 'docker compose exec postgres psql query mode=running_container\n' >> "$FAKE_LOG"
            printf '%s|%s|%s\n' "$SCHEMA_VERSION" "$SCHEMA_DIRTY" "$OCR_JOBS"
            exit 0
            ;;
          *) echo "fake docker: unexpected compose exec service: $svc" >&2; exit 93 ;;
        esac
        ;;
      run)
        entrypoint=""; service=""; args=()
        while [ "$#" -gt 0 ]; do
          case "$1" in
            --rm|--no-deps|-T|--no-TTY) shift ;;
            --entrypoint) entrypoint="${2:-}"; shift 2 ;;
            *) service="$1"; shift; break ;;
          esac
        done
        args=("$@")
        printf 'docker compose run service=%s entrypoint=%s args=%s\n' "$service" "$entrypoint" "${args[*]}" >> "$FAKE_LOG"
        case "$service" in
          postgres)
            echo "fake docker: schema query must not use a serverless run postgres container" >&2
            exit 92
            ;;
          migrate)
            [ "$entrypoint" = "/app/migrate" ] || { echo "fake docker: migrate run entrypoint" >&2; exit 92; }
            case " ${args[*]} " in
              *" -direction down "*)
                [ "${MIGRATE_DOWN_EXIT:-0}" = "0" ] || exit "$MIGRATE_DOWN_EXIT"
                [ "${OCR_JOBS:-0}" = "0" ] || { echo "cannot roll back 000017: ocr jobs exist" >&2; exit 1; }
                set_state SCHEMA_VERSION 16
                set_state SCHEMA_DIRTY false
                echo "database migration complete: version=16 dirty=false"
                exit 0
                ;;
              *" -direction verify "*)
                if [ "$SCHEMA_VERSION" = "16" ] && [ "$SCHEMA_DIRTY" = "false" ]; then
                  echo "database migration verified: version=16 dirty=false"
                  exit 0
                fi
                echo "database migration mismatch: version=$SCHEMA_VERSION dirty=$SCHEMA_DIRTY expected=16" >&2
                exit 1
                ;;
              *) echo "fake docker: unexpected migrate args: ${args[*]}" >&2; exit 93 ;;
            esac
            ;;
          *) echo "fake docker: unexpected compose run service: $service" >&2; exit 93 ;;
        esac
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
            prometheus|redis|web|whatsapp-worker) ;;
            *) echo "unexpected service in non-proxy batch: $s" >&2; exit 96 ;;
          esac
        done
        exit "$UP1_EXIT"
        ;;
      *) exit 1 ;;
    esac
    ;;
  exec)
    container="${1:-}"; shift
    [ "$container" = "waha" ] || { echo "fake docker: unexpected exec container" >&2; exit 94; }
    [ "${1:-}" = "node" ] && [ "${2:-}" = "-e" ] || { echo "fake docker: legacy probe must use node -e" >&2; exit 92; }
    shift 2
    script="${1:-}"; shift
    url="${1:-}"
    case "$url" in
      http://api:8080/health/live) ;;
      *) echo "fake docker: unexpected legacy api probe target" >&2; exit 91 ;;
    esac
    printf 'docker exec waha node api probe\n' >> "$FAKE_LOG"
    [ "$LEGACY_BACKEND_ATTACHED" = "1" ] && [ "$LEGACY_BACKEND_ALIAS" = "1" ] || exit 90
    exit "${API_PROBE_EXIT:-0}"
    ;;
  ps)
    case "$*" in
      *"com.docker.compose.service=waha"*) [ "$COMPOSE_WAHA_PRESENT" = "1" ] && echo "compose-waha-cid" ;;
    esac
    exit 0
    ;;
  rm)
    printf 'docker rm %s\n' "$*" >> "$FAKE_LOG"
    [ "$RM_EXIT" = "0" ] || exit "$RM_EXIT"
    set_state COMPOSE_WAHA_PRESENT 0
    exit 0
    ;;
  *) echo "fake docker: unsupported command: $cmd" >&2; exit 1 ;;
esac
EOF

chmod 700 "$BIN/sudo" "$BIN/systemctl" "$BIN/ss" "$BIN/docker"

cat > "$BIN/curl" <<'EOF'
#!/usr/bin/env bash
. "$FAKE_STATE"
out=""; writeout=""; method="GET"; body=""; keycfg=""; url=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -sS) shift ;;
    --max-time) shift 2 ;;
    -K) keycfg="${2:-}"; shift 2 ;;
    -o) out="${2:-}"; shift 2 ;;
    -w) writeout="${2:-}"; shift 2 ;;
    -X) method="${2:-}"; shift 2 ;;
    -H) shift 2 ;;
    --data-binary) body="${2#@}"; shift 2 ;;
    http*) url="$1"; shift ;;
    *) shift ;;
  esac
done
key=""
if [ "$keycfg" = "-" ]; then
  key="$(sed -n 's/^header = "X-Api-Key: \(.*\)"$/\1/p' -)"
elif [ -n "$keycfg" ]; then
  key="$(sed -n 's/^header = "X-Api-Key: \(.*\)"$/\1/p' "$keycfg")"
fi
path="$(printf '%s' "$url" | sed -E 's#^https?://[^/]+##')"
printf 'curl %s %s\n' "$method" "$path" >> "$FAKE_LOG"
code=200; body_content="{}"
if [ "$key" != "$FAKE_WAHA_KEY" ]; then
  code=401
elif [ "$path" = "/api/sessions/$FAKE_WAHA_SESSION" ]; then
  if [ "$method" = "GET" ]; then
    body_content="$(cat "$FAKE_SESSION_FILE")"
  elif [ "$method" = "PUT" ]; then
    puts=$(( $(cat "$FAKE_PUT_COUNT" 2>/dev/null || echo 0) + 1 ))
    printf '%s' "$puts" > "$FAKE_PUT_COUNT"
    newstatus="WORKING"
    case "$FAKE_WAHA_PUT_MODE" in
      error) code=500 ;;
      broken_once) [ "$puts" = "1" ] && newstatus="STOPPED" ;;
    esac
    if [ "$code" = "200" ] && [ -f "$body" ]; then
      if jq --slurpfile req "$body" --arg status "$newstatus" \
          '.config = $req[0].config | .status = $status' "$FAKE_SESSION_FILE" \
          > "$FAKE_SESSION_FILE.tmp" 2>/dev/null; then
        mv "$FAKE_SESSION_FILE.tmp" "$FAKE_SESSION_FILE"
        body_content="$(cat "$FAKE_SESSION_FILE")"
      else
        code=422
      fi
    fi
  fi
else
  code=404
fi
[ -n "$out" ] && printf '%s' "$body_content" > "$out"
[ -n "$writeout" ] && printf '%s' "$code"
exit 0
EOF

chmod 700 "$BIN/curl"

build_session() {
  local mode status secret webhooks
  mode="$(sed -n 's/^WAHA_WEBHOOK_MODE=//p' "$FAKE_STATE")"
  status="$(sed -n 's/^WAHA_STATUS=//p' "$FAKE_STATE")"
  secret="dummy-waha-webhook-secret-1234567890"
  case "$mode" in
    legacy)
      webhooks='[
        {"url":"https://alulum.app.n8n.cloud/webhook/al-ulum-waha-incoming","events":["session.status","message","message.any"],"hmac":{},"retries":{"delaySeconds":2,"attempts":15,"policy":"exponential"}},
        {"url":"https://alulum.app.n8n.cloud/webhook-test/al-ulum-waha-incoming","events":["session.status","message","message.any"],"hmac":{},"retries":{"delaySeconds":2,"attempts":15,"policy":"exponential"}},
        {"url":"https://n8n.alulumterpadu.sch.id/webhook-test/al-ulum-waha-incoming","events":["session.status","message","message.any"],"hmac":{},"retries":{"delaySeconds":2,"attempts":15,"policy":"exponential"}},
        {"url":"https://n8n.alulumterpadu.sch.id/webhook/al-ulum-waha-incoming","events":["session.status","message","message.any"],"hmac":{},"retries":{"delaySeconds":2,"attempts":15,"policy":"exponential"}}
      ]' ;;
    managed)
      webhooks="[{\"url\":\"http://api:8080/webhooks/whatsapp\",\"events\":[\"message\",\"message.ack\",\"session.status\"],\"hmac\":{\"key\":\"$secret\"}}]" ;;
    wrong_hmac)
      webhooks='[{"url":"http://api:8080/webhooks/whatsapp","events":["message","message.ack","session.status"],"hmac":{"key":"different-secret-0000000000000000"}}]' ;;
    managed_extra)
      webhooks="[{\"url\":\"http://api:8080/webhooks/whatsapp\",\"events\":[\"message\",\"message.ack\",\"session.status\"],\"hmac\":{\"key\":\"$secret\"}},{\"url\":\"https://alulum.app.n8n.cloud/webhook/al-ulum-waha-incoming\",\"events\":[\"message\"],\"hmac\":{}}]" ;;
    ambiguous)
      webhooks='[{"url":"https://unknown.example.com/hook","events":["message"],"hmac":{}}]' ;;
    *)
      webhooks='[]' ;;
  esac
  printf '{"name":"Al-Ulum-Bot","status":"%s","config":{"client":{},"gows":{},"metadata":{},"webhooks":%s}}\n' "$status" "$webhooks" > "$FAKE_SESSION_FILE"
  : > "$FAKE_PUT_COUNT"
}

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
    echo "LEGACY_BACKEND_ATTACHED=0"
    echo "LEGACY_BACKEND_ALIAS=0"
    echo "BACKEND_NET_EXISTS=1"
    echo "BACKEND_ALIAS_CONFLICT=0"
    echo "EDGE_SUBNET=172.30.0.0/24"
    echo "EDGE_GATEWAY=172.30.0.1"
    echo "OCCUPIED_IP="
    echo "CONNECT_EXIT=0"
    echo "CONNECT_IP_OVERRIDE="
    echo "DISCONNECT_EXIT=0"
    echo "SYSTEMCTL_STOP_EXIT=0"
    echo "PROBE_EXIT=0"
    echo "WORKER_PROBE_EXIT=0"
    echo "API_PROBE_EXIT=0"
    echo "COMPOSE_WAHA_PRESENT=0"
    echo "RM_EXIT=0"
    echo "WAHA_STATUS=WORKING"
    echo "WAHA_WEBHOOK_MODE=managed"
    echo "FAKE_WAHA_PUT_MODE=ok"
    echo "FAKE_WAHA_KEY=dummy-waha-api-key"
    echo "FAKE_WAHA_SESSION=Al-Ulum-Bot"
    echo "SCHEMA_VERSION=16"
    echo "SCHEMA_DIRTY=false"
    echo "OCR_JOBS=0"
    echo "MIGRATE_DOWN_EXIT=0"
    echo "IMAGE_MISSING=0"
  } > "$FAKE_STATE"
  : > "$FAKE_LOG"
  build_session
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
WAHA_API_KEY=dummy-waha-api-key
WAHA_WEBHOOK_SECRET=dummy-waha-webhook-secret-1234567890
WAHA_SESSION=Al-Ulum-Bot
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

# 5c. Proxy failure when the edge attachment pre-existed still detaches the
#     backend attachment created by this deploy and restores host nginx.
reset_state 1 1 1 1 0 1 0
set_var LEGACY_ATTACHED 1
set_var LEGACY_ALIAS 1
rc="$(run_apply)"
expect_eq "proxy-failure-backend-only rc" "$rc" "1"
expect_contains "proxy-failure-backend-only restore" "ingress_restore=host_nginx_restored"
expect_log "proxy-failure-backend-only backend disconnect" "docker network disconnect net=dummy-production-backend container=waha"
expect_no_log "proxy-failure-backend-only edge disconnect" "docker network disconnect net=dummy-production-edge container=waha"
expect_eq "proxy-failure-backend-only backend" "$(state_get LEGACY_BACKEND_ATTACHED)" "0"
expect_eq "proxy-failure-backend-only edge" "$(state_get LEGACY_ATTACHED)" "1"
expect_eq "proxy-failure-backend-only nginx active" "$(state_get NGINX_ACTIVE)" "1"
echo "PASS: proxy failure detaches deploy-created backend attach when edge pre-existed"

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
set_var LEGACY_BACKEND_ATTACHED 1
set_var LEGACY_BACKEND_ALIAS 1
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
  "$ROLLBACK_DEPLOY/scripts/observability" "$ROLLBACK_DEPLOY/scripts/deploy"
cp "$SCRIPT_DIR/production-common.sh" "$SCRIPT_DIR/deploy-production.sh" \
  "$SCRIPT_DIR/rollback-production.sh" "$SCRIPT_DIR/run-production-job.sh" \
  "$SCRIPT_DIR/cutover-legacy-waha.sh" "$ROLLBACK_DEPLOY/scripts/deploy/"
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
WAHA_API_KEY=dummy-waha-api-key
WAHA_WEBHOOK_SECRET=dummy-waha-webhook-secret-1234567890
WAHA_SESSION=Al-Ulum-Bot
CADDY_IMAGE=dummy.invalid/caddy@sha256:$DUMMY_DIGEST
POSTGRES_IMAGE=dummy.invalid/postgres@sha256:$DUMMY_DIGEST
REDIS_IMAGE=dummy.invalid/redis@sha256:$DUMMY_DIGEST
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
GMAIL_API_ACCOUNT=security@dummy.invalid
GMAIL_API_CLIENT_ID=1234567890-dummy.apps.googleusercontent.com
GMAIL_API_CLIENT_SECRET=dummy-gmail-client-secret
GMAIL_API_REFRESH_TOKEN=dummy-gmail-refresh-token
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
snapshot_deployment_files "$ROLLBACK_DEPLOY" "$PREVIOUS_SHA" >/dev/null
reset_state 1 0 0 1 0 0 1
set_var LEGACY_ATTACHED 1
set_var LEGACY_ALIAS 1
set_var LEGACY_BACKEND_ATTACHED 1
set_var LEGACY_BACKEND_ALIAS 1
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

# 23. Legacy WAHA app wiring preflight: API key mismatch fails closed before
#     any network attachment.
reset_state 1 1 1 1 0 0 0
set_var FAKE_WAHA_KEY some-other-key
rc="$(run_apply)"
expect_eq "api-key-mismatch rc" "$rc" "1"
expect_contains "api-key-mismatch wiring" "legacy_waha_wiring=api_key_mismatch"
expect_contains "api-key-mismatch preflight" "legacy_waha_preflight=wiring_not_ready"
expect_contains "api-key-mismatch abort" "legacy_waha_preflight=cutover_aborted"
expect_no_log "api-key-mismatch connect" "docker network connect"
expect_eq "api-key-mismatch nginx active" "$(state_get NGINX_ACTIVE)" "1"
echo "PASS: legacy WAHA API key mismatch fails closed before attach"

# 23b. The API key header config is passed via process substitution; no temp
#      key file is left behind.
CFG_DIR="$TMP/cfgcheck"
mkdir -p "$CFG_DIR"
rc="$(TMPDIR="$CFG_DIR" legacy_waha_api_request "http://127.0.0.1:3000" GET \
  "/api/sessions/$(state_get FAKE_WAHA_SESSION)" "$(state_get FAKE_WAHA_KEY)" "$TMP/api-out")"
expect_eq "api-request rc" "$rc" "200"
[ -z "$(ls -A "$CFG_DIR")" ] || fail "api request left a temp config file"
expect_no_log "api-request key log" "dummy-waha-api-key"
echo "PASS: legacy WAHA API request leaves no temp key config file"

# 24. Session not WORKING (STOPPED) fails closed before any attach.
reset_state 1 1 1 1 0 0 0
set_var WAHA_STATUS STOPPED
build_session
rc="$(run_apply)"
expect_eq "session-stopped rc" "$rc" "1"
expect_contains "session-stopped wiring" "legacy_waha_wiring=session_not_working:STOPPED"
expect_contains "session-stopped preflight" "legacy_waha_preflight=wiring_not_ready"
expect_no_log "session-stopped connect" "docker network connect"
expect_eq "session-stopped nginx active" "$(state_get NGINX_ACTIVE)" "1"
echo "PASS: non-WORKING legacy WAHA session fails closed before attach"

# 25. Obsolete n8n webhooks still configured: deploy preflight fails closed
#     until cutover-legacy-waha.sh apply is run.
reset_state 1 1 1 1 0 0 0
set_var WAHA_WEBHOOK_MODE legacy
build_session
rc="$(run_apply)"
expect_eq "webhooks-not-wired rc" "$rc" "1"
expect_contains "webhooks-not-wired wiring" "legacy_waha_wiring=webhooks_not_wired"
expect_contains "webhooks-not-wired preflight" "legacy_waha_preflight=wiring_not_ready"
expect_no_log "webhooks-not-wired connect" "docker network connect"
expect_eq "webhooks-not-wired nginx active" "$(state_get NGINX_ACTIVE)" "1"
echo "PASS: legacy n8n webhooks fail closed until app webhook cutover"

# 26. HMAC key mismatch fails closed before attach.
reset_state 1 1 1 1 0 0 0
set_var WAHA_WEBHOOK_MODE wrong_hmac
build_session
rc="$(run_apply)"
expect_eq "hmac-mismatch rc" "$rc" "1"
expect_contains "hmac-mismatch wiring" "legacy_waha_wiring=webhooks_hmac_or_target_mismatch"
expect_no_log "hmac-mismatch connect" "docker network connect"
echo "PASS: legacy WAHA webhook HMAC mismatch fails closed before attach"

# 27. Mixed app + obsolete webhook state is ambiguous: fails closed.
reset_state 1 1 1 1 0 0 0
set_var WAHA_WEBHOOK_MODE managed_extra
build_session
rc="$(run_apply)"
expect_eq "webhooks-ambiguous rc" "$rc" "1"
expect_contains "webhooks-ambiguous wiring" "legacy_waha_wiring=webhooks_hmac_or_target_mismatch"
expect_no_log "webhooks-ambiguous connect" "docker network connect"
echo "PASS: ambiguous legacy WAHA webhook state fails closed before attach"

# 28. Backend alias conflict fails closed and detaches the edge attachment
#     created by this deploy.
reset_state 1 1 1 1 0 0 0
set_var BACKEND_ALIAS_CONFLICT 1
rc="$(run_apply)"
expect_eq "backend-alias-conflict rc" "$rc" "1"
expect_contains "backend-alias-conflict output" "legacy_waha_preflight=backend_backend_alias_conflict"
expect_contains "backend-alias-conflict detach" "legacy_waha_detach=disconnected"
expect_no_log "backend-alias-conflict connect" "net=dummy-production-backend container=waha"
expect_eq "backend-alias-conflict nginx active" "$(state_get NGINX_ACTIVE)" "1"
expect_eq "backend-alias-conflict edge" "$(state_get LEGACY_ATTACHED)" "0"
echo "PASS: legacy-waha backend alias conflict fails closed before cutover"

# 29. Missing backend network fails closed.
reset_state 1 1 1 1 0 0 0
set_var BACKEND_NET_EXISTS 0
rc="$(run_apply)"
expect_eq "missing-backend-network rc" "$rc" "1"
expect_contains "missing-backend-network output" "legacy_waha_preflight=backend_backend_network_missing"
expect_eq "missing-backend-network edge" "$(state_get LEGACY_ATTACHED)" "0"
expect_eq "missing-backend-network nginx active" "$(state_get NGINX_ACTIVE)" "1"
echo "PASS: missing backend network fails closed before cutover"

# 30. Pre-existing backend attachment without the legacy-waha alias fails closed
#     without detaching it.
reset_state 1 1 1 1 0 0 0
set_var LEGACY_BACKEND_ATTACHED 1
set_var LEGACY_BACKEND_ALIAS 0
rc="$(run_apply)"
expect_eq "backend-alias-missing rc" "$rc" "1"
expect_contains "backend-alias-missing output" "legacy_waha_preflight=backend_backend_alias_missing"
expect_no_log "backend-alias-missing connect" "net=dummy-production-backend container=waha"
expect_no_log "backend-alias-missing disconnect" "docker network disconnect net=dummy-production-backend"
expect_eq "backend-alias-missing backend" "$(state_get LEGACY_BACKEND_ATTACHED)" "1"
echo "PASS: pre-existing backend attachment without alias fails closed without detach"

# 31. Worker -> legacy-waha private DNS/reachability probe failure fails closed
#     and detaches both attachments created by this deploy.
reset_state 1 1 1 1 0 0 0
set_var WORKER_PROBE_EXIT 1
rc="$(run_apply)"
expect_eq "worker-probe rc" "$rc" "1"
expect_contains "worker-probe output" "legacy_waha_preflight=backend_probe_worker_reach_failed"
expect_log "worker-probe log" "docker compose exec whatsapp-worker wget probe alias=legacy-waha port=3000"
expect_eq "worker-probe edge" "$(state_get LEGACY_ATTACHED)" "0"
expect_eq "worker-probe backend" "$(state_get LEGACY_BACKEND_ATTACHED)" "0"
expect_eq "worker-probe nginx active" "$(state_get NGINX_ACTIVE)" "1"
echo "PASS: worker private reachability failure fails closed and detaches"

# 32. Legacy -> api webhook-path probe failure fails closed and detaches.
reset_state 1 1 1 1 0 0 0
set_var API_PROBE_EXIT 1
rc="$(run_apply)"
expect_eq "api-probe rc" "$rc" "1"
expect_contains "api-probe output" "legacy_waha_preflight=backend_probe_webhook_path_unreachable"
expect_log "api-probe log" "docker exec waha node api probe"
expect_eq "api-probe edge" "$(state_get LEGACY_ATTACHED)" "0"
expect_eq "api-probe backend" "$(state_get LEGACY_BACKEND_ATTACHED)" "0"
echo "PASS: legacy to api webhook-path failure fails closed and detaches"

# 33. Successful deploy retires the unpaired Compose WAHA container after the
#     legacy wiring probes pass.
reset_state 1 1 1 1 0 0 1
set_var COMPOSE_WAHA_PRESENT 1
rc="$(run_apply)"
expect_eq "retire-compose-waha rc" "$rc" "0"
expect_contains "retire-compose-waha output" "unpaired_compose_waha=removed"
expect_log "retire-compose-waha rm" "docker rm -f compose-waha-cid"
expect_log "retire-compose-waha backend attach" "docker network connect alias=legacy-waha-internal net=dummy-production-backend container=waha ip="
expect_log "retire-compose-waha worker probe" "docker compose exec whatsapp-worker wget probe alias=legacy-waha port=3000"
expect_log "retire-compose-waha api probe" "docker exec waha node api probe"
expect_eq "retire-compose-waha state" "$(state_get COMPOSE_WAHA_PRESENT)" "0"
expect_eq "retire-compose-waha ingress" "$(state_get PORTS_BUSY)" "1"
proxy_line="$(grep -nF -- 'docker compose up proxy' "$FAKE_LOG" | head -n1 | cut -d: -f1)"
rm_line="$(grep -nF -- 'docker rm -f compose-waha-cid' "$FAKE_LOG" | head -n1 | cut -d: -f1)"
[ -n "$proxy_line" ] && [ -n "$rm_line" ] && [ "$rm_line" -gt "$proxy_line" ] \
  || fail "retire-compose-waha: expected Compose WAHA removal after proxy up"
echo "PASS: successful deploy retires the unpaired Compose WAHA container"

# 33b. Ingress prepare failure with a pre-existing edge attachment detaches only
#      the backend attach created by this deploy and leaves the unpaired Compose
#      WAHA container (not yet retired) untouched.
reset_state 1 1 1 1 0 0 0
set_var LEGACY_ATTACHED 1
set_var LEGACY_ALIAS 1
set_var COMPOSE_WAHA_PRESENT 1
set_var SYSTEMCTL_STOP_EXIT 1
rc="$(run_apply)"
expect_eq "prepare-failure-backend-only rc" "$rc" "1"
expect_contains "prepare-failure-backend-only error" "ingress_cutover=host_nginx_stop_failed"
expect_log "prepare-failure-backend-only disconnect" "docker network disconnect net=dummy-production-backend container=waha"
expect_no_log "prepare-failure-backend-only edge disconnect" "docker network disconnect net=dummy-production-edge container=waha"
expect_no_log "prepare-failure-backend-only rm" "docker rm"
expect_eq "prepare-failure-backend-only backend" "$(state_get LEGACY_BACKEND_ATTACHED)" "0"
expect_eq "prepare-failure-backend-only edge" "$(state_get LEGACY_ATTACHED)" "1"
expect_eq "prepare-failure-backend-only compose" "$(state_get COMPOSE_WAHA_PRESENT)" "1"
expect_eq "prepare-failure-backend-only nginx" "$(state_get NGINX_ACTIVE)" "1"
echo "PASS: ingress prepare failure detaches deploy-created backend attach and preserves Compose WAHA"

# --- Legacy WAHA cutover script (webhook snapshot/apply/verify/rollback) ----
CUTOVER_DEPLOY="$TMP/cutover-deploy"
mkdir -p "$CUTOVER_DEPLOY"
CUTOVER_TEST_SECRET="dummy-waha-webhook-secret-1234567890"
CUTOVER_TEST_KEY="dummy-waha-api-key"

run_cutover() {
  local action="$1" confirm="${2:-}" env_file="${3:-$ROLLBACK_ENV}" rc=0
  env CONFIRM_LEGACY_WAHA_CUTOVER="$confirm" CONFIRM_LEGACY_WAHA_ROLLBACK="$confirm" \
    PRODUCTION_DEPLOY_DIR="$CUTOVER_DEPLOY" PRODUCTION_ENV_FILE="$env_file" \
    LEGACY_WAHA_WORKING_TIMEOUT_SECONDS=1 LEGACY_WAHA_WORKING_POLL_SECONDS=0 \
    bash "$SCRIPT_DIR/cutover-legacy-waha.sh" "$action" >"$OUT_FILE" 2>&1 || rc=$?
  printf '%s' "$rc"
}

# 34. Cutover preflight reports the obsolete n8n webhook state without mutating.
reset_state 1 0 0 1 0 0 1
set_var WAHA_WEBHOOK_MODE legacy
build_session
rc="$(run_cutover preflight)"
expect_eq "cutover-preflight rc" "$rc" "0"
expect_contains "cutover-preflight output" "legacy_waha_cutover_preflight=ok webhooks_state=obsolete"
expect_no_log "cutover-preflight no PUT" "curl PUT"
expect_eq "cutover-preflight backend" "$(state_get LEGACY_BACKEND_ATTACHED)" "0"
echo "PASS: cutover preflight reports obsolete webhook state read-only"

# 35. Ambiguous webhook state fails cutover preflight closed.
reset_state 1 0 0 1 0 0 1
set_var WAHA_WEBHOOK_MODE ambiguous
build_session
rc="$(run_cutover preflight)"
expect_eq "cutover-preflight-ambiguous rc" "$rc" "1"
expect_contains "cutover-preflight-ambiguous output" "legacy_waha_cutover_preflight=webhooks_state_ambiguous"
echo "PASS: cutover preflight rejects ambiguous webhook state"

# 36. Apply snapshots the prior session config (600), rewrites the single app
#     webhook with HMAC, attaches backend alias, and prints no secrets.
reset_state 1 0 0 1 0 0 1
set_var WAHA_WEBHOOK_MODE legacy
build_session
rm -rf "$CUTOVER_DEPLOY/legacy-waha-cutover"
rc="$(run_cutover apply 1)"
expect_eq "cutover-apply rc" "$rc" "0"
expect_contains "cutover-apply output" "legacy_waha_cutover=applied session=Al-Ulum-Bot events=message,message.ack,session.status webhook=app_internal"
expect_contains "cutover-apply backend" "legacy_waha_backend_attach=attached"
expect_log "cutover-apply PUT" "curl PUT /api/sessions/Al-Ulum-Bot"
expect_log "cutover-apply backend connect" "docker network connect alias=legacy-waha-internal net=dummy-production-backend container=waha ip="
if grep -Fq -- "$CUTOVER_TEST_SECRET" "$OUT_FILE" || grep -Fq -- "$CUTOVER_TEST_KEY" "$OUT_FILE"; then
  fail "cutover apply leaked a secret or key in output"
fi
[ "$(jq -r '.config.webhooks | length' "$FAKE_SESSION_FILE")" = "1" ] \
  || fail "cutover apply did not write a single webhook"
[ "$(jq -r '.config.webhooks[0].url' "$FAKE_SESSION_FILE")" = "http://api:8080/webhooks/whatsapp" ] \
  || fail "cutover apply wrote the wrong webhook URL"
[ "$(jq -r '.config.webhooks[0].events | sort | join(",")' "$FAKE_SESSION_FILE")" = "message,message.ack,session.status" ] \
  || fail "cutover apply wrote the wrong webhook events"
[ "$(jq -r '.config.webhooks[0].hmac.key' "$FAKE_SESSION_FILE")" = "$CUTOVER_TEST_SECRET" ] \
  || fail "cutover apply wrote the wrong HMAC key"
CUTOVER_STATE="$CUTOVER_DEPLOY/legacy-waha-cutover/state.env"
grep -Fqx 'PHASE=applied' "$CUTOVER_STATE" || fail "cutover state not applied"
grep -Fqx 'BACKEND_ATTACHED_CREATED=yes' "$CUTOVER_STATE" || fail "cutover state backend flag missing"
CUTOVER_SNAPSHOT="$(sed -n 's/^SNAPSHOT_FILE=//p' "$CUTOVER_STATE")"
[ -f "$CUTOVER_SNAPSHOT" ] || fail "cutover snapshot missing"
[ "$(stat -c %a "$CUTOVER_SNAPSHOT")" = "600" ] || fail "cutover snapshot must be root-only 600"
[ "$(jq -r '.config.webhooks | length' "$CUTOVER_SNAPSHOT")" = "4" ] \
  || fail "cutover snapshot must preserve all prior webhooks"
echo "PASS: cutover apply snapshots prior config and writes HMAC app webhook without leaking secrets"

# 37. Second apply is idempotent: no extra PUT, already_configured.
cp "$FAKE_LOG" "$TMP/log-before-idempotent"
rc="$(run_cutover apply 1)"
expect_eq "cutover-idempotent rc" "$rc" "0"
expect_contains "cutover-idempotent output" "legacy_waha_cutover=already_configured"
puts_before="$(grep -c 'curl PUT' "$TMP/log-before-idempotent" || true)"
puts_after="$(grep -c 'curl PUT' "$FAKE_LOG" || true)"
expect_eq "cutover-idempotent PUT count" "$puts_after" "$puts_before"
echo "PASS: cutover apply is idempotent once the app webhook is configured"

# 38. Verify passes read-only for the applied state.
rc="$(run_cutover verify)"
expect_eq "cutover-verify rc" "$rc" "0"
expect_contains "cutover-verify output" "legacy_waha_cutover=verified"
echo "PASS: cutover verify accepts the applied app webhook state"

# 39. Rollback restores the exact snapshot webhooks, detaches the backend
#     attachment created by apply, and never removes the legacy container.
rc="$(run_cutover rollback 1)"
expect_eq "cutover-rollback rc" "$rc" "0"
expect_contains "cutover-rollback restore" "restore=ok"
expect_contains "cutover-rollback detach" "legacy_waha_backend_detach=disconnected"
expect_contains "cutover-rollback output" "legacy_waha_cutover=rolled_back"
[ "$(jq -r '.config.webhooks | length' "$FAKE_SESSION_FILE")" = "4" ] \
  || fail "cutover rollback did not restore the prior webhooks"
[ "$(jq -r '.config.webhooks[0].url' "$FAKE_SESSION_FILE")" = "https://alulum.app.n8n.cloud/webhook/al-ulum-waha-incoming" ] \
  || fail "cutover rollback restored the wrong webhook target"
grep -Fqx 'PHASE=rolled_back' "$CUTOVER_STATE" || fail "cutover state not rolled_back"
expect_eq "cutover-rollback backend state" "$(state_get LEGACY_BACKEND_ATTACHED)" "0"
expect_no_log "cutover-rollback container rm" "docker rm"
echo "PASS: cutover rollback restores prior webhook/network state without touching the legacy container"

# 40. Ambiguous webhook state fails apply closed before attaching or PUT.
reset_state 1 0 0 1 0 0 1
set_var WAHA_WEBHOOK_MODE managed_extra
build_session
rm -rf "$CUTOVER_DEPLOY/legacy-waha-cutover"
rc="$(run_cutover apply 1)"
expect_eq "cutover-apply-ambiguous rc" "$rc" "1"
expect_contains "cutover-apply-ambiguous output" "legacy_waha_cutover=webhooks_state_ambiguous"
expect_no_log "cutover-apply-ambiguous connect" "docker network connect"
expect_no_log "cutover-apply-ambiguous PUT" "curl PUT"
echo "PASS: cutover apply rejects ambiguous webhook state before mutation"

# 41. Session PUT failure (HTTP 500) fails closed, restores network state and
#     leaves the prior webhooks unchanged.
reset_state 1 0 0 1 0 0 1
set_var WAHA_WEBHOOK_MODE legacy
set_var FAKE_WAHA_PUT_MODE error
build_session
rm -rf "$CUTOVER_DEPLOY/legacy-waha-cutover"
rc="$(run_cutover apply 1)"
expect_eq "cutover-put-error rc" "$rc" "1"
expect_contains "cutover-put-error output" "legacy_waha_cutover=put_failed_http_500"
expect_contains "cutover-put-error detach" "legacy_waha_backend_detach=disconnected"
[ "$(jq -r '.config.webhooks | length' "$FAKE_SESSION_FILE")" = "4" ] \
  || fail "failed cutover apply changed the prior webhooks"
grep -Fqx 'PHASE=apply_failed' "$CUTOVER_DEPLOY/legacy-waha-cutover/state.env" \
  || fail "cutover state not apply_failed"
echo "PASS: cutover apply PUT failure restores network state and keeps prior webhooks"

# 42. Session not WORKING after PUT fails closed, restores the snapshot
#     webhooks, and detaches the created backend attachment.
reset_state 1 0 0 1 0 0 1
set_var WAHA_WEBHOOK_MODE legacy
set_var FAKE_WAHA_PUT_MODE broken_once
build_session
rm -rf "$CUTOVER_DEPLOY/legacy-waha-cutover"
rc="$(run_cutover apply 1)"
expect_eq "cutover-broken-once rc" "$rc" "1"
expect_contains "cutover-broken-once output" "legacy_waha_cutover=session_not_working_after_apply"
expect_contains "cutover-broken-once restore" "restore=ok"
expect_contains "cutover-broken-once detach" "legacy_waha_backend_detach=disconnected"
[ "$(jq -r '.config.webhooks | length' "$FAKE_SESSION_FILE")" = "4" ] \
  || fail "broken-once apply did not restore snapshot webhooks"
expect_eq "cutover-broken-once backend" "$(state_get LEGACY_BACKEND_ATTACHED)" "0"
expect_eq "cutover-broken-once session file" "$(jq -r '.status' "$FAKE_SESSION_FILE")" "WORKING"
echo "PASS: cutover apply restores snapshot when the session is not WORKING after PUT"

# 43. Rollback targets the session recorded in state.env even if WAHA_SESSION
#     in the environment changes after apply.
reset_state 1 0 0 1 0 0 1
set_var WAHA_WEBHOOK_MODE legacy
build_session
rm -rf "$CUTOVER_DEPLOY/legacy-waha-cutover"
rc="$(run_cutover apply 1)"
expect_eq "rollback-state-session apply rc" "$rc" "0"
CHANGED_SESSION_ENV="$TMP/rollback-base-changed-session.env"
sed 's/^WAHA_SESSION=.*/WAHA_SESSION=Changed-Session/' "$ROLLBACK_ENV" > "$CHANGED_SESSION_ENV"
chmod 600 "$CHANGED_SESSION_ENV"
: > "$FAKE_LOG"
rc="$(run_cutover rollback 1 "$CHANGED_SESSION_ENV")"
expect_eq "rollback-state-session rc" "$rc" "0"
expect_contains "rollback-state-session restore" "restore=ok"
expect_contains "rollback-state-session output" "legacy_waha_cutover=rolled_back"
expect_log "rollback-state-session GET" "curl GET /api/sessions/Al-Ulum-Bot"
expect_log "rollback-state-session PUT" "curl PUT /api/sessions/Al-Ulum-Bot"
expect_no_log "rollback-state-session wrong target" "/api/sessions/Changed-Session"
grep -Fqx 'SESSION=Al-Ulum-Bot' "$CUTOVER_DEPLOY/legacy-waha-cutover/state.env" \
  || fail "rollback rewrote the recorded session"
echo "PASS: cutover rollback uses the state-recorded session after env change"

# 44. Rollback rejects an unsafe session name in state.env before any API call.
reset_state 1 0 0 1 0 0 1
set_var WAHA_WEBHOOK_MODE legacy
build_session
rm -rf "$CUTOVER_DEPLOY/legacy-waha-cutover"
rc="$(run_cutover apply 1)"
expect_eq "rollback-invalid-session apply rc" "$rc" "0"
sed -i 's/^SESSION=.*/SESSION=..\/bad/' "$CUTOVER_DEPLOY/legacy-waha-cutover/state.env"
: > "$FAKE_LOG"
rc="$(run_cutover rollback 1)"
expect_eq "rollback-invalid-session rc" "$rc" "1"
expect_contains "rollback-invalid-session output" "legacy_waha_cutover=state_session_invalid"
expect_no_log "rollback-invalid-session GET" "curl GET"
expect_no_log "rollback-invalid-session PUT" "curl PUT"
echo "PASS: cutover rollback rejects an unsafe state session name"

# 45. Failure creating the state directory happens before any network attach.
reset_state 1 0 0 1 0 0 1
set_var WAHA_WEBHOOK_MODE legacy
build_session
rm -rf "$CUTOVER_DEPLOY/legacy-waha-cutover"
printf 'not-a-directory\n' > "$CUTOVER_DEPLOY/legacy-waha-cutover"
: > "$FAKE_LOG"
rc="$(run_cutover apply 1)"
expect_eq "cutover-state-dir rc" "$rc" "1"
expect_contains "cutover-state-dir output" "legacy_waha_cutover=state_dir_failed"
expect_no_log "cutover-state-dir connect" "docker network connect"
expect_no_log "cutover-state-dir PUT" "curl PUT"
expect_eq "cutover-state-dir backend" "$(state_get LEGACY_BACKEND_ATTACHED)" "0"
rm -f "$CUTOVER_DEPLOY/legacy-waha-cutover"
echo "PASS: cutover apply fails before network mutation when the state directory cannot be created"

# 46. Failure persisting state.env happens before any network attach.
reset_state 1 0 0 1 0 0 1
set_var WAHA_WEBHOOK_MODE legacy
build_session
rm -rf "$CUTOVER_DEPLOY/legacy-waha-cutover"
mkdir -p "$CUTOVER_DEPLOY/legacy-waha-cutover/state.env.tmp"
: > "$FAKE_LOG"
rc="$(run_cutover apply 1)"
expect_eq "cutover-state-write rc" "$rc" "1"
expect_contains "cutover-state-write output" "legacy_waha_cutover=state_write_failed"
expect_no_log "cutover-state-write connect" "docker network connect"
expect_no_log "cutover-state-write PUT" "curl PUT"
expect_eq "cutover-state-write backend" "$(state_get LEGACY_BACKEND_ATTACHED)" "0"
[ ! -e "$CUTOVER_DEPLOY/legacy-waha-cutover/state.env" ] \
  || fail "cutover state file exists after state persistence failure"
if compgen -G "$CUTOVER_DEPLOY/legacy-waha-cutover/session-*.json" >/dev/null; then
  fail "cutover snapshot left behind after state persistence failure"
fi
rm -rf "$CUTOVER_DEPLOY/legacy-waha-cutover"
echo "PASS: cutover apply fails before network mutation when state persistence fails"

# 47. Backend attach failure after the state file is written fails closed, leaves
#     no attachment, and records apply_failed.
reset_state 1 0 0 1 0 0 1
set_var WAHA_WEBHOOK_MODE legacy
set_var CONNECT_EXIT 1
build_session
rm -rf "$CUTOVER_DEPLOY/legacy-waha-cutover"
: > "$FAKE_LOG"
rc="$(run_cutover apply 1)"
expect_eq "cutover-attach-fail rc" "$rc" "1"
expect_contains "cutover-attach-fail output" "legacy_waha_cutover=backend_backend_attach_failed"
expect_no_log "cutover-attach-fail PUT" "curl PUT"
expect_eq "cutover-attach-fail backend" "$(state_get LEGACY_BACKEND_ATTACHED)" "0"
grep -Fqx 'PHASE=apply_failed' "$CUTOVER_DEPLOY/legacy-waha-cutover/state.env" \
  || fail "attach failure did not record apply_failed"
grep -Fqx 'BACKEND_ATTACHED_CREATED=yes' "$CUTOVER_DEPLOY/legacy-waha-cutover/state.env" \
  || fail "attach failure did not track backend attachment state"
echo "PASS: cutover apply tracks state before backend attach and fails closed on attach failure"

echo "PASS: ingress cutover tests (50 cases) passed"
