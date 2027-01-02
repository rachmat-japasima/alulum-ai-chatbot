# Gate 6 Release Acceptance, Bounded Live Smoke, and Waiver Record (WS7)

**Status: TEMPLATE / NOT APPROVED — Gate 4, Gate 5, and Gate 6 are CLOSED.**
Gate 6 remains closed until the owner fills and signs the owner-only blocks
below and the WS8 Gate 6 approval record. Merge, CI green, and review Ready are
never Gate 6 approval. This file defines the WS7 acceptance record, bounded
live-smoke control sheet, rollback policy reference, and written waiver
register. It authorizes no deploy, no DNS/TLS/firewall change, no secret use,
and no live WAHA/provider/email/LLM call.

Canonical owner approval record template (WS8, branch
`docs/alulum-ai-chatbot-gate6-reconciliation`, pending merge):
`docs/delivery/GATE-6-APPROVAL-RECORD.md`. This file must not contradict that
record; if they differ, the signed Gate 6 record wins.

## 1. Status and gate model

| Gate | Meaning | Status | Approver | UTC date | Scope | Exact candidate SHA | Record link |
|---|---|---|---|---|---|---|---|
| Gate 4 | Push branch / open PR | **CLOSED** | `[owner fills]` | `[owner fills]` | `[owner fills]` | `[40-hex SHA]` | `[owner fills]` |
| Gate 5 | Merge to `master` | **CLOSED** | `[owner fills]` | `[owner fills]` | `[owner fills]` | `[40-hex SHA]` | `[owner fills]` |
| Gate 6 | Deploy + bounded live smoke | **CLOSED / NOT APPROVED** | `[owner fills]` | `[owner fills]` | `[owner fills]` | `[40-hex SHA]` | `[owner fills]` |

Owner-only signature fields (filled by the owner, never by a bot):

- Gate 6 decision: `[APPROVE | APPROVE WITH WAIVERS | REJECT]`
- Owner identity: `[owner fills]`
- Reference owner message/event: `[owner fills]`
- Statement acknowledged: "Gate 4/5 merge, CI green, and review Ready are not Gate 6 approval."
- Linked WS8 record and waiver IDs: `[owner fills]`

A Gate 6 approval covers one exact candidate SHA, the written scope, and the
listed waivers only. A new commit or a changed scope needs a new record.

## 2. Candidate inventory

Candidate is **not frozen**. No row below is complete for the final candidate.

| Field | Value |
|---|---|
| Exact candidate commit SHA | `[owner/WS0 fills: 40-hex]` |
| Tree SHA / merged `master` SHA | `[owner/WS0 fills]` |
| Branch / PR | `[owner/WS0 fills]` |
| Base | `9e6fafe457e0ff1fdb4b18071dcc4128aeecc8d7` (WS6 head at template time; verify) |
| Release manifest artifact link / hash | `[WS1 workflow artifact; hash]` |
| Migration version at candidate | `[verify: 18 expected after owner-approved release; production baseline 16; migration 000018 down refuses non-empty ledger rows]` |
| OpenAPI/contracts version at candidate | `[verify at candidate]` |
 | Gate 3A state at candidate | env-driven wiring present; production default `KNOWLEDGE_EMBEDDING_ENABLED=false` (FTS-only) until owner-approved activation; `KNOWLEDGE_EMBEDDING_EVAL_LIVE=false`, verifier absent, provider credentials/base URLs only on `api` + `knowledge-embedding-worker`; media/PDF OCR remains `KNOWLEDGE_OCR_ENABLED=false` with `KNOWLEDGE_OCR_PROVIDER=neuralwatt`, `KNOWLEDGE_OCR_SERVICE_TIER=flex-35`, shared API/worker `KNOWLEDGE_OCR_PAGE_TIMEOUT=6m`/`KNOWLEDGE_OCR_JOB_TIMEOUT=60m`, separate Poppler `OCR_WORKER_IMAGE`/`knowledge-ocr-worker` opt-in `ocr` profile, worker-only shared `KNOWLEDGE_OCR_API_KEY` and rate/cap config (`KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD=10.00`, `KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00`, alert `$8.00`), and additive migration `000018`; activation validation fails closed on blank, zero, negative, or non-finite energy rate values; separate explicit activation Gate 6 plus bounded smoke is required before activation |

