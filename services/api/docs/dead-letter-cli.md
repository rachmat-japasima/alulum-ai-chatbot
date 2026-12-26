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
- Rows expose IDs, status, attempts, timestamps, `education_unit_id`, and normalized
  `last_error_code`/`skip_reason` only. Payload, recipient, message content, lease owner,
  and free-form error text are never emitted.

### `inspect`

Returns one row plus `requeue_policy` (`allowed`, `code`, `reason`) so the operator can
classify it before mutating anything. Unknown IDs return an error (`dead-letter row not found`).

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
  row; re-checks state/policy; updates the queue row and message status; inserts the audit
  row; commits all or rolls back all.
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
| inbound | `status=dead_lettered` | Allowed (`ALLOWED`) |
| inbound | `status=skipped` | Refused `SKIPPED_REQUIRES_OWNER_RESOLUTION` |
| inbound | `status=cancelled` | Refused `CANCELLED_REQUIRES_OWNER_RESOLUTION` |
| inbound | any other status | Refused `NOT_DEAD_LETTERED` |
| outbox | `status=dead_lettered`, error code `DELIVERY_RETRY_EXHAUSTED` or `DELIVERY_RETRYABLE` | Allowed (`ALLOWED`) |
| outbox | `status=dead_lettered`, error code `DELIVERY_AMBIGUOUS` | Refused `AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL` |
| outbox | `status=cancelled` | Refused `CANCELLED_REQUIRES_OWNER_RESOLUTION` |
| outbox | any other status/error code, including missing or unclassified errors | Refused `NOT_DEAD_LETTERED` / `UNCLASSIFIED_OUTBOX_ERROR` |

`DELIVERY_AMBIGUOUS` is fail-closed: this CLI has no dual-control resend path and never
requeues or sends it automatically. It requires owner/operator dual control and manual
provider-side verification before any separate resolution.

`skipped`/`cancelled` inbound rows and `cancelled` outbox rows are explicit migration-000016
rollback blockers (`000016_human_takeover_admin_read.down.sql` refuses down migration while
they exist). They record human-takeover mode/fencing. This CLI does not requeue or delete
them; policy is forward-fix or restore from a verified backup with owner approval, with any
rollback decision recorded before attempting `000016 down`. They remain inspectable via
`list --status skipped|cancelled` (`--queue inbound` for `skipped`).

## Audit contract

Every real requeue writes one row in existing `audit_logs` in the same transaction:

- `action`: `whatsapp.dead_letter.requeue`
- `resource_type`: `whatsapp_inbound_job` or `message_outbox`
- `resource_id`: target row UUID string
- `education_unit_id`: conversation's unit, if set
- `actor_user_id`: null (this is an internal DB-credential CLI; the named operator is stored
  in metadata as `actor`; no auth/user session is claimed)
- `metadata`: `{queue, actor, reason, prior_status, prior_attempts, prior_error_code?}`

No payload, recipient, message content, secret, or free-form legacy error text is stored.
If audit insert fails, the requeue update rolls back.

## Operator flow for Rig runbook

1. List: `list --queue all --status dead_lettered --limit 50` (alert threshold/age owned by WS5/Rig).
2. Inspect each candidate: `inspect --queue <queue> --id <uuid>`; read `requeue_policy`.
3. Classify: retryable inbound/outbox rows proceed; `DELIVERY_AMBIGUOUS` escalates for
   owner/operator dual control; skipped/cancelled rows use the owner-approved resolution path.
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

Integration tests cover list/filter/inspect redaction, inbound/outbox dry-run, successful
requeue and fencing/attempt reset, duplicate refusal, retry vs ambiguous policy,
skipped/cancelled refusal, audit rollback atomicity, and concurrent one-winner requeue.
