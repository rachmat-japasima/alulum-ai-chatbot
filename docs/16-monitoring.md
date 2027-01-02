# 16 — Monitoring, Logging, and Operations

This document reflects the WS5/WS6 Gate 6 observability contract. **Gate 6
remains CLOSED / NOT APPROVED**: production deployment, alert delivery
configuration, activation, live test alerts, and production use of the WS6
dead-letter CLI require separate owner approval. See
[`deployments/production/OBSERVABILITY.md`](../deployments/production/OBSERVABILITY.md)
for the concrete Compose stack, configuration validation, alert catalog, runbooks,
owner inputs, and activation procedure.

## 1. Objectives

- Detect API/web/ADK readiness failures, worker stalls, queue/dead-letter growth,
  backup failure, capacity pressure, TLS expiry, and WAHA problems before users
  report them.
- Correlate a message from channel ingress through agent execution to delivery
  using `request_id`/`trace_id` without exporting sensitive content.
- Keep observability internal-only with no public monitor ports and keep
  non-authoritative dependencies (Redis) from blocking auth-first
  startup/readiness. `alertmanager` and `blackbox-exporter` get an explicit
  outbound `egress` network; `api`/`knowledge-worker` join `egress` for R2
  knowledge object storage, `knowledge-ocr-worker` joins egress only with the
  opt-in `ocr` profile, and `knowledge-embedding-worker` joins it for
  provider embedding calls when enabled (see `deployments/production/README.md`).
- Support recovery from container/VPS restart, backup failure, dirty migration,
  and prior-image rollback with owner approval.

## 2. Health endpoints (canonical)

- **Go API:** `/health/live` is process liveness; `/health/ready` requires
  PostgreSQL, exact migration schema `16`, and not-draining. Redis is not a
  readiness dependency (D11); `/health/ready` remains `200` during a Redis
  outage, and the monitoring snapshot reports partial/degraded status with
  `REDIS_UNAVAILABLE` or `REDIS_TIMEOUT`. API has no Redis `depends_on`
  startup gate.
- **Web:** `/api/health/live` is process liveness; `/api/health/ready` proxies Go
  readiness and returns `200 {"status":"ok"}` or an error/503; `/api/health` is a
  compatibility alias only and must not be used or documented as a process
  healthcheck.
- **ADK runtime:** `/health/live` and `/health/ready` are internal; readiness
  verifies required configuration and engine health without making LLM/provider
  calls. Compose healthchecks use `/health/ready`.
- **Workers (one-shot binary healthchecks, stable failure codes only):**
  `/app/knowledge-worker healthcheck` verifies configuration, writable storage
  root, and PostgreSQL `SELECT 1`; `/app/knowledge-embedding-worker healthcheck`
  verifies configuration and PostgreSQL `SELECT 1` without provider calls;
  `/app/whatsapp-worker healthcheck` verifies configuration and PostgreSQL
  `SELECT 1` without WAHA/ADK calls. `/app/knowledge-ocr-worker healthcheck`
  verifies OCR configuration/storage/PostgreSQL without provider calls and is
  present only with the opt-in `ocr` profile. The long-running `whatsapp-worker` runs a
  status heartbeat loop that probes the configured WAHA session every
  `WHATSAPP_STATUS_INTERVAL` (default `30s`, positive) over the authenticated
  `GET /api/sessions/<WAHA_SESSION>` endpoint without exposing secrets or raw
  provider bodies. Probe success updates `channels.status` and refreshes
  `updated_at` (`WORKING` -> `active`, non-`WORKING` -> `disconnected`); probe
  failures leave the row untouched so real outages age stale honestly. Existing
  `session.status` webhooks remain unchanged. Poll-loop/queue liveness is
  observed through worker logs (`*_started`, `*_stopped`, claim/scan failures)
  and, when `METRICS_ADDR` is set, an optional private worker Prometheus
  endpoint on `/internal/metrics` (empty `METRICS_ADDR` disables it; never
  started by `healthcheck` and must not be published on the host).
- **Infrastructure:** PostgreSQL healthy; Redis ping is monitored as a
  non-fatal alert and never blocks API readiness; WAHA status is observed through
  API metrics and bounded read-only probes. Do not expose detailed dependency
  diagnostics publicly.