Immutable image digests from the WS1 release manifest (`@sha256:<64 hex>`):

| Image | Digest |
|---|---|
| `API_IMAGE` | `[WS1 manifest]` |
| `WEB_IMAGE` | `[WS1 manifest]` |
| `WEB_TOOLS_IMAGE` | `[WS1 manifest]` |
 | `AGENT_RUNTIME_IMAGE` | `[WS1 manifest]` |
| `EMAIL_RELAY_IMAGE` | `[WS1 manifest]` |
| `OCR_WORKER_IMAGE` | `[WS1 manifest; separate Poppler OCR worker image built from services/api/Dockerfile.ocr]` |
| Base image pins (`POSTGRES_IMAGE`, `REDIS_IMAGE`, `CADDY_IMAGE`, observability images) | `[WS1 env, verified by validate-production.sh]` |

### Required workstream evidence (none complete for the final candidate yet)

| WS | Required evidence at exact candidate | Source in repo | Status |
|---|---|---|---|
| WS0 | Hosted CI all required checks green; clean tree; `make local-project-check`; Compose config validation; deterministic local acceptance runs only in an isolated checkout, CI runner, or separate Docker daemon with no live or persistent `alulum-local-core` stack (`make local-test`, `make local-embedding-test`, `scripts/local/acceptance-waha.sh`, `scripts/local/acceptance-admin.sh`); those three scripts hardcode project `alulum-local-core` and `ACCEPT_RESET=1` can remove its persistent volumes — never run `ACCEPT_RESET=1` against the owner local stack; `acceptance-admin.sh` honors `ALULUM_ACCEPT_PROJECT` and refuses `alulum-local-core`; sanitized secret/log scan; evidence paths recorded | `.github/workflows/ci.yml`, `Makefile`, `scripts/local/` | **NOT COMPLETE — candidate not frozen** |
| WS1 | `validate-production.sh` PASS; immutable digest manifest; deploy/rollback validation without production contact; protected release workflow dry validation | [`README.md`](README.md), [`docker-compose.yml`](docker-compose.yml), `scripts/deploy/validate-production.sh`, `scripts/deploy/deploy-production.sh`, `scripts/deploy/rollback-production.sh`, `.github/workflows/production-release.yml` | **NOT COMPLETE as final-candidate evidence** |
| WS2/R2-2 | Clean-target backup/restore drill PASS with row-count/checksum verification plus encrypted legacy host WAHA session coverage and clean-target restore guard; R2 selected knowledge profile (`e5856`) with `docker-compose.r2.yml`; encrypted backup upload/read/retention/restore drill on loopback fake R2 (separate private backup bucket/prefix, remote checksum verification, bounded local staging, 30-day R2 retention, no local archive) | `deployments/production/{BACKUP-RESTORE.md,docker-compose.r2.yml,backup.env.example}`, `scripts/backup/{lib.sh,backup.sh,restore.sh,drill.sh,tar-inventory.py,r2-s3.py,fake-r2-server.py}` (branch `feature/alulum-ai-chatbot-infra-gate6-r2-storage`, pending review/merge) | **NOT COMPLETE as final-candidate evidence; local fake-R2 drill PASS on branch; live R2 smoke NOT VERIFIED (owner Gate 6)** |
| WS3 | Migration 000016 rehearsal PASS with timing/locks/dirty-repair policy | `deployments/production/MIGRATION-000016-REHEARSAL.md`, `scripts/backup/rehearse-migration-16.sh`, `scripts/backup/migration-16-dirty-repair.sql` (branch `feature/alulum-ai-chatbot-infra-gate6-ws3-migration-rehearsal`, pending merge) | **NOT COMPLETE as final-candidate evidence** |
| WS4 | Worker production config, contract packaging, health/readiness contracts (D4/D11) | `deployments/production/docker-compose.yml`, `services/api/README.md`, `services/agent-runtime/docs/operations.md`, `docs/11-deployment-vps.md` | **NOT COMPLETE as final-candidate evidence** |
| WS5 | Observability config validated; alert path tested to owner channel; log rotation/secret scan | [`OBSERVABILITY.md`](OBSERVABILITY.md), `scripts/observability/test-alert.sh`, `scripts/observability/scan-logs.sh`, `scripts/observability/selftest.sh` | **NOT COMPLETE as final-candidate evidence** |
| WS6 | Dead-letter CLI tests/validation, alerts, runbook | [`OBSERVABILITY.md`](OBSERVABILITY.md) (Runbooks → Dead-letter triage), `/app/dead-letter` in API image | **NOT COMPLETE as final-candidate evidence** |
| WS7 | Bounded live smoke matrix (Anvil) and admin browser/a11y doc (Forge) merged at candidate; smoke evidence or written waivers per section 3/7 | `docs/delivery/GATE6-WS7-LIVE-SMOKE-MATRIX.md` (branch `feature/alulum-ai-chatbot-api-gate6-ws7-live-smoke`, pending merge), `docs/delivery/GATE6-WS7-ADMIN-BROWSER-A11Y.md` (branch `feature/alulum-ai-chatbot-logic-gate6-ws7-admin-browser`, pending merge) | **NOT COMPLETE — owner input required** |
| WS8 | Docs/ADR reconciliation, legacy exception R-01 (`e5510`), Gate 6 approval record template | `docs/delivery/GATE-6-APPROVAL-RECORD.md`, [`MVP-DECISION-LOG.md`](../../docs/delivery/MVP-DECISION-LOG.md), `docs/adr/ADR-008-PRODUCTION-AUTHENTICATION-PROPOSAL.md`, `docs/adr/ADR-009-llm-and-embedding-providers.md` (reconciliation branch pending merge) | **NOT COMPLETE as final-candidate evidence** |

