#!/usr/bin/env bash
# WS2 disposable local restore drill. Creates synthetic PostgreSQL/SQLite/file
# volumes under unique local project names, runs backup.sh and restore.sh, and
# verifies encryption, offsite checksums, retention pruning, failure hooking,
# clean-target restore, row counts, file checksums, ownership, and SQLite
# integrity. Never touches production or alulum-local-core.
set -euo pipefail
umask 077

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
BACKUP_SH="$ROOT/scripts/backup/backup.sh"
RESTORE_SH="$ROOT/scripts/backup/restore.sh"
DRILL_POSTGRES_IMAGE="${DRILL_POSTGRES_IMAGE:-postgres:16-alpine}"
DRILL_TOOL_IMAGE="${DRILL_TOOL_IMAGE:-$DRILL_POSTGRES_IMAGE}"
DRILL_SUFFIX="$$-$(date -u +%Y%m%d%H%M%S)"
SOURCE_PROJECT="alulum-backup-drill-src-$DRILL_SUFFIX"
TARGET_PROJECT="alulum-backup-drill-dst-$DRILL_SUFFIX"
DRILL_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/alulum-backup-drill.XXXXXX")"
chmod 700 "$DRILL_ROOT"
SRC_DIR="$DRILL_ROOT/source"
TGT_DIR="$DRILL_ROOT/target"
PAYLOAD="$DRILL_ROOT/payload"
BACKUP_LOCAL="$DRILL_ROOT/local-backups"
OFFSITE_ROOT="$DRILL_ROOT/offsite"
FAILURE_HOOK="$DRILL_ROOT/failure-hook.sh"
FAILURE_LOG="$DRILL_ROOT/failure-hook.log"
BACKUP_OUT="$DRILL_ROOT/backup.out"
RESTORE_OUT="$DRILL_ROOT/restore.out"
DRILL_CLEANED=0

fail() {
  echo "DRILL FAIL: $*" >&2
  exit 1
}

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || fail "required command not found: $1"
}

for cmd in docker jq openssl sqlite3 sha256sum tar stat diff; do
  require_cmd "$cmd"
done
docker image inspect "$DRILL_POSTGRES_IMAGE" >/dev/null 2>&1 \
  || fail "local image not found: $DRILL_POSTGRES_IMAGE"
docker image inspect "$DRILL_TOOL_IMAGE" >/dev/null 2>&1 \
  || fail "local image not found: $DRILL_TOOL_IMAGE"

compose_for() {
  local dir="$1"
  shift
  docker compose --project-directory "$dir" -f "$dir/docker-compose.yml" --env-file "$dir/.env" "$@"
}

remove_manual_volumes() {
  local project="$1" suffix volume
  for suffix in pgdata redisdata agentdata knowledgedata wahasessiondata caddy-data caddy-config; do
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
  if [ "$DRILL_CLEANED" = "1" ]; then
    exit "$status"
  fi
  cleanup_drill_resources >/dev/null 2>&1
  rm -rf -- "$DRILL_ROOT"
  DRILL_CLEANED=1
  exit "$status"
}
trap cleanup_resources EXIT

write_drill_compose() {
  local dir="$1" project="$2"
  install -d -m 700 "$dir"
  cat > "$dir/docker-compose.yml" <<'YAML'
name: ${DRILL_PROJECT}
services:
  postgres:
    image: ${DRILL_POSTGRES_IMAGE}
    environment:
      POSTGRES_USER: ${POSTGRES_USER}
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD}
      POSTGRES_DB: ${POSTGRES_DB}
    volumes:
      - pgdata:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U $$POSTGRES_USER -d $$POSTGRES_DB"]
      interval: 2s
      timeout: 3s
      retries: 30
      start_period: 3s
  volume-holder:
    image: ${DRILL_POSTGRES_IMAGE}
    entrypoint: ["sleep", "infinity"]
    volumes:
      - redisdata:/redisdata
      - agentdata:/agentdata
      - knowledgedata:/knowledge
      - wahasessiondata:/waha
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
  wahasessiondata:
    name: ${DRILL_PROJECT}-wahasessiondata
  caddy_data:
    name: ${DRILL_PROJECT}-caddy-data
  caddy_config:
    name: ${DRILL_PROJECT}-caddy-config
YAML
  cat > "$dir/.env" <<EOF
