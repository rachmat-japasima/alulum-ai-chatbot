# Gate 6 WS7 — Live Smoke Matrix, Evidence Template, and Waiver Register

**Item:** #391 (WS7), parent #382
**Date:** 2026-12-27
**Status:** DESIGN ONLY — no live execution performed.
**Gate 4 / Gate 5 / Gate 6:** CLOSED / NOT APPROVED.

This document defines a bounded, owner-approved live smoke plan for WAHA, the
LLM/provider runtime, and production email. It is reviewable and usable by the
owner/operator only **after** a separate written Gate 6 / live-execution
approval names the exact commit, time window, allowlisted recipients, cost cap,
observers, and rollback owner. Until then, only this design and the waiver
template exist; no live WAHA, provider, email, network, production, or
owner-stack call may be made.

Related references:
- [Monitoring and alerting](../16-monitoring.md)
- [Dead-letter operator CLI](../../services/api/docs/dead-letter-cli.md)
- [OpenAPI contract (webhook HMAC, `/health/*`, `/internal/metrics`)](../../packages/contracts/openapi/openapi.yaml)
- [Web auth email configuration](../../apps/web/README.md)
- [Agent runtime provider configuration](../../services/agent-runtime/README.md)
- [Deterministic WAHA acceptance (fake harness, not live)](../../scripts/local/acceptance-waha.sh)

---

## 1. Status and preconditions

Gate 6 stays closed until an owner-approved run at the exact final candidate
records PASS for every in-scope case, or an explicit written waiver covers the
excluded area. Nothing in this document grants live approval.

### 1.1 Mandatory preconditions (all must be recorded before any live step)

| Precondition | Required record |
|---|---|
| Exact candidate | Full 40-char commit SHA supplied by Atlas, clean tree, hosted CI green at that SHA. Placeholder until then: `<CANDIDATE_SHA>` (never invent one). |
| Owner approval | Written owner approval naming: exact candidate SHA, bounded UTC window, allowlisted test number and test recipients (by reference ID, not raw value in evidence), provider cost cap, no bulk sends, stop/rollback owner, observer. |
| Credentials | Supplied out-of-band and root-only (owner-provided env/secret store). Never pasted into repo, docs, tickets, chat, command history, or evidence. `.env.example` lists names only. |
| Isolation | Live target is a disposable/isolated stack reachable only by the smoke operator, or the owner-approved staging target. Never run against the owner's local `alulum-local-core` corpus stack or production customer traffic. |
| Scope fence | **No Gate 3A embedding calls.** `KNOWLEDGE_EMBEDDING_ENABLED=false`, FTS-only. WAHA, LLM, and email cases below never invoke embedding providers or hybrid retrieval. |
| Traffic fence | Only the allowlisted test number/recipient receives messages. No broadcasts, no groups, no unknown contacts, no bulk sends, no retry storm. Rate-limit the operator to one case at a time. |
| Evidence hygiene | Evidence stores status codes, counts, timings, queue/outbox IDs, metric names, and PASS/FAIL only. No secrets, tokens, cookies, prompt text, model output content, email bodies, raw phone numbers, or raw addresses. |
| Stop authority | Named stop/rollback owner and observer are present for the whole window. Any FAIL or stop trigger halts the run, triggers rollback, and leaves Gate 6 closed. |

### 1.2 Live-window rules

1. One case runs at a time; wait for its expected terminal state before the
   next case.
2. Record UTC start/end per case and overall window.
3. Cost-bearing calls (LLM provider) are counted; stop when the owner cost cap
   is reached even if cases remain.
4. On any stop trigger: stop operator actions, disable/disconnect the test
   WAHA session or test path as directed by the rollback owner, revoke
   temporary credentials, capture sanitized evidence, and close the window.
5. Ambiguous WhatsApp sends are **never** auto-resent by the operator, a
   script, or the dead-letter CLI. `DELIVERY_AMBIGUOUS` is fail-closed and any
   resolution is a separate owner/operator dual-control decision.

---

## 2. WAHA live smoke matrix

