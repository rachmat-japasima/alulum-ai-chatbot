# AGENT_GUIDE.md — Instructions for Coding Agents

This file is the primary implementation guide for AI coding agents and human contributors.

## 1. Read before changing code

Read these files before implementation:

1. `README.md`
2. `docs/00-project-overview.md` through `docs/16-monitoring.md` (all numbered docs, in order)
3. `docs/adr/README.md` and the linked ADRs
4. `docs/delivery/LOCAL-DEVELOPMENT-GUIDE.md` when running or changing the
   local core stack

If a task conflicts with a documented decision, stop and explain the conflict before changing architecture.

## 2. Non-negotiable architecture boundaries

- `apps/web` is the Next.js frontend. Use Vercel AI SDK UI for chat presentation and streaming UI, not as the system's agent orchestration runtime.
- `services/api` is the Go + Gin application backend and source of truth for business rules and application data.
- `services/agent-runtime` is Python + Google ADK. It executes agents and calls explicitly authorized tools.
- The browser must never call the Python ADK service directly.
- Go is responsible for authenticating users, authorizing actions, enforcing unit scopes, persisting conversations/messages, and dispatching channel messages.
- ADK must not receive unrestricted database credentials or bypass Go authorization.
- WhatsApp provider-specific behavior must remain behind a channel adapter.
- Use Docker Compose for the initial VPS deployment. Do not introduce Kubernetes or microservices beyond the documented service boundaries without approval.

## 3. MVP scope discipline

MVP includes:
- One Customer Service Agent.
- WhatsApp integration through WAHA.
- Admin dashboard and flexible access control.
- Knowledge document upload, extraction/OCR, review, approval, and publication.
- Grounded knowledge retrieval and unit-specific fallback contacts.
- Conversation history, message status, basic audit trail, and operational monitoring.

Do not implement in MVP unless explicitly approved:
- Full multi-agent delegation.
- Automated payment processing.
- Student information system replacement.
- Complex workflow builder.
- Autonomous changes to school records.
- Publicly exposed ADK endpoints.
- A full human-agent unified inbox unless included in an approved scope revision.

Design extension points, but avoid implementing speculative features.

## 4. Coding standards

### Go
- Keep business logic in application/domain packages, not HTTP handlers.
- Use interfaces at external boundaries (database, WhatsApp, LLM/agent runtime, object storage).
- Pass `context.Context` through request and background operations.
- Validate inputs at API boundaries.
- Use explicit error types and consistent error responses.
- Use migrations; do not rely on ORM auto-migration in production.
- Add unit tests for domain logic and integration tests for adapters.

### Python / ADK
- Keep agent definitions separate from tools and infrastructure adapters.
- Tools must have explicit input schemas, authorization context, timeouts, and bounded outputs.
- Treat user messages and retrieved documents as untrusted data.
- Do not put secrets in prompts, session state, or logs.
- Persist durable execution state using an explicitly selected ADK session/state backend; do not assume process memory is durable.
- Return structured execution results/events to Go.

### TypeScript / Next.js
- Keep server-side secrets out of client bundles.
- Use typed API clients generated from or validated against shared contracts.
- Keep UI state separate from authoritative server state.
- Use Vercel AI SDK UI for chat rendering/stream consumption; the Go backend adapts agent events to the selected AI SDK UI protocol.
- Enforce authorization on the server; hiding UI controls is not authorization.

## 5. Contracts and compatibility

- API contracts live in `packages/contracts/openapi/`.
- Event and payload schemas live in `packages/contracts/schemas/` or `packages/contracts/events/`.
- Prefer OpenAPI and JSON Schema over manually duplicated cross-language types.
- Version breaking changes.
- Add contract tests for Go ↔ Python and Go ↔ web integrations.
- Do not copy business rules into the frontend or agent prompt.

## 6. Database and migrations

- PostgreSQL is the source of truth for application data.
- Use UUID primary keys unless a documented exception exists.
- Include `created_at` and `updated_at` for mutable records.
- Use foreign keys and unique constraints for integrity.
- Store provider IDs separately from internal IDs.
- Use JSONB only for genuinely flexible metadata/state, not as a substitute for relational modeling.
- Migrations must be reversible where practical and reviewed for lock/availability impact.
- Do not create arbitrary physical SQL tables from admin-defined knowledge table schemas.

## 7. Security requirements

- Default deny.
- Validate tenant/unit scope on every relevant request and tool call.
- Do not trust `user_id`, `unit_id`, `role`, or permission claims supplied by the browser without server-side verification.
- Keep ADK internal to the Docker network.
- Use service-to-service authentication between Go and ADK.
- Verify webhook authenticity where supported; otherwise use secret path/token, network restrictions, and replay/idempotency controls.
- Redact tokens, phone numbers where appropriate, message contents, and personal data from logs.
- Never expose chain-of-thought or hidden model reasoning to users.

## 8. Definition of done

A change is not complete until:
- Acceptance criteria are met.
- Relevant automated tests pass.
- Authorization and scope behavior are tested.
- Errors and retries are handled.
- Logs/metrics are added for operationally important paths.
- Documentation and contracts are updated.
- No secrets or local environment files are committed.
- Deployment impact and migration steps are documented.

## 9. Required response format for implementation tasks

When reporting work, provide:
1. Summary of changes.
2. Files created/modified.
3. Design decisions and assumptions.
4. Tests run and results.
5. Security and authorization implications.
6. Migration/deployment instructions.
7. Known limitations and next recommended task.

Do not claim tests passed unless they were actually executed.
