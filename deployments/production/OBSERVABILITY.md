# Production Observability — WS5 (Gate 6)

**Status: NOT APPLIED / Gate 6 remains CLOSED and NOT APPROVED.** This is
reviewable configuration and runbook material only. Deploying it, configuring a
real alert channel, or sending a live test alert requires separate owner
approval. No production host, owner stack, DNS/TLS, or secret was accessed in
creating this document.

## Architecture and exposure

The production Compose addendum (`deployments/production/docker-compose.yml`)
runs four additional internal-only, digest-pinned services. Every service is on
the `backend` network only, publishes no host ports, uses the shared
`x-prod-logging` json-file rotation (`max-size: 10m`, `max-file: 5`), and has no
`build:` context:

| Service | Image variable | Internal endpoint | Storage |
|---|---|---|---|
| `prometheus` | `PROMETHEUS_IMAGE` | `prometheus:9090` | ephemeral container filesystem; retention `15d` while running |
| `alertmanager` | `ALERTMANAGER_IMAGE` | `alertmanager:9093` | ephemeral container filesystem (in-memory/container state) |
| `node-exporter` | `NODE_EXPORTER_IMAGE` | `node-exporter:9100` | read-only host bind mounts `/proc`, `/sys`, `/`, and `./observability/textfile` |
| `blackbox-exporter` | `BLACKBOX_EXPORTER_IMAGE` | `blackbox-exporter:9115` | ephemeral container filesystem |

Prometheus and Alertmanager do not add named volumes, so they are **not** part
of the WS2 backup scope; losing their ephemeral state on recreate loses only
local metric history/silences, not application data. The host
`./observability/textfile` directory is created mode `0755` (readable/traversable
by the node-exporter uid `65534`/gid `65534`) and mounted read-only into
node-exporter. WS5 backup metrics are written atomically there by the root
backup wrapper/hook with final file mode `0644` (root-owned, not writable by
node-exporter; only safe aggregate labels/timestamps, no secrets or backup
data). node-exporter exposes them through
`--collector.textfile.directory=/host/textfile`.

`node-exporter` runs with `pid: host` and read-only root/proc/sys mounts for
host CPU, memory, filesystem, and container metrics. It has no host port.
`blackbox-exporter` remains on `backend`; its TLS probe target is
`https://proxy:443` with `server_name=PRODUCTION_HOSTNAME`. The `proxy` name is
mapped to `host-gateway` in that container only (`extra_hosts:
proxy:host-gateway`) so it probes the published HTTPS ingress without joining
the `edge` network or publishing a monitor port. On a host where the Docker
bridge cannot reach a host-published port, the TLS probe will fail closed; do
not broaden observability to `edge` without owner/security review.

API and ADK use their existing private HTTP ports for `/internal/metrics`
(API `:8080`, ADK `:8081`). The three workers get
`METRICS_ADDR: ":9090"` in Compose and expose `/internal/metrics` on that port
inside `backend`. No observability endpoint is published by Caddy; Caddy still
returns `404` for `/internal` and `/internal/*` at the public edge.

## Owner-supplied inputs still pending

Atlas asked on #389; these values are intentionally absent from git and this
task:

- `ALERT_WEBHOOK_URL` — owner-approved HTTPS webhook receiver URL. It is
  root-only in the runtime env (`__OWNER_ALERT_WEBHOOK_URL__` placeholder in
  `.env.example`) and is rendered only inside the Alertmanager container
  `/tmp` config by `render-template.sh`. Never put it in git, reports, logs, or
  build artifacts.
- `ALERT_ONCALL_NAME` — simple `[A-Za-z0-9._-]` owner/on-call slug used in the
  Alertmanager receiver name and routing context (`__OWNER_ONCALL_NAME__`
  placeholder). A real named person/team is still pending.
