# Migration 000016 — Controlled Maintenance Window, Rehearsal, Dirty-State Repair, and Rollback Policy

**Status: local rehearsal/runbook only. Gate 6 remains CLOSED / NOT APPROVED.**
D3 and D9 context are accepted at `e5439`/`e5510`; this document does not authorize production work. It records the maintenance-window procedure, rollback policy, and disposable rehearsal method for migration `000016_human_takeover_admin_read`. No application or migration SQL is changed by this work.

## Policy summary

- **Controlled maintenance window (D3):** stop writers/proxy → take and verify a WS2 encrypted backup uploaded to the separate private R2 backup bucket/prefix (remote checksum verified; local staging cleaned) → run migration `000016` with the repository `migrate` binary/one-shot using the new release image → verify version `16` dirty `false` → start only the new release stack → run health/auth checks. Do not assume N/N-1 rolling compatibility at schema 15/16.
- **Pre-migration RPO:** `0` for committed application data when writers are stopped before the verified backup; scheduled WS2 backups have the documented `<= 24h` RPO.
- **Downtime/RTO target:** aim for `<= 15 minutes` after the verified backup for migration and new-stack startup; full clean-target restore RTO is the WS2 design target `<= 60 minutes` on a prepared host. These are design targets, not production guarantees; validate timing on an approved production-like restored copy before activation.
- **Post-takeover rollback (D3):** once human-takeover data exists (`conversations.handling_mode = 'human'` or `assigned_user_id` populated), rollback is **forward-fix or restore of the verified pre-migration backup into a clean target**. Never run blind `migrate -direction down` or drop columns on live data.
- **Before-takeover down:** `000016` down exists only for a clean pre-takeover disposable/approved target; it guards against `whatsapp_inbound_jobs` rows in `skipped`/`cancelled` and `message_outbox` rows in `cancelled`. Even before takeover, prefer restore from the verified backup; any down use needs explicit owner approval and clean-clone proof.
- **Redis:** per WS2, Redis is non-authoritative; keep it running or recreate empty. Do not treat Redis as migration state.
- **No online rewrite needed in rehearsal:** on the bounded synthetic volume below, migration `000016` completed in well under one second of server time with no concurrent writers or lock waits; no online/expand-contract rewrite or migration SQL change is indicated. Re-check on an owner-approved production-like restored backup; if a larger production dataset shows material blocking, stop and take an `lock_timeout`/online-change decision with Anvil/Atlas before activation.

## Rehearsal scope and evidence (disposable only)

`scripts/backup/rehearse-migration-16.sh` runs only disposable local projects named `alulum-ws3-rehearsal-src-*` and `alulum-ws3-rehearsal-dst-*`; it refuses owner `alulum-local-core` through the WS2 scripts and never contacts production. Synthetic state comes from `scripts/backup/migration-16-rehearsal-seed.sql`:

- 20,000 conversations, 100,000 messages (including 20,000 `sender_type='admin'` rows), 20,000 agent runs, 20,000 `whatsapp_inbound_jobs` across queued/leased/succeeded/failed/dead_lettered, 40,000 `message_outbox` rows across pending/processing/sent/failed/dead_lettered, 100,000 conversation events, and 100,000 security audit events.
- 200 app users, 100 auth users plus auth session/account/JWKS/2FA/verification rows and the auth immutable-owner trigger, 10,000 contacts, 8 education units, 4 departments, 3 agents, 400 role assignments, and existing roles/permissions.
- All data is synthetic (`example.invalid` emails, synthetic IDs/content); no production rows, secrets, owner stack, or R-01 dump are used.

The rehearsal proves:

