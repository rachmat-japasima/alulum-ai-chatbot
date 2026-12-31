# Production Backup, Restore, Retention, and R2 Policy

**Status: NOT APPLIED. Gate 6 remains closed and NOT APPROVED.** Installing
backup credentials, scheduling the job, running a live R2 smoke, or using
production data is a separate owner-approved activation step. This runbook is
reviewable code and an owner-input contract; it does not authorize live R2,
provider, WAHA, email, DNS, or production changes.

## Selected storage and backup decisions

- **Knowledge storage selected profile (owner event `e5856`, supersedes D2/no-R2
  adapter wording):** `KNOWLEDGE_STORAGE_DRIVER=r2` is the selected production
  profile. The private R2 knowledge bucket/prefix stores knowledge objects; the
  `api` and `knowledge-worker` services are the only consumers of
  `KNOWLEDGE_R2_*` configuration. `docker-compose.r2.yml` resets their volumes
  and the rendered config must contain no `knowledgedata` local volume or
  `/var/lib/alulum/knowledge` mount. `KNOWLEDGE_STORAGE_DRIVER=fs` remains the
  base/fallback shape when the overlay is not selected and `knowledgedata` is
  archived in backups; restore refuses a target whose driver differs from the
  backup manifest.
- **Separate private backup bucket/prefix (no R2 object versioning):** backups
  are encrypted and uploaded to a **separate private R2 backup bucket/prefix**,
  never the knowledge bucket. Backup/restore preflight enforces that
  `BACKUP_R2_BUCKET` differs from `KNOWLEDGE_R2_BUCKET` whenever
  `KNOWLEDGE_STORAGE_DRIVER=r2`, before any R2 request or mutation. Bucket
  names must not be IPv4 literals (aligned with the API adapter validator).
  Because R2 has no object versioning, each run
  uses immutable unique `<prefix>/<RUN_ID>/...` keys with conditional
  `If-None-Match: *` PUTs and a separate encrypted manifest plus
  `manifest.json.enc.sha256`; objects are never overwritten. The manifest
  records the knowledge driver and whether `knowledgedata` was included.
- **Credentials are static, bucket-scoped, and separate (owner e5889):** the
  runtime knowledge token is a static R2 API token with permission
  `Object Read & Write` scoped only to the private knowledge bucket. This
  permission includes Read/Write/List/DeleteObject; it has no account-wide
  access and no access to the backup bucket. The root-only credential is
  injected only into `api`, `knowledge-worker`, and `knowledge-ocr-worker`
  (the OCR worker only when its opt-in `ocr` profile runs); runtime code does not call Delete,
  and explicit admin/cleanup tooling is separate. Compensating
  controls: dedicated private bucket with no public access, immutable keys with
  conditional PUT, a separate private backup bucket and bucket-scoped token,
  usage/errors/quota monitoring, and token rotation. The backup token is also a
  static `Object Read & Write` token scoped only to the backup bucket/prefix
  (includes List/Read/Write/Delete needed for retention and verification) and
  has no access to the knowledge bucket. No R2 object versioning is needed.
  Temporary action-scoped credentials with narrower permissions are not
  implemented and remain a future option only. Endpoints must be `https://`
  with no path, query, or fragment; loopback `http://` is accepted only for
  local drill/test mode. Static tokens are bucket-scoped in R2; backup/restore
  scripts additionally restrict operations to the configured backup prefix.
- **R2 owner budget constraint:** 10 GB-month total storage across buckets, 1M
  Class A operations/month, 10M Class B operations/month, and free egress. Keep
  the private knowledge and backup buckets separate, monitor usage, and do not
  retain a 30-day local archive on the VPS (20 GB root, ~10.2 GiB free after
  cleanup). Local backup staging is bounded by `BACKUP_STAGING_MAX_BYTES`
  (default 2 GiB) and removed after each verified run or failure.
- **Redis policy (inspected current code):** Redis is **non-authoritative and
  excluded from backup**. The API opens Redis only to `Ping` it for
  readiness/monitoring (`services/api/internal/platform/redis/redis.go`,
  `internal/app/app.go`, `internal/httpapi/router.go`,
  `internal/monitoring/service.go`); PostgreSQL is the queue/execution/source
  of truth. Restore recreates an empty Redis volume and requires
  `redis-cli ping`/API `/health/ready` after startup. If a future change writes
  durable state to Redis, this policy must be revisited before activation.
