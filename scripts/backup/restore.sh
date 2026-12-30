#!/usr/bin/env bash
# WS2 clean-target restore. Restores PostgreSQL (app+auth logical dump) and
# encrypted named-volume archives into a fresh disposable/restored project.
# Refuses the source project and non-empty target volumes. Never prints secrets.
set -euo pipefail
umask 077

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/backup/lib.sh
source "$SCRIPT_DIR/lib.sh"

OPERATION="restore"
CURRENT_STEP="startup"
RUN_ID=""
BACKUP_DIR=""
FROM_R2_RUN_ID=""
TARGET_COMPOSE_FILE=""
TARGET_ENV_FILE=""
TARGET_BASE_ENV=""
TARGET_RELEASE=""
WAHA_TARGET_DIR=""
CONFIG_PATH="${BACKUP_CONFIG:-}"

on_exit() {
  local status=$?
  trap - EXIT
  cleanup_temp_dirs
  if [ "$status" -ne 0 ]; then
    notify_failure "$OPERATION" "$RUN_ID" "$CURRENT_STEP" "$status" || true
  fi
  exit "$status"
}
trap on_exit EXIT

while [ "$#" -gt 0 ]; do
  case "$1" in
    --backup-dir) BACKUP_DIR="${2:-}"; shift 2 ;;
    --from-r2) FROM_R2_RUN_ID="${2:-}"; shift 2 ;;
    --compose-file) TARGET_COMPOSE_FILE="${2:-}"; shift 2 ;;
    --env-file) TARGET_ENV_FILE="${2:-}"; shift 2 ;;
    --base-env-file) TARGET_BASE_ENV="${2:-}"; shift 2 ;;
    --release-manifest) TARGET_RELEASE="${2:-}"; shift 2 ;;
    --waha-target-dir) WAHA_TARGET_DIR="${2:-}"; shift 2 ;;
    --config) CONFIG_PATH="${2:-}"; shift 2 ;;
    *) fail "unknown restore argument: $1" ;;
  esac
done

[[ -n "$CONFIG_PATH" ]] || fail "BACKUP_CONFIG or --config is required"
load_backup_config "$CONFIG_PATH"
validate_common_config
if [ -n "$BACKUP_DIR" ] && [ -n "$FROM_R2_RUN_ID" ]; then
  fail "use exactly one of --backup-dir or --from-r2"
fi
if [ -n "$FROM_R2_RUN_ID" ]; then
  [[ "$FROM_R2_RUN_ID" =~ ^[0-9]{8}T[0-9]{6}Z$ ]] || fail "backup run id is invalid"
  RUN_ID="$FROM_R2_RUN_ID"
