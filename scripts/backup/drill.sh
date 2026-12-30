#!/usr/bin/env bash
# Disposable local restore drill. Creates synthetic PostgreSQL/SQLite/file
# volumes under unique local project names, runs backup.sh/restore.sh against a
# loopback fake R2 endpoint, and verifies encryption, remote checksum
# verification, R2 retention pruning, failure hooking, local staging cleanup,
# clean-target restore from R2, row counts, file checksums, ownership, and
# SQLite integrity. Never touches production, live R2, or alulum-local-core.
set -euo pipefail
umask 077

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
BACKUP_SH="$ROOT/scripts/backup/backup.sh"
RESTORE_SH="$ROOT/scripts/backup/restore.sh"
R2_HELPER="$ROOT/scripts/backup/r2-s3.py"
FAKE_R2_SERVER="$ROOT/scripts/backup/fake-r2-server.py"
DRILL_POSTGRES_IMAGE="${DRILL_POSTGRES_IMAGE:-postgres:16-alpine}"
DRILL_TOOL_IMAGE="${DRILL_TOOL_IMAGE:-$DRILL_POSTGRES_IMAGE}"
DRILL_STORAGE_MODE="${DRILL_STORAGE_MODE:-r2}"
case "$DRILL_STORAGE_MODE" in r2|fs) ;; *) echo "DRILL FAIL: DRILL_STORAGE_MODE must be r2 or fs" >&2; exit 1 ;; esac
DRILL_SUFFIX="$$-$(date -u +%Y%m%d%H%M%S)"
SOURCE_PROJECT="alulum-backup-drill-src-$DRILL_SUFFIX"
TARGET_PROJECT="alulum-backup-drill-dst-$DRILL_SUFFIX"
DRILL_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/alulum-backup-drill.XXXXXX")"
chmod 700 "$DRILL_ROOT"
SRC_DIR="$DRILL_ROOT/source"
TGT_DIR="$DRILL_ROOT/target"
PAYLOAD="$DRILL_ROOT/payload"
BACKUP_STAGING="$DRILL_ROOT/backup-staging"
FAIL_ARCHIVE_DIR="$DRILL_ROOT/backup-staging-fail"
FAIL_TMP="$DRILL_ROOT/tmp-fail"
RESTORE_TMP="$DRILL_ROOT/tmp-restore"
WAHA_SESSION_SRC="$DRILL_ROOT/waha-sessions-src"
WAHA_SESSION_TARGET="$DRILL_ROOT/waha-sessions-restored"
WAHA_NONEMPTY_TARGET="$DRILL_ROOT/waha-sessions-nonempty"
FAKE_R2_ROOT="$DRILL_ROOT/fake-r2"
FAKE_R2_PORT_FILE="$DRILL_ROOT/fake-r2.port"
FAKE_R2_REQUEST_LOG="$DRILL_ROOT/fake-r2.requests.log"
KNOWLEDGE_R2_BUCKET="drill-knowledge"
BACKUP_R2_BUCKET="drill-backup"
BACKUP_R2_PREFIX="drill/backups"
FAILURE_HOOK="$DRILL_ROOT/failure-hook.sh"
FAILURE_LOG="$DRILL_ROOT/failure-hook.log"
BACKUP_OUT="$DRILL_ROOT/backup.out"
RESTORE_OUT="$DRILL_ROOT/restore.out"
DRILL_CLEANED=0
FAKE_R2_PID=""

fail() {
  echo "DRILL FAIL: $*" >&2
  exit 1
}

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || fail "required command not found: $1"
}

for cmd in docker jq openssl python3 sqlite3 sha256sum tar stat diff; do
  require_cmd "$cmd"
done
docker image inspect "$DRILL_POSTGRES_IMAGE" >/dev/null 2>&1 \
  || fail "local image not found: $DRILL_POSTGRES_IMAGE"
docker image inspect "$DRILL_TOOL_IMAGE" >/dev/null 2>&1 \
  || fail "local image not found: $DRILL_TOOL_IMAGE"

compose_for() {
  local dir="$1"
  shift
  local args=(-f "$dir/docker-compose.yml")
  if [ -f "$dir/docker-compose.r2.yml" ]; then
    args+=(-f "$dir/docker-compose.r2.yml")
  fi
  docker compose --project-directory "$dir" "${args[@]}" --env-file "$dir/.env" "$@"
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
  if [ -n "${FAKE_R2_PID:-}" ]; then
    kill "$FAKE_R2_PID" >/dev/null 2>&1 || true
    wait "$FAKE_R2_PID" >/dev/null 2>&1 || true
    FAKE_R2_PID=""
  fi
  cleanup_drill_resources >/dev/null 2>&1
  rm -rf -- "$DRILL_ROOT"
  DRILL_CLEANED=1
  exit "$status"
}
trap cleanup_resources EXIT