Bounded cases only. Use the owner-approved test WAHA session configured with
`WAHA_BASE_URL`, `WAHA_SESSION`, `WAHA_API_KEY` (worker) and
`WAHA_WEBHOOK_SECRET` (API + WAHA webhook HMAC). Commands use placeholder
`<API_BASE>` (internal API base for the approved target) and
`<WAHA_BASE>`; never print env values. Deterministic fake-WAHA acceptance
already exists in `scripts/local/acceptance-waha.sh` and does not replace
these live cases.

**Isolation to allowlisted test number:** before the window, pause/disable
production or customer inbound/outbound traffic to the test session or point
the smoke stack at its own session/number owned by the owner; confirm the
only outbound target is `<ALLOWLIST_REF>` (a single allowlisted test number).
Do not connect a customer-facing number. Send only operator-triggered single
messages to `<ALLOWLIST_REF>`.

| ID | Case | Precondition | Safe action / manual step | Expected result | PASS/FAIL evidence fields | Stop / rollback trigger |
|---|---|---|---|---|---|---|
| W1 | Session / connect status | Test WAHA session exists, no customer traffic, credentials root-only | Read session status from the approved target (`GET <WAHA_BASE>/api/sessions/<WAHA_SESSION>` with auth header from env, never echoed) and API `GET <API_BASE>/health/ready` | Session reports WORKING/connected; API ready; no secret or QR payload in evidence | UTC time, HTTP status, session status enum, ready status, PASS/FAIL | 401/auth error, unexpected session state, or any non-test number visible → stop |
| W2 | Webhook HMAC + ACK timing | API and WAHA configured with same `WAHA_WEBHOOK_SECRET`; W1 PASS | Send one minimal synthetic event to the API webhook path (valid HMAC-SHA512 of exact raw body, `X-Webhook-Hmac-Algorithm: sha512`) and one tampered-signature request | Valid event → 200 with expected status (`accepted`/`duplicate`/`ignored` reason per contract); bad signature rejected without DB write; record request→ACK latency | UTC time, HTTP status, response status/reason code, latency ms, PASS/FAIL | Valid HMAC rejected, invalid accepted, or ACK exceeds agreed bound → stop |
| W3 | Duplicate / repeated ACK handling | W2 PASS; one known provider event ID | Replay the exact same valid webhook request body (same event ID) once, then once more | Both replays return 200 `duplicate`; no new inbound job/message created; no duplicate outbound send | HTTP statuses, response statuses, inbound/outbox row counts before/after, PASS/FAIL | Any duplicate row/send or non-200 replay → stop |
| W4 | Reconnect behavior | W1 PASS; test session only | Controlled restart/disconnect of the test WAHA session (approved target only), then wait for reconnect; observe session status and webhook/ingress recovery | Session returns to connected without operator resend; API queue drains correctly; no lost valid inbound or duplicate outbound | UTC times, status transition log (states only), queue/dead-letter counts, PASS/FAIL | Session stuck disconnected past agreed bound, duplicate outbound, or dead-letter growth → stop |
| W5 | Keep-alive / staleness | W1–W4 PASS; monitoring referenced | Observe the test session for the bounded idle observation period (no traffic) and read `/internal/metrics` for WAHA staleness/connected indicators | Session remains connected, no false stale alert within agreed period, metrics reflect state; no traffic sent | Observation window, metric names/values (no secrets), alert events count, PASS/FAIL | Unexpected disconnect, false alert, or repeated reconnect loop → stop |
| W6 | Idle / ambiguous-send safety (`DELIVERY_AMBIGUOUS`) | W1–W5 PASS; one queued test outbox row targeting only `<ALLOWLIST_REF>`; test path only | Drive one test send and force an ambiguous provider outcome (e.g. WAHA unreachable after send attempt / timeout in an isolated test configuration) so the row lands `dead_lettered` with `DELIVERY_AMBIGUOUS`; then inspect the row and attempt dry-run requeue through the operator CLI. On a deployed approved target use the service image binary, e.g. `docker compose -f <approved-compose-file> exec api /app/dead-letter inspect --queue outbox --id <uuid>` and `... exec api /app/dead-letter requeue --queue outbox --id <uuid> --actor <operator-ref> --reason '<sanitized why>' --dry-run`. On a local source checkout only, use `cd services/api && go run ./cmd/dead-letter inspect --queue outbox --id <uuid>` then `go run ./cmd/dead-letter requeue --queue outbox --id <uuid> --actor <operator-ref> --reason '<sanitized why>' --dry-run`. `--actor` and `--reason` are required: the CLI validates them before policy classification, so omitting them yields a validation error instead of the policy refusal code | Row classified `DELIVERY_AMBIGUOUS`; CLI dry-run (with valid `--actor` and `--reason`) refused `AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL`; dry-run makes no mutation and writes no audit row; no auto-resend; no second message reaches `<ALLOWLIST_REF>` | Queue/outbox row ID (UUID), status, error code, CLI refusal code, outbox status/attempts unchanged (no mutation), no audit row inserted, outbox send-attempt count, recipient receipt count (0 or 1 expected), PASS/FAIL | Any automatic resend, duplicate delivery, bulk send, or CLI allowing requeue → stop |