1. **WS2 backup/restore:** encrypted backup of the v15 source → upload and checksum verification against the disposable loopback fake R2 backup endpoint (separate backup bucket/prefix) → clean-target restore via `restore.sh --from-r2` → target still version `15`, dirty `false`, with matching row counts and preserved-column checksums. It also includes synthetic named-volume archives and the synthetic legacy WAHA host session directory via `BACKUP_WAHA_SESSION_DIR`/`--waha-target-dir`; local backup staging is cleaned and no 30-day local archive remains.
2. **Lock/timeout probe:** with a disposable conflicting `AccessShareLock` on `conversations`, `SET LOCAL lock_timeout='500ms'` makes the first `ALTER TABLE conversations` fail with `canceling statement due to lock timeout`; the transaction rolls back and leaves schema version 15/dirty false with no probe column.
3. **Actual migration using repository binary:** built from `services/api/cmd/migrate` in this worktree; runs `-direction up` on the restored target with only `postgres` running; verifies `16|f` and `-direction verify` output `version=16 dirty=false`.
4. **Timing and locks:** wall duration plus PostgreSQL statement durations for every DDL/index/constraint/permission step (measured by replaying the exact repository migration up file through `psql` in a rolled-back transaction on a disposable v15 clone, because the migrate binary sends migration SQL as one query); records `lock_timeout` setting and zero observed lock waits with writers stopped.
5. **Data preservation:** all affected table row counts and preserved-column checksums match before/after; 20,000 admin-sender messages remain; new columns take documented defaults; `messages_admin_sender_user_check` remains `NOT VALID`; `admin_idempotency_records` is empty; new permissions/grants match 000016.
6. **Down guards/path:** clean pre-takeover clone down succeeds to `15|f` and preserves checksums/counts; clones with `whatsapp_inbound_jobs` `skipped` or `cancelled`, or `message_outbox` `cancelled`, are refused by the SQL down guards with the expected messages. A refused down attempt leaves `schema_migrations` at `(version=15, dirty=true)` while the complete 000016 schema remains; the guarded repair restores `16|f` only after proving all 56 markers/grants remain and preserves the synthetic skipped row.
7. **Dirty-state repair:** guarded SQL accepts pre-DDL dirty (`version=16, dirty=true`, zero 000016 markers → reset to `15, dirty=false`, then rerun up), accepts complete-schema dirty (all 000016 markers/grants present → clear dirty at 16), accepts the failed-down-guard state (`version=15, dirty=true`, all 000016 markers/grants present → restore `16|f`), and refuses partial schema without changing `schema_migrations`.
8. **Cleanup:** removes all disposable containers/networks/volumes and the temporary root; reports zero leaks.

Run the disposable rehearsal (requires Docker, Go, `jq`, `openssl`, `python3`, `tar`, `sha256sum`, `diff`, `flock`, and a local `pgvector/pgvector:pg16`; override `REHEARSAL_POSTGRES_IMAGE` if needed). It starts a loopback fake R2 server; no live R2 endpoint or credentials are used:

```bash
REHEARSAL_REPORT=/var/tmp/ws3-migration-16-rehearsal.json \
  bash scripts/backup/rehearse-migration-16.sh 2>&1 | tee /var/tmp/ws3-migration-16-rehearsal.log
sha256sum /var/tmp/ws3-migration-16-rehearsal.json /var/tmp/ws3-migration-16-rehearsal.log
```

The report records encoded timings, counts, checksums, lock probe, down-guard outcomes, dirty-repair outcomes, and cleanup proof. It is evidence for Gate 6 review, not Gate 6 approval.

## Maintenance-window sequence (owner-approved production execution only)

Do not run these commands without the separate Gate 6/owner maintenance approval. Never print runtime env values or secrets. Use the existing `scripts/deploy/production-common.sh` helper to render a root-only merged env from the base env plus the exact release manifest.

### 0. Preconditions

- Owner-approved maintenance window and alert channel; on-call identified; no concurrent deploy/rollback.
- New release manifest (`releases/<candidate-sha>.env`) has been reviewed and its `API_IMAGE` digest includes this repository's migration binary and migration `000016`.
- WS2 backup config (`/etc/alulum-backup/backup.env`), encryption key, separate private R2 backup bucket/prefix credentials, bounded local staging, failure hook, and recent fake-R2/restore drill are available; live R2 smoke waits for owner credentials and Gate 6. See `deployments/production/BACKUP-RESTORE.md`.
- No production snapshot/DB inspection is done by this runbook as a precondition; it operates only through the approved maintenance commands on the target host.