DRILL_PROJECT=$project
DRILL_POSTGRES_IMAGE=$DRILL_POSTGRES_IMAGE
POSTGRES_USER=drill
POSTGRES_PASSWORD=drill-only-not-production
POSTGRES_DB=drill
EOF
  chmod 600 "$dir/.env"
}

psql_for() {
  local dir="$1"
  shift
  compose_for "$dir" exec -T postgres sh -eu -c \
    'PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -q -A -t -F "|" "$@"' \
    sh "$@"
}

row_counts_for() {
  local dir="$1" raw
  raw="$(compose_for "$dir" exec -T postgres sh -eu -c \
    'PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -q -A -t -F "|"' <<'SQL'
SELECT format('SELECT %L AS schema_name, %L AS table_name, count(*)::bigint AS row_count FROM %I.%I', schemaname, relname, schemaname, relname)
FROM pg_stat_user_tables
WHERE schemaname IN ('public', 'auth')
ORDER BY schemaname, relname;
\gexec
SQL
  )"
  if [ -z "$raw" ]; then
    printf '{}\n'
  else
    printf '%s\n' "$raw" | jq -Rn '
      [inputs | split("|") as $p | select(($p | length) == 3) |
        {key: ($p[0] + "." + $p[1]), value: ($p[2] | tonumber)}] | from_entries
    '
  fi
}

copy_payload_to_volume() {
  local source_dir="$1" volume="$2"
  docker volume create "$volume" >/dev/null
  docker run --rm --network none --user 0:0 \
    -v "$source_dir:/payload:ro" -v "$volume:/data" \
    --entrypoint sh "$DRILL_TOOL_IMAGE" -c \
    'cp -a /payload/. /data/ && chown -R 65532:65532 /data && chmod 700 /data'
}

volume_owner_all() {
  local volume="$1"
  docker run --rm --network none --user 0:0 -v "$volume:/data:ro" \
    --entrypoint sh "$DRILL_TOOL_IMAGE" -c \
    'find /data -exec stat -c "%u:%g" {} + | sort -u'
}

extract_volume_to_dir() {
  local volume="$1" dest="$2"
  install -d -m 700 "$dest"
  docker run --rm --network none --user 0:0 -v "$volume:/source:ro" \
    --entrypoint sh "$DRILL_TOOL_IMAGE" -c 'exec tar -czf - -C /source .' \
    | tar -xzf - --no-same-owner -C "$dest"
}

write_drill_compose "$SRC_DIR" "$SOURCE_PROJECT"
write_drill_compose "$TGT_DIR" "$TARGET_PROJECT"
if ! compose_for "$SRC_DIR" up -d --wait --wait-timeout 180 postgres >/dev/null 2>&1; then
  fail "failed to start disposable source postgres"
fi

# Synthetic payload files; every source file is owned by 65532:65532.
install -d -m 700 "$PAYLOAD/knowledge/docs/unit-1" "$PAYLOAD/agentdata" \
  "$PAYLOAD/wahasessiondata/default" "$PAYLOAD/caddy_data/certificates" \
  "$PAYLOAD/caddy_config"
printf 'DRILL_PLAINTEXT_SENTINEL knowledge unit-1\n' > "$PAYLOAD/knowledge/docs/unit-1/a.md"
printf '# unit index\n' > "$PAYLOAD/knowledge/docs/unit-1/index.md"
sqlite3 "$PAYLOAD/agentdata/adk_sessions.db" <<'SQL'
CREATE TABLE sessions (id TEXT PRIMARY KEY, value TEXT NOT NULL);
INSERT INTO sessions VALUES ('s1', 'session-one'), ('s2', 'session-two');
SQL
printf 'DRILL_PLAINTEXT_SENTINEL wal synthetic\n' > "$PAYLOAD/agentdata/adk_sessions.db-wal"
printf 'DRILL_PLAINTEXT_SENTINEL shm synthetic\n' > "$PAYLOAD/agentdata/adk_sessions.db-shm"
printf '{"id":"session-one","state":"paired-synthetic"}\n' > "$PAYLOAD/wahasessiondata/default/session.json"
printf 'synthetic-caddy-data\n' > "$PAYLOAD/caddy_data/certificates/README"
printf 'synthetic-caddy-config\n' > "$PAYLOAD/caddy_config/caddy.json"

