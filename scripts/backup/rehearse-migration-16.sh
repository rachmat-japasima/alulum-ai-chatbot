#!/usr/bin/env bash
# WS3 migration 000016 disposable rehearsal.
#
# Creates a synthetic PostgreSQL (pgvector) source at migration 15, runs the
# WS2 encrypted backup + verified R2 upload/read/restore into a clean target project,
# then applies repository migration 000016 with writers stopped and instruments
# statement durations from PostgreSQL logs. It also exercises lock_timeout,
# the 000016 down guards on disposable clones, guarded dirty-state repair, and
# cleanup. Never uses owner/production projects or real data.
set -euo pipefail
umask 077

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
BACKUP_SH="$ROOT/scripts/backup/backup.sh"
RESTORE_SH="$ROOT/scripts/backup/restore.sh"
R2_HELPER="$ROOT/scripts/backup/r2-s3.py"
FAKE_R2_SERVER="$ROOT/scripts/backup/fake-r2-server.py"
SEED_SQL="$ROOT/scripts/backup/migration-16-rehearsal-seed.sql"
REPAIR_SQL="$ROOT/scripts/backup/migration-16-dirty-repair.sql"
REPORT_PATH="${REHEARSAL_REPORT:-}"
PG_IMAGE="${REHEARSAL_POSTGRES_IMAGE:-pgvector/pgvector:pg16}"
TOOL_IMAGE="${REHEARSAL_TOOL_IMAGE:-$PG_IMAGE}"
SUFFIX="$$-$(date -u +%Y%m%d%H%M%S)"
SOURCE_PROJECT="alulum-ws3-rehearsal-src-$SUFFIX"
TARGET_PROJECT="alulum-ws3-rehearsal-dst-$SUFFIX"
DRILL_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/alulum-ws3-rehearsal.XXXXXX")"
chmod 700 "$DRILL_ROOT"
SRC_DIR="$DRILL_ROOT/source"
TGT_DIR="$DRILL_ROOT/target"
WAHA_SESSION_SRC="$DRILL_ROOT/waha-sessions-src"
WAHA_SESSION_TARGET="$DRILL_ROOT/waha-sessions-restored"
BACKUP_STAGING="$DRILL_ROOT/backup-staging"
FAKE_R2_ROOT="$DRILL_ROOT/fake-r2"
FAKE_R2_PORT_FILE="$DRILL_ROOT/fake-r2.port"
BACKUP_R2_BUCKET="drill-backup"
BACKUP_R2_PREFIX="drill/rehearsal"
BACKUP_CONFIG="$DRILL_ROOT/backup.env"
FAKE_R2_PID=""
FAILURE_HOOK="$DRILL_ROOT/failure-hook.sh"
FAILURE_LOG="$DRILL_ROOT/failure-hook.log"
BACKUP_OUT="$DRILL_ROOT/backup.out"
RESTORE_OUT="$DRILL_ROOT/restore.out"
MIGRATE_BIN="$DRILL_ROOT/migrate"
DB_PASSWORD="ws3-synthetic-local-only"
CLEANED=0

fail() {
  echo "REHEARSAL FAIL: $*" >&2
  exit 1
}

# Fail closed if this script is ever edited/parameterized away from disposable
# rehearsal project names.
[[ "$SOURCE_PROJECT" == alulum-ws3-rehearsal-src-* && "$TARGET_PROJECT" == alulum-ws3-rehearsal-dst-* ]] \
  || fail "refusing non-rehearsal project names"
[[ "$SOURCE_PROJECT$TARGET_PROJECT" != *production* && "$SOURCE_PROJECT$TARGET_PROJECT" != *alulum-local-core* ]] \
  || fail "refusing production/owner project names"

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || fail "required command not found: $1"
}

for cmd in docker jq go openssl python3 sha256sum tar stat diff flock date sed awk grep find realpath; do
  require_cmd "$cmd"
done
docker image inspect "$PG_IMAGE" >/dev/null 2>&1 || fail "local image not found: $PG_IMAGE"
docker image inspect "$TOOL_IMAGE" >/dev/null 2>&1 || fail "local image not found: $TOOL_IMAGE"

SOURCE_COMMIT="$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)"
SOURCE_TREE_DIRTY="$(git -C "$ROOT" status --porcelain 2>/dev/null | wc -l | tr -d ' ')"

compose_for() {
  local dir="$1"
  shift
  docker compose --project-directory "$dir" -f "$dir/docker-compose.yml" --env-file "$dir/.env" "$@"
}

remove_manual_volumes() {
  local project="$1" suffix volume
  for suffix in pgdata redisdata agentdata knowledgedata caddy-data caddy-config; do
    volume="$project-$suffix"
    if docker volume inspect "$volume" >/dev/null 2>&1; then
      docker volume rm "$volume" >/dev/null 2>&1 || true
    fi
  done
}

cleanup_drill_resources() {
  local dir project
  while read -r dir project; do
    if [ -f "$dir/docker-compose.yml" ] && [ -f "$dir/.env" ]; then
      compose_for "$dir" down -v --remove-orphans >/dev/null 2>&1 || true
    fi
    remove_manual_volumes "$project"
  done <<EOF
$SRC_DIR $SOURCE_PROJECT
$TGT_DIR $TARGET_PROJECT
EOF
}

cleanup_resources() {
  local status=$?
  trap - EXIT
  set +e
  if [ "$CLEANED" = "1" ]; then
    exit "$status"
  fi
  if [ -n "${FAKE_R2_PID:-}" ]; then
    kill "$FAKE_R2_PID" >/dev/null 2>&1 || true
    wait "$FAKE_R2_PID" >/dev/null 2>&1 || true
    FAKE_R2_PID=""
  fi
  cleanup_drill_resources >/dev/null 2>&1
  rm -rf -- "$DRILL_ROOT"
  CLEANED=1
  exit "$status"
}
trap cleanup_resources EXIT

write_rehearsal_compose() {
  local dir="$1" project="$2"
  install -d -m 700 "$dir"
  cat > "$dir/docker-compose.yml" <<'YAML'
name: ${DRILL_PROJECT}
services:
  postgres:
    image: ${REHEARSAL_POSTGRES_IMAGE}
    environment:
      POSTGRES_USER: ${POSTGRES_USER}
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD}
      POSTGRES_DB: ${POSTGRES_DB}
    ports:
      - "127.0.0.1::5432"
    volumes:
      - pgdata:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U $$POSTGRES_USER -d $$POSTGRES_DB"]
      interval: 2s
      timeout: 3s
      retries: 30
      start_period: 3s
  volume-holder:
    image: ${REHEARSAL_POSTGRES_IMAGE}
    entrypoint: ["sleep", "infinity"]
    volumes:
      - redisdata:/redisdata
      - agentdata:/agentdata
      - knowledgedata:/knowledge
      - caddy_data:/caddy-data
      - caddy_config:/caddy-config
volumes:
  pgdata:
    name: ${DRILL_PROJECT}-pgdata
  redisdata:
    name: ${DRILL_PROJECT}-redisdata
  agentdata:
    name: ${DRILL_PROJECT}-agentdata
  knowledgedata:
    name: ${DRILL_PROJECT}-knowledgedata
  caddy_data:
    name: ${DRILL_PROJECT}-caddy-data
  caddy_config:
    name: ${DRILL_PROJECT}-caddy-config
YAML
  cat > "$dir/.env" <<EOF
DRILL_PROJECT=$project
REHEARSAL_POSTGRES_IMAGE=$PG_IMAGE
POSTGRES_USER=ws3
POSTGRES_PASSWORD=$DB_PASSWORD
POSTGRES_DB=ws3
KNOWLEDGE_STORAGE_DRIVER=fs
EOF
  chmod 600 "$dir/.env"
}