**WAHA exclusions:** no QR/session provisioning against a real customer
number, no group/broadcast sends, no Gate 3A embedding/hybrid calls, no
probing unknown WAHA instances, no operator-triggered resend of ambiguous
rows.

---

## 3. LLM / provider live smoke matrix

Runtime: configured agent runtime DeepSeek path (`AGENT_LLM_API_KEY` or
`DEEPSEEK_API_KEY`, `AGENT_LLM_MODEL`, `AGENT_LLM_API_BASE` if set,
`AGENT_LLM_TIMEOUT_SECONDS`, `AGENT_LLM_MAX_RETRIES`). Gate 3A remains parked:
`KNOWLEDGE_EMBEDDING_ENABLED=false`, FTS-only retrieval; no embedding provider
call, no hybrid retrieval, no Gate 3A evaluation.

Use one owner-approved knowledge question answerable from published FTS
corpus, one out-of-scope question, and one forced timeout/error case. Record
only metadata: status, citation count/presence, latency, token/cost estimate
if available from provider response headers/usage, error class/code. **Never
store prompts, model response text, retrieved content, API keys, or auth
headers in evidence.**

| ID | Case | Precondition | Safe action / manual step | Expected result | PASS/FAIL evidence fields | Stop / trigger |
|---|---|---|---|---|---|---|
| L1 | Grounded answer with citation/evidence | FTS corpus published; `KNOWLEDGE_EMBEDDING_ENABLED=false`; cost cap and timeout configured | Ask one owner-approved in-scope question through the approved API/chat path to the test conversation only | Response is grounded in FTS evidence, includes at least one valid citation/evidence reference, no provider error | Run/request ID, latency ms, citation count/validity bool, provider call count, usage/cost estimate, PASS/FAIL | No citation, contradiction with corpus, or unapproved provider call → stop |
| L2 | Refusal / no-answer path | Same as L1 | Ask one owner-approved out-of-scope / unanswerable question | Runtime refuses or returns safe no-answer without fabricating; no provider escalation beyond cap | Run ID, latency ms, refusal/no-answer bool, citation count, PASS/FAIL | Fabricated answer presented as fact or unsafe content → stop |
| L3 | Timeout / provider error path | Same as L1; timeout value known | Trigger the approved timeout/provider-error condition (e.g. invalid/unreachable test provider endpoint or forced timeout in isolated test config, per owner-approved method; do not disturb other traffic) | Runtime returns controlled user-safe error/timeout handling; no silent success; no infinite retry; bounded attempts per `AGENT_LLM_MAX_RETRIES` | Run ID, latency ms, error class/code (sanitized), retry/attempt count, PASS/FAIL | Unbounded retries, crash, leaked error detail/secret, or non-user-safe failure → stop |

**Cost cap rule:** the owner sets a numeric cap in the approval record. Stop
when cumulative provider spend/usage reaches the cap, or when call count
reaches the agreed maximum, whichever comes first. If provider usage data is
unavailable, count calls and stop at the approved call count.

**Privacy rule:** evidence may include model name, token counts, latency, and
PASS/FAIL only. No prompt text, answer text, user data, or credentials.

---

## 4. Email delivery / retry / bounce matrix

### 4.1 Two distinct paths (do not conflate)

