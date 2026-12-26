# Agent Runtime (Python + Google ADK)

Dedicated agent execution service for the Al-Ulum platform. It owns agent
reasoning, tool calls, execution lifecycle, and ADK session state. It does not
own business data, authorization, or conversation history — Go does.

- Python 3.11+, Google ADK 2.15, LiteLLM (DeepSeek default), FastAPI.
- Internal only: reachable by the Go API on the private Docker network.
- Implements canonical Go ↔ ADK contract **v1.1**; Go owns the schemas.

## Layout

```text
agents/            agent definitions (customer_service_agent)
tools/             safe tool definitions (search_knowledge)
sessions/          ADK session backend selection
runtime/           config, events, engine, HTTP server, logging
tests/             unit, contract, and end-to-end integration tests
scripts/           opt-in live provider spike and Indonesian grounded evaluation
eval/              synthetic published-knowledge corpus and Indonesian FAQ cases
docs/internal-contract.md   implementation notes for the Go run/event contract
docs/control-contract.md    P8.3 status/cancel/admission contract
docs/operations.md          sessions, tokens, cancellation, idempotency
```

## Local setup

```bash
cd services/agent-runtime
python3.11 -m venv .venv
.venv/bin/pip install -r requirements-dev.txt
cp .env.example .env
# edit .env: AGENT_INTERNAL_TOKEN, AGENT_GO_INTERNAL_TOKEN, AGENT_LLM_API_KEY
set -a && . ./.env && set +a
.venv/bin/uvicorn runtime.server:app --host 0.0.0.0 --port 8081
```

Health checks:

```bash
curl -s localhost:8081/health/live
curl -s localhost:8081/health/ready   # 503 until required config is present
```

Start a run:

```bash
curl -sN localhost:8081/internal/v1/runs \
  -H 'Content-Type: application/json' \
  -H 'Accept: text/event-stream' \
  -H 'Authorization: Bearer replace-with-service-token' \
  -H 'Idempotency-Key: 6f39d0c2-7d65-4a4e-9c2e-0f5a1b2c3d4e' \
  -d '{
    "contract_version": "1.1",
    "request_id": "6f39d0c2-7d65-4a4e-9c2e-0f5a1b2c3d4e",
    "trace_id": "trace-1",
    "conversation_id": "3f6c2b1a-9d8e-4c7b-8a6f-1e2d3c4b5a69",
    "channel": "web",
    "user_message": "Apa syarat PPDB SD?",
    "locale": "id-ID",
    "context": {},
    "validated_scope": {"type": "all_units"},
    "allowed_tools": ["search_knowledge"],
    "response_mode": "stream",
    "timeout_ms": 60000
  }'
```

The response is SSE. Each `data:` line is one JSON event matching canonical
contract v1.1; exactly one terminal `run.completed`, `run.failed`, or
`run.cancelled` is emitted, with no events after it. `final` JSON is not part
of the contract.

Schema notes and integration expectations: [`docs/internal-contract.md`](docs/internal-contract.md).
Operations: [`docs/operations.md`](docs/operations.md).

## Configuration

All values come from the environment. Missing/invalid required values make
`/health/ready` return 503 and run requests fail with `503 ADK_UNAVAILABLE`
instead of crashing the container.