- Image digests: `PROMETHEUS_IMAGE`, `ALERTMANAGER_IMAGE`,
  `NODE_EXPORTER_IMAGE`, `BLACKBOX_EXPORTER_IMAGE` — owner-pinned immutable
  digests. Suggested upstream references (for owner to pin digests) are
  `prom/prometheus:v3.5.0`, `prom/alertmanager:v0.28.1`,
  `prom/node-exporter:v1.9.1`, `prom/blackbox-exporter:v0.27.0`.
- Owner approval for activation, for the one synthetic alert delivery test
  (`CONFIRM_ALERT_TEST=1`), and for any production log scan or incident action.
  The owner must confirm actual receipt in the alert channel; the script can
  only verify Alertmanager acceptance and a successful webhook attempt.

If the owner chooses a non-webhook channel later, replace the `webhook_configs`
block in `observability/alertmanager.yml.tmpl`; routing/grouping/inhibit rules
stay unchanged. Never add channel credentials to templates.

## Configuration as code and validation

Files under `deployments/production/observability/`:

- `prometheus.yml` — scrape jobs (`api_metrics`, `agent_runtime_metrics`,
  `knowledge_worker_metrics`, `embedding_worker_metrics`,
  `whatsapp_worker_metrics`, `node_exporter`, `blackbox_exporter`,
  `prometheus`, `alertmanager`), blackbox readiness/TLS probe jobs, rule file
  `/etc/prometheus/alerts.yml`, and `alertmanagers: alertmanager:9093`.
- `alerts.yml` — all accepted alert classes/thresholds below; annotations point
  to runbooks in this file and never include secrets/message content.
- `blackbox.yml.tmpl` — `http_ready` (expects `200`) and `https_tls` (SNI from
  `PRODUCTION_HOSTNAME`, certificate verification enabled, status 200/301/302/
  307/308 accepted).
- `alertmanager.yml.tmpl` — `webhook_configs` with `send_resolved: true`,
  `group_wait: 30s`, `group_interval: 5m`, repeat `4h` (`1h` for critical),
  grouping by `alertname/service/severity`, critical→warning inhibition for
  paired rules sharing the same `inhibit_group` and `instance` labels, and max
  20 alerts per webhook payload. Paired rules cover `root_disk` (root disk
  warning/critical), `host_memory` (memory warning/critical), `public_tls` (TLS
  probe failure, expiry warning/critical), `scrape_target` (generic target down
  vs API/ADK/worker targets), `agent_runtime_ready` (ADK ready/config/engine),
  `waha_status` (WAHA unavailable/stale/observed threshold), and `api_monitoring`
  (API monitoring unavailable/PostgreSQL unavailable).
- `render-template.sh` — POSIX shell renderer. Reads template placeholders and
  values from the container environment (`ENVIRON`), requires an HTTPS webhook,
  rejects missing/placeholder/whitespace values and unsafe on-call/hostname
  slugs, writes mode `600` only under `/tmp`, and `exec`s the daemon. Values are
  never printed or passed in argv; templates stay in git without secrets.
- `scripts/observability/` — backup hook/wrapper/metrics library, log scanner,
  selftest, and owner-approved alert delivery test.

Run the static validation locally from the repository root (dummy values and
container-local validators only; no network/production contact):

```bash
bash scripts/deploy/validate-production.sh
```

That script validates production Compose shape/digests/backend-only access,
renders templates with dummy values into a mode-700 temporary directory, runs
`promtool check config` and `promtool check rules`, `amtool check-config`, and
`blackbox_exporter --config.file=... --config.check` using pinned local images
with `--network none`. Manual equivalent checks:

