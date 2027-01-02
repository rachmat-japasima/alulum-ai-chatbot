# Production Observability — WS5/WS6 (Gate 6)

**Status: NOT APPLIED / Gate 6 remains CLOSED and NOT APPROVED.** This is
reviewable configuration and runbook material only. Deploying it, configuring a
real Email SMTP alert receiver, sending a live test alert, or using the WS6
dead-letter CLI against production requires separate owner approval. No
production host, owner stack, DNS/TLS, or secret was accessed in creating this
document.

## Architecture and exposure

The production Compose addendum (`deployments/production/docker-compose.yml`)
runs four additional internal-only, digest-pinned services. All four are on the
internal `backend` network, publish no host ports, use the shared
`x-prod-logging` json-file rotation (`max-size: 10m`, `max-file: 5`), and have
no `build:` context. A dedicated non-internal `egress` bridge is attached to
`alertmanager` (outbound SMTP) and `blackbox-exporter` (host-gateway TLS probe
path); `api` and `knowledge-worker` join `egress` for R2 knowledge object
storage, and `knowledge-embedding-worker` joins `egress` for provider
embedding calls when enabled (see `README.md`); `backend` stays `internal:
true`. Postgres, Redis, `migrate`, `auth-migrate`, `whatsapp-worker`,
ADK/agent-runtime, WAHA, Prometheus, and node-exporter are not on `egress`:

| Service | Image variable | Networks | Internal endpoint | Storage |
|---|---|---|---|---|
| `prometheus` | `PROMETHEUS_IMAGE` | `backend` | `prometheus:9090` | ephemeral container filesystem; retention `15d` while running |
| `alertmanager` | `ALERTMANAGER_IMAGE` | `backend`, `egress` | `alertmanager:9093` | ephemeral container filesystem (in-memory/container state) |
| `node-exporter` | `NODE_EXPORTER_IMAGE` | `backend` | `node-exporter:9100` | read-only host bind mounts `/proc`, `/sys`, `/`, and `./observability/textfile` (mounted at `/textfile`, outside the read-only `/host` root mount) |
| `blackbox-exporter` | `BLACKBOX_EXPORTER_IMAGE` | `backend`, `egress` | `blackbox-exporter:9115` | ephemeral container filesystem |

Prometheus and Alertmanager do not add named volumes, so they are **not** part
of the WS2 backup scope; losing their ephemeral state on recreate loses only
local metric history/silences, not application data. The host
`./observability/textfile` directory is created mode `0755` (readable/traversable
by the node-exporter uid `65534`/gid `65534`) and mounted read-only into
node-exporter. WS5 backup metrics are written atomically there by the root
backup wrapper/hook with final file mode `0644` (root-owned, not writable by
node-exporter; only safe aggregate labels/timestamps, no secrets or backup
data). node-exporter exposes them through
`--collector.textfile.directory=/textfile`. The textfile bind target is `/textfile`, a sibling of `/host` rather than a nested mount under the read-only `/host` root bind, so node-exporter can initialize without EROFS.

`node-exporter` runs with `pid: host` and read-only root/proc/sys mounts for
host CPU, memory, filesystem, and container metrics. It has no host port.
`blackbox-exporter` is on `backend` for internal readiness/API/web/ADK probes
and on `egress` for the host-gateway route. Its TLS probe target is
`https://proxy:443` with `server_name=PRODUCTION_HOSTNAME`; `proxy` is mapped
to `host-gateway` in that container only (`extra_hosts: proxy:host-gateway`).
An internal-only bridge cannot reliably reach that host-gateway (verified as a
disposable negative control); the non-internal `egress` membership gives it
the outbound route without joining the public `edge` network or publishing a
monitor port. Disposable dual-network verification reached both the host
published port and the internal service alias. If the host firewall or Docker
host routing blocks `egress` to the published `443` port, the TLS probe fails
closed and `AlulumTlsProbeFailed` fires; do not broaden observability to `edge`
without owner/security review.

API and ADK use their existing private HTTP ports for `/internal/metrics`
(API `:8080`, ADK `:8081`). Both endpoints require a service Bearer token
(API `AGENT_GO_INTERNAL_TOKEN`, ADK `AGENT_INTERNAL_TOKEN` mapped from the
Compose `AGENT_RUNTIME_SERVICE_TOKEN`); Prometheus renders its scrape config
from the container environment with those two tokens into a mode-`600`
`/tmp/prometheus.yml` before starting, so tokens stay out of git and the static
template. The three workers get `METRICS_ADDR: ":9090"` in Compose and expose
`/internal/metrics` on that port inside `backend` without application auth
(never publish those ports). No observability endpoint is published by Caddy;
Caddy still returns `404` for `/internal` and `/internal/*` at the public edge.

## Alert delivery: owner-supplied Email SMTP inputs

Owner decision `e5556` selects native Alertmanager Email SMTP delivery to owner
on-call **Rachmat**. All values below are intentionally absent from git and this
task; the owner supplies them in the root-only runtime env (`.env.example`
holds placeholders only). Artifact, report, log, and build output must never
print the SMTP credentials, recipient address, or rendered config.

| Input | Format / expectation (values absent) |
|---|---|
| `ALERT_ONCALL_NAME` | Simple `[A-Za-z0-9._-]` slug; owner on-call is `Rachmat`. Used in receiver/routing name `owner-email-<name>`. |
| `ALERT_SMTP_HOST` | Must be `smtp.gmail.com` for Alertmanager native SMTP; validation rejects other hosts. The permanent auth email relay uses the Resend HTTPS API separately (see `README.md`). |
| `ALERT_SMTP_PORT` | Must be `587` (STARTTLS) for Alertmanager; validation rejects other ports (implicit TLS/465 is unsupported). |
| `ALERT_SMTP_FROM` | Bare sender email address (`name@domain`, no display name). |
| `ALERT_SMTP_TO` | Bare recipient email address for Rachmat/on-call inbox (`name@domain`). |
| `ALERT_SMTP_USERNAME` | Alertmanager SMTP auth username; root-only runtime env, no whitespace, double quote, backslash, or dollar sign (`$` rejected because Compose env interpolation can alter it). |
| `ALERT_SMTP_PASSWORD` | Alertmanager SMTP auth password/app secret; root-only runtime env, no whitespace, double quote, backslash, or dollar sign (`$` rejected because Compose env interpolation can alter it). Never print, commit, or log. |
| `ALERT_SMTP_REQUIRE_TLS` | Must be exactly `true`. STARTTLS is required; certificate validation remains enabled (`tls_config.insecure_skip_verify: false`). |