## 3. Bounded live smoke control sheet (D7/D10)

**Status: BLOCKED — owner input required.** Owner has not supplied candidate
SHA, test number/recipient, credentials, cost cap, UTC window, observers, or
rollback owner. No live call may be made until every field is filled and Gate
6 is approved for that exact candidate.

| Control | Required value |
|---|---|
| Exact candidate SHA | `[40-hex]` |
| UTC start window | `[YYYY-MM-DDTHH:MMZ]` |
| UTC end window | `[YYYY-MM-DDTHH:MMZ]` |
| Allowlisted WhatsApp test number | `[owner supplies, stored outside repo]` |
| Allowlisted email test recipient / sender | `[owner supplies, stored outside repo]` |
| LLM provider cost cap | `[currency + maximum, enforced by budget/window]` |
| No bulk sends rule | Single allowlisted recipient only. No broadcast, no list import, no mass seed, no auto-requeue; the default-off live-smoke sheet makes no Gate 3A embedding provider calls (provider activation is a separate owner-approved gate). |
| Named observer(s) | `[owner fills]` |
| Named rollback/stop owner | `[owner fills]` |
| Stop triggers | Any smoke check FAIL; unexpected recipient or send volume; cost cap reached; window exceeded; secret/message content appears in evidence; API/web/ADK readiness regression; auth/MFA regression; dead-letter growth; alert flood |
| Sanitized evidence location(s) | `[path outside repo; no secrets, QR/session material, message content, or PII]` |
| Failure policy | Any failure: stop smoke, run rollback per section 5, record incident evidence; Gate 6 remains CLOSED and NOT APPROVED |
| Rollback authority | Named rollback/stop owner above, using the approved WS1/WS2/WS3/WS6 procedures |

### Smoke areas and required evidence