write_drill_compose() {
  local dir="$1" project="$2" mode="$3"
  install -d -m 700 "$dir"
  {
    cat <<'YAML'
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
  api:
    image: ${DRILL_POSTGRES_IMAGE}
    entrypoint: ["sleep", "infinity"]
    environment:
      KNOWLEDGE_STORAGE_DRIVER: ${KNOWLEDGE_STORAGE_DRIVER}
      KNOWLEDGE_R2_BUCKET: ${KNOWLEDGE_R2_BUCKET:-}
YAML
    if [ "$mode" = "fs" ]; then
      cat <<'YAML'
    volumes:
      - knowledgedata:/knowledge
YAML
    fi
    cat <<'YAML'
  knowledge-worker:
    image: ${DRILL_POSTGRES_IMAGE}
    entrypoint: ["sleep", "infinity"]
    environment:
      KNOWLEDGE_STORAGE_DRIVER: ${KNOWLEDGE_STORAGE_DRIVER}
      KNOWLEDGE_R2_BUCKET: ${KNOWLEDGE_R2_BUCKET:-}
YAML
    if [ "$mode" = "fs" ]; then
      cat <<'YAML'
    volumes:
      - knowledgedata:/knowledge
YAML
    fi
    cat <<'YAML'
  volume-holder:
    image: ${DRILL_POSTGRES_IMAGE}
    entrypoint: ["sleep", "infinity"]
    volumes:
      - redisdata:/redisdata
      - agentdata:/agentdata
YAML
    if [ "$mode" = "fs" ]; then
      printf '      - knowledgedata:/knowledge\n'
    fi
    cat <<'YAML'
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
YAML
    if [ "$mode" = "fs" ]; then
      cat <<'YAML'
  knowledgedata:
    name: ${DRILL_PROJECT}-knowledgedata
YAML
    fi
    cat <<'YAML'
  wahasessiondata:
    name: ${DRILL_PROJECT}-wahasessiondata
  caddy_data:
    name: ${DRILL_PROJECT}-caddy-data
  caddy_config:
    name: ${DRILL_PROJECT}-caddy-config
YAML
  } > "$dir/docker-compose.yml"
  if [ "$mode" = "r2" ]; then
    cat > "$dir/docker-compose.r2.yml" <<'YAML'
# Disposable R2-mode test overlay; the base test compose already omits the
# knowledgedata volume/mounts to match production R2 behavior.
services: {}
YAML
  fi
  {
    cat <<EOF
DRILL_PROJECT=$project
DRILL_POSTGRES_IMAGE=$DRILL_POSTGRES_IMAGE
POSTGRES_USER=drill
POSTGRES_PASSWORD=drill-only-not-production
POSTGRES_DB=drill
KNOWLEDGE_STORAGE_DRIVER=$mode
EOF
    if [ "$mode" = "r2" ]; then
      cat <<EOF
KNOWLEDGE_R2_ENDPOINT=$R2_ENDPOINT
KNOWLEDGE_R2_BUCKET=$KNOWLEDGE_R2_BUCKET
KNOWLEDGE_R2_PREFIX=drill/knowledge
KNOWLEDGE_R2_REGION=auto
KNOWLEDGE_R2_ACCESS_KEY_ID=drill-knowledge-access
KNOWLEDGE_R2_SECRET_ACCESS_KEY=drill-knowledge-secret
EOF
    fi
  } > "$dir/.env"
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

install -d -m 700 "$FAKE_R2_ROOT" "$BACKUP_STAGING" "$RESTORE_TMP" "$FAIL_TMP"
python3 "$FAKE_R2_SERVER" \
  --root "$FAKE_R2_ROOT" \
  --port-file "$FAKE_R2_PORT_FILE" \
  --request-log "$FAKE_R2_REQUEST_LOG" \
  --bucket "$KNOWLEDGE_R2_BUCKET" \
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

write_drill_compose "$SRC_DIR" "$SOURCE_PROJECT" "$DRILL_STORAGE_MODE"
write_drill_compose "$TGT_DIR" "$TARGET_PROJECT" "$DRILL_STORAGE_MODE"
if ! compose_for "$SRC_DIR" up -d --wait --wait-timeout 180 postgres >/dev/null 2>&1; then
  fail "failed to start disposable source postgres"
fi

# Synthetic payload files; every source file is owned by 65532:65532.
install -d -m 700 "$PAYLOAD/knowledge/docs/unit-1" "$PAYLOAD/agentdata" \
  "$PAYLOAD/wahasessiondata/default" "$PAYLOAD/caddy_data/certificates" \
  "$PAYLOAD/caddy_config"
install -d -m 750 "$WAHA_SESSION_SRC/default"
printf '{"id":"session-one","state":"paired-synthetic"}\n' > "$WAHA_SESSION_SRC/default/session.json"
printf 'DRILL_PLAINTEXT_SENTINEL waha host state\n' > "$WAHA_SESSION_SRC/default/state.json"
chmod 600 "$WAHA_SESSION_SRC/default/session.json" "$WAHA_SESSION_SRC/default/state.json"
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
if [ "$DRILL_STORAGE_MODE" = "fs" ]; then
  copy_payload_to_volume "$PAYLOAD/knowledge" "$SOURCE_KNOWLEDGE_VOLUME"
else
  if docker volume inspect "$SOURCE_KNOWLEDGE_VOLUME" >/dev/null 2>&1; then
    fail "R2 drill source unexpectedly has a knowledgedata volume"
  fi
fi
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

OLD_RUN_ID="20200101T000000Z"
printf 'expired synthetic old run\n' > "$DRILL_ROOT/old.enc"
R2_ENDPOINT="$R2_ENDPOINT" R2_BUCKET="$BACKUP_R2_BUCKET" R2_REGION=auto \
  R2_ACCESS_KEY_ID=drill-backup-access R2_SECRET_ACCESS_KEY=drill-backup-secret \
  python3 "$R2_HELPER" put "$BACKUP_R2_PREFIX/$OLD_RUN_ID/old.enc" "$DRILL_ROOT/old.enc"

cat > "$DRILL_ROOT/backup.env" <<EOF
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
BACKUP_TOOL_IMAGE=$DRILL_TOOL_IMAGE
BACKUP_DRILL_MODE=1
EOF
chmod 600 "$DRILL_ROOT/backup.env"

if ! BACKUP_CONFIG="$DRILL_ROOT/backup.env" bash "$BACKUP_SH" > "$BACKUP_OUT" 2>&1; then
  cat "$BACKUP_OUT" >&2
  fail "backup.sh failed"
fi
grep -Fq 'backup_verified=1 offsite_verified=1 r2_verified=1' "$BACKUP_OUT" \
  || fail "backup success marker missing"
grep -Fq 'local_staging_cleaned=1' "$BACKUP_OUT" \
  || fail "backup local staging cleanup marker missing"
[ ! -s "$FAILURE_LOG" ] || fail "failure hook invoked on successful backup"
RUN_ID="$(sed -n 's/^backup_run_id=//p' "$BACKUP_OUT" | tail -n 1)"
[[ "$RUN_ID" =~ ^[0-9]{8}T[0-9]{6}Z$ ]] || fail "backup run id missing"
R2_RUN_DIR="$FAKE_R2_ROOT/$BACKUP_R2_BUCKET/$BACKUP_R2_PREFIX/$RUN_ID"
[ -d "$R2_RUN_DIR" ] || fail "R2 backup run missing"
[ ! -e "$BACKUP_STAGING/$RUN_ID" ] || fail "sealed local backup run was not deleted"
[ ! -e "$BACKUP_STAGING/.${RUN_ID}.partial" ] || fail "partial local backup staging was not deleted"
if find "$BACKUP_STAGING" -mindepth 1 -maxdepth 1 -type d | grep -q .; then
  fail "local backup staging contains a leftover run directory"
fi
[ ! -e "$FAKE_R2_ROOT/$BACKUP_R2_BUCKET/$BACKUP_R2_PREFIX/$OLD_RUN_ID" ] \
  || fail "expired R2 backup run was not pruned"
if grep -R -a -F 'DRILL_PLAINTEXT_SENTINEL' "$FAKE_R2_ROOT/$BACKUP_R2_BUCKET" >/dev/null 2>&1; then
  fail "plaintext sentinel found in encrypted R2 backup artifacts"
fi
[ -f "$R2_RUN_DIR/manifest.json.enc" ] || fail "manifest missing from R2 backup run"
[ -f "$R2_RUN_DIR/manifest.json.enc.sha256" ] || fail "manifest checksum missing from R2 backup run"
[ ! -e "$R2_RUN_DIR/redisdata.tar.gz.enc" ] || fail "Redis was archived despite recreate-empty policy"
[ -f "$R2_RUN_DIR/waha_sessions.tar.gz.enc" ] || fail "WAHA session host archive missing from R2 backup run"
[ ! -e "$R2_RUN_DIR/wahasessiondata.tar.gz.enc" ] || fail "retired Compose wahasessiondata volume was archived"
[ "$(awk '{print $1}' "$R2_RUN_DIR/manifest.json.enc.sha256")" = \
  "$(sha256sum "$R2_RUN_DIR/manifest.json.enc" | awk '{print $1}')" ] \
  || fail "R2 manifest checksum file does not match uploaded manifest"
while IFS= read -r f; do
  case "$f" in
    *.enc|manifest.json.enc.sha256) ;;
    *) fail "unexpected non-encrypted file in R2 backup run: $f" ;;
  esac
