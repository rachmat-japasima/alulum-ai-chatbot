# WS2 Backup, Restore, Retention, and R2-vs-Filesystem Policy

**Status: local scripts/config/runbook and disposable drill only. Gate 6 remains CLOSED / NOT APPROVED.**
Installing this runbook, scheduling backup, or using production data is a separate owner-approved activation step.

## Accepted decisions

- **R2 vs filesystem (D2 accepted at `e5439`):** v1 knowledge storage remains filesystem-backed (`KNOWLEDGE_STORAGE_DRIVER=fs`, `/var/lib/alulum/knowledge`, mounted from `knowledgedata`); Gate 6 is FTS-only with **no R2 application adapter**. The recovery boundary is encrypted, off-VPS backup of the persistent state. Do not add an R2 adapter without a new owner decision.
- **Redis policy (inspected current code):** Redis is **non-authoritative and excluded from backup**. The API opens Redis only to `Ping` it for readiness/monitoring (`services/api/internal/platform/redis/redis.go`, `internal/app/app.go`, `internal/httpapi/router.go`, `internal/monitoring/service.go`); PostgreSQL is the queue/execution/source of truth. Restore recreates an empty Redis volume and requires `redis-cli ping`/API `/health/ready` after startup. If a future change writes durable state to Redis, this policy must be revisited before activation.
- **Postgres backup boundary:** `pgdata` is not archived as raw files. The backup takes a consistent logical `pg_dump --format=custom` of the application database, which includes the `auth` schema, `schema_migrations`, and Better Auth tables. Restore applies it to a clean target with `pg_restore --no-owner --no-privileges --exit-on-error --single-transaction` and compares migration version, dirty state, row counts, auth tables, and the auth immutable-owner trigger against the encrypted manifest.

## State inventory

| State | Backup artifact | Restore behavior |
|---|---|---|
| PostgreSQL app DB + `auth` schema + migration metadata | `postgres.dump.enc` (consistent logical dump) | Clean target DB only; `pg_restore`; verify version/dirty/row counts/auth schema |
| Knowledge files (`knowledgedata`) | `knowledgedata.tar.gz.enc` | Fresh volume; preserve ownership; require all files `65532:65532` |
| ADK SQLite/WAL/SHM (`agentdata`) | `agentdata.tar.gz.enc` | Fresh volume; preserve original numeric ownership; includes `adk_sessions.db*`, `adk_runs.db*` |
| WAHA sessions (`wahasessiondata`) | `wahasessiondata.tar.gz.enc` | Fresh volume; preserve original numeric ownership |
| Caddy TLS state (`caddy_data`, `caddy_config`) | encrypted tar.gz archives when present | Fresh volumes; preserve original numeric ownership; TLS material stays encrypted |
| Redis (`redisdata`) | **not archived** | Recreate empty; non-authoritative ping-only dependency |
| `pgdata` raw volume | not archived | Restored through the logical DB dump above |

 Artifacts are encrypted at rest with `openssl enc -aes-256-cbc -pbkdf2 -iter 200000 -salt` using a root-only key file; no plaintext backup data is written into the run directory. File names contain only run timestamp/fixed artifact names. `manifest.json.enc` is encrypted and accompanied by `manifest.json.enc.sha256` (hash only). Offsite copy is verified by copying the run back from the remote target and comparing every ciphertext SHA-256 before reporting success; failures invoke the WS5 hook and exit non-zero. A local file alone is never reported as offsite success.

**SQLite consistency note:** `agentdata` is archived as a volume tar containing `adk_sessions.db`, `adk_runs.db`, and their `-wal`/`-shm` files together. For a strictly quiescent ADK snapshot (pre-migration/maintenance), stop `agent-runtime` and other writers while leaving PostgreSQL running, then run the backup; nightly live backups are crash-consistent w.r.t. SQLite WAL recovery. Restore does not silently repair a failed ADK check: run `PRAGMA integrity_check` on restored SQLite copies before owner-approved cutover.

## Owner inputs still required

These are intentionally placeholders in `backup.env.example`; do not invent production values:

