# Internal ADK Contract (Provisional)

**Status: provisional.** The Go backend owns the canonical contract. This
document describes what the runtime implements so the Go agent can adopt,
adjust, or replace it. Breaking changes bump `schema_version`.

## Transport and security

- Internal HTTP only, private Docker network. The browser never reaches this
  service.
- Every endpoint except `/health/*` requires `X-Internal-Token` with the shared
  service token. Missing or invalid token returns `401`.
- Go validates the user and computes `validated_scope` / `allowed_tools`.
  The runtime never trusts browser-supplied scope.
- Request bodies are capped at 256 KiB; `user_message` is capped by
  `AGENT_MAX_MESSAGE_CHARS` (default 8000).

## Endpoint: start a run

`POST /internal/v1/runs`

```json
{
  "request_id": "req-1",
  "trace_id": "trace-1",
  "conversation_id": "conv-1",
  "channel": "whatsapp",
  "user_message": "Apa syarat PPDB SD?",
  "locale": "id-ID",
  "validated_context": {"user_id": "uuid", "unit_ids": ["sd"]},
  "validated_scope": {"unit_ids": ["sd"]},
  "allowed_tools": ["search_knowledge"],
  "response_mode": "stream"
}
```

| Field | Required | Notes |
|---|---|---|
| `request_id` | yes | 1–128 chars, `[A-Za-z0-9._:-]`, starts alphanumeric |
| `trace_id` | no | same charset; propagated to events and logs |
| `conversation_id` | yes | same charset; used as the ADK session ID |
| `channel` | no | opaque label, max 32 chars (default `api`) |
| `user_message` | yes | non-blank after trim |
| `locale` | no | default `id-ID` |
| `validated_context` | no | JSON object, max 32 KiB; `user_id` is used for ADK session ownership |
| `validated_scope` | no | JSON object, max 8 KiB; forwarded to knowledge tools |
| `allowed_tools` | no | allowlist; unknown/absent tools are refused at call time |
| `response_mode` | no | `stream` (default) or `final`; unknown fields are rejected |

### `stream` response

`200 text/event-stream`. Each frame:

```text
event: message.delta
data: {"schema_version":"1","event_type":"message.delta","run_id":"...","agent_id":"customer_service_agent","status":"streaming","timestamp":"2026-12-03T04:00:00+00:00","request_id":"req-1","trace_id":"trace-1","conversation_id":"conv-1","content_delta":"Halo"}
```

Order: `run.started` → `agent.started` → zero or more `message.delta`,
`tool.started`, `tool.completed` → `message.completed` → `run.completed`.
On failure the run ends with `run.failed` instead of the two completion events.
Closing the HTTP connection cancels the run.

### `final` response

`200`:

```json
{
  "run_id": "3f6c...",
  "status": "completed",
  "agent_id": "customer_service_agent",
  "message": "Jawaban akhir",
  "usage": {"prompt_tokens": 120, "completion_tokens": 40, "total_tokens": 160},
  "events": []
}
```

Failure status mapping: `UNCONFIGURED` → 503, `RUN_TIMEOUT` → 504,
`LLM_ERROR` → 502, other failures → 500. Error envelope:

```json
{"error": {"code": "LLM_ERROR", "message": "Agent execution failed."}}
```

## Event envelope

| Field | Notes |
|---|---|
| `schema_version` | `"1"` |
| `event_type` | see below |
| `run_id` | execution ID, unique per run |
| `agent_id` | `customer_service_agent` |
| `status` | `running`, `streaming`, `ok`, `error`, `completed`, `failed`, `cancelled` |
| `timestamp` | ISO-8601 UTC |
| `request_id`, `trace_id`, `conversation_id` | echoed when supplied |
| `content_delta` | `message.delta` only |
| `content` | `message.completed` only (full text) |
| `tool_name`, `tool_call_id` | tool events only |
| `usage` | `run.completed` only, when the provider reports it |
| `error_code`, `message` | `run.failed` only, sanitized |

Event types: `run.started`, `agent.started`, `agent.status`, `tool.started`,
`tool.completed`, `message.delta`, `message.completed`, `run.completed`,
`run.failed`. Hidden model reasoning is never emitted.

## Runtime → Go: knowledge search

`POST {AGENT_GO_API_BASE_URL}/internal/v1/knowledge/search` with
`X-Internal-Token`.

```json
{
  "request_id": "req-1",
  "conversation_id": "conv-1",
  "query": "syarat ppdb sd",
  "scope": {"unit_ids": ["sd"]},
  "limit": 5
}
```

```json
{
  "results": [
    {
      "chunk_id": "uuid",
      "document_id": "uuid",
      "title": "Syarat PPDB SD",
      "content": "Teks potongan dokumen...",
      "score": 0.82,
      "education_unit_id": "uuid"
    }
  ]
}
```

Only Published knowledge may be returned. The runtime keeps at most 5 results
of 1200 characters each and drops unknown fields. Upstream failures surface to
the model as `KNOWLEDGE_UNAVAILABLE`, never as internal error details.

## Reliability

- Total run timeout: `AGENT_RUN_TIMEOUT_SECONDS` (default 60) → `RUN_TIMEOUT`.
- Knowledge tool timeout: `AGENT_TOOL_TIMEOUT_SECONDS` (default 10).
- LLM timeout/retries: `AGENT_LLM_TIMEOUT_SECONDS`, `AGENT_LLM_MAX_RETRIES`.
- Go must process messages per conversation sequentially; the runtime does not
  serialize concurrent runs for the same session.
- The runtime is stateless except for ADK session state in the configured
  session backend. Conversation/message history remains Go/PostgreSQL's.
- `run_id` is unique per request; Go owns idempotency/retry of the HTTP call.

## Open points for Go

- Canonical location: move this to `packages/contracts/openapi` + JSON Schema
  when the Go agent adopts it; this file is not canonical.
- Decide whether `agent.status` is needed by the frontend translator.
- Decide the final `user_id` field location (`validated_context.user_id`
  proposed here).
- Decide whether cancellation needs an explicit endpoint; for now it is tied to
  client disconnect.
