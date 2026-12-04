# P8.3 ADK Control Contract (v1)

**Status:** reconciled against the committed Go implementation on
`feat/p8.3a-durable-run-recovery` (implementation `6fd418b`, report `d4eb301`).
Canonical schema:
`packages/contracts/events/agent-runtime.control.v1.schema.json`.

All endpoints require `Authorization: Bearer <AGENT_INTERNAL_TOKEN>` and use the
shared error envelope:

```json
{"error": {"code": "UNAUTHORIZED", "message": "Invalid service credentials.", "request_id": "..."}}
```

`request_id` is a canonical lowercase hyphenated UUID:
`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`. Validation uses
`uuid.UUID` parsing plus a canonical round-trip; uppercase, braced, URN,
truncated, over-length, whitespace, and non-hex values are rejected. No UUID
version restriction is applied.

## Status

`GET /internal/v1/runs/{request_id}`

- `200`: bounded snapshot.
- `404 RUN_NOT_FOUND`: unknown or retention-expired record. Never creates a run.
- `400 INVALID_REQUEST`: malformed control-path `request_id` or malformed/empty/mismatched `Idempotency-Key`.
- `401 UNAUTHORIZED`.

```json
{
  "control_version": "1",
  "request_id": "6f39d0c2-7d65-4a4e-9c2e-0f5a1b2c3d4e",
  "run_id": "runtime-run-id",
  "session_id": "3f6c2b1a-9d8e-4c7b-8a6f-1e2d3c4b5a69",
  "status": "completed",
  "cancel_requested": false,
  "updated_at": "2026-12-03T04:00:00+00:00",
  "terminal_result": {
    "content": "Persisted final or partial answer",
    "evidence": [],
    "usage": null,
    "error_code": null
  }
}
```

Statuses: `accepted`, `running`, `cancelling`, `completed`, `failed`,
`cancelled`, `timed_out`, `interrupted`.

`terminal_result` is **omitted** for non-terminal records and required for every
terminal record; this matches the canonical schema's `allOf` conditions. The
runtime `run_id` and `session_id` are returned even if Go missed the original
`run.started` event. Content is capped at the canonical 200,000 characters;
evidence metadata at 256 characters each; `error_code` at 80 characters.

If content exceeds 200,000 characters, the runtime keeps the first
`200000 - len(marker)` characters, appends
`[response truncated at 200000 characters]`, and sets
`terminal_result.error_code="OUTPUT_TRUNCATED"` (unless another terminal code
already applies). Content at or below the limit is unchanged. Truncation is
therefore visible in both the answer text and the control result; it cannot
silently appear complete.

## Cancel / abandon

`POST /internal/v1/runs/{request_id}/cancel`

Idempotent.

| Record state | HTTP | Result |
|---|---:|---|
| active (`accepted`/`running`/`cancelling`) | 202 | snapshot with `status="cancelling"` and `cancel_requested=true` |
| terminal | 200 | existing snapshot, unchanged |
| unknown | 200 | durable tombstone snapshot: `status="cancelled"`, `cancel_requested=true`, `terminal_result.error_code="ABANDONED_BEFORE_START"`, empty content |

A tombstone rejects every later `POST /internal/v1/runs` for that `request_id`
with `409 RUN_CONFLICT`; no engine/model invocation occurs.

Active cancellation requests an ADK abort and is confirmed by the runtime
transitioning to terminal `cancelled` (error code `CANCELLED`) with the bounded
partial content. A cancellation watchdog force-cancels the execution after
`AGENT_CANCEL_GRACE_SECONDS` if the provider does not acknowledge the abort.
Terminal states are immutable; a delayed completion cannot overwrite them.

## Admission

`POST /internal/v1/runs` (existing canonical run contract v1.1)

Admission atomically reserves the Go `request_id` before provider work.

- New record: `200 text/event-stream` as before.
- Duplicate (accepted/running/cancelling/terminal/tombstone): `409 RUN_CONFLICT`
  with the shared error envelope and `details = <status snapshot>`. No second
  engine invocation and no second stream.

The Go recovery worker never re-POSTs an agent request; it uses status and
cancel only. The `details` field on duplicate admission is therefore a Python
admission aid, not a field Go recovery depends on.

The stream is not resumed for a duplicate. Go recovery uses
`GET /internal/v1/runs/{request_id}` and the terminal result.