- **Postgres backup boundary:** `pgdata` is not archived as raw files. The
  backup takes a consistent logical `pg_dump --format=custom` of the
  application database, which includes the `auth` schema,
  `schema_migrations`, and Better Auth tables. Restore applies it to a clean
  target with
  `pg_restore --no-owner --no-privileges --exit-on-error --single-transaction`
  and compares migration version, dirty state, row counts, auth tables, and
  the auth immutable-owner trigger against the encrypted manifest.

## Backup boundary by state

| State | Backup artifact | Restore behavior |
|---|---|---|
| PostgreSQL (`pgdata`) | `postgres.dump.enc` (custom-format logical dump) | Fresh volume, `pg_restore --single-transaction`; verify migration version/dirty, row counts, auth tables/trigger |
| Redis (`redisdata`) | None (excluded; recreate-empty) | Empty target volume; `redis-cli ping` and API `/health/ready` after startup |
| Agent/ADK files (`agentdata`) | `agentdata.tar.gz.enc` | Fresh volume; preserve ownership; SQLite/WAL/SHM integrity check on a copy |
| Legacy host WAHA session | `waha_sessions.tar.gz.enc` from `BACKUP_WAHA_SESSION_DIR` (production bind source `/opt/waha/sessions`) | Fresh target directory via `--waha-target-dir`; refuse source/in-place/non-empty targets; restore root ownership/mode and verify safe inventory digest |
| Caddy TLS/config (`caddy_data`, `caddy_config`) | `caddy_data.tar.gz.enc`, `caddy_config.tar.gz.enc` | Fresh volumes; preserve ownership; restore only on a clean target |
| Knowledge files (`knowledgedata`) | `knowledgedata.tar.gz.enc` only for `fs`; **excluded for `r2`** | `fs`: fresh volume, preserve ownership, require all files `65532:65532`. `r2`: target must also use `r2` and no `knowledgedata` volume is created; knowledge objects live in private R2 and are not part of the backup archive. |
| Metadata | `manifest.json.enc` + `manifest.json.enc.sha256` | Encrypted manifest records postgres/volumes/artifacts driver/Redis policy; checksum verified before decrypt |

The legacy host WAHA container (`LEGACY_WAHA_CONTAINER`, default `waha`) is
outside the production Compose project. It is the canonical WhatsApp endpoint
for the app after the legacy WAHA wiring cutover (`cutover-legacy-waha.sh`),
with non-persistent edge (`--alias legacy-waha --ip 172.30.0.10`) and private
backend (`--alias legacy-waha-internal`) attachments that are removed only on
a failed cutover that this deploy created; its env, volumes, and paired session
are never modified (only its session webhook is changed by the owner-approved
`cutover-legacy-waha.sh` step). Backup and restore never touch the legacy
container, its network attachments, or host nginx. **WAHA session coverage:**
the canonical host bind directory (`/app/.sessions` sourced from
`/opt/waha/sessions`; configurable via `BACKUP_WAHA_SESSION_DIR`) is archived
as encrypted `waha_sessions.tar.gz.enc` in every verified backup. Restore
requires a separate clean `--waha-target-dir` and refuses source/in-place or
non-empty targets; the retired Compose `wahasessiondata` volume is not treated
as a backup of the legacy session.

## Encryption, upload, verification, and retention

- **Local staging:** `backup.sh` writes only encrypted files and the checksum
  file into `${BACKUP_STAGING_DIR}/.<RUN_ID>.partial`, enforcing the
  `BACKUP_STAGING_MAX_BYTES` cap after each artifact. After sealing, the run is
  uploaded and verified; the local run is deleted on success or failure. Never
  leave a 30-day local archive on the VPS.
- **Encryption:** Artifacts are encrypted with
  `openssl enc -aes-256-cbc -pbkdf2 -iter 200000 -salt` using a root-only key
  file; no plaintext backup data is written into staging or R2. If the key is
  lost, backups are unrecoverable; keep an offline escrow copy and a rotation
  plan owned by the owner.
- **Transport:** `scripts/backup/r2-s3.py` is a stdlib-only SigV4 S3 client.
  Credentials/endpoint/bucket come from the root-only backup env and are never
  printed in errors. Uploads use conditional PUT (`If-None-Match: *`), so an
  existing run key is rejected rather than overwritten.