| Path | What it is | Current status |
|---|---|---|
| Alertmanager SMTP alert path | Infrastructure alerts emailed to the owner channel via SMTP (WS5/WS6 context) | **Unconfirmed attempt only.** A one-off local `Gate6AlertPathTest` attempt raced past `failed_total` and kept no logs; the owner searched Inbox and found no message. The updated test alert reports only `PASS_ATTEMPT` + `PENDING_OWNER_RECEIPT`. No owner receipt exists; alert email delivery is not verified. Covers alert email only. |
| D10 production auth/app email | Web app security email via `AUTH_EMAIL_WEBHOOK_URL`, `AUTH_EMAIL_WEBHOOK_SECRET` (>=32 chars), `AUTH_EMAIL_FROM` over HTTPS POST; used for auth/security notifications | **Not yet live-verified** for delivery, retry, bounce/rejection, or sender/webhook behavior. Requires owner credentials and allowlisted test recipient. |

No confirmed alert receipt exists; the unconfirmed alert attempt must not be cited as D10 email proof or as verified alert delivery.

### 4.2 Live cases

If owner has not supplied the HTTPS email webhook URL/secret, sender identity,
and an allowlisted test recipient, D10 cases are **BLOCKED** and Gate 6
remains limited unless the owner issues the written waiver in Section 6.

| ID | Case | Precondition | Safe action / manual step | Expected result | PASS/FAIL evidence fields | Stop / trigger |
|---|---|---|---|---|---|---|
| E1 | Auth email delivery to allowlisted recipient | Owner-approved webhook URL/secret, sender, test recipient; production-like target; single test user/recipient only | Trigger one owner-approved security email (e.g. password reset or invitation for the test account) to `<TEST_RECIPIENT_REF>` | Webhook accepts (2xx), email arrives at allowlisted recipient within agreed bound, sender matches `AUTH_EMAIL_FROM`; recipient confirms receipt | UTC time, webhook HTTP status, delivery bool, elapsed to receipt, recipient ref (not raw address), PASS/FAIL | Non-2xx, wrong recipient/sender, secret or body leaked in logs/evidence → stop |
| E2a | Controlled non-2xx webhook failure (actual behavior) | E1 PASS; owner-approved way to force one controlled non-2xx/timeout on the test webhook without touching real recipient | Trigger one security email and make the test webhook return non-2xx (or time out) once. Observe actual implemented behavior: `sendSecurityEmail` performs **one** synchronous `fetch` POST per trigger and throws on non-2xx; there is **no** automatic retry/backoff. Do not repeat the trigger automatically | Exactly one POST attempt observed for that trigger; failure surfaced as controlled error (`email webhook returned HTTP <status>`), no silent success, no crash; no duplicate POST from the transport | UTC time, POST attempt count (expect 1), HTTP status, error class/message (sanitized, no secret/body), PASS/FAIL | More than one POST per trigger, silent success, crash, or secret/body in logs → stop |
| E2b | Recovery notification resume (optional, only if owner approves) | E2a PASS; owner-approved test recovery operation; `recovery_notification_outbox` present | Run the approved recovery operation so one email is attempted and fails; then rerun the **same** recovery operation ID (`AUTH_RECOVERY_OPERATION_ID`) per the hardening runbook. Note this is documented at-least-once resume of the same operation, not automatic backoff retry; a crash after provider acceptance but before delivered-state commit can repeat the email | Durable failed notification intent recorded after failure; rerunning the same operation ID retries delivery once without rotating credential again; no message to any non-allowlisted recipient | HTTP status(es), outbox row status (no body), attempt count, recipient ref, PASS/FAIL | Retry rotates credential, sends to wrong recipient, or loop repeats without operator control → stop |
| E2c | Automatic retry/backoff or provider-side retry | Documented decision only | None unless owner explicitly requires this behavior. Current code has no automatic retry/backoff; provider-side retry policy is a provider setting not validated by this transport | If owner requires it: explicit implementation/approval is needed first; otherwise mark BLOCKED and cover with the written waiver (Section 6), not as a PASS | Decision record (required / waived / blocked), PASS/FAIL n/a if waived | Claiming bounded retries or backoff that is not implemented → stop/waiver required |
| E3a | Synchronous webhook rejection surfaced safely | E1 PASS; owner-approved way for test webhook to reject (non-2xx) for the allowlisted recipient | Trigger one security email against the rejecting test webhook; observe error handling and operator visibility. `sendSecurityEmail` throws generic `email webhook returned HTTP <status>` on non-2xx; `EMAIL_PROVIDER_REJECTED` is only an OpenAPI example for `failStaffInvitation`, not produced by this email transport | Rejection surfaced as controlled failure, logged without secrets/body/recipient, no crash, no silent success | HTTP status, error class/message (sanitized), handled bool, log scan clean bool, PASS/FAIL | Silent success on rejection, secret/body/address in logs, or crash → stop |
| E3b | Provider-side post-2xx bounce / complaint handling | Requires owner-supplied approved provider status/report method (delivery receipt, bounce webhook, suppression report) and allowlisted test method | **BLOCKED by default.** The HTTPS email webhook transport has no bounce callback and no post-2xx provider status intake. Only run if owner supplies an approved provider-report method and safe test recipient scenario; otherwise record written waiver (Section 6) | With approved method: bounce/complaint is detected and handled/logged without PII leak; without it: explicitly blocked/waived, no claim of bounce handling | Provider report status/code, detection bool, handled bool, evidence clean bool; or BLOCKED/waived reference, PASS/FAIL | Claiming bounce handling without provider mechanism; raw address/body in evidence; or unhandled bounce with silent success → stop |
| E4 | Alert SMTP path check (unconfirmed; requires fresh owner-approved test) | Only if owner approves one fresh alert test; prior attempt has no owner receipt and kept no logs | Send one test alert to the owner-approved recipient and observe delivery; never cite the prior `PASS_ATTEMPT`/`PENDING_OWNER_RECEIPT` attempt as delivery proof | One alert delivered and confirmed by recipient; otherwise remains unconfirmed/BLOCKED or waived | Fresh UTC time, test-alert result, recipient confirmation bool (no raw address), PASS/FAIL | Same as E1; treat any claim of receipt without confirmation as FAIL |

