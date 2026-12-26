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
      RELEASE_CANDIDATE_SHA=*|API_IMAGE=*|WEB_IMAGE=*|WEB_TOOLS_IMAGE=*|AGENT_RUNTIME_IMAGE=*) ;;
      *) fail "release manifest contains unexpected key" ;;
    esac
    key="${line%%=*}"
    if [[ "$key" == "RELEASE_CANDIDATE_SHA" ]]; then
      [[ "${line#*=}" =~ ^[0-9a-f]{40}$ ]] || fail "RELEASE_CANDIDATE_SHA must be 40 lowercase hex characters"
    fi
  done < "$file"
  local sha api web web_tools agent
  sha="$(env_value "$file" RELEASE_CANDIDATE_SHA)"
  api="$(env_value "$file" API_IMAGE)"
  web="$(env_value "$file" WEB_IMAGE)"
  web_tools="$(env_value "$file" WEB_TOOLS_IMAGE)"
  agent="$(env_value "$file" AGENT_RUNTIME_IMAGE)"
  [[ "$sha" =~ ^[0-9a-f]{40}$ ]] || fail "release manifest is missing a valid RELEASE_CANDIDATE_SHA"
  validate_digest_ref API_IMAGE "$api"
  validate_digest_ref WEB_IMAGE "$web"
  validate_digest_ref WEB_TOOLS_IMAGE "$web_tools"
  validate_digest_ref AGENT_RUNTIME_IMAGE "$agent"
}

validate_base_env() {
  local file="$1"
  [[ -f "$file" && -r "$file" ]] || fail "production base env file is not readable"
  local key value
  for key in CADDY_IMAGE POSTGRES_IMAGE REDIS_IMAGE WAHA_IMAGE; do
    value="$(env_value "$file" "$key")"
    validate_digest_ref "$key" "$value"
  done
}

render_merged_env() {
  local base="$1" manifest="$2" out="$3"
  grep -Ev '^(RELEASE_CANDIDATE_SHA|API_IMAGE|WEB_IMAGE|WEB_TOOLS_IMAGE|AGENT_RUNTIME_IMAGE)=' "$base" > "$out" || true
  cat "$manifest" >> "$out"
  chmod 600 "$out"
}

compose_in_dir() {
  local deploy_dir="$1" env_file="$2"
  shift 2
  (
    cd "$deploy_dir"
    docker compose -f docker-compose.yml --env-file "$env_file" "$@"
  )
}

apply_release() {
  local deploy_dir="$1" base_env="$2" manifest="$3" merged="$4"
  validate_release_manifest "$manifest"
  render_merged_env "$base_env" "$manifest" "$merged"
  compose_in_dir "$deploy_dir" "$merged" config --quiet >/dev/null
  compose_in_dir "$deploy_dir" "$merged" pull >/dev/null
  compose_in_dir "$deploy_dir" "$merged" up -d --wait --wait-timeout 600
}

prepare_deploy_paths() {
  local deploy_dir="$1"
  [[ -n "$deploy_dir" ]] || fail "PRODUCTION_DEPLOY_DIR is required"
  [[ "$deploy_dir" == /* ]] || fail "PRODUCTION_DEPLOY_DIR must be an absolute path"
  [[ -d "$deploy_dir" ]] || fail "production deploy directory does not exist"
  [[ -f "$deploy_dir/docker-compose.yml" ]] || fail "production compose file is missing from deploy directory"
  [[ -f "$deploy_dir/Caddyfile" ]] || fail "production Caddyfile is missing from deploy directory"
  install -d -m 700 "$deploy_dir/releases"
}