- **Remote verification:** After upload, the backup lists the exact run
  prefix, compares filenames and sizes, and streams every remote object back to
  compute SHA-256 against the sealed ciphertext before reporting
  `backup_verified=1 offsite_verified=1 r2_verified=1`. A local file alone is
  never reported as success. `manifest.json.enc.sha256` is also verified
  against the uploaded manifest.
- **Retention:** After the new run is uploaded and verified, backup lists the
  backup prefix, validates run-id-shaped prefixes, and deletes objects for runs
  older than `BACKUP_RETENTION_DAYS` (required >= 30) except the current run;
  pruning refuses paths outside the configured prefix. Retention is in the
  separate private R2 backup bucket only. Failed runs do not prune old runs.
- **Failure behavior:** Any failure invokes the WS5 hook as
  `<hook> <operation> <run_id> <step> <exit_code>` (no secrets/backup data),
  exits non-zero, deletes local staging, and never prints a success marker.
  Hook exit non-zero is reported while backup remains failed/non-zero.

**SQLite consistency note:** `agentdata` is archived as a volume tar containing
`adk_sessions.db`, `adk_runs.db`, and their `-wal`/`-shm` files together. For a
strictly quiescent ADK snapshot (pre-migration/maintenance), stop
`agent-runtime` and other writers while leaving PostgreSQL running, then run
the backup; nightly live backups are crash-consistent w.r.t. SQLite WAL
recovery. Restore does not silently repair a failed ADK check: run
`PRAGMA integrity_check` on restored SQLite copies before owner-approved
cutover.

## Owner inputs (placeholders only; no values in git)

These are deliberately placeholders in `backup.env.example`; do not invent
production values:

1. **Backup R2 destination/credentials:** separate private bucket/prefix,
   `https://` endpoint without path/query/fragment, region `auto`, and a
   static R2 API token with permission `Object Read & Write` scoped only to the
   backup bucket (includes List/Read/Write/Delete needed for retention and
   verification; no access to the knowledge bucket, no account-wide access).
   Scripts restrict operations to the configured backup prefix. Do not use the
   runtime knowledge credentials for backups.
2. **Encryption key custody:** root-only `BACKUP_ENCRYPTION_KEY_FILE`
   (0600/0400), generated on the host, plus an offline escrow copy and
   rotation/retrieval procedure owned by the owner. Without the key, backup
   artifacts are unrecoverable.
3. **Local staging root:** root-only `BACKUP_STAGING_DIR` (mode 700, outside
   the repository) and `BACKUP_STAGING_MAX_BYTES` (default 2 GiB). It is
   disposable and cleaned after every run.
4. **Failure alert hook (WS5):** executable absolute `BACKUP_FAILURE_HOOK`
   path. Scripts call `<hook> <operation> <run_id> <step> <exit_code>` on any
   failure; no secrets/data are passed. WS5 owns routing to the actual owner
   alert channel and monitoring integration. A missing/non-executable hook
   fails preflight. Hook exit non-zero is reported but backup remains
   failed/non-zero.
5. **Legacy WAHA session host directory:** `BACKUP_WAHA_SESSION_DIR` is the
   required absolute, existing, non-symlink host bind directory (production
   `/opt/waha/sessions`, backing container `/app/.sessions`). It is archived
   encrypted as `waha_sessions.tar.gz.enc` with safe inventory/ownership
   metadata in every backup; restore requires `--waha-target-dir` for a clean
   separate directory.
6. **Production Compose input:** `BACKUP_COMPOSE_FILE`,
   `BACKUP_BASE_ENV_FILE`, `BACKUP_RELEASE_MANIFEST` (or optional
   `BACKUP_ENV_FILE` for direct tests), and optional immutable
   `BACKUP_TOOL_IMAGE`. The production deploy directory must already contain
   `docker-compose.yml`, `docker-compose.r2.yml`, `releases/current.env`, and
   `scripts/deploy/production-common.sh` from the approved release/deploy
   process. Legacy `BACKUP_LOCAL_DIR`, `BACKUP_OFFSITE_TARGET`, and
   `BACKUP_OFFSITE_RSH` keys are rejected by config validation.