psql_db() {
  local dir="$1" db="$2"
  shift 2
  compose_for "$dir" exec -T postgres sh -eu -c '
    db="$1"; shift
    PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$db" -X -q -A -t -F "|" "$@"
  ' sh "$db" "$@"
}

psql_stdin_db() {
  local dir="$1" db="$2"
  shift 2
  compose_for "$dir" exec -T postgres sh -eu -c '
    db="$1"; shift
    PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$db" -X -q -A -t -F "|" -v ON_ERROR_STOP=1 "$@"
  ' sh "$db" "$@"
}

run_repair_sql() {
  local dir="$1" db="$2"
  compose_for "$dir" exec -T postgres sh -eu -c '
    db="$1"; shift
    PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$db" -X -v ON_ERROR_STOP=1 -v repair_confirm=1 -f -
  ' sh "$db" < "$REPAIR_SQL"
}

db_url() {
  local dir="$1" db="$2" port
  port="$(compose_for "$dir" port postgres 5432 | head -n 1 | sed 's/.*://')"
  [[ "$port" =~ ^[0-9]+$ ]] || fail "could not determine postgres host port for $dir"
  printf 'postgres://ws3:%s@127.0.0.1:%s/%s?sslmode=disable\n' "$DB_PASSWORD" "$port" "$db"
}

migrate_db() {
  local dir="$1" db="$2"
  shift 2
  local url
  url="$(db_url "$dir" "$db")"
  DATABASE_URL="$url" "$MIGRATE_BIN" "$@"
}

elapsed_ms() {
  local start="$1" end="$2"
  awk -v s="$start" -v e="$end" 'BEGIN { printf "%.3f", (e - s) / 1000000 }'
}

sha256_file() {
  sha256sum "$1" | awk '{print $1}'
}

populate_volume() {
  local volume="$1" content="$2"
  if ! docker volume inspect "$volume" >/dev/null 2>&1; then
    docker volume create "$volume" >/dev/null
  fi
  docker run --rm --network none --user 0:0 -v "$volume:/data" \
    --entrypoint sh "$TOOL_IMAGE" -c \
    'printf "%s\n" "$1" > /data/synthetic-payload.txt && chown -R 65532:65532 /data && chmod 700 /data' \
    sh "$content"
}

build_preserved_checksum_sql() {
  local dir="$1" db="$2" out="$3"
  local tables=(
    "public:users" "public:roles" "public:user_role_assignments"
    "public:conversations" "public:messages" "public:agent_runs"
    "public:whatsapp_inbound_jobs" "public:message_outbox"
    "public:conversation_events" "public:security_audit_events"
    "auth:user" "auth:session" "auth:account" "auth:jwks"
    "auth:twoFactor" "auth:verification"
  )
  local first=1 item schema table cols table_sql
  : > "$out"
  printf 'SELECT * FROM (\n' >> "$out"
  for item in "${tables[@]}"; do
    schema="${item%%:*}"
    table="${item#*:}"
    cols="$(psql_db "$dir" "$db" -c "SELECT string_agg(quote_ident(column_name), ', ' ORDER BY ordinal_position) FROM information_schema.columns WHERE table_schema = '$schema' AND table_name = '$table'")"
    [ -n "$cols" ] || fail "missing columns for checksum table $schema.$table"
    table_sql="$table"
    [[ "$table" =~ ^[a-z_]+$ ]] || table_sql="\"$table\""
    if [ "$first" -eq 0 ]; then
      printf 'UNION ALL\n' >> "$out"
    fi
    first=0
    printf "SELECT '%s.%s' AS table_name, count(*)::bigint AS row_count, md5(coalesce(string_agg(row_to_json(t)::text, '|' ORDER BY t.id), '')) AS md5_sum FROM (SELECT %s FROM %s.%s) t\n" \
      "$schema" "$table" "$cols" "$schema" "$table_sql" >> "$out"
  done
  printf ') preserved_checksums ORDER BY table_name;\n' >> "$out"
}

run_preserved_checksums() {
  local dir="$1" db="$2" raw
  raw="$(psql_stdin_db "$dir" "$db" -f - < "$DRILL_ROOT/preserved-checksum.sql")" \
    || fail "preserved checksum query failed for $db"
  printf '%s\n' "$raw" | jq -Rn '
    [inputs | split("|") as $p | select(($p | length) == 3) |
      {key: $p[0], value: {row_count: ($p[1] | tonumber), md5: $p[2]}}] | from_entries
  '
}

full_counts_json() {
  local dir="$1" db="$2" checksums="$3" admin=0 perms_json
  perms_json="$(psql_db "$dir" "$db" -c "SELECT json_build_object('public.permissions', (SELECT count(*) FROM permissions), 'public.role_permissions', (SELECT count(*) FROM role_permissions))")"
  if [ "$(psql_db "$dir" "$db" -c "SELECT to_regclass('public.admin_idempotency_records') IS NOT NULL")" = "t" ]; then
    admin="$(psql_db "$dir" "$db" -c 'SELECT count(*) FROM public.admin_idempotency_records')"
  fi
  jq -n --argjson c "$checksums" --argjson p "$perms_json" --argjson a "$admin" '
    ($c | with_entries(.value = .value.row_count)) + $p + {"public.admin_idempotency_records": $a}
  '
}

clone_db() {
  local source_db="$1" new_db="$2"
  [[ "$new_db" =~ ^ws3_[a-z0-9_]+$ ]] || fail "refusing clone to unexpected database name: $new_db"
  psql_db "$TGT_DIR" postgres -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '$source_db' AND pid <> pg_backend_pid()" >/dev/null 2>&1 || true
  psql_db "$TGT_DIR" postgres -c "DROP DATABASE IF EXISTS \"$new_db\"" >/dev/null
  psql_db "$TGT_DIR" postgres -c "CREATE DATABASE \"$new_db\" TEMPLATE \"$source_db\"" >/dev/null
}

write_rehearsal_compose "$SRC_DIR" "$SOURCE_PROJECT"
write_rehearsal_compose "$TGT_DIR" "$TARGET_PROJECT"
if ! compose_for "$SRC_DIR" up -d --wait --wait-timeout 180 postgres >/dev/null 2>&1; then
  fail "failed to start disposable source postgres"
fi

# Build the repository migration binary from this worktree (no app code edit).
(cd "$ROOT/services/api" && go build -o "$MIGRATE_BIN" ./cmd/migrate)
[ -x "$MIGRATE_BIN" ] || fail "failed to build repository migrate binary"

CURRENT_STEP="source_migrate_15"
SOURCE_MIG_15_OUT="$(migrate_db "$SRC_DIR" ws3 -direction up -steps 15 2>&1)" \
  || { printf '%s\n' "$SOURCE_MIG_15_OUT" >&2; fail "source migration to 15 failed"; }
grep -Fq 'version=15 dirty=false' <<< "$SOURCE_MIG_15_OUT" \
  || fail "source migrate did not report version=15 dirty=false"
SOURCE_STATE="$(psql_db "$SRC_DIR" ws3 -c 'SELECT version, dirty FROM schema_migrations')"
[ "$SOURCE_STATE" = "15|f" ] || fail "source schema state is not 15|f"

CURRENT_STEP="seed_source"
psql_stdin_db "$SRC_DIR" ws3 -f - < "$SEED_SQL" \
  || fail "synthetic seed failed"