TLS is fail-closed: `render-template.sh` and `production-common.sh` reject
missing, placeholder, malformed, non-`true` TLS, dollar signs in SMTP auth
values, or insecure configurations; there is no plaintext SMTP fallback. A
STARTTLS relay such as port `587` is required; implicit-TLS/SMTPS (for example
port `465`) is not supported. Certificate validation must never be disabled.

- Image digests: `PROMETHEUS_IMAGE`, `ALERTMANAGER_IMAGE`,
  `NODE_EXPORTER_IMAGE`, `BLACKBOX_EXPORTER_IMAGE` — owner-pinned immutable
  digests. Suggested upstream references (for owner to pin digests) are
  `prom/prometheus:v3.5.0`, `prom/alertmanager:v0.28.1`,
  `prom/node-exporter:v1.9.1`, `prom/blackbox-exporter:v0.27.0`.
- Owner approval is required for activation, for the one synthetic alert
  delivery test (`CONFIRM_ALERT_TEST=1`), and for any production log scan or
  incident action. The owner must confirm actual receipt in the configured
  Rachmat/on-call inbox; the script can only verify Alertmanager acceptance and
  an observed email-integration notification attempt whose failed counter
  stays unchanged through a post-attempt settle window. Alertmanager counters
  do not prove delivery or receipt; the owner confirms the inbox.

**Failure and rollback:** if any SMTP input is missing/placeholder/insecure,
the alert-acceptance/email-attempt path fails, or the email failed counter
increases during the post-attempt settle window, keep Gate 6 CLOSED, do not
activate the alert path, and fix the root-only runtime env. Do not retry with
a second synthetic alert; capture only sanitized failure evidence (generic
reason and aggregate counter status, never labels, addresses, credentials, or
raw errors). To roll back a bad
SMTP configuration, restore the previous owner-approved root-only env values and
recreate/restart Alertmanager through the normal owner-approved production
procedure; Alertmanager has ephemeral container storage, so there is no volume
or data migration. Never print credentials while diagnosing. If the owner later
selects another receiver, replace the `email_configs` block in
`observability/alertmanager.yml.tmpl` in a reviewed change; routing, grouping,
and inhibition stay unchanged. Never add receiver credentials to templates.

## Configuration as code and validation

Files under `deployments/production/observability/`:

- `prometheus.yml` — scrape jobs (`api_metrics`, `agent_runtime_metrics`,
  `knowledge_worker_metrics`, `embedding_worker_metrics`,
  `knowledge_ocr_worker_metrics`, `whatsapp_worker_metrics`, `node_exporter`, `blackbox_exporter`,
  `prometheus`, `alertmanager`), blackbox readiness/TLS probe jobs, rule file
  `/etc/prometheus/alerts.yml`, and `alertmanagers: alertmanager:9093`.
  `api_metrics` and `agent_runtime_metrics` carry bearer `authorization`
  credentials (`AGENT_GO_INTERNAL_TOKEN` and `AGENT_RUNTIME_SERVICE_TOKEN`
  respectively); worker scrape jobs remain unauthenticated. Prometheus renders
  this template to `/tmp/prometheus.yml` at container start via
  `render-template.sh`.
- `alerts.yml` — all accepted alert classes/thresholds below; annotations point
  to runbooks in this file and never include secrets/message content.
- `blackbox.yml.tmpl` — `http_ready` (expects `200`) and `https_tls` (SNI from
  `PRODUCTION_HOSTNAME`, certificate verification enabled, status 200/301/302/
  307/308 accepted).
- `alertmanager.yml.tmpl` — native `email_configs` receiver named
  `owner-email-<ALERT_ONCALL_NAME>` with `to`, `from`, `smarthost`,
  `auth_username`, `auth_password`, `require_tls: true`,
  `tls_config.insecure_skip_verify: false`, and `send_resolved: true`.
  `group_wait: 30s`, `group_interval: 5m`, repeat `4h` (`1h` for critical),
  grouping by `alertname/service/severity`, and critical→warning inhibition for
  paired rules sharing the same `inhibit_group` and `instance` labels remain
  unchanged. Paired rules cover `root_disk` (root disk warning/critical),
  `host_memory` (memory warning/critical), `public_tls` (TLS probe failure,
  expiry warning/critical), `scrape_target` (generic target down vs
  API/ADK/worker targets), `agent_runtime_ready` (ADK ready/config/engine),
  `waha_status` (WAHA unavailable/stale/observed threshold), and `api_monitoring`
  (API monitoring unavailable/PostgreSQL unavailable).
- `render-template.sh` — POSIX shell renderer. Reads template placeholders and
  values from the container environment (`ENVIRON`), validates SMTP
  host/port/from/to/username/password and service-token formats, requires
  `ALERT_SMTP_REQUIRE_TLS=true`, rejects missing/placeholder/unsafe values and
  on-call/hostname/email formats, writes mode `600` only under `/tmp` with
  `umask 077`, and `exec`s the daemon. Values are never printed or passed in
  argv; templates stay in git without secrets.
- `scripts/observability/` — backup hook/wrapper/metrics library, log scanner,
  selftest, and owner-approved alert delivery test.

Run the static validation locally from the repository root (dummy values and
container-local validators only; no network/production contact):

```bash
bash scripts/deploy/validate-production.sh
```

That script validates production Compose shape/digests/internal and egress
network bounds, renders templates with dummy values into a mode-700 temporary
directory, runs
`promtool check config` and `promtool check rules`, `amtool check-config`, and
`blackbox_exporter --config.file=... --config.check` using pinned local images
with `--network none`. Manual equivalent checks:

