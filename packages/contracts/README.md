# Cross-service contracts

Contract version: **v1 schema / contract_version 1.1**. Version 1.1 makes `timeout_ms` required and adds session, cancellation, and terminal-error requirements. The schema filenames stay stable because the major contract remains v1.

- `openapi/openapi.yaml` is the canonical public REST contract consumed by the web app.
- `events/agent-runtime.request.v1.schema.json` is the Go-to-ADK request contract.
- `events/agent-runtime.event.v1.schema.json` is the ADK-to-Go normalized event contract.
- `events/agent-runtime.error.v1.schema.json` is the canonical ADK HTTP error contract and delegates to the shared error envelope.
- `events/agent-runtime.control.v1.schema.json` is the bounded ADK run-status and terminal-result snapshot used for durable recovery.
- `events/frontend-ui-stream.v1.schema.json` is the translated Go-to-web UI stream event contract.
- `events/knowledge-search.request.v1.schema.json`, `events/knowledge-search.response.v1.schema.json`, and `events/knowledge-search.error.v1.schema.json` define the canonical ADK-to-Go knowledge lookup contract.

## Public API conventions

The base path is `/api/v1`. Successful resources use `{ "data": ..., "meta": { ... } }`. Errors use `{ "error": { "code", "message", "request_id", "details"? } }`. Timestamps are UTC ISO 8601. List endpoints use `limit` (1-100) and `offset`, with total count in `meta.pagination`.

The only authentication mechanism currently enabled is an explicit development bearer credential. Production authentication is blocked by ADR-008. Clients must treat `503 AUTH_UNAVAILABLE` as a configuration state and must never fall back to client-derived user IDs, roles, permissions, or unit scopes.

## Internal ADK transport

Go sends `POST /internal/v1/runs` with a bearer service token, `Idempotency-Key: <request_id>`, and `Accept: text/event-stream`. `request_id` is the durable Go execution UUID and its idempotency key. It must use canonical lowercase `8-4-4-4-12` UUID text. Uppercase, braced, URN, compact, and malformed forms are rejected. `timeout_ms` is the total execution budget. ADK must return `text/event-stream`; each `data:` value is one JSON object matching the event schema. A blank line terminates an event.

The stream must emit `run.started`, zero or more progress/message events, and exactly one terminal `run.completed`, `run.failed`, or `run.cancelled`. `message.delta.content_delta` must contain user-visible answer text only. Evidence and usage should be attached to `message.completed` or `run.completed`. The `session_id` field is opaque and lets Go map the ADK session to the durable conversation.

Go applies `AGENT_RUNTIME_TIMEOUT` to the complete run, cancels the HTTP request when the downstream request is cancelled, and reports upstream transport failures as a controlled runtime error. ADK non-2xx responses must use the public error envelope shape and a stable `error_code`. Duplicate `request_id` submissions must not create duplicate agent executions or replies.

Cancellation is signaled by canceling the HTTP request context. ADK must stop model/tool work and release its run resources. If ADK can emit a final event before cancellation completes, it uses `run.cancelled`. Go persists `cancelled` when the browser disconnects and `timed_out` when the execution budget expires. Non-2xx ADK responses use the error schema. During an accepted stream, failures use `run.failed` or `run.cancelled` with `error_code`. No event may follow the terminal event.

## Internal ADK recovery control

Durable recovery adds two authenticated operations under the private `/internal/v1` surface. Both require `Authorization: Bearer <service token>`. The existing v1.1 stream request and event shapes remain unchanged.

`GET /internal/v1/runs/{request_id}` returns the bounded snapshot in `events/agent-runtime.control.v1.schema.json`. An unknown execution returns `404` with the shared error envelope and `error_code=RUN_NOT_FOUND`. A malformed request ID returns `400 INVALID_REQUEST`. Authentication and availability failures use `401 UNAUTHORIZED` and `503 ADK_UNAVAILABLE`.

`POST /internal/v1/runs/{request_id}/cancel` is idempotent. When `Idempotency-Key` is present it must equal `request_id` and a mismatch returns `400 INVALID_REQUEST`. An active execution returns `202` with status `cancelling`. A terminal execution returns `200` with its existing terminal snapshot. An unknown request ID creates a durable terminal cancellation tombstone with status `cancelled`, `cancel_requested=true`, and `terminal_result.error_code=ABANDONED_BEFORE_START`, then returns `200`. A late `POST /internal/v1/runs` with that request ID must return `409 RUN_CONFLICT` and must not create an engine invocation.

ADK must persist the admitted `request_id` before provider work and atomically write terminal status with the safe terminal result. It returns `session_id` when known so Go can recover the conversation-to-session mapping. On a single-replica restart it marks records owned by the previous process as `interrupted`. Go treats only a terminal snapshot, an interrupted snapshot, or a durable cancel tombstone as authority to terminalize PostgreSQL recovery state. While ADK reports `accepted`, `running`, or `cancelling`, Go keeps one active run and never redispatches the original agent request.