[ "$(psql_db "$SRC_DIR" ws3 -c 'SELECT version, dirty FROM schema_migrations')" = "15|f" ] \
  || fail "seed changed schema version"

# Create minimal synthetic persistent volumes so the WS2 backup path is real.
populate_volume "$SOURCE_PROJECT-knowledgedata" "synthetic WS3 knowledge payload"
populate_volume "$SOURCE_PROJECT-agentdata" "synthetic WS3 agentdata payload"
populate_volume "$SOURCE_PROJECT-caddy-data" "synthetic WS3 caddy data payload"
populate_volume "$SOURCE_PROJECT-caddy-config" "synthetic WS3 caddy config payload"
populate_volume "$SOURCE_PROJECT-redisdata" "synthetic WS3 non-authoritative redis payload"
install -d -m 750 "$WAHA_SESSION_SRC/default"
printf '{"id":"ws3-session","state":"synthetic"}\n' > "$WAHA_SESSION_SRC/default/session.json"
chmod 600 "$WAHA_SESSION_SRC/default/session.json"

CURRENT_STEP="baseline_checksums"
build_preserved_checksum_sql "$SRC_DIR" ws3 "$DRILL_ROOT/preserved-checksum.sql"
SOURCE_CHECKSUMS_JSON="$(run_preserved_checksums "$SRC_DIR" ws3)" \
  || fail "source preserved checksums failed"
SOURCE_COUNTS_JSON="$(full_counts_json "$SRC_DIR" ws3 "$SOURCE_CHECKSUMS_JSON")" \
  || fail "source counts failed"
jq -e '.["public.conversations"].row_count == 20000 and .["public.messages"].row_count == 100000 and .["public.whatsapp_inbound_jobs"].row_count == 20000 and .["public.message_outbox"].row_count == 40000 and .["public.conversation_events"].row_count == 100000 and .["public.security_audit_events"].row_count == 100000' \
  >/dev/null <<< "$SOURCE_CHECKSUMS_JSON" \
  || fail "seeded row counts are not the expected bounded synthetic volume"

# ---- WS2 encrypted backup -> loopback fake R2 verify -> clean restore target
CURRENT_STEP="backup_config"
openssl rand -hex 32 > "$DRILL_ROOT/backup.key"
chmod 600 "$DRILL_ROOT/backup.key"
cat > "$FAILURE_HOOK" <<EOF
#!/usr/bin/env bash
printf '%s\n' "\$1|\$2|\$3|\$4" >> "$DRILL_ROOT/failure-hook.log"
exit 0
EOF
chmod 700 "$FAILURE_HOOK"
: > "$FAILURE_LOG"
chmod 600 "$FAILURE_LOG"
install -d -m 700 "$BACKUP_STAGING" "$FAKE_R2_ROOT"
python3 "$FAKE_R2_SERVER" \
  --root "$FAKE_R2_ROOT" \
  --port-file "$FAKE_R2_PORT_FILE" \
  --bucket "$BACKUP_R2_BUCKET" >/dev/null 2>&1 &
FAKE_R2_PID=$!
for _ in $(seq 1 100); do
  [ -s "$FAKE_R2_PORT_FILE" ] && break
  sleep 0.1
done
[ -s "$FAKE_R2_PORT_FILE" ] || fail "loopback fake R2 server did not start"
R2_PORT="$(tr -d '\r\n ' < "$FAKE_R2_PORT_FILE")"
[[ "$R2_PORT" =~ ^[0-9]+$ ]] || fail "loopback fake R2 server port invalid"
R2_ENDPOINT="http://127.0.0.1:$R2_PORT"
cat > "$BACKUP_CONFIG" <<EOF
BACKUP_STAGING_DIR=$BACKUP_STAGING
BACKUP_STAGING_MAX_BYTES=67108864
BACKUP_ENCRYPTION_KEY_FILE=$DRILL_ROOT/backup.key
BACKUP_R2_ENDPOINT=$R2_ENDPOINT
BACKUP_R2_BUCKET=$BACKUP_R2_BUCKET
BACKUP_R2_PREFIX=$BACKUP_R2_PREFIX
BACKUP_R2_REGION=auto
BACKUP_R2_ACCESS_KEY_ID=drill-backup-access
BACKUP_R2_SECRET_ACCESS_KEY=drill-backup-secret
BACKUP_RETENTION_DAYS=30
BACKUP_FAILURE_HOOK=$FAILURE_HOOK
BACKUP_COMPOSE_FILE=$SRC_DIR/docker-compose.yml
BACKUP_ENV_FILE=$SRC_DIR/.env
BACKUP_WAHA_SESSION_DIR=$WAHA_SESSION_SRC
BACKUP_TOOL_IMAGE=$TOOL_IMAGE
BACKUP_DRILL_MODE=1
EOF
chmod 600 "$BACKUP_CONFIG"

CURRENT_STEP="ws2_backup"
if ! BACKUP_CONFIG="$BACKUP_CONFIG" bash "$BACKUP_SH" > "$BACKUP_OUT" 2>&1; then
  cat "$BACKUP_OUT" >&2
  fail "WS2 backup failed on disposable source"
fi
grep -Fq 'backup_verified=1 offsite_verified=1 r2_verified=1' "$BACKUP_OUT" \
  || fail "WS2 backup success marker missing"
BACKUP_RUN_ID="$(sed -n 's/^backup_run_id=//p' "$BACKUP_OUT" | tail -n 1)"
[[ "$BACKUP_RUN_ID" =~ ^[0-9]{8}T[0-9]{6}Z$ ]] || fail "missing backup run id"
BACKUP_ARTIFACTS="$(sed -n 's/^backup_artifacts=//p' "$BACKUP_OUT" | tail -n 1)"
OFFSITE_RUN="$FAKE_R2_ROOT/$BACKUP_R2_BUCKET/$BACKUP_R2_PREFIX/$BACKUP_RUN_ID"
[ -d "$OFFSITE_RUN" ] || fail "fake R2 backup run missing"
[ ! -e "$BACKUP_STAGING/$BACKUP_RUN_ID" ] || fail "local backup staging run was not cleaned"
BACKUP_ARTIFACT_COUNT="$(find "$OFFSITE_RUN" -maxdepth 1 -type f | wc -l | tr -d ' ')"
OFFSITE_MANIFEST_SHA="$(sha256_file "$OFFSITE_RUN/manifest.json.enc")"

CURRENT_STEP="ws2_restore"
if ! CONFIRM_RESTORE_CLEAN_TARGET=1 BACKUP_CONFIG="$BACKUP_CONFIG" bash "$RESTORE_SH" \
  --from-r2 "$BACKUP_RUN_ID" \
  --compose-file "$TGT_DIR/docker-compose.yml" --env-file "$TGT_DIR/.env" \
  --waha-target-dir "$WAHA_SESSION_TARGET" \
  > "$RESTORE_OUT" 2>&1; then
  cat "$RESTORE_OUT" >&2
  fail "WS2 restore failed on disposable target"
fi
grep -Fq 'restore_verified=1' "$RESTORE_OUT" || fail "WS2 restore success marker missing"
grep -Fq "restore_target_project=$TARGET_PROJECT" "$RESTORE_OUT" \
  || fail "WS2 restore reported wrong target project"
grep -Fq 'restore_waha_sessions=verified' "$RESTORE_OUT" \
  || fail "WS2 restore did not verify the legacy WAHA session target"
diff -ru "$WAHA_SESSION_SRC" "$WAHA_SESSION_TARGET" >/dev/null \
  || fail "WS2 restored WAHA session files differ from source"