1. **Offsite destination/credentials:** SSH user/host, dedicated absolute remote directory, root-only SSH key and pinned `known_hosts`; or an owner-approved offsite host/mount reachable by rsync/SSH. Ensure capacity for 30 days of encrypted runs and offsite retention.
2. **Encryption key custody:** root-only `BACKUP_ENCRYPTION_KEY_FILE` (0600/0400), generated on the host, plus an offline escrow copy and rotation/retrieval procedure owned by the owner. Without the key, backup artifacts are unrecoverable.
3. **Failure alert hook (WS5):** executable absolute `BACKUP_FAILURE_HOOK` path. Scripts call `<hook> <operation> <run_id> <step> <exit_code>` on any failure; no secrets/data are passed. WS5 owns routing to the actual owner alert channel and monitoring integration. A missing/non-executable hook fails preflight. Hook exit non-zero is reported but backup remains failed/non-zero.
4. **Schedule and monitoring:** owner installs a root systemd timer (or approved scheduler) for the nightly backup and alerts on non-zero exit/failed hook. Example unit below; exact UTC time/retention notification is owner-selected.
5. **Clean restore target:** a fresh restore project name (`PRODUCTION_PROJECT` must differ from source), root-only target env copy, and known-good release manifest path; owner approval for any production cutover.
6. **Restore-drill cadence:** owner schedules periodic restore drills against disposable targets with synthetic or approved non-production data; never restore over the active production project.

## Install backup files and config (owner approval only)

Run from the repository/worktree root on the production host or operator workstation. Scripts use the existing `scripts/deploy/production-common.sh` helper and require `docker`, `jq`, `openssl`, `rsync`, `sha256sum`, `flock`, `tar`, `stat`, `date`, `find`.

```bash
sudo install -d -m 700 /etc/alulum-backup /var/backups/alulum-production
sudo install -d -m 700 /owner/production/dir/scripts/backup /owner/production/dir/scripts/deploy
sudo install -m 700 scripts/backup/lib.sh scripts/backup/backup.sh scripts/backup/restore.sh scripts/backup/drill.sh \
  /owner/production/dir/scripts/backup/
sudo install -m 600 deployments/production/backup.env.example /etc/alulum-backup/backup.env
sudoedit /etc/alulum-backup/backup.env
```

Replace every `__OWNER_*__` placeholder. The production deploy directory must already contain `docker-compose.yml`, `releases/current.env`, and `scripts/deploy/production-common.sh` from the approved release/deploy process. The current WS1 release workflow uploads `scripts/deploy`; copying `scripts/backup` above (or an approved follow-up workflow upload) is required before scheduled use.

Create the encryption key and hook without printing key material:

```bash
sudo sh -c 'umask 077; openssl rand -hex 32 > /etc/alulum-backup/encryption.key; chmod 600 /etc/alulum-backup/encryption.key'
```

Create `/etc/alulum-backup/failure-hook` (mode 0700, root-owned) as a small wrapper to the WS5 notifier; the contract is:

```sh
#!/usr/bin/env bash
# Args: operation run_id step exit_code. No secrets/backup data are passed.
set -euo pipefail
# Replace with the WS5-owned notifier command; do not embed channel secrets here.
exec /owner/path/to/ws5-notifier backup_failed "$@"
```

Verify the hook with a disposable test run before relying on it. Do not use `bash -x` on scripts handling key/config paths in production logs; scripts never print secret values.

## Nightly backup

```bash
sudo BACKUP_CONFIG=/etc/alulum-backup/backup.env \
  bash /owner/production/dir/scripts/backup/backup.sh
```

Success prints only safe metadata: `backup_run_id`, artifact/volume counts, migration version, `backup_verified=1 offsite_verified=1`. A non-zero exit means no verified offsite backup; the failure hook is invoked and the run is not reported as successful. Never treat a local `.enc` file as an offsite success.

Optional root systemd timer (owner selects time; example daily 02:30 UTC):

```ini
# /etc/systemd/system/alulum-backup.service
[Unit]
Description=Alulum production encrypted backup
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
User=root
Group=root
UMask=0077
Environment=BACKUP_CONFIG=/etc/alulum-backup/backup.env
WorkingDirectory=/owner/production/dir
ExecStart=/usr/bin/env bash /owner/production/dir/scripts/backup/backup.sh
```

```ini
# /etc/systemd/system/alulum-backup.timer
[Unit]
Description=Daily Alulum production backup

[Timer]
OnCalendar=*-*-* 02:30:00 UTC
Persistent=true
RandomizedDelaySec=5m
Unit=alulum-backup.service

[Install]
WantedBy=timers.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now alulum-backup.timer
sudo systemctl list-timers alulum-backup.timer
```