done < <(find "$R2_RUN_DIR" -maxdepth 1 -type f -printf '%f\n')
openssl enc -d -aes-256-cbc -pbkdf2 -iter 200000 -pass "file:$DRILL_ROOT/backup.key" \
  -in "$R2_RUN_DIR/manifest.json.enc" > "$DRILL_ROOT/decrypted-manifest.json"
WAHA_SRC_OWNER="$(stat -c '%u:%g' "$WAHA_SESSION_SRC")"
WAHA_SRC_MODE="$(stat -c '%a' "$WAHA_SESSION_SRC")"
WAHA_SRC_BYTES="$(find "$WAHA_SESSION_SRC" -type f -exec stat -c '%s' {} + | awk '{s+=$1} END{print s+0}')"
jq -e --arg mode "$DRILL_STORAGE_MODE" --arg owner "$WAHA_SRC_OWNER" \
  --arg modebits "$WAHA_SRC_MODE" --argjson waha_bytes "$WAHA_SRC_BYTES" '
    .redis.included == false and
    .redis.policy == "recreate-empty-non-authoritative" and
    .knowledge_storage.driver == $mode and
    .knowledge_storage.knowledgedata_included == ($mode == "fs") and
    .r2_decision.accepted == "e5856" and
    .r2_decision.knowledge_storage_driver == $mode and
    .r2_decision.r2_adapter == true and
    .r2_decision.backup_transport == "r2-separate-bucket" and
    (.volumes | has("redisdata") | not) and
    ((.volumes | has("knowledgedata")) == ($mode == "fs")) and
    (.volumes | has("agentdata")) and
    (.volumes | has("wahasessiondata") | not) and
    (.volumes | has("caddy_data")) and
    (.volumes | has("caddy_config")) and
    .postgres.migration_version == 16 and
    .postgres.migration_dirty == false and
    .waha_sessions.included == true and
    .waha_sessions.file == "waha_sessions.tar.gz.enc" and
    .waha_sessions.owner == $owner and
    .waha_sessions.root_mode == $modebits and
    .waha_sessions.files == 2 and
    .waha_sessions.bytes == $waha_bytes and
    (.waha_sessions.tree_sha256 | test("^[0-9a-f]{64}$")) and
    (.artifacts | map(.file) | index("waha_sessions.tar.gz.enc") != null) and
    (.artifacts | map(.file) | index("wahasessiondata.tar.gz.enc") == null)
  ' "$DRILL_ROOT/decrypted-manifest.json" >/dev/null \
  || fail "manifest policy/volume metadata assertions failed"