### 1. Render root-only merged envs and record current state

```bash
cd /owner/production/dir
source scripts/deploy/production-common.sh
export PRODUCTION_DEPLOY_DIR=/owner/production/dir
export PRODUCTION_ENV_FILE=/owner/production/dir/production.env
OLD_MANIFEST="$PRODUCTION_DEPLOY_DIR/releases/current.env"
NEW_MANIFEST="$PRODUCTION_DEPLOY_DIR/releases/<candidate-sha>.env"
WORK="$(mktemp -d "$PRODUCTION_DEPLOY_DIR/.migration-window.XXXXXX")"
chmod 700 "$WORK"
OLD_ENV="$WORK/old.env"
NEW_ENV="$WORK/new.env"
render_merged_env "$PRODUCTION_ENV_FILE" "$OLD_MANIFEST" "$OLD_ENV"
render_merged_env "$PRODUCTION_ENV_FILE" "$NEW_MANIFEST" "$NEW_ENV"
OLD_COMPOSE=(docker compose --project-directory "$PRODUCTION_DEPLOY_DIR" -f "$PRODUCTION_DEPLOY_DIR/docker-compose.yml" --env-file "$OLD_ENV")
NEW_COMPOSE=(docker compose --project-directory "$PRODUCTION_DEPLOY_DIR" -f "$PRODUCTION_DEPLOY_DIR/docker-compose.yml" --env-file "$NEW_ENV")
```

Record (never print env values): old/new `RELEASE_CANDIDATE_SHA`, rendered old/new `API_IMAGE`/`WEB_IMAGE`/`WEB_TOOLS_IMAGE`/`AGENT_RUNTIME_IMAGE` digests, and current schema version/dirty via the postgres container:

```bash
"${OLD_COMPOSE[@]}" exec -T postgres sh -eu -c \
  'PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -A -t -c "SELECT version, dirty FROM schema_migrations"'
```

Expected precondition: `15|f` (or the documented current version) and old stack healthy. If not, stop and escalate to Atlas/Anvil; do not migrate a dirty or unknown schema.

### 2. Stop writers and public ingress, leave PostgreSQL/Redis running

```bash
"${OLD_COMPOSE[@]}" stop proxy web api knowledge-worker knowledge-embedding-worker \
  whatsapp-worker agent-runtime waha
"${OLD_COMPOSE[@]}" ps --status running --services
```

Expected running services: `postgres` and `redis` only (one-shot migrate/auth-migrate already exited). Confirm no API/worker/web/WAHA session writers are running before backup. The root-only backup env must set `BACKUP_WAHA_SESSION_DIR=/opt/waha/sessions` so the backup includes and verifies `waha_sessions.tar.gz.enc`.

### 3. Take and verify the pre-migration WS2 backup (RPO=0 for stopped writers)

```bash
sudo BACKUP_CONFIG=/etc/alulum-backup/backup.env \
  bash /owner/production/dir/scripts/backup/backup.sh
```

Require exit 0 and output containing `backup_verified=1 offsite_verified=1 r2_verified=1` and `local_staging_cleaned=1`; record `backup_run_id`. If backup or R2 verification fails, the failure hook fires; **stop the migration window**, do not run migration 000016, and either retry the backup after fixing the cause or restart the old stack from the unchanged schema after owner approval. A local file alone is not success.

### 4. Run migration 000016 with the new release image

```bash
"${NEW_COMPOSE[@]}" run --rm --no-deps migrate -direction up
"${NEW_COMPOSE[@]}" run --rm --no-deps migrate -direction verify
"${NEW_COMPOSE[@]}" exec -T postgres sh -eu -c \
  'PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -A -t -c "SELECT version, dirty FROM schema_migrations"'
```