```bash
# Render templates with dummy values (output stays in a mode-700 temp dir).
tmp=$(mktemp -d) && chmod 700 "$tmp"
env ALERT_WEBHOOK_URL=https://alerts.dummy.invalid/hook ALERT_ONCALL_NAME=owner-oncall-dummy \
  sh deployments/production/observability/render-template.sh \
  deployments/production/observability/alertmanager.yml.tmpl "$tmp/alertmanager.yml" \
  __ALERT_WEBHOOK_URL__ ALERT_WEBHOOK_URL __ALERT_ONCALL_NAME__ ALERT_ONCALL_NAME -- /bin/true
env PRODUCTION_HOSTNAME=app.dummy.invalid \
  sh deployments/production/observability/render-template.sh \
  deployments/production/observability/blackbox.yml.tmpl "$tmp/blackbox.yml" \
  __PRODUCTION_HOSTNAME__ PRODUCTION_HOSTNAME -- /bin/true
chmod 755 "$tmp" && chmod 644 "$tmp/alertmanager.yml" "$tmp/blackbox.yml"
docker run --rm --network none -v "$PWD/deployments/production/observability:/etc/prometheus:ro" \
  --entrypoint /bin/promtool prom/prometheus:v3.5.0 check config /etc/prometheus/prometheus.yml
docker run --rm --network none -v "$tmp:/config:ro" --entrypoint /bin/amtool \
  prom/alertmanager:v0.28.1 check-config /config/alertmanager.yml
docker run --rm --network none -v "$tmp:/config:ro" --entrypoint /bin/blackbox_exporter \
  prom/blackbox-exporter:v0.27.0 --config.file=/config/blackbox.yml --config.check
rm -rf "$tmp"
```

Never pass a real `ALERT_WEBHOOK_URL` or other secret in shell command text in
production; use the root-only runtime env and `environment:`.

## Metrics and correlation contract

Internal metric endpoints are private and require the backend network; they are
not a public API and must never expose secrets, message content, prompts, or
raw auth session IDs.

API `/internal/metrics` (port 8080) exports the D5 contract, including:
`alulum_monitoring_up`, `alulum_postgres_up`, `alulum_redis_up`,
`alulum_waha_configured`, `alulum_waha_ok`, `alulum_waha_stale`,
`alulum_waha_observed_timestamp_seconds`, `alulum_waha_stale_after_seconds`,
`alulum_inbound_jobs{status}`/`alulum_inbound_dead_lettered_24h`/
`alulum_inbound_expired_leases`/`alulum_inbound_oldest_queued_age_seconds`,
`alulum_outbox_jobs{status}`/`alulum_outbox_dead_lettered_24h`/
`alulum_outbox_expired_leases`/`alulum_outbox_oldest_pending_age_seconds`,
`alulum_agent_runs{status}`/`alulum_agent_runs_failed_24h`/
`alulum_agent_runs_timed_out_24h`/`alulum_agent_runs_oldest_active_age_seconds`,
`alulum_knowledge_attention_count`/`alulum_knowledge_oldest_attention_age_seconds`,
and `alulum_embedding_enabled` (reports the configured
`KNOWLEDGE_EMBEDDING_ENABLED` flag: production keeps it `false` with empty
provider keys so parked retrieval remains FTS-only; an accidental `1` is an
unparked configuration that enters hybrid retrieval, fires the guardrail
warning, and must be reverted; e5508).

ADK `/internal/metrics` (port 8081) exports
`alulum_agent_runtime_ready`, `alulum_agent_runtime_config_ready`, and
`alulum_agent_runtime_engine_ready`.

Worker `/internal/metrics` (port 9090 via `METRICS_ADDR: ":9090"`) exports
`alulum_worker_enabled{worker}`, `alulum_worker_last_success_timestamp_seconds`,
`alulum_worker_cycles_total`, `alulum_worker_errors_total`, and
`alulum_worker_last_batch_items` for `knowledge-worker`,
`knowledge-embedding-worker` (dark/parked), `whatsapp-worker-inbound`, and
`whatsapp-worker-outbox`.