- **Observability:** Prometheus, Alertmanager, node-exporter, and
  blackbox-exporter run on the internal `backend` network with no host ports;
  `backend` stays `internal: true`. Alertmanager (outbound SMTP) and
  blackbox-exporter (host-gateway TLS probe route) join a dedicated
  non-internal `egress` bridge, as do `api` and `knowledge-worker` for R2
  knowledge object storage and `knowledge-embedding-worker` for provider
  embedding calls; Postgres, Redis, `migrate`, `auth-migrate`,
  `whatsapp-worker`, ADK, WAHA, and node-exporter do not join `egress`, and
  blackbox does not join the public `edge` network. Caddy denies public
  `/internal` and `/internal/*`.

## 3. Structured logging and redaction

Use JSON logs with:
- `timestamp`, `level`, `service`, `environment`, `event`
- `request_id`, `trace_id`
- `conversation_id`, `execution_id`, `channel` only where safe
- `duration_ms`, `error_code` (stable codes, not raw payloads)

Never log:
- API keys, passwords, SMTP credentials/recipient addresses, webhook
  URLs/credentials, or provider tokens.
- Full authorization headers, raw session cookies, or raw auth `session_id`
  values. Auth session IDs are opaque credentials; never log them raw. Durable
  audit records/tables may store session references under their protected access
  controls and are separate from logs. Metrics are aggregate only.
- Hidden prompts, private chain-of-thought, full personal message content, or
  unredacted sensitive documents by default.

Log rotation/retention: production Compose uses `json-file` with `max-size:
10m`, `max-file: 5`; local Compose uses `max-size: 10m`, `max-file: 3`.
`scripts/observability/scan-logs.sh` scans runtime logs for secret-bearing env
values and raw `session_id`/secret patterns, fails closed, and never prints
matching lines or secrets.

## 4. Metrics (internal contract)

All metrics endpoints are private backend-network only; no external telemetry
sink or trace export is configured.

- **API `/internal/metrics` (port 8080; Bearer `AGENT_GO_INTERNAL_TOKEN`):** monitoring/PostgreSQL/Redis health,
  WAHA configured/ok/stale/observed/stale-after thresholds, inbound/outbox queue
  counts/dead-letters/expired leases/oldest age, agent run counts/failures/
  timeouts/active age, knowledge attention count/age, and
  `alulum_embedding_enabled` (reports the configured
  `KNOWLEDGE_EMBEDDING_ENABLED` flag; default `false` keeps retrieval FTS-only,
  while an owner-approved activation sets `true` with provider credentials
  only on `api` and `knowledge-embedding-worker`; evaluation-live and verifier
  remain disabled in production), and `alulum_knowledge_ocr_enabled` (gauge
  `0`/`1` from `KNOWLEDGE_OCR_ENABLED`, no labels; always emitted even when the
  monitoring snapshot is unavailable, mirroring `alulum_embedding_enabled`).
  The API monitoring contract is 37 series total: seven monitoring-health series
  (`alulum_monitoring_status{status=ok|degraded|partial}` and
  `alulum_component_up{component=queues_inbound|queues_outbox|agent_runs|knowledge_attention}`)
  plus the WS6 additive dead-letter gauges below:
  `alulum_inbound_dead_lettered`/`alulum_outbox_dead_lettered` (current
  unresolved `status='dead_lettered'` row counts, independent of the 24h
  window; primary signal) and
  `alulum_inbound_oldest_dead_letter_age_seconds`/
  `alulum_outbox_oldest_dead_letter_age_seconds` (`now() - min(updated_at)`,
  `0` when none; primary signal). Existing
  `alulum_inbound_dead_lettered_24h`/`alulum_outbox_dead_lettered_24h` are
  24h-window counts of currently-unresolved `status='dead_lettered'` rows whose
  `updated_at` is within the last 24h — NOT event history or a flow counter;
  requeueing a row removes it from this count immediately. Rows older than 24h
  stay in current count/oldest age and keep the queue `degraded` while leaving
  the 24h-window count; once no unresolved row remains, current count, oldest
  age, and 24h-window count are all `0`. Monitoring snapshot additive fields:
  `components.queues.inbound.counts.dead_lettered`,
  `components.queues.outbox.counts.dead_lettered`,
  `components.queues.inbound.oldest_dead_letter_age_seconds`, and
  `components.queues.outbox.oldest_dead_letter_age_seconds` (`null` when none).
  Agent-run `alulum_agent_runs_failed_24h`/`alulum_agent_runs_timed_out_24h`
  and snapshot `components.agent_runs.last_24h.failed`/`timed_out` count only
  unresolved terminal failures completed within the last 24 hours: a failed or
  timed-out run is excluded when a later completed run exists in the same
  conversation for the same non-null/non-zero `trigger_message_id`, or when a
  later completed run references it via `retry_of_run_id`. Superseded failures
  no longer keep `agent_runs` degraded or fire `AlulumAgentRunsFailed24h`;
  unresolved failures/timeouts still do. Completed, cancelled, queued, running,
  and oldest-active semantics and all metric/snapshot names and shapes remain
  unchanged; no run history is deleted or mutated.