Require migration exit 0, verify output `version=16 dirty=false`, and direct query `16|f`. Record wall time. Check no dirty state and that the auth schema/trigger remains present:

```bash
"${NEW_COMPOSE[@]}" exec -T postgres sh -eu -c \
  'PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -A -t -c "SELECT count(*) FROM information_schema.tables WHERE table_schema='"'"'auth'"'"' AND table_name IN ('"'"'account'"'"','"'"'jwks'"'"','"'"'session'"'"','"'"'twoFactor'"'"','"'"'user'"'"','"'"'verification'"'"')"'"
```

Expected `6`. Do not start API/web/workers if migration/verify fails or state is dirty; follow failure handling below.

### 5. Start only the new release stack and verify health/auth

```bash
"${NEW_COMPOSE[@]}" up -d --wait --wait-timeout 600
"${NEW_COMPOSE[@]}" ps --status running --services
```

Confirm every running service's image ID matches the new release manifest digests. Then run approved health/auth checks (no secrets in logs or command history):

```bash
# Go API liveness/readiness inside the private network (expected status "ok"/"ready" per candidate contract)
"${NEW_COMPOSE[@]}" exec -T api wget -qO- http://127.0.0.1:8080/health/live
"${NEW_COMPOSE[@]}" exec -T api wget -qO- http://127.0.0.1:8080/health/ready

# ADK liveness/readiness
"${NEW_COMPOSE[@]}" exec -T agent-runtime python -c \
  "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:8081/health/live', timeout=3).read().decode())"
"${NEW_COMPOSE[@]}" exec -T agent-runtime python -c \
  "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:8081/health/ready', timeout=3).read().decode())"

# Public web liveness/readiness through Caddy (use candidate health contract)
curl -fsS "https://${PRODUCTION_HOSTNAME}/api/health/live"
curl -fsS "https://${PRODUCTION_HOSTNAME}/api/health/ready"
```

For auth readiness, confirm the `auth-migrate` one-shot completed and the auth tables/trigger exist (the SQL query above); after approved cutover, verify owner/staff sign-in through the normal protected browser/API flow using owner-supplied credentials, never printing passwords/session tokens. If any health/auth check fails, stop new writers and follow rollback below.

### 6. Close the window

- Record `backup_run_id`, old/new release candidate SHAs, migration/verify output, schema state `16|f`, health/auth check results, and timestamps in the release record.
- Remove `$WORK` (contains temporary root-only merged env files) and any temporary one-time env values.
- Keep the pre-migration verified backup until the owner closes the post-activation verification window; do not prune it early.

## Rollback and failure handling

1. **Backup failure before migration:** do not migrate. Keep writers stopped, fix backup, and retake a verified backup; or with owner approval restart the old stack on unchanged schema 15. Never substitute a local unverified artifact.
2. **Migration fails or verify/dirty state is bad:** do not start new API/web/workers. Capture `SELECT version, dirty FROM schema_migrations` and the migration output. Use the guarded dirty repair policy below on a clone/owner-approved target. If markers are partial or repair cannot prove one exact state, restore the verified pre-migration backup into a fresh clean target (`restore.sh --from-r2 <RUN_ID> --waha-target-dir <fresh-parent>/waha-sessions`, parent directory existing, target absent/empty and not the source path) and follow owner cutover/rollback; do not blindly `force` or drop columns on live data.
3. **Post-start failure with schema 16:** stop new writers/proxy; preserve logs/evidence. If human takeover data exists, rollback is **forward-fix or verified pre-migration backup restore** only. Do not run `000016` down after takeover data exists.
4. **Before-takeover down path (owner approval and clean disposable/approved target only):** first verify all of:
   - `whatsapp_inbound_jobs` has zero rows with `status IN ('skipped','cancelled')`;
   - `message_outbox` has zero rows with `status = 'cancelled'`;
   - no human-takeover data: `conversations` has zero rows with `handling_mode = 'human' OR assigned_user_id IS NOT NULL`.
   If all hold and the owner approves, `"${NEW_COMPOSE[@]}" run --rm --no-deps migrate -direction down -steps 1` may be used; verify `15|f` and preserved data/count checks. The down SQL itself refuses skipped/cancelled jobs and cancelled outbox rows. A refused down attempt leaves `schema_migrations` at `(version=15, dirty=true)` while the schema still contains the complete 000016 objects; do not retry or start old/new app against that dirty state. Use the guarded dirty repair below (only if all 56 000016 markers/grants remain, restoring `16|f`) or restore the verified pre-migration backup; partial down state requires backup restore/forward-fix.