7. **Schedule and monitoring:** owner installs a root systemd timer (or
   approved scheduler) for the nightly backup and alerts on non-zero
   exit/failed hook. Example unit below; exact UTC time is owner-selected. No
   durable local archive is configured.

## Install backup files and config (owner approval only)

Run from the repository/worktree root on the production host or operator
workstation. Scripts use the existing `scripts/deploy/production-common.sh`
helper and require `docker`, `jq`, `openssl`, `python3`, `sha256sum`, `flock`,
`tar`, `stat`, `date`, `find`, `du`, and `realpath` (no rsync/AWS CLI dependency).

```bash
# Owner-approved install only; choose the actual production deploy dir.
sudo install -d -m 700 /etc/alulum-backup /var/backups/alulum-backup-staging
sudo install -d -m 700 /owner/production/dir/scripts/backup /owner/production/dir/scripts/deploy
sudo install -m 700 \
  scripts/backup/lib.sh scripts/backup/backup.sh scripts/backup/restore.sh \
  scripts/backup/drill.sh scripts/backup/r2-s3.py scripts/backup/fake-r2-server.py \
  scripts/backup/tar-inventory.py scripts/backup/test-r2-s3-signature.py \
  /owner/production/dir/scripts/backup/
sudo install -m 600 deployments/production/backup.env.example /etc/alulum-backup/backup.env
sudoedit /etc/alulum-backup/backup.env
```

Replace every `__OWNER_*__` placeholder. The production deploy directory must
already contain `docker-compose.yml`, `docker-compose.r2.yml`,
`releases/current.env`, and `scripts/deploy/production-common.sh` from the
approved release/deploy process. The protected production-release workflow
uploads `docker-compose.r2.yml`, `scripts/deploy`, and `scripts/observability`
(`backup-with-metrics.sh`, `backup-metrics-lib.sh`,
`backup-failure-hook.sh`). The protected production-release workflow does not
install or update root-owned `scripts/backup`;
the root operator installs/updates those scripts with the `sudo install`
commands above, including `tar-inventory.py` and `test-r2-s3-signature.py`.
The mounted textfile directory
`<deploy dir>/observability/textfile` must
be `0755` and not group/world-writable so node-exporter (uid/gid `65534`) can
read `alulum_backup.prom` while only the root backup operator can write it.

Generate the encryption key (owner-approved; keep the offline escrow separately):

```bash
sudo sh -c 'umask 077; openssl rand -hex 32 > /etc/alulum-backup/encryption.key; chmod 600 /etc/alulum-backup/encryption.key'
```

Create `/etc/alulum-backup/failure-hook` (mode 0700, root-owned) as a small
wrapper to the WS5 implementation
`scripts/observability/backup-failure-hook.sh`; the contract is
`backup-failure-hook.sh <operation> <run_id> <step> <exit_code>`:

```bash
#!/usr/bin/env bash
# Args: operation run_id step exit_code. No secrets/backup data are passed.
exec /owner/production/dir/scripts/observability/backup-failure-hook.sh "$@"
```

## Nightly backup

Schedule the metrics wrapper, not `backup.sh` directly, so each run records
`alulum_backup_failed` and `alulum_backup_last_success_timestamp_seconds` for
node-exporter. `OBSERVABILITY_TEXTFILE_DIR` must be the Compose-mounted
textfile directory (`<deploy dir>/observability/textfile`), never the
unmounted default path.

```bash
sudo OBSERVABILITY_TEXTFILE_DIR=/owner/production/dir/observability/textfile \
  BACKUP_CONFIG=/etc/alulum-backup/backup.env \
  bash /owner/production/dir/scripts/observability/backup-with-metrics.sh
```

Success prints only safe metadata: `backup_run_id`, artifact/volume counts,
migration version, `backup_verified=1 offsite_verified=1 r2_verified=1
retention_days=30 local_staging_cleaned=1`. A non-zero exit means no verified
R2 backup; the failure hook is invoked and the run is not reported as
successful. Never treat a local `.enc` file as an R2 success, and never keep a
30-day local archive on the VPS.

Example timer (owner input; install only during approved activation):