SOURCE_KNOWLEDGE_VOLUME="$SOURCE_PROJECT-knowledgedata"
SOURCE_AGENT_VOLUME="$SOURCE_PROJECT-agentdata"
SOURCE_WAHA_VOLUME="$SOURCE_PROJECT-wahasessiondata"
SOURCE_CADDY_DATA_VOLUME="$SOURCE_PROJECT-caddy-data"
SOURCE_CADDY_CONFIG_VOLUME="$SOURCE_PROJECT-caddy-config"
SOURCE_REDIS_VOLUME="$SOURCE_PROJECT-redisdata"
copy_payload_to_volume "$PAYLOAD/knowledge" "$SOURCE_KNOWLEDGE_VOLUME"
copy_payload_to_volume "$PAYLOAD/agentdata" "$SOURCE_AGENT_VOLUME"
copy_payload_to_volume "$PAYLOAD/wahasessiondata" "$SOURCE_WAHA_VOLUME"
copy_payload_to_volume "$PAYLOAD/caddy_data" "$SOURCE_CADDY_DATA_VOLUME"
copy_payload_to_volume "$PAYLOAD/caddy_config" "$SOURCE_CADDY_CONFIG_VOLUME"
docker volume create "$SOURCE_REDIS_VOLUME" >/dev/null
docker run --rm --network none --user 0:0 -v "$SOURCE_REDIS_VOLUME:/data" \
  --entrypoint sh "$DRILL_TOOL_IMAGE" -c \
  'printf "DRILL_PLAINTEXT_SENTINEL redis cache\n" > /data/appendonly.aof && chown 65532:65532 /data/appendonly.aof'

psql_for "$SRC_DIR" -v ON_ERROR_STOP=1 <<'SQL'
CREATE TABLE public.schema_migrations (version bigint PRIMARY KEY, dirty boolean NOT NULL);
INSERT INTO public.schema_migrations VALUES (16, false);
CREATE TABLE public.app_items (id bigserial PRIMARY KEY, label text NOT NULL);
INSERT INTO public.app_items (label) VALUES ('alpha'), ('beta'), ('DRILL_PLAINTEXT_SENTINEL');
CREATE SCHEMA auth;
CREATE TABLE auth."user" (id text PRIMARY KEY, email text NOT NULL, "twoFactorEnabled" boolean NOT NULL DEFAULT false, "trustedProvisioningOwner" text);
INSERT INTO auth."user" (id, email, "trustedProvisioningOwner") VALUES ('u1', 'one@example.test', 'owner'), ('u2', 'two@example.test', NULL);
CREATE TABLE auth.session (id text PRIMARY KEY, "userId" text NOT NULL REFERENCES auth."user"(id));
INSERT INTO auth.session VALUES ('s1', 'u1');
CREATE TABLE auth.account (id text PRIMARY KEY, "userId" text NOT NULL);
INSERT INTO auth.account VALUES ('a1', 'u1');
CREATE TABLE auth.jwks (id text PRIMARY KEY);
INSERT INTO auth.jwks VALUES ('j1');
CREATE TABLE auth."twoFactor" (id text PRIMARY KEY, "userId" text NOT NULL);
INSERT INTO auth."twoFactor" VALUES ('tf1', 'u1');
CREATE TABLE auth.verification (id text PRIMARY KEY);
INSERT INTO auth.verification VALUES ('v1');
CREATE OR REPLACE FUNCTION auth.protect_trusted_provisioning_owner() RETURNS trigger AS $$
BEGIN
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
CREATE TRIGGER auth_user_trusted_owner_immutable
BEFORE UPDATE ON auth."user"
FOR EACH ROW EXECUTE FUNCTION auth.protect_trusted_provisioning_owner();
SQL

SOURCE_COUNTS="$(row_counts_for "$SRC_DIR")"
jq -e '.["public.app_items"] == 3 and .["auth.user"] == 2 and .["auth.session"] == 1 and .["auth.account"] == 1 and .["auth.jwks"] == 1 and .["auth.twoFactor"] == 1 and .["auth.verification"] == 1' \
  >/dev/null <<<"$SOURCE_COUNTS" || fail "synthetic source row counts unexpected"

