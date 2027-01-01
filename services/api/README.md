# Al-Ulum Go API

Go + Gin application API for the Al-Ulum platform. It owns authorization, business logic, persistence, channel adapters, agent-runtime orchestration, and public API contracts.

## Layout

- `cmd/api` starts the HTTP server and shuts it down gracefully.
- `cmd/migrate` applies embedded, versioned SQL migrations.
- `cmd/knowledge-worker` runs the knowledge extraction worker against the PostgreSQL ingestion queue.
- `cmd/knowledge-embedding-worker` runs the separate embedding worker against the PostgreSQL embedding queue.
- `cmd/knowledge-embed` provides backfill, status, requeue, offline fixture evaluation, and owner-triggered real-corpus evaluation commands.
- `cmd/dead-letter` provides read-only list/inspect and explicit single-ID requeue of WAHA inbound/outbox dead letters with dry-run and audit (see [docs/dead-letter-cli.md](docs/dead-letter-cli.md)).
- `internal/httpapi` owns transport concerns and standard response envelopes.
- `internal/access` owns role, permission, and scope evaluation plus the PostgreSQL access repository.
- `internal/education` is the first scoped application service.
- `internal/conversations` owns durable conversations, messages, the execution state machine, and scoped chat orchestration.
- `internal/agent_gateway` contains the internal ADK client and frontend stream translator.
- `internal/whatsapp` contains the provider-neutral channel boundary.
- `internal/deadletter` implements WAHA dead-letter listing, inspection, policy classification, and audited single-row requeue.
- `migrations` contains reversible PostgreSQL migrations.

Contracts are in `../../packages/contracts`. PostgreSQL is the source of truth and is required for readiness. Redis is optional cache/queue wiring, not a conversation store: a malformed `REDIS_URL` fails startup, but an unreachable Redis does not fail startup or `/health/ready` and is reported as degraded by the monitoring snapshot.

## Local dependencies

PostgreSQL must have the `vector` extension installed. The pgvector project image is suitable for local development:

```sh
docker run --rm -d --name alulum-postgres -p 5432:5432 \
  -e POSTGRES_USER=alulum -e POSTGRES_PASSWORD=alulum -e POSTGRES_DB=alulum \
  pgvector/pgvector:pg16
docker run --rm -d --name alulum-redis -p 6379:6379 redis:7-alpine
```

## Configuration

Copy the values into your local process environment. Never commit an `.env` file.