Correlation uses structured logs with `request_id` and `trace_id` propagated
from Caddy/Next/Go through queues/ADK/WhatsApp; no external trace exporter or
third-party telemetry sink is configured. Durable audit tables are separate
from logs. Logs must never contain API keys, passwords, full authorization
headers, raw session cookies/auth session IDs, hidden prompts/chain-of-thought,
or full message content. The canonical auth endpoints are `/api/health/live`
(web process liveness), `/api/health/ready` (Go readiness proxy), and
`/api/health` (compatibility alias only; not a process healthcheck).

## Alert catalog and thresholds

All rules live in `alerts.yml`; severity and thresholds are D5 owner-accepted
defaults unless stated. `for` durations reduce transient noise.

| Class | Rule names | Threshold / duration | Severity |
|---|---|---|---|
| API/web/ADK readiness | `AlulumApiReadinessFailed`, `AlulumWebReadinessFailed`, `AlulumAdkReadinessFailed` | blackbox `/health/ready`/`/api/health/ready` probe failed for `2m` | critical |
| API monitoring / PostgreSQL | `AlulumApiMonitoringUnavailable`, `AlulumPostgresUnavailable` | monitoring down `5m`; PostgreSQL down `2m` | warning / critical |
| ADK internal readiness | `AlulumAgentRuntimeNotReady`, `AlulumAgentRuntimeConfigNotReady`, `AlulumAgentRuntimeEngineNotReady` | gauge `==0` for `2m` | critical / warning / critical |
| Redis degraded (D11) | `AlulumRedisUnavailableDegraded` | `alulum_monitoring_up == 1` and `alulum_redis_up == 0` for `5m` (a missing monitoring snapshot fires `AlulumApiMonitoringUnavailable` instead); API/web readiness must stay 200 | warning (never readiness failure) |
| Scrape targets | `AlulumScrapeTargetDown`, `AlulumApiOrAdkScrapeDown`, `AlulumWorkerTargetDown` | target `up == 0` for `2m`/`5m` | warning / critical / warning |
| Worker loop stalled / errors | `AlulumWorkerLoopStalled`, `AlulumWorkerErrorsIncreasing` | no success timestamp progress `>600s` while enabled for `5m`; errors rate `>0` over `15m` for `10m` | critical / warning |
| Dead letters / leases / queue age | `AlulumInboundDeadLetters`, `AlulumOutboxDeadLetters`, `AlulumInboundExpiredLeases`, `AlulumOutboxExpiredLeases`, `AlulumInboundQueueAgeHigh`, `AlulumOutboxPendingAgeHigh`, `AlulumAgentRunActiveAgeHigh` | dead-letter count `>0` for `5m`; expired leases `>0` for `5m`; oldest inbound/outbox pending age `>300s` for `5m`; active agent run `>900s` for `5m` | critical / warning / critical / critical / warning / warning / warning |
| Agent/knowledge health | `AlulumAgentRunsFailed24h`, `AlulumKnowledgeAttentionItems` | failures/timeouts `>0` for `10m`; attention count `>0` for `15m` | warning / warning |
| Backup failure / RPO | `AlulumBackupFailed`, `AlulumBackupSuccessStale`, `AlulumBackupSuccessMetricMissing` | `alulum_backup_failed == 1` for `1m`; last success older than `28h` (`100800s`, RPO target `<=24h`) for `5m`; metric absent for `10m` | critical each |
| Disk / RAM | `AlulumRootDiskSpaceLow`, `AlulumRootDiskSpaceCritical`, `AlulumMemoryAvailableLow`, `AlulumMemoryAvailableCritical` | root avail `<15%`/`<5%`; memory avail `<15%`/`<8%` | warning/critical pairs |
| TLS probe / expiry | `AlulumTlsProbeFailed`, `AlulumTlsCertificateExpiryWarning`, `AlulumTlsCertificateExpiryCritical` | public TLS probe failed for `5m`; earliest cert expiry `<21d` for `30m`; `<7d` for `15m` | critical / warning / critical |
| WAHA | `AlulumWahaUnavailable`, `AlulumWahaStale` | configured + `waha_ok ==0` for `5m`; configured + `waha_stale ==1` (120s default threshold) for `5m` | critical / warning |
| Guardrail | `AlulumEmbeddingConfiguredUnexpectedly` | configured `KNOWLEDGE_EMBEDDING_ENABLED` reports `alulum_embedding_enabled == 1` for `5m` (parked production keeps `false`/`0` with empty provider keys; accidental `1` is unparked hybrid configuration and must be reverted) | warning |