openssl rand -hex 32 > "$DRILL_ROOT/backup.key"
chmod 600 "$DRILL_ROOT/backup.key"
cat > "$FAILURE_HOOK" <<EOF
#!/usr/bin/env bash
printf '%s\n' "\$1|\$2|\$3|\$4" >> "$FAILURE_LOG"
exit 0
EOF
chmod 700 "$FAILURE_HOOK"
: > "$FAILURE_LOG"
chmod 600 "$FAILURE_LOG"

install -d -m 700 "$BACKUP_LOCAL" "$OFFSITE_ROOT" \
  "$BACKUP_LOCAL/20200101T000000Z" "$OFFSITE_ROOT/20200101T000000Z"
printf 'expired synthetic old run\n' > "$BACKUP_LOCAL/20200101T000000Z/old.enc"
printf 'expired synthetic old run\n' > "$OFFSITE_ROOT/20200101T000000Z/old.enc"

cat > "$DRILL_ROOT/backup.env" <<EOF
BACKUP_LOCAL_DIR=$BACKUP_LOCAL
BACKUP_ENCRYPTION_KEY_FILE=$DRILL_ROOT/backup.key
BACKUP_OFFSITE_TARGET=$OFFSITE_ROOT/
BACKUP_OFFSITE_RSH=
BACKUP_RETENTION_DAYS=30
BACKUP_FAILURE_HOOK=$FAILURE_HOOK
BACKUP_COMPOSE_FILE=$SRC_DIR/docker-compose.yml
BACKUP_ENV_FILE=$SRC_DIR/.env
BACKUP_TOOL_IMAGE=$DRILL_TOOL_IMAGE
BACKUP_DRILL_MODE=1
EOF
chmod 600 "$DRILL_ROOT/backup.env"

if ! BACKUP_CONFIG="$DRILL_ROOT/backup.env" bash "$BACKUP_SH" > "$BACKUP_OUT" 2>&1; then
  cat "$BACKUP_OUT" >&2
  fail "backup.sh failed"
fi
grep -Fq 'backup_verified=1 offsite_verified=1' "$BACKUP_OUT" || fail "backup success marker missing"
[ ! -s "$FAILURE_LOG" ] || fail "failure hook invoked on successful backup"
RUN_ID="$(sed -n 's/^backup_run_id=//p' "$BACKUP_OUT" | tail -n 1)"
[[ "$RUN_ID" =~ ^[0-9]{8}T[0-9]{6}Z$ ]] || fail "backup run id missing"
[ -d "$BACKUP_LOCAL/$RUN_ID" ] || fail "local backup run missing"
[ -d "$OFFSITE_ROOT/$RUN_ID" ] || fail "offsite backup run missing"
[ ! -e "$BACKUP_LOCAL/20200101T000000Z" ] || fail "expired local backup run was not pruned"
[ ! -e "$OFFSITE_ROOT/20200101T000000Z" ] || fail "expired offsite backup run was not pruned"
if grep -R -a -F 'DRILL_PLAINTEXT_SENTINEL' "$BACKUP_LOCAL" "$OFFSITE_ROOT" >/dev/null 2>&1; then
  fail "plaintext sentinel found in encrypted backup artifacts"
fi
for dir in "$BACKUP_LOCAL/$RUN_ID" "$OFFSITE_ROOT/$RUN_ID"; do
  [ -f "$dir/manifest.json.enc" ] || fail "manifest missing from $dir"
  [ -f "$dir/manifest.json.enc.sha256" ] || fail "manifest checksum missing from $dir"
  [ ! -e "$dir/redisdata.tar.gz.enc" ] || fail "Redis was archived despite recreate-empty policy"
  while IFS= read -r f; do
    case "$f" in
      *.enc|manifest.json.enc.sha256) ;;
      *) fail "unexpected non-encrypted file in backup run: $f" ;;
    esac
  done < <(find "$dir" -maxdepth 1 -type f -printf '%f\n')
done
( cd "$BACKUP_LOCAL/$RUN_ID" && sha256sum * | sort ) > "$DRILL_ROOT/local.sums"
( cd "$OFFSITE_ROOT/$RUN_ID" && sha256sum * | sort ) > "$DRILL_ROOT/offsite.sums"
diff -u "$DRILL_ROOT/local.sums" "$DRILL_ROOT/offsite.sums" >/dev/null \
  || fail "offsite checksums differ from local encrypted artifacts"