| Variable | Required | Default | Purpose |
|---|---|---|---|
| `DATABASE_URL` | yes | none | PostgreSQL URL, e.g. `postgres://alulum:alulum@localhost:5432/alulum?sslmode=disable`. API readiness verifies `schema_migrations` against the embedded migration set. |
| `REDIS_URL` | no | `redis://localhost:6379/0` | Optional Redis queue/cache connection. Malformed URL fails startup; an outage is reported by monitoring without failing readiness. |
| `HTTP_ADDR` | no | `:8080` | API listen address |
| `APP_ENV` | no | `development` | Runtime environment |
| `LOG_LEVEL` | no | `info` | Structured JSON log level |
| `METRICS_ADDR` | no | empty | Optional internal Prometheus listener for worker processes only (bind loopback or a private interface, e.g. `127.0.0.1:9090`); empty disables it. The listener has no application authentication and must not be exposed publicly. Never started by `healthcheck`. |
| `CORS_ALLOWED_ORIGINS` | no | `http://localhost:3000` | Comma-separated exact origins |
| `AGENT_RUNTIME_URL` | yes | none | Internal ADK base URL (absolute http or https URL) |
| `AGENT_RUNTIME_SERVICE_TOKEN` | yes | none | Internal service bearer token shared with ADK `AGENT_INTERNAL_TOKEN` |
| `AGENT_GO_INTERNAL_TOKEN` | with runtime URL | none | Bearer token Python presents to the Go knowledge endpoint |
| `AGENT_RUNTIME_TIMEOUT` | no | `60s` | Whole agent-run timeout |
| `AGENT_HEARTBEAT_INTERVAL` | no | `5s` | Active-run lease renewal interval |
| `AGENT_LEASE_DURATION` | no | `20s` | Durable execution lease duration |
| `RECOVERY_INTERVAL` | no | `5s` | Expired-run scan interval |
| `RECOVERY_RUNTIME_GRACE` | no | `15s` | Delay before cancelling an expired runtime actor |
| `RECOVERY_BATCH_SIZE` | no | `20` | Maximum expired runs processed per scan |
| `SHUTDOWN_TIMEOUT` | no | `15s` | Maximum graceful shutdown duration |
| `SHUTDOWN_DRAIN` | no | `5s` | Time allowed for request draining after readiness turns 503 |
| `AUTH_DEV_BEARER_TOKEN` | no | none | Explicit development-only login |
| `AUTH_DEV_USER_ID` | with dev token | none | Existing active user mapped to the dev token |
| `KNOWLEDGE_STORAGE_DRIVER` | no | `fs` | Knowledge source storage driver: `fs` (local default, unchanged) or `r2` (private Cloudflare R2). |
| `KNOWLEDGE_STORAGE_LOCAL_ROOT` | no | `/var/lib/alulum/knowledge` | Absolute root shared by the API and worker when driver is `fs`. Must be writable by UID 65532. |
| `KNOWLEDGE_R2_ENDPOINT` | with `r2` | none | Server-only S3 API endpoint URL (absolute `https://`, no path/query/fragment; `http://` only loopback for tests). Never logged or exposed. |
| `KNOWLEDGE_R2_BUCKET` | with `r2` | none | Private R2 bucket name. Never public. Server-only. |
| `KNOWLEDGE_R2_PREFIX` | no | empty | Relative object prefix under the bucket for all opaque knowledge keys. No leading slash or traversal segments. Server-only. |
| `KNOWLEDGE_R2_REGION` | no | `auto` | R2 signing region. Server-only. |
| `KNOWLEDGE_R2_ACCESS_KEY_ID` | with `r2` | none | R2 access key ID scoped to the private knowledge bucket. Server-only: API and knowledge-worker only, never web/worker processes without storage access. |
| `KNOWLEDGE_R2_SECRET_ACCESS_KEY` | with `r2` | none | R2 secret access key. Server-only secret, never commit, log, or expose. |
| `KNOWLEDGE_WORKER_OWNER` | no | hostname and PID | Stable lease owner identity for the worker instance. |
| `KNOWLEDGE_WORKER_BATCH` | no | `5` | Maximum jobs claimed per poll. |
| `KNOWLEDGE_WORKER_INTERVAL` | no | `2s` | Idle poll interval. |
| `KNOWLEDGE_WORKER_LEASE` | no | `60s` | Claimed job lease duration. |
| `KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT` | no | `10s` | Budget for releasing a claimed job during shutdown. |
| `KNOWLEDGE_EMBEDDING_ENABLED` | no | `false` | Gate 3A dark runtime flag, parked by owner event `e5508`: FTS-only retrieval remains active and `false` idles the embedding worker without claiming jobs or calling providers. Hybrid/evaluation work and provider calls are parked; `evaluate-corpus` remains separately gated by `KNOWLEDGE_EMBEDDING_EVAL_LIVE` but is not an active workstream. |
| `KNOWLEDGE_EMBEDDING_VECTOR_BUDGET` | no | `2s` | Hard budget for query embedding + vector search path (max 5s). |
| `KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT` | no | `10s` | Per-provider HTTP call timeout (max 60s). |
| `KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS` | no | `3` | Provider transient retry attempts (1-5). |
| `KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE` | no | `200ms` | Provider retry base delay (max 10s). |
| `KNOWLEDGE_EMBEDDING_BATCH` | no | `16` | Maximum embedding jobs claimed per batch (1-100). |
| `KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS` | no | `5` | Maximum queued job attempts (1-5). |
| `KNOWLEDGE_EMBEDDING_LEASE` | no | `60s` | Embedding job claim lease duration. |
| `KNOWLEDGE_EMBEDDING_INTERVAL` | no | `2s` | Embedding worker idle poll interval. |
| `KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT` | no | `10s` | Budget for releasing a claimed embedding job during shutdown. |
| `KNOWLEDGE_EMBEDDING_WORKER_OWNER` | no | hostname and PID | Stable lease owner identity for the embedding worker. |
| `VOYAGE_API_KEY` | with Voyage provider | none | Voyage bearer token; secret, never commit a value. |
| `VOYAGE_API_BASE_URL` | no | `https://api.voyageai.com/v1` | Voyage API base URL. |
| `NEURALWATT_API_KEY` | with NeuralWatt provider | none | NeuralWatt bearer token; secret, never commit a value. |
| `NEURALWATT_API_BASE_URL` | for NeuralWatt provider | empty | NeuralWatt API base URL; required before the fallback profile can call a provider. |

