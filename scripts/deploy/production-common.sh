#!/usr/bin/env bash
# Shared helpers for production release application and rollback.
# Never prints environment values or secrets.

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || fail "required command not found: $1"
}

env_value() {
  local file="$1" key="$2"
  sed -n "s/^${key}=//p" "$file" | tail -n 1
}

validate_digest_ref() {
  local name="$1" value="$2"
  [[ "$value" =~ ^[^[:space:]]+@sha256:[0-9a-f]{64}$ ]] \
    || fail "$name must be an immutable @sha256 digest reference"
}

validate_release_manifest() {
  local file="$1"
  [[ -f "$file" && -r "$file" ]] || fail "release manifest is not readable"
  local line key
  while IFS= read -r line || [[ -n "$line" ]]; do
    [[ -z "$line" || "$line" == \#* ]] && continue
    case "$line" in
      RELEASE_CANDIDATE_SHA=*|API_IMAGE=*|WEB_IMAGE=*|WEB_TOOLS_IMAGE=*|AGENT_RUNTIME_IMAGE=*|EMAIL_RELAY_IMAGE=*) ;;
      *) fail "release manifest contains unexpected key" ;;
    esac
    key="${line%%=*}"
    if [[ "$key" == "RELEASE_CANDIDATE_SHA" ]]; then
      [[ "${line#*=}" =~ ^[0-9a-f]{40}$ ]] || fail "RELEASE_CANDIDATE_SHA must be 40 lowercase hex characters"
    fi
  done < "$file"
  local sha api web web_tools agent email_relay
  sha="$(env_value "$file" RELEASE_CANDIDATE_SHA)"
  api="$(env_value "$file" API_IMAGE)"
  web="$(env_value "$file" WEB_IMAGE)"
  web_tools="$(env_value "$file" WEB_TOOLS_IMAGE)"
  agent="$(env_value "$file" AGENT_RUNTIME_IMAGE)"
  email_relay="$(env_value "$file" EMAIL_RELAY_IMAGE)"
  [[ "$sha" =~ ^[0-9a-f]{40}$ ]] || fail "release manifest is missing a valid RELEASE_CANDIDATE_SHA"
  validate_digest_ref API_IMAGE "$api"
  validate_digest_ref WEB_IMAGE "$web"
  validate_digest_ref WEB_TOOLS_IMAGE "$web_tools"
  validate_digest_ref AGENT_RUNTIME_IMAGE "$agent"
  validate_digest_ref EMAIL_RELAY_IMAGE "$email_relay"
}