## Known validation parity gap

The valid v1.1 request and event fixtures pass against Python ADK commit `4d5f851`. The canonical request schema is stricter for malformed input than that implementation. Python currently accepts and normalizes surrounding whitespace in `request_id`, and it does not enforce that unit scopes have exactly one unit or that system/all-unit scopes have none. Go never emits those malformed shapes. Python must add the corresponding relational scope and identifier validation before a strict malformed-request conformance gate can pass.

## Frontend streaming

Go translates normalized ADK events to an SSE AI SDK UI Message Stream using `X-Vercel-AI-UI-Message-Stream: v1`. Safe progress updates use transient `data-status`, and validated evidence references use `data-sources`. Internal reasoning, raw tool output, prompts, credentials, and unrestricted runtime payloads are never forwarded. ADK tool events map to fixed safe progress text. The stream ends with `finish` or a user-safe `error` event.

The web calls `POST /api/v1/conversations/{id}/messages`. Go persists the inbound message and queued run before calling ADK. It commits the assistant message and terminal run state before forwarding the frontend terminal event. `X-Run-ID` identifies the durable Go run and `GET /api/v1/ai/runs/{id}` supports recovery after a disconnect. Conversation access requires both ownership and a permitted education-unit scope.

## Knowledge search contract

`POST /internal/v1/knowledge/search` uses bearer service authentication. The Python runtime sends only `request_id`, trimmed `query`, and `limit`. It never sends caller identity, permission, role, or education-unit scope. Go resolves the request to the persisted `agent_runs` record, verifies that the run belongs to the authorized conversation and unit, and searches only published, valid knowledge in that scope. The endpoint uses PostgreSQL full-text search, not vector retrieval.

The response contains at most five approved chunks. Each result includes stable source metadata (`chunk_id`, `document_id`, `title`, `education_unit_id`) and at most 1,200 characters of untrusted content. `score` is a ranking signal and must not be presented as confidence. Go must not return raw provider payloads, cross-unit results, draft or superseded chunks, prompts, or credentials. Errors use the shared envelope. The endpoint is implemented in Go and exercised with the Python `KnowledgeClient`. pgvector storage exists, but embedding creation and vector retrieval are not implemented.

## Idempotency

`POST /api/v1/conversations/{id}/messages` requires `Idempotency-Key`. The key is 1 to 128 ASCII characters from `[A-Za-z0-9._:-]` and is unique per conversation. It is retained for the conversation lifetime with no automatic expiry. PostgreSQL stores the key, a SHA-256 fingerprint of the canonical request, the run, and the persisted terminal result.

The fingerprint covers the owner, conversation, education unit, validated scope, normalized message, channel, locale, allowed tools, response mode, runtime timeout, and optional `retry_of_run_id`. Reusing a key with any different value returns `409 IDEMPOTENCY_KEY_REUSED` without mutating the original submission.

An identical duplicate in `queued` or `running` state returns `409 ACTIVE_EXECUTION` with `X-Run-ID`, `X-Conversation-ID`, `X-Idempotency-Replay: true`, `X-Run-Status`, and run state in error details. The client resumes through `GET /api/v1/ai/runs/{id}` and persisted messages. An identical duplicate after completion receives an SSE replay with the original run identity, one final `text-delta`, persisted evidence, and `finish`. A failed, cancelled, or timed-out duplicate replays any persisted partial answer and a safe UI `error` event. Replay never invokes ADK and never fabricates historical token deltas.

An intentional retry uses a new key. `retry_of_run_id` may reference a prior failed, cancelled, or timed-out run in the same conversation. Go enforces one active run per conversation. PostgreSQL uniqueness and the conversation transaction serialize concurrent submissions.

Go owns durable end-to-end idempotency and stale-run reconciliation. The Python runtime's process-local `RUN_CONFLICT` guard remains only a secondary collision check. A crashed Go owner loses its PostgreSQL lease. A recovery worker may claim that lease, query the durable ADK run record, and terminalize the existing Go run from an authoritative result. It never submits the original agent request again. Status and cancellation calls validate the same canonical UUID rule locally before making a private HTTP request. A duplicate still resolves the existing run identity and does not invoke ADK.

## P8.3 control compatibility

The Go client is compatible with Python ADK `fix/p8.3e3-strict-run-uuid` at `6d679c4`. Both candidates use the same canonical lowercase UUID contract for durable run request IDs. Terminal content is bounded at 200,000 characters, detached stream queues are released without cancelling provider execution, cancel-before-claim emits `run.started` before `run.cancelled`, and graceful shutdown persists `interrupted/RUNTIME_INTERRUPTED`.

When a completed control snapshot carries `terminal_result.error_code=OUTPUT_TRUNCATED`, Go imports the bounded partial content as `failed/OUTPUT_TRUNCATED`. The control schema is unchanged because truncation is expressed through the existing terminal result and error code.
