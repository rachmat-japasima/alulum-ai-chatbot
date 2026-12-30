#!/usr/bin/env bash
# Shared helpers for WS2 backup/restore scripts. Never prints secrets or
# rendered environment values.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=../deploy/production-common.sh
source "$SCRIPT_DIR/../deploy/production-common.sh"

TEMP_DIRS=()
STAGING_DIR=""
RUN_DIR=""
LOCK_FD_OPEN=0

cleanup_temp_dirs() {
  local d
  for d in "${TEMP_DIRS[@]:-}"; do
    [ -n "$d" ] && rm -rf -- "$d"
  done
  TEMP_DIRS=()
}

cleanup_staging_dir() {
  local d
  for d in "${STAGING_DIR:-}" "${RUN_DIR:-}"; do
    if [ -n "$d" ] && [ -d "$d" ]; then
      rm -rf -- "$d"
    fi
  done
  STAGING_DIR=""
  RUN_DIR=""
}

load_backup_config() {
  local config="$1"
  [[ "$config" == /* ]] || fail "BACKUP_CONFIG must be an absolute path"
  [[ -f "$config" && -r "$config" ]] || fail "backup config is not readable"
  local line key value
  while IFS= read -r line || [[ -n "$line" ]]; do
    line="${line%$'\r'}"
    [[ -z "$line" || "$line" =~ ^[[:space:]]*# ]] && continue
    [[ "$line" == *=* ]] || fail "backup config contains a malformed line"
    key="${line%%=*}"
    value="${line#*=}"
    case "$key" in
      BACKUP_STAGING_DIR|BACKUP_STAGING_MAX_BYTES|BACKUP_ENCRYPTION_KEY_FILE|\
      BACKUP_R2_ENDPOINT|BACKUP_R2_BUCKET|BACKUP_R2_PREFIX|BACKUP_R2_REGION|\
      BACKUP_R2_ACCESS_KEY_ID|BACKUP_R2_SECRET_ACCESS_KEY|\
      BACKUP_RETENTION_DAYS|BACKUP_FAILURE_HOOK|\
      BACKUP_COMPOSE_FILE|BACKUP_ENV_FILE|BACKUP_BASE_ENV_FILE|\
      BACKUP_RELEASE_MANIFEST|BACKUP_TOOL_IMAGE|BACKUP_DRILL_MODE|\
      BACKUP_WAHA_SESSION_DIR)
        ;;
      *) fail "backup config contains an unexpected key: $key" ;;
    esac
    printf -v "$key" '%s' "$value"
  done < "$config"
}

validate_backup_r2_config() {
  local allow_loopback="0"
  [ "${BACKUP_DRILL_MODE:-0}" = "1" ] && allow_loopback="1"
  BACKUP_R2_REGION="${BACKUP_R2_REGION:-}"
  validate_r2_endpoint BACKUP_R2_ENDPOINT "${BACKUP_R2_ENDPOINT:-}" "$allow_loopback"
  validate_r2_bucket BACKUP_R2_BUCKET "${BACKUP_R2_BUCKET:-}"
  validate_r2_prefix BACKUP_R2_PREFIX "${BACKUP_R2_PREFIX:-}" 0
  validate_r2_region BACKUP_R2_REGION "$BACKUP_R2_REGION"
  validate_r2_credential BACKUP_R2_ACCESS_KEY_ID "${BACKUP_R2_ACCESS_KEY_ID:-}"
  validate_r2_credential BACKUP_R2_SECRET_ACCESS_KEY "${BACKUP_R2_SECRET_ACCESS_KEY:-}"
}

validate_common_config() {
  require_cmd docker
  require_cmd jq
  require_cmd openssl
  require_cmd python3
  require_cmd sha256sum
  require_cmd flock
  require_cmd stat
  require_cmd date
  require_cmd find
  require_cmd tar
  require_cmd du
  require_cmd realpath
  [[ -n "${BACKUP_STAGING_DIR:-}" && "$BACKUP_STAGING_DIR" == /* && "$BACKUP_STAGING_DIR" != "/" ]] \
    || fail "BACKUP_STAGING_DIR must be an absolute non-root path"
  if [ -n "${BACKUP_WAHA_SESSION_DIR:-}" ]; then
    [[ "$BACKUP_WAHA_SESSION_DIR" == /* && "$BACKUP_WAHA_SESSION_DIR" != "/" ]] \
      || fail "BACKUP_WAHA_SESSION_DIR must be an absolute non-root path"
  fi
  BACKUP_STAGING_MAX_BYTES="${BACKUP_STAGING_MAX_BYTES:-2147483648}"
  [[ "$BACKUP_STAGING_MAX_BYTES" =~ ^[0-9]+$ ]] && [ "$BACKUP_STAGING_MAX_BYTES" -ge 1048576 ] \
    || fail "BACKUP_STAGING_MAX_BYTES must be an integer of at least 1 MiB"
  [[ -n "${BACKUP_ENCRYPTION_KEY_FILE:-}" && "$BACKUP_ENCRYPTION_KEY_FILE" == /* ]] \
    || fail "BACKUP_ENCRYPTION_KEY_FILE must be an absolute path"
  [[ -f "$BACKUP_ENCRYPTION_KEY_FILE" && -r "$BACKUP_ENCRYPTION_KEY_FILE" && -s "$BACKUP_ENCRYPTION_KEY_FILE" ]] \
    || fail "BACKUP_ENCRYPTION_KEY_FILE must be a readable non-empty regular file"
  local mode
  mode="$(stat -c '%a' "$BACKUP_ENCRYPTION_KEY_FILE")"
  [[ "$mode" =~ ^[0-7]+$ ]] || fail "cannot determine encryption key file mode"
  (( (8#$mode & 077) == 0 )) || fail "encryption key file must not be group/world accessible (use 0600 or 0400)"
  BACKUP_RETENTION_DAYS="${BACKUP_RETENTION_DAYS:-30}"
  [[ "$BACKUP_RETENTION_DAYS" =~ ^[0-9]+$ ]] || fail "BACKUP_RETENTION_DAYS must be an integer"
  (( BACKUP_RETENTION_DAYS >= 30 )) || fail "BACKUP_RETENTION_DAYS must be at least 30"
  [[ -n "${BACKUP_FAILURE_HOOK:-}" && "$BACKUP_FAILURE_HOOK" == /* && -x "$BACKUP_FAILURE_HOOK" ]] \
    || fail "BACKUP_FAILURE_HOOK must be an absolute executable path"
  validate_backup_r2_config
}

validate_waha_session_source_dir() {
  [[ -n "${BACKUP_WAHA_SESSION_DIR:-}" ]] \
    || fail "BACKUP_WAHA_SESSION_DIR is required for backup"
  [[ "$BACKUP_WAHA_SESSION_DIR" == /* && "$BACKUP_WAHA_SESSION_DIR" != "/" ]] \
    || fail "BACKUP_WAHA_SESSION_DIR must be an absolute non-root path"
  [[ -d "$BACKUP_WAHA_SESSION_DIR" && ! -L "$BACKUP_WAHA_SESSION_DIR" ]] \
    || fail "BACKUP_WAHA_SESSION_DIR must be an existing non-symlink directory"
  realpath -e -- "$BACKUP_WAHA_SESSION_DIR" >/dev/null 2>&1 \
    || fail "BACKUP_WAHA_SESSION_DIR cannot be resolved"
}

validate_backup_config() {
  validate_common_config
  validate_waha_session_source_dir
  install -d -m 700 "$BACKUP_STAGING_DIR"
  [[ -n "${BACKUP_COMPOSE_FILE:-}" ]] || fail "BACKUP_COMPOSE_FILE is required"
}

validate_rendered_bucket_separation() {
  local driver knowledge_bucket
  driver="$(jq -r '.services.api.environment.KNOWLEDGE_STORAGE_DRIVER // "fs"' <<<"$RENDERED_JSON")"
  [ "$driver" = "r2" ] || return 0
  knowledge_bucket="$(jq -r '.services.api.environment.KNOWLEDGE_R2_BUCKET // empty' <<<"$RENDERED_JSON")"
  validate_r2_bucket_separation "$knowledge_bucket" "${BACKUP_R2_BUCKET:-}"
}

notify_failure() {
  local operation="$1" run_id="$2" step="$3" status="$4"
  echo "BACKUP_FAILED operation=${operation} run_id=${run_id:-unknown} step=${step} exit_code=${status}" >&2
  local hook="${BACKUP_FAILURE_HOOK:-}"
  if [ -n "$hook" ] && [ -x "$hook" ]; then
    if "$hook" "$operation" "${run_id:-unknown}" "$step" "$status" >&2; then
      echo "backup_failure_hook=delivered" >&2
    else
      echo "backup_failure_hook=failed" >&2
    fi
  else
    echo "backup_failure_hook=not-configured" >&2
  fi
}

init_compose_context() {
  local compose_file="$1" direct_env="$2" base_env="$3" release_manifest="$4"
  [[ "$compose_file" == /* && -f "$compose_file" && -r "$compose_file" ]] \
    || fail "compose file is missing or not an absolute path"
  local env_file
  if [ -n "$direct_env" ]; then
    [[ "$direct_env" == /* && -f "$direct_env" && -r "$direct_env" ]] \
      || fail "compose env file is missing or not an absolute path"
    env_file="$direct_env"
  elif [ -n "$base_env" ]; then
    [[ "$base_env" == /* && -f "$base_env" && -r "$base_env" ]] \
      || fail "base env file is missing or not an absolute path"
    [[ -n "$release_manifest" && "$release_manifest" == /* && -f "$release_manifest" && -r "$release_manifest" ]] \
      || fail "release manifest is required with a base env file"
    validate_release_manifest "$release_manifest"
    local tmp
    tmp="$(mktemp -d)"
    chmod 700 "$tmp"
    TEMP_DIRS+=("$tmp")
    env_file="$tmp/runtime.env"
    render_merged_env "$base_env" "$release_manifest" "$env_file"
  else
    fail "compose env file or base env + release manifest is required"
  fi
  validate_knowledge_storage_env "$env_file" "${BACKUP_DRILL_MODE:-0}"
  local storage_driver
  storage_driver="$(env_value "$env_file" KNOWLEDGE_STORAGE_DRIVER)"
  local compose_args=(-f "$compose_file")
  if [ "${storage_driver:-fs}" = "r2" ]; then
    local overlay="${compose_file%.yml}.r2.yml"
    [[ -f "$overlay" ]] || fail "R2 compose overlay is missing next to the compose file"
    compose_args+=(-f "$overlay")
  fi
  COMPOSE_FILE="$compose_file"
  COMPOSE_ENV_FILE="$env_file"
  COMPOSE=(docker compose "${compose_args[@]}" --env-file "$env_file")
  RENDERED_JSON="$("${COMPOSE[@]}" config --format json)" || fail "compose config validation failed"
  [[ -n "$RENDERED_JSON" ]] || fail "compose config produced no JSON"
  PROJECT="$(jq -r '.name // empty' <<<"$RENDERED_JSON")"
  [[ -n "$PROJECT" ]] || fail "compose project name is missing"
  [[ "$PROJECT" =~ ^[a-z0-9][a-z0-9_-]*$ ]] || fail "compose project name is invalid"
  [[ "$PROJECT" != "alulum-local-core" ]] || fail "refusing to operate on owner local project alulum-local-core"
}

compose_volume_name() {
  local key="$1" name
  name="$(jq -r --arg key "$key" '.volumes[$key].name // empty' <<<"$RENDERED_JSON")"
  [[ -n "$name" ]] || fail "compose volume key is missing: $key"
  printf '%s\n' "$name"
}

resolve_archive_tool_image() {
  if [ -n "${BACKUP_TOOL_IMAGE:-}" ]; then
    TOOL_IMAGE="$BACKUP_TOOL_IMAGE"
  else
    TOOL_IMAGE="$(jq -r '.services.api.image // empty' <<<"$RENDERED_JSON")"
  fi
  [[ -n "$TOOL_IMAGE" ]] || fail "archive tool image is missing (set BACKUP_TOOL_IMAGE or provide services.api.image)"
  docker image inspect "$TOOL_IMAGE" >/dev/null 2>&1 \
    || fail "archive tool image is not available locally: $TOOL_IMAGE"
}

encrypt_stream() {
  local out="$1"
  openssl enc -aes-256-cbc -pbkdf2 -iter 200000 -salt \
    -pass "file:${BACKUP_ENCRYPTION_KEY_FILE}" -out "$out"
}

decrypt_stream() {
  local in="$1"
  openssl enc -d -aes-256-cbc -pbkdf2 -iter 200000 \
    -pass "file:${BACKUP_ENCRYPTION_KEY_FILE}" -in "$in"
}

sha256_file() {
  sha256sum "$1" | awk '{print $1}'
}

db_psql() {
  "${COMPOSE[@]}" exec -T postgres sh -eu -c \
    'PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -q -A -t -F "|" "$@"' \
    sh "$@"
}

db_row_counts_json() {
  local raw
  raw="$("${COMPOSE[@]}" exec -T postgres sh -eu -c \
    'PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -q -A -t -F "|"' <<'SQL'
SELECT format('SELECT %L AS schema_name, %L AS table_name, count(*)::bigint AS row_count FROM %I.%I', schemaname, relname, schemaname, relname)
FROM pg_stat_user_tables
WHERE schemaname IN ('public', 'auth')
ORDER BY schemaname, relname;
\gexec
SQL
  )" || return 1
  if [ -z "$raw" ]; then
    printf '{}\n'
    return 0
  fi
  printf '%s\n' "$raw" | jq -Rn '
    [inputs | split("|") as $p | select(($p | length) == 3) |
      {key: ($p[0] + "." + $p[1]), value: ($p[2] | tonumber)}] | from_entries
  '
}

db_migration_state() {
  local count raw version dirty_raw dirty
  count="$(db_psql -c 'SELECT count(*) FROM schema_migrations')" || return 1
  [ "$count" = "1" ] || return 1
  raw="$(db_psql -c 'SELECT version, dirty FROM schema_migrations LIMIT 1')" || return 1
  [ -n "$raw" ] || return 1
  version="${raw%%|*}"
  dirty_raw="${raw#*|}"
  [[ "$version" =~ ^[0-9]+$ ]] || return 1
  case "$dirty_raw" in
    t|true|1) dirty=true ;;
    f|false|0) dirty=false ;;
    *) return 1 ;;
  esac
  printf '%s|%s\n' "$version" "$dirty"
}

db_auth_schema_check() {
  local tables triggers
  tables="$(db_psql -c "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'auth' AND table_name IN ('account','jwks','session','twoFactor','user','verification')")" || return 1
  [ "$tables" = "6" ] || return 1
  triggers="$(db_psql -c "SELECT count(*) FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace JOIN pg_proc p ON p.oid = t.tgfoid WHERE n.nspname = 'auth' AND c.relname = 'user' AND t.tgname = 'auth_user_trusted_owner_immutable' AND NOT t.tgisinternal")" || return 1
  [ "$triggers" = "1" ] || return 1
}

volume_owner() {
  docker run --rm --network none --user 0:0 -v "$1:/target:ro" \
    --entrypoint sh "$TOOL_IMAGE" -c 'stat -c "%u:%g" /target'
}

volume_is_empty() {
  docker run --rm --network none --user 0:0 -v "$1:/target:ro" \
    --entrypoint sh "$TOOL_IMAGE" -c 'test -z "$(ls -A /target)"'
}

volume_assert_owner_all() {
  local vol="$1" expected="$2"
  docker run --rm --network none --user 0:0 -v "$vol:/target:ro" \
    --entrypoint sh "$TOOL_IMAGE" -c '
      expected="$1"
      bad="$(find /target -exec stat -c "%u:%g" {} + | grep -vx "$expected" || true)"
      test -z "$bad"
    ' sh "$expected" >/dev/null 2>&1
}

check_staging_bound() {
  local dir="$1" used
  [ -d "$dir" ] || fail "local staging directory is missing"
  used="$(du -sb "$dir" | awk '{print $1}')"
  [[ "$used" =~ ^[0-9]+$ ]] || fail "cannot determine local staging size"
  if (( used > BACKUP_STAGING_MAX_BYTES )); then
    fail "local backup staging exceeds BACKUP_STAGING_MAX_BYTES"
  fi
}

r2_s3() {
  local command="$1"
  shift
  R2_ENDPOINT="$BACKUP_R2_ENDPOINT" \
  R2_BUCKET="$BACKUP_R2_BUCKET" \
  R2_REGION="${BACKUP_R2_REGION:-auto}" \
  R2_ACCESS_KEY_ID="$BACKUP_R2_ACCESS_KEY_ID" \
  R2_SECRET_ACCESS_KEY="$BACKUP_R2_SECRET_ACCESS_KEY" \
    python3 "$SCRIPT_DIR/r2-s3.py" "$command" "$@"
}

r2_run_key() {
  local run_id="$1" file="$2"
  printf '%s/%s/%s\n' "${BACKUP_R2_PREFIX%/}" "$run_id" "$file"
}

r2_upload_file() {
  local run_id="$1" file="$2"
  local key
  key="$(r2_run_key "$run_id" "$(basename "$file")")"
  r2_s3 put "$key" "$file" >/dev/null || fail "R2 backup upload failed"
}

r2_verify_run() {
  local run_id="$1"
  [ -n "${RUN_DIR:-}" ] && [ -d "$RUN_DIR" ] || fail "local backup run is missing during R2 verification"
  local prefix="${BACKUP_R2_PREFIX%/}/$run_id/"
  local listing remote_rows remote_names local_names file expected actual local_size remote_size
  listing="$(r2_s3 list "$prefix")" || fail "R2 backup verification listing failed"
  remote_rows="$(printf '%s\n' "${listing:-}" | awk -F '\t' -v p="$prefix" 'NF >= 2 { if (index($1, p) != 1) exit 2; print substr($1, length(p) + 1) "\t" $2 }')" \
    || fail "R2 backup verification returned an unexpected key"
  remote_names="$(printf '%s\n' "$remote_rows" | sed '/^$/d' | cut -f1 | sort)"
  local_names="$(find "$RUN_DIR" -maxdepth 1 -type f -printf '%f\n' | sort)"
  [ -n "$local_names" ] || fail "backup run contains no files"
  [ "$local_names" = "$remote_names" ] || fail "R2 backup run file list differs from local staging"
  while IFS= read -r file; do
    [ -n "$file" ] || continue
    case "$file" in
      *.enc|manifest.json.enc.sha256) ;;
      *) fail "unexpected non-encrypted file in backup run: $file" ;;
    esac
    local_size="$(stat -c '%s' "$RUN_DIR/$file")"
    remote_size="$(printf '%s\n' "$remote_rows" | awk -F '\t' -v f="$file" '$1 == f { print $2 }')"
    [ "$local_size" = "$remote_size" ] || fail "R2 backup verification size mismatch for $file"
    expected="$(sha256_file "$RUN_DIR/$file")"
    if ! actual="$(r2_s3 get "$(r2_run_key "$run_id" "$file")" | sha256sum | awk '{print $1}')"; then
      fail "R2 backup verification download failed for $file"
    fi
    [ "$expected" = "$actual" ] || fail "R2 backup verification checksum mismatch for $file"
  done <<< "$local_names"
}

r2_prune_runs() {
  local current_run_id="$1"
  local prefix="${BACKUP_R2_PREFIX%/}"
  local listing cutoff now run_id key size rel
  listing="$(r2_s3 list "$prefix/")" || fail "R2 backup retention listing failed"
  now="$(date -u +%s)"
  cutoff="$(date -u -d "@$((now - BACKUP_RETENTION_DAYS * 86400))" +%Y%m%dT%H%M%SZ)"
  local -A old_runs=()
  while IFS=$'\t' read -r key size; do
    [ -n "$key" ] || continue
    rel="${key#"$prefix"/}"
    [ "$rel" != "$key" ] || continue
    run_id="${rel%%/*}"
    [[ "$run_id" =~ ^[0-9]{8}T[0-9]{6}Z$ ]] || continue
    [ "$run_id" = "$current_run_id" ] && continue
    if [[ "$run_id" < "$cutoff" ]]; then
      old_runs["$run_id"]=1
    fi
  done <<< "$listing"
  for run_id in "${!old_runs[@]}"; do
    local run_listing
    run_listing="$(r2_s3 list "$prefix/$run_id/")" || fail "R2 backup retention run listing failed"
    while IFS=$'\t' read -r key size; do
      [ -n "$key" ] || continue
      [[ "$key" == "$prefix/$run_id/"* ]] || fail "refusing to prune key outside retention prefix"
      r2_s3 delete "$key" >/dev/null || fail "R2 backup retention delete failed"
    done <<< "$run_listing"
    echo "pruned_r2_run=$run_id"
  done
}

r2_fetch_run() {
  local run_id="$1" dest="$2"
  [[ "$run_id" =~ ^[0-9]{8}T[0-9]{6}Z$ ]] || fail "backup run id is invalid"
  local prefix="${BACKUP_R2_PREFIX%/}/$run_id/"
  local listing key size name downloaded=0
  listing="$(r2_s3 list "$prefix")" || fail "R2 backup download listing failed"
  [ -n "$listing" ] || fail "R2 backup run has no objects"
  while IFS=$'\t' read -r key size; do
    [ -n "$key" ] || continue
    [[ "$key" == "$prefix"* ]] || fail "R2 backup download key is outside run prefix"
    name="${key#"$prefix"}"
    [[ "$name" =~ ^[A-Za-z0-9._-]+$ ]] || fail "R2 backup download object name is invalid"
    r2_s3 get "$key" > "$dest/$name" || fail "R2 backup download failed"
    chmod 600 "$dest/$name"
    downloaded=$((downloaded + 1))
  done <<< "$listing"
  [ "$downloaded" -gt 0 ] || fail "R2 backup run contains no objects"
}