```bash
# Render templates with dummy values (output stays in a mode-700 temp dir).
tmp=$(mktemp -d) && chmod 700 "$tmp"
env ALERT_ONCALL_NAME=owner-oncall-dummy \
  ALERT_SMTP_HOST=smtp.gmail.com ALERT_SMTP_PORT=587 \
  ALERT_SMTP_FROM=alerts@dummy.invalid ALERT_SMTP_TO=oncall@dummy.invalid \
  ALERT_SMTP_USERNAME=dummy-user ALERT_SMTP_PASSWORD=dummy-pass-not-real \
  ALERT_SMTP_REQUIRE_TLS=true \
  sh deployments/production/observability/render-template.sh \
  deployments/production/observability/alertmanager.yml.tmpl "$tmp/alertmanager.yml" \
  __ALERT_ONCALL_NAME__ ALERT_ONCALL_NAME \
  __ALERT_SMTP_HOST__ ALERT_SMTP_HOST __ALERT_SMTP_PORT__ ALERT_SMTP_PORT \
  __ALERT_SMTP_FROM__ ALERT_SMTP_FROM __ALERT_SMTP_TO__ ALERT_SMTP_TO \
  __ALERT_SMTP_USERNAME__ ALERT_SMTP_USERNAME \
  __ALERT_SMTP_PASSWORD__ ALERT_SMTP_PASSWORD \
  __ALERT_SMTP_REQUIRE_TLS__ ALERT_SMTP_REQUIRE_TLS -- /bin/true
env PRODUCTION_HOSTNAME=app.dummy.invalid \
  sh deployments/production/observability/render-template.sh \
  deployments/production/observability/blackbox.yml.tmpl "$tmp/blackbox.yml" \
  __PRODUCTION_HOSTNAME__ PRODUCTION_HOSTNAME -- /bin/true
cp deployments/production/observability/alerts.yml "$tmp/alerts.yml"
env AGENT_GO_INTERNAL_TOKEN=dummy-go-internal \
  AGENT_RUNTIME_SERVICE_TOKEN=dummy-runtime-service \
  sh deployments/production/observability/render-template.sh \
  deployments/production/observability/prometheus.yml "$tmp/prometheus.yml" \
  __AGENT_GO_INTERNAL_TOKEN__ AGENT_GO_INTERNAL_TOKEN \
  __AGENT_RUNTIME_SERVICE_TOKEN__ AGENT_RUNTIME_SERVICE_TOKEN -- /bin/true
chmod 755 "$tmp" && chmod 644 "$tmp/alerts.yml" "$tmp/prometheus.yml" "$tmp/alertmanager.yml" "$tmp/blackbox.yml"
docker run --rm --network none -v "$tmp:/etc/prometheus:ro" \
  --entrypoint /bin/promtool prom/prometheus:v3.5.0 check config /etc/prometheus/prometheus.yml
docker run --rm --network none -v "$tmp:/config:ro" --entrypoint /bin/amtool \
  prom/alertmanager:v0.28.1 check-config /config/alertmanager.yml
docker run --rm --network none -v "$tmp:/config:ro" --entrypoint /bin/blackbox_exporter \
  prom/blackbox-exporter:v0.27.0 --config.file=/config/blackbox.yml --config.check
rm -rf "$tmp"
```

Never pass real SMTP credentials, recipient addresses, or other secrets in shell
command text in production; use the root-only runtime env and `environment:`.

## Metrics and correlation contract

Internal metric endpoints are private and require the backend network; they are
not a public API and must never expose secrets, message content, prompts, or
raw auth session IDs.

API `/internal/metrics` (port 8080) exports the D5 + WS6 contract including:
`alulum_monitoring_up`, `alulum_postgres_up`, `alulum_redis_up`,
`alulum_waha_configured`, `alulum_waha_ok`, `alulum_waha_stale`,
`alulum_waha_observed_timestamp_seconds`, `alulum_waha_stale_after_seconds`,
`alulum_inbound_jobs{status}`/`alulum_inbound_dead_lettered`/
`alulum_inbound_dead_lettered_24h`/`alulum_inbound_expired_leases`/
`alulum_inbound_oldest_queued_age_seconds`/
`alulum_inbound_oldest_dead_letter_age_seconds`,
`alulum_outbox_jobs{status}`/`alulum_outbox_dead_lettered`/
`alulum_outbox_dead_lettered_24h`/`alulum_outbox_expired_leases`/
`alulum_outbox_oldest_pending_age_seconds`/
`alulum_outbox_oldest_dead_letter_age_seconds`,
`alulum_agent_runs{status}`/`alulum_agent_runs_failed_24h`/
`alulum_agent_runs_timed_out_24h`/`alulum_agent_runs_oldest_active_age_seconds`,
`alulum_knowledge_attention_count`/`alulum_knowledge_oldest_attention_age_seconds`,
and `alulum_embedding_enabled` (reports the configured
`KNOWLEDGE_EMBEDDING_ENABLED` flag: default `false` keeps FTS-only retrieval,
while an owner-approved activation sets `true` with provider credentials only
on `api` and `knowledge-embedding-worker`; evaluation-live and verifier remain
disabled in production), plus `alulum_knowledge_ocr_enabled` (gauge `0`/`1` from
`KNOWLEDGE_OCR_ENABLED`, no labels; always emitted by API `/internal/metrics`
even if the monitoring snapshot is unavailable, mirroring
`alulum_embedding_enabled`). `alulum_knowledge_ocr_enabled` gates the OCR
target-down alert across the `api_metrics` and `knowledge_ocr_worker_metrics`
jobs.

The API monitoring contract is 37 series total: 30 WS6/WS5 series plus the
seven monitoring-health series `alulum_monitoring_status{status=ok|degraded|partial}`
and `alulum_component_up{component=queues_inbound|queues_outbox|agent_runs|knowledge_attention}`.
WS6 dead-letter gauges (additive):

- `alulum_inbound_dead_lettered` / `alulum_outbox_dead_lettered` — current
  unresolved rows with `status='dead_lettered'`, independent of the 24h window
  (primary signal).
- `alulum_inbound_oldest_dead_letter_age_seconds` /
  `alulum_outbox_oldest_dead_letter_age_seconds` — `now() - min(updated_at)`
  over current dead-lettered rows; metric value `0` when none exist (primary
  signal alongside current count).
- `alulum_inbound_dead_lettered_24h` / `alulum_outbox_dead_lettered_24h` —
  currently-unresolved `status='dead_lettered'` rows whose `updated_at` is
  within the last 24 hours. This is a 24h window count, NOT event history or a
  flow counter: requeueing a row removes it from this count immediately.