| Area | Required live or written-waiver outcome | Related doc | Status |
|---|---|---|---|
| WAHA live smoke W1-W6: real session/QR/number, webhook HMAC + ACK timing, duplicate/repeated ACK handling, reconnect, keep-alive/staleness, idle `DELIVERY_AMBIGUOUS` | PASS/FAIL evidence, sanitized | `docs/delivery/GATE6-WS7-LIVE-SMOKE-MATRIX.md` (pending merge) | **BLOCKED — owner input required** |
| LLM provider grounded answer, refusal, error/timeout, cost within cap | PASS/FAIL evidence, sanitized | `docs/delivery/GATE6-WS7-LIVE-SMOKE-MATRIX.md` (pending merge) | **BLOCKED — owner input required** |
| Email HTTPS webhook + secret + sender to approved test recipient (matrix E1 delivery, E2a/E3a synchronous non-2xx surfaced safely; one POST per trigger); automatic retry/backoff (E2c) and provider post-2xx bounce/complaint (E3b) blocked unless owner approves a provider status/report method | PASS/FAIL evidence, sanitized | section 6 below; `docs/delivery/GATE6-WS7-LIVE-SMOKE-MATRIX.md` section 4 (pending merge) | **BLOCKED — owner input required** |
| Admin browser/a11y at exact candidate | Deterministic evidence at candidate (local or hosted) or explicit owner waiver per D7 | `docs/delivery/GATE6-WS7-ADMIN-BROWSER-A11Y.md` (pending merge) | **BLOCKED — owner input required** |

Admin browser/a11y evidence record — hosted vs local:

- Hosted CI currently does not run the admin browser/a11y suite.
- Mode used: `[hosted CI | recorded local deterministic run | waived]`
- Owner decision if local evidence counts (D7): `[owner event/date]`
- Exact candidate SHA tested: `[40-hex]`
- Evidence path (sanitized): `[path]`
- Result: `[Playwright admin flow x/x, axe violations count, viewport overflow, if owner requires]`

## 4. Pre-deploy gate checklist and ordered deploy sequence

Checklist — all unchecked; every item must hold for the exact candidate before
any Gate 6 action:

- [ ] Exact candidate SHA frozen; clean tree; WS8 `GATE-6-APPROVAL-RECORD.md` filled and owner-signed for Gate 6.
- [ ] Gate 4 and Gate 5 recorded separately; merge/CI green not treated as Gate 6.
- [ ] WS0–WS8 evidence at exact candidate linked in section 2.
- [ ] WS2 verified backup available (encrypted, uploaded to separate private R2 backup bucket/prefix, remote checksum verified, bounded local staging cleaned, restore drill PASS; live R2 credentials/smoke owner-approved separately).
- [ ] WS3 migration 000016 rehearsal PASS and maintenance window agreed.
- [ ] DNS/TLS, firewall/SSH, runtime secrets, registry, and GitHub `production` environment prerequisites from [`README.md`](README.md) satisfied by owner, including deploy-identity `sudo -n systemctl` access for host nginx when a host `nginx.service` owns `80/443`, `WAHA_LEGACY_HOSTNAME` set to the existing legacy WAHA hostname, and `LEGACY_WAHA_CONTAINER=waha`.
- [ ] Legacy WAHA app wiring prerequisites: production env `WAHA_API_KEY` matches the legacy container key (verified read-only through `127.0.0.1:3000`), `WAHA_SESSION=Al-Ulum-Bot`, `WAHA_WEBHOOK_SECRET` >= 32 chars; root-only backup env sets `BACKUP_WAHA_SESSION_DIR=/opt/waha/sessions` and backups include verified `waha_sessions.tar.gz.enc`.
- [ ] WS5 alert channel and named owner ready; WS6 dead-letter procedure ready.
- [ ] Live smoke approval or written waivers per area (section 3/7) recorded.
- [ ] Rollback plan, rollback owner, and stop triggers recorded (section 3/5).

