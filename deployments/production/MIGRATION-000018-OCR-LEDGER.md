# Migration 000018 — OCR cost ledger deploy and rollback runbook

Migration `000018_knowledge_ocr_cost_ledger` is additive: it creates the
metadata-only `knowledge_ocr_cost_ledger` table used by the Neuralwatt OCR
worker to reserve and finalize per-attempt cost estimates. It stores no
document content, filenames, prompts, images, secrets, or provider bodies.
Rows are immutable accounting/audit metadata.

## Before applying in a release

1. Read `RELEASE-ACCEPTANCE.md` and confirm the separate owner approval for the
   release; OCR remains `KNOWLEDGE_OCR_ENABLED=false` through the main Gate 6
   release and is activated only by a later explicit Gate 6.
2. Confirm a recent verified PostgreSQL backup/restore point (RPO target
   `<=24h`; use the WS2 backup procedure). Do not run this migration against
   production from a development or ad-hoc shell.
3. Confirm the current schema is clean (`dirty=false`) and record its version.
   The candidate `migrate -direction up` runs the additive 000017 (if not yet
   applied) and 000018 migrations inside the normal release pipeline.
4. Confirm `KNOWLEDGE_OCR_PROVIDER=neuralwatt`,
   `KNOWLEDGE_OCR_SERVICE_TIER=flex-35`, the shared API/worker timeout policy,
   worker-only rate card/caps (including owner-confirmed
   `KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00`), and no API/worker secret leakage
   before any live OCR activation.

## Deploy verification

After the release pipeline applies migrations, verify schema version 18 is
clean, the table is readable and empty (before activation), and `/app/migrate
-direction verify` succeeds in the candidate image. The UTC calendar month cap
window is half-open `[month_start_utc, next_month_start_utc)` on `created_at`;
reserved and uncertain rows count `reserved_cost_usd`, finalized rows count
`estimated_cost_usd`, and all rows remain in their original created month.

## Rollback and down-migration policy

`000018_knowledge_ocr_cost_ledger.down.sql` refuses to drop the table while any
row exists (`cannot roll back 000018: knowledge_ocr_cost_ledger rows exist`).
Never delete or truncate ledger rows to force a rollback. `prepare_rollback_schema`
supports rollback from clean schema 17 or 18 to schema 16 only when there are
zero `knowledge_ingestion_jobs` rows with `job_kind='ocr'` and, for schema 18,
zero `knowledge_ocr_cost_ledger` rows; otherwise it fails closed before
restoring files or applying the previous release. Rollback from a Neuralwatt
activation state first disables OCR (`KNOWLEDGE_OCR_ENABLED=false`), stops the
opt-in `ocr` profile, and keeps Neuralwatt-aware API/web/BFF consumers in place
while stored Neuralwatt rows may exist. Do not roll back consumers below the
Neuralwatt-aware contract while such rows may be read.

## Retention and operator recovery

Ledger rows are metadata-only, immutable, retained for at least 24 months,
with no cascade delete, and must not be purged while reconciliation or uncertain rows
remain open. Nullable `job_id`/`version_id` may remain as orphans after
job/version cleanup until retention expiry. Operators recover hidden-CTA
`OCR_TIER_MISMATCH` / `OCR_COST_LIMIT` failures only through the runbook and
existing authenticated reprocess API (`POST
/api/v1/knowledge/documents/{id}/versions/{version_id}/reprocess` with
`knowledge.create` and `expected_revision`), after repairing worker-only
config/cap/ledger/uncertain reservations; no direct DB mutilation or duplicate
automatic retry is allowed.