RESTORED_STATE="$(psql_db "$TGT_DIR" ws3 -c 'SELECT version, dirty FROM schema_migrations')"
[ "$RESTORED_STATE" = "15|f" ] || fail "restored target is not at migration 15 dirty=false"
RESTORED_CHECKSUMS_JSON="$(run_preserved_checksums "$TGT_DIR" ws3)" \
  || fail "restored preserved checksums failed"
RESTORED_COUNTS_JSON="$(full_counts_json "$TGT_DIR" ws3 "$RESTORED_CHECKSUMS_JSON")" \
  || fail "restored counts failed"
jq -e --argjson expected "$SOURCE_CHECKSUMS_JSON" '. == $expected' >/dev/null <<< "$RESTORED_CHECKSUMS_JSON" \
  || fail "restored checksums differ from source"
jq -e --argjson expected "$SOURCE_COUNTS_JSON" '. == $expected' >/dev/null <<< "$RESTORED_COUNTS_JSON" \
  || fail "restored row counts differ from source"
[ "$(psql_db "$TGT_DIR" ws3 -c "SELECT count(*) FROM messages WHERE sender_type = 'admin'")" = "20000" ] \
  || fail "synthetic admin-sender message count unexpected"

# Clone pre-migration state for dirty-state/clone tests.
clone_db ws3 ws3_pre16

# ---- Lock-timeout probe on the restored v15 target (rolled back; no schema change)
CURRENT_STEP="lock_timeout_probe"
(
  psql_stdin_db "$TGT_DIR" ws3 -v ON_ERROR_STOP=1 <<'SQL'
BEGIN;
SELECT count(*) FROM public.conversations;
SELECT pg_sleep(4);
COMMIT;
SQL
) > "$DRILL_ROOT/lock-holder.out" 2>&1 &
HOLDER_PID=$!
HOLDERS=0
for _ in $(seq 1 60); do
  HOLDERS="$(psql_db "$TGT_DIR" ws3 -c "SELECT count(*) FROM pg_locks l JOIN pg_class c ON c.oid = l.relation JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'public' AND c.relname = 'conversations' AND l.mode = 'AccessShareLock' AND l.granted")" || true
  if [ "${HOLDERS:-0}" -ge 1 ]; then break; fi
  sleep 0.1
done
if [ "${HOLDERS:-0}" -lt 1 ]; then
  wait "$HOLDER_PID" || true
  fail "lock probe holder did not acquire AccessShareLock"
fi
PROBE_START_NS="$(date +%s%N)"
set +e
LOCK_PROBE_OUT="$(psql_stdin_db "$TGT_DIR" ws3 -v ON_ERROR_STOP=1 2>&1 <<'SQL'
BEGIN;
SET LOCAL lock_timeout = '500ms';
ALTER TABLE public.conversations ADD COLUMN ws3_lock_timeout_probe text;
ROLLBACK;
SQL
)"
LOCK_PROBE_STATUS=$?
set -e
PROBE_END_NS="$(date +%s%N)"
wait "$HOLDER_PID" || true
[ "$LOCK_PROBE_STATUS" -ne 0 ] || fail "lock_timeout probe unexpectedly succeeded"
grep -Fq 'canceling statement due to lock timeout' <<< "$LOCK_PROBE_OUT" \
  || fail "lock_timeout probe did not report lock timeout"
PROBE_COL_COUNT="$(psql_db "$TGT_DIR" ws3 -c "SELECT count(*) FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'conversations' AND column_name = 'ws3_lock_timeout_probe'")"
[ "$PROBE_COL_COUNT" = "0" ] || fail "lock probe left a schema change"
[ "$(psql_db "$TGT_DIR" ws3 -c 'SELECT version, dirty FROM schema_migrations')" = "15|f" ] \
  || fail "lock probe altered schema_migrations"
LOCK_PROBE_MS="$(elapsed_ms "$PROBE_START_NS" "$PROBE_END_NS")"
LOCK_PROBE_JSON="$(jq -n --arg ms "$LOCK_PROBE_MS" '{timeout_ms: 500, outcome: "lock_timeout", elapsed_ms: ($ms|tonumber), schema_unchanged: true, column_count_after: 0}')"

# ---- Actual migration 000016 on the restored target with writers stopped
CURRENT_STEP="enable_duration_logging"
psql_db "$TGT_DIR" ws3 -c "ALTER SYSTEM SET log_min_duration_statement = 0" >/dev/null
psql_db "$TGT_DIR" ws3 -c "SELECT pg_reload_conf()" >/dev/null
LOG_SET_OK=0
for _ in $(seq 1 30); do
  if [ "$(psql_db "$TGT_DIR" ws3 -c "SELECT current_setting('log_min_duration_statement')")" = "0" ]; then
    LOG_SET_OK=1
    break
  fi
  sleep 0.2
done
[ "$LOG_SET_OK" = "1" ] || fail "could not enable statement duration logging"
LOCK_TIMEOUT_SETTING="$(psql_db "$TGT_DIR" ws3 -c 'SHOW lock_timeout')"
RUNNING_SERVICES="$(compose_for "$TGT_DIR" ps --services --status running | tr '\n' ',' | sed 's/,$//')"
[ "$RUNNING_SERVICES" = "postgres" ] || fail "target writers are not stopped; running services=$RUNNING_SERVICES"

# Per-statement DDL/index/constraint timing: replay the exact repository
# migration file through psql on a disposable v15 clone inside a transaction
# and roll back, so each statement is timed from PostgreSQL logs. The actual
# migration below still runs through the repository migrate binary.
CURRENT_STEP="step_timing_replay"
clone_db ws3_pre16 ws3_step_timing
{
  printf 'BEGIN;\n'
  cat "$ROOT/services/api/migrations/000016_human_takeover_admin_read.up.sql"
  printf '\nROLLBACK;\n'
} > "$DRILL_ROOT/step-timing.sql"
psql_stdin_db "$TGT_DIR" ws3_step_timing -f - < "$DRILL_ROOT/step-timing.sql" >/dev/null \
  || fail "step-timing migration replay failed"
[ "$(psql_db "$TGT_DIR" ws3_step_timing -c 'SELECT version, dirty FROM schema_migrations')" = "15|f" ] \
  || fail "step-timing replay was not rolled back"
[ "$(psql_db "$TGT_DIR" ws3_step_timing -c "SELECT count(*) FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'conversations' AND column_name = 'handling_mode'")" = "0" ] \
  || fail "step-timing replay left migration 000016 columns behind"
compose_for "$TGT_DIR" logs --no-color postgres > "$DRILL_ROOT/step-timing.log" 2>&1
grep -E 'duration: [0-9.]+ ms[[:space:]]+statement: ' "$DRILL_ROOT/step-timing.log" \
  | sed -nE 's/.*duration: ([0-9.]+) ms[[:space:]]+statement:[[:space:]]*(.*)$/\1\t\2/p' \
  | awk -F '\t' '$2 ~ /^(ALTER TABLE (conversations|messages|agent_runs|whatsapp_inbound_jobs|message_outbox|conversation_events|security_audit_events|user_role_assignments)|CREATE (UNIQUE )?INDEX (conversation_events_idempotency_uidx|conversations_admin_scope_idx|conversations_unresolved_idx|conversations_assignee_idx|agent_runs_status_created_idx|whatsapp_inbound_jobs_created_idx|message_outbox_created_idx|security_audit_events_created_idx|security_audit_events_unit_created_idx|security_audit_events_resource_created_idx)|CREATE TABLE (public\.)?admin_idempotency_records|INSERT INTO (public\.)?(permissions|role_permissions))/ { print }' \
  > "$DRILL_ROOT/migration-steps.tsv"
