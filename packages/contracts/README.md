# Cross-service contracts

Contract version: **v1 schema / contract_version 1.1**. Version 1.1 makes `timeout_ms` required and adds session, cancellation, and terminal-error requirements. The schema filenames stay stable because the major contract remains v1.

- `openapi/openapi.yaml` is the canonical public REST contract consumed by the web app.
- `events/agent-runtime.request.v1.schema.json` is the Go-to-ADK request contract.
- `events/agent-runtime.event.v1.schema.json` is the ADK-to-Go normalized event contract.
- `events/agent-runtime.error.v1.schema.json` is the canonical ADK HTTP error contract and delegates to the shared error envelope.
- `events/frontend-ui-stream.v1.schema.json` is the translated Go-to-web UI stream event contract.
- `events/knowledge-search.request.v1.schema.json`, `events/knowledge-search.response.v1.schema.json`, and `events/knowledge-search.error.v1.schema.json` define the canonical ADK-to-Go knowledge lookup contract.

## Public API conventions

The base path is `/api/v1`. Successful resources use `{ "data": ..., "meta": { ... } }`. Errors use `{ "error": { "code", "message", "request_id", "details"? } }`. Timestamps are UTC ISO 8601. List endpoints use `limit` (1-100) and `offset`, with total count in `meta.pagination`.

The only authentication mechanism currently enabled is an explicit development bearer credential. Production authentication is blocked by ADR-008. Clients must treat `503 AUTH_UNAVAILABLE` as a configuration state and must never fall back to client-derived user IDs, roles, permissions, or unit scopes.

## Internal ADK transport

Go sends `POST /internal/v1/runs` with a bearer service token, `Idempotency-Key: <request_id>`, and `Accept: text/event-stream`. `request_id` is the durable Go execution UUID and its idempotency key. `timeout_ms` is the total execution budget. ADK must return `text/event-stream`; each `data:` value is one JSON object matching the event schema. A blank line terminates an event.

The stream must emit `run.started`, zero or more progress/message events, and exactly one terminal `run.completed`, `run.failed`, or `run.cancelled`. `message.delta.content_delta` must contain user-visible answer text only. Evidence and usage should be attached to `message.completed` or `run.completed`. The `session_id` field is opaque and lets Go map the ADK session to the durable conversation.

Go applies `AGENT_RUNTIME_TIMEOUT` to the complete run, cancels the HTTP request when the downstream request is cancelled, and reports upstream transport failures as a controlled runtime error. ADK non-2xx responses must use the public error envelope shape and a stable `error_code`. Duplicate `request_id` submissions must not create duplicate agent executions or replies.

Cancellation is signaled by canceling the HTTP request context. ADK must stop model/tool work and release its run resources. If ADK can emit a final event before cancellation completes, it uses `run.cancelled`. Go persists `cancelled` when the browser disconnects and `timed_out` when the execution budget expires. Non-2xx ADK responses use the error schema. During an accepted stream, failures use `run.failed` or `run.cancelled` with `error_code`. No event may follow the terminal event.

## Known validation parity gap

The valid v1.1 request and event fixtures pass against Python ADK commit `4d5f851`. The canonical request schema is stricter for malformed input than that implementation. Python currently accepts and normalizes surrounding whitespace in `request_id`, and it does not enforce that unit scopes have exactly one unit or that system/all-unit scopes have none. Go never emits those malformed shapes. Python must add the corresponding relational scope and identifier validation before a strict malformed-request conformance gate can pass.

## Frontend streaming

Go translates normalized ADK events to an SSE AI SDK UI Message Stream using `X-Vercel-AI-UI-Message-Stream: v1`. Safe progress updates use transient `data-status`, and validated evidence references use `data-sources`. Internal reasoning, raw tool output, prompts, credentials, and unrestricted runtime payloads are never forwarded. ADK tool events map to fixed safe progress text. The stream ends with `finish` or a user-safe `error` event.

The web calls `POST /api/v1/conversations/{id}/messages`. Go persists the inbound message and queued run before calling ADK. It commits the assistant message and terminal run state before forwarding the frontend terminal event. `X-Run-ID` identifies the durable Go run and `GET /api/v1/ai/runs/{id}` supports recovery after a disconnect. Conversation access requires both ownership and a permitted education-unit scope.

## Knowledge search contract

`POST /internal/v1/knowledge/search` uses bearer service authentication. The Python runtime sends only `request_id`, trimmed `query`, and `limit`. It never sends caller identity, permission, role, or education-unit scope. Go resolves the request to the persisted `agent_runs` record, verifies that the run belongs to the authorized conversation and unit, and searches only published, valid knowledge in that scope. The endpoint uses PostgreSQL full-text search, not vector retrieval.

The response contains at most five approved chunks. Each result includes stable source metadata (`chunk_id`, `document_id`, `title`, `education_unit_id`) and at most 1,200 characters of untrusted content. `score` is a ranking signal and must not be presented as confidence. Go must not return raw provider payloads, cross-unit results, draft or superseded chunks, prompts, or credentials. Errors use the shared envelope. The endpoint is implemented in Go and exercised with the Python `KnowledgeClient`. pgvector storage exists, but embedding creation and vector retrieval are not implemented.

## Idempotency

`request_id` is the Go execution identifier and the ADK transport idempotency key. Go must treat PostgreSQL as the durable idempotency source. The Python runtime's `409 RUN_CONFLICT` guard is process-local TTL memory and disappears on restart. Until Go persists a client idempotency key plus replayable terminal state, duplicate requests are collision-protected within one conversation but are not durable end-to-end idempotent.
