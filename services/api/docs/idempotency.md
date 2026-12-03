# Execution Idempotency Decision

Status: target behavior documented. Durable request replay is not implemented.

Go is the durable application owner. The Python ADK `request_id` guard is an in-process, TTL collision detector and must not be treated as durable idempotency storage.

## Required behavior

| Case | Required result |
|---|---|
| Duplicate while the first execution is running | Return `409 ACTIVE_EXECUTION` or the existing run identifier and status. Do not invoke ADK again. |
| Duplicate after successful completion | Return or replay the persisted assistant result for the original idempotency key. Do not invoke ADK again. |
| Duplicate after terminal failure | Return the persisted failed run. A deliberate retry must use a new idempotency key and create a new run with a causation reference to the failed run. |
| Process restart or in-memory guard loss | Resolve the idempotency key and run state from PostgreSQL before invoking ADK. Never reconstruct durable state from Python process memory. |

The public chat endpoint should accept an `Idempotency-Key`, bind it to the authenticated user and conversation, and enforce uniqueness in PostgreSQL. The durable key should map to the original message, run, terminal state, and replayed response where available. Concurrent inserts must use a database uniqueness constraint or transaction, not a process-local map.

## Current Go behavior

- `POST /api/v1/conversations/{id}/messages` does not yet accept or persist a client idempotency key. Every accepted submission creates a new Go run UUID.
- PostgreSQL permits only one `queued` or `running` run per conversation. A concurrent submission receives `409 ACTIVE_EXECUTION` before ADK is called.
- After completion or failure, a repeated client submission creates a new run and can execute again.
- `agent_runs.request_id` is unique and uses the Go run UUID, but the public API does not reuse that identifier for client replay.

## Current Python ADK behavior at `4d5f851`

- `Idempotency-Key`, when present, must equal `request_id`.
- A duplicate `request_id` within `AGENT_IDEMPOTENCY_TTL_SECONDS` returns `409 RUN_CONFLICT`, even if the first run completed or failed during that window.
- The guard is bounded process memory. Restart loses it, and reaching the 10,000-entry cap can evict unexpired entries.
- Go currently surfaces `RUN_CONFLICT` as a runtime failure and does not fetch or replay a completed result.

## Unresolved decision

The retry UX must decide whether a client retries the same idempotency key or creates a new key with an explicit causation reference. Until PostgreSQL stores the client idempotency key and a persisted response/reference, the system has execution collision protection but not durable end-to-end idempotency.
