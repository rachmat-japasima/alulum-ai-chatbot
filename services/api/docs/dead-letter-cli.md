# WAHA Dead-Letter Operator CLI (WS6)

Internal operator tool for inspecting and safely recovering `whatsapp_inbound_jobs`
and `message_outbox` rows without automatic resend. It performs database work
only: no WAHA/provider/email/ADK calls, no message send, no bulk operation.

Gate 4/5/6 remain closed. This document defines the CLI contract for Rig's
runbook/alerts and is not a deployment or production-use approval.

## Commands

Run from `services/api` with `DATABASE_URL` set (reads database only; 30s command timeout):

```sh
go run ./cmd/dead-letter list [flags]
go run ./cmd/dead-letter inspect --queue <inbound|outbox> --id <uuid>
go run ./cmd/dead-letter requeue --queue <inbound|outbox> --id <uuid> \
  --actor <named-operator> --reason <why> [--dry-run]
```

### `list`

```sh
go run ./cmd/dead-letter list [--queue inbound|outbox|all] \
  [--status dead_lettered] [--error-code CODE] [--limit 50]
```

- `--queue` defaults to `all`; `--status` defaults to `dead_lettered`.
- `--limit` is 1-200 (default 50), always bounded.
- Valid inbound statuses: `queued`, `leased`, `succeeded`, `failed`, `dead_lettered`, `skipped`, `cancelled`.
- Valid outbox statuses: `pending`, `processing`, `sent`, `failed`, `dead_lettered`, `cancelled`.
- If `--queue all`, `--status` must be valid for both tables (for example `dead_lettered`, `failed`, `cancelled`).
- Output is JSON with `queue`, `status`, `error_code`, `limit`, and `inbound`/`outbox` arrays.
- Rows expose IDs, status, attempts, timestamps, `education_unit_id`, normalized
  `last_error_code`/`skip_reason`, and safe policy context: `handling_mode` and
  `handling_revision`; outbox rows also expose `sender_type` and the linked agent run's
  nullable `agent_run_handling_revision`. Payload, recipient, message content, lease
  owner, and free-form error text are never emitted.

### `inspect`

Returns one row (`item`), `policy_context`, and `requeue_policy` (`allowed`, `code`, `reason`)
so the operator can classify it before mutating anything. `policy_context` contains
`handling_mode`, `handling_revision`, nullable `sender_type` (set for outbox), and nullable
`agent_run_handling_revision` (linked `messages.agent_run_id` run revision for outbox).
Unknown IDs return an error (`dead-letter row not found`).

### `requeue`

```sh
go run ./cmd/dead-letter requeue --queue outbox \
  --id 11111111-1111-4111-8111-111111111111 \
  --actor 'ops:rachmat' --reason 'provider rate limit cleared' --dry-run
```

- Requires exactly one UUID via `--id`, one queue (`inbound` or `outbox`), non-empty
  `--actor` (max 200 printable chars), and non-empty `--reason` (max 2000 printable chars).
  There is no bulk/range/all/filter requeue flag.
- `--dry-run` validates row state and policy, returns the current row without mutation or
  audit insert. A refused row still returns its policy error.
- Real requeue runs in one transaction: locks the conversation row first, then the target
  row; re-checks state and the same handling-mode/revision policy context; updates the
  queue row and message status; inserts the audit row; commits all or rolls back all.
- Inbound dead-letter requeue: `status=queued`, `attempts=0`, `available_at=now()`,
  `last_error_code/skip_reason/lease_owner/lease_expires_at/agent_run_id=NULL`,
  `fencing_generation+1`, linked message `status=queued`, `max_attempts` unchanged.
- Outbox retry-error requeue: `status=pending`, `attempts=0`, `available_at=now()`,
  `last_error/lease_owner/lease_expires_at=NULL`, `fencing_generation+1`, linked message
  `status=queued`; payload/idempotency key are not changed or emitted.
- CLI exits non-zero with the policy error code/message on refusal; JSON success result has
  `queue`, `id`, `dry_run`, `requeued`, status/attempts before/after, error code before/after,
  `audit_action`, and `audit_log_id` (null on dry-run).

## Requeue policy (D6)

| Row | Condition | Decision |
|---|---|---|
| inbound | `status=dead_lettered`, conversation `handling_mode=ai` | Allowed (`ALLOWED`) |
| inbound | `status=dead_lettered`, conversation `handling_mode!=ai` | Refused `INBOUND_HUMAN_MODE_REQUIRES_OWNER_RESOLUTION` |
| inbound | `status=skipped` | Refused `SKIPPED_REQUIRES_OWNER_RESOLUTION` |
| inbound | `status=cancelled` | Refused `CANCELLED_REQUIRES_OWNER_RESOLUTION` |
| inbound | any other status | Refused `NOT_DEAD_LETTERED` |
| outbox | `status=dead_lettered`, error code `DELIVERY_RETRY_EXHAUSTED` or `DELIVERY_RETRYABLE`, row not dispatcher-fenced | Allowed (`ALLOWED`) |
| outbox | `status=dead_lettered`, retryable error, message `sender_type=agent` and (`handling_mode!=ai` or linked `agent_run.handling_revision` is NULL or `!= conversations.handling_revision`) | Refused `OUTBOX_AGENT_FENCED_REQUIRES_OWNER_RESOLUTION` |
| outbox | `status=dead_lettered`, error code `DELIVERY_AMBIGUOUS` | Refused `AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL` |
| outbox | `status=cancelled` | Refused `CANCELLED_REQUIRES_OWNER_RESOLUTION` |
| outbox | any other status/error code, including missing or unclassified errors | Refused `NOT_DEAD_LETTERED` / `UNCLASSIFIED_OUTBOX_ERROR` |

