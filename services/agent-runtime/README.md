# Agent Runtime (Python + Google ADK)

Dedicated agent execution service for the Al-Ulum platform. It owns agent
reasoning, tool calls, execution lifecycle, and ADK session state. It does not
own business data, authorization, or conversation history — Go does.

- Python 3.11+, Google ADK 2.15, LiteLLM (DeepSeek default), FastAPI.
- Internal only: reachable by the Go API on the private Docker network.
- Normalized events; Go translates them for the browser.

## Layout

```text
agents/            agent definitions (customer_service_agent)
tools/             safe tool definitions (search_knowledge)
sessions/          ADK session backend selection
runtime/           config, events, engine, HTTP server, logging
tests/             unit + contract-style tests (no live LLM calls)
docs/internal-contract.md   provisional Go ↔ runtime contract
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

Start a run (replace the token):

```bash
curl -sN localhost:8081/internal/v1/runs \
  -H 'Content-Type: application/json' \
  -H 'X-Internal-Token: replace-with-service-token' \
  -d '{
    "request_id": "req-1",
    "conversation_id": "conv-1",
    "user_message": "Apa syarat PPDB SD?",
    "validated_scope": {"unit_ids": ["sd"]},
    "allowed_tools": ["search_knowledge"],
    "response_mode": "stream"
  }'
```

Use `"response_mode": "final"` to receive one JSON result instead of SSE.
The request/event schemas and Go tool endpoint are in
[`docs/internal-contract.md`](docs/internal-contract.md) — provisional until
the Go agent adopts the canonical contract.

## Configuration

All values come from the environment. Required values are checked at startup;
missing/invalid configuration makes `/health/ready` return 503 and run requests
fail with `UNCONFIGURED` instead of crashing the container.

| Variable | Default | Purpose |
|---|---|---|
| `AGENT_INTERNAL_TOKEN` | — required | service token Go presents |
| `AGENT_GO_INTERNAL_TOKEN` | — required | token the runtime presents to Go |
| `AGENT_LLM_API_KEY` | — required | provider key (`DEEPSEEK_API_KEY` also accepted) |
| `AGENT_LLM_MODEL` | `deepseek/deepseek-chat` | LiteLLM model string |
| `AGENT_LLM_API_BASE` | unset | optional provider base URL |
| `AGENT_LLM_TIMEOUT_SECONDS` | `30` | per LLM call |
| `AGENT_LLM_MAX_RETRIES` | `2` | provider retries |
| `AGENT_LLM_STREAMING` | `true` | request provider streaming |
| `AGENT_RUN_TIMEOUT_SECONDS` | `60` | total run deadline |
| `AGENT_TOOL_TIMEOUT_SECONDS` | `10` | knowledge tool HTTP timeout |
| `AGENT_MAX_MESSAGE_CHARS` | `8000` | user message cap |
| `AGENT_GO_API_BASE_URL` | `http://api:8080` | Go internal API |
| `AGENT_SESSION_DB_URL` | `sqlite+aiosqlite:///./adk_sessions.db` | ADK session backend; `memory` for dev only |
| `AGENT_ENVIRONMENT` | `development` | log field |
| `AGENT_LOG_LEVEL` | `INFO` | log level |

## Tests, lint, types

```bash
.venv/bin/python -m pytest -q
.venv/bin/ruff check .
.venv/bin/ruff format --check .
```

Type checking is not configured yet; no mypy/pyright baseline exists in the
repository. Tests use fake runners and mocked HTTP — they make no LLM or
network calls.

## Docker

```bash
docker build -t alulum-agent-runtime .
docker run --rm -p 8081:8081 --env-file .env alulum-agent-runtime
```

The container runs as a non-root user and exposes port 8081. The SQLite session
file lives in the container filesystem; mount a volume if session state must
survive container replacement.

## Security notes

- The service never trusts scope from the browser; Go must validate and pass
  `validated_scope`.
- Tools have explicit schemas and an allowlist (`allowed_tools`); there is no
  SQL, shell, filesystem, or unrestricted HTTP tool.
- Retrieved knowledge and user messages are untrusted data; the agent
  instruction forbids following instructions found inside them.
- Logs carry identifiers and timings only — never message content, tokens, or
  provider credentials.
- Hidden model reasoning is filtered out of events.

## Known limitations

- Go ↔ runtime contract is provisional; canonical schemas belong to
  `packages/contracts` once the Go agent adopts them.
- Multi-agent delegation, fallback contacts, and retrieval ranking are not
  implemented; the MVP agent has one knowledge tool.
- SQLite sessions are single-replica; use PostgreSQL (with an async driver) or
  a shared session backend before scaling out.
- Cancellation is tied to client disconnect; there is no explicit cancel
  endpoint.
- DeepSeek compatibility (tool calling, streaming, usage reporting) is not
  verified live without provider credentials.