```ini
# /etc/systemd/system/alulum-backup.service
[Unit]
Description=Alulum production encrypted backup
After=network-online.target docker.service

[Service]
Type=oneshot
User=root
Environment=BACKUP_CONFIG=/etc/alulum-backup/backup.env
Environment=OBSERVABILITY_TEXTFILE_DIR=/owner/production/dir/observability/textfile
ExecStart=/usr/bin/env bash /owner/production/dir/scripts/observability/backup-with-metrics.sh
TimeoutStartSec=2h
```

```ini
# /etc/systemd/system/alulum-backup.timer
[Unit]
Description=Daily Alulum production backup

[Timer]
OnCalendar=*-*-* 02:30:00 UTC
Persistent=true

[Install]
WantedBy=timers.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now alulum-backup.timer
sudo systemctl list-timers alulum-backup.timer
```

## Restore to a clean target

Restore never restores in place. Use `--from-r2 <RUN_ID>` to download the
selected encrypted run from the separate backup R2 bucket into a root-only
temporary directory, verify the manifest checksum and every artifact checksum,
and clean the temporary directory on exit. `--backup-dir <dir>` remains
available only for an operator-supplied encrypted run directory.

1. **Select a verified run** within the R2 30-day retention window; list safe
   run prefixes with `scripts/backup/r2-s3.py list <prefix>/` using the
   root-only backup env, or read `backup_run_id` from safe backup output.
2. **Prepare a fresh target** project/env. The target env's
   `KNOWLEDGE_STORAGE_DRIVER` must match the manifest driver (`fs` or `r2`);
   restore validates this and refuses mismatch. Never use the source project
   name or existing production project.
3. **Restore:**

```bash
sudo CONFIRM_RESTORE_CLEAN_TARGET=1 BACKUP_CONFIG=/etc/alulum-backup/backup.env \
  bash /owner/production/dir/scripts/backup/restore.sh \
  --from-r2 <VERIFIED_RUN_ID> \
  --compose-file /owner/production/dir/docker-compose.yml \
  --env-file /owner/production/dir/releases/current.env \
  --waha-target-dir /owner/restore-target/waha-sessions
```

Restore config is read literally from `BACKUP_CONFIG`; do not shell-source it.
Do not pass `--backup-dir` and `--from-r2` together. The backup env must include
`BACKUP_WAHA_SESSION_DIR` for new backups; the `--waha-target-dir` parent
directory must already exist, and the target itself must be absent or an empty
non-symlink directory. A target in `r2` mode
uses the Compose overlay automatically and must not have a `knowledgedata`
volume; a target in `fs` mode restores `knowledgedata` and requires all files
owned `65532:65532`. When the manifest includes `waha_sessions`, restore
requires a separate absolute `--waha-target-dir`, refuses the source path,
in-place target, symlink, and non-empty target, restores root ownership/mode,
and verifies the safe inventory digest before reporting success. Legacy
manifests without `waha_sessions` report `restore_waha_sessions=legacy-manifest-absent`.

Required output: `restore_verified=1`,
`restore_target_project=<fresh target>`, `restore_backup_run_id=<RUN_ID>`,
`restore_knowledge_storage_driver=<fs|r2>`,
`restore_waha_sessions=<verified|legacy-manifest-absent>`,
`restore_redis_policy=recreate-empty-non-authoritative`. The script refuses
in-place restore, verifies the manifest run id and SHA-256 of every encrypted
artifact, and cleans downloaded temporary files.

Post-restore verification:

- Confirm `schema_migrations` version/dirty state and row counts against the
  encrypted manifest; inspect restored SQLite with `PRAGMA integrity_check`
  on a copy of `adk_sessions.db`, check WAL/SHM files, and spot-check known
  session/run rows.
- For `fs`, confirm `knowledgedata` restored files are `65532:65532`; for
  `r2`, confirm no `knowledgedata` volume exists and the target uses private R2
  knowledge storage. In both modes confirm Caddy TLS files exist with their
  recorded ownership, and for `waha_sessions` confirm the restored target
  directory matches the manifest root ownership/mode and safe inventory digest.
- Recreate Redis empty; require `redis-cli ping` and API `/health/ready` after
  startup. Never restore a Redis archive.

## Failure, rollback, and retention behavior