- Monitoring snapshot additive JSON fields:
  `components.queues.inbound.counts.dead_lettered`,
  `components.queues.outbox.counts.dead_lettered`,
  `components.queues.inbound.oldest_dead_letter_age_seconds`,
  `components.queues.outbox.oldest_dead_letter_age_seconds` (`null` when no
  dead-lettered row). Any current unresolved dead-letter row keeps the queue
  component `degraded`, including rows older than 24h after they drop out of
  the 24h window count. Once no unresolved row remains, current count, oldest
  age, and 24h-window count are all `0` and the component can return non-degraded
  (assuming no other queue breach).

Agent-run `alulum_agent_runs_failed_24h` and `alulum_agent_runs_timed_out_24h`
(and snapshot `components.agent_runs.last_24h.failed`/`timed_out`) count only
unresolved terminal failures completed within the last 24 hours. A failed or
timed-out run is excluded when a later completed run exists in the same
conversation for the same non-null/non-zero `trigger_message_id`, or when a
later completed run references it via `retry_of_run_id`. Superseded failures no
longer keep `agent_runs` degraded or fire `AlulumAgentRunsFailed24h`; unresolved
failures/timeouts still do. Completed, cancelled, queued, running, and
oldest-active semantics and all metric/snapshot names and shapes are unchanged.
No agent-run history is deleted or mutated; the aggregate resolves supersession
at snapshot time.

ADK `/internal/metrics` (port 8081) exports
`alulum_agent_runtime_ready`, `alulum_agent_runtime_config_ready`, and
`alulum_agent_runtime_engine_ready`.

Worker `/internal/metrics` (port 9090 via `METRICS_ADDR: ":9090"`) exports
`alulum_worker_enabled{worker}`, `alulum_worker_last_success_timestamp_seconds`,
`alulum_worker_cycles_total`, `alulum_worker_errors_total`, and
`alulum_worker_last_batch_items` for `knowledge-worker`,
`knowledge-embedding-worker` (enabled by `KNOWLEDGE_EMBEDDING_ENABLED`; default
false), `knowledge-ocr-worker` (opt-in `ocr` profile; disabled by default),
`whatsapp-worker-inbound`, and `whatsapp-worker-outbox`.

Knowledge OCR/PDF metadata-only metrics (no document, user, extracted-text, or
provider-body labels): `alulum_knowledge_ocr_jobs_total{result}`,
`alulum_knowledge_ocr_job_duration_seconds`,
`alulum_knowledge_ocr_pages_total{result}`,
`alulum_knowledge_ocr_requests_total{result}` (results include `tier_mismatch`
and `cost_limit`), `alulum_knowledge_ocr_request_duration_seconds`,
`alulum_knowledge_ocr_billed_pages_total`,
`alulum_knowledge_ocr_inflight_requests`,
`alulum_knowledge_ocr_queue_age_seconds`,
`alulum_knowledge_ocr_queue_depth`,
`alulum_knowledge_ocr_tokens_total{direction="input|cached_input|output"}`,
`alulum_knowledge_ocr_energy_joules_total`,
`alulum_knowledge_ocr_estimated_cost_usd_total`,
`alulum_knowledge_ocr_cost_cap_usd`,
`alulum_knowledge_ocr_cost_cap_exceeded`,
`alulum_knowledge_ocr_uncertain_cost_usd`,
`alulum_knowledge_ocr_uncertain_requests_total`, and
`alulum_knowledge_ocr_tier_mismatch_total`. The `knowledge_ocr_worker_metrics` scrape is
unauthenticated on backend only; the worker starts only with the opt-in `ocr`
profile after Gate 6 activation, so its target is absent while
`KNOWLEDGE_OCR_ENABLED=false`. `AlulumKnowledgeOcrWorkerTargetDown` joins that
target's `up` state with the API `alulum_knowledge_ocr_enabled` guardrail, so an
enabled worker that cannot be scraped alerts while a disabled profile stays
silent.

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
| Scrape targets | `AlulumScrapeTargetDown`, `AlulumApiOrAdkScrapeDown`, `AlulumWorkerTargetDown` | target `up == 0` for `2m`/`5m`; OCR enabled guardrail + `knowledge_ocr_worker_metrics` target down for `5m` (`AlulumKnowledgeOcrWorkerTargetDown`) | warning / critical / warning |
| Worker loop stalled / errors | `AlulumWorkerLoopStalled`, `AlulumWorkerErrorsIncreasing` | no success timestamp progress `>600s` while enabled for `5m`; errors rate `>0` over `15m` for `10m` | critical / warning |
| Knowledge OCR | `AlulumKnowledgeOcrWorkerTargetDown`, `AlulumKnowledgeOcrWorkerLoopStalled`, `AlulumKnowledgeOcrQueueAgeHigh`, `AlulumKnowledgeOcrJobFailures`, `AlulumKnowledgeOcrProviderErrors`, `AlulumKnowledgeOcrTierMismatch`, `AlulumKnowledgeOcrCostCapReached`, `AlulumKnowledgeOcrEstimatedCostHigh`, `AlulumKnowledgeOcrUncertainBilling` | API guardrail `alulum_knowledge_ocr_enabled == 1` and OCR scrape target down for `5m`; OCR worker last success `>300s` when enabled; queue age `>600s`; failed jobs/provider errors (including `tier_mismatch`/`cost_limit`) in `15m`; tier mismatch/uncertain billing after `1m`; cost cap reached; owner cost alert threshold `$8.00` after `5m` | warning / critical / warning; metadata-only labels |
| Dead letters / leases / queue age | `AlulumInboundDeadLetters`, `AlulumOutboxDeadLetters`, `AlulumInboundDeadLetters24h`, `AlulumOutboxDeadLetters24h`, `AlulumInboundDeadLetterAgeHigh`, `AlulumOutboxDeadLetterAgeHigh`, `AlulumInboundExpiredLeases`, `AlulumOutboxExpiredLeases`, `AlulumInboundQueueAgeHigh`, `AlulumOutboxPendingAgeHigh`, `AlulumAgentRunActiveAgeHigh` | current unresolved dead-letter count `>0` for `5m` (primary; does not expire after 24h); 24h-window unresolved dead-letter count (rows updated within last 24h) `>0` for `5m` (secondary warning; requeue removes row immediately); oldest dead-letter age `>3600s` (1h) for `5m`; expired leases `>0` for `5m`; oldest inbound/outbox pending age `>300s` for `5m`; active agent run `>900s` for `5m` | critical / critical / warning / warning / warning / warning / critical / critical / warning / warning / warning |
| Agent/knowledge health | `AlulumAgentRunsFailed24h`, `AlulumKnowledgeAttentionItems` | unresolved failures/timeouts `>0` for `10m`; attention count `>0` for `15m` | warning / warning |
| Backup failure / RPO | `AlulumBackupFailed`, `AlulumBackupSuccessStale`, `AlulumBackupSuccessMetricMissing` | `alulum_backup_failed == 1` for `1m`; last success older than `28h` (`100800s`, RPO target `<=24h`) for `5m`; metric absent for `10m` | critical each |
| Disk / RAM | `AlulumRootDiskSpaceLow`, `AlulumRootDiskSpaceCritical`, `AlulumMemoryAvailableLow`, `AlulumMemoryAvailableCritical` | root avail `<15%`/`<5%`; memory avail `<15%`/`<8%` | warning/critical pairs |
| TLS probe / expiry | `AlulumTlsProbeFailed`, `AlulumTlsCertificateExpiryWarning`, `AlulumTlsCertificateExpiryCritical` | public TLS probe failed for `5m`; earliest cert expiry `<21d` for `30m`; `<7d` for `15m` | critical / warning / critical |
| WAHA | `AlulumWahaUnavailable`, `AlulumWahaStale` | configured + `waha_ok ==0` for `5m`; configured + `waha_stale ==1` (120s default threshold) for `5m` | critical / warning |