## Idempotency-Key

The idempotency scope is the Go `request_id`. The ADK does not maintain a
separate conversation-level key scope; Go owns conversation idempotency.

| Endpoint | Header behavior |
|---|---|
| `POST /internal/v1/runs` | Optional. If present it must equal the body `request_id`. Missing is accepted for direct/legacy callers. Empty or mismatched → `400 INVALID_REQUEST`. |
| `POST /internal/v1/runs/{request_id}/cancel` | Optional. If present it must equal the path `request_id`. Go always sends it. Empty or mismatched → `400 INVALID_REQUEST`. |
| `GET /internal/v1/runs/{request_id}` | Read-only; no idempotency key required or consumed; only `X-Request-ID` is used for error identity. |

Repeated behavior:

- Same key + same `request_id` admission: duplicate admission returns
  `409 RUN_CONFLICT` with the existing snapshot; no second engine invocation.
- Same key + same `request_id` cancel: idempotent; active → `202`, terminal →
  `200`, unknown → `200` tombstone.
- Same `request_id` with a different request payload: the request ID remains
  authoritative. The ADK does not fingerprint payloads; the duplicate is
  rejected with `409` and is never merged with or executed as the original.
- Distinct keys with distinct `request_id` values are independent executions.

Malformed control-path `request_id` (not a canonical UUID) returns
`400 INVALID_REQUEST` on status and cancel. The same rule applies to the
`request_id` field of `POST /internal/v1/runs`; other body-schema errors remain
`422`. This does not affect valid UUID processing.

Malformed control-path request IDs are documented by Go as HTTP `400`; Python
matches that status. Unknown but valid IDs keep `404 RUN_NOT_FOUND` for status
and the `200` tombstone for cancel.

## Durable storage and restart

- One SQLite record per `request_id` (`AGENT_RUN_REGISTRY_DB`, default
  `./adk_runs.db`). This is a single-replica MVP store; put it on a persistent
  volume. A shared PostgreSQL store is required before multiple runtime
  replicas.
- Startup reconciliation marks active records owned by a prior runtime instance
  as `interrupted` with `error_code=RUNTIME_INTERRUPTED`, preserving bounded
  partial content/evidence/usage. Terminal records are untouched.
- Terminal results are retained for `AGENT_RUN_RETENTION_SECONDS` (default 7
  days) and then return `RUN_NOT_FOUND`.
- The Go recovery path never replays a run POST; its control calls are bounded
  by the configured HTTP timeout (60 s in the Go client). The 7-day tombstone
  retention is therefore longer than the Go request-delivery/retry window. If
  Go later introduces delayed POST replay, tombstone retention must be revisited.
- Graceful shutdown marks in-process active runs `interrupted` with
  `RUNTIME_INTERRUPTED`, matching the Go worker's interrupted mapping.

## Error codes

`UNAUTHORIZED`, `INVALID_REQUEST`, `RUN_NOT_FOUND`, `RUN_CONFLICT`,
`ADK_UNAVAILABLE`, `INTERNAL_ERROR`, plus the run-event codes `TIMEOUT`,
`CANCELLED`, `PROVIDER_ERROR`, `ABANDONED_BEFORE_START`, `RUNTIME_INTERRUPTED`.

## Go reconciliation

The committed Go control client and schema confirm:

| Detail | Resolution |
|---|---|
| Non-terminal snapshot | `terminal_result` omitted; active statuses must not contain it |
| Terminal snapshot | `terminal_result` required with `content`, `evidence`, `usage`, `error_code` |
| Unknown cancel | `200` tombstone with `status="cancelled"`, `error_code="ABANDONED_BEFORE_START"` |
| Active cancel | `202` with `status="cancelling"`; Go polls until terminal |
| Terminal codes | `CANCELLED`, `RUNTIME_INTERRUPTED`, `TIMEOUT`, `ABANDONED_BEFORE_START` |
| Content bound | 200,000 characters (was 100,000; fixed) |
| Error envelope | exact `request_id` echo required by the Go client |
| Duplicate admission | Go never re-POSTs; `409 RUN_CONFLICT` + details is Python-only UX |

Remaining limitation: the registry is SQLite and single-replica; Go recovery
assumes one ADK instance. A shared registry and runtime lease/fencing semantics
are required before multiple ADK replicas.

No live provider or exactly-once claim is made.
