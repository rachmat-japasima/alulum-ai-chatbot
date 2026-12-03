# Cross-service contracts

Contract version for the foundation: **v1 / contract_version 1.0**.

- `openapi/openapi.yaml` is the canonical public REST contract consumed by the web app.
- `events/agent-runtime.request.v1.schema.json` is the Go-to-ADK request contract.
- `events/agent-runtime.event.v1.schema.json` is the ADK-to-Go normalized event contract.
- `events/frontend-ui-stream.v1.schema.json` is the translated Go-to-web UI stream event contract.

## Public API conventions

The base path is `/api/v1`. Successful resources use `{ "data": ..., "meta": { ... } }`. Errors use `{ "error": { "code", "message", "request_id", "details"? } }`. Timestamps are UTC ISO 8601. List endpoints use `limit` (1-100) and `offset`, with total count in `meta.pagination`.

The only authentication mechanism currently enabled is an explicit development bearer credential. Production authentication is blocked by ADR-008. Clients must treat `503 AUTH_UNAVAILABLE` as a configuration state and must never fall back to client-derived user IDs, roles, permissions, or unit scopes.

## Internal ADK transport

Go sends `POST /internal/v1/runs` with a bearer service token, `Idempotency-Key: <request_id>`, and `Accept: text/event-stream`. ADK must return `text/event-stream`; each `data:` value is one JSON object matching the event schema. A blank line terminates an event.

The stream must emit `run.started`, zero or more progress/message events, and exactly one terminal `run.completed` or `run.failed`. `message.delta.content_delta` must contain user-visible answer text only. Evidence and usage should be attached to `message.completed` or `run.completed`.

Go applies `AGENT_RUNTIME_TIMEOUT` to the complete run, cancels the HTTP request when the downstream request is cancelled, and reports upstream transport failures as a controlled runtime error. ADK non-2xx responses must use the public error envelope shape and a stable `error_code`. Duplicate `request_id` submissions must not create duplicate agent executions or replies.

## Frontend streaming

Go translates normalized ADK events to an SSE AI SDK UI Message Stream using `X-Vercel-AI-UI-Message-Stream: v1`. Safe progress updates use `data-status`. Internal reasoning, raw tool output, prompts, credentials, and unrestricted runtime payloads are never forwarded. ADK tool events map to safe progress text. The stream ends with `finish` or a user-safe `error` event.

The streaming endpoint is intentionally not exposed until conversation persistence and authorization are implemented. This contract exists now for frontend integration design and contract tests.