Note: the worker-stalled and worker-error rules are gated by
`alulum_worker_enabled == 1`; `knowledge-embedding-worker` therefore does not
alert while `KNOWLEDGE_EMBEDDING_ENABLED=false` (the production default,
FTS-only). When an owner-approved activation sets the flag `true`, the worker
reports enabled and its loop/error alerts apply. Provider credentials and base
URLs are injected only into `api` and `knowledge-embedding-worker`; evaluation
live mode and the verifier stay disabled in production.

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

WS2 `scripts/backup/backup.sh` and its encrypted R2 backup/retention logic are
in `scripts/backup/` (R2-2 branch contract); this WS5 layer adds only the
metric wrapper/hook without changing backup/restore behavior:

- Set `BACKUP_FAILURE_HOOK=/owner/production/dir/scripts/observability/backup-failure-hook.sh`
  in the root-only backup env (alongside the separate private R2 backup
  bucket/prefix config and bounded `BACKUP_STAGING_DIR`). Its contract matches
  WS2: `backup-failure-hook.sh <operation> <run_id> <step> <exit_code>`. A
  successful backup writes `backup_verified=1 offsite_verified=1 r2_verified=1`
  and cleans local staging; metrics must not include R2 endpoint/bucket/key
  values.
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
2. Verify PostgreSQL and `METRICS_ADDR`; for knowledge storage check the
   configured storage profile (`r2`: private bucket/prefix readiness via
   read-only HEAD and no local `knowledgedata` mount; `fs`: writable local root
   with UID/GID `65532` volume access). `alulum_embedding_enabled` reports
   the configured `KNOWLEDGE_EMBEDDING_ENABLED` flag; default `false` keeps
   FTS-only retrieval and the embedding worker idle. When an owner-approved
   activation sets it `true`, verify the embedding worker can reach its
   providers through the non-internal `egress` network and that its loop/errors
   recover; evaluation-live and verifier remain disabled in production.
3. Restart only the affected worker through approved Compose operations after
   capturing safe evidence; verify cycles/last-success timestamp advances and
   queue ages return below thresholds. No bulk requeue.

### Knowledge OCR queue and provider alerts

The OCR worker exposes only metadata counters/gauges on `/internal/metrics`
(`METRICS_ADDR=:9090`), scraped by `knowledge_ocr_worker_metrics`.
`AlulumKnowledgeOcrWorkerTargetDown` fires when the API guardrail
`alulum_knowledge_ocr_enabled == 1` and
`up{job="knowledge_ocr_worker_metrics"} == 0` for 5m, covering an enabled
worker that is stopped, unhealthy, or otherwise unscrapable. The target is
intentionally excluded from generic scrape-target rules so a disabled profile
does not alert; `AlulumKnowledgeOcrWorkerLoopStalled` covers a scrapable worker
that is enabled but not completing cycles. `AlulumKnowledgeOcrWorkerLoopStalled`
fires only when `alulum_worker_enabled{worker="knowledge-ocr-worker"} == 1` and
last success is older than 5m; neither rule fires while
`KNOWLEDGE_OCR_ENABLED=false` (profile not started). `AlulumKnowledgeOcrQueueAgeHigh` warns when
`alulum_knowledge_ocr_queue_age_seconds > 600`. `AlulumKnowledgeOcrJobFailures`
and `AlulumKnowledgeOcrProviderErrors` count safe result labels only
(`succeeded|failed|cancelled`, `success|timeout|rate_limited|auth|upstream|
invalid|blocked|tier_mismatch|cost_limit`) — never document bytes, extracted
text, prompts, provider responses, or per-user labels. Inspect safe failure
codes and queue counts; never paste document content into incident notes.

### Knowledge OCR cost, tier, and operator recovery

Neuralwatt OCR uses a shared non-secret policy (`KNOWLEDGE_OCR_PROVIDER=neuralwatt`,
`KNOWLEDGE_OCR_SERVICE_TIER=flex-35`, `KNOWLEDGE_OCR_PAGE_TIMEOUT=6m`,
`KNOWLEDGE_OCR_JOB_TIMEOUT=60m`) on API + `knowledge-ocr-worker`; the provider
key (same protected-host value as `NEURALWATT_API_KEY` when activated), base
URL, model `deepseek-v4.1-flash-flex`, rate card, and caps stay worker-only.
`KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD=10.00` is enforced over a UTC calendar
month (`[month_start_utc, next_month_start_utc)`); standard rates are input
`$0.15`, cached input `$0.015`, output `$0.60` per 1M tokens, multiplied once by
`KNOWLEDGE_OCR_FLEX_MULTIPLIER=0.65`, per-page reservation floor `$0.01`, and
cost alert threshold `$8.00`. The owner-confirmed energy rate is
`KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00` USD/kWh; blank, zero, negative, or
non-finite values fail validation closed.