| Variable | Default | Purpose |
|---|---|---|
| `AGENT_INTERNAL_TOKEN` | — required | bearer token Go presents |
| `AGENT_GO_INTERNAL_TOKEN` | — required | bearer token the runtime presents to Go |
| `AGENT_LLM_API_KEY` | — required | provider key (`DEEPSEEK_API_KEY` also accepted) |
| `AGENT_LLM_MODEL` | `deepseek/deepseek-chat` | LiteLLM model string |
| `AGENT_LLM_API_BASE` | unset | optional provider base URL |
| `AGENT_LLM_TIMEOUT_SECONDS` | `30` | per LLM call |
| `AGENT_LLM_MAX_RETRIES` | `2` | provider retries |
| `AGENT_LLM_STREAMING` | `true` | request provider streaming |
| `AGENT_RUN_TIMEOUT_SECONDS` | `300` | upper bound on the request `timeout_ms` budget |
| `AGENT_TOOL_TIMEOUT_SECONDS` | `10` | knowledge tool HTTP timeout |
| `AGENT_CONTRACTS_DIR` | image `/app/packages/contracts`; source checkout `packages/contracts` | canonical schema root. Both `events/knowledge-search.request.v1.schema.json` and `events/knowledge-search.response.v1.schema.json` are required. Startup readiness reports config invalid and the knowledge tool raises when the configured directory (or an unreachable default) lacks them; validation is never skipped. |
| `AGENT_SSE_HEARTBEAT_SECONDS` | `15` | `: keepalive` interval while waiting for the next event |
| `AGENT_DATA_DIR` | `./data` | runtime data root. The container image sets `/data`. |
| `AGENT_RUN_REGISTRY_DB` | `<AGENT_DATA_DIR>/adk_runs.db` | deterministic durable run registry. An override must use that exact file below the data root. |
| `AGENT_REQUIRE_PERSISTENT_STORAGE` | `false` | reject startup unless `AGENT_DATA_DIR` is a mount. The container image sets `true`. |
| `AGENT_RUN_RETENTION_SECONDS` | `604800` | terminal-result retention (7 days) |
| `AGENT_CANCEL_GRACE_SECONDS` | `10` | force-cancel grace after an abort request |
| `AGENT_RUNTIME_INSTANCE_ID` | generated | instance identity used for restart reconciliation |
| `AGENT_MAX_MESSAGE_CHARS` | `20000` | user message cap (canonical maximum) |
| `AGENT_GO_API_BASE_URL` | `http://api:8080` | Go internal API |
| `AGENT_SESSION_DB_URL` | `<AGENT_DATA_DIR>/adk_sessions.db` | ADK session backend. The container image stores it below `/data`; `memory` is for tests. |
| `AGENT_ENVIRONMENT` | `development` | log field |
| `AGENT_LOG_LEVEL` | `INFO` | log level |

## Tests, lint, types

```bash
.venv/bin/python -m pytest -q
.venv/bin/ruff check .
.venv/bin/ruff format --check .
```

The canonical schemas live in this repository at `packages/contracts`. The
image vendors a byte-identical copy under
`services/agent-runtime/packages/contracts` (checked by a parity test when the
repository root copy is present). To validate events and requests against
another checkout:

```bash
# Point at another checkout/worktree that contains packages/contracts
AGENT_CONTRACTS_DIR=../../../packages/contracts .venv/bin/python -m pytest -q
```

