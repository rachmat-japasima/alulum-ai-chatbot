# Al-Ulum Go API

Go + Gin application API for the Al-Ulum platform. It owns authorization, business logic, persistence, channel adapters, agent-runtime orchestration, and public API contracts.

## Layout

- `cmd/api` starts the HTTP server and shuts it down gracefully.
- `cmd/migrate` applies embedded, versioned SQL migrations.
- `cmd/knowledge-worker` runs the knowledge extraction worker against the PostgreSQL ingestion queue.
- `internal/httpapi` owns transport concerns and standard response envelopes.
- `internal/access` owns role, permission, and scope evaluation plus the PostgreSQL access repository.
- `internal/education` is the first scoped application service.
- `internal/conversations` owns durable conversations, messages, the execution state machine, and scoped chat orchestration.
- `internal/agent_gateway` contains the internal ADK client and frontend stream translator.
- `internal/whatsapp` contains the provider-neutral channel boundary.
- `migrations` contains reversible PostgreSQL migrations.

Contracts are in `../../packages/contracts`. PostgreSQL is the source of truth. Redis is initialized and readiness-checked but is not a conversation store.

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
| `REDIS_URL` | no | `redis://localhost:6379/0` | Redis queue/cache connection |
| `HTTP_ADDR` | no | `:8080` | API listen address |
| `APP_ENV` | no | `development` | Runtime environment |
| `LOG_LEVEL` | no | `info` | Structured JSON log level |
| `CORS_ALLOWED_ORIGINS` | no | `http://localhost:3000` | Comma-separated exact origins |
| `AGENT_RUNTIME_URL` | no | empty | Internal ADK base URL |
| `AGENT_RUNTIME_SERVICE_TOKEN` | with URL | none | Internal service bearer token |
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
| `KNOWLEDGE_STORAGE_DRIVER` | no | `fs` | Knowledge source storage driver. `fs` is the only v1 value. |
| `KNOWLEDGE_STORAGE_LOCAL_ROOT` | no | `/var/lib/alulum/knowledge` | Absolute root shared by the API and worker. Must be writable by UID 65532. |
| `KNOWLEDGE_WORKER_OWNER` | no | hostname and PID | Stable lease owner identity for the worker instance. |
| `KNOWLEDGE_WORKER_BATCH` | no | `5` | Maximum jobs claimed per poll. |
| `KNOWLEDGE_WORKER_INTERVAL` | no | `2s` | Idle poll interval. |
| `KNOWLEDGE_WORKER_LEASE` | no | `60s` | Claimed job lease duration. |
| `KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT` | no | `10s` | Budget for releasing a claimed job during shutdown. |

Production authentication is intentionally not implemented until ADR-008 is decided. With no development token, private routes return `503 AUTH_UNAVAILABLE`. The development token is rejected when `APP_ENV` is neither `development` nor `test`.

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

During termination, the API first marks draining so `/health/ready` returns `503` while `/health/live` remains `200`. It stops admitting work, allows in-flight requests to drain for `SHUTDOWN_DRAIN`, then shuts down the HTTP server, execution monitor, and recovery worker within `SHUTDOWN_TIMEOUT`. A process that exceeds this budget remains subject to PostgreSQL lease recovery on restart.

Current migration version is 5. Migration 2 adds conversation ownership, the owner/unit access index, agent-run output linkage, and a partial unique constraint that permits only one queued or running execution per conversation. Migration 3 persists the validated tool policy on each execution. Migration 4 adds durable conversation-scoped idempotency keys, canonical request fingerprints, and explicit retry causation. Migration 5 adds PostgreSQL execution leases, heartbeats, fencing generations, durable event prefixes, and recovery audit records. Existing active rows at migration time are marked for manual review instead of being assumed dead.

## Knowledge worker