Metrics are metadata-only (no document/user/model/secret labels):
`alulum_knowledge_ocr_tokens_total{direction="input|cached_input|output"}`,
`alulum_knowledge_ocr_energy_joules_total`,
`alulum_knowledge_ocr_estimated_cost_usd_total`,
`alulum_knowledge_ocr_cost_cap_usd`, `alulum_knowledge_ocr_cost_cap_exceeded`,
`alulum_knowledge_ocr_uncertain_cost_usd`,
`alulum_knowledge_ocr_uncertain_requests_total`, and
`alulum_knowledge_ocr_tier_mismatch_total`. The estimated-cost counter is
process-lifetime and is an estimate, not a bill; the immutable ledger and
provider dashboard remain billing/reconciliation truth. Dashboard queries
(metadata only):

```promql
sum(alulum_knowledge_ocr_estimated_cost_usd_total)
max(alulum_knowledge_ocr_cost_cap_exceeded)
max(alulum_knowledge_ocr_uncertain_cost_usd)
increase(alulum_knowledge_ocr_tier_mismatch_total[15m])
sum(increase(alulum_knowledge_ocr_requests_total{result=~"tier_mismatch|cost_limit|timeout|rate_limited|auth|upstream|invalid|blocked"}[15m]))
```

Alerts:
- `AlulumKnowledgeOcrTierMismatch` fires for any tier/model mismatch in the
  last 15m; responses fail closed with `OCR_TIER_MISMATCH`, no text is stored,
  and the standard-rate worst-case ledger reservation is reconciled against
  provider usage.
- `AlulumKnowledgeOcrCostCapReached` fires when `cost_limit` requests or
  `cost_cap_exceeded == 1`; no provider request is sent while blocked. Raise
  `KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD` only with owner approval, or wait for the
  next UTC calendar month.
- `AlulumKnowledgeOcrEstimatedCostHigh` fires when the process-lifetime
  estimated counter exceeds the owner alert threshold `$8.00` (of the `$10.00`
  monthly cap). Reconcile the UTC-month ledger sum and provider dashboard; it
  is not proof of billed spend.
- `AlulumKnowledgeOcrUncertainBilling` fires when uncertain cost/requests are
  present. Ambiguous timeout/disconnect/unparseable/tier-mismatch reservations
  hold cap headroom; do not auto-retry or submit a duplicate. Reconcile
  against provider usage before manual reprocess.

Operator recovery for hidden-CTA failures (m5): user-facing `Proses ulang` stays
hidden for `OCR_TIER_MISMATCH` and `OCR_COST_LIMIT` across all UI triggers; use
the existing authenticated `POST
/api/v1/knowledge/documents/{id}/versions/{version_id}/reprocess` with JSON
`{"expected_revision": <current>}` and the existing `knowledge.create`
permission for the version's education unit (operator/staff session; no service
token bypass or direct DB mutation). Before reprocess: for `OCR_TIER_MISMATCH`
repair worker-only tier/model/provider/rate config and restart the opt-in OCR
worker, verify the mismatch cleared, and reconcile the standard-rate reservation;
for `OCR_COST_LIMIT` identify whether the UTC monthly cap was reached, fix
rate-card/reservation config, restore/verify migration `000018` and ledger
availability/readability, or reconcile uncertain reservations per owner/Rig.
Reprocess records audit `knowledge.version.reprocess`, enqueues a new job and
new attempt IDs, and retains prior failed job/ledger history immutable; if the
block remains, it fails closed with zero provider calls. Never edit/delete old
ledger rows. Ledger rows are metadata-only, immutable, retained at least 24
months, no cascade delete, and are not purged while reconciliation/uncertain
rows are open; nullable `job_id`/`version_id` may remain as orphans until
retention expiry.

Rollback drill for OCR activation: set `KNOWLEDGE_OCR_ENABLED=false`, stop/remove
the opt-in `ocr` profile, keep Neuralwatt-aware API/web/BFF builds live while
stored Neuralwatt rows exist, and leave ledger rows for reconciliation. Uploads
then fail with `UNSUPPORTED_FILE_TYPE`/HTTP 415 and any queued OCR job fails
`OCR_DISABLED` without deleting data. Full release rollback from schema 18 to 16
requires clean schema, zero OCR jobs, and zero ledger rows (see
`MIGRATION-000018-OCR-LEDGER.md`); migrate down refuses non-empty ledger rows.
Do not roll back to pre-Neuralwatt consumers while Neuralwatt metadata may be
read. Provider spelling/labels: `Neuralwatt`; extractor label
`OCR · Neuralwatt (DeepSeek V4.1 Flash)`; metadata display
`DeepSeek V4.1 Flash Flex (deepseek-v4.1-flash-flex)`; UI cost label
`Estimasi biaya (bukan tagihan)` (estimate, not billed truth).

### Dead-letter triage

The WS6 operator CLI is baked into the API image at `/app/dead-letter`. It runs
database queries only (requires the API service `DATABASE_URL`; no
WAHA/provider/email/ADK calls), performs no message send, and is not exposed on
any port. Every real requeue targets exactly one explicit UUID; there is no
bulk/range/all/filter requeue flag. Never manually edit queue rows, bulk requeue,
or auto-requeue. Never print payloads, recipients, message content, lease
owners, free-form legacy errors, credentials, or tokens. Gate 4/5/6 remain
closed: production use requires owner approval under the incident/change policy.

Run all commands from the production deploy directory against the active
release manifest via a private temporary merged env (the same merge pattern as
the deploy scripts; never print env values):

