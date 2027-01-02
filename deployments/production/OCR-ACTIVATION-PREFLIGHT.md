# OCR activation Gate 6 preflight checklist (Neuralwatt wire-up)

Prepared locally for base `origin/master` `d7ec0f619ba28bacadbc54fb9405f0e1ca7f962f`
(PR #74 backend `940980a` + PR #73 consumer `d7ec0f6`). This is a checklist,
not approval to deploy or call a provider. `KNOWLEDGE_OCR_ENABLED=false` stays
in force through the main Gate 6 release; activation requires a separate
explicit owner Gate 6 approval. Never print, copy, or paste credentials; use
protected-host env presence checks only.

## 1. Owner decisions and unresolved inputs

- [ ] Separate explicit activation Gate 6 approval recorded on item #434
  (owner, UTC timestamp, exact candidate SHA, observers, stop owner, bounded
  smoke window, budget).
- [ ] Shared Neuralwatt key confirmed: protected-host `NEURALWATT_API_KEY`
  and worker-only `KNOWLEDGE_OCR_API_KEY` hold the same value; no dedicated key
  is required. Verify key presence/equality without printing values (for
  example, compare in a root-only shell and emit only `present`/`match`).
- [ ] Rate card/caps confirmed: standard input `$0.15`, cached input `$0.015`,
  output `$0.60` per 1M tokens; `KNOWLEDGE_OCR_FLEX_MULTIPLIER=0.65`;
  `KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD=10.00` UTC calendar month;
  `KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD=0.01`;
  `KNOWLEDGE_OCR_COST_ALERT_USD=8.00`; no provider-side per-key allowance.
- [ ] Owner-confirmed energy rate recorded: positive finite
  `KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00` (USD/kWh). OCR stays disabled by
  default; activation validation fails closed on blank, zero, negative, or
  non-finite values. Do not substitute a value.
- [ ] Retention/DPA/cross-border agreed; ledger metadata-only rows immutable,
  retained at least 24 months, no cascade delete, no purge while reconciliation
  or uncertain rows are open; nullable `job_id`/`version_id` orphans retained
  through expiry.

## 2. Release and M2 consumer-fleet compatibility

- [ ] Candidate deployment includes the Neuralwatt-aware API/web/BFF/
  agent-runtime builds and migration `000018`; record current `current.env` /
  `previous.env` SHAs and candidate release manifest SHA-256.
- [ ] Verify every live API, web/BFF, and agent-runtime instance reports the
  compatible candidate image digests (containers match release manifest and
  health checks are ready). No old consumer may remain able to read a document
  while Neuralwatt rows can be written; main release keeps OCR off/default
  provider selection safe.
- [ ] Verify contract compatibility in build/CI evidence: API/OpenAPI provider
  enum includes `neuralwatt`; BFF/UI parser accepts the approved provider and
  fails closed on unknown providers (`invalidResponse`/`OCR_RESPONSE_INVALID`);
  agent-runtime vendored contract/test coverage is on the same build. Record CI
  run IDs and exact candidate SHA.
- [ ] Rollback invariant recorded: do not roll back web/BFF/API below the
  Neuralwatt-aware contract while stored `extraction_metadata.ocr.provider ==
  "neuralwatt"` rows may be read; preferred rollback keeps compatible consumers
  and disables OCR/worker.

## 3. Migration 000018 precondition and backup

- [ ] Recent verified PostgreSQL backup/restore evidence (RPO `<=24h`) and
  verified R2 backup prefix; no ad-hoc migration shell on production.
- [ ] Record pre-deploy schema: `SELECT version, dirty FROM schema_migrations`
  must be clean (`dirty=false`), expected transition from schema 16 (or 17)
  through additive `000017`/`000018`; confirm `000018` up creates
  `knowledge_ocr_cost_ledger` and down refuses non-empty rows.
- [ ] Pre-activation ledger check: `knowledge_ocr_cost_ledger` exists/readable
  and has zero rows (main Gate 6 keeps OCR off). No ledger data is deleted to
  enable a rollback.
- [ ] Rollback drill precondition: schema 18 -> 16 only with zero OCR jobs and
  zero ledger rows; reject dirty/unproven/unsupported state and emit only
  bounded redacted diagnostics. See `MIGRATION-000018-OCR-LEDGER.md`.

## 4. Protected-host configuration and Compose validation

- [ ] Root-only production env has `KNOWLEDGE_OCR_ENABLED=false` during the
  main release; activation flips it only in the separate approved change.
- [ ] Shared non-secret values on API + `knowledge-ocr-worker`:
  `KNOWLEDGE_OCR_PROVIDER=neuralwatt`, `KNOWLEDGE_OCR_SERVICE_TIER=flex-35`,
  `KNOWLEDGE_OCR_PAGE_TIMEOUT=6m`, `KNOWLEDGE_OCR_JOB_TIMEOUT=60m`.
- [ ] Worker-only values on `knowledge-ocr-worker` only: `KNOWLEDGE_OCR_BASE_URL`
  (`https://api.neuralwatt.com`), `KNOWLEDGE_OCR_API_KEY` (shared key),
  `KNOWLEDGE_OCR_MODEL=deepseek-v4.1-flash-flex`, concurrency `2`,
  response/output/inline-image caps, rate card, flex multiplier, monthly cap,
  page reservation, alert threshold, and owner-confirmed energy rate.
- [ ] API/web/general workers never receive `KNOWLEDGE_OCR_API_KEY`,
  `KNOWLEDGE_OCR_BASE_URL`, model, rate-card, or caps; service networks remain
  `backend`+`egress` for the opt-in `ocr` profile only.
- [ ] Run `validate-production.sh` at exact candidate; confirm provider/tier/
  timeout parity, worker-only secret isolation, owner-confirmed energy rate
  (`10.00`) with blank/zero/negative fail-closed behavior, Compose shape, and
  `promtool`/`amtool`/blackbox validations all pass. `OCR_WORKER_IMAGE` is
  digest-pinned from the release manifest.

## 5. Observability and alerts

- [ ] Prometheus loads `alulum-gate6-knowledge-ocr` rules; confirm
  `AlulumKnowledgeOcrWorkerTargetDown` joins `up{job="knowledge_ocr_worker_metrics"}`
  with `alulum_knowledge_ocr_enabled == 1` and stays silent when disabled.
- [ ] Confirm new rules are present: `AlulumKnowledgeOcrTierMismatch`,
  `AlulumKnowledgeOcrCostCapReached`, `AlulumKnowledgeOcrEstimatedCostHigh`
  (owner `$8.00` threshold), and `AlulumKnowledgeOcrUncertainBilling`.
- [ ] Verify metadata-only metrics exposition (tokens/energy/estimated cost/
  cap/uncertain/tier mismatch; results include `tier_mismatch` and `cost_limit`)
  and no content, document, user, or secret labels.
- [ ] Alert delivery to owner channel tested by the approved alert test path;
  record attempt/receipt evidence without provider body or document content.
- [ ] Runbook read: `OBSERVABILITY.md#knowledge-ocr-cost-tier-and-operator-recovery`
  including m5 operator recovery, uncertain reservation reconciliation, UTC
  cap period, ledger orphan/retention policy, and rollback drill.

## 6. Bounded live smoke plan (only after activation approval)

One bounded session, non-sensitive synthetic fixtures, at most 4–6 pages total
and estimated cost `<= $0.10` (`status` to be verified before start; stop on
any failure/cap/alert). Never use student/real documents, secrets, or PII.

Fixtures:
- [ ] small printed Indonesian PNG;
- [ ] table JPG;
- [ ] one-page scanned PDF exercising Poppler raster fallback (optionally an
  embedded-text PDF page for comparison).

Pass criteria:
- [ ] expected key phrases/table cells present (minor whitespace/punctuation
  differences acceptable);
- [ ] no layout/ref/box tokens, prompt leakage, or markup artifacts;
- [ ] correct `[Halaman N]` and page counts;
- [ ] metadata `provider=neuralwatt`, `model=deepseek-v4.1-flash-flex`,
  `service_tier=flex-35`, tokens/cached/energy/cost captured as applicable;
- [ ] ledger finalized rows match OCR pages and UTC calendar-month reconciled
  cost is `<= cap`; no unreconciled uncertain rows remain (or owner explicitly
  reconciles them before continuing);
- [ ] UI shows approved labels: extractor `OCR · Neuralwatt (DeepSeek V4.1
  Flash)`, metadata `DeepSeek V4.1 Flash Flex (deepseek-v4.1-flash-flex)`,
  and `Estimasi biaya (bukan tagihan)`;
- [ ] timeout copy reflects loaded policy `360s`/`3600s` (no stale 30s);
- [ ] rollback check: set `KNOWLEDGE_OCR_ENABLED=false`, stop opt-in `ocr`
  profile; uploads reject with `UNSUPPORTED_FILE_TYPE`/HTTP 415, worker job if
  any fails `OCR_DISABLED`, and ledger remains intact. Confirm no provider call
  after rollback.

## 7. Rollback and post-activation

- [ ] Record activation flag, worker-only config, candidate SHA, key presence
  (never value), UTC window, estimated/billed reconciliation, and rollback
  result in owner-visible evidence.
- [ ] Activation-off rollback is preferred: keep Neuralwatt-aware consumers,
  disable flag, remove/stop OCR profile; do not delete documents, jobs, or
  ledger rows. Provider-side tokens held after timeout are reconciled from
  ledger uncertain rows; no automatic duplicate submission.
- [ ] Monitor tier mismatch, cost cap/threshold, uncertain billing, job/provider
  errors, queue age, and target health after activation; stop and rollback on
  any unexpected cost, leakage, or tenant/consumer incompatibility.
- [ ] If a full release rollback is unavoidable, follow
  `MIGRATION-000018-OCR-LEDGER.md` (schema 18 -> 16 only when clean, zero OCR
  jobs, zero ledger rows) and the consumer rollback invariant.