## Guarded dirty-state repair (disposable or owner-approved maintenance only)

`scripts/backup/migration-16-dirty-repair.sql` is a guarded psql script. It requires `-v repair_confirm=1` and refuses unless `schema_migrations` has exactly one row with `dirty=true` and version `15` or `16`. It counts every 000016 column/constraint/index/table/permission/role-grant marker and only:

- **version=16, all zero markers** → resets `schema_migrations` to `(15, dirty=false)` and reports `repaired_dirty_state=pre_16_reset_to_15`; after fixing the failure cause, rerun migration 000016.
- **version=16, all 56 markers present** → clears dirty while keeping version 16 and reports `repaired_dirty_state=complete_16_cleared_dirty`.
- **version=15, all 56 markers present** (down guard refused before down DDL) → restores `(16, dirty=false)` and reports `repaired_dirty_state=failed_down_complete_16_restored`.
- **partial markers, or version=15 with missing markers** → raises `partial`/`incomplete 000016 markers` and rolls back without changing `schema_migrations`.

First inspect state read-only:

```bash
"${NEW_COMPOSE[@]}" exec -T postgres sh -eu -c \
  'PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -A -t -c "SELECT version, dirty FROM schema_migrations"'
```

For a disposable clone, or a verified owner-approved maintenance target with a fresh backup already taken, run through a root-only stdin pipeline (never on live data without owner approval):

```bash
sudo docker compose --project-directory /owner/production/dir \
  -f /owner/production/dir/docker-compose.yml --env-file /root/only/rendered.env \
  exec -T postgres sh -eu -c \
  'PGPASSWORD="$POSTGRES_PASSWORD" exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -v ON_ERROR_STOP=1 -v repair_confirm=1 -f -' \
  < /owner/production/dir/scripts/backup/migration-16-dirty-repair.sql
```

Use only `$NEW_ENV`/an owner-approved rendered env in place of `/root/only/rendered.env`. The script is transaction-wrapped; a partial state or missing confirm leaves data untouched. After repair, re-query `schema_migrations` and migration markers, run `migrate -direction verify` when at `16|f`, and obtain owner approval before restarting writers. Never use `migrate force` or manual partial `ALTER TABLE ... DROP` outside this guarded procedure/Anvil-approved forward fix.

## Owner inputs still required for production activation

- Explicit Gate 6/owner approval for the maintenance window and named on-call/approver; release candidate manifest/digest set containing migration 000016 and the new API/worker/web images.
- WS2 separate private R2 backup bucket/prefix and credentials (distinct from the knowledge bucket), encryption key custody/escrow, failure-hook route/WS5 alert channel, bounded local staging, and recent verified restorable backup (pre-migration backup must be taken in the approved window). Live R2 smoke is not verified until owner credentials and Gate 6 approval.
- Production-like timing/lock validation on an owner-approved restored production-scale backup before activation; the synthetic rehearsal is bounded and does not prove production timing or RTO.
- Decision on any larger-data `lock_timeout`/online-rewrite need if the production-like run shows material blocking; no such defect was observed on this synthetic scale.
- Owner approval and clean clone/restore target for any rollback or dirty repair; no blind down/force on live data.