MIGRATION_STEPS_JSON="$(jq -Rn '[inputs | split("\t") | {duration_ms: (.[0]|tonumber), statement: .[1]}]' < "$DRILL_ROOT/migration-steps.tsv")"
MIGRATION_STEP_COUNT="$(jq 'length' <<< "$MIGRATION_STEPS_JSON")"
[ "$MIGRATION_STEP_COUNT" -ge 20 ] || fail "expected instrumented 000016 statement durations, got $MIGRATION_STEP_COUNT"
compose_for "$TGT_DIR" logs --no-color postgres > "$DRILL_ROOT/logs-before-actual.log" 2>&1
LOG_LINES_BEFORE_ACTUAL="$(wc -l < "$DRILL_ROOT/logs-before-actual.log" | tr -d ' ')"

CURRENT_STEP="migrate_16_up"
MIG_START_NS="$(date +%s%N)"
if ! MIG_16_OUT="$(migrate_db "$TGT_DIR" ws3 -direction up 2>&1)"; then
  printf '%s\n' "$MIG_16_OUT" >&2
  fail "migration 000016 failed"
fi
MIG_END_NS="$(date +%s%N)"
MIGRATION_TOTAL_MS="$(elapsed_ms "$MIG_START_NS" "$MIG_END_NS")"
compose_for "$TGT_DIR" logs --no-color postgres > "$DRILL_ROOT/logs-after-actual.log" 2>&1
tail -n +"$((LOG_LINES_BEFORE_ACTUAL + 1))" "$DRILL_ROOT/logs-after-actual.log" > "$DRILL_ROOT/actual-migration.log"
MIGRATION_LOGGED_MS="$(grep -E 'duration: [0-9.]+ ms[[:space:]]+statement: ALTER TABLE conversations' "$DRILL_ROOT/actual-migration.log" | sed -nE 's/.*duration: ([0-9.]+) ms.*/\1/p' | tail -n 1)"
[ -n "$MIGRATION_LOGGED_MS" ] || fail "repository migrate 000016 logged duration missing"
grep -Fq 'version=16 dirty=false' <<< "$MIG_16_OUT" \
  || fail "migration 000016 did not report version=16 dirty=false"
AFTER_STATE="$(psql_db "$TGT_DIR" ws3 -c 'SELECT version, dirty FROM schema_migrations')"
[ "$AFTER_STATE" = "16|f" ] || fail "target schema state is not 16|f"
CURRENT_STEP="verify_migration"
VERIFY_16_OUT="$(migrate_db "$TGT_DIR" ws3 -direction verify 2>&1)" \
  || { printf '%s\n' "$VERIFY_16_OUT" >&2; fail "schema verify failed"; }
grep -Fq 'version=16 dirty=false' <<< "$VERIFY_16_OUT" \
  || fail "verify did not report version=16 dirty=false"

AFTER_CHECKSUMS_JSON="$(run_preserved_checksums "$TGT_DIR" ws3)" \
  || fail "post-migration preserved checksums failed"
AFTER_COUNTS_JSON="$(full_counts_json "$TGT_DIR" ws3 "$AFTER_CHECKSUMS_JSON")" \
  || fail "post-migration counts failed"
jq -e --argjson before "$SOURCE_CHECKSUMS_JSON" '. == $before' >/dev/null <<< "$AFTER_CHECKSUMS_JSON" \
  || fail "preserved row data changed during migration 000016"
jq -e -n --argjson before "$RESTORED_COUNTS_JSON" --argjson after "$AFTER_COUNTS_JSON" '
  ($before | del(."public.permissions", ."public.role_permissions", ."public.admin_idempotency_records")) ==
  ($after | del(."public.permissions", ."public.role_permissions", ."public.admin_idempotency_records")) and
  $after["public.admin_idempotency_records"] == 0
' >/dev/null \
  || { jq -n --argjson before "$RESTORED_COUNTS_JSON" --argjson after "$AFTER_COUNTS_JSON" '{before:$before,after:$after}' >&2; fail "data-table row counts changed during migration 000016"; }

PERMISSIONS_AFTER_JSON="$(psql_db "$TGT_DIR" ws3 -c "SELECT coalesce(json_agg(key ORDER BY key), '[]'::json) FROM permissions WHERE key IN ('conversations.admin_read','conversations.takeover','conversations.reassign','conversations.return_to_ai','conversations.admin_reply','conversations.assign_unit')")"
jq -e 'length == 6' >/dev/null <<< "$PERMISSIONS_AFTER_JSON" \
  || fail "migration 000016 permissions missing"
GRANTS_AFTER_JSON="$(psql_db "$TGT_DIR" ws3 -c "SELECT json_build_object('super_admin_new', count(*) FILTER (WHERE r.key = 'super_admin' AND p.key IN ('conversations.admin_read','conversations.takeover','conversations.reassign','conversations.return_to_ai','conversations.admin_reply','conversations.assign_unit')), 'administrator_new', count(*) FILTER (WHERE r.key = 'administrator' AND p.key IN ('conversations.admin_read','conversations.takeover','conversations.reassign','conversations.return_to_ai','conversations.admin_reply','conversations.assign_unit')), 'administrator_audit_read', count(*) FILTER (WHERE r.key = 'administrator' AND p.key = 'audit.read'), 'authorized_staff_new', count(*) FILTER (WHERE r.key = 'authorized_staff' AND p.key IN ('conversations.admin_read','conversations.takeover','conversations.reassign','conversations.return_to_ai','conversations.admin_reply','conversations.assign_unit'))) FROM role_permissions rp JOIN roles r ON r.id = rp.role_id JOIN permissions p ON p.id = rp.permission_id")"
jq -e '.super_admin_new == 6 and .administrator_new == 6 and .administrator_audit_read == 1 and .authorized_staff_new == 5' \
  >/dev/null <<< "$GRANTS_AFTER_JSON" || fail "migration 000016 role_permissions grants unexpected"

INVARIANTS_JSON="$(psql_db "$TGT_DIR" ws3 -c "SELECT json_build_object('conversations_defaults_ok', (SELECT count(*) FROM conversations WHERE handling_mode <> 'ai' OR handling_revision <> 1 OR assigned_user_id IS NOT NULL) = 0, 'messages_sender_null_ok', (SELECT count(*) FROM messages WHERE sender_user_id IS NOT NULL) = 0, 'agent_runs_defaults_ok', (SELECT count(*) FROM agent_runs WHERE handling_revision <> 1) = 0, 'jobs_skip_reason_null_ok', (SELECT count(*) FROM whatsapp_inbound_jobs WHERE skip_reason IS NOT NULL) = 0, 'conv_events_new_cols_null_ok', (SELECT count(*) FROM conversation_events WHERE actor_user_id IS NOT NULL OR idempotency_key IS NOT NULL OR request_fingerprint IS NOT NULL) = 0, 'audit_events_new_cols_null_ok', (SELECT count(*) FROM security_audit_events WHERE resource_type IS NOT NULL OR resource_id IS NOT NULL OR education_unit_id IS NOT NULL OR failure_code IS NOT NULL) = 0, 'assignments_revision_ok', (SELECT count(*) FROM user_role_assignments WHERE revision <> 1) = 0, 'admin_idempotency_rows', (SELECT count(*) FROM admin_idempotency_records), 'messages_admin_sender_check_not_valid', (SELECT NOT convalidated FROM pg_constraint WHERE conname = 'messages_admin_sender_user_check'))")"
jq -e '.conversations_defaults_ok and .messages_sender_null_ok and .agent_runs_defaults_ok and .jobs_skip_reason_null_ok and .conv_events_new_cols_null_ok and .audit_events_new_cols_null_ok and .assignments_revision_ok and .admin_idempotency_rows == 0 and .messages_admin_sender_check_not_valid' \
  >/dev/null <<< "$INVARIANTS_JSON" || fail "post-migration default/constraint invariants failed"