while IFS=$'\t' read -r file sha size; do
  [ -n "$file" ] || continue
  [ -f "$R2_RUN_DIR/$file" ] || fail "manifest artifact missing from R2: $file"
  [ "$(stat -c '%s' "$R2_RUN_DIR/$file")" = "$size" ] \
    || fail "R2 artifact size differs from manifest: $file"
  [ "$(sha256sum "$R2_RUN_DIR/$file" | awk '{print $1}')" = "$sha" ] \
    || fail "R2 artifact checksum differs from manifest: $file"
done < <(jq -r '.artifacts[] | [.file, .sha256, .size] | @tsv' "$DRILL_ROOT/decrypted-manifest.json")

# WAHA session host configuration is mandatory and absolute; a missing or
# relative setting must fail preflight, invoke the failure hook, and emit no
# success marker.
grep -v '^BACKUP_WAHA_SESSION_DIR=' "$DRILL_ROOT/backup.env" > "$DRILL_ROOT/no-waha.env"
chmod 600 "$DRILL_ROOT/no-waha.env"
if BACKUP_CONFIG="$DRILL_ROOT/no-waha.env" bash "$BACKUP_SH" > "$DRILL_ROOT/no-waha.out" 2>&1; then
  fail "backup succeeded without BACKUP_WAHA_SESSION_DIR"
