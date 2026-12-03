# Runtime Operations and Handover Notes

Contract: v1.1, aligned with the canonical schemas in the backend worktree
(`packages/contracts/events/agent-runtime.*.v1.schema.json`). The schemas are
owned by the Go backend; this service only implements them.

## Sessions

`AGENT_SESSION_DB_URL` selects the ADK session backend.

- `sqlite+aiosqlite:///./adk_sessions.db` (default): durable across process
  restarts on one container, but **single-replica only**. Two containers using
  the same SQLite file will corrupt or lock it.
- `memory`: tests/local development only; state is lost on restart.
- PostgreSQL proposal (future): set
  `AGENT_SESSION_DB_URL=postgresql+asyncpg://<user>:<password>@<host>:5432/<db>`
  and add `asyncpg` to the runtime image. ADK's SQLAlchemy-backed session
  service creates its own tables. Use one schema/database for the runtime,
  a dedicated least-privilege role, TLS, backups, and a connection pool sized
  to the replica count. Do not point ADK at the Go application database role.
- Multi-replica deployments require a shared session backend and shared
  idempotency storage (Redis) before scaling horizontally.

The SQLite file lives in the container filesystem unless a volume is mounted;
mount `/app` or a dedicated data directory in Compose if restart durability is
required.

## Service-to-service token

Canonical transport: `Authorization: Bearer <token>` on every
`/internal/v1/*` request. Health endpoints are unauthenticated and must stay on
the private Docker network.

| Runtime env | Purpose |
|---|---|
| `AGENT_INTERNAL_TOKEN` | token Go presents to this service; maps to Go's `AGENT_RUNTIME_SERVICE_TOKEN` |
| `AGENT_GO_INTERNAL_TOKEN` | token this service presents to Go's internal knowledge endpoint |

- Generate tokens with at least 32 random bytes (e.g. `openssl rand -hex 32`).
- Never commit tokens; inject via Compose secrets or the deployment secret
  store. Logs never include the header value.
- Rotation today: update the runtime token and Go's `AGENT_RUNTIME_SERVICE_TOKEN`
  together, then restart both. There is no dual-token overlap window, so rotate
  during a maintenance window. A future improvement is accepting current +
  previous tokens for one deploy cycle.
- Rotate the Go-side knowledge token separately when that endpoint lands.
- The browser must never receive either token.

## Streaming and request limits

- The 256 KiB request-body cap is enforced by ASGI middleware that counts the
  actual body stream, not only `Content-Length`. Chunked/streamed bodies without
  that header are rejected with `413 REQUEST_TOO_LARGE`.
- SSE emits `: keepalive` comment lines every `AGENT_SSE_HEARTBEAT_SECONDS`
  (default 15) while waiting for the next runtime event. Go's event reader
  ignores comment lines, so this does not change the event contract.
- `allowed_tools` entries are capped at 64 characters each in addition to the
  canonical 64-entry count and name pattern.

## Cancellation

- Go cancels the HTTP request context when the caller disconnects or the
  frontend cancels. The runtime observes client disconnect between events,
  stops iterating, and closes the ADK run generator.
- The engine makes a best-effort `run.cancelled` emission with error code
  `CANCELLED` before unwinding. The HTTP client is usually already gone, so Go
  should also persist `cancelled` from its request context.
- There is no explicit `DELETE /runs/{id}` endpoint. Adding one requires a run
  registry and an `abort_signal`; it is not part of the MVP.
- Provider cancellation depends on LiteLLM/ADK propagating the cancelled
  coroutine. Verify during the provider spike.
- Timeout is a separate terminal event: `run.failed`, status `timed_out`,
  error code `TIMEOUT`, based on the request's `timeout_ms` budget (capped by
  `AGENT_RUN_TIMEOUT_SECONDS`).

## Idempotency

- `Idempotency-Key` must equal `request_id` when supplied; a mismatch is
  `400 INVALID_REQUEST`.
- Duplicate `request_id` values within `AGENT_IDEMPOTENCY_TTL_SECONDS`
  (default 600) return `409 RUN_CONFLICT` and do not start another execution.
- The guard is per-process memory, bounded to 10,000 entries. Before running
  multiple replicas, move it to Redis or another shared store.
- The Go client currently treats non-2xx as `RuntimeError` and does not replay;
  `RUN_CONFLICT` therefore surfaces as a failure. If replay is needed later,
  Go can recover via `GET /api/v1/ai/runs/{id}`.

## Dependencies

- `requirements.lock` is the production-only lock (Docker image).
- `requirements-dev.lock` is the verified full development environment.
- Regenerate after dependency changes:
  `pip freeze > requirements.lock` from a runtime-only venv, and
  `pip freeze > requirements-dev.lock` from the dev venv.

## Provider spike (blocked)

`scripts/provider_spike.py` performs one real text/tool/streaming call against
the configured provider and a localhost knowledge stub. It is opt-in and
requires an explicitly approved credential:

```bash
AGENT_LIVE_PROVIDER_TEST=1 AGENT_LLM_API_KEY=... \
  .venv/bin/python scripts/provider_spike.py
```

It was **not executed** in this session because no credential was explicitly
approved. Do not treat DeepSeek tool-calling/streaming/usage as verified until
this script passes.

## Known operational gaps

- No metrics/tracing exporter yet; structured JSON logs carry `request_id`,
  `trace_id`, `conversation_id`, `run_id`, durations, tool names, and error
  codes.
- No explicit run registry or cancel endpoint.
- Canonical knowledge retrieval schema is not yet in `packages/contracts`.
- Readiness checks configuration/session construction, not a live provider or
  database round-trip, to avoid expensive calls.