Non-agent outbox rows (`sender_type!=agent`, for example `admin`) are not cancelled by
dispatcher fencing and keep the existing safe-retry classification. Agent outbox rows are
only allowed when `handling_mode=ai` and `agent_run_handling_revision` is non-null and equals
`conversation.handling_revision`; non-AI handling mode, a missing linked run revision, and a
stale revision are refused fail-closed before mutation/audit because requeued rows could be
cancelled by dispatcher fencing and become another migration-000016 rollback blocker.
Inbound requeue in a human-mode conversation is likewise refused because the inbound worker
would immediately mark it `skipped` (`HUMAN_MODE`), another rollback blocker. These
refusals are deterministic in both `--dry-run` and real requeue and make no mutation or
audit row.

`DELIVERY_AMBIGUOUS` is fail-closed: this CLI has no dual-control resend path and never
requeues or sends it automatically. It requires owner/operator dual control and manual
provider-side verification before any separate resolution.

`skipped`/`cancelled` inbound rows, `cancelled` outbox rows, and rows that would be
immediately skipped/fenced into those states are migration-000016 rollback blockers
(`000016_human_takeover_admin_read.down.sql` refuses down migration while they exist). They
record human-takeover mode/fencing. This CLI does not requeue or delete existing blockers;
handling-mode/revision refusals prevent creating new ones. Policy is forward-fix or restore
from a verified backup with owner approval, with any rollback decision recorded before
attempting `000016 down`. Existing blockers remain inspectable via
`list --status skipped|cancelled` (`--queue inbound` for `skipped`).

## Monitoring metric semantics

`/internal/metrics` reports both current dead-letter state and a 24-hour window count:

- `alulum_inbound_dead_lettered` / `alulum_outbox_dead_lettered`: current unresolved
  `status='dead_lettered'` row counts.
- `alulum_inbound_oldest_dead_letter_age_seconds` /
  `alulum_outbox_oldest_dead_letter_age_seconds`: age of the oldest unresolved
  `dead_lettered` row (`now() - min(updated_at)`), or `0` when none.
- `alulum_inbound_dead_lettered_24h` / `alulum_outbox_dead_lettered_24h`: currently
  unresolved `status='dead_lettered'` rows whose `updated_at` is within the last 24 hours
  (24h window count, not event history). Requeueing immediately removes a row from this
  count.

Any current unresolved dead-letter row (`counts.dead_lettered > 0`) keeps that queue
component `degraded`, including rows older than 24 hours after the 24h window count drops
to zero.

## Audit contract

Every real requeue writes one row in existing `audit_logs` in the same transaction:

- `action`: `whatsapp.dead_letter.requeue`
- `resource_type`: `whatsapp_inbound_job` or `message_outbox`
- `resource_id`: target row UUID string
- `education_unit_id`: conversation's unit, if set
- `actor_user_id`: null (this is an internal DB-credential CLI; the named operator is stored
  in metadata as `actor`; no auth/user session is claimed)
- `metadata`: `{queue, actor, reason, prior_status, prior_attempts, prior_error_code?}`

Queue payloads, recipients, message content, and free-form legacy error text are never copied into the audit row. Operator-supplied `--actor` (up to 200 characters) and `--reason` (up to 2000 characters) are stored in metadata after trimming surrounding whitespace, so never put secrets, credentials, recipient PII, or message content in them. If audit insert fails, the requeue update rolls back.

## Operator flow for Rig runbook

1. List: `list --queue all --status dead_lettered --limit 50` (alert threshold/age owned by WS5/Rig).
2. Inspect each candidate: `inspect --queue <queue> --id <uuid>`; read `policy_context`
   and `requeue_policy`.
3. Classify: allowed inbound AI-mode and unfenced retryable outbox rows proceed;
   `DELIVERY_AMBIGUOUS` escalates for owner/operator dual control; human-mode inbound,
   fenced agent outbox, and skipped/cancelled rows use the owner-approved resolution path.
4. Dry run: `requeue ... --dry-run` with named actor and reason.
5. Requeue one row: same command without `--dry-run`; capture `audit_log_id`.
6. Verify: `inspect` shows `queued`/`pending` with attempts reset; workers drain normally;
   query `audit_logs` for the captured audit ID; check dead-letter count decreases.

## Deterministic tests

```sh
cd services/api
go test ./internal/deadletter ./cmd/dead-letter
go vet ./internal/deadletter ./cmd/dead-letter
# Disposable migrated PostgreSQL 16 test database only:
TEST_DATABASE_URL='<disposable-test-url>' go test -race -count=1 ./internal/deadletter -v
```

Integration tests run in unique migrated PostgreSQL schemas and cover list/filter/inspect
redaction, safe policy-context fields, inbound/outbox dry-run, successful requeue and
fencing/attempt reset, duplicate refusal, retry vs ambiguous policy, human-mode/fenced
refusal without mutation/audit, non-agent outbox retry, skipped/cancelled refusal, audit
rollback atomicity, and concurrent one-winner requeue.