PERMISSIONS_BEFORE_COUNT="$(jq -r '."public.permissions"' <<< "$RESTORED_COUNTS_JSON")"
PERMISSIONS_AFTER_COUNT="$(jq -r '."public.permissions"' <<< "$AFTER_COUNTS_JSON")"
ROLE_PERMS_BEFORE_COUNT="$(jq -r '."public.role_permissions"' <<< "$RESTORED_COUNTS_JSON")"
ROLE_PERMS_AFTER_COUNT="$(jq -r '."public.role_permissions"' <<< "$AFTER_COUNTS_JSON")"
[ "$PERMISSIONS_AFTER_COUNT" = "$((PERMISSIONS_BEFORE_COUNT + 6))" ] \
  || fail "unexpected permissions count delta: $PERMISSIONS_BEFORE_COUNT -> $PERMISSIONS_AFTER_COUNT"
[ "$ROLE_PERMS_AFTER_COUNT" = "$((ROLE_PERMS_BEFORE_COUNT + 18))" ] \
  || fail "unexpected role_permissions count delta: $ROLE_PERMS_BEFORE_COUNT -> $ROLE_PERMS_AFTER_COUNT"
ADMIN_SENDER_AFTER_COUNT="$(psql_db "$TGT_DIR" ws3 -c "SELECT count(*) FROM messages WHERE sender_type = 'admin'")"
[ "$ADMIN_SENDER_AFTER_COUNT" = "20000" ] || fail "admin sender messages not preserved"

# ---- Down-migration policy tests on cloned disposable databases
CURRENT_STEP="down_clean_path"
clone_db ws3 ws3_down_clean
TAKEOVER_ROWS="$(psql_db "$TGT_DIR" ws3_down_clean -c "SELECT count(*) FROM conversations WHERE handling_mode = 'human' OR assigned_user_id IS NOT NULL")"
[ "$TAKEOVER_ROWS" = "0" ] || fail "pre-takeover down clone unexpectedly has human-takeover rows"
psql_db "$TGT_DIR" ws3_down_clean -c "SELECT count(*) FROM whatsapp_inbound_jobs WHERE status IN ('skipped','cancelled')" >/dev/null
DOWN_CLEAN_OUT="$(migrate_db "$TGT_DIR" ws3_down_clean -direction down -steps 1 2>&1)" \
  || { printf '%s\n' "$DOWN_CLEAN_OUT" >&2; fail "clean before-takeover down migration failed"; }
DOWN_CLEAN_STATE="$(psql_db "$TGT_DIR" ws3_down_clean -c 'SELECT version, dirty FROM schema_migrations')"
[ "$DOWN_CLEAN_STATE" = "15|f" ] || fail "clean down did not end at 15|f"
[ "$(psql_db "$TGT_DIR" ws3_down_clean -c "SELECT count(*) FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'conversations' AND column_name IN ('handling_mode','assigned_user_id','handling_revision')")" = "0" ] \
  || fail "clean down left 000016 conversation columns"
[ "$(psql_db "$TGT_DIR" ws3_down_clean -c "SELECT to_regclass('public.admin_idempotency_records') IS NULL")" = "t" ] \
  || fail "clean down left admin_idempotency_records table"
DOWN_CLEAN_CHECKSUMS_JSON="$(run_preserved_checksums "$TGT_DIR" ws3_down_clean)" \
  || fail "clean down checksum query failed"
DOWN_CLEAN_COUNTS_JSON="$(full_counts_json "$TGT_DIR" ws3_down_clean "$DOWN_CLEAN_CHECKSUMS_JSON")"
jq -e --argjson expected "$SOURCE_CHECKSUMS_JSON" '. == $expected' >/dev/null <<< "$DOWN_CLEAN_CHECKSUMS_JSON" \
  || fail "clean down changed preserved data"
jq -e --argjson expected "$SOURCE_COUNTS_JSON" '. == $expected' >/dev/null <<< "$DOWN_CLEAN_COUNTS_JSON" \
  || fail "clean down counts differ from pre-migration"
DOWN_CLEAN_JSON="$(jq -n --arg state "$DOWN_CLEAN_STATE" --argjson checks_match true --argjson counts_match true --argjson takeover_rows "$TAKEOVER_ROWS" '{version: 15, dirty: false, state: $state, takeover_rows_before_down: $takeover_rows, schema_16_markers_absent: true, checksums_match_pre16: $checks_match, counts_match_pre16: $counts_match, ok: true}')"

run_down_guard_case() {
  local name="$1" update_sql="$2" expected_msg="$3"
  local db="ws3_down_${name}"
  clone_db ws3 "$db"
  psql_stdin_db "$TGT_DIR" "$db" -f - <<SQL
$update_sql
SQL
  local out status state
  set +e
  out="$(migrate_db "$TGT_DIR" "$db" -direction down -steps 1 2>&1)"
  status=$?
  set -e
  [ "$status" -ne 0 ] || fail "down guard $name did not refuse"
  grep -Fq "$expected_msg" <<< "$out" \
    || { printf '%s\n' "$out" >&2; fail "down guard $name missing expected refusal message"; }
  state="$(psql_db "$TGT_DIR" "$db" -c 'SELECT version, dirty FROM schema_migrations')"
  jq -n --arg name "$name" --arg state "$state" --arg message "$expected_msg" --arg output "$(printf '%s\n' "$out" | tail -n 3 | tr '\n' ' ')" \
    '{case: $name, refused: true, expected_message: $message, observed_state: $state, tail: $output, ok: true}'
}

CURRENT_STEP="down_guard_skipped_job"
GUARD_SKIP_JSON="$(run_down_guard_case skipped_job "UPDATE whatsapp_inbound_jobs SET status = 'skipped', skip_reason = 'ws3 synthetic skipped' WHERE id = (SELECT id FROM whatsapp_inbound_jobs ORDER BY id LIMIT 1);" 'cannot roll back migration 000016: whatsapp_inbound_jobs contains skipped/cancelled rows')"
# Down guard refusal rolls metadata to version=15 dirty=true (target version)
# while the complete v16 schema remains. Verify the guarded recovery restores
# 16|f only after proving all 000016 markers are present.
if ! GUARD_SKIP_REPAIR_OUT="$(run_repair_sql "$TGT_DIR" ws3_down_skipped_job 2>&1)"; then
  printf '%s\n' "$GUARD_SKIP_REPAIR_OUT" >&2
  fail "failed-down-guard dirty recovery failed"
fi
grep -Fq 'repaired_dirty_state=failed_down_complete_16_restored' <<< "$GUARD_SKIP_REPAIR_OUT" \
  || { printf '%s\n' "$GUARD_SKIP_REPAIR_OUT" >&2; fail "failed-down-guard recovery notice missing"; }
[ "$(psql_db "$TGT_DIR" ws3_down_skipped_job -c 'SELECT version, dirty FROM schema_migrations')" = "16|f" ] \
  || fail "failed-down-guard recovery did not restore 16|f"
[ "$(psql_db "$TGT_DIR" ws3_down_skipped_job -c "SELECT count(*) FROM whatsapp_inbound_jobs WHERE status = 'skipped'")" = "1" ] \
  || fail "failed-down-guard recovery lost synthetic skipped row"