Without that variable the runtime walks ancestors for `packages/contracts`
(repository checkout or the container's baked copy). Schema tests and the
knowledge client's request and response validation fail closed when required
schemas are missing or invalid; there is no silent validation skip. Tests use
scripted ADK runners and mocked HTTP — no LLM or network calls.

CI sets `AGENT_CONTROL_SCHEMA`, `AGENT_CONTRACTS_DIR`, and
`AGENT_REQUIRE_CONTRACT_SCHEMAS=true`, so a missing or invalid schema fails
readiness and tool tests.

Type checking is not configured yet; no mypy/pyright baseline exists in the
repository.

## Docker

```bash
docker build -t alulum-agent-runtime .
docker volume create alulum-agent-runtime-data
docker run --rm -p 8081:8081 --env-file .env \
  --mount type=volume,source=alulum-agent-runtime-data,target=/data \
  alulum-agent-runtime
```

The image installs the production-only `requirements.lock`, runs as a non-root
user, and exposes port 8081. It sets `AGENT_DATA_DIR=/data` and
`AGENT_REQUIRE_PERSISTENT_STORAGE=true`, so startup fails unless `/data` is a
persistent mount writable by the image user. The registry, SQLite WAL/SHM
sidecars, and default session database are stored together on that mount.

The image also copies canonical contracts to `/app/packages/contracts` and sets
`AGENT_CONTRACTS_DIR=/app/packages/contracts`. A missing or incomplete baked
contracts directory makes `/health/ready` return 503 and run endpoints fail
closed with `503 ADK_UNAVAILABLE`; it never skips schema validation. An explicit
`AGENT_CONTRACTS_DIR` override still works when it contains both required
knowledge-search schemas.

`deploy/docker-compose.persistence.example.yml` shows the named-volume setup.
Do not use NFS, SMB, or another network filesystem for this SQLite volume.

## Security notes

- Go validates users/scope; the runtime never trusts browser-derived scope.
- The tool sends only the Go `request_id`; Go resolves the validated scope from
  the persisted run. The runtime cannot escalate unit access.
- Request bodies are counted from the actual ASGI stream, so chunked requests
  without `Content-Length` are also capped at 256 KiB.
- SSE emits `: keepalive` comments every `AGENT_SSE_HEARTBEAT_SECONDS` while the
  model is thinking, preventing idle-proxy timeouts.
- Tools have explicit schemas and an allowlist; there is no SQL, shell,
  filesystem, or unrestricted HTTP tool.
- Retrieved knowledge and user messages are untrusted data; the agent
  instruction forbids following instructions found inside them.
- Logs carry identifiers and timings only — never message content, tokens, or
  provider credentials.
- Hidden model reasoning and raw tool payloads are filtered out of events;
  evidence contains identifiers/titles only.

## Known limitations

- Live DeepSeek spike executed on 2026-12-15 through the ADK path:
  `scripts/provider_spike.py --max-calls 4` and `scripts/grounded_eval.py
  --max-calls 8` made exactly 12 provider model calls (single provider, no
  retries). Verified live: text, streaming, tool calling with canonical
  evidence, structured output, 150 ms request timeout
  (`run.failed`/`timed_out`/`TIMEOUT`), token usage, and sanitized failure on a
  localhost failing provider (`PROVIDER_ERROR`). The Indonesian eval over 4
  synthetic published chunks passed 3/4 cases: both refusals and one grounded
  citation passed; `grounded_ppdb_sd_requirements` called the tool and cited
  the right source but matched 2/3 strict expected-fact substrings. Live
  DeepSeek cancel/abort, rate-limit/retry behavior, live Go API retrieval, and
  embeddings remain unverified. Sanitized evidence was kept outside the repo.
- Canonical `run.completed.usage` reflects the final model response in a
  multi-call tool run; the spike wrapper also records summed token counts.
- `POST /internal/v1/knowledge/search` follows the canonical contract in
  `packages/contracts`:
  `events/knowledge-search.request.v1.schema.json`,
  `events/knowledge-search.response.v1.schema.json`, and
  `events/knowledge-search.error.v1.schema.json`. The runtime sends only
  `request_id`, trimmed `query`, and `limit`; Go answers with published,
  same-unit chunks of at most 1,200 characters. The client always validates its
  own request and its normalized response against the required schemas
  (`AGENT_CONTRACTS_DIR`, otherwise the nearest repository/vendored
  `packages/contracts`) and fails closed if either required schema is missing.
- Knowledge search limitations that still hold: retrieval is PostgreSQL
  full-text only, there is no embedding or vector retrieval path in the
  runtime, and the runtime does not authenticate users or scope — Go resolves
  `request_id` to the persisted run before searching. No end-to-end
  published-corpus acceptance run against a live Go API has been executed in
  this repository; the contract is exercised with mock transports.
- Durable registry is SQLite and single-replica; keep `AGENT_DATA_DIR` on one
  local persistent volume. A shared PostgreSQL registry and distributed task
  ownership are required before multiple runtime replicas.
- Cancellation uses the ADK abort signal plus a grace watchdog. Provider abort
  behavior still requires live verification.
- The status/cancel control contract has provisional details awaiting Agent 2
  confirmation; see `docs/control-contract.md`.
- Multi-agent delegation and fallback-contact tools are not implemented.
