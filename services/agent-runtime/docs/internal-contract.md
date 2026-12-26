# Internal ADK Contract Implementation Notes

**Canonical owner: Go backend.** The canonical schemas are
`packages/contracts/events/agent-runtime.request.v1.schema.json` and
`packages/contracts/events/agent-runtime.event.v1.schema.json` (contract
version **1.1**), plus the error schema, and the knowledge search schemas
`packages/contracts/events/knowledge-search.{request,response,error}.v1.schema.json`.
This document records how the Python runtime implements them. Do not treat this
file as canonical.

## Transport and security

- Internal HTTP only, private Docker network. The browser never reaches this
  service.
- `POST /internal/v1/runs` requires `Authorization: Bearer <service token>`.
  Missing or invalid token returns `401` with the shared error envelope.
- Go validates the user and computes `validated_scope` / `allowed_tools`.
- `Idempotency-Key`, when supplied, must equal `request_id`.
- Request bodies are capped at 256 KiB; `user_message` is capped by
  `AGENT_MAX_MESSAGE_CHARS` (default 20000).

## Request

```json
{
  "contract_version": "1.1",
  "request_id": "6f39d0c2-7d65-4a4e-9c2e-0f5a1b2c3d4e",
  "trace_id": "trace-1",
  "conversation_id": "3f6c2b1a-9d8e-4c7b-8a6f-1e2d3c4b5a69",
  "channel": "web",
  "user_message": "Apa syarat PPDB SD?",
  "locale": "id-ID",
  "context": {"user_id": "optional-opaque-id"},
  "validated_scope": {"type": "all_units"},
  "allowed_tools": ["search_knowledge"],
  "response_mode": "stream",
  "timeout_ms": 60000
}
```

| Field | Notes |
|---|---|
| `contract_version` | required, `"1.1"` |
| `request_id` | required, 1–128 chars; no surrounding whitespace/line breaks, never normalized; durable Go execution UUID and idempotency key |
| `trace_id` | required, 1–64 chars; same no-surrounding-whitespace rule |
| `conversation_id` | required UUID; used as the ADK session ID |
| `channel` | required, `web` or `whatsapp` |
| `user_message` | required, 1–20000 characters (Unicode code points) after trim |
| `locale` | required, `id-ID` |
| `context` | optional JSON object, max 32 KiB serialized; `user_id` selects ADK session ownership |
| `validated_scope` | required; `type` is `system`, `all_units`, `selected_units`, or `unit`; `education_unit_ids` must be unique UUIDs. `system`/`all_units` allow none, `unit` requires exactly one, `selected_units` requires at least one |
| `allowed_tools` | required list, max 64, unique, `^[a-z][a-z0-9_]*$` |
| `response_mode` | required, `stream` only |
| `timeout_ms` | required, 1–300000; total execution budget |

Unknown fields are rejected with `422 INVALID_REQUEST`.

**Runtime-only constraints:** the serialized `context` cap (32 KiB), the
actual-body 256 KiB request cap (chunked bodies included), and a 64-character
cap per `allowed_tools` entry are enforced by Python where JSON Schema cannot
express equivalent byte/stream semantics. SSE `: keepalive` comments may appear
between events; they are not events and are ignored by the Go reader.


## Response stream

`200 text/event-stream`. Each `data:` line is one JSON event matching the
canonical v1.1 event schema; a blank line ends an event.

```text
event: message.delta
data: {"contract_version":"1.1","run_id":"...","event_type":"message.delta","agent_id":"customer_service_agent","status":"streaming","timestamp":"2026-12-03T04:00:00+00:00","content_delta":"Halo"}
```

Envelope fields: `contract_version`, `run_id`, `event_type`, `agent_id`,
`status`, `timestamp`, plus only the type-specific canonical fields:

| Event | Required extra fields |
|---|---|
| `message.delta` | `content_delta` (user-visible text only, min length 1) |
| `tool.started`, `tool.completed` | `tool_name` |
| `run.failed`, `run.cancelled` | `error_code` |
| `message.completed` | optional `evidence` |
| `run.completed` | optional `usage` |
| `run.started` / `agent.started` | optional `session_id` (opaque ADK session) |

Valid `status` values: `pending`, `running`, `streaming`, `completed`,
`failed`, `cancelled`, `timed_out`. Tool completion uses `completed`/`failed`.
No extra keys are emitted: no `schema_version`, request/trace IDs, tool-call
IDs, raw tool responses, or hidden reasoning.

The stream emits `run.started`, `agent.started`, zero or more progress/message
events, then exactly one terminal `run.completed`, `run.failed`, or
`run.cancelled`. No event follows the terminal event.

- Provider failure: `run.failed`, status `failed`, `error_code`
  `PROVIDER_ERROR`.
- Budget expiry: `run.failed`, status `timed_out`, `error_code` `TIMEOUT`.
- Cancellation: best-effort `run.cancelled`, status `cancelled`,
  `error_code` `CANCELLED` when the HTTP request is cancelled.

Evidence is identifiers only (`source_id`, optional `document_title`,
`reference`); chunk content is never emitted. Usage is canonical:
`provider`, `model`, `input_tokens`, `output_tokens`, optional
`estimated_cost_usd` (not computed here).

## HTTP error envelope

Non-2xx responses reuse the shared API envelope:

```json
{"error": {"code": "INVALID_REQUEST", "message": "Request validation failed."}}
```

Stable codes used here: `INVALID_REQUEST`, `UNAUTHORIZED`,
`REQUEST_TOO_LARGE`, `RUN_CONFLICT`, `ADK_UNAVAILABLE`, `INTERNAL_ERROR`.
`RUN_CONFLICT` is returned for a duplicate `request_id` within the TTL window.