`cmd/knowledge-worker` consumes the PostgreSQL extraction queue that the API writes when it creates a document or version. PostgreSQL is the queue; Redis is not required. The worker is the same image with a command override and must share `KNOWLEDGE_STORAGE_LOCAL_ROOT` with the API:

```sh
go run ./cmd/knowledge-worker

docker build --tag alulum-api:dev .
docker run --rm --env-file .env \
  --entrypoint /app/knowledge-worker \
  -v alulum-knowledge:/var/lib/alulum/knowledge \
  alulum-api:dev
```

The image creates `/var/lib/alulum/knowledge` owned by UID/GID 65532 and keeps the API as the default entrypoint. Compose wiring for the worker is owned by K9 and is not started automatically by the current local stack.

Queue and lease behavior: the worker polls `KNOWLEDGE_WORKER_INTERVAL`, claims up to `KNOWLEDGE_WORKER_BATCH` jobs that are queued or whose lease has expired using `FOR UPDATE SKIP LOCKED`, and leases each claim for `KNOWLEDGE_WORKER_LEASE`. A claim increments `attempts` and `fencing_generation` and records `KNOWLEDGE_WORKER_OWNER`. Every completion or failure write is fenced by the claimed generation and also verifies the version is still processing and the document is not archived, so a reclaim, archive, or stale worker cannot write.

Extraction: TXT, MD, CSV, and DOCX sources are opened through the K2 `ObjectStore`, validated, and extracted with the configured limits. Logs contain job, version, and document IDs, attempts, fencing generation, and stable codes only. Object keys, filesystem paths, parser internals, secrets, and extracted content are never logged.

Retry and failure: permanent validation or extraction errors record one stable failure code (`UNSUPPORTED_TYPE`, `EXTRACT_CORRUPT`, `EXTRACT_EMPTY`, `EXTRACT_TOO_LARGE`) and finish the job. Transient storage and database failures keep or release the lease and retry after 5s on attempt 1 and 30s on attempt 2. After the third attempt the job and version are terminal with `SOURCE_UNAVAILABLE` or `INTERNAL`. Archive cancels queued and leased jobs and increments their fencing generation. On SIGTERM or SIGINT the worker stops claiming and releases a claimed job back to the queue as retryable; the job identity is stable, so shutdown never creates a duplicate job or partial extraction.

Focused worker tests:

```sh
go test -race ./internal/knowledge -run 'TestKnowledgeWorker' -count=1
TEST_DATABASE_URL="$DATABASE_URL" go test -race ./internal/knowledge -run 'TestKnowledgeWorker' -count=1
```

The PostgreSQL-enabled run creates its own temporary schema and drops it afterwards.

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

The API renews execution leases every `AGENT_HEARTBEAT_INTERVAL` (default `5s`) while a run is active. The desired lease duration is `AGENT_LEASE_DURATION` (default `20s`). Recovery scans every `RECOVERY_INTERVAL`, waits until `RECOVERY_RUNTIME_GRACE` after the runtime deadline before cancelling, and processes at most `RECOVERY_BATCH_SIZE` rows per scan. PostgreSQL is authoritative even when Redis is unavailable.

The internal knowledge endpoint resolves `request_id` to an active run, verifies its trigger message belongs to the same conversation, loads the run's persisted tool policy, reloads current RBAC permissions for the conversation owner, and restricts retrieval to the conversation's education unit. It uses PostgreSQL full-text ranking over `knowledge_chunks.search_vector`. It does not perform vector retrieval. Results require both document and version to be published, a non-null publication time, non-archived status, and a currently valid date range.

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
- Production authentication remains blocked by ADR-008. See [authentication-decision.md](docs/authentication-decision.md).
- Docker Compose coordination details are in [docker-compose-plan.md](docs/docker-compose-plan.md).
- Public message submission idempotency and terminal replay are durable in PostgreSQL. See [idempotency.md](docs/idempotency.md).
- WAHA implementation must satisfy `internal/whatsapp.Adapter`; public APIs must not expose WAHA payloads.