openssl enc -d -aes-256-cbc -pbkdf2 -iter 200000 -pass "file:$DRILL_ROOT/backup.key" \
  -in "$BACKUP_LOCAL/$RUN_ID/manifest.json.enc" \
  | jq -e '
      .redis.included == false and
      .redis.policy == "recreate-empty-non-authoritative" and
      .r2_decision.knowledge_storage_driver == "fs" and
      .r2_decision.r2_adapter == false and
      (.volumes | has("redisdata") | not) and
      (.volumes | has("knowledgedata")) and
      (.volumes | has("agentdata")) and
      (.volumes | has("wahasessiondata")) and
      (.volumes | has("caddy_data")) and
      (.volumes | has("caddy_config")) and
      .postgres.migration_version == 16 and
      .postgres.migration_dirty == false
    ' >/dev/null || fail "manifest policy/volume metadata assertions failed"

# Fail-closed offsite test: unreachable offsite target must exit non-zero and
# invoke the WS5 hook contract without printing a success marker.
sed "s|^BACKUP_LOCAL_DIR=.*|BACKUP_LOCAL_DIR=$DRILL_ROOT/fail-local|; s|^BACKUP_OFFSITE_TARGET=.*|BACKUP_OFFSITE_TARGET=$DRILL_ROOT/missing-parent/offsite/|" \
  "$DRILL_ROOT/backup.env" > "$DRILL_ROOT/fail.env"
chmod 600 "$DRILL_ROOT/fail.env"
if BACKUP_CONFIG="$DRILL_ROOT/fail.env" bash "$BACKUP_SH" > "$DRILL_ROOT/fail.out" 2>&1; then
  fail "backup succeeded with an unreachable offsite target"
fi
grep -Fq 'BACKUP_FAILED operation=backup' "$DRILL_ROOT/fail.out" \
  || fail "offsite failure did not emit BACKUP_FAILED"
grep -Fq 'backup_failure_hook=delivered' "$DRILL_ROOT/fail.out" \
  || fail "offsite failure did not invoke failure hook"
grep -Eq '^backup\|[^|]+\|offsite_sync\|[1-9][0-9]*$' "$FAILURE_LOG" \
  || fail "failure hook contract was not invoked with operation/run/step/status"
if grep -Fq 'backup_verified=1' "$DRILL_ROOT/fail.out"; then
  fail "failed offsite backup emitted a success marker"
fi

# Simulate downloading the verified run from offsite into a local restore dir.
RESTORE_SRC_PARENT="$DRILL_ROOT/restore-source"
install -d -m 700 "$RESTORE_SRC_PARENT"
cp -a "$OFFSITE_ROOT/$RUN_ID" "$RESTORE_SRC_PARENT/$RUN_ID"
chmod -R go-rwx "$RESTORE_SRC_PARENT/$RUN_ID"

# In-place restore must be refused before touching the source/same project.
if CONFIRM_RESTORE_CLEAN_TARGET=1 BACKUP_CONFIG="$DRILL_ROOT/backup.env" \
  bash "$RESTORE_SH" --backup-dir "$RESTORE_SRC_PARENT/$RUN_ID" \
    --compose-file "$SRC_DIR/docker-compose.yml" --env-file "$SRC_DIR/.env" \
    > "$DRILL_ROOT/in-place-refusal.out" 2>&1; then
  fail "restore allowed the source project as target"
fi
grep -Fq 'refusing in-place restore' "$DRILL_ROOT/in-place-refusal.out" \
  || fail "in-place restore refusal message missing"

if ! CONFIRM_RESTORE_CLEAN_TARGET=1 BACKUP_CONFIG="$DRILL_ROOT/backup.env" \
  bash "$RESTORE_SH" --backup-dir "$RESTORE_SRC_PARENT/$RUN_ID" \
    --compose-file "$TGT_DIR/docker-compose.yml" --env-file "$TGT_DIR/.env" \
    > "$RESTORE_OUT" 2>&1; then
  cat "$RESTORE_OUT" >&2
  fail "restore.sh failed"
fi
grep -Fq 'restore_verified=1' "$RESTORE_OUT" || fail "restore success marker missing"
grep -Fq "restore_target_project=$TARGET_PROJECT" "$RESTORE_OUT" \
  || fail "restore reported wrong target project"