- **ADK `/internal/metrics` (port 8081; Bearer `AGENT_INTERNAL_TOKEN`):** `alulum_agent_runtime_ready`,
  `alulum_agent_runtime_config_ready`, `alulum_agent_runtime_engine_ready`.
- **Knowledge OCR metadata metrics (dark/opt-in):** worker loop metrics under
  `worker="knowledge-ocr-worker"`, plus `alulum_knowledge_ocr_jobs_total{result}`,
  `alulum_knowledge_ocr_pages_total{result}`,
  `alulum_knowledge_ocr_requests_total{result}` (including `tier_mismatch` and
  `cost_limit`), `alulum_knowledge_ocr_billed_pages_total`,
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
  `alulum_knowledge_ocr_tier_mismatch_total`; no content/document/user labels.
  Scraped by `knowledge_ocr_worker_metrics`; absent while the profile is off.
  The API `alulum_knowledge_ocr_enabled` guardrail gates
  `AlulumKnowledgeOcrWorkerTargetDown` so an enabled but unscrapable worker
  alerts while disabled OCR stays silent.

- **Workers `/internal/metrics` on `METRICS_ADDR=:9090`:** no application auth,
  private backend network only (never host-published); per-worker enabled,
  last success timestamp, cycles/errors counters, and last batch items for
  knowledge, embedding (enabled by `KNOWLEDGE_EMBEDDING_ENABLED`; default
  false), WhatsApp inbound, WhatsApp outbox, and WhatsApp session status
  (`whatsapp-worker-status`).
- **Infrastructure:** node-exporter host CPU/memory/disk/filesystem metrics plus
  textfile metrics from WS5 backup hook/wrapper (`alulum_backup_failed`,
  `alulum_backup_last_success_timestamp_seconds`,
  `alulum_backup_last_failure_timestamp_seconds`, safe failure info labels).
  The textfile bind directory is mode `0755` and the `.prom` file mode `0644`
  (root-owned, read-only to node-exporter uid/gid `65534`; no secrets).
- Prometheus retention is 15 days while the container runs; Prometheus and
  Alertmanager use ephemeral container storage (not WS2 backup scope). No named
  volume was added.

## 5. Tracing and correlation

Propagate `request_id` and `trace_id` through Caddy/Next ingress, Go API, queue
jobs, ADK execution, tool/API calls, and WhatsApp outbound calls. Structured logs
and audit events use these IDs for correlation. There is no external trace
collector/exporter in v1; do not add one that exposes private content or secrets
without owner review.

## 6. Alerts and thresholds (D5)

Rules and runbook links are in
[`deployments/production/observability/alerts.yml`](../deployments/production/observability/alerts.yml).
Alertmanager delivers native Email SMTP notifications through Gmail SMTP
(`email_configs`, receiver `owner-email-<ALERT_ONCALL_NAME>`, owner on-call
Rachmat) with `send_resolved: true`, grouping by alertname/service/severity,
repeat intervals `4h` (`1h` critical), and critical→warning inhibition for
paired rules carrying matching `inhibit_group` and `instance` labels. The
receiver has no public port and uses the dedicated `egress` bridge for outbound
SMTP to Gmail; the `backend` network remains internal. The separate auth email
relay uses the Resend HTTPS API on port 443 (see
`deployments/production/README.md`) and does not share `ALERT_SMTP_*`
credentials.

Exact owner-supplied inputs (values absent; root-only runtime env, placeholders
in `.env.example`; never commit, print, or log them):

