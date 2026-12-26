# Runtime Operations and Handover Notes

Contract: v1.1, aligned with the canonical schemas in the backend worktree
(`packages/contracts/events/agent-runtime.*.v1.schema.json`). The schemas are
owned by the Go backend; this service only implements them.

## Sessions

`AGENT_SESSION_DB_URL` selects the ADK session backend.

- `sqlite+aiosqlite:///<AGENT_DATA_DIR>/adk_sessions.db` (default): durable across process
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

The registry and default session database live under `AGENT_DATA_DIR`, which
defaults to `/data` in the container image. The image also enforces a real mount
at that path, so an unmounted ephemeral container filesystem causes startup to
fail. Start with a named local volume and grant the image user write access to
the mount root. Never place this SQLite volume on NFS, SMB, or another
multi-host network filesystem.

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

- Go uses `POST /internal/v1/runs/{request_id}/cancel`; cancelling the original
  HTTP stream does **not** stop execution. The execution task continues and
  persists its terminal result.
- Active cancellation sets `cancel_requested`, requests the ADK abort signal,
  and returns `202 cancelling`. A watchdog force-cancels after
  `AGENT_CANCEL_GRACE_SECONDS`; the runtime then persists `cancelled` with
  `error_code=CANCELLED` and bounded partial content.
- Unknown request IDs create a durable cancellation tombstone
  (`ABANDONED_BEFORE_START`). A later admission for that request ID returns
  `409 RUN_CONFLICT` and never invokes the model.
- Cancellation is idempotent: active → `202`, terminal → `200` unchanged.
- On restart, active records owned by the prior instance become `interrupted`
  with `RUNTIME_INTERRUPTED` and their partial content preserved.
- Provider abort behavior depends on ADK/LiteLLM; verify during the live
  provider spike. The grace watchdog is the fallback.
- Timeout remains `run.failed`, status `timed_out`, error code `TIMEOUT`.

## Durable run registry and admission

- `AGENT_DATA_DIR` (container default `/data`) is the persistent runtime data root
  and contains `adk_runs.db`, `adk_runs.db-wal`, and `adk_runs.db-shm`.
- `AGENT_REQUIRE_PERSISTENT_STORAGE` (container default `true`) rejects startup if
  the data root is not a mount.
- `AGENT_RUN_REGISTRY_DB` (default `<AGENT_DATA_DIR>/adk_runs.db`) stores one record per Go
  `request_id`: status, runtime/session identity, bounded partial/final content,
  evidence, usage, error code, cancellation flag, and retention deadline.
- Admission is atomic: a duplicate POST returns `409 RUN_CONFLICT` with the
  existing snapshot and cannot create a second engine invocation.
- Terminal states are immutable; duplicate or delayed completion is ignored.
- Terminal results are retained for `AGENT_RUN_RETENTION_SECONDS` (7 days by
  default), then the status endpoint returns `RUN_NOT_FOUND`.
- SQLite is a single-replica store. Keep the complete data directory on one
  local persistent volume. A shared PostgreSQL store and distributed execution
  ownership are required before multiple runtime replicas.
- `Idempotency-Key` must equal `request_id` when supplied; a mismatch is
  `400 INVALID_REQUEST`.
- The Go client treats non-2xx as `RuntimeError`; recovery should use the
  status endpoint rather than replay the run POST.

## Dependencies

- `requirements.lock` is the production-only lock (Docker image).
- `requirements-dev.lock` is the verified full development environment.
- Regenerate after dependency changes:
  `pip freeze > requirements.lock` from a runtime-only venv, and
  `pip freeze > requirements-dev.lock` from the dev venv.

## Bounded provider spike and Indonesian eval

`scripts/provider_spike.py` is opt-in and requires an explicitly approved
credential. It runs at most 4 live model calls (`--max-calls`, hard cap 12,
`num_retries=0`):

```bash
AGENT_LIVE_PROVIDER_TEST=1 \
  .venv/bin/python scripts/provider_spike.py --max-calls 4 --evidence-dir /tmp/opencode/dlv05-evidence
```

Checks: tool calling + streaming text + canonical evidence (2 calls),
structured output via ADK `output_schema` (1 call), 150 ms request-budget
timeout (1 call), and a localhost failing-provider error path (0 external
calls). It never prints the key, prompts, answers, or raw payloads.

`scripts/grounded_eval.py` runs the Indonesian FAQ set in `eval/faq_id.json`
over the synthetic published-only corpus in `eval/corpus.json` through a
localhost lexical stub (no embeddings/vector retrieval):

```bash
AGENT_LIVE_PROVIDER_TEST=1 \
  .venv/bin/python scripts/grounded_eval.py --max-calls 8 --evidence-dir /tmp/opencode/dlv05-evidence
```

Execution on 2026-12-15 used exactly 12 live DeepSeek model calls (4 spike + 8
eval), ~0.00277 USD estimated from LiteLLM's bundled rates. Spike checks all
passed. Grounded eval passed 3/4 cases: both refusals and one grounded citation
passed; `grounded_ppdb_sd_requirements` called the tool and cited the right
source but matched 2/3 strict expected-fact substrings. Live DeepSeek
abort/cancel propagation, rate-limit/retry behavior, live Go API retrieval, and
embeddings remain unverified. Evidence contains sanitized metadata only.

## Known operational gaps

- `GET /internal/metrics` on the existing internal listener (`:8081`) requires
  `Authorization: Bearer <AGENT_INTERNAL_TOKEN>`; missing or invalid credentials
  return `401 UNAUTHORIZED`. It exposes three readiness gauges in Prometheus
  text format: `alulum_agent_runtime_ready`,
  `alulum_agent_runtime_config_ready`, and `alulum_agent_runtime_engine_ready`
  (`1` or `0`). It carries no configuration values or secrets. The listener
  must stay on the private network and must not be exposed publicly; denying
  `/internal/*` at the reverse proxy (Caddy) remains a deployment prerequisite
  not implemented in this repository. No tracing exporter yet. Structured JSON logs carry `request_id`,
  `trace_id`, `conversation_id`, `run_id`, durations, tool names, and error
  codes, and omit raw authentication session IDs.
- No explicit run registry or cancel endpoint.
- Canonical knowledge search schemas are in `packages/contracts` and baked into
  the image at `/app/packages/contracts`; a missing or invalid schema (including
  malformed JSON) fails readiness closed (no validation skip).
- Readiness checks configuration (including required contracts), persistent
  storage, and session/engine construction, not a live provider or database
  round-trip, to avoid expensive calls.