Monitoring/WS5 should alert on failed service runs and failure-hook delivery failures. Do not point alerting at a new channel without owner input; the hook is the integration boundary.

## Clean-target restore runbook

**Never restore over the active source project or live production volumes.** `restore.sh` refuses the source project name, refuses `alulum-local-core`, requires `CONFIRM_RESTORE_CLEAN_TARGET=1`, and requires fresh/empty target `pgdata`, file volumes, and Redis volume.

1. **Select a verified run and fetch it from offsite** into a root-only staging directory (example placeholders; extract the literal config values without shell-sourcing the config):

```bash
BACKUP_OFFSITE_TARGET="$(sudo sed -n 's/^BACKUP_OFFSITE_TARGET=//p' /etc/alulum-backup/backup.env | tail -n 1)"
BACKUP_OFFSITE_RSH="$(sudo sed -n 's/^BACKUP_OFFSITE_RSH=//p' /etc/alulum-backup/backup.env | tail -n 1)"
RUN_ID=<VERIFIED_RUN_ID>   # e.g. from rsync --list-only "$BACKUP_OFFSITE_TARGET"
sudo install -d -m 700 /var/tmp/alulum-restore
sudo install -d -m 700 "/var/tmp/alulum-restore/$RUN_ID"
sudo rsync -a -e "$BACKUP_OFFSITE_RSH" \
  "${BACKUP_OFFSITE_TARGET%/}/$RUN_ID/" "/var/tmp/alulum-restore/$RUN_ID/"
( cd "/var/tmp/alulum-restore/$RUN_ID" && sudo sha256sum -c manifest.json.enc.sha256 )
```

2. **Prepare a fresh clean target project** without touching production. Copy the root-only base env and change only `PRODUCTION_PROJECT` to a new disposable/restore project name (for example `production-restore-<UTC-timestamp>`); keep the same secrets/images. The known-good release manifest supplies the immutable app image digests:

```bash
sudo install -d -m 700 /owner/restore
sudo install -m 600 /owner/production/dir/production.env /owner/restore/target.env
sudoedit /owner/restore/target.env   # set PRODUCTION_PROJECT=production-restore-<timestamp>
```

Ensure the archive tool image and target postgres image are available locally (use the approved registry login; never put credentials in git or command output):

```bash
API_IMAGE="$(sed -n 's/^API_IMAGE=//p' /owner/production/dir/releases/current.env | tail -n 1)"
sudo docker pull "$API_IMAGE"
```

`restore.sh` starts only target `postgres`, restores the logical DB, extracts file volumes into fresh volumes, verifies migration/version/row counts/auth trigger/ownership, and leaves the target project for operator verification. It never starts the production proxy/ports in the restore target.

```bash
sudo CONFIRM_RESTORE_CLEAN_TARGET=1 BACKUP_CONFIG=/etc/alulum-backup/backup.env \
  bash /owner/production/dir/scripts/backup/restore.sh \
  --backup-dir "/var/tmp/alulum-restore/$RUN_ID" \
  --compose-file /owner/production/dir/docker-compose.yml \
  --base-env-file /owner/restore/target.env \
  --release-manifest /owner/production/dir/releases/current.env
```

Required output: `restore_verified=1`, `restore_target_project=<fresh target>`, `restore_backup_run_id=<RUN_ID>`, `restore_redis_policy=recreate-empty-non-authoritative`.

3. **Independent spot checks before any owner-approved cutover:**
   - Confirm target `schema_migrations` shows the manifest version with `dirty=false`, and manifest row counts match target (the script already does this).
   - Confirm auth required tables (`account`, `jwks`, `session`, `twoFactor`, `user`, `verification`) and `auth_user_trusted_owner_immutable` trigger exist.
   - Confirm `knowledgedata` restored files are `65532:65532`; all other restored volumes retain their recorded top-level ownership; inspect SQLite with `PRAGMA integrity_check` on a copy of `adk_sessions.db` and spot-check known session/run rows; confirm WAHA session files and Caddy TLS files exist.
   - Confirm Redis is fresh/empty and will be recreated empty on startup; verify `redis-cli ping` and API `/health/ready` after owner-approved start.
   - Do not copy the restored target volumes over live production without owner approval and a planned maintenance window; keep source and restore target separate until cutover/rollback plan is signed.

 4. **Cleanup/failure handling:**
    - If restore fails at any check, leave the target disposable project isolated; do not start app/proxy against it and do not touch source production. Inspect the safe failure line/hook invocation, discard the target project volumes, re-fetch a retained verified run, and retry.
    - Disposable target cleanup (after recording evidence; replace `<fresh-target-project>`):

