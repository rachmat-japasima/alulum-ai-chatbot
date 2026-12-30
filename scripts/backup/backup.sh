#!/usr/bin/env bash
# WS2 production backup: PostgreSQL app+auth logical dump, named file volumes,
# encryption at rest, verified upload to a separate private R2 backup
# bucket/prefix, 30-day R2 retention, bounded local staging cleanup, failure hook.
# Never prints secrets or plaintext backup data.
set -euo pipefail
umask 077

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/backup/lib.sh
source "$SCRIPT_DIR/lib.sh"

OPERATION="backup"
CURRENT_STEP="startup"
RUN_ID=""

on_exit() {
  local status=$?
  trap - EXIT
  if [ "$LOCK_FD_OPEN" = "1" ]; then
    flock -u 9 >/dev/null 2>&1 || true
  fi
  cleanup_staging_dir
  cleanup_temp_dirs
  if [ "$status" -ne 0 ]; then
    notify_failure "$OPERATION" "$RUN_ID" "$CURRENT_STEP" "$status" || true
  fi
  exit "$status"
}
trap on_exit EXIT

CONFIG_PATH="${BACKUP_CONFIG:-}"
if [ "$#" -eq 2 ] && [ "$1" = "--config" ]; then
  CONFIG_PATH="$2"
elif [ "$#" -gt 0 ]; then
  fail "usage: BACKUP_CONFIG=/path/backup.env backup.sh [--config /path/backup.env]"
fi
[ -n "$CONFIG_PATH" ] || fail "BACKUP_CONFIG is required"
RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)"

load_backup_config "$CONFIG_PATH"
validate_backup_config
CURRENT_STEP="compose_config"
init_compose_context "$BACKUP_COMPOSE_FILE" "${BACKUP_ENV_FILE:-}" "${BACKUP_BASE_ENV_FILE:-}" "${BACKUP_RELEASE_MANIFEST:-}"
CURRENT_STEP="bucket_separation"
validate_rendered_bucket_separation
resolve_archive_tool_image
jq -e '.services.postgres != null' >/dev/null <<<"$RENDERED_JSON" \
  || fail "compose file must define the postgres service"

CURRENT_STEP="lock"
install -d -m 700 "$BACKUP_STAGING_DIR"
exec 9>"$BACKUP_STAGING_DIR/.lock"
flock -n 9 || fail "another backup process already holds the backup lock"
LOCK_FD_OPEN=1

RUN_DIR="$BACKUP_STAGING_DIR/$RUN_ID"
[ ! -e "$RUN_DIR" ] || fail "backup run directory already exists: $RUN_ID"
STAGING_DIR="$BACKUP_STAGING_DIR/.${RUN_ID}.partial"
[ ! -e "$STAGING_DIR" ] || fail "stale partial backup staging directory exists"
install -d -m 700 "$STAGING_DIR"