fi
grep -Fq 'BACKUP_WAHA_SESSION_DIR is required for backup' "$DRILL_ROOT/no-waha.out" \
  || fail "missing WAHA session directory did not fail preflight validation"
grep -Fq 'BACKUP_FAILED operation=backup' "$DRILL_ROOT/no-waha.out" \
  || fail "missing WAHA session directory failure did not emit BACKUP_FAILED"
sed 's|^BACKUP_WAHA_SESSION_DIR=.*|BACKUP_WAHA_SESSION_DIR=relative/waha|' \
  "$DRILL_ROOT/backup.env" > "$DRILL_ROOT/relative-waha.env"
chmod 600 "$DRILL_ROOT/relative-waha.env"
if BACKUP_CONFIG="$DRILL_ROOT/relative-waha.env" bash "$BACKUP_SH" > "$DRILL_ROOT/relative-waha.out" 2>&1; then
  fail "backup accepted a relative BACKUP_WAHA_SESSION_DIR"
fi
grep -Fq 'BACKUP_WAHA_SESSION_DIR must be an absolute non-root path' "$DRILL_ROOT/relative-waha.out" \
  || fail "relative WAHA session directory did not fail preflight validation"
if grep -Fq 'backup_verified=1' "$DRILL_ROOT/no-waha.out" "$DRILL_ROOT/relative-waha.out"; then
  fail "invalid WAHA session configuration emitted a success marker"
fi

# Partial backup R2 configuration (missing secret) must fail preflight before
# contacting the fake endpoint and invoke the WS5 failure hook.
sed "s|^BACKUP_R2_SECRET_ACCESS_KEY=.*|BACKUP_R2_SECRET_ACCESS_KEY=|; s|^BACKUP_STAGING_DIR=.*|BACKUP_STAGING_DIR=$FAIL_ARCHIVE_DIR|" \
  "$DRILL_ROOT/backup.env" > "$DRILL_ROOT/partial.env"
chmod 600 "$DRILL_ROOT/partial.env"
if BACKUP_CONFIG="$DRILL_ROOT/partial.env" bash "$BACKUP_SH" > "$DRILL_ROOT/partial.out" 2>&1; then
  fail "backup succeeded with missing BACKUP_R2_SECRET_ACCESS_KEY"
fi
grep -Fq 'BACKUP_R2_SECRET_ACCESS_KEY must be configured' "$DRILL_ROOT/partial.out" \
  || fail "missing backup R2 credential did not fail preflight validation"
if grep -Fq 'drill-backup-secret' "$DRILL_ROOT/partial.out"; then
  fail "partial backup config error leaked a credential value"
fi
grep -Fq 'BACKUP_FAILED operation=backup' "$DRILL_ROOT/partial.out" \
  || fail "partial backup config failure did not emit BACKUP_FAILED"
grep -Fq 'backup_failure_hook=delivered' "$DRILL_ROOT/partial.out" \
  || fail "partial backup config failure did not invoke failure hook"
grep -Eq '^backup\|[^|]+\|startup\|[1-9][0-9]*$' "$FAILURE_LOG" \
  || fail "partial backup failure hook contract was not invoked"
if grep -Fq 'backup_verified=1' "$DRILL_ROOT/partial.out"; then
  fail "partial backup config emitted a success marker"
fi

# Fail-closed R2 test: a missing backup bucket must exit non-zero, invoke the
# WS5 hook contract, clean staging, and never print a success marker.
sed "s|^BACKUP_STAGING_DIR=.*|BACKUP_STAGING_DIR=$FAIL_ARCHIVE_DIR|; s|^BACKUP_R2_BUCKET=.*|BACKUP_R2_BUCKET=drill-missing-bucket|" \
  "$DRILL_ROOT/backup.env" > "$DRILL_ROOT/fail.env"
chmod 600 "$DRILL_ROOT/fail.env"
if BACKUP_CONFIG="$DRILL_ROOT/fail.env" bash "$BACKUP_SH" > "$DRILL_ROOT/fail.out" 2>&1; then
  fail "backup succeeded with a missing R2 backup bucket"
fi
grep -Fq 'BACKUP_FAILED operation=backup' "$DRILL_ROOT/fail.out" \
  || fail "R2 failure did not emit BACKUP_FAILED"
grep -Fq 'backup_failure_hook=delivered' "$DRILL_ROOT/fail.out" \
  || fail "R2 failure did not invoke failure hook"