Implemented transport facts (do not overstate in evidence):
- `sendSecurityEmail` performs one synchronous HTTPS POST (`fetch`) per
  trigger and throws on non-2xx; there is no automatic retry/backoff.
- The recovery notification outbox (`recovery_notification_outbox`) resumes
  by rerunning the same recovery operation ID (`AUTH_RECOVERY_OPERATION_ID`),
  documented at-least-once; this is an operator-controlled resume, not
  automatic backoff retry.
- The transport has no bounce/complaint callback and returns a generic HTTP
  status error; `EMAIL_PROVIDER_REJECTED` is an OpenAPI example for
  `failStaffInvitation`, not emitted by this transport.

**Safe evidence:** status codes, attempt counts, timings, error class codes,
recipient reference IDs, PASS/FAIL. **Never** raw email addresses, message
bodies, links with tokens, webhook secrets, bearer headers, or provider keys.

---

## 5. Evidence and failure policy

### 5.1 Evidence record (per approved live run)

Evidence is stored in an owner-approved location outside the repo (or in a
sanitized report file approved by the owner). Minimum fields:

- Exact candidate SHA (40-char) and clean-tree confirmation.
- Overall UTC start/end and per-case UTC start/end.
- Approval reference (owner message/record ID) with approved window, cost cap,
  and scope.
- Allowlisted test number and recipients by **reference ID only**, never raw
  values.
- Provider spend/cost cap: cap value, observed calls/usage/cost (or call
  count if usage unavailable).
- Observer name/role and rollback owner name/role.
- Per case: case ID, PASS/FAIL, sanitized evidence fields from the matrix,
  stop-trigger observed yes/no, action taken.
- Sanitized logs/metrics/API status excerpts with secrets/PII/content removed.
- Secret/PII scan result of the evidence bundle (must be clean).

### 5.2 PASS / FAIL and failure policy

- A case is PASS only when every expected result in its matrix row is met at
  the exact candidate.
- Any FAIL, any stop trigger, any leak of secret/PII/content into evidence or
  logs, or any unapproved side effect (bulk send, duplicate send, unintended
  recipient, embedding call) immediately stops the run.
- On stop: operator halts, rollback owner performs the approved rollback
  (disable test WAHA session/path, revoke temporary credentials, stop smoke
  test stack, restore previous config if changed), and Gate 6 remains CLOSED
  until a new owner-approved run or waiver.