## Runtime → Go knowledge retrieval (canonical)

Canonical schemas, owned by Go, in `packages/contracts`:

- `events/knowledge-search.request.v1.schema.json`
- `events/knowledge-search.response.v1.schema.json`
- `events/knowledge-search.error.v1.schema.json` (shared error envelope)
- openapi: `POST /internal/v1/knowledge/search`

`POST {AGENT_GO_API_BASE_URL}/internal/v1/knowledge/search` with
`Authorization: Bearer {AGENT_GO_INTERNAL_TOKEN}`.

```json
{"request_id": "6f39d0c2-...", "query": "syarat ppdb sd", "limit": 5}
```

The outgoing body carries exactly `request_id`, trimmed `query`, and `limit`.
**The runtime deliberately does not send scope, caller identity, permissions,
or unit IDs.** Go resolves the validated scope from the persisted run
identified by `request_id`, so caller-supplied scope cannot become privilege
escalation.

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

Only published, valid, unit-authorized knowledge is returned by Go. The
runtime keeps at most 5 results, truncates `title` to 300 and `content` to 1,200
characters, drops unknown fields and results missing canonical metadata, and
keeps `score` as a ranking signal only — never as confidence.

Contract enforcement in `tools/knowledge.py`:

- The outgoing payload is validated against the canonical request schema
  before any HTTP call; a violation returns `INVALID_REQUEST` without a request.
- The normalized response (`{"results": [...]}`) is validated against the
  canonical response schema; a violation returns `KNOWLEDGE_INVALID_RESPONSE`.
- Payloads that cannot be normalized at all (no `results` array) return
  `KNOWLEDGE_INVALID_RESPONSE`.
- HTTP errors, transport errors, timeouts, and non-JSON bodies return the
  sanitized `{"status": "error", "error_code": "KNOWLEDGE_UNAVAILABLE"}`;
  upstream error text, SQL, filesystem paths, and credentials are never
  forwarded.
- Schema source: `AGENT_CONTRACTS_DIR` (image default
  `/app/packages/contracts`), otherwise the nearest ancestor
  `packages/contracts` (repository checkout or vendored copy). Both
  `knowledge-search.request.v1.schema.json` and
  `knowledge-search.response.v1.schema.json` are required. A configured or
  unreachable schema root raises and readiness reports config invalid; the
  runtime never skips validation.

Current limitations, stated exactly:

- Retrieval is PostgreSQL full-text only. The runtime sends no embedding and
  there is no vector or hybrid retrieval path in this endpoint.
- The runtime does not authenticate users or compute scope; Go owns both.
- Contract behavior is covered by deterministic mock-transport tests only. No
  live Go API or published-corpus acceptance run is claimed here.

## Alignment log (provisional v1.0 → canonical v1.1)

Resolved mismatches:

| Area | Before | Now |
|---|---|---|
| Version field | `schema_version: "1"` | `contract_version: "1.1"` on requests and events |
| Auth | `X-Internal-Token` | `Authorization: Bearer <token>` |
| Context field | `validated_context` | `context` |
| Scope | free-form object | strict `validated_scope.type` + UUID `education_unit_ids` |
| Scope cardinality | any list accepted | `unit` = exactly 1, `selected_units` ≥ 1, `system`/`all_units` = none |
| Identifiers | trimmed/normalized | surrounding whitespace and line breaks rejected; never normalized |
| Required fields | `trace_id` optional | `trace_id` and `timeout_ms` required |
| Response mode | `stream` or `final` | `stream` only |
| Event extras | request/trace/conversation IDs, `tool_call_id`, `message` | removed; canonical fields only |
| Event status | `ok`/`error` | canonical enum, including `timed_out`/`cancelled` |
| Usage | `prompt_tokens`/`completion_tokens`/`total_tokens` | `provider`, `model`, `input_tokens`, `output_tokens` |
| Failure events | `message` text | `error_code` only; timeout is `run.failed`/`timed_out` |
| Terminal events | `run.completed`/`run.failed` | plus `run.cancelled`; exactly one, no events after |
| Idempotency | none | duplicate `request_id` → `409 RUN_CONFLICT` (TTL memory) |
| Error envelope | `request_id` optional | `request_id` always included |
| Tool input | forwarded caller scope | `request_id`, trimmed `query`, `limit` only; Go resolves scope |
| Session mapping | absent | `session_id` on `run.started` |

Knowledge search is now canonical: `packages/contracts/events/knowledge-search.*.v1.schema.json`
plus the OpenAPI route exist in this repository and are baked into the runtime
image at `/app/packages/contracts`. The runtime always validates both the
request and the normalized response against them and fails closed if either
schema is missing.

## Timeouts, cancellation, idempotency

- `timeout_ms` is the total budget; the runtime uses
  `min(timeout_ms, AGENT_RUN_TIMEOUT_SECONDS * 1000)`.
- Per-LLM-call timeout/retries: `AGENT_LLM_TIMEOUT_SECONDS`,
  `AGENT_LLM_MAX_RETRIES`.
- Knowledge tool timeout: `AGENT_TOOL_TIMEOUT_SECONDS`.
- Client disconnect stops SSE consumption only; the execution task continues
  and persists its terminal result. Cancellation is explicit through
  `POST /internal/v1/runs/{request_id}/cancel`.
- Duplicate `request_id` admission is atomic in the durable registry and
  returns `409 RUN_CONFLICT` with the existing snapshot; no second engine
  invocation.
- P8.3 status/cancel/admission details are in
  [`control-contract.md`](control-contract.md).