```bash
sudo docker ps -aq --filter 'label=com.docker.compose.project=<fresh-target-project>' | xargs -r sudo docker rm -f
sudo docker volume rm <fresh-target-project>-pgdata <fresh-target-project>-knowledgedata \
  <fresh-target-project>-agentdata <fresh-target-project>-wahasessiondata \
  <fresh-target-project>-caddy-data <fresh-target-project>-caddy-config \
  <fresh-target-project>-redisdata
```
    - `restore.sh` refuses non-empty target volumes, a reused source project name, a missing manifest checksum, or artifact checksum/size mismatches. It may leave a target `postgres` container running for inspection; remove only the disposable target project’s containers/volumes after recording the failed attempt.
    - If the selected run is corrupt, choose another retained verified run within the 30-day window; never bypass checksum validation.
    - After successful owner-approved cutover, retain the old source until the post-cutover verification window closes, and use a new clean target for any later restore drill.
    - After verification, remove the staging copy from `/var/tmp/alulum-restore/$RUN_ID` according to owner data-handling policy; it remains encrypted at rest.

## RPO / RTO targets and retention

- **Scheduled backup RPO:** up to **24 hours** (nightly schedule; exact schedule owner input). Each run takes a consistent PostgreSQL snapshot and archives file volumes in the same run.
- **Pre-migration/maintenance RPO:** **0 for stopped writers** when the stack's writing services are stopped while keeping PostgreSQL running, then backup is taken and verified before migration. `backup.sh` itself does not stop services; the owner/on-call must stop writers for this stronger RPO and restart only after backup success.
- **Design RTO target:** **<= 60 minutes** on a prepared host with approved images/credentials, network to offsite storage, and backup/config staged; actual time depends on backup size and offsite transfer speed. This is a design target, not a production-measured guarantee until a production-like drill is approved.
- **Retention:** encrypted backup run directories older than **30 days** are pruned locally and offsite only after a new run is encrypted, synced, and verified; `BACKUP_RETENTION_DAYS` is required to be at least 30. Retention is not applied on failed backup runs.

## Disposable local restore drill

Run only on disposable local containers/volumes/directories; never against owner `alulum-local-core`, production, or real data. Requires Docker plus local `postgres:16-alpine`, `jq`, `sqlite3`, `openssl`, `rsync`, `tar`, `sha256sum`, and `diff` (override image with `DRILL_POSTGRES_IMAGE` if needed).

```bash
bash scripts/backup/drill.sh
```

The drill creates unique `alulum-backup-drill-src-*`/`-dst-*` projects, synthetic PostgreSQL app+auth state, knowledge files, ADK SQLite/WAL/SHM, WAHA session files, Caddy files, and a synthetic Redis marker. It exercises backup encryption, offsite-copy verification (local simulated offsite only in drill), 30-day retention pruning (including expired runs), fail-closed unreachable offsite + failure hook, in-place restore refusal, clean-target restore, row-count/migration/auth checks, file checksum and `65532:65532` ownership checks, SQLite integrity/session check, Redis recreate-empty check, and cleanup of all disposable containers/networks/volumes.

For audit evidence, run and capture output outside the repo:

```bash
bash scripts/backup/drill.sh 2>&1 | tee /var/tmp/ws2-restore-drill-evidence.txt
sha256sum /var/tmp/ws2-restore-drill-evidence.txt
```

The drill prints `DRILL_PASS` only after cleanup proof reports zero leaked containers/networks/volumes. A successful drill proves script and ownership/checksum behavior on synthetic state; it does not approve production activation or validate owner credential/offsite availability.

## Remaining Gate 6 dependencies

This runbook/scripts do **not** close Gate 6. Before production data is relied upon, the owner must provide the inputs above, install/schedule the hook and timer, execute a production-like restore drill on an approved disposable target, and open the separate owner approval/activation record. WS3 migration maintenance, WS5 alerting/monitoring channel, WS1 deployment activation, and WS6 dead-letter recovery remain separate gates.
