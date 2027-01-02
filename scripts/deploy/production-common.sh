#!/usr/bin/env bash
# Shared helpers for production release application and rollback.
# Never prints environment values or secrets.

PRODUCTION_COMMON_FILE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/production-common.sh"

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
      RELEASE_CANDIDATE_SHA=*|API_IMAGE=*|WEB_IMAGE=*|WEB_TOOLS_IMAGE=*|AGENT_RUNTIME_IMAGE=*|EMAIL_RELAY_IMAGE=*|OCR_WORKER_IMAGE=*) ;;
      *) fail "release manifest contains unexpected key" ;;
    esac
    key="${line%%=*}"
    if [[ "$key" == "RELEASE_CANDIDATE_SHA" ]]; then
      [[ "${line#*=}" =~ ^[0-9a-f]{40}$ ]] || fail "RELEASE_CANDIDATE_SHA must be 40 lowercase hex characters"
    fi
  done < "$file"
  local sha api web web_tools agent email_relay ocr_worker
  sha="$(env_value "$file" RELEASE_CANDIDATE_SHA)"
  api="$(env_value "$file" API_IMAGE)"
  web="$(env_value "$file" WEB_IMAGE)"
  web_tools="$(env_value "$file" WEB_TOOLS_IMAGE)"
  agent="$(env_value "$file" AGENT_RUNTIME_IMAGE)"
  email_relay="$(env_value "$file" EMAIL_RELAY_IMAGE)"
  ocr_worker="$(env_value "$file" OCR_WORKER_IMAGE)"
  [[ "$sha" =~ ^[0-9a-f]{40}$ ]] || fail "release manifest is missing a valid RELEASE_CANDIDATE_SHA"
  validate_digest_ref API_IMAGE "$api"
  validate_digest_ref WEB_IMAGE "$web"
  validate_digest_ref WEB_TOOLS_IMAGE "$web_tools"
  validate_digest_ref AGENT_RUNTIME_IMAGE "$agent"
  validate_digest_ref EMAIL_RELAY_IMAGE "$email_relay"
  # OCR_WORKER_IMAGE is additive for backward rollback compatibility: old
  # manifests (before the OCR worker existed) may omit it while OCR is off.
  # When present it must be an immutable digest; activation requires it.
  if [ -n "$ocr_worker" ]; then
    validate_digest_ref OCR_WORKER_IMAGE "$ocr_worker"
  fi
}