Note: the worker-stalled rule is gated by
`alulum_worker_enabled == 1`; `knowledge-embedding-worker` therefore does not
alert while Gate 3A remains parked/disabled. Embeddings/hybrid evaluation are
owner-parked under e5508: production keeps `KNOWLEDGE_EMBEDDING_ENABLED=false`
and empty provider keys so retrieval remains FTS-only, and no provider/evaluation
calls are authorized. An accidental `1` is an unparked configuration (hybrid
retrieval), fires the guardrail, and must be reverted.

## Log rotation, retention, and secret-free scan

Production Compose uses json-file logging with `max-size: 10m`, `max-file: 5`
(per container; ~50 MB max before rotation) for application and observability
containers. Local Compose uses `max-size: 10m`, `max-file: 3`. Container logs
are on the VPS disk; node-exporter root-filesystem alerts watch disk growth.
No log line may include secret values, tokens, raw `session_id`, prompts, or
message content.

Run the scanner against production Compose logs only after owner approval (it
never prints secret values or matching lines; it prints only counts/result):

```bash
PRODUCTION_DEPLOY_DIR=/owner/production/dir \
PRODUCTION_ENV_FILE=/owner/production/dir/production.env \
  bash scripts/observability/scan-logs.sh
```

It reads the resolved runtime env file itself, detects secret-bearing env values
and raw `session_id`/Bearer/secret-shaped patterns, exits non-zero on any hit,
and deletes its private temporary merged env/log files. Offline selftest with
synthetic values: `bash scripts/observability/selftest.sh`.

## Backup failure instrumentation and restore

WS2 `scripts/backup/backup.sh` and its encrypted offsite/retention logic are
owned on the WS2/WS3 branch; this WS5 branch adds only the metric wrapper/hook,
without changing backup/restore behavior:

- Set `BACKUP_FAILURE_HOOK=/owner/production/dir/scripts/observability/backup-failure-hook.sh`
  in the root-only backup env. Its contract matches WS2:
  `backup-failure-hook.sh <operation> <run_id> <step> <exit_code>`.
- Schedule `scripts/observability/backup-with-metrics.sh` instead of calling
  `backup.sh` directly (it defaults `BACKUP_SCRIPT` to the repository's
  `scripts/backup/backup.sh` after WS2 merge; set `BACKUP_SCRIPT` explicitly if
  the host layout differs). It preserves the backup exit status, writes
  `alulum_backup_failed=0` plus `alulum_backup_last_success_timestamp_seconds`
  on success, and writes `alulum_backup_failed=1` plus safe failure
  run/step/exit labels on failure. The hook is idempotent with wrapper failure
  handling; no backup content or secrets are written to metrics.
- `OBSERVABILITY_TEXTFILE_DIR` must point at the host directory mounted by
  Compose (for example `$PRODUCTION_DEPLOY_DIR/observability/textfile`), mode
  `0755`, root-owned by the backup operator; `alulum_backup.prom` is atomically
  written with mode `0644` so node-exporter (uid/gid `65534`, read-only mount)
  can read it. The directory must not be group/world-writable; the lock and
  temporary files remain root-only and are not `.prom` files.