else
  [[ -n "$BACKUP_DIR" && "$BACKUP_DIR" == /* && "$BACKUP_DIR" != "/" && -d "$BACKUP_DIR" ]] \
    || fail "backup directory or --from-r2 is required"
  RUN_ID="$(basename "$BACKUP_DIR")"
fi
[[ -n "$TARGET_COMPOSE_FILE" ]] || fail "target compose file is required"
[[ -n "$TARGET_ENV_FILE" || -n "$TARGET_BASE_ENV" ]] \
  || fail "target env file or base env + release manifest is required"

CURRENT_STEP="target_config"
init_compose_context "$TARGET_COMPOSE_FILE" "$TARGET_ENV_FILE" "$TARGET_BASE_ENV" "$TARGET_RELEASE"
CURRENT_STEP="bucket_separation"
validate_rendered_bucket_separation
resolve_archive_tool_image
jq -e '.services.postgres != null' >/dev/null <<<"$RENDERED_JSON" \
  || fail "target compose file must define the postgres service"

if [ -n "$FROM_R2_RUN_ID" ]; then
  CURRENT_STEP="backup_fetch"
  FETCH_DIR="$(mktemp -d)"
  chmod 700 "$FETCH_DIR"
  TEMP_DIRS+=("$FETCH_DIR")
  r2_fetch_run "$FROM_R2_RUN_ID" "$FETCH_DIR" || fail "R2 backup download failed"
  BACKUP_DIR="$FETCH_DIR"
fi

CURRENT_STEP="backup_manifest"
[[ -f "$BACKUP_DIR/manifest.json.enc" && -f "$BACKUP_DIR/manifest.json.enc.sha256" ]] \
  || fail "backup manifest or checksum file is missing"
( cd "$BACKUP_DIR" && sha256sum -c manifest.json.enc.sha256 >/dev/null ) \
  || fail "backup manifest checksum mismatch"
MANIFEST_JSON="$(decrypt_stream "$BACKUP_DIR/manifest.json.enc")" || fail "backup manifest decryption failed"
jq -e '.format == 1 and .run_id != "" and .source_project != "" and .postgres != null and .volumes != null and .artifacts != null' \
  >/dev/null <<<"$MANIFEST_JSON" || fail "backup manifest schema is invalid"
WAHA_INCLUDED=false
if jq -e 'has("waha_sessions")' >/dev/null <<<"$MANIFEST_JSON"; then
  jq -e '
    .waha_sessions.included == true and
    .waha_sessions.file == "waha_sessions.tar.gz.enc" and
    (.waha_sessions.sha256 | test("^[0-9a-f]{64}$")) and
    (.waha_sessions.size | type == "number" and . >= 0) and
    (.waha_sessions.source_path | type == "string" and startswith("/") and . != "/") and
    (.waha_sessions.owner | test("^[0-9]+:[0-9]+$")) and
    (.waha_sessions.root_mode | test("^[0-7]{3,4}$")) and
    (.waha_sessions.files | type == "number" and . >= 0) and
    (.waha_sessions.bytes | type == "number" and . >= 0) and
    (.waha_sessions.tree_sha256 | test("^[0-9a-f]{64}$")) and
    (.artifacts | any(.file == "waha_sessions.tar.gz.enc"))
  ' >/dev/null <<<"$MANIFEST_JSON" || fail "backup manifest waha_sessions metadata is invalid"
  WAHA_INCLUDED=true
fi
MANIFEST_RUN_ID="$(jq -r '.run_id' <<<"$MANIFEST_JSON")"
[ "$MANIFEST_RUN_ID" = "$RUN_ID" ] \
  || fail "backup run id does not match manifest run_id"
if [ -n "$FROM_R2_RUN_ID" ]; then
  [ "$MANIFEST_RUN_ID" = "$FROM_R2_RUN_ID" ] || fail "downloaded run does not match requested run id"
else
  [ "$MANIFEST_RUN_ID" = "$(basename "$BACKUP_DIR")" ] \
    || fail "backup directory name does not match manifest run_id"
fi

CURRENT_STEP="backup_artifacts"
ARTIFACTS_TSV="$(jq -r '.artifacts[] | [.file, .sha256, (.size | tostring)] | @tsv' <<<"$MANIFEST_JSON")" \
  || fail "backup manifest artifact list is invalid"
while IFS=$'\t' read -r file expected_sha expected_size; do
  [ -n "$file" ] || continue
  [[ "$file" =~ ^[A-Za-z0-9._-]+$ && "$file" == *.enc ]] || fail "invalid artifact filename in manifest"
  [[ "$expected_sha" =~ ^[0-9a-f]{64}$ ]] || fail "invalid artifact checksum in manifest"
  [[ "$expected_size" =~ ^[0-9]+$ ]] || fail "invalid artifact size in manifest"
  [ -f "$BACKUP_DIR/$file" ] || fail "backup artifact is missing: $file"
  [ "$(sha256_file "$BACKUP_DIR/$file")" = "$expected_sha" ] || fail "backup artifact checksum mismatch: $file"
  [ "$(stat -c '%s' "$BACKUP_DIR/$file")" = "$expected_size" ] || fail "backup artifact size mismatch: $file"
done <<<"$ARTIFACTS_TSV"

SOURCE_PROJECT="$(jq -r '.source_project' <<<"$MANIFEST_JSON")"
[ "$PROJECT" != "$SOURCE_PROJECT" ] \
  || fail "refusing in-place restore: target project must differ from source project $SOURCE_PROJECT"
SOURCE_DRIVER="$(jq -r '.knowledge_storage.driver // .r2_decision.knowledge_storage_driver // "fs"' <<<"$MANIFEST_JSON")"
TARGET_DRIVER="$(jq -r '.services.api.environment.KNOWLEDGE_STORAGE_DRIVER // "fs"' <<<"$RENDERED_JSON")"
case "$SOURCE_DRIVER" in fs|r2) ;; *) fail "backup manifest knowledge storage driver is invalid" ;; esac
[ "$SOURCE_DRIVER" = "$TARGET_DRIVER" ] \
  || fail "restore target knowledge storage driver does not match backup manifest"
[[ "${CONFIRM_RESTORE_CLEAN_TARGET:-}" == "1" ]] \
  || fail "refusing restore: set CONFIRM_RESTORE_CLEAN_TARGET=1 only for a fresh clean target"

if [ "$WAHA_INCLUDED" = "true" ]; then
  [[ -n "$WAHA_TARGET_DIR" ]] \
    || fail "WAHA restore target directory is required (--waha-target-dir)"
  [[ "$WAHA_TARGET_DIR" == /* && "$WAHA_TARGET_DIR" != "/" ]] \
    || fail "WAHA restore target directory must be an absolute non-root path"
  [ ! -L "$WAHA_TARGET_DIR" ] \
    || fail "WAHA restore target directory must not be a symlink"
  [ -d "$(dirname "$WAHA_TARGET_DIR")" ] \
    || fail "WAHA restore target parent directory is missing"
  WAHA_SOURCE_PATH="$(jq -r '.waha_sessions.source_path' <<<"$MANIFEST_JSON")"
  WAHA_SOURCE_REAL="$(realpath -m -- "$WAHA_SOURCE_PATH")" \
    || fail "cannot resolve WAHA source path from manifest"
  WAHA_TARGET_REAL="$(realpath -m -- "$WAHA_TARGET_DIR")" \
    || fail "cannot resolve WAHA restore target directory"
  [ "$WAHA_TARGET_REAL" != "$WAHA_SOURCE_REAL" ] \
    || fail "refusing in-place WAHA restore target: target matches source path"
  if [[ "$WAHA_TARGET_REAL" == "$WAHA_SOURCE_REAL"/* ]]; then
    fail "refusing WAHA restore target inside source directory"
  fi
  if [ -e "$WAHA_TARGET_DIR" ]; then
    [ -d "$WAHA_TARGET_DIR" ] \
      || fail "WAHA restore target must be a directory"
    [ -z "$(find "$WAHA_TARGET_DIR" -mindepth 1 -print -quit)" ] \
      || fail "refusing non-empty WAHA restore target"
  fi
else
  [ -z "$WAHA_TARGET_DIR" ] \
    || fail "backup manifest does not include WAHA sessions; refusing --waha-target-dir"
fi

declare -A TARGET_VOLUME_NAMES=()
PGDATA_VOLUME="$(compose_volume_name pgdata)" || fail "target compose must define pgdata volume"
if docker volume inspect "$PGDATA_VOLUME" >/dev/null 2>&1; then
  CURRENT_STEP="check_target_pgdata_clean"
  volume_is_empty "$PGDATA_VOLUME" \
    || fail "target pgdata volume is not empty; use a fresh clean target project"
fi
REDIS_VOLUME="$(jq -r '.volumes.redisdata.name // empty' <<<"$RENDERED_JSON")"
if [ -n "$REDIS_VOLUME" ] && docker volume inspect "$REDIS_VOLUME" >/dev/null 2>&1; then
  CURRENT_STEP="check_target_redis_clean"
  volume_is_empty "$REDIS_VOLUME" \
    || fail "target redisdata volume must be empty/recreated per Redis policy"
fi

VOLUME_KEYS_TSV="$(jq -r '.volumes | keys[]' <<<"$MANIFEST_JSON")" || fail "backup volume metadata is invalid"
while IFS= read -r key; do
  [ -n "$key" ] || continue
  vol="$(compose_volume_name "$key")" || fail "target compose is missing volume mapping for $key"
  TARGET_VOLUME_NAMES["$key"]="$vol"
  if [ "$vol" = "$PGDATA_VOLUME" ]; then
    fail "target volume mapping reuses pgdata for $key"
  fi
  if docker volume inspect "$vol" >/dev/null 2>&1; then
    volume_is_empty "$vol" || fail "target volume is not empty: $key"
  fi
done <<<"$VOLUME_KEYS_TSV"

CURRENT_STEP="start_target_postgres"
"${COMPOSE[@]}" up -d --wait --wait-timeout 180 postgres >/dev/null 2>&1 \
  || fail "failed to start clean target postgres"

CURRENT_STEP="check_target_db_clean"
clean_tables="$(db_psql -c "SELECT count(*) FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog','information_schema')")" \
  || fail "cannot query target PostgreSQL"
[ "$clean_tables" = "0" ] || fail "target PostgreSQL database is not clean"

CURRENT_STEP="restore_postgres"
decrypt_stream "$BACKUP_DIR/postgres.dump.enc" \
  | "${COMPOSE[@]}" exec -T postgres sh -eu -c \
    'PGPASSWORD="$POSTGRES_PASSWORD" exec pg_restore -U "$POSTGRES_USER" -d "$POSTGRES_DB" --no-owner --no-privileges --exit-on-error --single-transaction' \
  || fail "PostgreSQL restore failed"

CURRENT_STEP="verify_postgres"
EXPECTED_VERSION="$(jq -r '.postgres.migration_version | tostring' <<<"$MANIFEST_JSON")"
EXPECTED_DIRTY="$(jq -r '.postgres.migration_dirty | tostring' <<<"$MANIFEST_JSON")"
state="$(db_migration_state)" || fail "target schema_migrations is missing or invalid after restore"
actual_version="${state%%|*}"
actual_dirty="${state#*|}"
[ "$actual_version" = "$EXPECTED_VERSION" ] || fail "restored migration version mismatch"
[ "$actual_dirty" = "$EXPECTED_DIRTY" ] || fail "restored migration dirty state mismatch"
db_auth_schema_check || fail "restored auth schema required tables or trigger check failed"
actual_counts="$(db_row_counts_json)" || fail "failed to collect restored row counts"
jq -e --argjson actual "$actual_counts" '.postgres.row_counts == $actual' >/dev/null <<<"$MANIFEST_JSON" \
  || fail "restored PostgreSQL row counts differ from backup manifest"

while IFS= read -r key; do
  [ -n "$key" ] || continue
  vol="${TARGET_VOLUME_NAMES[$key]}"
  file="$(jq -r --arg key "$key" '.volumes[$key].file' <<<"$MANIFEST_JSON")"
  expected_owner="$(jq -r --arg key "$key" '.volumes[$key].owner' <<<"$MANIFEST_JSON")"
  [[ "$file" =~ ^[A-Za-z0-9._-]+$ && "$file" == *.enc ]] || fail "invalid manifest volume archive filename"
  if ! docker volume inspect "$vol" >/dev/null 2>&1; then
    CURRENT_STEP="create_volume_${key}"
    docker volume create "$vol" >/dev/null || fail "failed to create target volume: $key"
  fi
  CURRENT_STEP="restore_volume_${key}"
  volume_is_empty "$vol" || fail "target volume became non-empty before restore: $key"
  decrypt_stream "$BACKUP_DIR/$file" \
    | docker run --rm --network none --user 0:0 -i -v "$vol:/target" \
      --entrypoint sh "$TOOL_IMAGE" -c 'tar -xzf /dev/stdin -C /target' \
    || fail "volume restore failed: $key"
  CURRENT_STEP="verify_volume_${key}"
  actual_owner="$(volume_owner "$vol")" || fail "failed to read restored volume ownership: $key"
  [ "$actual_owner" = "$expected_owner" ] || fail "restored volume ownership mismatch: $key"
  if [ "$key" = "knowledgedata" ]; then
    [ "$actual_owner" = "65532:65532" ] \
      || fail "restored knowledgedata root ownership is not 65532:65532"
    volume_assert_owner_all "$vol" "65532:65532" \
      || fail "restored knowledge file ownership is not 65532:65532"
  fi
done <<<"$VOLUME_KEYS_TSV"

WAHA_RESULT="legacy-manifest-absent"
if [ "$WAHA_INCLUDED" = "true" ]; then
  CURRENT_STEP="restore_waha_sessions"
  WAHA_FILE="$(jq -r '.waha_sessions.file' <<<"$MANIFEST_JSON")"
  [ "$WAHA_FILE" = "waha_sessions.tar.gz.enc" ] || fail "invalid WAHA session archive filename"
  WAHA_STAGE_DIR="$(mktemp -d "$(dirname "$WAHA_TARGET_DIR")/.waha-restore-stage.XXXXXX")" \
    || fail "failed to create WAHA restore staging directory"
  chmod 700 "$WAHA_STAGE_DIR"
  TEMP_DIRS+=("$WAHA_STAGE_DIR")
  decrypt_stream "$BACKUP_DIR/$WAHA_FILE" \
    | tar -xzf - --same-permissions -C "$WAHA_STAGE_DIR" \
    || fail "WAHA session restore failed"
  EXPECTED_WAHA_OWNER="$(jq -r '.waha_sessions.owner' <<<"$MANIFEST_JSON")"
  EXPECTED_WAHA_MODE="$(jq -r '.waha_sessions.root_mode' <<<"$MANIFEST_JSON")"
  ACTUAL_WAHA_OWNER="$(stat -c '%u:%g' "$WAHA_STAGE_DIR")" \
    || fail "cannot read restored WAHA root ownership"
  if [ "$ACTUAL_WAHA_OWNER" != "$EXPECTED_WAHA_OWNER" ]; then
    chown "$EXPECTED_WAHA_OWNER" "$WAHA_STAGE_DIR" \
      || fail "failed to restore WAHA root ownership"
  fi
  ACTUAL_WAHA_MODE="$(stat -c '%a' "$WAHA_STAGE_DIR")" \
    || fail "cannot read restored WAHA root mode"
  if [ "$ACTUAL_WAHA_MODE" != "$EXPECTED_WAHA_MODE" ]; then
    chmod "0$EXPECTED_WAHA_MODE" "$WAHA_STAGE_DIR" \
      || fail "failed to restore WAHA root mode"
  fi
  CURRENT_STEP="verify_waha_sessions"
  [ "$(stat -c '%u:%g' "$WAHA_STAGE_DIR")" = "$EXPECTED_WAHA_OWNER" ] \
    || fail "restored WAHA root ownership mismatch"
  [ "$(stat -c '%a' "$WAHA_STAGE_DIR")" = "$EXPECTED_WAHA_MODE" ] \
    || fail "restored WAHA root mode mismatch"
  WAHA_INVENTORY="$(python3 "$SCRIPT_DIR/tar-inventory.py" --dir "$WAHA_STAGE_DIR")" \
    || fail "failed to inventory restored WAHA session files"
  jq -e --argjson inv "$WAHA_INVENTORY" '
    .waha_sessions.files == $inv.files and
    .waha_sessions.bytes == $inv.bytes and
    .waha_sessions.tree_sha256 == $inv.tree_sha256
  ' >/dev/null <<<"$MANIFEST_JSON" \
    || fail "restored WAHA session inventory differs from backup manifest"
  if [ -e "$WAHA_TARGET_DIR" ]; then
    rmdir "$WAHA_TARGET_DIR" \
      || fail "WAHA restore target is no longer empty"
  fi
  mv "$WAHA_STAGE_DIR" "$WAHA_TARGET_DIR" \
    || fail "failed to move verified WAHA restore into target directory"
  WAHA_RESULT="verified"
fi

echo "restore_verified=1"
echo "restore_target_project=$PROJECT"
echo "restore_backup_run_id=$RUN_ID"
echo "restore_knowledge_storage_driver=$SOURCE_DRIVER"
echo "restore_waha_sessions=$WAHA_RESULT"
echo "restore_redis_policy=recreate-empty-non-authoritative"