grep -Eq '^backup\|[^|]+\|r2_upload\|[1-9][0-9]*$' "$FAILURE_LOG" \
  || fail "failure hook contract was not invoked with operation/run/step/status"
if grep -Fq 'backup_verified=1' "$DRILL_ROOT/fail.out"; then
  fail "failed R2 backup emitted a success marker"
fi
if find "$FAIL_ARCHIVE_DIR" -mindepth 1 -maxdepth 1 -type d | grep -q .; then
  fail "failed backup left a local staging run directory behind"
fi

# R2 knowledge/backup bucket separation is enforced after rendered config and
# before any R2 request or mutation, with the WS5 hook for backup failures.
if [ "$DRILL_STORAGE_MODE" = "r2" ]; then
  : > "$FAKE_R2_REQUEST_LOG"
  sed "s|^BACKUP_STAGING_DIR=.*|BACKUP_STAGING_DIR=$DRILL_ROOT/backup-staging-same|; s|^BACKUP_R2_BUCKET=.*|BACKUP_R2_BUCKET=$KNOWLEDGE_R2_BUCKET|" \
    "$DRILL_ROOT/backup.env" > "$DRILL_ROOT/same-bucket.env"
  chmod 600 "$DRILL_ROOT/same-bucket.env"
  if BACKUP_CONFIG="$DRILL_ROOT/same-bucket.env" bash "$BACKUP_SH" \
    > "$DRILL_ROOT/same-bucket.out" 2>&1; then
    fail "backup succeeded with the same knowledge and backup bucket"
  fi
  grep -Fq 'BACKUP_R2_BUCKET must be separate' "$DRILL_ROOT/same-bucket.out" \
    || fail "same-bucket backup refusal message missing"
  if grep -Eq 'drill-knowledge|drill-backup' "$DRILL_ROOT/same-bucket.out"; then
    fail "same-bucket backup failure leaked a bucket name"
  fi
  grep -Fq 'BACKUP_FAILED operation=backup' "$DRILL_ROOT/same-bucket.out" \
    || fail "same-bucket backup failure did not emit BACKUP_FAILED"
  grep -Fq 'backup_failure_hook=delivered' "$DRILL_ROOT/same-bucket.out" \
    || fail "same-bucket backup failure did not invoke failure hook"
  grep -Eq '^backup\|[^|]+\|bucket_separation\|[1-9][0-9]*$' "$FAILURE_LOG" \
    || fail "same-bucket backup failure hook contract was not invoked"
  if grep -Fq 'backup_verified=1' "$DRILL_ROOT/same-bucket.out"; then
    fail "same-bucket backup failure emitted a success marker"
  fi
  [ ! -s "$FAKE_R2_REQUEST_LOG" ] \
    || fail "same-bucket backup contacted R2 before failing"
  if find "$DRILL_ROOT/backup-staging-same" -mindepth 1 -maxdepth 1 -type d | grep -q .; then
    fail "same-bucket backup left a local staging run directory behind"
  fi

  : > "$FAKE_R2_REQUEST_LOG"
  if CONFIRM_RESTORE_CLEAN_TARGET=1 BACKUP_CONFIG="$DRILL_ROOT/same-bucket.env" \
    TMPDIR="$RESTORE_TMP" bash "$RESTORE_SH" --from-r2 "$RUN_ID" \
      --compose-file "$TGT_DIR/docker-compose.yml" --env-file "$TGT_DIR/.env" \
      > "$DRILL_ROOT/same-bucket-restore.out" 2>&1; then
    fail "restore succeeded with the same knowledge and backup bucket"
  fi
  grep -Fq 'BACKUP_R2_BUCKET must be separate' "$DRILL_ROOT/same-bucket-restore.out" \
    || fail "same-bucket restore refusal message missing"
  if grep -Eq 'drill-knowledge|drill-backup' "$DRILL_ROOT/same-bucket-restore.out"; then
    fail "same-bucket restore failure leaked a bucket name"
  fi
  if grep -Fq 'restore_verified=1' "$DRILL_ROOT/same-bucket-restore.out"; then
    fail "same-bucket restore failure emitted a success marker"
  fi
  [ ! -s "$FAKE_R2_REQUEST_LOG" ] \
    || fail "same-bucket restore contacted R2 before failing"
  [ -z "$(find "$RESTORE_TMP" -mindepth 1 -print -quit)" ] \
    || fail "same-bucket restore left temporary files behind"
fi