```bash
export PRODUCTION_DEPLOY_DIR=/owner/production/dir
export PRODUCTION_ENV_FILE=/owner/production/dir/production.env
umask 077
DEAD_LETTER_WORK="$(mktemp -d "$PRODUCTION_DEPLOY_DIR/releases/.dead-letter.XXXXXX")"
chmod 700 "$DEAD_LETTER_WORK"
trap 'rm -rf -- "$DEAD_LETTER_WORK"' EXIT
grep -Ev '^(RELEASE_CANDIDATE_SHA|API_IMAGE|WEB_IMAGE|WEB_TOOLS_IMAGE|AGENT_RUNTIME_IMAGE)=' \
  "$PRODUCTION_ENV_FILE" > "$DEAD_LETTER_WORK/active.env"
cat "$PRODUCTION_DEPLOY_DIR/releases/current.env" >> "$DEAD_LETTER_WORK/active.env"
chmod 600 "$DEAD_LETTER_WORK/active.env"

prod_compose() {
  docker compose -f "$PRODUCTION_DEPLOY_DIR/docker-compose.yml" \
    --env-file "$DEAD_LETTER_WORK/active.env" "$@"
}
dead_letter() { prod_compose exec -T api /app/dead-letter "$@"; }
```

If the `api` container is not running, use the same active image without
dependencies: `prod_compose run --rm --no-deps --entrypoint /app/dead-letter api <args>`
(after readiness is restored). All commands are bounded/JSON and print only
redacted fields; `--limit` is 1-200 (default 50).

1. **List current dead letters** (or filter by queue/status/safe error code):

   ```bash
   dead_letter list --queue all --status dead_lettered --limit 50
   ```

   Output JSON rows expose IDs, status, attempts, timestamps,
   `education_unit_id`, normalized `last_error_code`/`skip_reason`, and safe
   policy context only: inbound `handling_mode`/`handling_revision`; outbox also
   nullable `sender_type` and nullable `agent_run_handling_revision` (linked
   agent run revision). Payload, recipient, message content, lease owner, and
   free-form error text are never emitted. For existing migration-000016
   rollback blockers use `dead_letter list --queue inbound --status skipped
   --limit 50` or `--status cancelled` on `inbound`/`outbox` (`--status` must be
   valid for both tables when `--queue all`; `skipped` requires `--queue inbound`).

2. **Inspect and classify each candidate** before any mutation; the inspect
   response has top-level `item`, `policy_context`, and
   `requeue_policy {allowed, code, reason}`. `policy_context` contains
   `handling_mode` and `handling_revision`; outbox also has nullable
   `sender_type` and nullable `agent_run_handling_revision` (linked
   `messages.agent_run_id` run revision):

   ```bash
   dead_letter inspect --queue outbox --id <uuid>
   dead_letter inspect --queue inbound --id <uuid>
   ```

   Policy (D6, fail closed):

   | Row | Condition | Decision |
   |---|---|---|
   | inbound | `dead_lettered`, conversation `handling_mode='ai'` | Allowed (`ALLOWED`) |
   | inbound | `dead_lettered`, conversation `handling_mode!='ai'` | Refused `INBOUND_HUMAN_MODE_REQUIRES_OWNER_RESOLUTION` — requeue would immediately be skipped `HUMAN_MODE` (a migration-000016 rollback blocker) |
   | inbound | `skipped` | Refused `SKIPPED_REQUIRES_OWNER_RESOLUTION` |
   | inbound/outbox | `cancelled` | Refused `CANCELLED_REQUIRES_OWNER_RESOLUTION` |
   | outbox | `dead_lettered`, error code `DELIVERY_RETRY_EXHAUSTED` or `DELIVERY_RETRYABLE`, non-agent (`sender_type!='agent'`) | Allowed (`ALLOWED`); non-agent rows (for example `admin`) are not dispatcher-fenced |
   | outbox | `dead_lettered`, retryable error, message `sender_type='agent'`, `handling_mode='ai'`, linked `agent_run_handling_revision` non-null and equal to `conversation.handling_revision` | Allowed (`ALLOWED`) |
   | outbox | `dead_lettered`, retryable error, message `sender_type='agent'`, and (`handling_mode!='ai'` OR linked `agent_run_handling_revision` is NULL OR stale/mismatched `!= handling_revision`) | Refused `OUTBOX_AGENT_FENCED_REQUIRES_OWNER_RESOLUTION` — dispatcher fencing would cancel the requeued row (rollback blocker) |
   | outbox | `dead_lettered` with `DELIVERY_AMBIGUOUS` | Refused `AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL` — fail closed; no CLI resend path; escalate to owner for dual control and manual provider-side verification before any separate resolution. Never retry, requeue, or delete. |
   | outbox | unknown/unclassified dead-letter error code | Refused `UNCLASSIFIED_OUTBOX_ERROR` — fail closed; owner/Anvil classification first |
   | any | non-`dead_lettered` (and not skipped/cancelled above) | Refused `NOT_DEAD_LETTERED` |

   Dry-run and real requeue use the same classification: a refused row makes no
   mutation and writes no audit row (real requeue re-checks state and the same
   handling-mode/revision policy context under the conversation lock before
   mutating, so a concurrent mode/revision change still refuses fail-closed).
   Never claim every dead-lettered row is requeueable: only policy-allowed
   single IDs are.

   `skipped`/`cancelled` rows, inbound human-mode dead letters, and fenced agent
   outbox dead letters are (or would become) migration-000016 rollback blockers
   (`000016_human_takeover_admin_read.down.sql` refuses down while they exist).
   Existing blockers are retained; resolution is owner-approved forward-fix or
   restore from a verified backup, with any rollback decision recorded before
   attempting `000016 down`. Human-mode/fenced refusals prevent creating new
   blockers.

3. **Dry run** with named actor and reason (validates state and
   handling-mode/revision policy only; no mutation, no audit row; refused rows
   exit non-zero with the policy code and request fields unchanged):

   ```bash
   dead_letter requeue --queue outbox --id <uuid> \
     --actor 'ops:<name>' --reason '<why>' --dry-run
   ```

4. **Requeue one row** (only after classification and owner/incident approval;
   same command without `--dry-run`; use inbound or outbox matching the row):

   ```bash
   dead_letter requeue --queue outbox --id <uuid> \
     --actor 'ops:<name>' --reason '<why>'
   ```

   Capture `audit_log_id` from the JSON result. One DB transaction locks the
   conversation then the target row, re-checks state and the same
   handling-mode/revision policy context, resets the row (inbound `queued` /
   outbox `pending`, `attempts=0`, `available_at=now()`, fencing generation
   `+1`, stale lease/error fields cleared, linked message `queued`), and inserts
   the audit row; any audit failure rolls back the whole transaction. A policy
   refusal after the lock (running/jumping from human mode, fenced revision)
   aborts without mutation or audit. The CLI does not send messages; workers
   pick the row up normally. Never put message content, secrets, or recipient
   data in `--reason`.