- `ALERT_ONCALL_NAME`: simple `[A-Za-z0-9._-]` slug; owner on-call is `Rachmat`.
- `ALERT_SMTP_HOST`: must be `smtp.gmail.com` for Alertmanager native SMTP;
  validation rejects other hosts. The permanent auth email relay uses the
  Resend HTTPS API separately (see `deployments/production/README.md`).
- `ALERT_SMTP_PORT`: must be `587` (STARTTLS) for Alertmanager; validation
  rejects other ports; implicit-TLS/SMTPS (for example port `465`) is not
  supported.
- `ALERT_SMTP_FROM`: bare sender email address.
- `ALERT_SMTP_TO`: bare recipient email address for Rachmat/on-call inbox.
- `ALERT_SMTP_USERNAME`: Alertmanager SMTP auth username (root-only runtime env;
  no whitespace, double quote, backslash, or dollar sign).
- `ALERT_SMTP_PASSWORD`: Alertmanager SMTP auth password/app secret (root-only runtime env;
  no whitespace, double quote, backslash, or dollar sign; never
  print/commit/log). Dollar signs are rejected because Compose env
  interpolation can expand or truncate them.
- `ALERT_SMTP_REQUIRE_TLS`: must be exactly `true`; STARTTLS is required and
  `tls_config.insecure_skip_verify: false` keeps certificate validation enabled.

Missing, placeholder, malformed, or insecure values (including non-`true` TLS)
fail closed in `render-template.sh` and `production-common.sh`; there is no
plaintext fallback. If SMTP validation or the one synthetic notification attempt
fails, keep Gate 6 CLOSED and do not activate alerts; fix the root-only env, or
roll back by restoring the previous owner-approved root-only SMTP env and
restarting Alertmanager through the normal approved production procedure
(ephemeral storage, no data migration). The synthetic test observes only the
email integration (`integration="email"` filtered internally) and then enforces
a configurable post-attempt settle window (`ALERT_TEST_SETTLE_SECONDS`, default
`30`; set above Alertmanager's SMTP timeout, default `30s` covers the default
email timeout). A late increase in the email failed counter within that window
fails closed, and failure evidence must be sanitized (no labels, addresses,
credentials, or raw errors). A late-failure result must not be retried with a
second synthetic alert. Only after the owner confirms receipt of the synthetic
`Gate6AlertPathTest-*` email
in the configured inbox is the alert path considered verified; `test-alert.sh`
proves only Alertmanager acceptance and an observed notification attempt with
the email failed counter unchanged through the settle window, not delivery or
inbox receipt.

Accepted threshold baseline:

- API/web/ADK canonical readiness failure: 2m, critical.
- Worker loop no successful cycle while enabled: >600s for 5m, critical;
  worker scrape target down: 5m, warning.
- Knowledge OCR metadata-only alerts: enabled OCR scrape target down for 5m
  (warning, gated by API `alulum_knowledge_ocr_enabled == 1` via
  `AlulumKnowledgeOcrWorkerTargetDown`), enabled OCR worker last success >300s
  for 5m (critical), OCR queue age >600s for 5m (warning),
  `AlulumKnowledgeOcrJobFailures` on failed jobs in 15m,
  `AlulumKnowledgeOcrProviderErrors` on timeout/rate-limit/auth/upstream/
  invalid/blocked/tier_mismatch/cost_limit result counters,
  `AlulumKnowledgeOcrTierMismatch` (15m mismatch counter),
  `AlulumKnowledgeOcrCostCapReached` (cost_limit/cap-exceeded),
  `AlulumKnowledgeOcrEstimatedCostHigh` (owner `$8.00` threshold on
  `alulum_knowledge_ocr_estimated_cost_usd_total`), and
  `AlulumKnowledgeOcrUncertainBilling` (uncertain cost/requests); no document
  content or user labels.
- Inbound/outbox current unresolved dead-letter count >0 for 5m, critical
  (`AlulumInboundDeadLetters`, `AlulumOutboxDeadLetters`); does not stop firing
  for rows older than 24h.
- Inbound/outbox 24h-window unresolved dead-letter count (currently-unresolved
  rows updated within last 24h; not event history; requeue removes row
  immediately) >0 for 5m, secondary warning
  (`AlulumInboundDeadLetters24h`, `AlulumOutboxDeadLetters24h`).
- Oldest unresolved dead-letter age >3600s (1h) for 5m, warning
  (`AlulumInboundDeadLetterAgeHigh`, `AlulumOutboxDeadLetterAgeHigh`).