Ordered deploy sequence (high level; use the WS1 workflow/scripts and runbook,
do not improvise untested commands):

1. Confirm exact candidate SHA, owner Gate 6 record, and section 4 checklist.
2. Confirm recent verified WS2 backup in the separate private R2 backup bucket/prefix and stop writers/proxy per WS3 maintenance window; verify backup `backup_run_id` and `r2_verified=1`.
3. Run the legacy WAHA wiring cutover (owner-approved, before the deploy): `cutover-legacy-waha.sh preflight` (read-only; `webhooks_state=obsolete` expected) then `CONFIRM_LEGACY_WAHA_CUTOVER=1 cutover-legacy-waha.sh apply`. This snapshots the prior session config root-only (`<deploy-dir>/legacy-waha-cutover/`), replaces the obsolete n8n webhook targets with the single HMAC-signed app endpoint (`http://api:8080/webhooks/whatsapp`), attaches the legacy container to the private `backend` alias `legacy-waha-internal` when needed, and waits for the session to return to `WORKING`. No container/session/volume deletion; re-run is idempotent; `CONFIRM_LEGACY_WAHA_ROLLBACK=1 cutover-legacy-waha.sh rollback` restores the snapshot.
4. Apply the release via the protected `.github/workflows/production-release.yml` (`operation=release`, `candidate_sha=<SHA>`) or `scripts/deploy/deploy-production.sh` with the immutable release manifest. The workflow snapshots and verifies the active deployment files (Compose/R2/Caddy/scripts/observability) before uploading candidate files; the deploy script verifies that snapshot and starts every non-proxy service (including `migrate` for the candidate embedded schema then `auth-migrate` one-shots) while the current ingress still serves. Gate 6 bundle migration 000017 is rollback-guarded as described in section 5.
5. Bring up API, workers, ADK, web, and observability exactly as defined in [`docker-compose.yml`](docker-compose.yml) plus [`docker-compose.r2.yml`](docker-compose.r2.yml) when `KNOWLEDGE_STORAGE_DRIVER=r2` (deploy scripts select the overlay automatically); no build contexts, no test harness, no local seed, and no `knowledgedata` local volume in R2 mode. `api` and `knowledge-worker` stay on `backend` and join non-internal `egress` so the R2 object-storage probe can reach the internet; `knowledge-embedding-worker` joins `backend`+`egress` for provider embedding calls when enabled.
6. Ingress cutover (handled by the deploy script, not manually): only when every non-proxy service is healthy, the deploy runs the legacy WAHA preflight. The preflight also requires the applied app wiring (`whatsapp-worker` uses `http://legacy-waha-internal:3000` on the private `backend` alias; legacy session webhook is the app-only `http://api:8080/webhooks/whatsapp` with matching HMAC, verified read-only), attaches the legacy container to the internal backend network under alias `legacy-waha-internal`, probes worker -> legacy and legacy -> api, then performs the ingress cutover and, once committed, retires the unpaired Compose WAHA container. It validates `WAHA_LEGACY_HOSTNAME`, checks the legacy host container (`LEGACY_WAHA_CONTAINER`, default `waha`) is running/healthy, is not in the production Compose project, and publishes only `127.0.0.1:3000`; it verifies the edge network is `172.30.0.0/24` with the default `172.30.0.1` gateway (an explicit different gateway is rejected) and that the fixed legacy address `172.30.0.10` (outside the `.2-.6` Compose pins) is unused by any other endpoint, then attaches the container non-persistently to the edge network with `docker network connect --alias legacy-waha --ip 172.30.0.10` and verifies via the edge-network `web` container that `legacy-waha` resolves only to that address, `/ping` returns 200, and unauthenticated `/` and `/dashboard` stay 401/403/404 (same non-public WAHA dashboard/auth constraints; no bypass or new port). An existing legacy attachment on a conflicting address or without the alias fails closed and is not detached by the deploy. Any failure aborts before nginx changes and detaches the attachment only if this deploy created it. Then host `nginx.service` is recorded, stopped, and disabled immediately before `proxy` is started so Compose Caddy can bind `80/443`. On success Caddy owns `80/443`, serves both `PRODUCTION_HOSTNAME` and `WAHA_LEGACY_HOSTNAME`, host nginx stays stopped/disabled, and the `legacy-waha` attachment stays at `172.30.0.10`; the legacy WAHA container's env, volumes, and paired session are never modified (only its session webhook is changed by the owner-approved `cutover-legacy-waha.sh` step). A failure before Caddy owns both ports restores the recorded nginx state (EXIT trap included for catchable exits) and detaches the attachment this deploy created; nginx is never started while `80/443` are bound. Do not use the old order "wait for proxy healthy, then stop nginx" — the proxy cannot bind while host nginx holds the ports.
7. Post-deploy checks (sanitized evidence only): API `/health/live` and `/health/ready`, web `/api/health/live` and `/api/health/ready` (`/api/health` is a compatibility alias only), ADK `/health/live` and `/health/ready`; `cutover-legacy-waha.sh verify` (session `WORKING`, app-only webhook + HMAC, backend alias attached, both internal probes); legacy WAHA `https://<WAHA_LEGACY_HOSTNAME>/ping` returns 200 and unauthenticated `/` and `/dashboard` stay 401/403/404 with valid TLS; auth sign-in, TOTP MFA, admin read surfaces; monitoring targets and alert delivery; queue age and dead-letter state; secret/log scan per [`OBSERVABILITY.md`](OBSERVABILITY.md) and `scripts/observability/scan-logs.sh`.
8. First production bootstrap/recovery only through `scripts/deploy/run-production-job.sh` with the owner-approved profile; no local seed or test capture.
9. Only after the deploy is verified: run the bounded live smoke from section 3 if approved. Any failure stops smoke, triggers rollback per section 5, and Gate 6 remains closed.