validate_ocr_runtime_manifest() {
  local file="$1" enabled image
  enabled="$(env_value "$file" KNOWLEDGE_OCR_ENABLED)"
  [ -n "$enabled" ] || enabled=false
  if [ "$enabled" = "true" ]; then
    image="$(env_value "$file" OCR_WORKER_IMAGE)"
    [ -n "$image" ] || fail "OCR_WORKER_IMAGE must be configured when KNOWLEDGE_OCR_ENABLED=true"
    validate_digest_ref OCR_WORKER_IMAGE "$image"
  fi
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
    || fail "ALERT_SMTP_HOST must be smtp.gmail.com for Alertmanager email delivery"
  [ "$port" = "587" ] \
    || fail "ALERT_SMTP_PORT must be 587 (STARTTLS) for Alertmanager email delivery"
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
  local file="$1" url secret from resend_api_key
  url="$(env_value "$file" AUTH_EMAIL_WEBHOOK_URL)"
  secret="$(env_value "$file" AUTH_EMAIL_WEBHOOK_SECRET)"
  from="$(env_value "$file" AUTH_EMAIL_FROM)"
  resend_api_key="$(env_value "$file" RESEND_API_KEY)"
  [[ -n "$url" && "$url" != __OWNER_* ]] || fail "AUTH_EMAIL_WEBHOOK_URL must be configured"
  [[ "$url" =~ ^https://[^[:space:]/?#]+(/[^[:space:]?#]*)?$ ]] \
    || fail "AUTH_EMAIL_WEBHOOK_URL must be an absolute https URL without query or fragment"
  [[ -n "$secret" && "$secret" != __OWNER_* ]] || fail "AUTH_EMAIL_WEBHOOK_SECRET must be configured"
  [ "${#secret}" -ge 32 ] || fail "AUTH_EMAIL_WEBHOOK_SECRET must be at least 32 characters"
  [[ "$secret" != *[[:space:]]* ]] || fail "AUTH_EMAIL_WEBHOOK_SECRET must not contain whitespace"
  [[ "$from" =~ ^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$ && "$from" != __OWNER_* ]] \
    || fail "AUTH_EMAIL_FROM must be a configured bare email address (Resend-verified sender domain)"
  validate_alert_token RESEND_API_KEY "$resend_api_key"
  [[ "$resend_api_key" == re_* ]] \
    || fail "RESEND_API_KEY must start with re_"
  [ "${#resend_api_key}" -ge 16 ] \
    || fail "RESEND_API_KEY must be at least 16 characters"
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

# Shared safe WAHA session-name contract (env and rollback state).
waha_session_name_is_safe() {
  local session="$1"
  [[ "$session" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$ ]]
}

# Legacy WAHA wiring contract. The legacy host WAHA container is the single
# canonical WhatsApp endpoint for the app: the worker talks to it over the
# internal backend alias, and its session posts HMAC-signed webhooks to the
# API. All three values are owner-supplied, required, and placeholder-refused so
# a half-configured env can never render a Compose config that silently falls
# back to the retired unpaired Compose WAHA.
validate_legacy_waha_wiring_env() {
  local file="$1" session key secret
  session="$(env_value "$file" WAHA_SESSION)"
  key="$(env_value "$file" WAHA_API_KEY)"
  secret="$(env_value "$file" WAHA_WEBHOOK_SECRET)"
  [[ -n "$session" && "$session" != __OWNER_* ]] \
    || fail "WAHA_SESSION must be configured (placeholder/empty values are refused)"
  waha_session_name_is_safe "$session" \
    || fail "WAHA_SESSION must be a single safe session name (letters, digits, ._-)"
  [[ -n "$key" && "$key" != __OWNER_* ]] \
    || fail "WAHA_API_KEY must be configured (placeholder/empty values are refused)"
  [[ "$key" != *[[:space:]]* ]] \
    || fail "WAHA_API_KEY must not contain whitespace"
  [[ -n "$secret" && "$secret" != __OWNER_* ]] \
    || fail "WAHA_WEBHOOK_SECRET must be configured (placeholder/empty values are refused)"
  [ "${#secret}" -ge 32 ] \
    || fail "WAHA_WEBHOOK_SECRET must be at least 32 characters"
  [[ "$secret" != *[[:space:]]* ]] \
    || fail "WAHA_WEBHOOK_SECRET must not contain whitespace"
}

validate_embedding_base_url() {
  local name="$1" value="$2" scheme rest authority host port path
  [ -z "$value" ] && return 0
  [[ "$value" != *[[:space:]]* ]] || fail "$name must not contain whitespace"
  [[ "$value" != *\"* && "$value" != *"'"* ]] || fail "$name must not contain quote characters"
  [[ "$value" != *\\* ]] || fail "$name must not contain backslashes"
  case "$value" in
    https://*) scheme=https; rest="${value#https://}" ;;
    http://*) scheme=http; rest="${value#http://}" ;;
    *) fail "$name must be an absolute https URL (loopback http only for local tests)" ;;
  esac
  [[ "$rest" != *\?* && "$rest" != *\#* && "$rest" != *@* ]] \
    || fail "$name must not contain query, fragment, or credentials"
  authority="${rest%%/*}"
  path="${rest#"$authority"}"
  [ -n "$authority" ] || fail "$name host is invalid"
  if [[ "$authority" == *:* ]]; then
    host="${authority%:*}"
    port="${authority##*:}"
    [[ "$port" =~ ^[0-9]{1,5}$ ]] && [ "$port" -ge 1 ] && [ "$port" -le 65535 ] \
      || fail "$name port is invalid"
  else
    host="$authority"
  fi
  [[ "$host" =~ ^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$ && "$host" != *..* ]] \
    || fail "$name host is invalid"
  [[ -z "$path" || "$path" =~ ^/[A-Za-z0-9._~/-]*$ ]] \
    || fail "$name path is invalid"
  if [ "$scheme" = "http" ]; then
    if [ "$host" != "localhost" ] && ! [[ "$host" =~ ^127\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
      fail "$name must use https"
    fi
  fi
}

validate_embedding_secret() {
  local name="$1" value="$2"
  [ -z "$value" ] && return 0
  [[ "$value" != __OWNER_* ]] || fail "$name placeholder value is refused"
  [[ "$value" != *\"* && "$value" != *"'"* ]] || fail "$name must not contain quote characters"
  [[ "$value" != *[[:space:]]* ]] || fail "$name must not contain whitespace"
  [[ "$value" != *$'\r'* && "$value" != *$'\n'* ]] || fail "$name must be single-line"
}

validate_embedding_env() {
  local file="$1" enabled eval_live verifier voyage_key voyage_url nw_key nw_url
  enabled="$(env_value "$file" KNOWLEDGE_EMBEDDING_ENABLED)"
  [ -n "$enabled" ] || enabled=false
  case "$enabled" in
    true|false) ;;
    *) fail "KNOWLEDGE_EMBEDDING_ENABLED must be true or false" ;;
  esac
  eval_live="$(env_value "$file" KNOWLEDGE_EMBEDDING_EVAL_LIVE)"
  [ -z "$eval_live" ] || [ "$eval_live" = "false" ] \
    || fail "KNOWLEDGE_EMBEDDING_EVAL_LIVE must remain false in production"
  verifier="$(env_value "$file" KNOWLEDGE_VERIFIER_ENABLED)"
  [ -z "$verifier" ] || [ "$verifier" = "false" ] \
    || fail "KNOWLEDGE_VERIFIER_ENABLED must remain absent or false in production"

  voyage_key="$(env_value "$file" VOYAGE_API_KEY)"
  voyage_url="$(env_value "$file" VOYAGE_API_BASE_URL)"
  nw_key="$(env_value "$file" NEURALWATT_API_KEY)"
  nw_url="$(env_value "$file" NEURALWATT_API_BASE_URL)"
  validate_embedding_secret VOYAGE_API_KEY "$voyage_key"
  validate_embedding_base_url VOYAGE_API_BASE_URL "$voyage_url"
  validate_embedding_secret NEURALWATT_API_KEY "$nw_key"
  validate_embedding_base_url NEURALWATT_API_BASE_URL "$nw_url"
  if [ "$enabled" = "true" ]; then
    [ -n "$voyage_key" ] || fail "VOYAGE_API_KEY must be configured when KNOWLEDGE_EMBEDDING_ENABLED=true"
    [ -n "$voyage_url" ] || fail "VOYAGE_API_BASE_URL must be configured when KNOWLEDGE_EMBEDDING_ENABLED=true"
    [ -n "$nw_key" ] || fail "NEURALWATT_API_KEY must be configured when KNOWLEDGE_EMBEDDING_ENABLED=true"
    [ -n "$nw_url" ] || fail "NEURALWATT_API_BASE_URL must be configured when KNOWLEDGE_EMBEDDING_ENABLED=true"
  fi
}

validate_ocr_secret() {
  local name="$1" value="$2"
  [ -z "$value" ] && return 0
  [[ "$value" != __OWNER_* ]] || fail "$name placeholder value is refused"
  [[ "$value" != *\"* && "$value" != *"'"* ]] || fail "$name must not contain quote characters"
  [[ "$value" != *[[:space:]]* ]] || fail "$name must not contain whitespace"
  [[ "$value" != *$'\r'* && "$value" != *$'\n'* ]] || fail "$name must be single-line"
}

validate_ocr_base_url() {
  local value="$1" provider="$2"
  [ -z "$value" ] && return 0
  case "$provider" in
    deepseek)
      [ "$value" = "https://api.deepseek.com" ] \
        || fail "KNOWLEDGE_OCR_BASE_URL for deepseek must be https://api.deepseek.com without path, query, credentials, or port"
      ;;
    neuralwatt)
      [ "$value" = "https://api.neuralwatt.com" ] \
        || fail "KNOWLEDGE_OCR_BASE_URL for neuralwatt must be https://api.neuralwatt.com without path, query, credentials, or port"
      ;;
    *)
      fail "KNOWLEDGE_OCR_PROVIDER must be deepseek or neuralwatt"
      ;;
  esac
}

validate_ocr_decimal() {
  local name="$1" value="$2" max_one="${3:-0}"
  [[ "$value" =~ ^([0-9]+(\.[0-9]+)?|\.[0-9]+)$ ]] \
    || fail "$name must be a positive finite decimal without exponent"
  if awk -v v="$value" 'BEGIN { exit !(v > 0) }'; then :; else
    fail "$name must be positive"
  fi
  if [ "$max_one" = "1" ]; then
    if awk -v v="$value" 'BEGIN { exit !(v <= 1) }'; then :; else
      fail "$name must be between 0 and 1"
    fi
  fi
}

# Parse a bounded Go-style duration (h/m/s components) into seconds.
validate_ocr_duration_seconds() {
  local name="$1" value="$2" total=0
  [[ -n "$value" ]] || fail "$name must be a positive duration"
  [[ "$value" =~ ^([0-9]+h)?([0-9]+m)?([0-9]+s)?$ ]] \
    || fail "$name must be a positive duration (for example 30s, 6m, or 60m)"
  if [[ -n "${BASH_REMATCH[1]}" ]]; then
    total=$((total + 10#${BASH_REMATCH[1]%h} * 3600))
  fi
  if [[ -n "${BASH_REMATCH[2]}" ]]; then
    total=$((total + 10#${BASH_REMATCH[2]%m} * 60))
  fi
  if [[ -n "${BASH_REMATCH[3]}" ]]; then
    total=$((total + 10#${BASH_REMATCH[3]%s}))
  fi
  [ "$total" -gt 0 ] || fail "$name must be a positive duration"
  OCR_DURATION_SECONDS="$total"
}

validate_ocr_env() {
  local file="$1" enabled provider tier base_url key nw_key model
  local page_timeout job_timeout page_seconds job_seconds
  local concurrency max_response max_output inline_max
  local input_rate cached_rate output_rate energy_rate flex_multiplier monthly_cap page_reservation cost_alert
  enabled="$(env_value "$file" KNOWLEDGE_OCR_ENABLED)"
  [ -n "$enabled" ] || enabled=false
  case "$enabled" in
    true|false) ;;
    *) fail "KNOWLEDGE_OCR_ENABLED must be true or false" ;;
  esac
  provider="$(env_value "$file" KNOWLEDGE_OCR_PROVIDER)"
  [ -n "$provider" ] || provider=neuralwatt
  case "$provider" in
    deepseek|neuralwatt) ;;
    *) fail "KNOWLEDGE_OCR_PROVIDER must be deepseek or neuralwatt" ;;
  esac
  tier="$(env_value "$file" KNOWLEDGE_OCR_SERVICE_TIER)"
  [ -n "$tier" ] || tier=flex-35
  if [ "$provider" = "neuralwatt" ]; then
    case "$tier" in
      flex-10|flex-35) ;;
      *) fail "KNOWLEDGE_OCR_SERVICE_TIER must be flex-10 or flex-35 for neuralwatt" ;;
    esac
  fi
  base_url="$(env_value "$file" KNOWLEDGE_OCR_BASE_URL)"
  validate_ocr_base_url "$base_url" "$provider"
  key="$(env_value "$file" KNOWLEDGE_OCR_API_KEY)"
  validate_ocr_secret KNOWLEDGE_OCR_API_KEY "$key"
  if [ "$enabled" = "true" ]; then
    [ -n "$key" ] || fail "KNOWLEDGE_OCR_API_KEY must be configured when KNOWLEDGE_OCR_ENABLED=true"
  fi

  page_timeout="$(env_value "$file" KNOWLEDGE_OCR_PAGE_TIMEOUT)"
  job_timeout="$(env_value "$file" KNOWLEDGE_OCR_JOB_TIMEOUT)"
  if [ -z "$page_timeout" ]; then
    if [ "$provider" = "neuralwatt" ]; then
      if [ "$tier" = "flex-10" ]; then page_timeout=2m; else page_timeout=6m; fi
    else
      page_timeout=30s
    fi
  fi
  if [ -z "$job_timeout" ]; then
    if [ "$provider" = "neuralwatt" ]; then job_timeout=60m; else job_timeout=10m; fi
  fi
  validate_ocr_duration_seconds KNOWLEDGE_OCR_PAGE_TIMEOUT "$page_timeout"
  page_seconds="$OCR_DURATION_SECONDS"
  validate_ocr_duration_seconds KNOWLEDGE_OCR_JOB_TIMEOUT "$job_timeout"
  job_seconds="$OCR_DURATION_SECONDS"
  if [ "$provider" = "neuralwatt" ]; then
    if [ "$tier" = "flex-10" ]; then
      [ "$page_seconds" -ge 90 ] && [ "$page_seconds" -le 180 ] \
        || fail "KNOWLEDGE_OCR_PAGE_TIMEOUT for neuralwatt flex-10 must be between 1m30s and 3m"
    else
      [ "$page_seconds" -ge 330 ] && [ "$page_seconds" -le 600 ] \
        || fail "KNOWLEDGE_OCR_PAGE_TIMEOUT for neuralwatt flex-35 must be between 5m30s and 10m"
    fi
    [ "$job_seconds" -le 7200 ] || fail "KNOWLEDGE_OCR_JOB_TIMEOUT for neuralwatt must not exceed 120m"
    [ "$job_seconds" -ge "$page_seconds" ] || fail "KNOWLEDGE_OCR_JOB_TIMEOUT must be at least KNOWLEDGE_OCR_PAGE_TIMEOUT"
  else
    [ "$page_seconds" -le 30 ] || fail "KNOWLEDGE_OCR_PAGE_TIMEOUT must not exceed 30s for deepseek"
    [ "$job_seconds" -le 600 ] || fail "KNOWLEDGE_OCR_JOB_TIMEOUT must not exceed 10m for deepseek"
  fi

  concurrency="$(env_value "$file" KNOWLEDGE_OCR_CONCURRENCY)"
  if [ -z "$concurrency" ]; then
    if [ "$provider" = "neuralwatt" ]; then concurrency=2; else concurrency=4; fi
  fi
  [[ "$concurrency" =~ ^[1-4]$ ]] || fail "KNOWLEDGE_OCR_CONCURRENCY must be an integer between 1 and 4"
  max_response="$(env_value "$file" KNOWLEDGE_OCR_MAX_RESPONSE_BYTES)"
  [ -n "$max_response" ] || max_response=8388608
  [[ "$max_response" =~ ^[1-9][0-9]{0,8}$ ]] && [ "$max_response" -le 8388608 ] \
    || fail "KNOWLEDGE_OCR_MAX_RESPONSE_BYTES must be an integer between 1 and 8388608"
  max_output="$(env_value "$file" KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS)"
  [ -n "$max_output" ] || max_output=4096
  [[ "$max_output" =~ ^[1-9][0-9]{0,4}$ ]] && [ "$max_output" -le 8192 ] \
    || fail "KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS must be an integer between 1 and 8192"
  inline_max="$(env_value "$file" KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES)"
  [ -n "$inline_max" ] || inline_max=20971520
  [[ "$inline_max" =~ ^[1-9][0-9]{0,8}$ ]] && [ "$inline_max" -le 20971520 ] \
    || fail "KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES must be an integer between 1 and 20971520"

  if [ "$provider" = "neuralwatt" ]; then
    model="$(env_value "$file" KNOWLEDGE_OCR_MODEL)"
    [ -n "$model" ] || model=deepseek-v4.1-flash-flex
    [ "$model" = "deepseek-v4.1-flash-flex" ] \
      || fail "KNOWLEDGE_OCR_MODEL must be deepseek-v4.1-flash-flex for neuralwatt"
    input_rate="$(env_value "$file" KNOWLEDGE_OCR_INPUT_USD_PER_MILLION)"
    cached_rate="$(env_value "$file" KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION)"
    output_rate="$(env_value "$file" KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION)"
    energy_rate="$(env_value "$file" KNOWLEDGE_OCR_ENERGY_USD_PER_KWH)"
    flex_multiplier="$(env_value "$file" KNOWLEDGE_OCR_FLEX_MULTIPLIER)"
    monthly_cap="$(env_value "$file" KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD)"
    page_reservation="$(env_value "$file" KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD)"
    cost_alert="$(env_value "$file" KNOWLEDGE_OCR_COST_ALERT_USD)"

    validate_optional_ocr_decimal() {
      local name="$1" value="$2" max_one="${3:-0}"
      [ -z "$value" ] || validate_ocr_decimal "$name" "$value" "$max_one"
    }
    validate_required_ocr_decimal() {
      local name="$1" value="$2" max_one="${3:-0}"
      if [ -z "$value" ]; then
        [ "$enabled" = "true" ] && fail "$name is required when Neuralwatt OCR is enabled"
        return 0
      fi
      validate_ocr_decimal "$name" "$value" "$max_one"
    }
    validate_required_ocr_decimal KNOWLEDGE_OCR_INPUT_USD_PER_MILLION "$input_rate"
    validate_required_ocr_decimal KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION "$cached_rate"
    validate_required_ocr_decimal KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION "$output_rate"
    validate_required_ocr_decimal KNOWLEDGE_OCR_ENERGY_USD_PER_KWH "$energy_rate"
    validate_required_ocr_decimal KNOWLEDGE_OCR_FLEX_MULTIPLIER "$flex_multiplier" 1
    validate_required_ocr_decimal KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD "$monthly_cap"
    validate_required_ocr_decimal KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD "$page_reservation"
    validate_optional_ocr_decimal KNOWLEDGE_OCR_COST_ALERT_USD "$cost_alert"

    if [ "$enabled" = "true" ]; then
      nw_key="$(env_value "$file" NEURALWATT_API_KEY)"
      validate_ocr_secret NEURALWATT_API_KEY "$nw_key"
      [ -n "$nw_key" ] || fail "NEURALWATT_API_KEY must be configured as the shared Neuralwatt OCR key when KNOWLEDGE_OCR_ENABLED=true"
      [ "$key" = "$nw_key" ] \
        || fail "KNOWLEDGE_OCR_API_KEY must match the shared NEURALWATT_API_KEY value when Neuralwatt OCR is enabled"
    fi
  fi
}

validate_base_env() {
  local file="$1"
  [[ -f "$file" && -r "$file" ]] || fail "production base env file is not readable"
  local key value
  for key in CADDY_IMAGE POSTGRES_IMAGE REDIS_IMAGE \
    PROMETHEUS_IMAGE ALERTMANAGER_IMAGE NODE_EXPORTER_IMAGE BLACKBOX_EXPORTER_IMAGE; do
    value="$(env_value "$file" "$key")"
    validate_digest_ref "$key" "$value"
  done
  validate_alert_contract "$file"
  validate_email_webhook_env "$file"
  validate_legacy_waha_env "$file"
  validate_legacy_waha_wiring_env "$file"
  validate_knowledge_storage_env "$file"
  validate_embedding_env "$file"
  validate_ocr_env "$file"
}

render_merged_env() {
  local base="$1" manifest="$2" out="$3"
  grep -Ev '^(RELEASE_CANDIDATE_SHA|API_IMAGE|WEB_IMAGE|WEB_TOOLS_IMAGE|AGENT_RUNTIME_IMAGE|EMAIL_RELAY_IMAGE|OCR_WORKER_IMAGE)=' "$base" > "$out" || true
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
  # The OCR worker is opt-in until Gate 6 activation; include its Compose
  # profile only when the feature flag is explicitly enabled.
  if [ "$(env_value "$env_file" KNOWLEDGE_OCR_ENABLED)" = "true" ]; then
    compose_args+=(--profile ocr)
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
# nginx and this deploy created the attachment. The retired Compose `waha`
# service name is never used as an upstream alias; the internal backend alias
# `legacy-waha-internal` (distinct from the edge alias so web, attached to both
# networks, still resolves a single edge address) serves whatsapp-worker sends
# and legacy -> api webhooks.

LEGACY_WAHA_ALIAS="legacy-waha"
LEGACY_WAHA_HTTP_PORT="3000"
LEGACY_WAHA_ATTACHED=0
LEGACY_WAHA_CUTOVER_ACTIVE=0
LEGACY_WAHA_CONTAINER_NAME=""
LEGACY_WAHA_EDGE_NETWORK=""
# Internal backend attachment: a distinct alias on the private backend network
# (so `web`, attached to edge+backend, still resolves one edge address for the
# edge alias) lets whatsapp-worker resolve the legacy container and lets the legacy
# container reach the API webhook endpoint (`http://api:8080/webhooks/whatsapp`,
# probed via `http://api:8080/health/live`) without any public route or new
# published port. No static address is requested on the internal bridge.
LEGACY_WAHA_BACKEND_ALIAS="legacy-waha-internal"
LEGACY_WAHA_BACKEND_ATTACHED=0
LEGACY_WAHA_BACKEND_NETWORK=""
# App webhook contract written to the legacy WAHA session by the cutover
# script and re-verified (read-only) by every deploy/rollback preflight.
LEGACY_WAHA_API_URL="http://127.0.0.1:3000"
LEGACY_WAHA_APP_WEBHOOK_URL="http://api:8080/webhooks/whatsapp"
LEGACY_WAHA_APP_HEALTH_URL="http://api:8080/health/live"
LEGACY_WAHA_APP_EVENTS_CSV="message,message.ack,session.status"
LEGACY_WAHA_CUTOVER_DIR="legacy-waha-cutover"
# Obsolete automation webhook hosts that may be replaced (snapshotted first)
# by the cutover script. Any other existing webhook target is ambiguous and
# fails closed.
LEGACY_WAHA_OBSOLETE_WEBHOOK_HOSTS="alulum.app.n8n.cloud n8n.alulumterpadu.sch.id"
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

# Node probe run inside the running legacy WAHA container: verifies the
# internal backend alias resolves the API and its liveness endpoint answers
# 200, i.e. the legacy container can deliver webhooks to the app. Fixed codes
# only; no response body or header is printed.
LEGACY_WAHA_API_REACHABLE_JS='
const [url] = process.argv.slice(1);
(async () => {
  const res = await fetch(url, { signal: AbortSignal.timeout(5000) });
  if (res.status !== 200) {
    console.error("legacy_waha_api_probe=status_" + res.status);
    process.exit(21);
  }
  console.log("legacy_waha_api_probe=ok");
})().catch(() => {
  console.error("legacy_waha_api_probe=request_failed");
  process.exit(22);
});
'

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

# --- Legacy WAHA session/webhook API helpers (host loopback) ----------------
# The legacy container publishes WAHA only on 127.0.0.1:3000. These helpers
# talk to that loopback endpoint, keep the API key in a 600 curl config file
# (never argv/stdout), and emit only fixed codes.

LEGACY_WAHA_CONTAINER_INFO=""
LEGACY_WAHA_CONTAINER_ID=""

# Verified against the deployed legacy image (devlikeapro/waha:gows,
# sha256:21fe3a3b...): GET /api/sessions/<name> returns the stored
# config.webhooks[].hmac.key verbatim (SessionRuntimeInfoPlugin merges the raw
# session config and no serializer masks hmac). Comparisons use only a hash.
legacy_waha_secret_hash() {
  printf '%s' "$1" | sha256sum | awk '{print $1}'
}

# legacy_waha_api_request <base_url> <method> <path> <api_key> <out_file> [body_file]
# Prints the HTTP status code (000 on transport failure). Response body is
# written to <out_file>; the API key is only ever written to a 600 temp file.
legacy_waha_api_request() {
  local base="$1" method="$2" path="$3" key="$4" out="$5" body="${6:-}"
  local code
  # Feed the API key config on stdin (`-K -`) so no readable key file is left
  # in /tmp if curl is interrupted.
  local args=(-sS --max-time 15 -o "$out" -w '%{http_code}' -X "$method")
  if [ -n "$body" ]; then
    args+=(-H 'Content-Type: application/json' --data-binary "@$body")
  fi
  code="$(printf 'header = "X-Api-Key: %s"\n' "$key" \
    | curl -K - "${args[@]}" "${base}${path}" 2>/dev/null)" || code="000"
  printf '%s' "$code"
}

legacy_waha_webhooks_managed() {
  local file="$1" expected_hash="$2" count hash
  count="$(jq -r '(.config.webhooks // []) | if type == "array" then length else -1 end' "$file" 2>/dev/null || echo -1)"
  [ "$count" = "1" ] || return 1
  jq -e --arg url "$LEGACY_WAHA_APP_WEBHOOK_URL" --arg events "$LEGACY_WAHA_APP_EVENTS_CSV" '
    (.config.webhooks[0].url == $url) and
    (((.config.webhooks[0].events // []) | sort | join(",")) == $events) and
    (((.config.webhooks[0].customHeaders // []) | length) == 0)
  ' "$file" >/dev/null 2>&1 || return 1
  hash="$(jq -j '.config.webhooks[0].hmac.key // ""' "$file" 2>/dev/null | sha256sum | awk '{print $1}')"
  [ "$hash" = "$expected_hash" ]
}

# Apply is allowed only when every existing webhook targets one of the known
# obsolete automation hosts and carries no HMAC key and no custom headers.
# Anything else (unknown host, pre-set HMAC/headers, empty/non-array) is
# ambiguous and fails closed before any change.
legacy_waha_webhooks_obsolete() {
  local file="$1"
  jq -e --arg hosts "$LEGACY_WAHA_OBSOLETE_WEBHOOK_HOSTS" '
    ($hosts | split(" ")) as $allowed |
    (.config.webhooks | type == "array" and length > 0) and
    ([.config.webhooks[] |
      (.url // "") as $url |
      (if ($url | test("^https://[^/]+/")) then ($url | sub("^https://"; "") | split("/")[0] | split(":")[0]) else "" end) as $host |
      select(($allowed | index($host)) == null)
    ] | length) == 0 and
    ([.config.webhooks[] |
      select(((.hmac.key? // "") != "") or (((.customHeaders? // []) | length) > 0))
    ] | length) == 0
  ' "$file" >/dev/null 2>&1
}

# Prints managed|obsolete|ambiguous for the session JSON in <file>.
legacy_waha_webhook_state() {
  local file="$1" expected_hash="$2"
  if legacy_waha_webhooks_managed "$file" "$expected_hash"; then
    echo managed
  elif legacy_waha_webhooks_obsolete "$file"; then
    echo obsolete
  else
    echo ambiguous
  fi
}

legacy_waha_session_status_label() {
  local file="$1" status
  status="$(jq -r '.status // ""' "$file" 2>/dev/null || true)"
  case "$status" in
    WORKING|STOPPED|STARTING|SCAN_QR_CODE|FAILED) echo "$status" ;;
    *) echo OTHER ;;
  esac
}

# Verifies the legacy container identity/state/loopback-only binding. Sets
# LEGACY_WAHA_CONTAINER_RESULT to ok or a fixed failure code and caches the
# inspect JSON/id for the caller (never run in a command substitution).
LEGACY_WAHA_CONTAINER_RESULT=""
legacy_waha_container_validate() {
  local container="$1" project="$2" info container_id status health label_project binding
  LEGACY_WAHA_CONTAINER_INFO=""
  LEGACY_WAHA_CONTAINER_ID=""
  LEGACY_WAHA_CONTAINER_RESULT=""
  info="$(docker inspect "$container" 2>/dev/null)" || { LEGACY_WAHA_CONTAINER_RESULT=container_missing; return 1; }
  container_id="$(jq -r '.[0].Id // ""' <<<"$info" 2>/dev/null || true)"
  status="$(jq -r '.[0].State.Status // ""' <<<"$info" 2>/dev/null || true)"
  [ "$status" = "running" ] || { LEGACY_WAHA_CONTAINER_RESULT=container_not_running; return 1; }
  health="$(jq -r '.[0].State.Health.Status // ""' <<<"$info" 2>/dev/null || true)"
  if [ -n "$health" ] && [ "$health" != "healthy" ]; then
    LEGACY_WAHA_CONTAINER_RESULT=container_not_healthy
    return 1
  fi
  label_project="$(jq -r '.[0].Config.Labels["com.docker.compose.project"] // ""' <<<"$info" 2>/dev/null || true)"
  if [ "$label_project" = "$project" ]; then
    LEGACY_WAHA_CONTAINER_RESULT=container_in_production_project
    return 1
  fi
  binding="$(jq -r '.[0].HostConfig.PortBindings["3000/tcp"][]? | ((.HostIp // "") + ":" + (.HostPort // ""))' <<<"$info" 2>/dev/null || true)"
  if [ "$(printf '%s\n' "$binding" | grep -Fxc '127.0.0.1:3000' || true)" != "1" ] \
    || [ "$(printf '%s\n' "$binding" | grep -c . || true)" != "1" ]; then
    LEGACY_WAHA_CONTAINER_RESULT=unexpected_loopback_binding
    return 1
  fi
  LEGACY_WAHA_CONTAINER_INFO="$info"
  LEGACY_WAHA_CONTAINER_ID="$container_id"
  LEGACY_WAHA_CONTAINER_RESULT=ok
  return 0
}

# Read-only session check shared by deploy/rollback preflight and cutover
# verify: API key must authenticate, the configured session must be WORKING,
# and its only webhook must be the app internal endpoint with matching HMAC.
legacy_waha_verify_session_wired() {
  local file="$1" session key secret hash tmp out code label state
  session="$(env_value "$file" WAHA_SESSION)"
  key="$(env_value "$file" WAHA_API_KEY)"
  secret="$(env_value "$file" WAHA_WEBHOOK_SECRET)"
  tmp="$(mktemp -d)" || { echo "legacy_waha_wiring=temp_failed"; return 1; }
  chmod 700 "$tmp"
  out="$tmp/session.json"
  code="$(legacy_waha_api_request "$LEGACY_WAHA_API_URL" GET "/api/sessions/$session" "$key" "$out")"
  case "$code" in
    200) ;;
    401|403) echo "legacy_waha_wiring=api_key_mismatch"; rm -rf "$tmp"; return 1 ;;
    404) echo "legacy_waha_wiring=session_missing"; rm -rf "$tmp"; return 1 ;;
    *) echo "legacy_waha_wiring=waha_unreachable"; rm -rf "$tmp"; return 1 ;;
  esac
  label="$(legacy_waha_session_status_label "$out")"
  if [ "$label" != "WORKING" ]; then
    echo "legacy_waha_wiring=session_not_working:$label"
    rm -rf "$tmp"
    return 1
  fi
  hash="$(legacy_waha_secret_hash "$secret")"
  state="$(legacy_waha_webhook_state "$out" "$hash")"
  case "$state" in
    managed) echo "legacy_waha_wiring=ok" ;;
    obsolete) echo "legacy_waha_wiring=webhooks_not_wired"; rm -rf "$tmp"; return 1 ;;
    *) echo "legacy_waha_wiring=webhooks_hmac_or_target_mismatch"; rm -rf "$tmp"; return 1 ;;
  esac
  rm -rf "$tmp"
  return 0
}

# Read-only backend precheck: internal network exists, no other endpoint owns
# the legacy alias, and any pre-existing attachment has the expected alias.
# Sets LEGACY_WAHA_BACKEND_NETWORK. Echoes ok or a fixed failure code.
legacy_waha_backend_precheck() {
  local project="$1" container="$2" container_id="$3"
  local network net_info cid info attached alias_present
  network="${project}-backend"
  LEGACY_WAHA_BACKEND_NETWORK="$network"
  net_info="$(docker network inspect "$network" 2>/dev/null)" \
    || { echo backend_network_missing; return 1; }
  for cid in $(jq -r '.[0].Containers // {} | keys[]' <<<"$net_info" 2>/dev/null || true); do
    [ "$cid" = "$container_id" ] && continue
    info="$(docker inspect "$cid" 2>/dev/null)" || { echo backend_alias_check_failed; return 1; }
    if jq -e --arg net "$network" --arg alias "$LEGACY_WAHA_BACKEND_ALIAS" \
        '((.[0].NetworkSettings.Networks[$net].Aliases // []) | index($alias)) != null' \
        <<<"$info" >/dev/null 2>&1; then
      echo backend_alias_conflict
      return 1
    fi
  done
  info="$(docker inspect "$container" 2>/dev/null)" \
    || { echo backend_container_inspect_failed; return 1; }
  attached="$(jq -r --arg net "$network" '.[0].NetworkSettings.Networks[$net] != null' <<<"$info" 2>/dev/null || true)"
  if [ "$attached" = "true" ]; then
    alias_present="$(jq -r --arg net "$network" --arg alias "$LEGACY_WAHA_BACKEND_ALIAS" \
      '((.[0].NetworkSettings.Networks[$net].Aliases // []) | index($alias)) != null' <<<"$info" 2>/dev/null || true)"
    [ "$alias_present" = "true" ] || { echo backend_alias_missing; return 1; }
  fi
  echo ok
}

# Idempotently attaches the legacy container to the internal production backend
# network under the unique `legacy-waha-internal` alias. Fails closed on missing network,
# alias conflicts, or a pre-existing attachment without the expected alias
# (never detaches an attachment it did not create). Sets
# LEGACY_WAHA_BACKEND_RESULT to attached|already_attached or a fixed failure
# code (and LEGACY_WAHA_BACKEND_ATTACHED=1 only when it created the attachment).
LEGACY_WAHA_BACKEND_RESULT=""
legacy_waha_backend_ensure() {
  local project="$1" container="$2" container_id="$3"
  local pre network info alias_present
  LEGACY_WAHA_BACKEND_RESULT=""
  pre="$(legacy_waha_backend_precheck "$project" "$container" "$container_id")" \
    || { LEGACY_WAHA_BACKEND_RESULT="$pre"; return 1; }
  network="${project}-backend"
  LEGACY_WAHA_BACKEND_NETWORK="$network"
  info="$(docker inspect "$container" 2>/dev/null)" \
    || { LEGACY_WAHA_BACKEND_RESULT=backend_container_inspect_failed; return 1; }
  if [ "$(jq -r --arg net "$network" '.[0].NetworkSettings.Networks[$net] != null' <<<"$info" 2>/dev/null || true)" = "true" ]; then
    LEGACY_WAHA_BACKEND_RESULT=already_attached
    return 0
  fi
  if ! docker network connect --alias "$LEGACY_WAHA_BACKEND_ALIAS" \
      "$network" "$container" >/dev/null 2>&1; then
    LEGACY_WAHA_BACKEND_RESULT=backend_attach_failed
    return 1
  fi
  LEGACY_WAHA_BACKEND_ATTACHED=1
  info="$(docker inspect "$container" 2>/dev/null)" \
    || { LEGACY_WAHA_BACKEND_RESULT=backend_attach_verification_failed; return 1; }
  alias_present="$(jq -r --arg net "$network" --arg alias "$LEGACY_WAHA_BACKEND_ALIAS" \
    '((.[0].NetworkSettings.Networks[$net].Aliases // []) | index($alias)) != null' <<<"$info" 2>/dev/null || true)"
  if [ "$alias_present" != "true" ]; then
    LEGACY_WAHA_BACKEND_RESULT=backend_attach_verification_failed
    return 1
  fi
  LEGACY_WAHA_BACKEND_RESULT=attached
  return 0
}

# Probes the two internal directions the wiring depends on:
#   whatsapp-worker (backend) -> legacy-waha-internal:3000 /ping
#   legacy WAHA container     -> api:8080 /health/live (webhook host/port)
# Echoes ok or a fixed failure code.
legacy_waha_backend_probes() {
  local deploy_dir="$1" env_file="$2"
  if ! compose_in_dir "$deploy_dir" "$env_file" exec -T whatsapp-worker \
      wget -q -T 5 -O /dev/null "http://${LEGACY_WAHA_BACKEND_ALIAS}:${LEGACY_WAHA_HTTP_PORT}/ping" >/dev/null 2>&1; then
    echo worker_reach_failed
    return 1
  fi
  if ! docker exec "$LEGACY_WAHA_CONTAINER_NAME" node -e "$LEGACY_WAHA_API_REACHABLE_JS" \
      "$LEGACY_WAHA_APP_HEALTH_URL" >/dev/null 2>&1; then
    echo webhook_path_unreachable
    return 1
  fi
  echo ok
}
legacy_waha_detach() {
  local rc=0
  if [ "$LEGACY_WAHA_BACKEND_ATTACHED" = "1" ]; then
    if docker network disconnect "$LEGACY_WAHA_BACKEND_NETWORK" "$LEGACY_WAHA_CONTAINER_NAME" >/dev/null 2>&1; then
      LEGACY_WAHA_BACKEND_ATTACHED=0
      echo "legacy_waha_backend_detach=disconnected"
    else
      echo "legacy_waha_backend_detach=disconnect_failed" >&2
      rc=1
    fi
  fi
  if [ "$LEGACY_WAHA_ATTACHED" != "1" ]; then
    echo "legacy_waha_detach=not_attached_by_deploy"
    return "$rc"
  fi
  if docker network disconnect "$LEGACY_WAHA_EDGE_NETWORK" "$LEGACY_WAHA_CONTAINER_NAME" >/dev/null 2>&1; then
    LEGACY_WAHA_ATTACHED=0
    echo "legacy_waha_detach=disconnected"
    return "$rc"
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
  local project container network info attached_ip alias_present
  local network_info net_subnet net_gateway container_id conflicting_occupant
  local container_check wiring backend_result probe_result
  LEGACY_WAHA_ATTACHED=0
  LEGACY_WAHA_BACKEND_ATTACHED=0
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

  if ! legacy_waha_container_validate "$container" "$project"; then
    echo "legacy_waha_preflight=${LEGACY_WAHA_CONTAINER_RESULT}" >&2
    return 1
  fi
  info="$LEGACY_WAHA_CONTAINER_INFO"
  container_id="$LEGACY_WAHA_CONTAINER_ID"

  # Read-only wiring precheck before any network mutation: the owner key must
  # authenticate to LEGACY_WAHA_API_URL, WAHA_SESSION must be WORKING, and the
  # session's only webhook must already be the app internal endpoint with the
  # matching HMAC (written by cutover-legacy-waha.sh apply).
  if ! wiring="$(legacy_waha_verify_session_wired "$env_file")"; then
    echo "$wiring" >&2
    echo "legacy_waha_preflight=wiring_not_ready" >&2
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
  # Internal backend attachment: worker -> legacy-waha-internal and legacy -> api.
  # Any failure detaches every attachment this preflight created.
  if ! legacy_waha_backend_ensure "$project" "$container" "$container_id"; then
    echo "legacy_waha_preflight=backend_${LEGACY_WAHA_BACKEND_RESULT}" >&2
    legacy_waha_detach || true
    return 1
  fi
  echo "legacy_waha_backend_attach=${LEGACY_WAHA_BACKEND_RESULT}"
  if ! probe_result="$(legacy_waha_backend_probes "$deploy_dir" "$env_file")"; then
    echo "legacy_waha_preflight=backend_probe_${probe_result}" >&2
    legacy_waha_detach || true
    return 1
  fi
  echo "legacy_waha_preflight=ok"
  return 0
}

# --- Legacy WAHA cutover (session webhooks: n8n targets -> app endpoint) ----
# All helpers below are fail-closed, print fixed codes only, keep snapshots and
# request bodies in 600 files, and never stop/delete the legacy container, its
# session, or its volumes (WAHA's session PUT stops and restarts the running
# session without unpairing/logging out).

legacy_waha_cutover_state_dir() {
  printf '%s/%s' "$1" "$LEGACY_WAHA_CUTOVER_DIR"
}

legacy_waha_cutover_write_state() {
  local file="$1" phase="$2" snapshot="$3" backend_created="$4" session="$5" tmp
  tmp="${file}.tmp"
  {
    printf 'PHASE=%s\n' "$phase"
    printf 'SNAPSHOT_FILE=%s\n' "$snapshot"
    printf 'BACKEND_ATTACHED_CREATED=%s\n' "$backend_created"
    printf 'SESSION=%s\n' "$session"
  } > "$tmp" || return 1
  chmod 600 "$tmp" || return 1
  mv "$tmp" "$file" || return 1
}

legacy_waha_wait_working() {
  local session="$1" key="$2" tmp="$3"
  local timeout="${LEGACY_WAHA_WORKING_TIMEOUT_SECONDS:-180}"
  local poll="${LEGACY_WAHA_WORKING_POLL_SECONDS:-2}"
  local deadline out code label
  deadline=$(( $(date +%s) + timeout ))
  out="$tmp/wait.json"
  while :; do
    code="$(legacy_waha_api_request "$LEGACY_WAHA_API_URL" GET "/api/sessions/$session" "$key" "$out")"
    if [ "$code" = "200" ]; then
      label="$(legacy_waha_session_status_label "$out")"
      if [ "$label" = "WORKING" ]; then
        return 0
      fi
    fi
    [ "$(date +%s)" -lt "$deadline" ] || return 1
    sleep "$poll"
  done
}

# Restores the snapshot session config (full config, so non-webhook settings
# are preserved exactly) through the same PUT contract. Prints restore=ok or a
# fixed restore=<reason> code.
legacy_waha_restore_config() {
  local session="$1" key="$2" snapshot="$3" tmp="$4"
  local code h1 h2
  jq -c '.config' "$snapshot" > "$tmp/restore-config.json" 2>/dev/null \
    || { echo restore=config_read_failed; return 1; }
  jq -c '{config: .}' "$tmp/restore-config.json" > "$tmp/restore-body.json" 2>/dev/null \
    || { echo restore=config_read_failed; return 1; }
  chmod 600 "$tmp/restore-config.json" "$tmp/restore-body.json"
  code="$(legacy_waha_api_request "$LEGACY_WAHA_API_URL" PUT "/api/sessions/$session" "$key" \
    "$tmp/restore-response.json" "$tmp/restore-body.json")"
  [ "$code" = "200" ] || { echo "restore=put_failed_http_$code"; return 1; }
  if ! legacy_waha_wait_working "$session" "$key" "$tmp"; then
    echo restore=session_not_working
    return 1
  fi
  code="$(legacy_waha_api_request "$LEGACY_WAHA_API_URL" GET "/api/sessions/$session" "$key" "$tmp/restore-readback.json")"
  [ "$code" = "200" ] || { echo "restore=readback_http_$code"; return 1; }
  h1="$(jq -S -c '.config.webhooks // []' "$snapshot" 2>/dev/null | sha256sum | awk '{print $1}')"
  h2="$(jq -S -c '.config.webhooks // []' "$tmp/restore-readback.json" 2>/dev/null | sha256sum | awk '{print $1}')"
  [ "$h1" = "$h2" ] || { echo restore=webhooks_mismatch; return 1; }
  echo restore=ok
}

# Detaches a backend attachment created by apply when the apply fails and is
# restored, so network state returns to its prior form.
legacy_waha_cutover_backend_cleanup() {
  local container="$1" backend_created="$2" info
  [ "$backend_created" = "yes" ] || return 0
  if ! info="$(docker inspect "$container" 2>/dev/null)"; then
    echo "legacy_waha_backend_detach=inspect_failed" >&2
    return 1
  fi
  if ! jq -e --arg net "$LEGACY_WAHA_BACKEND_NETWORK" \
      '.[0].NetworkSettings.Networks[$net] != null' <<<"$info" >/dev/null 2>&1; then
    echo "legacy_waha_backend_detach=not_attached"
    return 0
  fi
  if docker network disconnect "$LEGACY_WAHA_BACKEND_NETWORK" "$container" >/dev/null 2>&1; then
    echo "legacy_waha_backend_detach=disconnected"
    return 0
  fi
  echo "legacy_waha_backend_detach=disconnect_failed" >&2
  return 1
}

# Applies the app webhook to the legacy WAHA session. Preflight checks run
# before any network or session change; ambiguous webhook state fails closed.
# For the obsolete->app transition the root-only snapshot and state file are
# written before the backend network attachment so every attachment created by
# apply is tracked from the first mutation, even if the process aborts later.
legacy_waha_cutover_apply() {
  local deploy_dir="$1" env_file="$2"
  local project container session key secret hash tmp out code label state
  local root stamp snapshot state_file backend_created=no backend_preexisting=no
  local container_check backend_result probe_result restore_result out2 backend_net info
  project="$(env_value "$env_file" PRODUCTION_PROJECT)"
  container="$(env_value "$env_file" LEGACY_WAHA_CONTAINER)"
  [ -n "$container" ] || container="waha"
  session="$(env_value "$env_file" WAHA_SESSION)"
  key="$(env_value "$env_file" WAHA_API_KEY)"
  secret="$(env_value "$env_file" WAHA_WEBHOOK_SECRET)"
  LEGACY_WAHA_CONTAINER_NAME="$container"
  LEGACY_WAHA_BACKEND_ATTACHED=0

  if ! legacy_waha_container_validate "$container" "$project"; then
    echo "legacy_waha_cutover=container_${LEGACY_WAHA_CONTAINER_RESULT}"
    return 1
  fi
  tmp="$(mktemp -d)" || { echo legacy_waha_cutover=temp_failed; return 1; }
  chmod 700 "$tmp"
  out="$tmp/session.json"
  code="$(legacy_waha_api_request "$LEGACY_WAHA_API_URL" GET "/api/sessions/$session" "$key" "$out")"
  case "$code" in
    200) ;;
    401|403) echo "legacy_waha_cutover=api_key_mismatch"; rm -rf "$tmp"; return 1 ;;
    404) echo "legacy_waha_cutover=session_missing"; rm -rf "$tmp"; return 1 ;;
    *) echo "legacy_waha_cutover=waha_unreachable"; rm -rf "$tmp"; return 1 ;;
  esac
  label="$(legacy_waha_session_status_label "$out")"
  if [ "$label" != "WORKING" ]; then
    echo "legacy_waha_cutover=session_not_working:$label"
    rm -rf "$tmp"
    return 1
  fi
  hash="$(legacy_waha_secret_hash "$secret")"
  state="$(legacy_waha_webhook_state "$out" "$hash")"
  if [ "$state" = "ambiguous" ]; then
    echo "legacy_waha_cutover=webhooks_state_ambiguous"
    rm -rf "$tmp"
    return 1
  fi

  if [ "$state" = "managed" ]; then
    if ! legacy_waha_backend_ensure "$project" "$container" "$LEGACY_WAHA_CONTAINER_ID"; then
      echo "legacy_waha_cutover=backend_${LEGACY_WAHA_BACKEND_RESULT}"
      if [ "$LEGACY_WAHA_BACKEND_ATTACHED" = "1" ]; then
        docker network disconnect "$LEGACY_WAHA_BACKEND_NETWORK" "$container" >/dev/null 2>&1 || true
      fi
      rm -rf "$tmp"
      return 1
    fi
    [ "$LEGACY_WAHA_BACKEND_ATTACHED" = "1" ] && backend_created=yes
    echo "legacy_waha_backend_attach=${LEGACY_WAHA_BACKEND_RESULT}"
    if ! probe_result="$(legacy_waha_backend_probes "$deploy_dir" "$env_file")"; then
      echo "legacy_waha_cutover=backend_probe_${probe_result}"
      legacy_waha_cutover_backend_cleanup "$container" "$backend_created" || true
      rm -rf "$tmp"
      return 1
    fi
    echo "legacy_waha_cutover=already_configured"
    rm -rf "$tmp"
    return 0
  fi

  backend_net="${project}-backend"
  if ! backend_result="$(legacy_waha_backend_precheck "$project" "$container" "$LEGACY_WAHA_CONTAINER_ID")"; then
    echo "legacy_waha_cutover=backend_${backend_result}"
    rm -rf "$tmp"
    return 1
  fi
  if ! info="$(docker inspect "$container" 2>/dev/null)"; then
    echo "legacy_waha_cutover=container_inspect_failed"
    rm -rf "$tmp"
    return 1
  fi
  if jq -e --arg net "$backend_net" '.[0].NetworkSettings.Networks[$net] != null' \
      <<<"$info" >/dev/null 2>&1; then
    backend_preexisting=yes
    backend_created=no
  else
    backend_preexisting=no
    backend_created=yes
  fi

  root="$(legacy_waha_cutover_state_dir "$deploy_dir")"
  if ! mkdir -p "$root" 2>/dev/null || ! chmod 700 "$root" 2>/dev/null; then
    echo "legacy_waha_cutover=state_dir_failed"
    rm -rf "$tmp"
    return 1
  fi
  stamp="$(date -u +%Y%m%dT%H%M%SZ)"
  snapshot="$root/session-$stamp.json"
  if ! install -m 600 "$out" "$snapshot" 2>/dev/null; then
    echo "legacy_waha_cutover=snapshot_write_failed"
    rm -rf "$tmp"
    return 1
  fi
  state_file="$root/state.env"
  if ! legacy_waha_cutover_write_state "$state_file" apply_pending "$snapshot" "$backend_created" "$session"; then
    rm -f "$snapshot" 2>/dev/null || true
    echo "legacy_waha_cutover=state_write_failed"
    rm -rf "$tmp"
    return 1
  fi

  if ! legacy_waha_backend_ensure "$project" "$container" "$LEGACY_WAHA_CONTAINER_ID"; then
    echo "legacy_waha_cutover=backend_${LEGACY_WAHA_BACKEND_RESULT}"
    legacy_waha_cutover_backend_cleanup "$container" "$backend_created" || true
    legacy_waha_cutover_write_state "$state_file" apply_failed "$snapshot" "$backend_created" "$session" || true
    rm -rf "$tmp"
    return 1
  fi
  if [ "${LEGACY_WAHA_BACKEND_ATTACHED:-0}" = "1" ]; then
    backend_created=yes
  else
    backend_created=no
  fi
  if ! legacy_waha_cutover_write_state "$state_file" apply_pending "$snapshot" "$backend_created" "$session"; then
    echo "legacy_waha_cutover=state_write_failed"
    legacy_waha_cutover_backend_cleanup "$container" "$backend_created" || true
    rm -rf "$tmp"
    return 1
  fi
  echo "legacy_waha_backend_attach=${LEGACY_WAHA_BACKEND_RESULT}"
  if ! probe_result="$(legacy_waha_backend_probes "$deploy_dir" "$env_file")"; then
    echo "legacy_waha_cutover=backend_probe_${probe_result}"
    legacy_waha_cutover_backend_cleanup "$container" "$backend_created" || true
    legacy_waha_cutover_write_state "$state_file" apply_failed "$snapshot" "$backend_created" "$session" || true
    rm -rf "$tmp"
    return 1
  fi

  printf '%s' "$secret" > "$tmp/secret"
  chmod 600 "$tmp/secret"
  if ! jq -c --rawfile secret "$tmp/secret" --arg url "$LEGACY_WAHA_APP_WEBHOOK_URL" \
      --arg events "$LEGACY_WAHA_APP_EVENTS_CSV" '
        .config | .webhooks = [{url:$url, events:($events | split(",")), hmac:{key:$secret}}]
      ' "$out" > "$tmp/config.json" 2>/dev/null \
    || ! jq -c '{config: .}' "$tmp/config.json" > "$tmp/body.json" 2>/dev/null; then
    echo "legacy_waha_cutover=config_build_failed"
    legacy_waha_cutover_backend_cleanup "$container" "$backend_created" || true
    legacy_waha_cutover_write_state "$state_file" apply_failed "$snapshot" "$backend_created" "$session" || true
    rm -rf "$tmp"
    return 1
  fi
  chmod 600 "$tmp/config.json" "$tmp/body.json"
  code="$(legacy_waha_api_request "$LEGACY_WAHA_API_URL" PUT "/api/sessions/$session" "$key" \
    "$tmp/put-response.json" "$tmp/body.json")"
  if [ "$code" != "200" ]; then
    legacy_waha_cutover_write_state "$state_file" apply_failed "$snapshot" "$backend_created" "$session" || true
    echo "legacy_waha_cutover=put_failed_http_$code"
    legacy_waha_cutover_backend_cleanup "$container" "$backend_created" || true
    rm -rf "$tmp"
    return 1
  fi
  if ! legacy_waha_wait_working "$session" "$key" "$tmp"; then
    restore_result="$(legacy_waha_restore_config "$session" "$key" "$snapshot" "$tmp")" || true
    legacy_waha_cutover_write_state "$state_file" apply_failed "$snapshot" "$backend_created" "$session" || true
    echo "legacy_waha_cutover=session_not_working_after_apply"
    echo "$restore_result"
    legacy_waha_cutover_backend_cleanup "$container" "$backend_created" || true
    rm -rf "$tmp"
    return 1
  fi
  out2="$tmp/readback.json"
  code="$(legacy_waha_api_request "$LEGACY_WAHA_API_URL" GET "/api/sessions/$session" "$key" "$out2")"
  if [ "$code" != "200" ] || ! legacy_waha_webhooks_managed "$out2" "$hash"; then
    restore_result="$(legacy_waha_restore_config "$session" "$key" "$snapshot" "$tmp")" || true
    legacy_waha_cutover_write_state "$state_file" apply_failed "$snapshot" "$backend_created" "$session" || true
    echo "legacy_waha_cutover=webhook_verification_failed"
    echo "$restore_result"
    legacy_waha_cutover_backend_cleanup "$container" "$backend_created" || true
    rm -rf "$tmp"
    return 1
  fi
  if ! probe_result="$(legacy_waha_backend_probes "$deploy_dir" "$env_file")"; then
    restore_result="$(legacy_waha_restore_config "$session" "$key" "$snapshot" "$tmp")" || true
    legacy_waha_cutover_write_state "$state_file" apply_failed "$snapshot" "$backend_created" "$session" || true
    echo "legacy_waha_cutover=post_change_probe_failed"
    echo "$restore_result"
    legacy_waha_cutover_backend_cleanup "$container" "$backend_created" || true
    rm -rf "$tmp"
    return 1
  fi
  if ! legacy_waha_cutover_write_state "$state_file" applied "$snapshot" "$backend_created" "$session"; then
    restore_result="$(legacy_waha_restore_config "$session" "$key" "$snapshot" "$tmp")" || true
    echo "legacy_waha_cutover=state_write_failed"
    echo "$restore_result"
    legacy_waha_cutover_backend_cleanup "$container" "$backend_created" || true
    rm -rf "$tmp"
    return 1
  fi
  echo "legacy_waha_cutover=applied session=$session events=$LEGACY_WAHA_APP_EVENTS_CSV webhook=app_internal"
  rm -rf "$tmp"
  return 0
}

# Reverts the session webhooks to the snapshot saved by apply and detaches the
# backend attachment only when apply created it. Never stops or deletes the
# legacy container/session/volumes. The target session is the one recorded by
# apply in state.env (not the current env), so an env change after apply cannot
# restore the snapshot into a different session.
legacy_waha_cutover_rollback() {
  local deploy_dir="$1" env_file="$2"
  local project container session key root state_file snapshot backend_created
  local container_check tmp code restore_result
  project="$(env_value "$env_file" PRODUCTION_PROJECT)"
  container="$(env_value "$env_file" LEGACY_WAHA_CONTAINER)"
  [ -n "$container" ] || container="waha"
  key="$(env_value "$env_file" WAHA_API_KEY)"
  LEGACY_WAHA_CONTAINER_NAME="$container"
  LEGACY_WAHA_BACKEND_NETWORK="${project}-backend"
  root="$(legacy_waha_cutover_state_dir "$deploy_dir")"
  state_file="$root/state.env"
  [[ -f "$state_file" ]] || { echo legacy_waha_cutover=no_state; return 1; }
  session="$(env_value "$state_file" SESSION)"
  if [ -z "$session" ] || [ "$session" = __OWNER_* ] || ! waha_session_name_is_safe "$session"; then
    echo "legacy_waha_cutover=state_session_invalid"
    return 1
  fi
  snapshot="$(env_value "$state_file" SNAPSHOT_FILE)"
  backend_created="$(env_value "$state_file" BACKEND_ATTACHED_CREATED)"
  [[ -n "$snapshot" && -f "$snapshot" ]] || { echo legacy_waha_cutover=snapshot_missing; return 1; }
  if [ "$(jq -r '.name // ""' "$snapshot" 2>/dev/null || true)" != "$session" ]; then
    echo "legacy_waha_cutover=snapshot_session_mismatch"
    return 1
  fi
  if ! legacy_waha_container_validate "$container" "$project"; then
    echo "legacy_waha_cutover=container_${LEGACY_WAHA_CONTAINER_RESULT}"
    return 1
  fi
  tmp="$(mktemp -d)" || { echo legacy_waha_cutover=temp_failed; return 1; }
  chmod 700 "$tmp"
  code="$(legacy_waha_api_request "$LEGACY_WAHA_API_URL" GET "/api/sessions/$session" "$key" "$tmp/session.json")"
  if [ "$code" != "200" ]; then
    echo "legacy_waha_cutover=rollback_read_http_$code"
    rm -rf "$tmp"
    return 1
  fi
  if ! restore_result="$(legacy_waha_restore_config "$session" "$key" "$snapshot" "$tmp")"; then
    echo "$restore_result"
    echo "legacy_waha_cutover=rollback_failed"
    rm -rf "$tmp"
    return 1
  fi
  echo "$restore_result"
  if [ "$backend_created" = "yes" ]; then
    if docker inspect "$container" 2>/dev/null | jq -e --arg net "$LEGACY_WAHA_BACKEND_NETWORK" \
        '.[0].NetworkSettings.Networks[$net] != null' >/dev/null 2>&1; then
      if docker network disconnect "$LEGACY_WAHA_BACKEND_NETWORK" "$container" >/dev/null 2>&1; then
        echo "legacy_waha_backend_detach=disconnected"
      else
        echo "legacy_waha_backend_detach=disconnect_failed"
        echo "legacy_waha_cutover=rollback_failed"
        rm -rf "$tmp"
        return 1
      fi
    fi
  fi
  legacy_waha_cutover_write_state "$state_file" rolled_back "$snapshot" "$backend_created" "$session"
  echo "legacy_waha_cutover=rolled_back"
  rm -rf "$tmp"
  return 0
}

# Read-only verify for the applied steady state (session WORKING, app webhook
# + matching HMAC, backend alias attached on both ends, both probes pass).
legacy_waha_cutover_verify() {
  local deploy_dir="$1" env_file="$2"
  local project container backend container_check wiring backend_result probe_result
  project="$(env_value "$env_file" PRODUCTION_PROJECT)"
  container="$(env_value "$env_file" LEGACY_WAHA_CONTAINER)"
  [ -n "$container" ] || container="waha"
  LEGACY_WAHA_CONTAINER_NAME="$container"
  if ! legacy_waha_container_validate "$container" "$project"; then
    echo "legacy_waha_cutover=container_${LEGACY_WAHA_CONTAINER_RESULT}"
    return 1
  fi
  if ! wiring="$(legacy_waha_verify_session_wired "$env_file")"; then
    echo "$wiring"
    echo "legacy_waha_cutover=not_wired"
    return 1
  fi
  backend="${project}-backend"
  LEGACY_WAHA_BACKEND_NETWORK="$backend"
  backend_result="$(legacy_waha_backend_precheck "$project" "$container" "$LEGACY_WAHA_CONTAINER_ID")" || {
    echo "legacy_waha_cutover=backend_${backend_result}"
    return 1
  }
  if ! docker inspect "$container" 2>/dev/null | jq -e --arg net "$backend" --arg alias "$LEGACY_WAHA_BACKEND_ALIAS" \
      '((.[0].NetworkSettings.Networks[$net].Aliases // []) | index($alias)) != null' >/dev/null 2>&1; then
    echo "legacy_waha_cutover=backend_not_attached"
    return 1
  fi
  if ! probe_result="$(legacy_waha_backend_probes "$deploy_dir" "$env_file")"; then
    echo "legacy_waha_cutover=backend_probe_${probe_result}"
    return 1
  fi
  echo "legacy_waha_cutover=verified"
  return 0
}

# Removes the retired unpaired Compose WAHA container once the legacy WAHA
# wiring is verified. Volume data is never deleted (docker rm -f keeps named
# volumes); a previous release manifest cannot recreate this container because
# the current Compose file no longer defines the service.
remove_unpaired_compose_waha() {
  local project="$1" ids
  ids="$(docker ps -aq --filter "label=com.docker.compose.project=$project" \
    --filter "label=com.docker.compose.service=waha" 2>/dev/null || true)"
  if [ -z "$ids" ]; then
    echo "unpaired_compose_waha=absent"
    return 0
  fi
  if docker rm -f $ids >/dev/null 2>&1; then
    echo "unpaired_compose_waha=removed"
    return 0
  fi
  echo "unpaired_compose_waha=remove_failed" >&2
  return 1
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
  # Host nginx owns the cutover again, so undo any legacy WAHA attachment
  # made by this deploy (edge and/or internal backend). When ports stay bound by
  # a Compose proxy this restore is skipped above and the attachment is left
  # for the active proxy path.
  if [ "$LEGACY_WAHA_ATTACHED" = "1" ] || [ "$LEGACY_WAHA_BACKEND_ATTACHED" = "1" ]; then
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
  validate_ocr_runtime_manifest "$merged"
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

  # Phase 1b: preserve the legacy host WAHA hostname through Caddy and verify
  # the legacy WAHA app wiring (session WORKING, app webhook + HMAC, internal
  # backend reachability). Host nginx is still active here; any failure aborts
  # before the cutover and reverts the attachments created by this deploy.
  if ! legacy_waha_preflight "$deploy_dir" "$merged"; then
    echo "legacy_waha_preflight=cutover_aborted" >&2
    return 1
  fi
  # Phase 2: cut host ingress over, then start only the proxy. Host nginx is
  # stopped/disabled immediately before the proxy can bind 80/443. Any failure
  # before Caddy owns both ports restores host nginx (also via the caller EXIT
  # trap) so public ingress is never left down.
  if ! ingress_cutover_prepare; then
    if [ "$LEGACY_WAHA_ATTACHED" = "1" ] || [ "$LEGACY_WAHA_BACKEND_ATTACHED" = "1" ]; then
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
  # Retire the unpaired Compose WAHA container only after the ingress cutover is
  # committed. Named volumes are not deleted.
  local project
  project="$(env_value "$merged" PRODUCTION_PROJECT)"
  if ! remove_unpaired_compose_waha "$project"; then
    return 1
  fi
  return 0
}

# Best-effort bounded failure diagnostics. Reads only Docker metadata and the
# recent logs of failed/restarting/unhealthy project containers; never prints
# env files/values. Secrets loaded from the env file and common secret-shaped
# patterns are redacted before output.
redact_diagnostics_stream() {
  local env_file="$1" max_line="${2:-240}"
  awk -v envfile="$env_file" -v maxline="$max_line" '
    BEGIN {
      secret_count = 0
      secret_re = "(SECRET|SECRETS|PASSWORD|PASS|TOKEN|API_KEY|PRIVATE_KEY|CREDENTIAL|DATABASE_URL|REDIS_URL|WAHA_API_KEY|WEBHOOK_SECRET|WEBHOOK_URL|ACCESS_KEY|KEY_ID)"
      while ((getline line < envfile) > 0) {
        sub(/\r$/, "", line)
        if (line ~ /^[[:space:]]*#/ || line !~ /^[A-Za-z_][A-Za-z0-9_]*=/) continue
        key = line
        sub(/=.*/, "", key)
        val = substr(line, length(key) + 2)
        if ((val ~ /^".*"$/) || (val ~ /^'\''.*'\''$/)) val = substr(val, 2, length(val) - 2)
        if (val == "" || val ~ /^__OWNER_/ || length(val) < 4) continue
        if (key ~ secret_re) {
          secret_count++
          secrets[secret_count] = val
          if ((key == "DATABASE_URL" || key == "REDIS_URL") && val ~ /\/\/[^@\/]*:[^@]+@/) {
            tmp = val
            sub(/^[^\/]*\/\//, "", tmp)
            sub(/@.*/, "", tmp)
            cred = tmp
            sub(/^[^:]*:/, "", cred)
            if (length(cred) >= 4) {
              secret_count++
              secrets[secret_count] = cred
            }
          }
        }
      }
      close(envfile)
    }
    function redact_secret_literals(s, token, i, pos, best, bestidx, tail, scan, out, vlen) {
      scan = 1
      out = ""
      while (scan <= length(s)) {
        tail = substr(s, scan)
        best = 0
        bestidx = 0
        for (i = 1; i <= secret_count; i++) {
          pos = index(tail, secrets[i])
          if (pos > 0 && (best == 0 || pos < best || (pos == best && length(secrets[i]) > vlen))) {
            best = pos
            bestidx = i
            vlen = length(secrets[i])
          }
        }
        if (bestidx == 0) break
        pos = scan + best - 1
        out = out substr(s, scan, pos - scan) token
        scan = pos + length(secrets[bestidx])
      }
      return out substr(s, scan)
    }
    function key_norm(k,    i, n, c, p, nx, out) {
      n = length(k)
      out = ""
      for (i = 1; i <= n; i++) {
        c = substr(k, i, 1)
        p = (i > 1) ? substr(k, i - 1, 1) : ""
        nx = (i < n) ? substr(k, i + 1, 1) : ""
        if (c ~ /[A-Z]/ && (p ~ /[a-z0-9]/ || (p ~ /[A-Z]/ && nx ~ /[a-z]/))) out = out "_"
        if (c ~ /[._-]/) out = out "_"
        else out = out tolower(c)
      }
      return out
    }
    function key_kind(k,    n) {
      n = key_norm(k)
      if (n ~ /(^|_)(secret|secrets|password|passwords|passwd|pass|token|tokens|api_key|apikey|private_key|credential|credentials|access_key|accesskey|key_id|authorization|database_url|redis_url|waha_api_key|webhook_secret|webhook_url)(_|$)/)
        return 1
      if (n ~ /(^|_)(content|text|embedding|embeddings|chunk_text|document_content|title|phone|msisdn|session_id|sessionid|jid|message_body|message|body|caption|prompt|query|answer|email|nama|name)(_|$)/)
        return 2
      return 0
    }
    function nested_sensitive(raw,    tmp, key) {
      if (raw !~ /\\"/) return 0
      tmp = raw
      gsub(/\\"/, "\"", tmp)
      while (match(tmp, /"[A-Za-z_][A-Za-z0-9_.-]*"[ \t]*:/)) {
        key = substr(tmp, RSTART, RLENGTH)
        sub(/[ \t]*:$/, "", key)
        key = substr(key, 2, length(key) - 2)
        if (key_kind(key) != 0) return 1
        tmp = substr(tmp, RSTART + RLENGTH)
      }
      return 0
    }
    function quoted_end(s, len, start, q,    i, c) {
      i = start + 1
      while (i <= len) {
        c = substr(s, i, 1)
        if (c == "\\") { i += 2; continue }
        if (c == q) return i
        i++
      }
      return len
    }
    function unquoted_end(s, len, start,    i, j, c, tail, k) {
      i = start
      while (i <= len) {
        c = substr(s, i, 1)
        if (c == " " || c == "\t" || c == "," || c == ";") {
          j = i + 1
          while (j <= len && (substr(s, j, 1) == " " || substr(s, j, 1) == "\t" || substr(s, j, 1) == "," || substr(s, j, 1) == ";")) j++
          if (j > len) return len
          tail = substr(s, j)
          if (match(tail, /^("?[A-Za-z_][A-Za-z0-9_.-]*"?[ \t]*[:=])/)) {
            k = substr(tail, RSTART, RLENGTH)
            sub(/[ \t]*[:=]$/, "", k)
            if (k ~ /^".*"$/) k = substr(k, 2, length(k) - 2)
            if (key_kind(k) != 0) return i - 1
          }
          i = j
          continue
        }
        i++
      }
      return len
    }
    function redact_fields(s,    len, out, pos, rest, mstart, mlen, kstart, token, keypart, key, vi, aftersep, q, qend, raw, kind, rep, vend) {
      len = length(s)
      out = ""
      pos = 1
      while (pos <= len) {
        rest = substr(s, pos)
        if (!match(rest, /("[A-Za-z_][A-Za-z0-9_.-]*"|[A-Za-z_][A-Za-z0-9_.-]*)[ \t]*[:=]/)) {
          out = out rest
          break
        }
        mstart = RSTART
        mlen = RLENGTH
        kstart = pos + mstart - 1
        token = substr(rest, mstart, mlen)
        if (substr(token, 1, 1) == "\"") {
          if (kstart > 1 && substr(s, kstart - 1, 1) == "\\") {
            out = out substr(s, pos, kstart - pos + 1)
            pos = kstart + 1
            continue
          }
        } else if (kstart > 1 && substr(s, kstart - 1, 1) ~ /[A-Za-z0-9_.-]/) {
          out = out substr(s, pos, kstart - pos + 1)
          pos = kstart + 1
          continue
        }
        keypart = token
        sub(/[ \t]*[:=]$/, "", keypart)
        key = keypart
        if (key ~ /^".*"$/) key = substr(key, 2, length(key) - 2)
        kind = key_kind(key)
        aftersep = kstart + mlen
        vi = aftersep
        while (vi <= len && (substr(s, vi, 1) == " " || substr(s, vi, 1) == "\t")) vi++
        if (kind == 0) {
          if (vi <= len && (substr(s, vi, 1) == "\"" || substr(s, vi, 1) == "\047")) {
            q = substr(s, vi, 1)
            qend = quoted_end(s, len, vi, q)
            raw = substr(s, vi + 1, qend - vi - 1)
            if (qend > vi && nested_sensitive(raw)) {
              out = out substr(s, pos, kstart - pos) token substr(s, aftersep, vi - aftersep) q "[REDACTED_FIELD]" q
              pos = qend + 1
              continue
            }
          }
          out = out substr(s, pos, aftersep - pos)
          pos = aftersep
          continue
        }
        rep = (kind == 1) ? "[REDACTED]" : "[REDACTED_FIELD]"
        if (vi <= len && (substr(s, vi, 1) == "\"" || substr(s, vi, 1) == "\047")) {
          q = substr(s, vi, 1)
          qend = quoted_end(s, len, vi, q)
          out = out substr(s, pos, kstart - pos) token substr(s, aftersep, vi - aftersep) q rep q
          pos = qend + 1
          continue
        }
        if (vi <= len) vend = unquoted_end(s, len, vi)
        else vend = vi - 1
        if (vi <= len && vend >= vi) {
          out = out substr(s, pos, kstart - pos) token substr(s, aftersep, vi - aftersep) rep
          pos = vend + 1
        } else {
          out = out substr(s, pos, aftersep - pos)
          pos = aftersep
        }
      }
      return out
    }
    {
      line = $0
      gsub(/\r/, "", line)
      gsub(/[\001-\010\013\014\016-\037\177]/, "", line)
      line = redact_secret_literals(line, "[REDACTED]")
      gsub(/[Bb]earer[[:space:]]+[A-Za-z0-9._~+\/-]+/, "[REDACTED_AUTH]", line)
      gsub(/[Bb]asic[[:space:]]+[A-Za-z0-9._~+\/-]+/, "[REDACTED_AUTH]", line)
      gsub(/https?:\/\/[^\/[:space:]@]+@/, "https://[REDACTED]@", line)
      line = redact_fields(line)
      if (length(line) > maxline) {
        line = substr(line, 1, maxline - 8) "...[cut]"
      }
      print line
    }
  '
}

emit_bounded_diagnostics() {
  local file="$1" max_bytes="${2:-16384}" marker=$'\n... [diagnostics truncated]\n'
  local size limit
  size="$(wc -c < "$file" 2>/dev/null || echo 0)"
  if [ "$size" -le "$max_bytes" ]; then
    cat "$file"
  else
    limit=$((max_bytes - ${#marker}))
    [ "$limit" -gt 0 ] || limit=0
    head -c "$limit" "$file"
    printf '%s' "$marker"
  fi
}

emit_redacted_bounded_diagnostics() {
  local env_file="$1" raw_file="$2" scratch="$3" max_line="$4" max_bytes="$5" final
  final="$(mktemp "${scratch%/}/deploy-diag-final.XXXXXX" 2>/dev/null)" || {
    echo "deploy_failure_diagnostics=scratch_unavailable"
    return 0
  }
  chmod 600 "$final"
  redact_diagnostics_stream "$env_file" "$max_line" < "$raw_file" > "$final"
  emit_bounded_diagnostics "$final" "$max_bytes"
  rm -f "$final"
}

capture_failed_release_diagnostics() {
  local deploy_dir="$1" env_file="$2" candidate_sha="$3" scratch="${4:-/tmp}"
  local project ids inspect_json selected count
  local max_containers=6 max_logs=12 max_line=240 max_bytes=16384
  local raw_out log_raw log_red status cid svc name
  : "$deploy_dir"

  raw_out="$(mktemp "${scratch%/}/deploy-diag-raw.XXXXXX" 2>/dev/null)" || {
    echo "deploy_failure_diagnostics=scratch_unavailable"
    return 0
  }
  chmod 600 "$raw_out"
  printf 'deploy_failure_diagnostics_begin=1\n' >> "$raw_out"
  printf 'deploy_failure_diagnostics_candidate_sha=%s\n' "$candidate_sha" >> "$raw_out"

  if ! command -v docker >/dev/null 2>&1; then
    echo "deploy_failure_diagnostics=docker_unavailable" >> "$raw_out"
    emit_redacted_bounded_diagnostics "$env_file" "$raw_out" "$scratch" "$max_line" "$max_bytes"
    rm -f "$raw_out"
    return 0
  fi
  if ! command -v jq >/dev/null 2>&1; then
    echo "deploy_failure_diagnostics=jq_unavailable" >> "$raw_out"
    emit_redacted_bounded_diagnostics "$env_file" "$raw_out" "$scratch" "$max_line" "$max_bytes"
    rm -f "$raw_out"
    return 0
  fi
  project="$(env_value "$env_file" PRODUCTION_PROJECT 2>/dev/null || true)"
  if [[ ! "$project" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]]; then
    echo "deploy_failure_diagnostics=project_unavailable" >> "$raw_out"
    emit_redacted_bounded_diagnostics "$env_file" "$raw_out" "$scratch" "$max_line" "$max_bytes"
    rm -f "$raw_out"
    return 0
  fi

  log_raw="$(mktemp "${scratch%/}/deploy-diag-log.XXXXXX" 2>/dev/null)" || {
    echo "deploy_failure_diagnostics=scratch_unavailable" >> "$raw_out"
    emit_redacted_bounded_diagnostics "$env_file" "$raw_out" "$scratch" "$max_line" "$max_bytes"
    rm -f "$raw_out"
    return 0
  }
  log_red="$(mktemp "${scratch%/}/deploy-diag-logred.XXXXXX" 2>/dev/null)" || {
    rm -f "$log_raw"
    echo "deploy_failure_diagnostics=scratch_unavailable" >> "$raw_out"
    emit_redacted_bounded_diagnostics "$env_file" "$raw_out" "$scratch" "$max_line" "$max_bytes"
    rm -f "$raw_out"
    return 0
  }
  chmod 600 "$log_raw" "$log_red"

  if ! ids="$(timeout 3s docker ps --all --quiet --filter "label=com.docker.compose.project=$project" 2>/dev/null)"; then
    echo "deploy_failure_diagnostics=ps_unavailable" >> "$raw_out"
    emit_redacted_bounded_diagnostics "$env_file" "$raw_out" "$scratch" "$max_line" "$max_bytes"
    rm -f "$raw_out" "$log_raw" "$log_red"
    return 0
  fi
  ids="$(printf '%s\n' "$ids" | awk '/^[0-9a-f]{12,64}$/ { if (n < 64) print; n++ }')"
  if [ -z "$ids" ]; then
    echo "deploy_failure_diagnostics=no_containers project=$project" >> "$raw_out"
    emit_redacted_bounded_diagnostics "$env_file" "$raw_out" "$scratch" "$max_line" "$max_bytes"
    rm -f "$raw_out" "$log_raw" "$log_red"
    return 0
  fi

  # shellcheck disable=SC2086
  inspect_json="$(timeout 3s docker inspect $ids 2>/dev/null)" || inspect_json=""
  if [ -z "$inspect_json" ]; then
    echo "deploy_failure_diagnostics=inspect_unavailable" >> "$raw_out"
    emit_redacted_bounded_diagnostics "$env_file" "$raw_out" "$scratch" "$max_line" "$max_bytes"
    rm -f "$raw_out" "$log_raw" "$log_red"
    return 0
  fi
  selected="$(printf '%s' "$inspect_json" | jq -c --arg project "$project" --argjson max "$max_containers" '
    [ .[] | select((.Config.Labels["com.docker.compose.project"] // "") == $project) |
      {
        id: (.Id // ""),
        name: ((.Name // "") | ltrimstr("/")),
        service: (.Config.Labels["com.docker.compose.service"] // "unknown"),
        status: (.State.Status // "unknown"),
        exit_code: (.State.ExitCode // 0),
        oom_killed: (.State.OOMKilled // false),
        restart_count: (.RestartCount // 0),
        health: (.State.Health.Status // "none"),
        failing_streak: (.State.Health.FailingStreak // 0),
        error: (.State.Error // ""),
        health_output: ((.State.Health.Log // []) | if length > 0 then (.[-1].Output // "") else "" end)
      }
      | select((.status == "restarting") or (.status == "dead") or
               ((.status == "exited") and (.exit_code != 0)) or
               (.health == "unhealthy") or (.oom_killed == true) or (.restart_count > 0))
    ] | sort_by(.service, .name) | .[:$max]
  ' 2>/dev/null)" || selected=""
  if [ -z "$selected" ]; then
    echo "deploy_failure_diagnostics=inspect_parse_unavailable" >> "$raw_out"
    emit_redacted_bounded_diagnostics "$env_file" "$raw_out" "$scratch" "$max_line" "$max_bytes"
    rm -f "$raw_out" "$log_raw" "$log_red"
    return 0
  fi

  count="$(printf '%s' "$selected" | jq 'length' 2>/dev/null || echo 0)"
  {
    echo "deploy_failure_diagnostics=available"
    echo "deploy_failure_diagnostics_selected=$count"
    if [ "$count" -gt 0 ]; then
      printf '%s' "$selected" | jq -r '.[] |
        "deploy_failure_container service=\(.service) container=\(.name) state=\(.status) exit_code=\(.exit_code) oom_killed=\(.oom_killed) restart_count=\(.restart_count) health=\(.health) failing_streak=\(.failing_streak) error=\(.error | gsub("[\r\n\t]+";" ")) health_last_output=\(.health_output | gsub("[\r\n\t]+";" "))"'
    fi
  } | redact_diagnostics_stream "$env_file" "$max_line" >> "$raw_out"

  if [ "$count" -gt 0 ]; then
    while IFS=$'\t' read -r cid svc name; do
      [ -n "$cid" ] || continue
      printf 'deploy_failure_logs_begin service=%s container=%s lines_max=%s\n' "$svc" "$name" "$max_logs" >> "$raw_out"
      if timeout 2s docker logs --timestamps --tail "$max_logs" "$cid" > "$log_raw" 2>&1; then
        printf 'deploy_failure_logs_status=ok service=%s\n' "$svc" >> "$raw_out"
      else
        status=$?
        printf 'deploy_failure_logs_status=unavailable_%s service=%s\n' "$status" "$svc" >> "$raw_out"
      fi
      redact_diagnostics_stream "$env_file" "$max_line" < "$log_raw" > "$log_red"
      head -n "$max_logs" "$log_red" >> "$raw_out"
      printf 'deploy_failure_logs_end service=%s\n' "$svc" >> "$raw_out"
    done < <(printf '%s' "$selected" | jq -r '.[] | [.id, .service, .name] | @tsv')
  fi

  echo "deploy_failure_diagnostics_end=1" >> "$raw_out"
  emit_redacted_bounded_diagnostics "$env_file" "$raw_out" "$scratch" "$max_line" "$max_bytes"
  rm -f "$raw_out" "$log_raw" "$log_red"
}

# Run capture in a child with a hard timeout. Diagnostics are always
# best-effort: failures/timeouts return success so automatic rollback proceeds.
run_release_failure_diagnostics() {
  local deploy_dir="$1" env_file="$2" candidate_sha="$3" scratch="$4"
  local timeout_seconds="${RELEASE_FAILURE_DIAGNOSTICS_TIMEOUT_SECONDS:-5}" rc=0 out final
  [[ "$timeout_seconds" =~ ^[0-9]+$ ]] && [ "$timeout_seconds" -ge 1 ] && [ "$timeout_seconds" -le 30 ] \
    || timeout_seconds=5
  command -v timeout >/dev/null 2>&1 || {
    echo "deploy_failure_diagnostics=timeout_unavailable"
    return 0
  }
  out="$(mktemp "${scratch%/}/deploy-diag-run.XXXXXX" 2>/dev/null)" || {
    echo "deploy_failure_diagnostics=scratch_unavailable"
    return 0
  }
  timeout --kill-after=1s "$timeout_seconds" bash -c '
    set -u
    source "$1"
    shift
    capture_failed_release_diagnostics "$@" || true
  ' _ "$PRODUCTION_COMMON_FILE" "$deploy_dir" "$env_file" "$candidate_sha" "$scratch" >"$out" 2>&1 || rc=$?

  if [ -s "$out" ] || [ "$rc" -ne 0 ]; then
    final="$(mktemp "${scratch%/}/deploy-diag-report.XXXXXX" 2>/dev/null)" || final=""
    if [ -n "$final" ]; then
      {
        [ "$rc" -eq 0 ] || echo "deploy_failure_diagnostics=timeout_or_failed rc=$rc"
        [ ! -s "$out" ] || cat "$out"
      } | redact_diagnostics_stream "$env_file" 240 > "$final"
      emit_bounded_diagnostics "$final" 16384
      rm -f "$final"
    else
      echo "deploy_failure_diagnostics=scratch_unavailable"
    fi
  else
    echo "deploy_failure_diagnostics=empty"
  fi
  rm -f "$out"
  return 0
}

# Preserve the original failure signal, capture diagnostics before rollback,
# then attempt the existing automatic rollback to current.env.
handle_candidate_release_failure() {
  local deploy_dir="$1" base_env="$2" target_sha="$3" merged="$4" scratch="$5" current="$6" prior_merged="$7"
  echo "deploy_failed_candidate_sha=$target_sha" >&2
  run_release_failure_diagnostics "$deploy_dir" "$merged" "$target_sha" "$scratch" || true
  if [ -f "$current" ]; then
    echo "automatic_rollback_starting=current.env" >&2
    local prior_sha
    prior_sha="$(env_value "$current" RELEASE_CANDIDATE_SHA || true)"
    if rollback_release_with_files \
      "$deploy_dir" "$base_env" "$merged" "$current" "$prior_merged" "$scratch/auto-rollback"; then
      echo "automatic_rollback_succeeded_candidate_sha=$prior_sha" >&2
    else
      echo "automatic_rollback_failed_candidate_sha=$prior_sha" >&2
    fi
  else
    echo "automatic_rollback_unavailable=no_previous_release" >&2
  fi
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
# ---------------------------------------------------------------------------
# Deployment-file snapshots and deterministic rollback file/schema handling.

deployment_required_paths() {
  cat <<'EOF'
docker-compose.yml
docker-compose.r2.yml
Caddyfile
scripts/deploy/production-common.sh
scripts/deploy/deploy-production.sh
scripts/deploy/rollback-production.sh
scripts/deploy/run-production-job.sh
scripts/deploy/cutover-legacy-waha.sh
observability/prometheus.yml
observability/alerts.yml
observability/blackbox.yml.tmpl
observability/alertmanager.yml.tmpl
observability/render-template.sh
scripts/observability/backup-metrics-lib.sh
scripts/observability/backup-failure-hook.sh
scripts/observability/backup-with-metrics.sh
scripts/observability/alert-test-lib.sh
scripts/observability/scan-logs.sh
scripts/observability/test-alert.sh
EOF
}

deployment_snapshot_dir() {
  local deploy_dir="$1" sha="$2"
  [[ "$sha" =~ ^[0-9a-f]{40}$ ]] || return 1
  printf '%s/releases/deployment-snapshots/%s\n' "$deploy_dir" "$sha"
}

collect_deployment_file_paths() {
  local deploy_dir="$1" rel path
  for rel in docker-compose.yml docker-compose.r2.yml Caddyfile; do
    [[ -f "$deploy_dir/$rel" && ! -L "$deploy_dir/$rel" ]] || {
      echo "deployment_snapshot=failed missing_or_symlink path=$rel" >&2
      return 1
    }
    printf '%s\n' "$rel"
  done
  for rel in scripts/deploy observability scripts/observability; do
    [[ -d "$deploy_dir/$rel" && ! -L "$deploy_dir/$rel" ]] || {
      echo "deployment_snapshot=failed missing_or_symlink path=$rel" >&2
      return 1
    }
    if find "$deploy_dir/$rel" -type l -print -quit 2>/dev/null | grep -q .; then
      echo "deployment_snapshot=failed symlink path=$rel" >&2
      return 1
    fi
  done
  while IFS= read -r path; do
    rel="${path#$deploy_dir/}"
    printf '%s\n' "$rel"
  done < <(find "$deploy_dir/scripts/deploy" -maxdepth 1 -type f 2>/dev/null | LC_ALL=C sort)
  while IFS= read -r path; do
    rel="${path#$deploy_dir/}"
    printf '%s\n' "$rel"
  done < <(find "$deploy_dir/observability" -maxdepth 1 -type f 2>/dev/null | LC_ALL=C sort)
  while IFS= read -r path; do
    rel="${path#$deploy_dir/}"
    printf '%s\n' "$rel"
  done < <(find "$deploy_dir/scripts/observability" -type f 2>/dev/null | LC_ALL=C sort)
}

verify_deployment_snapshot_at() {
  local snapshot="$1" expected_sha="$2" rel req actual expected line
  local list_file
  [[ -d "$snapshot" && ! -L "$snapshot" ]] || {
    echo "deployment_snapshot_verify=failed reason=missing" >&2
    return 1
  }
  for rel in META SHA256SUMS; do
    [[ -f "$snapshot/$rel" && ! -L "$snapshot/$rel" ]] || {
      echo "deployment_snapshot_verify=failed reason=$rel" >&2
      return 1
    }
  done
  if ! grep -Fqx 'DEPLOYMENT_SNAPSHOT_VERSION=1' "$snapshot/META" \
    || ! grep -Fqx "DEPLOYMENT_SNAPSHOT_SOURCE_SHA=$expected_sha" "$snapshot/META"; then
    echo "deployment_snapshot_verify=failed reason=metadata_mismatch" >&2
    return 1
  fi
  if find "$snapshot" -type l -print -quit 2>/dev/null | grep -q .; then
    echo "deployment_snapshot_verify=failed reason=symlink" >&2
    return 1
  fi
  list_file="$(mktemp "$snapshot/.verify-list.XXXXXX" 2>/dev/null)" || {
    echo "deployment_snapshot_verify=failed reason=scratch_unavailable" >&2
    return 1
  }
  chmod 600 "$list_file"
  while IFS= read -r line || [[ -n "$line" ]]; do
    [[ -n "$line" ]] || continue
    if [[ ! "$line" =~ ^[0-9a-f]{64}[[:space:]][[:space:]]([A-Za-z0-9._/-]+)$ ]]; then
      rm -f "$list_file"
      echo "deployment_snapshot_verify=failed reason=manifest_format" >&2
      return 1
    fi
    rel="${BASH_REMATCH[1]}"
    case "$rel" in
      /*|*..*|*//*) rm -f "$list_file"; echo "deployment_snapshot_verify=failed reason=path_unsafe" >&2; return 1 ;;
    esac
    [[ -f "$snapshot/$rel" && ! -L "$snapshot/$rel" ]] || {
      rm -f "$list_file"
      echo "deployment_snapshot_verify=failed reason=missing_file" >&2
      return 1
    }
    printf '%s\n' "$rel" >> "$list_file"
  done < "$snapshot/SHA256SUMS"
  if [ ! -s "$list_file" ]; then
    rm -f "$list_file"
    echo "deployment_snapshot_verify=failed reason=empty_manifest" >&2
    return 1
  fi
  actual="$(find "$snapshot" -type f ! -name SHA256SUMS ! -name META ! -name '.verify-list.*' -printf '%P\n' 2>/dev/null | LC_ALL=C sort)"
  expected="$(LC_ALL=C sort -u "$list_file")"
  if [ "$actual" != "$expected" ] || [ "$(wc -l < "$list_file")" -ne "$(printf '%s\n' "$expected" | wc -l)" ]; then
    rm -f "$list_file"
    echo "deployment_snapshot_verify=failed reason=extra_or_duplicate_files" >&2
    return 1
  fi
  while IFS= read -r req; do
    if ! awk -v p="$req" '$2 == p { found = 1 } END { exit(found ? 0 : 1) }' "$snapshot/SHA256SUMS"; then
      rm -f "$list_file"
      echo "deployment_snapshot_verify=failed reason=missing_required:$req" >&2
      return 1
    fi
  done < <(deployment_required_paths)
  if ! (cd "$snapshot" && sha256sum -c --strict SHA256SUMS >/dev/null 2>&1); then
    rm -f "$list_file"
    echo "deployment_snapshot_verify=failed reason=hash_mismatch" >&2
    return 1
  fi
  rm -f "$list_file"
  return 0
}

verify_deployment_snapshot() {
  local deploy_dir="$1" expected_sha="$2" snapshot
  snapshot="$(deployment_snapshot_dir "$deploy_dir" "$expected_sha")" || {
    echo "deployment_snapshot_verify=failed reason=invalid_sha" >&2
    return 1
  }
  verify_deployment_snapshot_at "$snapshot" "$expected_sha"
}

snapshot_deployment_files() {
  local deploy_dir="$1" sha="$2" snapshot parent tmp list count rel req dir
  [[ "$sha" =~ ^[0-9a-f]{40}$ ]] || fail "snapshot source SHA must be 40 lowercase hex characters"
  prepare_deploy_paths "$deploy_dir"
  snapshot="$(deployment_snapshot_dir "$deploy_dir" "$sha")" || fail "invalid snapshot source SHA"
  parent="$deploy_dir/releases/deployment-snapshots"
  install -d -m 700 "$parent" || fail "cannot create deployment snapshot directory"
  if [ -e "$snapshot" ] || [ -L "$snapshot" ]; then
    verify_deployment_snapshot "$deploy_dir" "$sha" || fail "existing deployment snapshot is invalid"
    echo "deployment_snapshot=already_present source_sha=$sha sha256=$(sha256sum "$snapshot/SHA256SUMS" | awk '{print $1}')"
    return 0
  fi
  tmp="$(mktemp -d "$parent/.snapshot.XXXXXX")" || fail "cannot create temporary deployment snapshot"
  chmod 700 "$tmp"
  list="$tmp/.paths"
  if ! collect_deployment_file_paths "$deploy_dir" | LC_ALL=C sort -u > "$list"; then
    rm -rf "$tmp"
    fail "cannot collect deployment files for snapshot"
  fi
  chmod 600 "$list"
  while IFS= read -r req; do
    if ! grep -Fqx -- "$req" "$list"; then
      rm -rf "$tmp"
      fail "deployment snapshot cannot prove required file: $req"
    fi
  done < <(deployment_required_paths)
  while IFS= read -r rel; do
    [ -n "$rel" ] || continue
    dir="$(dirname "$rel")"
    if [ "$dir" != "." ]; then
      install -d -m 700 "$tmp/$dir" || { rm -rf "$tmp"; fail "cannot create snapshot subdirectory"; }
    fi
    cp -p "$deploy_dir/$rel" "$tmp/$rel" || { rm -rf "$tmp"; fail "cannot copy file into deployment snapshot"; }
  done < "$list"
  (
    cd "$tmp"
    while IFS= read -r rel; do
      [ -n "$rel" ] || continue
      sha256sum "$rel"
    done < .paths > SHA256SUMS
  ) || { rm -rf "$tmp"; fail "cannot hash deployment snapshot files"; }
  {
    echo 'DEPLOYMENT_SNAPSHOT_VERSION=1'
    echo "DEPLOYMENT_SNAPSHOT_SOURCE_SHA=$sha"
    echo "DEPLOYMENT_SNAPSHOT_CREATED_UTC=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  } > "$tmp/META"
  rm -f "$list"
  chmod 600 "$tmp/META" "$tmp/SHA256SUMS"
  if ! verify_deployment_snapshot_at "$tmp" "$sha"; then
    rm -rf "$tmp"
    fail "new deployment snapshot failed verification"
  fi
  mv "$tmp" "$snapshot" || { rm -rf "$tmp"; fail "cannot publish deployment snapshot"; }
  count="$(wc -l < "$snapshot/SHA256SUMS" | tr -d ' ')"
  echo "deployment_snapshot=created source_sha=$sha files=$count sha256=$(sha256sum "$snapshot/SHA256SUMS" | awk '{print $1}')"
}

remove_extra_deployment_files() {
  local deploy_dir="$1" snapshot="$2" rel path allowed
  allowed="$(mktemp "$deploy_dir/releases/.snapshot-allowed.XXXXXX")" || return 1
  chmod 600 "$allowed"
  awk '{print $2}' "$snapshot/SHA256SUMS" | LC_ALL=C sort -u > "$allowed"
  while IFS= read -r path; do
    rel="${path#$deploy_dir/}"
    if ! grep -Fqx -- "$rel" "$allowed"; then
      rm -f "$path" || { rm -f "$allowed"; return 1; }
    fi
  done < <(find "$deploy_dir/scripts/deploy" "$deploy_dir/scripts/observability" -type f 2>/dev/null | LC_ALL=C sort)
  while IFS= read -r path; do
    rel="${path#$deploy_dir/}"
    if ! grep -Fqx -- "$rel" "$allowed"; then
      rm -f "$path" || { rm -f "$allowed"; return 1; }
    fi
  done < <(find "$deploy_dir/observability" -maxdepth 1 -type f 2>/dev/null | LC_ALL=C sort)
  rm -f "$allowed"
  return 0
}

restore_deployment_files() {
  local deploy_dir="$1" sha="$2" snapshot stage rel dir count
  snapshot="$(deployment_snapshot_dir "$deploy_dir" "$sha")" || {
    echo "deployment_files_restore=failed reason=invalid_sha" >&2
    return 1
  }
  if ! verify_deployment_snapshot_at "$snapshot" "$sha"; then
    echo "deployment_files_restore=failed reason=snapshot_invalid" >&2
    return 1
  fi
  stage="$(mktemp -d "$deploy_dir/releases/.deployment-restore.XXXXXX")" || {
    echo "deployment_files_restore=failed reason=scratch_unavailable" >&2
    return 1
  }
  chmod 700 "$stage"
  while read -r _ rel; do
    [ -n "$rel" ] || continue
    dir="$(dirname "$rel")"
    if [ "$dir" != "." ]; then
      install -d -m 700 "$stage/$dir" || {
        rm -rf "$stage"
        echo "deployment_files_restore=failed reason=stage_mkdir" >&2
        return 1
      }
    fi
    cp -p "$snapshot/$rel" "$stage/$rel" || {
      rm -rf "$stage"
      echo "deployment_files_restore=failed reason=stage_copy" >&2
      return 1
    }
  done < "$snapshot/SHA256SUMS"
  while read -r _ rel; do
    [ -n "$rel" ] || continue
    dir="$(dirname "$rel")"
    if [ "$dir" != "." ]; then
      install -d -m 700 "$deploy_dir/$dir" || {
        rm -rf "$stage"
        echo "deployment_files_restore=failed reason=deploy_mkdir" >&2
        return 1
      }
    fi
    mv -f "$stage/$rel" "$deploy_dir/$rel" || {
      rm -rf "$stage"
      echo "deployment_files_restore=failed reason=install_failed" >&2
      return 1
    }
  done < "$snapshot/SHA256SUMS"
  rm -rf "$stage"
  if ! remove_extra_deployment_files "$deploy_dir" "$snapshot"; then
    echo "deployment_files_restore=failed reason=extra_cleanup" >&2
    return 1
  fi
  install -d -m 700 "$deploy_dir/observability" "$deploy_dir/scripts/deploy" "$deploy_dir/scripts/observability" || {
    echo "deployment_files_restore=failed reason=mkdir" >&2
    return 1
  }
  install -d -m 755 "$deploy_dir/observability/textfile" || {
    echo "deployment_files_restore=failed reason=textfile_mkdir" >&2
    return 1
  }
  chmod 755 "$deploy_dir/observability/textfile" || {
    echo "deployment_files_restore=failed reason=textfile_mode" >&2
    return 1
  }
  if ! (cd "$deploy_dir" && sha256sum -c --strict "$snapshot/SHA256SUMS" >/dev/null 2>&1); then
    echo "deployment_files_restore=failed reason=post_restore_hash" >&2
    return 1
  fi
  count="$(wc -l < "$snapshot/SHA256SUMS" | tr -d ' ')"
  echo "deployment_files_restore=ok source_sha=$sha files=$count"
}

verify_release_images_present() {
  local manifest="$1" key ref missing=0
  for key in API_IMAGE WEB_IMAGE WEB_TOOLS_IMAGE AGENT_RUNTIME_IMAGE EMAIL_RELAY_IMAGE OCR_WORKER_IMAGE; do
    ref="$(env_value "$manifest" "$key")"
    if [ -z "$ref" ]; then
      if [ "$key" = "OCR_WORKER_IMAGE" ]; then
        continue
      fi
      echo "rollback_previous_image=missing key=$key action=none" >&2
      missing=1
      continue
    fi
    if docker image inspect "$ref" >/dev/null 2>&1; then
      continue
    fi
    echo "rollback_previous_image=missing key=$key action=pull" >&2
    if ! docker pull "$ref" >/dev/null 2>&1; then
      echo "rollback_previous_image=unavailable key=$key action=pull_failed" >&2
      missing=1
      continue
    fi
    if ! docker image inspect "$ref" >/dev/null 2>&1; then
      echo "rollback_previous_image=unavailable key=$key action=inspect_after_pull" >&2
      missing=1
      continue
    fi
    echo "rollback_previous_image=pulled key=$key" >&2
  done
  if [ "$missing" = "1" ]; then
    echo "rollback_previous_images=unavailable action=pull_target_manifest_images" >&2
    return 1
  fi
  echo "rollback_previous_images=present" >&2
  return 0
}

emit_rollback_command_diagnostics() {
  local env_file="$1" out="$2" err="$3" scratch="$4" raw
  raw="$(mktemp "${scratch%/}/rollback-diag.XXXXXX" 2>/dev/null)" || {
    echo "rollback_diagnostics=unavailable" >&2
    return 0
  }
  chmod 600 "$raw"
  cat "$out" "$err" 2>/dev/null > "$raw" || true
  emit_redacted_bounded_diagnostics "$env_file" "$raw" "$scratch" 240 4096 >&2 || true
  rm -f "$raw"
}

query_rollback_schema_state() {
  local deploy_dir="$1" env_file="$2" out="$3" err="$4"
  compose_in_dir "$deploy_dir" "$env_file" exec -T postgres sh -eu -c \
    'PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -A -t -F "|" -v ON_ERROR_STOP=1 -c "SELECT version, dirty::text, (SELECT count(*) FROM knowledge_ingestion_jobs WHERE job_kind = '\''ocr'\'') FROM schema_migrations"' \
    >"$out" 2>"$err"
}

query_rollback_ledger_rows() {
  local deploy_dir="$1" env_file="$2" out="$3" err="$4"
  compose_in_dir "$deploy_dir" "$env_file" exec -T postgres sh -eu -c \
    'PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -A -t -v ON_ERROR_STOP=1 -c "SELECT count(*) FROM knowledge_ocr_cost_ledger"' \
    >"$out" 2>"$err"
}

prepare_rollback_schema() {
  local deploy_dir="$1" current_env="$2" scratch="$3"
  local out err line_count state version dirty ocr ledger ledger_out ledger_err steps
  install -d -m 700 "$scratch" || {
    echo "rollback_schema_guard=unproven reason=scratch_unavailable" >&2
    return 1
  }
  out="$scratch/schema-state.out"
  err="$scratch/schema-state.err"
  if ! query_rollback_schema_state "$deploy_dir" "$current_env" "$out" "$err"; then
    echo "rollback_schema_guard=unproven reason=query_failed" >&2
    emit_rollback_command_diagnostics "$current_env" "$out" "$err" "$scratch"
    return 1
  fi
  line_count="$(awk 'NF { n++ } END { print n + 0 }' "$out")"
  if [ "$line_count" != "1" ]; then
    echo "rollback_schema_guard=unproven reason=unexpected_rows" >&2
    return 1
  fi
  state="$(tr -d '\r' < "$out")"
  if [[ ! "$state" =~ ^([0-9]+)\|(true|false)\|([0-9]+)$ ]]; then
    echo "rollback_schema_guard=unproven reason=unparseable_state" >&2
    return 1
  fi
  version="${BASH_REMATCH[1]}"
  dirty="${BASH_REMATCH[2]}"
  ocr="${BASH_REMATCH[3]}"
  if [ "$dirty" != "false" ]; then
    echo "rollback_schema_guard=dirty_schema version=$version" >&2
    return 1
  fi
  if [ "$version" = "16" ]; then
    if [ "$ocr" != "0" ]; then
      echo "rollback_schema_guard=ocr_jobs_present version=16 count=$ocr" >&2
      return 1
    fi
    echo "rollback_schema_guard=ok version=16" >&2
    return 0
  fi
  case "$version" in
    17|18) ;;
    *)
      echo "rollback_schema_guard=unsupported_schema_version version=$version" >&2
      return 1
      ;;
  esac
  if [ "$ocr" != "0" ]; then
    echo "rollback_schema_guard=ocr_jobs_present version=$version count=$ocr" >&2
    return 1
  fi
  steps=1
  if [ "$version" = "18" ]; then
    ledger_out="$scratch/ledger-count.out"
    ledger_err="$scratch/ledger-count.err"
    if ! query_rollback_ledger_rows "$deploy_dir" "$current_env" "$ledger_out" "$ledger_err"; then
      echo "rollback_schema_guard=unproven reason=ledger_query_failed" >&2
      emit_rollback_command_diagnostics "$current_env" "$ledger_out" "$ledger_err" "$scratch"
      return 1
    fi
    ledger="$(tr -d '\r' < "$ledger_out")"
    [[ "$ledger" =~ ^[0-9]+$ ]] || {
      echo "rollback_schema_guard=unproven reason=ledger_count_unparseable" >&2
      return 1
    }
    if [ "$ledger" != "0" ]; then
      echo "rollback_schema_guard=ledger_rows_present version=18 count=$ledger" >&2
      return 1
    fi
    steps=2
  fi
  echo "rollback_schema_down=starting from=$version to=16" >&2
  if ! compose_in_dir "$deploy_dir" "$current_env" run --rm -T --no-deps \
    --entrypoint /app/migrate migrate -direction down -steps "$steps" >"$out" 2>"$err"; then
    echo "rollback_schema_down=failed" >&2
    emit_rollback_command_diagnostics "$current_env" "$out" "$err" "$scratch"
    return 1
  fi
  if ! query_rollback_schema_state "$deploy_dir" "$current_env" "$out" "$err"; then
    echo "rollback_schema_down=postcheck_failed reason=query_failed" >&2
    emit_rollback_command_diagnostics "$current_env" "$out" "$err" "$scratch"
    return 1
  fi
  line_count="$(awk 'NF { n++ } END { print n + 0 }' "$out")"
  state="$(tr -d '\r' < "$out")"
  if [ "$line_count" != "1" ] || [[ ! "$state" =~ ^16\|false\|0$ ]]; then
    echo "rollback_schema_down=postcheck_failed reason=expected_16_clean" >&2
    return 1
  fi
  echo "rollback_schema_down=ok version=16" >&2
  return 0
}

verify_previous_schema_ready() {
  local deploy_dir="$1" env_file="$2" work="$3"
  local out err
  install -d -m 700 "$work" || {
    echo "rollback_schema_ready=failed reason=scratch_unavailable" >&2
    return 1
  }
  out="$work/previous-schema-verify.out"
  err="$work/previous-schema-verify.err"
  if ! compose_in_dir "$deploy_dir" "$env_file" run --rm -T --no-deps \
    --entrypoint /app/migrate migrate -direction verify >"$out" 2>"$err"; then
    echo "rollback_schema_ready=failed reason=migration_verify" >&2
    emit_rollback_command_diagnostics "$env_file" "$out" "$err" "$work"
    return 1
  fi
  if ! tr -d '\r' < "$out" | grep -Fq 'database migration verified: version=16 dirty=false'; then
    echo "rollback_schema_ready=failed reason=unexpected_output" >&2
    emit_rollback_command_diagnostics "$env_file" "$out" "$err" "$work"
    return 1
  fi
  echo "rollback_schema_ready=ok version=16" >&2
  return 0
}

rollback_release_with_files() {
  local deploy_dir="$1" base_env="$2" current_schema_env="$3" target_manifest="$4" target_merged="$5" work="$6"
  local target_sha
  install -d -m 700 "$work" || {
    echo "rollback_failed=scratch_unavailable" >&2
    return 1
  }
  if [ ! -f "$target_manifest" ]; then
    echo "rollback_failed=target_manifest_missing" >&2
    return 1
  fi
  if ! ( validate_release_manifest "$target_manifest" ); then
    echo "rollback_failed=target_manifest_invalid" >&2
    return 1
  fi
  target_sha="$(env_value "$target_manifest" RELEASE_CANDIDATE_SHA)"
  if ! verify_deployment_snapshot "$deploy_dir" "$target_sha"; then
    echo "rollback_failed=snapshot_invalid" >&2
    return 1
  fi
  if ! verify_release_images_present "$target_manifest"; then
    echo "rollback_failed=previous_image_unavailable action=pull_target_manifest_images_failed" >&2
    return 1
  fi
  if ! prepare_rollback_schema "$deploy_dir" "$current_schema_env" "$work/schema"; then
    echo "rollback_failed=schema_guard_or_down" >&2
    return 1
  fi
  if ! restore_deployment_files "$deploy_dir" "$target_sha"; then
    echo "rollback_failed=deployment_files_restore" >&2
    return 1
  fi
  if ! render_merged_env "$base_env" "$target_manifest" "$target_merged"; then
    echo "rollback_failed=render_target_env" >&2
    return 1
  fi
  if ! verify_previous_schema_ready "$deploy_dir" "$target_merged" "$work/schema"; then
    echo "rollback_failed=previous_schema_mismatch" >&2
    return 1
  fi
  if ! apply_release "$deploy_dir" "$base_env" "$target_manifest" "$target_merged"; then
    echo "rollback_failed=apply_previous_release" >&2
    return 1
  fi
  return 0
}