TARGET_COUNTS="$(row_counts_for "$TGT_DIR")"
[ "$TARGET_COUNTS" = "$SOURCE_COUNTS" ] || fail "restored row counts differ from source"
jq -e '.["public.app_items"] == 3 and .["auth.user"] == 2 and .["auth.twoFactor"] == 1' \
  >/dev/null <<<"$TARGET_COUNTS" || fail "restored count spot checks failed"
[ "$(psql_for "$TGT_DIR" -c 'SELECT version, dirty FROM schema_migrations')" = "16|f" ] \
  || fail "restored schema_migrations version/dirty changed"
[ "$(psql_for "$TGT_DIR" -c "SELECT count(*) FROM information_schema.tables WHERE table_schema='auth' AND table_name IN ('account','jwks','session','twoFactor','user','verification')")" = "6" ] \
  || fail "restored auth required tables incomplete"
[ "$(psql_for "$TGT_DIR" -c "SELECT count(*) FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='auth' AND c.relname='user' AND t.tgname='auth_user_trusted_owner_immutable' AND NOT t.tgisinternal")" = "1" ] \
  || fail "restored auth immutable-owner trigger missing"

VERIFY_DIR="$DRILL_ROOT/restored-files"
install -d -m 700 "$VERIFY_DIR"
for pair in \
  "knowledgedata:knowledge:$TARGET_PROJECT-knowledgedata" \
  "agentdata:agentdata:$TARGET_PROJECT-agentdata" \
  "wahasessiondata:wahasessiondata:$TARGET_PROJECT-wahasessiondata" \
  "caddy_data:caddy_data:$TARGET_PROJECT-caddy-data" \
  "caddy_config:caddy_config:$TARGET_PROJECT-caddy-config"; do
  key="${pair%%:*}"
  rest="${pair#*:}"
  payload_name="${rest%%:*}"
  volume_name="${rest#*:}"
  [ "$(volume_owner_all "$volume_name")" = "65532:65532" ] \
    || fail "restored $key files are not all owned 65532:65532"
  extract_volume_to_dir "$volume_name" "$VERIFY_DIR/$key"
  diff -ru "$PAYLOAD/$payload_name" "$VERIFY_DIR/$key" >/dev/null \
    || fail "restored $key file contents differ from synthetic source"
done
if docker volume inspect "$TARGET_PROJECT-redisdata" >/dev/null 2>&1; then
  docker run --rm --network none --user 0:0 -v "$TARGET_PROJECT-redisdata:/target:ro" \
    --entrypoint sh "$DRILL_TOOL_IMAGE" -c 'test -z "$(ls -A /target)"' \
    || fail "target Redis volume is non-empty; expected recreate-empty"
fi
[ -f "$VERIFY_DIR/agentdata/adk_sessions.db-wal" ] && [ -f "$VERIFY_DIR/agentdata/adk_sessions.db-shm" ] \
  || fail "restored ADK WAL/SHM files missing"
install -d -m 700 "$DRILL_ROOT/sqlite-check"
cp "$VERIFY_DIR/agentdata/adk_sessions.db" "$DRILL_ROOT/sqlite-check/adk_sessions.db"
sqlite_bin="$(command -v sqlite3)"
[ "$("$sqlite_bin" "$DRILL_ROOT/sqlite-check/adk_sessions.db" 'PRAGMA integrity_check;')" = "ok" ] \
  || fail "restored ADK SQLite integrity_check failed"
[ "$("$sqlite_bin" "$DRILL_ROOT/sqlite-check/adk_sessions.db" "SELECT value FROM sessions WHERE id='s1';")" = "session-one" ] \
  || fail "restored ADK SQLite session spot check failed"

# Cleanup proof: remove disposable stacks and verify resources are gone.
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
DRILL_CLEANED=1
trap - EXIT

echo "PASS: backup.sh encrypted artifacts and verified offsite copy"
echo "PASS: retention pruned expired local and offsite runs"
echo "PASS: unreachable offsite failed closed and invoked WS5 failure hook"
echo "PASS: restore.sh refused in-place restore and restored a clean target"
echo "PASS: PostgreSQL migration/version/row counts and auth schema kept"
echo "PASS: knowledge, ADK SQLite/WAL/SHM, WAHA, Caddy files/ownership kept"
echo "PASS: cleanup_proof containers=0 networks=0 volumes=0"
echo "PASS: drill run_id=$RUN_ID; Redis excluded/recreate-empty; R2 adapter absent"
echo "DRILL_PASS"
