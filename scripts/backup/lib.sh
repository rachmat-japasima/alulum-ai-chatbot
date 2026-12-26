#!/usr/bin/env bash
# Shared helpers for WS2 backup/restore scripts. Never prints secrets or
# rendered environment values.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=../deploy/production-common.sh
source "$SCRIPT_DIR/../deploy/production-common.sh"

TEMP_DIRS=()
STAGING_DIR=""
LOCK_FD_OPEN=0

cleanup_temp_dirs() {
  local d
  for d in "${TEMP_DIRS[@]:-}"; do
    [ -n "$d" ] && rm -rf -- "$d"
  done
  TEMP_DIRS=()
}

cleanup_staging_dir() {
  if [ -n "${STAGING_DIR:-}" ] && [ -d "$STAGING_DIR" ]; then
    rm -rf -- "$STAGING_DIR"
  fi
  STAGING_DIR=""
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
      BACKUP_LOCAL_DIR|BACKUP_ENCRYPTION_KEY_FILE|BACKUP_OFFSITE_TARGET|\
      BACKUP_OFFSITE_RSH|BACKUP_RETENTION_DAYS|BACKUP_FAILURE_HOOK|\
      BACKUP_COMPOSE_FILE|BACKUP_ENV_FILE|BACKUP_BASE_ENV_FILE|\
      BACKUP_RELEASE_MANIFEST|BACKUP_TOOL_IMAGE|BACKUP_DRILL_MODE)
        ;;
      *) fail "backup config contains an unexpected key: $key" ;;
    esac
    printf -v "$key" '%s' "$value"
  done < "$config"
}

validate_common_config() {
  require_cmd docker
  require_cmd jq
  require_cmd openssl
  require_cmd rsync
  require_cmd sha256sum
  require_cmd flock
  require_cmd stat
  require_cmd date
  require_cmd find
  require_cmd tar
  [[ -n "${BACKUP_LOCAL_DIR:-}" && "$BACKUP_LOCAL_DIR" == /* && "$BACKUP_LOCAL_DIR" != "/" ]] \
    || fail "BACKUP_LOCAL_DIR must be an absolute non-root path"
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
}

validate_backup_config() {
  validate_common_config
  install -d -m 700 "$BACKUP_LOCAL_DIR"
  [[ -n "${BACKUP_OFFSITE_TARGET:-}" ]] || fail "BACKUP_OFFSITE_TARGET is required"
  [[ "$BACKUP_OFFSITE_TARGET" != *[[:space:]]* ]] || fail "BACKUP_OFFSITE_TARGET must not contain whitespace"
  if [ "${BACKUP_DRILL_MODE:-0}" != "1" ]; then
    [[ "$BACKUP_OFFSITE_TARGET" == *:* || "$BACKUP_OFFSITE_TARGET" == rsync://* ]] \
      || fail "production BACKUP_OFFSITE_TARGET must be a remote rsync/SSH target (host:path)"
    [[ -z "${BACKUP_OFFSITE_RSH:-}" || "$BACKUP_OFFSITE_RSH" != *$'\n'* ]] \
      || fail "BACKUP_OFFSITE_RSH must be a single-line command"
  fi
  [[ -n "${BACKUP_COMPOSE_FILE:-}" ]] || fail "BACKUP_COMPOSE_FILE is required"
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
  COMPOSE_FILE="$compose_file"
  COMPOSE_ENV_FILE="$env_file"
  COMPOSE=(docker compose -f "$compose_file" --env-file "$env_file")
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

rsync_offsite() {
  local target="$BACKUP_OFFSITE_TARGET"
  [[ "$target" == */ ]] || target="${target}/"
  local args=(-a --checksum --delete --exclude=.lock --exclude='.*.partial')
  if [ -n "${BACKUP_OFFSITE_RSH:-}" ]; then
    args+=(-e "$BACKUP_OFFSITE_RSH")
  fi
  rsync "${args[@]}" "${BACKUP_LOCAL_DIR}/" "$target"
}

verify_offsite_run() {
  local run_id="$1"
  local target="$BACKUP_OFFSITE_TARGET"
  [[ "$target" == */ ]] || target="${target}/"
  local local_run="$BACKUP_LOCAL_DIR/$run_id"
  [ -d "$local_run" ] || fail "local backup run is missing: $run_id"
  local verify_dir
  verify_dir="$(mktemp -d)"
  chmod 700 "$verify_dir"
  TEMP_DIRS+=("$verify_dir")
  local args=(-a)
  if [ -n "${BACKUP_OFFSITE_RSH:-}" ]; then
    args+=(-e "$BACKUP_OFFSITE_RSH")
  fi
  rsync "${args[@]}" "${target}${run_id}/" "${verify_dir}/" \
    || fail "offsite verification fetch failed for run $run_id"
  local local_list offsite_list file expected actual
  local_list="$(find "$local_run" -maxdepth 1 -type f -printf '%f\n' | sort)"
  offsite_list="$(find "$verify_dir" -maxdepth 1 -type f -printf '%f\n' | sort)"
  [ "$local_list" = "$offsite_list" ] || fail "offsite run file list differs from local run"
  [ -n "$local_list" ] || fail "backup run contains no files"
  while IFS= read -r file; do
    [ -n "$file" ] || continue
    case "$file" in
      *.enc|manifest.json.enc.sha256) ;;
      *) fail "unexpected non-encrypted file in backup run: $file" ;;
    esac
    expected="$(sha256_file "$local_run/$file")"
    actual="$(sha256_file "$verify_dir/$file")"
    [ "$expected" = "$actual" ] || fail "offsite verification checksum mismatch for $file"
  done <<< "$local_list"
  rm -rf -- "$verify_dir"
}

prune_local_runs() {
  local current_run_id="$1"
  local now cutoff dir name
  now="$(date -u +%s)"
  cutoff="$(date -u -d "@$((now - BACKUP_RETENTION_DAYS * 86400))" +%Y%m%dT%H%M%SZ)"
  for dir in "$BACKUP_LOCAL_DIR"/[0-9]*T[0-9]*Z; do
    [ -d "$dir" ] || continue
    name="$(basename "$dir")"
    [[ "$name" =~ ^[0-9]{8}T[0-9]{6}Z$ ]] || continue
    [ "$name" = "$current_run_id" ] && continue
    if [[ "$name" < "$cutoff" ]]; then
      rm -rf -- "$dir"
      echo "pruned_local_run=$name"
    fi
  done
}