- Inbound/outbox expired leases >0 for 5m, critical.
- Oldest inbound queued / outbox pending age >300s (`MONITORING_QUEUE_AGE_WARN_SECONDS=300`)
  for 5m, warning; oldest active agent run >900s warning.
- WAHA unavailable `waha_ok=0` for 5m critical; stale flag beyond
  `MONITORING_WAHA_STALE_SECONDS=120` for 5m warning. The `whatsapp-worker`
  status heartbeat keeps the channel observation fresh while the probe
  succeeds; on probe failure it leaves `channels.updated_at` untouched, so the
  observation ages past the 120s threshold and the existing `AlulumWahaStale`
  5m rule can fire. Thresholds and alert rules are unchanged.
- Redis unavailable for 5m warning/degraded only, gated by
  `alulum_monitoring_up == 1` and `alulum_redis_up == 0` (a missing monitoring
  snapshot fires `AlulumApiMonitoringUnavailable` instead); API/web readiness
  must remain 200 (D11).
- Backup failure `alulum_backup_failed=1` for 1m critical; no successful backup
  >28h (RPO target <=24h) for 5m critical; success metric absent for 10m
  critical.
- Root disk available <15% warning / <5% critical; available memory <15%
  warning / <8% critical.
- Public TLS probe failure (`probe_success{job="blackbox_tls_expiry"} == 0`)
  for 5m critical; certificate expiry <21 days warning / <7 days critical.
- Embedding worker alerting follows the generic enabled-worker loop/error
  rules (`alulum_worker_enabled == 1`); default `KNOWLEDGE_EMBEDDING_ENABLED=false`
  keeps the worker idle and FTS-only. After an owner-approved activation, the
  loop/error alerts apply and `alulum_embedding_enabled` reports `1`; the old
  parked-state guardrail warning is removed.

The full table and operator actions are in `OBSERVABILITY.md`; runbooks cover
readiness/Redis degraded, backup failure/restore, worker loop/target down,
dead-letter triage, dirty migration, image rollback, WAHA reconnect, capacity/TLS,
log scan, and owner-approved synthetic alert testing.

## 7. Backup and recovery

Encrypted R2 backup/restore/drill and 30-day R2 retention policy are referenced
from `deployments/production/BACKUP-RESTORE.md` (separate private R2 backup
bucket/prefix, bounded local staging, no 30-day local archive). Backup
wrapper/hook integration records Prometheus textfile metrics and fails closed on
encryption/R2 remote verification failure; RPO target is `<=24h` (RPO `0` with
writers stopped for pre-migration backup), RTO design target `<=60 minutes` on
a prepared host. Redis remains non-authoritative/recreate-empty as documented in
WS2; do not treat an unverified local backup as R2 success.

## 8. Operational runbooks

Do not manually bypass controls. Detailed steps with exact commands and owner
approval gates live in `deployments/production/OBSERVABILITY.md`:

- API/web/ADK readiness and Redis degraded (D11).
- Worker loop stalled/target down.
- Knowledge OCR queue/provider errors: inspect `alulum_knowledge_ocr_queue_age_seconds`,
  `alulum_knowledge_ocr_queue_depth`, safe failure codes, and provider result
  counters only; for `AlulumKnowledgeOcrWorkerTargetDown`, check the API
  `alulum_knowledge_ocr_enabled` guardrail, `up{job="knowledge_ocr_worker_metrics"}`,
  and worker container health before restart; never log document bytes or
  extracted text. For `AlulumKnowledgeOcrTierMismatch` /
  `AlulumKnowledgeOcrCostCapReached` / `AlulumKnowledgeOcrUncertainBilling`,
  follow `deployments/production/OBSERVABILITY.md#knowledge-ocr-cost-tier-and-operator-recovery`:
  reconcile immutable ledger/provider usage, never auto-retry an ambiguous
  request, fix worker-only tier/model/rate/cap/ledger or UTC-month state, and
  use only the existing authenticated reprocess API with `knowledge.create`
  and `expected_revision` for operator recovery; keep UI `Proses ulang` hidden
  for `OCR_TIER_MISMATCH`/`OCR_COST_LIMIT`. `KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00`
  is the owner-confirmed rate (OCR remains off until activation; blank, zero,
  negative, or non-finite values fail validation closed); migration `000018`
  is additive and down refuses non-empty ledger rows.