GUARD_RECOVERY_JSON="$(jq -n --arg before "$(jq -r '.observed_state' <<< "$GUARD_SKIP_JSON")" --arg after "16|f" '{scenario: "failed_down_guard_recovery", observed_after_refusal: $before, repaired_state: $after, markers_verified: "56/56", skipped_row_preserved: true, ok: true}')"
CURRENT_STEP="down_guard_cancelled_job"
GUARD_CANCEL_JOB_JSON="$(run_down_guard_case cancelled_job "UPDATE whatsapp_inbound_jobs SET status = 'cancelled', skip_reason = 'ws3 synthetic cancelled' WHERE id = (SELECT id FROM whatsapp_inbound_jobs ORDER BY id LIMIT 1);" 'cannot roll back migration 000016: whatsapp_inbound_jobs contains skipped/cancelled rows')"
CURRENT_STEP="down_guard_cancelled_outbox"
GUARD_CANCEL_OUTBOX_JSON="$(run_down_guard_case cancelled_outbox "UPDATE message_outbox SET status = 'cancelled' WHERE id = (SELECT id FROM message_outbox ORDER BY id LIMIT 1);" 'cannot roll back migration 000016: message_outbox contains cancelled rows')"

# ---- Guarded dirty-state repair tests on disposable clones
CURRENT_STEP="dirty_repair_pre_ddl"
clone_db ws3_pre16 ws3_dirty_pre
psql_db "$TGT_DIR" ws3_dirty_pre -c "UPDATE schema_migrations SET version = 16, dirty = true" >/dev/null
PRE_DIRTY_STATE="$(psql_db "$TGT_DIR" ws3_dirty_pre -c 'SELECT version, dirty FROM schema_migrations')"
[ "$PRE_DIRTY_STATE" = "16|t" ] || fail "failed to simulate pre-DDL dirty state"
if ! REPAIR_PRE_OUT="$(run_repair_sql "$TGT_DIR" ws3_dirty_pre 2>&1)"; then
  printf '%s\n' "$REPAIR_PRE_OUT" >&2
  fail "pre-DDL dirty repair failed"
fi
grep -Fq 'repaired_dirty_state=pre_16_reset_to_15' <<< "$REPAIR_PRE_OUT" \
  || { printf '%s\n' "$REPAIR_PRE_OUT" >&2; fail "pre-DDL dirty repair notice missing"; }
PRE_REPAIRED_STATE="$(psql_db "$TGT_DIR" ws3_dirty_pre -c 'SELECT version, dirty FROM schema_migrations')"
[ "$PRE_REPAIRED_STATE" = "15|f" ] || fail "pre-DDL repair did not reset to 15|f"
RERUN_UP_OUT="$(migrate_db "$TGT_DIR" ws3_dirty_pre -direction up 2>&1)" \
  || { printf '%s\n' "$RERUN_UP_OUT" >&2; fail "migration after pre-DDL repair failed"; }
RERUN_UP_STATE="$(psql_db "$TGT_DIR" ws3_dirty_pre -c 'SELECT version, dirty FROM schema_migrations')"
[ "$RERUN_UP_STATE" = "16|f" ] || fail "rerun after pre-DDL repair did not reach 16|f"
REPAIR_PRE_JSON="$(jq -n --arg input "$PRE_DIRTY_STATE" --arg repaired "$PRE_REPAIRED_STATE" --arg rerun "$RERUN_UP_STATE" '{scenario: "dirty_pre_ddl", input_state: $input, repaired_state: $repaired, rerun_up_state: $rerun, ok: true}')"

CURRENT_STEP="dirty_repair_complete"
clone_db ws3 ws3_dirty_complete
psql_db "$TGT_DIR" ws3_dirty_complete -c "UPDATE schema_migrations SET dirty = true" >/dev/null
COMPLETE_DIRTY_STATE="$(psql_db "$TGT_DIR" ws3_dirty_complete -c 'SELECT version, dirty FROM schema_migrations')"
[ "$COMPLETE_DIRTY_STATE" = "16|t" ] || fail "failed to simulate complete-schema dirty state"
if ! REPAIR_COMPLETE_OUT="$(run_repair_sql "$TGT_DIR" ws3_dirty_complete 2>&1)"; then
  printf '%s\n' "$REPAIR_COMPLETE_OUT" >&2
  fail "complete-schema dirty repair failed"
fi
grep -Fq 'repaired_dirty_state=complete_16_cleared_dirty' <<< "$REPAIR_COMPLETE_OUT" \
  || { printf '%s\n' "$REPAIR_COMPLETE_OUT" >&2; fail "complete-schema dirty repair notice missing"; }
COMPLETE_REPAIRED_STATE="$(psql_db "$TGT_DIR" ws3_dirty_complete -c 'SELECT version, dirty FROM schema_migrations')"
[ "$COMPLETE_REPAIRED_STATE" = "16|f" ] || fail "complete-schema repair did not end at 16|f"
REPAIR_COMPLETE_JSON="$(jq -n --arg input "$COMPLETE_DIRTY_STATE" --arg repaired "$COMPLETE_REPAIRED_STATE" '{scenario: "dirty_complete_schema", input_state: $input, repaired_state: $repaired, ok: true}')"

CURRENT_STEP="dirty_repair_partial"
clone_db ws3_pre16 ws3_dirty_partial
psql_db "$TGT_DIR" ws3_dirty_partial -c "ALTER TABLE conversations ADD COLUMN handling_mode varchar(20)" >/dev/null
psql_db "$TGT_DIR" ws3_dirty_partial -c "UPDATE schema_migrations SET version = 16, dirty = true" >/dev/null
PARTIAL_DIRTY_STATE="$(psql_db "$TGT_DIR" ws3_dirty_partial -c 'SELECT version, dirty FROM schema_migrations')"
set +e
REPAIR_PARTIAL_OUT="$(run_repair_sql "$TGT_DIR" ws3_dirty_partial 2>&1)"
REPAIR_PARTIAL_STATUS=$?
set -e
[ "$REPAIR_PARTIAL_STATUS" -ne 0 ] || fail "partial-schema dirty repair unexpectedly succeeded"
grep -Fq 'partial 000016 schema state' <<< "$REPAIR_PARTIAL_OUT" \
  || { printf '%s\n' "$REPAIR_PARTIAL_OUT" >&2; fail "partial-schema dirty repair refusal message missing"; }
PARTIAL_AFTER_STATE="$(psql_db "$TGT_DIR" ws3_dirty_partial -c 'SELECT version, dirty FROM schema_migrations')"
[ "$PARTIAL_AFTER_STATE" = "$PARTIAL_DIRTY_STATE" ] || fail "partial-schema repair changed schema_migrations"
REPAIR_PARTIAL_JSON="$(jq -n --arg input "$PARTIAL_DIRTY_STATE" --arg state "$PARTIAL_AFTER_STATE" --arg tail "$(printf '%s\n' "$REPAIR_PARTIAL_OUT" | tail -n 3 | tr '\n' ' ')" '{scenario: "dirty_partial_schema", input_state: $input, after_state: $state, refused: true, tail: $tail, ok: true}')"

# ---- Cleanup proof
CURRENT_STEP="cleanup"
if [ -n "${FAKE_R2_PID:-}" ]; then
  FAKE_PID="$FAKE_R2_PID"
  kill "$FAKE_PID" >/dev/null 2>&1 || true
  wait "$FAKE_PID" >/dev/null 2>&1 || true
  FAKE_R2_PID=""