- RPO target is `<=24h` (daily scheduled encrypted backup; pre-maintenance
  RPO `0` with writers stopped and a verified backup). Restore RTO design target
  is `<=60 minutes` on a prepared host; see
  [`BACKUP-RESTORE.md`](BACKUP-RESTORE.md) (WS2 branch) for exact encrypted
  backup/restore/drill commands, ownership preservation, and clean-target
  requirements. Alerts fire on failure, >28h since success, or a missing
  success metric.

## Runbooks

### Readiness and Redis degraded

1. Check Alertmanager/API/web/ADK readiness statuses and `health/ready`:
   `GET http://api:8080/health/ready`, `http://web:3000/api/health/ready`,
   `http://agent-runtime:8081/health/ready` via an approved internal path.
   API readiness requires PostgreSQL, exact migration schema `16`, and
   not-draining. ADK readiness requires configuration and engine health.
2. Check `alulum_postgres_up`, schema/version logs, and container health. Never
   expose request bodies, tokens, or secrets while collecting evidence.
3. If `alulum_redis_up=0` only: D11 says Redis is non-authoritative for API
   readiness/startup (API has no Redis `depends_on` and readiness remains 200).
   Monitoring reports degraded/partial; investigate Redis/cache separately while
   keeping auth-first service available. Do not make Redis a hard API gate.
4. If web `/api/health/ready` fails while `/api/health/live` passes, follow the
   Go API readiness path; `/api/health` is only a compatibility alias and must
   not be used as a process healthcheck.

### Worker loop stalled or target down

1. Identify worker from alert labels (`knowledge-worker`,
   `whatsapp-worker-inbound`, `whatsapp-worker-outbox`, or embedding when
   explicitly enabled). Check `/internal/metrics` via Prometheus target status
   and container state/logs (redacted).
2. Verify PostgreSQL and `METRICS_ADDR`; for knowledge storage check writable
   UID/GID `65532` volume access. Do not enable Gate 3A embedding/hybrid while
   parked; embedding metrics are dark and `alulum_embedding_enabled` reports
   the configured `KNOWLEDGE_EMBEDDING_ENABLED` flag (production keeps
   `false`/`0` with empty provider keys so parked retrieval is FTS-only). An
   accidental `1` is an unparked configuration (hybrid retrieval), fires the
   guardrail warning, and must be reverted.
3. Restart only the affected worker through approved Compose operations after
   capturing safe evidence; verify cycles/last-success timestamp advances and
   queue ages return below thresholds. No bulk requeue.

### Dead-letter triage

1. Use read-only admin/monitoring surfaces or psql read-only queries to count
   and classify dead-lettered inbound jobs/outbox rows by safe status/error
   codes. Do not dump message content, phone numbers, credentials, or tokens.
2. `delivery_ambiguous` (and any unknown send outcome) must **never** be
   auto-resent or bulk-requeued; classify as manual-owner review. WS6 requeue
   tooling is still pending; until it exists, only owner-approved targeted
   remediation with idempotency proof is allowed.
3. Record before/after counts and error classes in the incident record; verify
   `alulum_inbound_dead_lettered_24h`/`alulum_outbox_dead_lettered_24h` and
   expired-lease gauges recover.

### Backup failure and restore

1. Inspect safe `alulum_backup_last_failure_info` labels, encrypted backup run
   logs/markers (never print key material or backup contents), and whether the
   failure was local dump/archive, encryption, offsite transfer, or verification.
   The WS2 contract fails closed: an unverified local file is not offsite success.
2. Fix the cause (storage/key/SSH/DNS) under owner approval, rerun the scheduled
   wrapper, and confirm `alulum_backup_failed=0`, a fresh success timestamp, and
   an offsite checksum-verified run.
3. If restoration is needed, follow [`BACKUP-RESTORE.md`](BACKUP-RESTORE.md) on the WS2 branch:
   select a checksum-verified run, fetch from offsite into root-only staging,
   restore into a clean target with ownership preserved, verify schema/counts,
   and only then perform an owner-approved cutover. Never restore over a live or
   dirty database.