- Dead-letter triage: use the `/app/dead-letter` operator CLI in the API image
  (DB-only, no message send) via `docker compose ... exec -T api /app/dead-letter`:
  `list` -> `inspect` (top-level `item`, `policy_context`, `requeue_policy`) ->
  classify policy -> `requeue --dry-run` -> single explicit-ID `requeue` (with
  `--actor`/`--reason`, never bulk/range/all) -> verify row, `audit_logs` audit
  row (`whatsapp.dead_letter.requeue`), metrics, and queue component. Never
  bulk/auto-requeue, never dump message content/secrets; not every dead-lettered
  row is requeueable. `policy_context` carries `handling_mode`/
  `handling_revision` and, for outbox, nullable `sender_type` and
  `agent_run_handling_revision`. Allowed: inbound `dead_lettered` in AI handling
  mode; outbox `dead_lettered` with `DELIVERY_RETRY_EXHAUSTED`/
  `DELIVERY_RETRYABLE`, either non-agent (`sender_type!='agent'`, not
  dispatcher-fenced) or agent with `handling_mode='ai'` and linked
  `agent_run_handling_revision` non-null and equal to
  `conversation.handling_revision`. Refused fail-closed: inbound `dead_lettered`
  in non-AI handling mode (`INBOUND_HUMAN_MODE_REQUIRES_OWNER_RESOLUTION`);
  outbox retryable agent rows in non-AI mode or with missing/stale/mismatched
  linked agent run revision (`OUTBOX_AGENT_FENCED_REQUIRES_OWNER_RESOLUTION`);
  `DELIVERY_AMBIGUOUS` (`AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL` —
  owner dual control/manual provider verification; never auto-resend); inbound
  `skipped`/`cancelled` and outbox `cancelled`
  (`SKIPPED_REQUIRES_OWNER_RESOLUTION`/`CANCELLED_REQUIRES_OWNER_RESOLUTION`)
  as retained migration-000016 rollback blockers needing owner-approved
  forward-fix or verified backup restore; unknown outbox error codes
  (`UNCLASSIFIED_OUTBOX_ERROR`); non-dead-lettered rows (`NOT_DEAD_LETTERED`).
  Dry-run and real requeue use the same classification: refusal makes no
  mutation or audit row, real requeue re-checks under the conversation lock and
  rolls back the whole transaction if the audit insert fails. Verify current
  count/age drop and queue non-degraded; `_24h` is a 24h-window count that
  requeue removes immediately and all three are `0` with no unresolved row.
  See `deployments/production/OBSERVABILITY.md#dead-letter-triage` for exact
  commands and audit/metric verification.
- Backup failure and verified restore.
- Dirty migration / schema 16 repair / forward-fix policy.
- Image rollback (existing rollback script; no volume deletion).
- WAHA reconnect without public dashboard/QR/session logs; stop worker under
  approval, verify internal session status, resume; `DELIVERY_AMBIGUOUS`
  outbox rows stay dead-lettered, are refused by `/app/dead-letter`, and
  require owner dual-control/manual provider verification (never auto-resend).
- Disk/RAM pressure, TLS probe/expiry, and log rotation/secret-free log scan.

## 9. Cost monitoring

Track provider/model usage only from non-secret aggregate metrics/logs where the
application exposes them; do not assume token/cost fields are always available
and do not send prompts/message content to an external cost service. Mark any
cost estimate as an estimate and record its pricing configuration. Provider
calls and cost dashboards remain owner-controlled; production embedding calls
remain off by default and only become active after an owner-approved activation.

Gate 3A iteration 3 (owner `e5879`) adds a dark/default-off verification-mode
observability surface: metadata-only counters/logs for provider, model, prompt
version, token usage, latency, status/error code, verdict/abstain/fallback
counts. Aggregate verifier counters are exposed through the backend-only
authenticated `/internal/metrics` exposition; provider-returned response model
metadata is capped and sanitized before logs, JSON reports, or Markdown. Never
log or store query text, chunks, prompts, provider responses, endpoints, or
secrets; eval verifier cache artifacts store only request hashes and verdicts. No live verifier provider calls are authorized until exact
provider/model pricing, data terms, timeout, cost cap, and expected volume are
confirmed by the owner; production activation remains a separate gate and
Gate 6 remains closed.