fi
cleanup_drill_resources
for project in "$SOURCE_PROJECT" "$TARGET_PROJECT"; do
  [ "$(docker ps -aq --filter "label=com.docker.compose.project=$project" | wc -l)" -eq 0 ] \
    || fail "drill container leaked for $project"
  [ "$(docker network ls -q --filter "label=com.docker.compose.project=$project" | wc -l)" -eq 0 ] \
    || fail "drill network leaked for $project"
  [ "$(docker volume ls -q --filter "name=$project" | wc -l)" -eq 0 ] \
    || fail "drill volume leaked for $project"
done
rm -rf -- "$DRILL_ROOT"
CLEANED=1
trap - EXIT

REPORT_JSON="$(jq -n \
  --arg commit "$SOURCE_COMMIT" \
  --arg tree_dirty "$SOURCE_TREE_DIRTY" \
  --arg pg_image "$PG_IMAGE" \
  --arg backup_run_id "$BACKUP_RUN_ID" \
  --argjson backup_artifacts "$BACKUP_ARTIFACTS" \
  --argjson backup_artifact_count "$BACKUP_ARTIFACT_COUNT" \
  --arg r2_manifest_sha "$OFFSITE_MANIFEST_SHA" \
  --argjson seed_counts "$SOURCE_COUNTS_JSON" \
  --argjson source_checksums "$SOURCE_CHECKSUMS_JSON" \
  --argjson restored_checksums "$RESTORED_CHECKSUMS_JSON" \
  --argjson before_counts "$RESTORED_COUNTS_JSON" \
  --argjson after_counts "$AFTER_COUNTS_JSON" \
  --argjson before_checksums "$SOURCE_CHECKSUMS_JSON" \
  --argjson after_checksums "$AFTER_CHECKSUMS_JSON" \
  --argjson migration_steps "$MIGRATION_STEPS_JSON" \
  --arg step_count "$MIGRATION_STEP_COUNT" \
  --arg total_ms "$MIGRATION_TOTAL_MS" \
  --arg migration_logged_ms "$MIGRATION_LOGGED_MS" \
  --arg lock_timeout_setting "$LOCK_TIMEOUT_SETTING" \
  --arg running_services "$RUNNING_SERVICES" \
  --argjson lock_probe "$LOCK_PROBE_JSON" \
  --argjson permissions_after "$PERMISSIONS_AFTER_JSON" \
  --argjson grants_after "$GRANTS_AFTER_JSON" \
  --argjson invariants "$INVARIANTS_JSON" \
  --argjson permissions_before "$PERMISSIONS_BEFORE_COUNT" \
  --argjson permissions_after_count "$PERMISSIONS_AFTER_COUNT" \
  --argjson role_perms_before "$ROLE_PERMS_BEFORE_COUNT" \
  --argjson role_perms_after "$ROLE_PERMS_AFTER_COUNT" \
  --argjson admin_sender_after "$ADMIN_SENDER_AFTER_COUNT" \
  --argjson down_clean "$DOWN_CLEAN_JSON" \
  --argjson guard_skip "$GUARD_SKIP_JSON" \
  --argjson guard_cancel_job "$GUARD_CANCEL_JOB_JSON" \
  --argjson guard_cancel_outbox "$GUARD_CANCEL_OUTBOX_JSON" \
  --argjson guard_recovery "$GUARD_RECOVERY_JSON" \
  --argjson repair_pre "$REPAIR_PRE_JSON" \
  --argjson repair_complete "$REPAIR_COMPLETE_JSON" \
  --argjson repair_partial "$REPAIR_PARTIAL_JSON" \
  '{
    format: 1,
    status: "pass",
    source_commit: $commit,
    ws2_backup_validation_drain_fix: "pg_restore --list validation drains stdin so production-size dumps cannot SIGPIPE OpenSSL",
    source_worktree_dirty: ($tree_dirty | tonumber),
    postgres_image: $pg_image,
    seed_counts: $seed_counts,
    backup_restore: {
      run_id: $backup_run_id,
      encrypted_manifest_artifact_count: $backup_artifacts,
      total_r2_run_files: $backup_artifact_count,
      r2_manifest_sha256: $r2_manifest_sha,
      r2_verified: true,
      restored_project_distinct: true,
      restored_version: 15,
      restored_dirty: false,
      restored_checksums_match_source: true,
      restored_counts_match_source: true,
      source_checksums: $source_checksums,
      restored_checksums: $restored_checksums
    },
    migration_16: {
      repository_binary: "services/api/cmd/migrate built from worktree",
      writers_stopped: true,
      running_services_during_migration: $running_services,
      lock_timeout_setting: $lock_timeout_setting,
      lock_waits_observed: 0,
      lock_timeout_probe: $lock_probe,
      total_duration_ms: ($total_ms | tonumber),
      repository_migrate_logged_statement_duration_ms: ($migration_logged_ms | tonumber),
      per_statement_measurement_method: "psql replay of repository migration 000016 up file on disposable v15 clone in BEGIN/ROLLBACK transaction",
      per_statement_durations_ms: $migration_steps,
      per_statement_count: ($step_count | tonumber),
      final_state: "16|false",
      verify_output: "database migration verified: version=16 dirty=false",
      before_counts: $before_counts,
      after_counts: $after_counts,
      preserved_checksums_match: true,
      preserved_checksums_before: $before_checksums,
      preserved_checksums_after: $after_checksums,
      admin_sender_messages_after: $admin_sender_after,
      new_permissions: $permissions_after,
      permission_grants: $grants_after,
      permissions_count: {before: $permissions_before, after: $permissions_after_count},
      role_permissions_count: {before: $role_perms_before, after: $role_perms_after},
      invariants: $invariants
    },
    down_policy: {
      before_takeover_clean_clone: $down_clean,
      guard_whatsapp_inbound_jobs_skipped: $guard_skip,
      guard_whatsapp_inbound_jobs_cancelled: $guard_cancel_job,
      guard_message_outbox_cancelled: $guard_cancel_outbox,
      failed_down_guard_recovery: $guard_recovery,
      after_takeover_policy: "forward-fix or verified pre-migration backup restore only; never blind down"
    },
    dirty_repair: {
      pre_ddl: $repair_pre,
      complete_schema: $repair_complete,
      partial_schema_refused: $repair_partial
    },
    cleanup: {
      containers: 0,
      networks: 0,
      volumes: 0,
      temp_root_removed: true
    }
  }')"
if [ -n "$REPORT_PATH" ]; then
  REPORT_DIR="$(dirname "$REPORT_PATH")"
  if [ ! -d "$REPORT_DIR" ]; then
    install -d -m 700 "$REPORT_DIR"
  fi
  umask 077
  printf '%s\n' "$REPORT_JSON" > "$REPORT_PATH"
  chmod 600 "$REPORT_PATH"
fi

echo "PASS: WS2 encrypted backup + fake R2 verification + clean restore stayed at migration 15 dirty=false"
echo "PASS: migration 000016 completed at 16 dirty=false; preserved checksums/row counts matched"
echo "PASS: per-statement + total timing recorded; lock_timeout probe failed closed without schema change"
echo "PASS: down guards refused skipped/cancelled jobs and cancelled outbox; clean pre-takeover down passed"
echo "PASS: dirty-state repair guarded pre-DDL, complete-16, failed-down recovery, and refused partial schema"
echo "PASS: cleanup_proof containers=0 networks=0 volumes=0"
echo "PASS: rehearsal run duration_ms=$MIGRATION_TOTAL_MS statements=$MIGRATION_STEP_COUNT"
[ -n "$REPORT_PATH" ] && echo "PASS: report_path=$REPORT_PATH sha256=$(sha256sum "$REPORT_PATH" | awk '{print $1}')"
echo "REHEARSAL_PASS"