KNOWLEDGE_DRIVER="$(jq -r '.services.api.environment.KNOWLEDGE_STORAGE_DRIVER // "fs"' <<<"$RENDERED_JSON")"
case "$KNOWLEDGE_DRIVER" in
  fs)
    VOLUME_REQUIRED_KEYS=(knowledgedata agentdata)
    ;;
  r2)
    jq -e '
      (.volumes.knowledgedata // null) == null and
      ([.services[] | (.volumes // [])[] |
        select((.source // "") == "knowledgedata" or (.target // "") == "/var/lib/alulum/knowledge")] | length) == 0
    ' >/dev/null <<<"$RENDERED_JSON" \
      || fail "R2 mode must not declare or mount the knowledgedata local volume"
    VOLUME_REQUIRED_KEYS=(agentdata)
    ;;
  *) fail "KNOWLEDGE_STORAGE_DRIVER must be fs or r2" ;;
esac

declare -A VOLUME_NAMES=()
VOLUME_KEYS=()
for key in "${VOLUME_REQUIRED_KEYS[@]}"; do
  VOLUME_NAMES["$key"]="$(compose_volume_name "$key")" || fail "required compose volume key is missing: $key"
  VOLUME_KEYS+=("$key")
done
for key in caddy_data caddy_config; do
  if [ -n "$(jq -r --arg key "$key" '.volumes[$key].name // empty' <<<"$RENDERED_JSON")" ]; then
    VOLUME_NAMES["$key"]="$(compose_volume_name "$key")"
    VOLUME_KEYS+=("$key")
  fi
done
# The canonical WAHA session is the legacy host container's bind directory,
# archived separately below. The retired Compose wahasessiondata volume is
# deliberately not treated as a legacy session backup.

CURRENT_STEP="postgres_dump"
"${COMPOSE[@]}" exec -T postgres sh -eu -c \
  'PGPASSWORD="$POSTGRES_PASSWORD" exec pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" --format=custom --no-owner --no-privileges' \
  | encrypt_stream "$STAGING_DIR/postgres.dump.enc"
[ -s "$STAGING_DIR/postgres.dump.enc" ] || fail "PostgreSQL backup artifact is empty"
check_staging_bound "$STAGING_DIR"

CURRENT_STEP="postgres_dump_verify"
# --list may stop after reading the TOC; drain stdin so OpenSSL never gets SIGPIPE
# on production-sized dumps while still failing when pg_restore rejects the archive.
decrypt_stream "$STAGING_DIR/postgres.dump.enc" \
  | "${COMPOSE[@]}" exec -T postgres sh -eu -c 'pg_restore --list >/dev/null; cat >/dev/null' \
  || fail "PostgreSQL encrypted dump validation failed"

CURRENT_STEP="postgres_metadata"
MIGRATION_STATE="$(db_migration_state)" || fail "schema_migrations is missing or has an unexpected shape"
MIGRATION_VERSION="${MIGRATION_STATE%%|*}"
MIGRATION_DIRTY="${MIGRATION_STATE#*|}"
case "$MIGRATION_DIRTY" in true|false) ;; *) fail "invalid migration dirty state" ;; esac
db_auth_schema_check || fail "auth schema required tables or immutable-owner trigger missing"
ROW_COUNTS_JSON="$(db_row_counts_json)" || fail "failed to collect PostgreSQL row counts"
jq -e 'type == "object"' >/dev/null <<<"$ROW_COUNTS_JSON" || fail "row counts metadata is invalid"

PG_SHA="$(sha256_file "$STAGING_DIR/postgres.dump.enc")"
PG_SIZE="$(stat -c '%s' "$STAGING_DIR/postgres.dump.enc")"
ARTIFACTS="$(jq -n --arg file 'postgres.dump.enc' --arg sha "$PG_SHA" --argjson size "$PG_SIZE" \
  '[{file: $file, sha256: $sha, size: $size}]')"
VOLUMES_META='{}'

for key in "${VOLUME_KEYS[@]}"; do
  vol="${VOLUME_NAMES[$key]}"
  CURRENT_STEP="volume_metadata_${key}"
  docker volume inspect "$vol" >/dev/null 2>&1 || fail "required volume does not exist: $key"
  owner="$(volume_owner "$vol")" || fail "failed to read volume ownership: $key"
  [[ "$owner" =~ ^[0-9]+:[0-9]+$ ]] || fail "invalid volume ownership metadata: $key"
  if [ "$key" = "knowledgedata" ]; then
    [ "$owner" = "65532:65532" ] || fail "knowledgedata root ownership must be 65532:65532 before backup"
  fi

  CURRENT_STEP="volume_archive_${key}"
  file="${key}.tar.gz.enc"
  docker run --rm --network none --user 0:0 -v "$vol:/source:ro" \
    --entrypoint sh "$TOOL_IMAGE" -c 'exec tar -czf - -C /source .' \
    | encrypt_stream "$STAGING_DIR/$file"
  [ -s "$STAGING_DIR/$file" ] || fail "volume backup artifact is empty: $key"
  check_staging_bound "$STAGING_DIR"

CURRENT_STEP="volume_verify_${key}"
  decrypt_stream "$STAGING_DIR/$file" | tar -tzf - >/dev/null \
    || fail "volume encrypted archive validation failed: $key"
  sha="$(sha256_file "$STAGING_DIR/$file")"
  size="$(stat -c '%s' "$STAGING_DIR/$file")"
  VOLUMES_META="$(jq --arg key "$key" --arg file "$file" --arg sha "$sha" \
    --argjson size "$size" --arg owner "$owner" \
    '. + {($key): {file: $file, sha256: $sha, size: $size, owner: $owner}}' <<<"$VOLUMES_META")"
  ARTIFACTS="$(jq --arg file "$file" --arg sha "$sha" --argjson size "$size" \
    '. + [{file: $file, sha256: $sha, size: $size}]' <<<"$ARTIFACTS")"
done

CURRENT_STEP="waha_sessions_source"
WAHA_SESSION_SOURCE="$(realpath -e -- "$BACKUP_WAHA_SESSION_DIR")" \
  || fail "cannot resolve BACKUP_WAHA_SESSION_DIR"
[[ -d "$WAHA_SESSION_SOURCE" && ! -L "$WAHA_SESSION_SOURCE" ]] \
  || fail "BACKUP_WAHA_SESSION_DIR must be an existing non-symlink directory"
WAHA_SESSION_OWNER="$(stat -c '%u:%g' "$WAHA_SESSION_SOURCE")" \
  || fail "cannot read WAHA session source ownership"
WAHA_SESSION_MODE="$(stat -c '%a' "$WAHA_SESSION_SOURCE")" \
  || fail "cannot read WAHA session source mode"
[[ "$WAHA_SESSION_OWNER" =~ ^[0-9]+:[0-9]+$ ]] || fail "invalid WAHA session source ownership"
[[ "$WAHA_SESSION_MODE" =~ ^[0-7]{3,4}$ ]] || fail "invalid WAHA session source mode"

CURRENT_STEP="waha_sessions_archive"
WAHA_FILE="waha_sessions.tar.gz.enc"
tar -czf - -C "$WAHA_SESSION_SOURCE" . | encrypt_stream "$STAGING_DIR/$WAHA_FILE"
[ -s "$STAGING_DIR/$WAHA_FILE" ] || fail "WAHA session backup artifact is empty"
check_staging_bound "$STAGING_DIR"

CURRENT_STEP="waha_sessions_verify"
WAHA_INVENTORY="$(decrypt_stream "$STAGING_DIR/$WAHA_FILE" \
  | python3 "$SCRIPT_DIR/tar-inventory.py" --tar)" \
  || fail "WAHA session encrypted archive validation failed"
jq -e '
  (.files | type == "number" and . >= 0) and
  (.bytes | type == "number" and . >= 0) and
  (.tree_sha256 | type == "string" and test("^[0-9a-f]{64}$"))
' >/dev/null <<<"$WAHA_INVENTORY" || fail "WAHA session inventory metadata is invalid"
WAHA_SHA="$(sha256_file "$STAGING_DIR/$WAHA_FILE")"
WAHA_SIZE="$(stat -c '%s' "$STAGING_DIR/$WAHA_FILE")"
WAHA_META="$(jq -n \
  --arg file "$WAHA_FILE" \
  --arg sha "$WAHA_SHA" \
  --argjson size "$WAHA_SIZE" \
  --arg source_path "$WAHA_SESSION_SOURCE" \
  --arg owner "$WAHA_SESSION_OWNER" \
  --arg root_mode "$WAHA_SESSION_MODE" \
  --argjson inventory "$WAHA_INVENTORY" \
  '{
    included: true,
    file: $file,
    sha256: $sha,
    size: $size,
    source_path: $source_path,
    owner: $owner,
    root_mode: $root_mode,
    files: $inventory.files,
    bytes: $inventory.bytes,
    tree_sha256: $inventory.tree_sha256
  }')"
ARTIFACTS="$(jq --arg file "$WAHA_FILE" --arg sha "$WAHA_SHA" --argjson size "$WAHA_SIZE" \
  '. + [{file: $file, sha256: $sha, size: $size}]' <<<"$ARTIFACTS")"

CURRENT_STEP="manifest"
CREATED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
jq -n \
  --arg run_id "$RUN_ID" \
  --arg created_at "$CREATED_AT" \
  --arg source_project "$PROJECT" \
  --arg knowledge_driver "$KNOWLEDGE_DRIVER" \
  --arg migration_version "$MIGRATION_VERSION" \
  --arg migration_dirty "$MIGRATION_DIRTY" \
  --argjson row_counts "$ROW_COUNTS_JSON" \
  --argjson volumes "$VOLUMES_META" \
  --argjson artifacts "$ARTIFACTS" \
  --argjson waha_sessions "$WAHA_META" \
  '{
    format: 1,
    run_id: $run_id,
    created_at: $created_at,
    source_project: $source_project,
    postgres: {
      migration_version: ($migration_version | tonumber),
      migration_dirty: ($migration_dirty == "true"),
      row_counts: $row_counts,
      auth_schema_verified: true
    },
    volumes: $volumes,
    artifacts: $artifacts,
    waha_sessions: $waha_sessions,
    redis: {
      included: false,
      policy: "recreate-empty-non-authoritative",
      basis: "API code only Pings Redis for readiness/monitoring; PostgreSQL is authoritative"
    },
    knowledge_storage: {
      driver: $knowledge_driver,
      knowledgedata_included: ($knowledge_driver == "fs"),
      r2_bucket_private: true,
      r2_object_versioning_required: false
    },
    r2_decision: {
      accepted: "e5856",
      knowledge_storage_driver: $knowledge_driver,
      r2_adapter: true,
      backup_transport: "r2-separate-bucket"
    }
  }' | encrypt_stream "$STAGING_DIR/manifest.json.enc"
[ -s "$STAGING_DIR/manifest.json.enc" ] || fail "encrypted manifest is empty"
check_staging_bound "$STAGING_DIR"

CURRENT_STEP="manifest_verify"
decrypt_stream "$STAGING_DIR/manifest.json.enc" \
  | jq -e --arg run_id "$RUN_ID" --arg project "$PROJECT" \
    '.format == 1 and .run_id == $run_id and .source_project == $project and (.artifacts | length) >= 2 and
     .waha_sessions.included == true and .waha_sessions.file == "waha_sessions.tar.gz.enc" and
     (.waha_sessions.sha256 | test("^[0-9a-f]{64}$")) and
     (.waha_sessions.tree_sha256 | test("^[0-9a-f]{64}$")) and
     (.waha_sessions.owner | test("^[0-9]+:[0-9]+$")) and
     (.waha_sessions.root_mode | test("^[0-7]{3,4}$"))' \
    >/dev/null \
  || fail "encrypted manifest validation failed"
MANIFEST_SHA="$(sha256_file "$STAGING_DIR/manifest.json.enc")"
printf '%s  manifest.json.enc\n' "$MANIFEST_SHA" > "$STAGING_DIR/manifest.json.enc.sha256"
chmod 600 "$STAGING_DIR"/*
check_staging_bound "$STAGING_DIR"

if find "$STAGING_DIR" -maxdepth 1 -type f ! -name '*.enc' ! -name 'manifest.json.enc.sha256' | grep -q .; then
  fail "staging directory contains an unexpected plaintext file"
fi

CURRENT_STEP="seal_run"
mv "$STAGING_DIR" "$RUN_DIR"
STAGING_DIR=""

CURRENT_STEP="r2_upload"
while IFS= read -r file; do
  [ -n "$file" ] || continue
  r2_upload_file "$RUN_ID" "$file" || fail "R2 backup upload failed"
done < <(find "$RUN_DIR" -maxdepth 1 -type f -printf '%p\n' | sort)

CURRENT_STEP="r2_verify"
r2_verify_run "$RUN_ID" || fail "R2 backup verification failed"

CURRENT_STEP="r2_retention"
r2_prune_runs "$RUN_ID" || fail "R2 backup retention pruning failed"

# No durable 30-day local archive: the verified local staging run is removed
# immediately; 30-day retention lives in the separate private R2 backup bucket.
artifact_count="$(jq 'length' <<<"$ARTIFACTS")"
volume_count="$(jq 'length' <<<"$VOLUMES_META")"
cleanup_staging_dir
echo "backup_run_id=$RUN_ID"
echo "backup_artifacts=$artifact_count"
echo "backup_volumes=$volume_count"
echo "backup_waha_sessions_files=$(jq -r '.files' <<<"$WAHA_INVENTORY")"
echo "backup_migration_version=$MIGRATION_VERSION"
echo "backup_verified=1 offsite_verified=1 r2_verified=1 retention_days=$BACKUP_RETENTION_DAYS local_staging_cleaned=1"