Production authentication uses the merged Better Auth architecture (ADR-008 Revision R2): Better Auth runs in the Next.js BFF, Go verifies the short-lived server-issued JWT via JWKS with `AUTH_MODE=jwt`, and an unenrolled privileged staff identity (Super Admin/Administrator) receives `403 MFA_REQUIRED` on protected routes. TOTP MFA is mandatory for active `super_admin`/`administrator` and optional for `authorized_staff`; pending-onboarding authentication enforces the same role-aware policy. Browser session policy (Revision R2) is 60-minute idle / 8-hour absolute with no refresh and a Go JWT of at most 60 seconds. Revision R1 history (owner event `e5463`; 30-minute idle per owner event `e5510`; 8-hour policy commit `51cee0b1bf21d32a040bdd57aa06d98badf456d0` merged via PR #39, merge `931aac3`, sync head `07f0698`) remains historical record. Development bearer `AUTH_DEV_BEARER_TOKEN` is accepted only when `APP_ENV` is `development` or `test`; production startup fails closed unless JWT authentication is configured. With authentication unconfigured, private routes return `503 AUTH_UNAVAILABLE`.

Copy [`.env.example`](.env.example) into your own process environment. The
example contains development-only placeholders and must not be deployed as-is.

`AGENT_RUNTIME_TIMEOUT` is authoritative for the complete Go-to-ADK run. Go
uses it as the HTTP client timeout and sends the same ceiling to the runtime as
`timeout_ms`. Keep it at or below the runtime's `AGENT_RUN_TIMEOUT_SECONDS` so
the two services do not disagree; if they differ, the shorter Go timeout wins.

## Migrate and run

```sh
go run ./cmd/migrate -direction up
go run ./cmd/api
```

The API does not run migrations automatically, so replicas cannot race each other during deployment. It remains live when migration metadata is missing, dirty, or incompatible, but `/health/ready` returns `503` until the exact embedded migration version is present. Use `go run ./cmd/migrate -direction verify` or `go run ./cmd/schemaverify -expected <version>` as a deployment preflight.

During termination, the API first marks draining so `/health/ready` returns `503` while `/health/live` remains `200`. It stops admitting work, allows in-flight requests to drain for `SHUTDOWN_DRAIN`, then shuts down the HTTP server, execution monitor, and recovery worker within `SHUTDOWN_TIMEOUT`. A process that exceeds this budget remains subject to PostgreSQL lease recovery on restart. Compose `stop_grace_period` must exceed `SHUTDOWN_TIMEOUT` (minimum 16s for the default 15s timeout; 20s recommended).

Current migration version is 16. Early migrations add conversation ownership, agent-run linkage, execution tool policy, durable idempotency, execution leases/heartbeats/fencing, authentication, and WhatsApp WAHA support. Migrations 12-13 add knowledge intake, validation metadata, and version notes. Migration 14 adds WAHA. Migration 15 adds Gate 3A dark embedding storage (`embedding_configs` profile registry, `knowledge_chunk_embeddings`, and `knowledge_embedding_jobs`) without activating any profile; legacy `knowledge_chunks.embedding` stays untouched and always NULL. Migration 16 adds human takeover/admin read fields, statuses, audit and idempotency tables/indexes; its down guard refuses rollback while `whatsapp_inbound_jobs` has skipped/cancelled rows or `message_outbox` has cancelled rows.

## WAHA dead-letter CLI (WS6)

`cmd/dead-letter` is a database-only internal operator CLI for `whatsapp_inbound_jobs` and
`message_outbox` rows. It never sends WhatsApp messages or calls WAHA/ADK. No bulk requeue:
list/filter, inspect, then explicit single-ID requeue with `--actor`, `--reason`, and
`--dry-run`. `DELIVERY_AMBIGUOUS`, existing `skipped`/`cancelled` migration-blocker rows,
human-mode inbound rows, and dispatcher-fenced agent outbox rows (non-AI handling mode,
missing/stale linked run handling revision) are refused fail-closed; every real requeue
writes `audit_logs` in the same transaction. Inspect exposes safe `policy_context` fields
(`handling_mode`, `handling_revision`, outbox `sender_type`, nullable
`agent_run_handling_revision`) without content or secrets.

```sh
go run ./cmd/dead-letter list --queue all --status dead_lettered --limit 50
go run ./cmd/dead-letter inspect --queue outbox --id <uuid>
go run ./cmd/dead-letter requeue --queue outbox --id <uuid> \
  --actor 'ops:name' --reason 'provider rate limit cleared' --dry-run
```

Full flags, JSON fields, policies, audit metadata, and Rig runbook handoff contract:
[docs/dead-letter-cli.md](docs/dead-letter-cli.md).

## Knowledge worker

`cmd/knowledge-worker` consumes the PostgreSQL extraction queue that the API writes when it creates a document or version. PostgreSQL is the queue; Redis is not required. The worker is the same image with a command override. With the default `fs` driver it must share `KNOWLEDGE_STORAGE_LOCAL_ROOT` with the API; with `r2` both processes use the same server-only R2 configuration and private bucket/prefix:

```sh
go run ./cmd/knowledge-worker

docker build --tag alulum-api:dev .
docker run --rm --env-file .env \
  --entrypoint /app/knowledge-worker \
  -v alulum-knowledge:/var/lib/alulum/knowledge \
  alulum-api:dev
```

The image creates `/var/lib/alulum/knowledge` owned by UID/GID 65532 and keeps the API as the default entrypoint. Local Compose starts `knowledge-worker` automatically with the shared `knowledgedata` volume (service at `deployments/compose/docker-compose.yml:195`); manual `go run ./cmd/knowledge-worker` remains for development.

Queue and lease behavior: the worker polls `KNOWLEDGE_WORKER_INTERVAL`, claims up to `KNOWLEDGE_WORKER_BATCH` jobs that are queued or whose lease has expired using `FOR UPDATE SKIP LOCKED`, and leases each claim for `KNOWLEDGE_WORKER_LEASE`. A claim increments `attempts` and `fencing_generation` and records `KNOWLEDGE_WORKER_OWNER`. Every completion or failure write is fenced by the claimed generation and also verifies the version is still processing and the document is not archived, so a reclaim, archive, or stale worker cannot write.

Extraction: TXT, MD, CSV, and DOCX sources are opened through the K2 `ObjectStore`, validated, and extracted with the configured limits. Logs contain job, version, and document IDs, attempts, fencing generation, and stable codes only. Object keys, filesystem paths, parser internals, secrets, and extracted content are never logged.

Retry and failure: permanent validation or extraction errors record one stable failure code (`UNSUPPORTED_TYPE`, `EXTRACT_CORRUPT`, `EXTRACT_EMPTY`, `EXTRACT_TOO_LARGE`) and finish the job. Transient storage and database failures keep or release the lease and retry after 5s on attempt 1 and 30s on attempt 2. After the third attempt the job and version are terminal with `SOURCE_UNAVAILABLE` or `INTERNAL`. Archive cancels queued and leased jobs and increments their fencing generation. On SIGTERM or SIGINT the worker stops claiming and releases a claimed job back to the queue as retryable; the job identity is stable, so shutdown never creates a duplicate job or partial extraction. Each release is bounded by `KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT` (default `10s`) and claims are released sequentially, so the worst-case release budget is `KNOWLEDGE_WORKER_BATCH * KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT` (50s with defaults); Compose `stop_grace_period` must cover that budget or be paired with lower batch/shutdown values.

The worker supports `knowledge-worker healthcheck`, which loads the worker-scoped production configuration, verifies the configured object storage (filesystem root is present for `fs`; read-only bucket `HEAD`/reachability for `r2`), and runs PostgreSQL `SELECT 1` with 3s open/query budgets. API `/health/ready` also runs the same read-only storage check and fails closed while storage is unavailable. Health checks never write, delete, list user data, or log secrets, endpoints, buckets, keys, or raw provider responses. It prints only stable failure codes (`configuration`, `storage_unavailable`, `database_unavailable`) and has no API/JWT/Redis/WAHA config dependency.

### R2 object storage (ADR-010)

R2 is opt-in via `KNOWLEDGE_STORAGE_DRIVER=r2`; `fs` stays the default and unchanged. Only the API and `knowledge-worker` receive R2 credentials; `knowledge-embedding-worker`, web, and other services must not. Objects keep the existing opaque immutable keys under `KNOWLEDGE_R2_PREFIX`, are written with a single streaming conditional `PUT` (`If-None-Match: *`, up to 25 MB) so an existing key is never overwritten, and the bucket stays private with no public access. R2 object versioning is not required because keys are immutable. Runtime API/worker use the owner-accepted bucket-scoped static R2 `Object Read & Write` token for the private knowledge bucket (owner decision `e5889`, #382); it includes `DeleteObject`, accepted with compensating controls: root-only credential, only `api` and `knowledge-worker` receive it, runtime code does not call `Delete`, bucket remains private with no public access, and backups use a separate private bucket/token. `DeletableObjectStore.Delete` exists only for explicit authorized admin/cleanup tooling with proof no committed row references the object; a delete denial still maps to `STORAGE_UNAVAILABLE`. Temporary action-scoped credentials without delete are not implemented and remain a future option. API `app.New` and knowledge-worker startup run a bounded read-only bucket check for `r2` (up to 3 attempts, 3s per attempt, 250ms/500ms backoff within a 10s total startup budget) and fail closed with `STORAGE_UNAVAILABLE` and resource cleanup when persistently unavailable; transient cold-start failures can recover within that budget. `fs` startup behavior is unchanged. See [ADR-010](../../docs/adr/ADR-010-r2-object-storage.md).

Focused worker tests:

```sh
go test -race ./internal/knowledge -run 'TestKnowledgeWorker' -count=1
TEST_DATABASE_URL="$DATABASE_URL" go test -race ./internal/knowledge -run 'TestKnowledgeWorker' -count=1
```

The PostgreSQL-enabled run creates its own temporary schema and drops it afterwards.

## Embedding worker and CLI (Gate 3A dark implementation reference — parked)

> Historical/owner-parked status (owner event `e5508`, 2026-12-26): Gate 3A hybrid/evaluation is parked and FTS-only remains the active retrieval path with `KNOWLEDGE_EMBEDDING_ENABLED=false`. There are no further provider or evaluation calls, no technical PASS, and no final 62-row test. Migration `000015` still applies unconditionally as dark storage with candidate profiles only; only the embedding worker and hybrid retrieval gate on `KNOWLEDGE_EMBEDDING_ENABLED`, while `evaluate-corpus` is gated by `KNOWLEDGE_EMBEDDING_EVAL_LIVE=true` and a non-production `APP_ENV`, not by that flag. Production activation stays parked; the details below are implementation reference, not an active plan or approval.

`KNOWLEDGE_EMBEDDING_ENABLED=false` is the default: retrieval remains FTS-only, publish only enqueues PostgreSQL embedding jobs atomically, the embedding worker idles without claiming jobs even when active profiles exist, and no provider is called. With the flag enabled, retrieval fuses FTS top-20 and vector top-20 with equal-weight RRF (`k=60`), returns at most `limit` (max 5), and falls back to the original FTS result when embedding/query/vector search fails, times out within `KNOWLEDGE_EMBEDDING_VECTOR_BUDGET`, or yields no vector candidates. The response contract is unchanged; `score` remains ranking-only. `settings.min_cosine_similarity` per profile optionally filters vector candidates.

`cmd/knowledge-embedding-worker` is a separate process from the same API image and does not mount knowledge storage. It only claims jobs when `KNOWLEDGE_EMBEDDING_ENABLED=true`; when enabled it claims queued/expired jobs per profile with `FOR UPDATE SKIP LOCKED`, leases, and fencing; validates published/non-archived status, content hash, title, unit, and non-empty content before any provider call (validity dates are ignored while indexing and always enforced at retrieval); batches transient retries up to `KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS`; and never changes document/version status on failure. Provider adapters are Voyage (`voyage-4-lite` primary, `voyage-4` evaluation comparison) and NeuralWatt OpenAI-compatible (`qwen3-embedding-8b` fallback), both 1024 dimensions; only stable codes are logged, never secrets, headers, content, or vectors.

`cmd/knowledge-embedding-worker healthcheck` loads the embedding-worker-scoped production config and runs PostgreSQL `SELECT 1` with a 3s budget; it never contacts providers, prints only `configuration`/`database_unavailable`, and exits 0/non-zero for Compose healthchecks. On SIGTERM/SIGINT release work is sequential per lease with `KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT` each, so worst-case release budget is `KNOWLEDGE_EMBEDDING_BATCH * KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT` (160s with defaults); size Compose `stop_grace_period` to match or lower those settings.

```sh
go run ./cmd/knowledge-embedding-worker
go run ./cmd/knowledge-embedding-worker healthcheck
go run ./cmd/knowledge-embed backfill --profile 11111111-1111-4111-8111-111111111111 --dry-run
go run ./cmd/knowledge-embed backfill --profile 11111111-1111-4111-8111-111111111111
go run ./cmd/knowledge-embed status [--profile <id>]
go run ./cmd/knowledge-embed requeue --profile <id>
go run ./cmd/knowledge-embed evaluate --manifest <fixture.json> [--output <report.json>]
go run ./cmd/knowledge-embed evaluate-corpus --manifest <locked-manifest.json> --as-of 2026-06-01 \
  --output <report.json> --markdown <report.md> --frozen-vectors <vectors.json>
```

Backfill is idempotent and resumable, dry-run reports counts/token estimate without enqueueing or provider calls, and `evaluate` is fully offline and accepts only fixture manifests (no DB or provider config required). `evaluate-corpus` is fail-closed unless `KNOWLEDGE_EMBEDDING_EVAL_LIVE=true`, is independent of the runtime worker flag, and refuses to run with `APP_ENV=production`. It requires a dedicated disposable PostgreSQL server in `KNOWLEDGE_EMBEDDING_EVAL_ADMIN_DATABASE_URL`, creates a random scratch database, applies migrations 1 through 15, activates profiles only there, and drops the database on exit. Never point that URL at production. The manifest `code_sha` is verified from Go build metadata or, in a linked worktree without that metadata, from `HEAD` only when the Go and migration source tree is clean. Existing `--frozen-vectors` files are validated and replayed without provider calls. A missing cache is written after explicit live generation, while `--refresh-vectors` compares live vectors with the existing cache and records drift separately. Provider configuration and secrets are required only when live vectors must be generated. Profiles remain seeded as `candidate` in application databases. Production activation/cutover is a separate owner checkpoint, and rollback is setting `KNOWLEDGE_EMBEDDING_ENABLED=false`. Compose/service/env wiring is owned by Rig. Never commit real `VOYAGE_API_KEY` or `NEURALWATT_API_KEY` values.

Focused embedding tests:

```sh
go test ./internal/embedding ./internal/config ./internal/knowledge -run 'Test(Embedding|Hybrid|FuseRRF|Eval|Voyage|NeuralWatt|Provider|Fake)' -count=1
TEST_DATABASE_URL="$DATABASE_URL" go test ./internal/knowledge -run 'TestKnowledgeEmbedding' -count=1
TEST_DATABASE_URL='postgres://.../postgres' go test ./internal/knowledge -run 'TestEvalCorpus' -count=1
```

## Development identity and RBAC seed

After applying the schema, create a user, role, permissions, and scoped assignment in PostgreSQL. This example grants one all-units role the education-unit read and conversation permissions. It does not grant system administration.

```sql
INSERT INTO users (id, email, display_name)
VALUES ('00000000-0000-0000-0000-000000000001', 'dev@example.test', 'Development Admin');

INSERT INTO permissions (id, key, resource, action)
VALUES
  ('00000000-0000-0000-0000-000000000010', 'education_units.read', 'education_units', 'read'),
  ('00000000-0000-0000-0000-000000000011', 'conversations.create', 'conversations', 'create'),
  ('00000000-0000-0000-0000-000000000012', 'conversations.read', 'conversations', 'read'),
  ('00000000-0000-0000-0000-000000000013', 'conversations.reply', 'conversations', 'reply'),
  ('00000000-0000-0000-0000-000000000014', 'knowledge.read', 'knowledge', 'read');

INSERT INTO roles (id, key, name, is_system)
VALUES ('00000000-0000-0000-0000-000000000020', 'unit-admin', 'Unit Admin', true);

INSERT INTO role_permissions (role_id, permission_id)
VALUES
  ('00000000-0000-0000-0000-000000000020', '00000000-0000-0000-0000-000000000010'),
  ('00000000-0000-0000-0000-000000000020', '00000000-0000-0000-0000-000000000011'),
  ('00000000-0000-0000-0000-000000000020', '00000000-0000-0000-0000-000000000012'),
  ('00000000-0000-0000-0000-000000000020', '00000000-0000-0000-0000-000000000013'),
  ('00000000-0000-0000-0000-000000000020', '00000000-0000-0000-0000-000000000014');

INSERT INTO user_role_assignments (id, user_id, role_id, scope_type)
VALUES ('00000000-0000-0000-0000-000000000030', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000020', 'all_units');
```

Set `AUTH_DEV_BEARER_TOKEN` to a local random value and `AUTH_DEV_USER_ID=00000000-0000-0000-0000-000000000001`. Use `Authorization: Bearer <value>` to call `/api/v1/auth/me` and `/api/v1/education-units`.

## Conversation and streaming API

- `POST /api/v1/conversations` creates an owner-scoped conversation for an authorized education unit.
- `GET /api/v1/conversations` and `GET /api/v1/conversations/{id}` enforce ownership plus `conversations.read` scope.
- `GET /api/v1/conversations/{id}/messages` returns PostgreSQL message history.
- `POST /api/v1/conversations/{id}/messages` requires `conversations.reply` and `Idempotency-Key`, then returns AI SDK UI Message Stream v1 over SSE.
- `GET /api/v1/ai/runs/{id}` returns durable execution state after a stream or disconnect.
- `POST /internal/v1/knowledge/search` is the authenticated Python-to-Go knowledge retrieval boundary.

The inbound message and queued run are committed before ADK is called. The assistant message and terminal state are committed before `finish` is sent. Browser disconnect, runtime timeout, runtime failure, and runtime cancellation all produce persisted terminal execution states.

An identical idempotent submission in queued or running state returns `409 ACTIVE_EXECUTION` plus the original run identity and status. Completed submissions replay the final persisted answer and evidence as one SSE `text-delta`. Failed, cancelled, or timed-out submissions replay any partial persisted answer and a safe SSE `error`. Replay does not invoke ADK. A payload mismatch returns `409 IDEMPOTENCY_KEY_REUSED`. Intentional retries use a new key and may set `retry_of_run_id` to a prior failed, cancelled, or timed-out run in the same conversation.

PostgreSQL is the durable idempotency and recovery source. Keys are conversation-scoped and retained for the conversation lifetime. Each ADK-connected API instance claims expired leases with `FOR UPDATE SKIP LOCKED`, queries the private runtime status endpoint, imports one terminal result, and records the decision in `agent_run_recovery_log`. A lease never authorizes another ADK submission. Runtime availability failures defer recovery without terminalizing the run. See [idempotency.md](docs/idempotency.md).

`whatsapp-worker healthcheck` loads the worker-scoped production config and runs PostgreSQL `SELECT 1` with 3s open/query budgets; it never contacts WAHA or ADK and prints only `configuration`/`database_unavailable`. The long-running worker also runs a session-status heartbeat loop alongside inbound and outbox: every `WHATSAPP_STATUS_INTERVAL` (default `30s`, must be positive; keep it well below the API `MONITORING_WAHA_STALE_SECONDS` freshness window) it performs an authenticated `GET /api/sessions/<WAHA_SESSION>` probe with `X-Api-Key`. On success it writes the observed channel state and refreshes `channels.updated_at` (`WORKING` -> `active`/connected; any non-`WORKING` state such as `STOPPED`, `FAILED`, `STARTING`, or `SCAN_QR_CODE` -> `disconnected`/degraded). Transport errors, timeouts, non-2xx responses, malformed payloads, or missing/mismatched sessions leave `channels.status` and `updated_at` untouched so a real outage ages stale; probe failures log only stable codes and never log the API key, session material, endpoint URL, or raw provider responses. Existing `session.status` webhook handling and HMAC verification are unchanged. On shutdown the process waits up to `WHATSAPP_WORKER_SHUTDOWN_TIMEOUT` for the inbound, outbox, and status loops. Worst-case internal shutdown is the larger of inbound release work (5 claimed jobs x 5s = 25s at default batch) and an in-flight outbox outcome transaction (`WAHA_HTTP_TIMEOUT + 10s` = 20s with default `WAHA_HTTP_TIMEOUT=10s`). `WHATSAPP_WORKER_SHUTDOWN_TIMEOUT` must cover at least 25s with defaults, and Compose `stop_grace_period` must exceed it.

The API renews execution leases every `AGENT_HEARTBEAT_INTERVAL` (default `5s`) while a run is active. The desired lease duration is `AGENT_LEASE_DURATION` (default `20s`). Recovery scans every `RECOVERY_INTERVAL`, waits until `RECOVERY_RUNTIME_GRACE` after the runtime deadline before cancelling, and processes at most `RECOVERY_BATCH_SIZE` rows per scan. PostgreSQL is authoritative even when Redis is unavailable.

The internal knowledge endpoint resolves `request_id` to an active run, verifies its trigger message belongs to the same conversation, loads the run's persisted tool policy, reloads current RBAC permissions for the conversation owner, and restricts retrieval to the conversation's education unit. With `KNOWLEDGE_EMBEDDING_ENABLED=false` it uses only PostgreSQL full-text ranking over `knowledge_chunks.search_vector`. With the flag enabled it adds profile-pinned pgvector candidates and equal-weight RRF fusion, falling back to the original FTS result on error, timeout, or empty vector candidates. Results require both document and version to be published, a non-null publication time, non-archived status, a non-empty title, and a currently valid date range.

## Internal observability

The API exposes `GET /internal/metrics` on the existing internal HTTP listener (`HTTP_ADDR`, default `:8080`) as Prometheus text exposition. It requires `Authorization: Bearer <token>` matching `AGENT_GO_INTERNAL_TOKEN` in constant time; a missing or wrong token returns `401 UNAUTHORIZED` and an unconfigured server token returns `503 INTERNAL_AUTH_UNAVAILABLE`. The route must never be exposed publicly; denying `/internal/*` at the reverse proxy (Caddy) remains a deployment prerequisite not implemented in this repository.

The exposition is derived only from the monitoring snapshot aggregate counters and states: `alulum_monitoring_up`, bounded one-hot `alulum_monitoring_status{status="ok|degraded|partial"}`, `alulum_component_up{component="queues_inbound|queues_outbox|agent_runs|knowledge_attention"}`, `alulum_postgres_up`, `alulum_redis_up`, WAHA state/timestamp, inbound and outbox queue gauges (`alulum_inbound_dead_lettered`, `alulum_outbox_dead_lettered`, `alulum_inbound_oldest_dead_letter_age_seconds`, `alulum_outbox_oldest_dead_letter_age_seconds`, plus `alulum_inbound_dead_lettered_24h`/`alulum_outbox_dead_lettered_24h`: currently unresolved `dead_lettered` rows updated within the last 24h, a 24h window count, not event history), agent-run gauges (`alulum_agent_runs_failed_24h`/`alulum_agent_runs_timed_out_24h` count only unresolved failed/timed-out runs completed in the last 24h; a run is excluded when a later completed run exists in the same conversation for the same non-null/non-zero `trigger_message_id` or references the failed run via `retry_of_run_id`, while unresolved failures/timeouts still degrade `agent_runs` and fire alerts), knowledge-attention gauges, `alulum_embedding_enabled` (reports the configured `KNOWLEDGE_EMBEDDING_ENABLED` guardrail flag: `0` in parked production, `1` if the flag is accidentally enabled; the monitoring snapshot remains FTS-only while Gate 3A is parked, and parked production keeps the flag false with provider keys empty so retrieval stays FTS-only with no provider calls; an accidental `1` is an unparked configuration that fires this guardrail and must be reverted), and `alulum_knowledge_ocr_enabled` (reports the configured `KNOWLEDGE_OCR_ENABLED` guardrail flag as `0` or `1`). It never exposes user identifiers, message content, object keys, URLs, raw errors, error codes, or secrets. When the monitoring snapshot is unavailable the endpoint still returns HTTP `200` with all known series and all status/component/availability gauges `0`, so alerts can distinguish unreachable monitoring from healthy zero counters.

Worker processes (`knowledge-worker`, `knowledge-embedding-worker`, `whatsapp-worker`) start an optional internal Prometheus listener at `/internal/metrics` only when `METRICS_ADDR` is non-empty (bind loopback or a private interface, for example `127.0.0.1:9090`; never expose it publicly), only in long-running mode, and shut it down cleanly. The listener has no application authentication. It is disabled by default and is never started by `healthcheck`. Each loop exposes `alulum_worker_enabled{worker="..."}`, `alulum_worker_last_success_timestamp_seconds{worker="..."}`, `alulum_worker_cycles_total{worker="..."}`, `alulum_worker_errors_total{worker="..."}`, and `alulum_worker_last_batch_items{worker="..."}` for `knowledge-worker`, `knowledge-embedding-worker`, `whatsapp-worker-inbound`, `whatsapp-worker-outbox`, and `whatsapp-worker-status`. A disabled embedding worker reports `enabled=0` and makes no provider calls. Metrics never include error text, URLs, or secrets.

Authentication logs omit the raw token `session_id`; event names and correlation fields such as `security_event`, `user_id`, `auth_subject`, `request_id`, and `trace_id` are preserved.

## Verification

```sh
go fmt ./...
go vet ./...
go test ./...
TEST_DATABASE_URL="$DATABASE_URL" go test -race ./... -count=1
go run ./cmd/migrate -direction up
curl -fsS http://localhost:8080/health/live
curl -fsS http://localhost:8080/health/ready
docker build --tag alulum-api:dev .
```

## Integration boundaries

- The web app calls only Go at `/api/v1` and must use server authorization results.
- ADK is called internally by `internal/agent_gateway` with service authentication; the browser never receives its URL or credentials.
- Python calls the internal knowledge endpoint with `AGENT_GO_INTERNAL_TOKEN`. The proxy must not route `/internal/*` from the public internet.
- Production authentication implementation is merged (Better Auth JWT/JWKS; ADR-008 Revision R2 owner decision recorded 2026-12-31: role-aware MFA policy, 60-minute idle / 8-hour absolute / no refresh, Go JWT at most 60 seconds; Revision R1 history remains in ADR-008). Production deployment prerequisites — TLS/ingress, secret injection/rotation, production email verification, backup/recovery, and operational ownership — remain to be verified; see [ADR-008](../../docs/adr/ADR-008-authentication-strategy.md).
- Gate 3A hybrid/evaluation is parked by owner event `e5508`; FTS-only remains active with `KNOWLEDGE_EMBEDDING_ENABLED=false`, no further provider/evaluation calls, no technical PASS, and no final 62-row test.
- Docker Compose coordination details are in [docker-compose-plan.md](docs/docker-compose-plan.md).
- Public message submission idempotency and terminal replay are durable in PostgreSQL. See [idempotency.md](docs/idempotency.md).
- WAHA implementation must satisfy `internal/whatsapp.Adapter`; public APIs must not expose WAHA payloads.