- **Ingress cutover rollback (WS1):** `scripts/deploy/rollback-production.sh`
  restores `releases/previous.env` through the same two-phase cutover and
  legacy WAHA preflight; over an already-cut-over Caddy ingress it keeps the
  existing `legacy-waha` edge attachment (at `172.30.0.10`) and leaves host
  nginx untouched, and a failed cutover restores host nginx and detaches only
  an attachment this deploy created. It
  never removes volumes, never touches the legacy host WAHA container's env,
  volumes, or session, and never changes production data automatically.
- **No partial restore:** manifest/artifact checksum mismatch, wrong run id,
  missing `--from-r2` object, driver mismatch, or in-place restore aborts
  before touching target state; the failure hook is invoked and temporary
  files/staging are removed.
- **Corrupt run:** choose another retained verified run; never bypass checksum
  validation. If no retained run is healthy, stop and escalate to the owner.
- **Scheduled backup RPO:** up to **24 hours** (nightly schedule; exact schedule
  owner input). Each run takes a consistent PostgreSQL snapshot and archives
  the non-R2 persistent volumes in the same run.
- **Pre-migration/maintenance RPO:** **0 for stopped writers** when the stack's
  writing services are stopped while keeping PostgreSQL running, then backup
  is taken and verified before migration. `backup.sh` does not stop services;
  the owner/on-call must stop writers for this stronger RPO and restart only
  after backup success.
- **Design RTO target:** **<= 60 minutes** on a prepared host with approved
  images/credentials, network to R2, and backup/config staged; actual time
  depends on backup size and R2 transfer speed. This is a design target, not a
  production-measured guarantee until a production-like drill is approved.
- **Retention:** encrypted backup run prefixes older than **30 days** are
  pruned in the separate private R2 backup bucket only after a new run is
  encrypted, uploaded, and verified; `BACKUP_RETENTION_DAYS` must be at least
  30. Retention is not applied on failed runs. Local staging is always removed
  and is not a 30-day archive.

## Disposable local fake-R2 drill

Run only on disposable local containers/volumes/directories; never against
owner `alulum-local-core`, production, real R2 credentials, or real data.
Requires Docker plus local `postgres:16-alpine`, `jq`, `python3`, `sqlite3`,
`openssl`, `tar`, `sha256sum`, and `diff` (override image with
`DRILL_POSTGRES_IMAGE` if needed). The drill starts a stdlib loopback fake R2
server on `127.0.0.1` with temporary buckets and never contacts live R2.

```bash
# Selected R2 knowledge profile (primary):
bash scripts/backup/drill.sh
# fs fallback profile (functional check of knowledgedata inclusion):
DRILL_STORAGE_MODE=fs bash scripts/backup/drill.sh
```

The drill creates unique `alulum-backup-drill-src-*`/`-dst-*` projects,
synthetic PostgreSQL app+auth state, ADK SQLite/WAL/SHM, legacy host WAHA
session files (including a retired Compose `wahasessiondata` decoy volume that
must not be archived), Caddy files, and a synthetic Redis marker (plus
`knowledge` payload only in `fs`). It exercises conditional encrypted upload
to the separate fake backup bucket, `waha_sessions.tar.gz.enc` manifest
metadata/inventory/ownership, remote list/size/SHA-256 verification and
manifest checksum, immutable key rejection, 30-day R2 retention pruning of an
expired run prefix, bounded local staging cleanup (no local run directory),
fail-closed missing-bucket and missing/relative `BACKUP_WAHA_SESSION_DIR`
failures + WS5 hook, restore via `--from-r2`, in-place/source/non-empty WAHA
target refusals, clean-target restore, manifest driver/knowledge-volume
policy, row-count/migration/auth checks, file checksum and `65532:65532`
ownership checks, WAHA host restore inventory/ownership checks, SQLite
integrity/session check, Redis recreate-empty check, and cleanup proof of all
disposable containers/networks/volumes/files plus fake server stop.

```bash
bash scripts/backup/drill.sh 2>&1 | tee /var/tmp/r2-2-restore-drill-evidence.txt
```

The drill prints `DRILL_PASS` only after cleanup proof reports zero leaked
containers/networks/volumes and fake server stopped. A successful drill proves
script and ownership/checksum behavior on synthetic state; it does not approve
production activation or validate owner R2 credentials/live bucket access.
**Live R2 upload/read/restore smoke is NOT verified here; it waits for owner
R2 credentials and Gate 6 approval.**