5. **Verify** (audit, row state, workers, metrics, component status):

   - `dead_letter inspect --queue <queue> --id <uuid>` shows `queued`/`pending`
     with `attempts` reset to 0 (before/after fields in the JSON result).
   - Audit row exists and is safe-metadata only (`whatsapp.dead_letter.requeue`,
     resource_type `whatsapp_inbound_job`/`message_outbox`, `actor_user_id`
     null, named operator in `metadata.actor`, prior status/attempts/error code):

     ```bash
     prod_compose exec -T postgres sh -c \
       'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "SELECT id, action, resource_type, resource_id, actor_user_id, metadata FROM audit_logs WHERE id = '\''<audit_log_id>'\'';"'
     ```

   - Confirm workers drain the row and no new dead-letter/expired-lease rows
     appear. Verify current count/age gauges drop (0 when none) and the queue
     component returns non-degraded in the monitoring snapshot (it stays
     `degraded` while any unresolved dead-letter row or expired lease exists,
     including rows older than 24h that have dropped out of the 24h window
     count):

     ```bash
     prod_compose exec -T api wget -q -O - http://127.0.0.1:8080/internal/metrics \
       | grep -E 'alulum_(inbound|outbox)_(dead_lettered|dead_lettered_24h|oldest_dead_letter_age_seconds|expired_leases)'
     ```

   - Record before/after counts, error classes, actor/reason, and
     `audit_log_id` in the incident record; never include message content,
     recipients, or secrets. The `_24h` gauges are 24h-window counts of
     currently-unresolved rows, not event history: requeueing removes a row
     from the 24h-window count immediately, and once no unresolved row remains
     current count, oldest age, and 24h-window count are all `0`. Rows older
     than 24h remain in current count/oldest age and keep the queue `degraded`
     while contributing `0` to the 24h-window count.

### Backup failure and restore

1. Inspect safe `alulum_backup_last_failure_info` labels, encrypted backup run
   logs/markers (never print key material, R2 endpoint/bucket/credential values,
   or backup contents), and whether the failure was local dump/archive,
   encryption, R2 upload, or remote verification. The WS2 contract fails closed:
   an unverified local file is not R2 success.
2. Fix the cause (storage/key/SSH/DNS) under owner approval, rerun the scheduled
   wrapper, and confirm `alulum_backup_failed=0`, a fresh success timestamp, and
   a remote R2 checksum-verified run with local staging cleaned.
3. If restoration is needed, follow [`BACKUP-RESTORE.md`](BACKUP-RESTORE.md):
   select a checksum-verified run, use `restore.sh --from-r2 <RUN_ID>` to
   download into a private temporary directory and verify checksums,
   restore into a clean target with ownership preserved, verify schema/counts,
   and for manifests containing `waha_sessions` pass a clean separate
   `--waha-target-dir` (existing parent; target absent/empty, non-symlink, not
   the source path), then verify its inventory/ownership, and only then perform
   an owner-approved cutover. Never restore over a live or dirty database.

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
  `https://proxy:443` with `PRODUCTION_HOSTNAME` SNI over the `egress`
  `host-gateway` path; verify `egress` attachment if it fails.
- **WAHA reconnect:** do not enable a public WAHA dashboard or log QR/session
  material. With owner approval, stop the WhatsApp worker to prevent concurrent
  sends, use the approved private/internal repair path for WAHA session status,
  verify `alulum_waha_ok`/staleness and `alulum_waha_observed_timestamp_seconds`,
  then resume the worker. Any `DELIVERY_AMBIGUOUS` outbox rows stay
  dead-lettered and are refused by `/app/dead-letter`
  (`AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL`); they require owner
  dual-control review and manual provider-side verification before any separate
  resolution. Never auto-resend them.

### Activation and synthetic alert test

Before first activation, owner supplies the SMTP inputs above, the named on-call
slug (`ALERT_ONCALL_NAME`; owner on-call Rachmat), digest-pinned observability
images, and approves the one synthetic test. The owner must set
`ALERT_SMTP_REQUIRE_TLS=true` and keep certificate validation enabled. Then run
on the production host (after deployment and only with `CONFIRM_ALERT_TEST=1`):

```bash
CONFIRM_ALERT_TEST=1 \
PRODUCTION_DEPLOY_DIR=/owner/production/dir \
PRODUCTION_ENV_FILE=/owner/production/dir/production.env \
  bash scripts/observability/test-alert.sh
```

The script rejects anything without explicit confirmation, validates the
root-only SMTP contract, submits one synthetic `Gate6AlertPathTest-*` alert
(`gate6_test=synthetic`) through Alertmanager, verifies it appears in the
Alertmanager API, and waits for an email-integration notification attempt
(`integration="email"` filtered internally, never printed). After the attempt
is observed, it re-reads metrics for a configurable post-attempt settle window
(`ALERT_TEST_SETTLE_SECONDS`, default `30`) and fails closed if the email
`alertmanager_notifications_failed_total` counter increases during that window.
A late failed-counter increment within the configured settle window cannot
produce a false PASS; set the settle window above Alertmanager's SMTP timeout
(default `30` covers the default email timeout). Owner inbox confirmation
remains the delivery proof. Unrelated integration counters are ignored. It
never prints SMTP credentials,
receiver labels, recipient addresses, rendered config, or raw errors; failures
report only sanitized generic status. The script's `PASS_ATTEMPT` output is not
delivery proof: the owner must confirm receipt of the synthetic email in the
configured Rachmat/on-call inbox and record that confirmation. If SMTP setup,
receiver config, certificate validation, the attempt, or the settle check fails,
the script exits non-zero, the alert path remains blocked, and no second
synthetic alert is sent; follow the failure and rollback steps above. The
synthetic alert has an automatic expiry so it resolves promptly
(`send_resolved: true`).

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