validate_alert_token() {
  local name="$1" value="$2"
  [ -n "$value" ] && [[ "$value" != __OWNER_* ]] \
    || fail "$name must be configured (placeholder/empty values are refused)"
  if [[ "$value" == *[[:space:]]* || "$value" == *\"* || "$value" == *\\* || "$value" == *'$'* ]]; then
    fail "$name must be single-line without whitespace, double quotes, backslash, or dollar sign"
  fi
}

validate_r2_endpoint() {
  local name="$1" value="$2" allow_loopback_http="${3:-0}"
  [[ -n "$value" && "$value" != __OWNER_* ]] \
    || fail "$name must be configured (placeholder/empty values are refused)"
  [[ "$value" != *[[:space:]]* ]] || fail "$name must not contain whitespace"
  local scheme host port rest
  case "$value" in
    https://*) scheme=https; rest="${value#https://}" ;;
    http://*) scheme=http; rest="${value#http://}" ;;
    *) fail "$name must be an absolute URL without path, query, or fragment" ;;
  esac
  [[ "$rest" == */ ]] && rest="${rest%/}"
  [[ "$rest" != */* && "$rest" != *\?* && "$rest" != *\#* && "$rest" != *@* ]] \
    || fail "$name must be an absolute URL without path, query, or fragment"
  if [[ "$rest" == *:* ]]; then
    host="${rest%:*}"
    port="${rest##*:}"
    [[ "$port" =~ ^[0-9]{1,5}$ ]] && [ "$port" -ge 1 ] && [ "$port" -le 65535 ] \
      || fail "$name port is invalid"
  else
    host="$rest"
  fi
  [[ "$host" =~ ^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$ && "$host" != *..* ]] \
    || fail "$name host is invalid"
  if [ "$scheme" = "http" ]; then
    [ "$allow_loopback_http" = "1" ] || fail "$name must use https"
    [[ "$host" == "localhost" || "$host" =~ ^127\.[0-9]+\.[0-9]+\.[0-9]+$ ]] \
      || fail "$name must use https unless the host is loopback for a local test"
  fi
}

is_ipv4_literal() {
  local value="$1" octet
  [[ "$value" =~ ^([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})$ ]] || return 1
  local -a octets=("${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}" "${BASH_REMATCH[4]}")
  for octet in "${octets[@]}"; do
    case "$octet" in
      0|[1-9]|[1-9][0-9]|[1-9][0-9][0-9]) ;;
      *) return 1 ;;
    esac
    (( 10#$octet <= 255 )) || return 1
  done
  return 0
}

validate_r2_bucket() {
  local name="$1" value="$2"
  [[ -n "$value" && "$value" != __OWNER_* ]] \
    || fail "$name must be configured (placeholder/empty values are refused)"
  [[ "$value" =~ ^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$ && "$value" != *..* ]] \
    || fail "$name must be a valid S3 bucket name"
  if is_ipv4_literal "$value"; then
    fail "$name must be a valid S3 bucket name (IPv4 literals are refused)"
  fi
  return 0
}

validate_r2_bucket_separation() {
  local knowledge_bucket="$1" backup_bucket="$2"
  [[ -n "$knowledge_bucket" ]] \
    || fail "KNOWLEDGE_R2_BUCKET must be configured when KNOWLEDGE_STORAGE_DRIVER=r2"
  [[ -n "$backup_bucket" ]] || fail "BACKUP_R2_BUCKET must be configured"
  if [ "$backup_bucket" = "$knowledge_bucket" ]; then
    fail "BACKUP_R2_BUCKET must be separate from KNOWLEDGE_R2_BUCKET when KNOWLEDGE_STORAGE_DRIVER=r2"
  fi
  return 0
}

validate_r2_prefix() {
  local name="$1" value="$2" allow_empty="${3:-0}"
  if [ -z "$value" ]; then
    [ "$allow_empty" = "1" ] || fail "$name must be configured (placeholder/empty values are refused)"
    return 0
  fi
  [[ "$value" != __OWNER_* ]] || fail "$name must be configured (placeholder values are refused)"
  [ "${#value}" -le 512 ] || fail "$name is too long"
  [[ "$value" =~ ^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$ ]] \
    || fail "$name must be relative path segments without traversal"
  local segment
  local IFS='/'
  for segment in $value; do
    [ "$segment" != "." ] && [ "$segment" != ".." ] \
      || fail "$name must be relative path segments without traversal"
  done
}

validate_r2_region() {
  local name="$1" value="$2"
  [[ -n "$value" && "$value" != __OWNER_* && "$value" =~ ^[A-Za-z0-9-]{1,64}$ ]] \
    || fail "$name must be a valid region name"
}

validate_r2_credential() {
  local name="$1" value="$2"
  [[ -n "$value" && "$value" != __OWNER_* ]] \
    || fail "$name must be configured (placeholder/empty values are refused)"
  [[ "$value" != *$'\r'* && "$value" != *$'\n'* ]] \
    || fail "$name must be single-line"
}

validate_knowledge_storage_env() {
  local file="$1"
  local allow_loopback_http="${2:-0}"
  local driver endpoint bucket prefix region access secret
  driver="$(env_value "$file" KNOWLEDGE_STORAGE_DRIVER)"
  [ -n "$driver" ] || driver="fs"
  case "$driver" in
    fs) return 0 ;;
    r2) ;;
    *) fail "KNOWLEDGE_STORAGE_DRIVER must be fs or r2" ;;
  esac
  endpoint="$(env_value "$file" KNOWLEDGE_R2_ENDPOINT)"
  bucket="$(env_value "$file" KNOWLEDGE_R2_BUCKET)"
  prefix="$(env_value "$file" KNOWLEDGE_R2_PREFIX)"
  region="$(env_value "$file" KNOWLEDGE_R2_REGION)"
  access="$(env_value "$file" KNOWLEDGE_R2_ACCESS_KEY_ID)"
  secret="$(env_value "$file" KNOWLEDGE_R2_SECRET_ACCESS_KEY)"
  validate_r2_endpoint KNOWLEDGE_R2_ENDPOINT "$endpoint" "$allow_loopback_http"
  validate_r2_bucket KNOWLEDGE_R2_BUCKET "$bucket"
  validate_r2_prefix KNOWLEDGE_R2_PREFIX "$prefix" 0
  validate_r2_region KNOWLEDGE_R2_REGION "$region"
  validate_r2_credential KNOWLEDGE_R2_ACCESS_KEY_ID "$access"
  validate_r2_credential KNOWLEDGE_R2_SECRET_ACCESS_KEY "$secret"
}

validate_alert_contract() {
  local file="$1" oncall host port from to username password require_tls
  oncall="$(env_value "$file" ALERT_ONCALL_NAME)"
  host="$(env_value "$file" ALERT_SMTP_HOST)"
  port="$(env_value "$file" ALERT_SMTP_PORT)"
  from="$(env_value "$file" ALERT_SMTP_FROM)"
  to="$(env_value "$file" ALERT_SMTP_TO)"
  username="$(env_value "$file" ALERT_SMTP_USERNAME)"
  password="$(env_value "$file" ALERT_SMTP_PASSWORD)"
  require_tls="$(env_value "$file" ALERT_SMTP_REQUIRE_TLS)"

  [[ "$oncall" =~ ^[A-Za-z0-9._-]{1,64}$ && "$oncall" != __OWNER_* ]] \
    || fail "ALERT_ONCALL_NAME must be a configured simple on-call slug"
  case "$host" in
    ''|__OWNER_*|.*|*..*|*.|*[!A-Za-z0-9._-]*)
      fail "ALERT_SMTP_HOST must be a configured hostname or IPv4 address without scheme/port" ;;
  esac
  [[ "$port" =~ ^[1-9][0-9]{0,4}$ ]] && [ "$port" -ge 1 ] && [ "$port" -le 65535 ] \
    || fail "ALERT_SMTP_PORT must be a configured TCP port between 1 and 65535"
  [ "$host" = "smtp.gmail.com" ] \
    || fail "ALERT_SMTP_HOST must be smtp.gmail.com (shared with the permanent Gmail email relay)"
  [ "$port" = "587" ] \
    || fail "ALERT_SMTP_PORT must be 587 (STARTTLS; shared with the permanent Gmail email relay)"
  [[ "$from" =~ ^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$ && "$from" != __OWNER_* ]] \
    || fail "ALERT_SMTP_FROM must be a configured bare email address"
  [[ "$to" =~ ^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$ && "$to" != __OWNER_* ]] \
    || fail "ALERT_SMTP_TO must be a configured bare email address"
  validate_alert_token ALERT_SMTP_USERNAME "$username"
  validate_alert_token ALERT_SMTP_PASSWORD "$password"
  [[ "$require_tls" == "true" ]] \
    || fail "ALERT_SMTP_REQUIRE_TLS must be true (STARTTLS is required; insecure SMTP is refused)"
}

validate_email_webhook_env() {
  local file="$1" url secret from
  url="$(env_value "$file" AUTH_EMAIL_WEBHOOK_URL)"
  secret="$(env_value "$file" AUTH_EMAIL_WEBHOOK_SECRET)"
  from="$(env_value "$file" AUTH_EMAIL_FROM)"
  [[ -n "$url" && "$url" != __OWNER_* ]] || fail "AUTH_EMAIL_WEBHOOK_URL must be configured"
  [[ "$url" =~ ^https://[^[:space:]/?#]+(/[^[:space:]?#]*)?$ ]] \
    || fail "AUTH_EMAIL_WEBHOOK_URL must be an absolute https URL without query or fragment"
  [[ -n "$secret" && "$secret" != __OWNER_* ]] || fail "AUTH_EMAIL_WEBHOOK_SECRET must be configured"
  [ "${#secret}" -ge 32 ] || fail "AUTH_EMAIL_WEBHOOK_SECRET must be at least 32 characters"
  [[ "$secret" != *[[:space:]]* ]] || fail "AUTH_EMAIL_WEBHOOK_SECRET must not contain whitespace"
  [[ "$from" =~ ^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$ && "$from" != __OWNER_* ]] \
    || fail "AUTH_EMAIL_FROM must be a configured bare email address"
}

# Legacy host WAHA preservation contract. WAHA_LEGACY_HOSTNAME is required and
# must be a distinct lowercase DNS hostname (no scheme/port/path); the Caddy
# proxy block fails closed without it. LEGACY_WAHA_CONTAINER is a non-secret
# container name with the safe default `waha`; deploy preflight still verifies
# that container exists/runs/publishes loopback-only 127.0.0.1:3000 before any
# ingress change, so a missing legacy WAHA fails closed.
validate_legacy_waha_env() {
  local file="$1" hostname container prod_hostname
  prod_hostname="$(env_value "$file" PRODUCTION_HOSTNAME)"
  hostname="$(env_value "$file" WAHA_LEGACY_HOSTNAME)"
  container="$(env_value "$file" LEGACY_WAHA_CONTAINER)"
  [ -n "$container" ] || container="waha"
  [[ -n "$hostname" && "$hostname" != __OWNER_* ]] \
    || fail "WAHA_LEGACY_HOSTNAME must be configured (placeholder/empty values are refused)"
  [ "${#hostname}" -le 253 ] || fail "WAHA_LEGACY_HOSTNAME is too long"
  [[ "$hostname" =~ ^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$ ]] \
    || fail "WAHA_LEGACY_HOSTNAME must be a lowercase DNS hostname without scheme, port, path, or underscore"
  [[ "$hostname" != *..* ]] || fail "WAHA_LEGACY_HOSTNAME is invalid"
  if [ -n "$prod_hostname" ] && [ "$hostname" = "$prod_hostname" ]; then
    fail "WAHA_LEGACY_HOSTNAME must be distinct from PRODUCTION_HOSTNAME"
  fi
  [[ "$container" != __OWNER_* ]] \
    || fail "LEGACY_WAHA_CONTAINER must be configured (placeholder values are refused)"
  [[ "$container" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]] \
    || fail "LEGACY_WAHA_CONTAINER must be a valid Docker container name"
}

validate_base_env() {
  local file="$1"
  [[ -f "$file" && -r "$file" ]] || fail "production base env file is not readable"
  local key value
  for key in CADDY_IMAGE POSTGRES_IMAGE REDIS_IMAGE WAHA_IMAGE \
    PROMETHEUS_IMAGE ALERTMANAGER_IMAGE NODE_EXPORTER_IMAGE BLACKBOX_EXPORTER_IMAGE; do
    value="$(env_value "$file" "$key")"
    validate_digest_ref "$key" "$value"
  done
  validate_alert_contract "$file"
  validate_email_webhook_env "$file"
  validate_legacy_waha_env "$file"
  validate_knowledge_storage_env "$file"
}

render_merged_env() {
  local base="$1" manifest="$2" out="$3"
  grep -Ev '^(RELEASE_CANDIDATE_SHA|API_IMAGE|WEB_IMAGE|WEB_TOOLS_IMAGE|AGENT_RUNTIME_IMAGE|EMAIL_RELAY_IMAGE)=' "$base" > "$out" || true
  cat "$manifest" >> "$out"
  chmod 600 "$out"
}

compose_in_dir() {
  local deploy_dir="$1" env_file="$2"
  shift 2
  local compose_args=(-f docker-compose.yml)
  local driver
  driver="$(env_value "$env_file" KNOWLEDGE_STORAGE_DRIVER)"
  if [ "${driver:-fs}" = "r2" ]; then
    [[ -f "$deploy_dir/docker-compose.r2.yml" ]] \
      || fail "R2 compose overlay is missing from deploy directory"
    compose_args+=(-f docker-compose.r2.yml)
  fi
  (
    cd "$deploy_dir"
    docker compose "${compose_args[@]}" --env-file "$env_file" "$@"
  )
}

# ---------------------------------------------------------------------------
# Host ingress cutover (host nginx <-> Compose Caddy proxy).
#
# The production Compose `proxy` publishes host 80/443, so host nginx must
# release those ports before Caddy can bind them. Only the host nginx service
# is managed here: its prior active/enabled state is recorded, it is stopped
# and disabled immediately before the proxy starts, and restored if the deploy
# fails before Caddy owns 80/443. Host nginx is never started when 80/443 are
# already bound by something else (the Compose proxy). The legacy host WAHA
# container is never stopped, recreated, or reconfigured; only its
# non-persistent edge-network attachment (alias `legacy-waha`) is managed by the
# preflight/restore helpers below so Caddy can reach it after the cutover.

INGRESS_CUTOVER_ARMED=0
INGRESS_NGINX_WAS_ACTIVE=""
INGRESS_NGINX_WAS_ENABLED=""

host_privileged() {
  if [ "$(id -u)" = "0" ]; then
    "$@"
  else
    sudo -n "$@"
  fi
}

host_nginx_unit_present() {
  command -v systemctl >/dev/null 2>&1 || return 1
  host_privileged systemctl cat nginx.service >/dev/null 2>&1
}

host_nginx_state() {
  local active enabled
  active="$(host_privileged systemctl is-active nginx 2>/dev/null || true)"
  enabled="$(host_privileged systemctl is-enabled nginx 2>/dev/null || true)"
  printf '%s %s\n' "${active:-unknown}" "${enabled:-unknown}"
}

# Prints the host ports among 80/443 that have a TCP listener, space separated.
# Prints "unknown" when socket inspection is unavailable (fail closed).
host_ports_in_use() {
  local port
  command -v ss >/dev/null 2>&1 || { printf 'unknown '; return 0; }
  for port in 80 443; do
    if ss -ltn 2>/dev/null | awk -v suffix=":${port}" '
      NR > 1 { for (i = 1; i <= NF; i++) if ($i ~ (suffix "$")) found = 1 }
      END { exit(found ? 0 : 1) }
    '; then
      printf '%s ' "$port"
    fi
  done
}

host_ports_summary() {
  host_ports_in_use | xargs 2>/dev/null || true
}

# Legacy host WAHA preservation during the host nginx -> Compose Caddy cutover.
#
# The existing legacy WAHA container (PRODUCTION_PROJECT-independent, publishes
# only 127.0.0.1:3000) keeps its env, volumes, session, and configuration
# untouched. A Compose proxy container cannot reach a host loopback-only
# listener via host.docker.internal (the edge gateway is not host loopback), so
# the deploy attaches that container non-persistently to the Compose edge
# network under the unique alias `legacy-waha` and verifies DNS + /ping + the
# upstream's own auth enforcement from the edge network path Caddy uses before
# host nginx is stopped. The attachment uses an explicit static edge address
# outside the Compose service pins (.2-.6), so Docker cannot hand the legacy
# container a dynamic address that collides with proxy's required .2. The attach
# is idempotent and is disconnected only when a failed cutover restores host
# nginx and this deploy created the attachment. `waha` itself is never used as
# an upstream alias because the production Compose `waha` service already owns
# that name on the edge network (only whatsapp-worker resolves it, from backend).

LEGACY_WAHA_ALIAS="legacy-waha"
LEGACY_WAHA_HTTP_PORT="3000"
LEGACY_WAHA_ATTACHED=0
LEGACY_WAHA_CUTOVER_ACTIVE=0
LEGACY_WAHA_CONTAINER_NAME=""
LEGACY_WAHA_EDGE_NETWORK=""
# Fixed production edge contract (mirrored by validate-production.sh). The
# legacy WAHA address must stay outside the network/gateway/broadcast addresses
# and the Compose static pins (.2-.6).
LEGACY_WAHA_EDGE_SUBNET="172.30.0.0/24"
LEGACY_WAHA_EDGE_GATEWAY="172.30.0.1"
LEGACY_WAHA_EDGE_IP="172.30.0.10"
LEGACY_WAHA_EDGE_RESERVED_IPS="172.30.0.1 172.30.0.2 172.30.0.3 172.30.0.4 172.30.0.5 172.30.0.6"

legacy_waha_ipv4_to_int() {
  local ip="$1" a b c d
  [[ "$ip" =~ ^([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})\.([0-9]{1,3})$ ]] || return 1
  a="${BASH_REMATCH[1]}"
  b="${BASH_REMATCH[2]}"
  c="${BASH_REMATCH[3]}"
  d="${BASH_REMATCH[4]}"
  (( 10#$a <= 255 && 10#$b <= 255 && 10#$c <= 255 && 10#$d <= 255 )) || return 1
  printf '%d\n' "$(( (10#$a << 24) | (10#$b << 16) | (10#$c << 8) | 10#$d ))"
}

# True only for a usable host address inside the fixed edge /24 that is not a
# reserved Compose/gateway address.
legacy_waha_valid_edge_address() {
  local ip="$1" base prefix net ipnum reserved
  [[ "$LEGACY_WAHA_EDGE_SUBNET" =~ ^([0-9.]+)/([0-9]+)$ ]] || return 1
  base="${BASH_REMATCH[1]}"
  prefix="${BASH_REMATCH[2]}"
  [ "$prefix" = "24" ] || return 1
  net="$(legacy_waha_ipv4_to_int "$base")" || return 1
  ipnum="$(legacy_waha_ipv4_to_int "$ip")" || return 1
  (( ipnum >= net + 1 && ipnum <= net + 254 )) || return 1
  for reserved in $LEGACY_WAHA_EDGE_RESERVED_IPS; do
    [ "$ip" != "$reserved" ] || return 1
  done
  return 0
}

# Node probe run inside the running edge-network `web` container through
# `docker compose exec`. It checks that the unique alias resolves only to the
# attached legacy container's edge address, WAHA /ping returns 200, and
# unauthenticated `/` and `/dashboard` stay non-public (401/403/404). Output is
# limited to fixed codes; no response body, address, or credential is printed.
LEGACY_WAHA_PROBE_JS='
const dns = require("dns");
const [expectedIp, alias, port] = process.argv.slice(1);
(async () => {
  const addrs = await dns.promises.lookup(alias, { all: true });
  const ips = [...new Set(addrs.filter((a) => a.family === 4).map((a) => a.address))];
  if (ips.length !== 1 || ips[0] !== expectedIp) {
    console.error("legacy_waha_probe=dns_mismatch");
    process.exit(10);
  }
  const base = "http://" + alias + ":" + port;
  const get = (path) => fetch(base + path, { redirect: "manual", signal: AbortSignal.timeout(5000) });
  const ping = await get("/ping");
  if (ping.status !== 200) {
    console.error("legacy_waha_probe=ping_status_" + ping.status);
    process.exit(11);
  }
  for (const path of ["/", "/dashboard"]) {
    const res = await get(path);
    if (![401, 403, 404].includes(res.status)) {
      console.error("legacy_waha_probe=unprotected_" + path.replace(/\//g, "_"));
      process.exit(12);
    }
  }
  console.log("legacy_waha_probe=ok");
})().catch(() => {
  console.error("legacy_waha_probe=request_failed");
  process.exit(13);
});
'

legacy_waha_detach() {
  if [ "$LEGACY_WAHA_ATTACHED" != "1" ]; then
    echo "legacy_waha_detach=not_attached_by_deploy"
    return 0
  fi
  if docker network disconnect "$LEGACY_WAHA_EDGE_NETWORK" "$LEGACY_WAHA_CONTAINER_NAME" >/dev/null 2>&1; then
    LEGACY_WAHA_ATTACHED=0
    echo "legacy_waha_detach=disconnected"
    return 0
  fi
  echo "legacy_waha_detach=disconnect_failed" >&2
  return 1
}

# Fail-closed preflight that runs after phase 1 (edge network and `web` are up)
# and before host nginx is stopped. Verifies the legacy container identity/
# state/binding, idempotently attaches it to the edge network, and probes the
# exact route Caddy will use. Any failure leaves host nginx untouched.
legacy_waha_preflight() {
  local deploy_dir="$1" env_file="$2"
  local project container network info status health label_project binding attached_ip alias_present
  local network_info net_subnet net_gateway container_id conflicting_occupant
  LEGACY_WAHA_ATTACHED=0
  project="$(env_value "$env_file" PRODUCTION_PROJECT)"
  container="$(env_value "$env_file" LEGACY_WAHA_CONTAINER)"
  [ -n "$container" ] || container="waha"
  [[ "$project" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]] \
    || { echo "legacy_waha_preflight=invalid_production_project" >&2; return 1; }
  [[ "$container" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]] \
    || { echo "legacy_waha_preflight=invalid_container_name" >&2; return 1; }
  network="${project}-edge"
  LEGACY_WAHA_CONTAINER_NAME="$container"
  LEGACY_WAHA_EDGE_NETWORK="$network"

  info="$(docker inspect "$container" 2>/dev/null)" \
    || { echo "legacy_waha_preflight=container_missing" >&2; return 1; }
  container_id="$(jq -r '.[0].Id // ""' <<<"$info" 2>/dev/null || true)"
  status="$(jq -r '.[0].State.Status // ""' <<<"$info" 2>/dev/null || true)"
  [ "$status" = "running" ] \
    || { echo "legacy_waha_preflight=container_not_running" >&2; return 1; }
  health="$(jq -r '.[0].State.Health.Status // ""' <<<"$info" 2>/dev/null || true)"
  if [ -n "$health" ] && [ "$health" != "healthy" ]; then
    echo "legacy_waha_preflight=container_not_healthy" >&2
    return 1
  fi
  label_project="$(jq -r '.[0].Config.Labels["com.docker.compose.project"] // ""' <<<"$info" 2>/dev/null || true)"
  if [ "$label_project" = "$project" ]; then
    echo "legacy_waha_preflight=container_in_production_project" >&2
    return 1
  fi
  binding="$(jq -r '.[0].HostConfig.PortBindings["3000/tcp"][]? | ((.HostIp // "") + ":" + (.HostPort // ""))' <<<"$info" 2>/dev/null || true)"
  if [ "$(printf '%s\n' "$binding" | grep -Fxc '127.0.0.1:3000' || true)" != "1" ] \
    || [ "$(printf '%s\n' "$binding" | grep -c . || true)" != "1" ]; then
    echo "legacy_waha_preflight=unexpected_loopback_binding" >&2
    return 1
  fi
  network_info="$(docker network inspect "$network" 2>/dev/null)" \
    || { echo "legacy_waha_preflight=edge_network_missing" >&2; return 1; }
  net_subnet="$(jq -r '.[0].IPAM.Config[0].Subnet // ""' <<<"$network_info" 2>/dev/null || true)"
  net_gateway="$(jq -r '.[0].IPAM.Config[0].Gateway // ""' <<<"$network_info" 2>/dev/null || true)"
  # Docker omits IPAM.Config[].Gateway for the default first-host gateway when
  # the network is created from a subnet-only Compose definition (production).
  # An explicitly configured different gateway is always reported and rejected.
  if [ "$net_subnet" != "$LEGACY_WAHA_EDGE_SUBNET" ] \
    || { [ -n "$net_gateway" ] && [ "$net_gateway" != "$LEGACY_WAHA_EDGE_GATEWAY" ]; }; then
    echo "legacy_waha_preflight=edge_network_unexpected" >&2
    return 1
  fi
  if ! legacy_waha_valid_edge_address "$LEGACY_WAHA_EDGE_IP"; then
    echo "legacy_waha_preflight=legacy_edge_address_invalid" >&2
    return 1
  fi
  # Any other endpoint holding the chosen legacy address (or unreadable
  # network inspect output) fails closed before the attach is attempted.
  conflicting_occupant="$(jq -r --arg ip "$LEGACY_WAHA_EDGE_IP" --arg cid "$container_id" '
    [ (.[0].Containers // {}) | to_entries[]
      | select((((.value.IPv4Address // "") | sub("/.*$"; "")) == $ip) and (.key != $cid))
    ] | length > 0
  ' <<<"$network_info" 2>/dev/null || true)"
  if [ "$conflicting_occupant" != "false" ]; then
    echo "legacy_waha_preflight=edge_address_conflict" >&2
    return 1
  fi
  attached_ip="$(jq -r --arg net "$network" '.[0].NetworkSettings.Networks[$net].IPAddress // ""' <<<"$info" 2>/dev/null || true)"
  if [ -n "$attached_ip" ]; then
    # A pre-existing attachment that is not on the deterministic legacy address
    # (for example a reserved/dynamic .2 allocation) is never detached by this
    # deploy: fail closed and let the operator clean it up explicitly.
    if [ "$attached_ip" != "$LEGACY_WAHA_EDGE_IP" ]; then
      echo "legacy_waha_preflight=edge_attachment_conflict" >&2
      return 1
    fi
    alias_present="$(jq -r --arg net "$network" --arg alias "$LEGACY_WAHA_ALIAS" \
      '((.[0].NetworkSettings.Networks[$net].Aliases // []) | index($alias)) != null' <<<"$info" 2>/dev/null || true)"
    [ "$alias_present" = "true" ] \
      || { echo "legacy_waha_preflight=edge_alias_missing" >&2; return 1; }
    echo "legacy_waha_attach=already_attached"
  else
    if ! docker network connect --alias "$LEGACY_WAHA_ALIAS" --ip "$LEGACY_WAHA_EDGE_IP" \
        "$network" "$container" >/dev/null 2>&1; then
      echo "legacy_waha_preflight=edge_attach_failed" >&2
      return 1
    fi
    LEGACY_WAHA_ATTACHED=1
    echo "legacy_waha_attach=attached"
    info="$(docker inspect "$container" 2>/dev/null)" \
      || { echo "legacy_waha_preflight=container_inspect_failed" >&2; legacy_waha_detach || true; return 1; }
    attached_ip="$(jq -r --arg net "$network" '.[0].NetworkSettings.Networks[$net].IPAddress // ""' <<<"$info" 2>/dev/null || true)"
    alias_present="$(jq -r --arg net "$network" --arg alias "$LEGACY_WAHA_ALIAS" \
      '((.[0].NetworkSettings.Networks[$net].Aliases // []) | index($alias)) != null' <<<"$info" 2>/dev/null || true)"
    if [ "$attached_ip" != "$LEGACY_WAHA_EDGE_IP" ] || [ "$alias_present" != "true" ]; then
      echo "legacy_waha_preflight=edge_attach_verification_failed" >&2
      legacy_waha_detach || true
      return 1
    fi
  fi
  if ! compose_in_dir "$deploy_dir" "$env_file" exec -T web node -e "$LEGACY_WAHA_PROBE_JS" \
      "$attached_ip" "$LEGACY_WAHA_ALIAS" "$LEGACY_WAHA_HTTP_PORT" >/dev/null 2>&1; then
    echo "legacy_waha_preflight=upstream_unreachable_or_unsafe" >&2
    legacy_waha_detach || true
    return 1
  fi
  echo "legacy_waha_preflight=ok"
  return 0
}

# Stop and disable host nginx so the Compose proxy can bind 80/443. No-op when
# no host nginx unit exists or when nginx is not active (an active Compose
# proxy already owns the ports). Sets INGRESS_CUTOVER_ARMED when nginx was
# changed, so ingress_cutover_restore (or ingress_cutover_commit) finishes it.
ingress_cutover_prepare() {
  INGRESS_CUTOVER_ARMED=0
  INGRESS_NGINX_WAS_ACTIVE=""
  INGRESS_NGINX_WAS_ENABLED=""
  if ! host_nginx_unit_present; then
    echo "ingress_cutover=no_host_nginx"
    return 0
  fi
  local active enabled
  read -r active enabled <<<"$(host_nginx_state)"
  INGRESS_NGINX_WAS_ACTIVE="$active"
  INGRESS_NGINX_WAS_ENABLED="$enabled"
  echo "ingress_host_nginx_before=${active}/${enabled}"
  if [ "$active" != "active" ]; then
    echo "ingress_cutover=host_nginx_not_active"
    return 0
  fi
  if ! command -v ss >/dev/null 2>&1; then
    echo "ingress_cutover=ss_unavailable" >&2
    return 1
  fi
  if ! host_privileged systemctl stop nginx >/dev/null 2>&1; then
    echo "ingress_cutover=host_nginx_stop_failed" >&2
    return 1
  fi
  INGRESS_CUTOVER_ARMED=1
  if [ "$enabled" = "enabled" ]; then
    if ! host_privileged systemctl disable nginx >/dev/null 2>&1; then
      echo "ingress_cutover=host_nginx_disable_failed" >&2
      ingress_cutover_restore || true
      return 1
    fi
  fi
  if [ -n "$(host_ports_in_use)" ]; then
    echo "ingress_cutover=ports_still_bound_after_nginx_stop ports=$(host_ports_summary)" >&2
    ingress_cutover_restore || true
    return 1
  fi
  echo "ingress_cutover=host_nginx_stopped_disabled"
  return 0
}

# Confirm the Compose proxy really bound 80/443 before leaving host nginx
# stopped/disabled. Otherwise restore host nginx so ingress is not left down.
ingress_cutover_commit() {
  if [ "$INGRESS_CUTOVER_ARMED" != "1" ]; then
    # No host nginx was stopped (already cut over or no unit present), but the
    # proxy started; the legacy WAHA attachment is now owned by Caddy ingress.
    LEGACY_WAHA_CUTOVER_ACTIVE=1
    echo "ingress_after=unchanged"
    return 0
  fi
  local ports
  ports="$(host_ports_summary)"
  if [ "$ports" != "80 443" ]; then
    echo "ingress_commit_failed=ports_not_bound ports=${ports:-none}" >&2
    ingress_cutover_restore || true
    return 1
  fi
  INGRESS_CUTOVER_ARMED=0
  LEGACY_WAHA_CUTOVER_ACTIVE=1
  echo "ingress_after=compose_proxy"
  return 0
}

# Restore the recorded host nginx active/enabled state after a failed deploy.
# Never starts nginx while any of 80/443 is already bound (Compose proxy).
ingress_cutover_restore() {
  if [ "$INGRESS_CUTOVER_ARMED" != "1" ]; then
    return 0
  fi
  INGRESS_CUTOVER_ARMED=0
  local busy failed=0
  busy="$(host_ports_summary)"
  if [ -n "$busy" ]; then
    echo "ingress_restore=skipped reason=ports_still_bound ports=$busy"
    return 0
  fi
  if [ "$INGRESS_NGINX_WAS_ENABLED" = "enabled" ]; then
    host_privileged systemctl enable nginx >/dev/null 2>&1 || failed=1
  fi
  if [ "$INGRESS_NGINX_WAS_ACTIVE" = "active" ]; then
    host_privileged systemctl start nginx >/dev/null 2>&1 || failed=1
  fi
  if [ "$failed" = "0" ]; then
    echo "ingress_restore=host_nginx_restored"
  else
    echo "ingress_restore=host_nginx_restore_failed" >&2
  fi
  # Host nginx owns the cutover again, so undo any legacy WAHA edge attachment
  # made by this deploy. When ports stay bound by a Compose proxy this restore
  # is skipped above and the attachment is left for the active proxy path.
  if [ "$LEGACY_WAHA_ATTACHED" = "1" ]; then
    legacy_waha_detach || true
  fi
  [ "$failed" = "0" ]
}

# Services started before the public proxy cutover: every non-profile service
# except `proxy`. The rendered service set is pinned by validate-production.sh.
release_non_proxy_services() {
  local deploy_dir="$1" env_file="$2" services
  services="$(compose_in_dir "$deploy_dir" "$env_file" config --services | grep -vx 'proxy' | sort)" || return 1
  [ -n "$services" ] || return 1
  printf '%s\n' "$services"
}

apply_release() {
  local deploy_dir="$1" base_env="$2" manifest="$3" merged="$4"
  LEGACY_WAHA_CUTOVER_ACTIVE=0
  validate_release_manifest "$manifest"
  render_merged_env "$base_env" "$manifest" "$merged"
  validate_knowledge_storage_env "$merged"
  compose_in_dir "$deploy_dir" "$merged" config --quiet >/dev/null
  compose_in_dir "$deploy_dir" "$merged" pull >/dev/null

  # Phase 1: start every service except the public proxy while current ingress
  # keeps serving. Failure here (migrations, unhealthy API/workers) leaves host
  # ingress untouched because nginx/proxy was never stopped.
  local services
  services="$(release_non_proxy_services "$deploy_dir" "$merged")" || {
    echo "compose_up=service_list_failed" >&2
    return 1
  }
  if ! compose_in_dir "$deploy_dir" "$merged" up -d --wait --wait-timeout 600 $services; then
    echo "compose_up=non_proxy_services_failed" >&2
    return 1
  fi

  # Phase 1b: preserve the legacy host WAHA hostname through Caddy. Host nginx
  # is still active here; any failure aborts before the cutover and reverts the
  # non-persistent edge attachment.
  if ! legacy_waha_preflight "$deploy_dir" "$merged"; then
    echo "legacy_waha_preflight=cutover_aborted" >&2
    return 1
  fi

  # Phase 2: cut host ingress over, then start only the proxy. Host nginx is
  # stopped/disabled immediately before the proxy can bind 80/443. Any failure
  # before Caddy owns both ports restores host nginx (also via the caller EXIT
  # trap) so public ingress is never left down.
  if ! ingress_cutover_prepare; then
    if [ "$LEGACY_WAHA_ATTACHED" = "1" ]; then
      legacy_waha_detach || true
    fi
    return 1
  fi
  if ! compose_in_dir "$deploy_dir" "$merged" up -d --wait --wait-timeout 600 proxy; then
    echo "compose_up=proxy_failed" >&2
    ingress_cutover_restore || true
    return 1
  fi
  ingress_cutover_commit || return 1
  return 0
}

prepare_deploy_paths() {
  local deploy_dir="$1" rel
  [[ -n "$deploy_dir" ]] || fail "PRODUCTION_DEPLOY_DIR is required"
  [[ "$deploy_dir" == /* ]] || fail "PRODUCTION_DEPLOY_DIR must be an absolute path"
  [[ -d "$deploy_dir" ]] || fail "production deploy directory does not exist"
  [[ -f "$deploy_dir/docker-compose.yml" ]] || fail "production compose file is missing from deploy directory"
  [[ -f "$deploy_dir/docker-compose.r2.yml" ]] || fail "production R2 compose overlay is missing from deploy directory"
  [[ -f "$deploy_dir/Caddyfile" ]] || fail "production Caddyfile is missing from deploy directory"
  for rel in \
    observability/prometheus.yml \
    observability/alerts.yml \
    observability/blackbox.yml.tmpl \
    observability/alertmanager.yml.tmpl \
    observability/render-template.sh \
    scripts/observability/backup-metrics-lib.sh \
    scripts/observability/backup-failure-hook.sh \
    scripts/observability/backup-with-metrics.sh \
    scripts/observability/alert-test-lib.sh \
    scripts/observability/scan-logs.sh \
    scripts/observability/test-alert.sh; do
    [[ -f "$deploy_dir/$rel" ]] || fail "production observability file is missing from deploy directory: $rel"
  done
  install -d -m 700 "$deploy_dir/releases" "$deploy_dir/observability" "$deploy_dir/scripts/observability"
  install -d -m 755 "$deploy_dir/observability/textfile"
  chmod 755 "$deploy_dir/observability/textfile" || fail "cannot secure observability textfile directory"
}