## 5. Rollback and recovery references and policy

- **OCR activation and migration 000018 preconditions:** activation is a separate owner-approved Gate 6 after main release; OCR remains `KNOWLEDGE_OCR_ENABLED=false` in the main release. Before applying migration `000018` confirm a recent verified backup, clean schema, and the shared Neuralwatt key/rate card/caps including owner-confirmed `KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00`; migration `000018` is additive and its down migration refuses while `knowledge_ocr_cost_ledger` rows exist. Rollback from schema 18 to 16 requires clean schema, zero OCR jobs, and zero ledger rows; retain ledger rows (metadata-only, immutable, >=24 months, no cascade delete) during uncertain reconciliation. See `MIGRATION-000018-OCR-LEDGER.md` and `OCR-ACTIVATION-PREFLIGHT.md`.

- **Immutable image rollback (WS1):** `scripts/deploy/rollback-production.sh` (or protected workflow `operation=rollback`) restores `releases/previous.env` and archives the rolled-back manifest. Before candidate files are uploaded, the release workflow snapshots the active Compose/R2/Caddy/deploy-script/observability inputs under `releases/deployment-snapshots/<active-sha>/` and verifies their hashes; deploy verifies the snapshot before apply, and manual rollback/automatic rollback restore those previous deployment files before composing the previous images. Rollback validates the previous manifest digests and snapshot, safely pulls missing digest-pinned previous images before failing with explicit markers if unavailable, and for migration 000017 queries the running postgres service via `docker compose exec` with container credentials and refuses dirty/unproven states or any `knowledge_ingestion_jobs` row with `job_kind='ocr'`, runs the guarded `000017` down only for a clean schema 17 with zero OCR jobs, rechecks schema 16, and verifies the previous API's `migrate -direction verify` before applying it. Any guard/down/restore mismatch fails closed without deleting data and emits bounded redacted diagnostics. It uses the same two-phase cutover and legacy WAHA preflight: over an already-cut-over Caddy ingress it keeps the existing `legacy-waha` alias and leaves host nginx untouched; if a rollback cutover fails and restores host nginx, any alias it attached is detached. It never removes volumes and never changes production data automatically. See [`README.md`](README.md). If the app wiring itself must be reverted, run the owner-approved `CONFIRM_LEGACY_WAHA_ROLLBACK=1 cutover-legacy-waha.sh rollback` (restores the snapshot webhook config and removes the backend attachment created by apply; never stops/deletes the legacy container, session, or volumes).
- **Backup restore (WS2/R2-2):** restore only to a clean target from the verified encrypted backup per `deployments/production/BACKUP-RESTORE.md`, preferring `scripts/backup/restore.sh --from-r2 <RUN_ID>` (downloads and checksum-verifies into a private temp dir); target `KNOWLEDGE_STORAGE_DRIVER` must match the manifest, and `r2` targets must not create a `knowledgedata` volume. For manifests with `waha_sessions`, pass a separate clean `--waha-target-dir` that is neither the source path nor a non-empty/symlink target; restore verifies WAHA inventory/ownership. Verify migration version, dirty state, row counts, auth schema, and restored volume ownership before cutover.
- **Migration 000016 policy (WS3/D3):** after human-takeover data exists (`conversations.handling_mode = 'human'` or `assigned_user_id` populated), rollback is forward-fix or restore of the verified pre-migration backup into a clean target. Never run blind migration down, column drop, or volume deletion on live data. Dirty-state repair only through `scripts/backup/migration-16-dirty-repair.sql` with evidence.
- **Ambiguous dead-letter policy (WS6/D6):** never auto-resend `DELIVERY_AMBIGUOUS` rows. `/app/dead-letter` refuses them with `AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL` and has no resend path; resolution requires owner/operator dual control plus manual provider-side verification outside the CLI before any separate documented action. Never retry, requeue, or delete these rows from the CLI. Single-ID `/app/dead-letter` dry-run/requeue with actor/reason/audit applies only to policy-allowed rows (eligible inbound `dead_lettered` in AI mode; retryable/exhausted non-fenced outbox) and is always owner/incident-approved; inbound human-mode, fenced agent outbox, `skipped`, and `cancelled` rows are refused and need explicit documented owner resolution. No bulk requeue, no auto-requeue. See [`OBSERVABILITY.md`](OBSERVABILITY.md#dead-letter-triage).
- **Post-rollback verification:** recheck API/web/ADK health, auth/MFA, admin access, monitoring, queue/dead-letter state, and logs; record sanitized evidence and the incident/post-incident note.
- **No destructive shortcut:** no `docker compose down -v`, no volume or bucket deletion, no database drop, no force push, no bypass of owner approval.

## 6. Future production email/webhook delivery and recovery path (D10)

**Status: BLOCKED — owner input required.** Not verified; no credentials,
recipient, sender, or webhook URL supplied. Production email delivery and the
production bootstrap/recovery path remain open blockers or require an explicit
written waiver under section 7.

Required before Gate 6 can claim live email delivery:

- HTTPS email webhook URL, webhook secret, `RESEND_API_KEY`, and sender identity configured in the root-only runtime env (never in git; names only in `.env.example` per [`README.md`](README.md)). `AUTH_EMAIL_FROM` must be a sender on a Resend-verified domain; no Gmail OAuth credentials are used.
- Delivery to an owner-approved allowlisted test recipient validated (matrix E1), plus synchronous non-2xx failure surfaced safely (matrix E2a/E3a): `sendSecurityEmail` performs one synchronous HTTPS POST per trigger and throws a generic HTTP status error on non-2xx; there is no automatic retry/backoff. Recovery notification outbox resume only by rerunning the same `AUTH_RECOVERY_OPERATION_ID` operation (documented at-least-once, operator-controlled, not automatic backoff). Sanitized evidence only, per `docs/delivery/GATE6-WS7-LIVE-SMOKE-MATRIX.md` section 4 (pending merge).
- Automatic retry/backoff (matrix E2c) and provider-side post-2xx bounce/complaint handling (matrix E3b) are **BLOCKED by default**: the HTTPS webhook transport has no bounce callback or post-2xx provider status intake. They require either an owner-approved provider status/report method and safe recipient scenario, or a written waiver under section 7 (W-03) recording the residual risk and excluding any bounce/retry claim from Gate 6.
- Owner-approved production admin bootstrap/recovery procedure (no local seed, no test capture), named recovery operator, and named fallback operator.
- Owner-named alert/on-call recipient and SMTP relay for the WS5 Alertmanager path (already recorded as owner on-call Rachmat; values absent from git). WS5 alert-path status is `PASS_ATTEMPT` with owner receipt still `PENDING_OWNER_RECEIPT` (attempts/counters only, no confirmed owner receipt), and it is not D10 email proof.

## 7. Written waiver register template (D7/D10)

A waiver is valid only when written by the owner, names one area, gives a
rationale and residual risk, states the exact Gate 6 scope/claims that remain
excluded, and is linked from the signed Gate 6 record. A waiver cannot silently
cover untested production claims; an unlisted or blank area remains an open
blocker, not a waiver.

| ID | UTC date | Area | Rationale | Residual risk | Gate 6 scope / claims excluded | Approver | Expiry / conditions |
|---|---|---|---|---|---|---|---|
| W-01 | `[date]` | WAHA live smoke (matrix W1-W6: session/connect, webhook HMAC + ACK timing, duplicate/repeated ACK, reconnect, keep-alive/staleness, idle ambiguous-send) | `[owner fills]` | `[owner fills]` | `[owner fills]` | `[owner]` | `[expiry/conditions]` |
| W-02 | `[date]` | LLM grounded/refusal/error | `[owner fills]` | `[owner fills]` | `[owner fills]` | `[owner]` | `[expiry/conditions]` |
| W-03 | `[date]` | Email delivery/retry/bounce | `[owner fills]` | `[owner fills]` | `[owner fills]` | `[owner]` | `[expiry/conditions]` |
| W-04 | `[date]` | Admin browser/a11y | `[owner fills]` | `[owner fills]` | `[owner fills]` | `[owner]` | `[expiry/conditions]` |
| W-05 | `[date]` | Other: `[owner fills]` | `[owner fills]` | `[owner fills]` | `[owner fills]` | `[owner]` | `[expiry/conditions]` |

## 8. Open owner decisions and inputs checklist

- [ ] Gate 6 decision: approve exact candidate, approve with waivers, or reject.
- [ ] Per-area live smoke approval or explicit written waiver (WAHA, LLM, email, admin browser/a11y).
- [ ] Live credentials and test inputs supplied outside repo: WAHA API key/session/QR pairing, LLM provider key/model, email webhook URL/secret/sender, WhatsApp test number, email test recipient.
- [ ] Provider cost cap and UTC smoke window.
- [ ] Separate OCR activation Gate 6: owner-confirmed `KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00`, shared Neuralwatt key provisioned in protected host env (API/worker parity; worker-only secret), migration `000018` precondition, bounded live smoke (`OCR-ACTIVATION-PREFLIGHT.md`), and OCR-off rollback drill; main Gate 6 keeps `KNOWLEDGE_OCR_ENABLED=false`.
- [ ] Named observer(s) and named rollback/stop owner.
- [ ] Deploy target/host, DNS/TLS, firewall/SSH, secret installation, registry, and GitHub `production` environment protection.
- [ ] Production bootstrap/recovery operator name and execution window.
- [ ] WS0 exact-candidate rerun and Lens review evidence linked; final candidate SHA frozen.
- [ ] WS2 restore drill and WS3 migration 000016 rehearsal evidence linked for the final candidate.

What remains blocked: everything in sections 1–8 pending owner input. No
deployment, no live smoke, no email/webhook validation, and no production claim
may be recorded from a merge or CI result alone.
