# Durable Message Submission Idempotency

Status: implemented in PostgreSQL. Go is the durable source of truth for public message submission idempotency, execution state, and replay. The Python ADK process-local guard remains a secondary collision check.

## Key scope and retention

`POST /api/v1/conversations/{id}/messages` requires `Idempotency-Key`. Keys contain 1 to 128 ASCII characters from `A-Za-z0-9._:-` and are unique within a conversation. The conversation owner is the authenticated principal, so this scope binds the key to both the principal and conversation.

Keys have no automatic expiry. They remain while the conversation and its `agent_runs` rows exist and are removed by the existing conversation cascade. This avoids making replay behavior depend on a TTL policy that has not been accepted.

## Request fingerprint

Go stores a SHA-256 fingerprint of a versioned canonical request. It covers:

- owner user ID
- conversation ID
- education unit ID
- validated scope
- trimmed message content
- channel, locale, response mode, and runtime timeout
- ordered allowed-tool policy
- optional retry causation run ID

The same key with an identical fingerprint resolves the original submission. A different fingerprint returns `409 IDEMPOTENCY_KEY_REUSED` and leaves the original message, run, and output unchanged.

Trace and correlation identifiers are excluded because retries legitimately receive new transport identifiers.

## Submission outcomes

| Persisted state | Result |
|---|---|
| No key | Create one inbound message and one queued run in one transaction |
| Identical key, queued or running | Return `409 ACTIVE_EXECUTION`, original `X-Run-ID`, status headers, and state in error details. Do not invoke ADK. |
| Identical key, completed | Replay persisted final content, evidence, same run identity, and `finish` through SSE. Do not invoke ADK. |
| Identical key, failed, cancelled, or timed out | Replay any persisted partial content and a safe SSE `error` event with the original status headers. Do not invoke ADK. |
| Same key, different fingerprint | Return `409 IDEMPOTENCY_KEY_REUSED`. Do not mutate data. |
| New key while another run is active | Return `409 ACTIVE_EXECUTION` with the persisted active run ID and status headers. The database one-active-run constraint remains authoritative. |

The completed replay represents the final durable result with one `text-delta`. It does not claim to reproduce the original provider token stream.

## Explicit retry

A deliberate retry uses a new idempotency key. The optional request field `retry_of_run_id` records causation when the referenced run is in the same conversation and is `failed`, `cancelled`, or `timed_out`. An invalid reference returns `422 INVALID_RETRY_REFERENCE`. Omitting the field is allowed.

A valid retry must repeat the original input content exactly. It reuses the prior run's inbound message and creates only a new execution, so refreshing history does not show the same user prompt twice. Persisted partial or terminal assistant output from earlier attempts remains available as execution history.

A new key without `retry_of_run_id` creates an unrelated submission. The creation path remains available after any terminal state.

## Concurrency and crash safety

The submission transaction locks the conversation row before checking the idempotency key or active execution. The unique partial index on `(conversation_id, idempotency_key)` backs the key invariant. The existing partial unique index permits at most one `queued` or `running` run per conversation.

`ClaimRunning` updates `queued` to `running` only once, assigns a PostgreSQL lease owner, and increments the fencing generation. Only the request that owns the new generation proceeds to ADK. All duplicate submissions return persisted state and do not enter the runtime path.

Process restart tests cover these persisted states:

- queued after request persistence but before ADK invocation
- running after ADK invocation began
- completed after the terminal result was persisted but before SSE `finish` reached the client

A duplicate after restart resolves the same run from PostgreSQL. A recovery worker claims only expired leases. It queries the authoritative ADK control record and terminalizes the Go run only after a terminal, interrupted, or cancellation-tombstone response. A missing ADK record is blocked with the idempotent cancellation tombstone before Go records `failed/RUNTIME_NOT_STARTED`; an unavailable runtime leaves the run active for a later scan. Recovery never submits another agent request, creates another inbound message, or uses Redis as execution ownership.

Durable `message.delta` data is written to `agent_run_events` before forwarding. Recovery uses that prefix when the runtime supplies no partial result and requires manual review when the two prefixes conflict. Every recovery claim, lease renewal before a control call, cancellation request, terminal import, and manual-review decision is recorded in `agent_run_recovery_log`.

If ADK reports a completed snapshot with `terminal_result.error_code=OUTPUT_TRUNCATED`, Go preserves the bounded partial content but records `failed/OUTPUT_TRUNCATED`. It does not expose truncated content as a completed answer. A bounded result without a truncation error remains completed.

The durable Go execution ID sent to ADK is a canonical lowercase UUID. Go validates status, cancellation, and recovery control identities with both a UUID parser and canonical string comparison before making an HTTP request. Arbitrary identifiers, uppercase UUIDs, braced UUIDs, URNs, compact forms, and malformed UUID text are rejected locally.