# In-place restore must be refused before touching the source/same project.
if CONFIRM_RESTORE_CLEAN_TARGET=1 BACKUP_CONFIG="$DRILL_ROOT/backup.env" \
  TMPDIR="$RESTORE_TMP" bash "$RESTORE_SH" --from-r2 "$RUN_ID" \
    --compose-file "$SRC_DIR/docker-compose.yml" --env-file "$SRC_DIR/.env" \
    > "$DRILL_ROOT/in-place-refusal.out" 2>&1; then
  fail "restore allowed the source project as target"
fi
grep -Fq 'refusing in-place restore' "$DRILL_ROOT/in-place-refusal.out" \
  || fail "in-place restore refusal message missing"
[ -z "$(find "$RESTORE_TMP" -mindepth 1 -print -quit)" ] \
  || fail "refused R2 restore left downloaded temporary files behind"

if CONFIRM_RESTORE_CLEAN_TARGET=1 BACKUP_CONFIG="$DRILL_ROOT/backup.env" \
  TMPDIR="$RESTORE_TMP" bash "$RESTORE_SH" --from-r2 "$RUN_ID" \
  --compose-file "$TGT_DIR/docker-compose.yml" --env-file "$TGT_DIR/.env" \
  > "$DRILL_ROOT/missing-waha-target.out" 2>&1; then
  fail "restore succeeded without --waha-target-dir for a WAHA backup"
fi
grep -Fq 'WAHA restore target directory is required' "$DRILL_ROOT/missing-waha-target.out" \
  || fail "missing WAHA restore target refusal message missing"
[ -z "$(find "$RESTORE_TMP" -mindepth 1 -print -quit)" ] \
  || fail "refused missing-WAHA-target restore left temporary files behind"

if CONFIRM_RESTORE_CLEAN_TARGET=1 BACKUP_CONFIG="$DRILL_ROOT/backup.env" \
  TMPDIR="$RESTORE_TMP" bash "$RESTORE_SH" --from-r2 "$RUN_ID" \
  --compose-file "$TGT_DIR/docker-compose.yml" --env-file "$TGT_DIR/.env" \
  --waha-target-dir "$WAHA_SESSION_SRC" \
  > "$DRILL_ROOT/waha-source-refusal.out" 2>&1; then
  fail "restore accepted the WAHA source path as the restore target"
fi
grep -Fq 'refusing in-place WAHA restore target' "$DRILL_ROOT/waha-source-refusal.out" \
  || fail "WAHA source-path restore refusal message missing"
[ -z "$(find "$RESTORE_TMP" -mindepth 1 -print -quit)" ] \
  || fail "refused WAHA source-path restore left temporary files behind"

install -d -m 700 "$WAHA_NONEMPTY_TARGET"
printf 'sentinel-do-not-overwrite\n' > "$WAHA_NONEMPTY_TARGET/marker"
if CONFIRM_RESTORE_CLEAN_TARGET=1 BACKUP_CONFIG="$DRILL_ROOT/backup.env" \
  TMPDIR="$RESTORE_TMP" bash "$RESTORE_SH" --from-r2 "$RUN_ID" \
  --compose-file "$TGT_DIR/docker-compose.yml" --env-file "$TGT_DIR/.env" \
  --waha-target-dir "$WAHA_NONEMPTY_TARGET" \
  > "$DRILL_ROOT/waha-nonempty-refusal.out" 2>&1; then
  fail "restore accepted a non-empty WAHA restore target"
fi
grep -Fq 'refusing non-empty WAHA restore target' "$DRILL_ROOT/waha-nonempty-refusal.out" \
  || fail "non-empty WAHA restore target refusal message missing"
[ "$(cat "$WAHA_NONEMPTY_TARGET/marker")" = "sentinel-do-not-overwrite" ] \
  || fail "non-empty WAHA target was modified before refusal"
[ -z "$(find "$RESTORE_TMP" -mindepth 1 -print -quit)" ] \
  || fail "refused non-empty WAHA target restore left temporary files behind"

if ! CONFIRM_RESTORE_CLEAN_TARGET=1 BACKUP_CONFIG="$DRILL_ROOT/backup.env" \
  TMPDIR="$RESTORE_TMP" bash "$RESTORE_SH" --from-r2 "$RUN_ID" \
    --compose-file "$TGT_DIR/docker-compose.yml" --env-file "$TGT_DIR/.env" \
    --waha-target-dir "$WAHA_SESSION_TARGET" \
    > "$RESTORE_OUT" 2>&1; then
  cat "$RESTORE_OUT" >&2
  fail "restore.sh failed"