### Dirty migration policy

If API readiness reports schema dirty/unknown, do not start old/new application
code or blindly run migration down/restore. Follow the WS3
[`MIGRATION-000016-REHEARSAL.md`](MIGRATION-000016-REHEARSAL.md) guarded repair/dirty-state procedure; a partial
schema requires verified backup restore or forward-fix. After takeover/application
data exists, rollback is forward-fix or verified backup restore, never blind
migration down. Record exact schema version/dirty state and evidence.

### Image rollback and data policy

Use the existing owner-approved rollback path:
`CONFIRM_PRODUCTION_ROLLBACK=1 ... bash scripts/deploy/rollback-production.sh`
(protected workflow `operation=rollback`). It recreates the previous immutable
image set and never deletes volumes or data. Before rollback, check migration
version `16`/dirty state and WS3 policy; if migration 000016 or takeover data
exists, prefer forward-fix or verified backup restore over destructive schema
rollback. Confirm API/web/ADK readiness and worker queues after rollback.

### Capacity, TLS, and WAHA

- **Disk/RAM:** identify growth from node-exporter filesystem/memory metrics; do
  not delete backups/logs outside approved retention. Rotate/clean only through
  documented owner procedures; restarting services may increase pressure.
- **TLS:** check Caddy ACME logs, DNS records, ports `80/443`, and certificate
  expiry metric and the `AlulumTlsProbeFailed` critical alert (5m) when the
  probe itself fails; expiry metrics may be absent during a TLS/ingress break.
  Renewal/DNS changes require owner approval; never disable TLS verification or
  expose private observability ports. The blackbox TLS probe uses
  `https://proxy:443` with `PRODUCTION_HOSTNAME` SNI.
- **WAHA reconnect:** do not enable a public WAHA dashboard or log QR/session
  material. With owner approval, stop the WhatsApp worker to prevent concurrent
  sends, use the approved private/internal repair path for WAHA session status,
  verify `alulum_waha_ok`/staleness and `alulum_waha_observed_timestamp_seconds`,
  then resume the worker. Any `delivery_ambiguous` outbox rows stay
  dead-lettered for WS6/manual owner review; never auto-resend them.

### Activation and synthetic alert test

Before first activation, owner supplies the alert channel URL, named on-call
slug, digest-pinned observability images, and approves the test. Then run on the
production host (after deployment and only with `CONFIRM_ALERT_TEST=1`):

```bash
CONFIRM_ALERT_TEST=1 \
PRODUCTION_DEPLOY_DIR=/owner/production/dir \
PRODUCTION_ENV_FILE=/owner/production/dir/production.env \
  bash scripts/observability/test-alert.sh
```

The script rejects anything without explicit confirmation, submits a synthetic
`gate6_test=synthetic` alert through Alertmanager, verifies it appears in the
Alertmanager API, waits for a successful webhook notification attempt (checking
`alertmanager_notifications_total` vs `alertmanager_notifications_failed_total`
without printing receiver labels/URL), and never prints the webhook URL or
secret. The owner must confirm receipt in the actual alert channel and record
that confirmation. If receiver/HTTP fails, the script exits non-zero and the
channel remains blocked. The synthetic alert has an automatic expiry so it
resolves promptly (`send_resolved: true`).

### Log rotation, retention, and secret-free scan

Production rotation is configured in Compose as `json-file` `max-size: 10m`,
`max-file: 5` (local `max-file: 3`); check Docker log sizes/disk metrics and do
not disable rotation. Run `scan-logs.sh` as above after owner approval. If it
fails, treat logs as potentially secret-bearing: do not paste matching lines
into tickets/chat/reports; rotate/revoke affected credentials under owner
approval, remove/rotate the log files through approved host operations, and
fix the code path with the owning bot. The WS5 redaction decision is: raw auth
session IDs are never logged; durable audit tables remain separate protected
records; metrics are aggregate only.