- Never auto-resend an ambiguous WhatsApp send. Never send bulk messages.
- Partial coverage (e.g. WAHA PASS, email BLOCKED) leaves Gate 6 closed for
  the uncovered area unless a written waiver names it.

---

## 6. Written waiver template (D7)

A waiver is valid only when written and dated by the owner (or owner-approved
record) and names all fields below. It limits Gate 6 to deterministic scope
for the waived area and records residual risk; it cannot silently claim live
readiness.

```markdown
## Gate 6 WS7 Written Waiver — <AREA: WAHA / LLM provider / D10 email / admin browser-a11y>

- **Area waived:** <which live smoke area/cases from this matrix are not executed>
- **Exact candidate SHA:** <full frozen 40-char SHA> (required; a waiver with an unfrozen/placeholder SHA is only an intent record and cannot close Gate 6 until linked to the signed record naming that exact SHA)
- **Rationale:** <why live execution is not done now, e.g. no live credentials/number/recipient, cost, timing>
- **Residual risk:** <what could differ in real operation and is not proven live; impact if it happens>
- **Gate 6 scope after waiver:** <states explicitly that Gate 6 is limited to deterministic/local evidence for this area and which areas remain live-verified>
- **What claim is NOT made:** <explicitly: no claim of live readiness / real WAHA delivery / real provider behavior / real email delivery-retry-bounce for this area>
- **Mitigations / follow-up condition:** <deterministic tests relied on, alerting/monitoring, when live smoke must be repeated, e.g. before production reliance or first real traffic>
- **Owner:** <name/handle>
- **Date (UTC):** <YYYY-MM-DD>
```

Waiver guardrails:
- Waiving live WAHA, email, or LLM limits Gate 6 to deterministic scope; the
  release record must say so plainly.
- A waiver never covers a failed case, a known defect, or secret/PII leakage.
- A waiver does not approve production deploy or Gate 4/5/6 closure by itself.
- Admin browser/a11y is Forge's area; if excluded it needs its own waiver
  entry in the same record or a separate one.

---

## 7. Owner inputs / decisions checklist before any live execution

Nothing below may be executed until every required input is recorded and the
separate live approval is given. Mark unavailable items as BLOCKED or waive
them in writing (Section 6).

- [ ] **Exact candidate SHA** supplied by Atlas (full 40-char), clean tree, CI
      green at that SHA.
- [ ] **Written Gate 6 / live-execution approval** for that exact SHA (or
      explicit decision to remain design/deterministic-only with waivers).
- [ ] **Bounded UTC time window** (start/end).
- [ ] **Allowlisted test WhatsApp number** (by reference ID), and confirmation
      no customer traffic reaches the test session/path; safe isolated target
      or staging identified.
- [ ] **WAHA credentials/session**: `WAHA_BASE_URL`, `WAHA_SESSION`,
      `WAHA_API_KEY`, `WAHA_WEBHOOK_SECRET` delivered root-only/out-of-band;
      test session ownership confirmed; approved way to force the ambiguous
      case without affecting any real contact.
- [ ] **LLM provider key and cost cap** (numeric cap and/or max call count);
      approved provider base/model; approved test questions (in-scope and
      out-of-scope); approved timeout/error trigger method; confirmation
      `KNOWLEDGE_EMBEDDING_ENABLED=false` / no Gate 3A calls.
- [ ] **D10 email inputs or written waiver**: `AUTH_EMAIL_WEBHOOK_URL`,
      `AUTH_EMAIL_WEBHOOK_SECRET`, `AUTH_EMAIL_FROM`, allowlisted test
      recipient reference; approved retry and bounce/rejection test method
      that does not spam or touch real users.
- [ ] **Observers** (owner/Atlas/operator) and **stop/rollback owner** named;
      rollback actions agreed (disable test WAHA session, revoke temporary
      credentials, stop test stack, restore config).
- [ ] **Evidence location** and sanitizer/scan step agreed; confirmation no
      secrets/raw addresses/numbers/PII/content enter evidence or repo.
- [ ] **Decision record**: live approval vs written waiver per area (WAHA,
      LLM provider, D10 email; admin browser/a11y owned by Forge).

---

**Gate 6 status: CLOSED / NOT APPROVED.** This matrix is a prerequisite design
artifact only. It authorizes no live execution, deploy, or production access.