fi
grep -Fq 'restore_verified=1' "$RESTORE_OUT" || fail "restore success marker missing"
grep -Fq "restore_target_project=$TARGET_PROJECT" "$RESTORE_OUT" \
  || fail "restore reported wrong target project"
grep -Fq "restore_knowledge_storage_driver=$DRILL_STORAGE_MODE" "$RESTORE_OUT" \
  || fail "restore reported wrong knowledge storage driver"
grep -Fq 'restore_waha_sessions=verified' "$RESTORE_OUT" \
  || fail "restore reported WAHA sessions not verified"
[ -z "$(find "$RESTORE_TMP" -mindepth 1 -print -quit)" ] \
  || fail "R2 restore left downloaded temporary files behind"
[ "$(stat -c '%u:%g' "$WAHA_SESSION_TARGET")" = "$(stat -c '%u:%g' "$WAHA_SESSION_SRC")" ] \
  || fail "restored WAHA session root ownership differs from source"
[ "$(stat -c '%a' "$WAHA_SESSION_TARGET")" = "$(stat -c '%a' "$WAHA_SESSION_SRC")" ] \
  || fail "restored WAHA session root mode differs from source"
diff -ru "$WAHA_SESSION_SRC" "$WAHA_SESSION_TARGET" >/dev/null \
  || fail "restored WAHA session files differ from synthetic source"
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
RESTORE_PAIRS=(
  "agentdata:agentdata:$TARGET_PROJECT-agentdata"
  "caddy_data:caddy_data:$TARGET_PROJECT-caddy-data"
  "caddy_config:caddy_config:$TARGET_PROJECT-caddy-config"
)
if [ "$DRILL_STORAGE_MODE" = "fs" ]; then
  RESTORE_PAIRS=("knowledgedata:knowledge:$TARGET_PROJECT-knowledgedata" "${RESTORE_PAIRS[@]}")
else
  if docker volume inspect "$TARGET_PROJECT-knowledgedata" >/dev/null 2>&1; then
    fail "R2 restore target unexpectedly has a knowledgedata volume"
  fi
fi
if docker volume inspect "$TARGET_PROJECT-wahasessiondata" >/dev/null 2>&1; then
  docker run --rm --network none --user 0:0 -v "$TARGET_PROJECT-wahasessiondata:/target:ro" \
    --entrypoint sh "$DRILL_TOOL_IMAGE" -c 'test -z "$(ls -A /target)"' \
    || fail "retired wahasessiondata volume was restored from backup unexpectedly"
fi
for pair in "${RESTORE_PAIRS[@]}"; do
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

# Cleanup proof: stop fake R2, remove disposable stacks, verify no leaks.
if [ -n "${FAKE_R2_PID:-}" ]; then
  FAKE_PID="$FAKE_R2_PID"
  kill "$FAKE_PID" >/dev/null 2>&1 || true
  wait "$FAKE_PID" >/dev/null 2>&1 || true
  FAKE_R2_PID=""
  if kill -0 "$FAKE_PID" >/dev/null 2>&1; then
    fail "loopback fake R2 server did not stop"
  fi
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
[ ! -e "$DRILL_ROOT" ] || fail "drill root temp directory was not deleted"
DRILL_CLEANED=1
trap - EXIT

echo "PASS: backup.sh encrypted artifacts uploaded to separate fake R2 backup bucket and verified"
echo "PASS: R2 retention pruned expired run; local backup staging cleaned (no local archive)"
echo "PASS: missing R2 backup bucket failed closed and invoked WS5 failure hook"
if [ "$DRILL_STORAGE_MODE" = "r2" ]; then
  echo "PASS: same knowledge/backup bucket failed closed before any R2 request (backup hook delivered; restore also refused)"
fi
echo "PASS: restore.sh downloaded from R2, refused in-place restore, and restored a clean target"
echo "PASS: legacy WAHA host session dir backed up encrypted; restore refused source/non-empty targets and verified inventory/ownership"
echo "PASS: PostgreSQL migration/version/row counts and auth schema kept"
if [ "$DRILL_STORAGE_MODE" = "fs" ]; then
  echo "PASS: fs knowledge, ADK SQLite/WAL/SHM, WAHA, Caddy files/ownership kept"
else
  echo "PASS: r2 excluded knowledgedata volume; ADK SQLite/WAL/SHM, WAHA, Caddy files/ownership kept"
fi
echo "PASS: cleanup_proof containers=0 networks=0 volumes=0 files=0 fake_r2_stopped=1"
echo "PASS: drill run_id=$RUN_ID; storage_mode=$DRILL_STORAGE_MODE; Redis excluded/recreate-empty"
echo "DRILL_PASS"
