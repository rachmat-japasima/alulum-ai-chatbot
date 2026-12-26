# 16 — Monitoring, Logging, and Operations

## 1. Objectives

- Detect service failures before users report them.
- Trace a message from channel ingress through agent execution to delivery.
- Monitor cost and latency of external model providers.
- Detect stuck queues and failed knowledge ingestion.
- Support recovery from container or VPS restart.

## 2. Health endpoints

Go:
- `/health/live`: process is alive.
- `/health/ready`: process is not draining and PostgreSQL plus the exact embedded migration schema are available. Redis is not a readiness dependency under D11; Redis outage/degradation is reported by the monitoring snapshot (`partial`, `REDIS_UNAVAILABLE` or `REDIS_TIMEOUT`) without failing API readiness.

Python ADK:
- Internal liveness and readiness endpoints.
- Readiness should verify required configuration and dependencies without making expensive LLM calls.

Web:
- Container health check or lightweight route.

Infrastructure:
- PostgreSQL readiness.
- Redis ping (reported in monitoring; outage does not fail API readiness).
- WAHA connection status through adapter health check.

Worker healthchecks (one-shot commands, stable failure codes only):
- `knowledge-worker healthcheck`: config + writable storage root + PostgreSQL `SELECT 1`.
- `knowledge-embedding-worker healthcheck`: config + PostgreSQL `SELECT 1`, no provider calls.
- `whatsapp-worker healthcheck`: config + PostgreSQL `SELECT 1`, no WAHA/ADK calls.
- Poll-loop/queue liveness is observed through worker logs (`*_started`, `*_stopped`, claim/scan failures) and, when `METRICS_ADDR` is set, an optional private worker Prometheus endpoint on `/internal/metrics` (empty `METRICS_ADDR` disables it; never started by `healthcheck` and must not be published on the host).

Do not expose detailed dependency diagnostics publicly.

## 3. Structured logging

Use JSON logs with:
- `timestamp`
- `level`
- `service`
- `environment`
- `request_id`
- `trace_id`
- `conversation_id` (where safe)
- `execution_id`
- `channel`
- `event`
- `duration_ms`
- `error_code`

Never log:
- API keys or passwords.
- Full authorization headers.
- Raw session cookies.
- Hidden prompts or private chain-of-thought.
- Full personal message content by default.
- Unredacted sensitive documents.

## 4. Metrics

### Application
- HTTP request count, latency, and error rate.
- Active conversations.
- Inbound/outbound message counts.
- Webhook deduplication count.
- Message delivery success/failure.
- Queue depth and oldest job age.
- Retry and dead-letter counts.

### Agent
- Execution count and success/failure.
- End-to-end agent latency.
- Tool call count, latency, and error rate.
- LLM provider/model usage.
- Token usage and estimated cost where available.
- Fallback rate.
- Retrieval hit and evidence insufficiency rate.

### Knowledge
- Upload and processing count.
- OCR failure rate.
- Pending review age.
- Publication failures.
- Retrieval latency.

### Infrastructure
- CPU, memory, disk, network.
- PostgreSQL connections, slow queries, storage.
- Redis memory and queue health.
- Container restart count.
- R2 operation failures where observable.

## 5. Tracing

Propagate `trace_id` across:
- Reverse proxy.
- Go API.
- Queue job.
- ADK execution.
- Tool/API calls.
- WhatsApp outbound call.

Use OpenTelemetry-compatible instrumentation where practical. Do not make observability infrastructure a blocker for the first functional milestone, but preserve trace context from the beginning.

## 6. Alerts

Initial alert candidates:
- API or ADK readiness failure.
- PostgreSQL unavailable.
- Redis unavailable (monitoring alert; API readiness remains ready while PostgreSQL/schema are healthy).
- WAHA disconnected.
- Queue oldest-job age above agreed threshold.
- Dead-letter queue non-empty.
- Repeated LLM provider failures.
- Disk usage approaching capacity.
- Backup job failure.
- Unusual authentication failures.

Set numeric thresholds after observing baseline behavior.

## 7. Backup and recovery

- Automated PostgreSQL backups to storage outside the VPS.
- Encrypt backups.
- Define retention policy.
- Test restore on a separate environment.
- Back up required configuration and migration history.
- R2 lifecycle/versioning policy as appropriate.
- Redis should be treated as recoverable transient infrastructure unless a specific durable queue configuration is chosen.
- Ensure pending jobs can be reconstructed from durable database/outbox records.

## 8. Operational runbooks

Create runbooks for:
- Restarting a service.
- Rolling back an image.
- Database backup and restore.
- WAHA session reconnection.
- ADK provider failure.
- Queue backlog and dead-letter inspection.
- Disk pressure.
- Certificate renewal.
- Rotating service credentials.

## 9. Cost monitoring

Track model/provider usage by:
- provider
- model
- agent
- execution
- channel
- date

Do not assume token/cost fields are always available. Mark estimates as estimates and record the pricing configuration used for calculation.
