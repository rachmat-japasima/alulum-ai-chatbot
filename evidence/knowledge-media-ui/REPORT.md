# Knowledge media UI implementation evidence (item #425, parent #408)

- Project: `alulum-ai-chatbot`
- Worktree: `/home/rachmat/orca/workspaces/alulum-ai-chatbot/knowledge-media-ui`
- Branch: `feature/alulum-ai-chatbot-knowledge-media-ui`
- Base commit: `c2d830cbef32e82950ed93dfefced47d1ef3742d`
- Forge contract merged: `75829eccab4f8c81f383cc4966d3b383e826d012` (merge commit `53172e0`)
- Implementation commit: `565dff0fa0c542f1609b355347dfa04a2b3ca3cb`
- Lens round-1 fixes commit: `4453162849729a90fe193a03d55bea95d2f122a3`
- Scope: local only. No push, PR, merge to master, deploy, provider call, or secret.

## Files changed (owned by Slice)

- `apps/web/features/knowledge/format.ts`
- `apps/web/features/knowledge/media-types.ts` (new; UI-local helpers over Forge exports)
- `apps/web/features/knowledge/media-ui.tsx` (new; format chips, file summary, image probe, processing state, source preview card, provenance, failure recovery, media metadata summary)
- `apps/web/features/knowledge/upload-flow.tsx`
- `apps/web/features/knowledge/version-workspace.tsx`
- `apps/web/features/knowledge/document-detail.tsx`
- `apps/web/features/knowledge/format.test.ts` (new)
- `apps/web/e2e/knowledge-media.spec.ts` (new)
- `evidence/knowledge-media-ui/REPORT.md` + `evidence/knowledge-media-ui/screenshots/*.png`

## Files deliberately NOT touched (Forge/backend/infra ownership)

- `apps/web/lib/api/knowledge.ts` — merged Forge contract `75829ec`; not edited by Slice.
- `apps/web/lib/api/endpoints.ts` — merged Forge `preview` endpoint; not edited by Slice.
- `apps/web/lib/api/knowledge.test.ts` — Forge test; not edited by Slice.
- `apps/web/lib/bff/policy.ts`, `forward.ts`, `policy.test.ts`, `forward.test.ts` — merged Forge changes; not edited by Slice.
- Go, migrations, infrastructure, auth, server tests — untouched.
- `apps/web/features/knowledge/queue-view.tsx`, `document-list.tsx`, `version-history.tsx`, `ui.tsx` — no change needed; existing UI consumes Forge parser and shared atoms.

## Forge exports consumed

- `KnownFailureCode`, `KnowledgeFailureCode` (`KnownFailureCode | "UNKNOWN"`)
- `KnowledgeJobKind` (`"extract" | "ocr"`), `KnowledgeIngestionJobSummary`
- `KnowledgeFormat`, `KnowledgeIntakePolicy`, `FALLBACK_KNOWLEDGE_INTAKE_POLICY`
- `KnowledgeExtractor`, `KnowledgeExtractionMedia`, `KnowledgeExtractionOCR`, `KnowledgeExtractionMetadata` with optional `media`/`ocr`
- `parseIntakePolicy`, `parseVersionSummary`, `parseJob` behavior via merged `lib/api/knowledge.ts`
- `endpoints.knowledge.preview(id, versionId)`

## Forge exports still missing (UI-local workaround, no lib edits)

1. `previewImage` / `previewSource` helper using `apiDownload` with `Accept: image/png, image/jpeg, image/webp`. Local `fetchPreview()` in `media-types.ts` wraps Forge's `endpoints.knowledge.preview` with the existing `apiDownload`.
2. `KnowledgeIntakePolicy` media fields (`ocr_enabled`, `max_image_pixels`, `max_image_side_px`, `max_pdf_pages`, `max_ocr_pages_per_version`, `ocr_page_timeout_ms`, `ocr_job_timeout_ms`, `max_ocr_response_bytes`) are still optional in TS. Local `ResolvedKnowledgeIntakePolicy` + `normalizeIntakePolicy()` narrow them using `FALLBACK_KNOWLEDGE_INTAKE_POLICY` until Forge makes them required.

UI-local helpers that need not move to `lib/api`: `extractionMedia`, `extractionOcr`, `versionIsImage`, `versionIsPdf`, `versionIsMedia`, `versionUsesOcr`, `versionExtractorLabel`.

## Approved design defaults relied on (DESIGN-SPEC §10)

1. PDF preview depth: metadata only (filename, size, page count breakdown, extractor, hash); no page thumbnails; note `Pratinjau halaman PDF tidak tersedia di v1.`
2. Page-level reprocess: whole version; reprocess dialog description for media/OCR: `Koreksi manual dibuang dan versi kembali Diproses. OCR dijalankan ulang.`
3. Provider name in staff UI chip: `OCR · DeepSeek Vision`; PDF text chip `Teks PDF`.
4. Image zoom: no lightbox; source thumbnail click downloads the authenticated source.
5. Limits: 40 MP, 50 pages, 25 MB, 30 s defaults used from `FALLBACK_KNOWLEDGE_INTAKE_POLICY` and rendered dynamically from policy when available.
6. Desktop clear button: `h-11 min-w-11` on touch, `md:h-9 md:min-w-9` (36 px) on desktop. Existing text workflow button label `Ganti` preserved for regression compatibility instead of introducing a new `Hapus` string.

## Copy and behavior implemented

- All 24 `failureCopy` codes (existing 6 byte-for-byte unchanged + 18 new R2 codes), `null`/`UNKNOWN` generic fallback.
- `knowledgeErrorCopy`: `IMAGE_PIXEL_LIMIT` (with/without numeric details), `PREVIEW_NOT_SUPPORTED`, `IMAGE_DECODE_ERROR`, updated `UNSUPPORTED_FILE_TYPE`.
- Dynamic format validation/accept/description/strip from `policy.supported_formats`; text-only policy rejects PDF with dynamic list; full policy yields `.txt,.md,.csv,.docx,.png,.jpg,.jpeg,.webp,.pdf` and `TXT, MD, CSV, DOCX, PNG, JPG, WEBP, PDF · maks 25 MB`.
- Image local object-URL preview, metadata line, dimension checks (`max_image_pixels`, `max_image_side_px`), decode error copy, URL revoke on replace/reset/unmount; PDF local card metadata with no parsing/inline rendering.
- Upload states: uploading, ambiguous checking/retry preserved, processing (`Memeriksa berkas…`, `Mengekstrak teks dengan OCR…`, `Membaca teks PDF…`), failed (`FailureRecovery` with `Ganti berkas`), success copy `Berkas diterima. Versi {n} sedang diproses. Anda meninjau teksnya sebelum publikasi.` + `Tinjau versi` when `pending_review`.
- Review workspace: Sumber card (image authenticated preview / PDF metadata), Berkas sumber tab image preview, ExtractionProvenance chips, OCR warning, page warnings, `[Halaman N]` helper, provenance + media/OCR metadata summary, failure recovery without partial textarea, decision hint, reprocess confirmation dialog with OCR description, 415 `PREVIEW_NOT_SUPPORTED` copy, approve/publish/edit preserved.
- Responsive checks at 390/768/1280 in Playwright; light and dark screenshots; 44 px touch targets; 36 px desktop clear; existing focus-visible rings; reduced-motion classes on new animation; existing loading/empty/error panels and toasts reused.

## Lens round-1 fixes (commit `4453162`)

- F1: `FileSummary` now shows the pulsing "Memeriksa gambar" loader only while `validating`; when no local preview exists (probe unavailable/timeout) it renders a static neutral `FileText` placeholder with no animation/status role, and the "Pratinjau lokal — belum diunggah." caption appears only when `previewUrl` exists. Added Playwright regression (`image without local preview shows a static placeholder, not a permanent loader`).
- F2: removed the duplicate image `SourcePreviewCard` from the "Berkas sumber" tab; the "Sumber" card is the single image-preview location, and the tab stays useful with filename/type/uploader/date metadata plus download. Added Playwright assertion that selecting the tab does not issue another `/preview` request.
- F3: keyed the workspace `SourcePreviewCard` by `${documentId}:${versionId}` so document/version changes remount with clean loading state and old blob URLs are revoked.
- F4: added `knownFailureCopy()` (24-code vocabulary only) and the upload failed state now uses `knownFailureCopy(failedCode)?.title ?? "Unggah gagal"`, so non-failure API codes such as `UNSUPPORTED_FILE_TYPE` show the neutral "Unggah gagal" title above the correct `knowledgeErrorCopy` message. Added unit assertion for non-failure codes and Playwright regression.
- Re-ran: `format.test.ts` 7/7, `npm test` 231/231, media Playwright 10/10, typecheck, lint, build PASS. Screenshots refreshed.

## Screenshots (evidence)

- `screenshots/knowledge-media-upload-390-light.png`
- `screenshots/knowledge-media-upload-768-light.png`
- `screenshots/knowledge-media-upload-1280-light.png`
- `screenshots/knowledge-media-review-390-light.png`
- `screenshots/knowledge-media-review-768-light.png`
- `screenshots/knowledge-media-review-1280-light.png`
- `screenshots/knowledge-media-upload-1280-dark.png`
- `screenshots/knowledge-media-review-1280-dark.png`

## Checks run (exact commands and results)

Run from `apps/web` unless noted.

1. `npm run typecheck` — PASS (no errors).
2. `npm run lint` — PASS (`eslint`, 0 errors, 0 warnings).
3. `npm run build` — PASS (Next.js 16.5.0 production build, all knowledge routes emitted).
4. `npm test` — PASS, 231/231 existing `lib/**/*.test.ts` tests (includes touch-target a11y regression, dialogs/theme/QR etc.). Repo has no axe/a11y framework; `lib/ui/touch-targets.test.ts` is the existing a11y-related check, and Playwright dialog focus/render regression ran in existing knowledge spec.
5. `node --experimental-strip-types --test features/knowledge/format.test.ts` — PASS, 7/7 tests after Lens round-1 (all 24 failure codes, error copy, known-failure title guard, dynamic policy/accept/strip, validation, dimension limits/warnings, extraction metadata helpers).
6. Focused Playwright media UI/e2e:
   - Host browser libs (`libnspr4` etc.) are absent and cannot be installed without root, so tests ran inside the repo's existing Playwright container image with a dev server in the same container:
   - `docker run --rm --add-host=host.docker.internal:host-gateway --env-file /tmp/alulum-web.env -e AUTH_DATABASE_URL='postgres://alulum:alulum-local@host.docker.internal:55432/alulum?sslmode=disable' -e GO_API_INTERNAL_URL='http://host.docker.internal:18080' -e PLAYWRIGHT_BASE_URL='http://localhost:13000' -e E2E_STAFF_PASSWORD='<local test-only password>' -v "$PWD":/work -w /work mcr.microsoft.com/playwright:v1.65.2-noble bash -c 'npm run dev -- -p 13000 -H 127.0.0.1 & ...; npx playwright test e2e/knowledge-media.spec.ts --reporter=line --timeout=60000; ...'`
   - Result after Lens round-1: **10/10 passed** (image preview/processing/success, disabled-OCR policy copy, local dimension rejection, PDF workspace provenance/warnings/reprocess dialog, 415 preview copy + no duplicate preview fetch on tab, 422 upload failure copy, no-preview static placeholder, non-failure upload title, failed OCR version code/retry, responsive screenshots + no horizontal scroll at 390/768/1280).
   - No provider calls; all knowledge API responses mocked in Playwright. Auth used the local test stack DB and test-only seeded staff accounts.
7. Existing text workflow regression:
   - Same container command with `npx playwright test e2e/knowledge.spec.ts --reporter=line --timeout=60000` — **12/12 passed** (list/viewports, upload timeout+lookup+retry, queues/errors/empty/forbidden, history, edit/approve/publish, failed reprocess/archive/download, conflict refetch, idempotency key changes, stale lookup isolation, unit scopes, editable states, dialog focus).
8. Existing Forge contract unit/BFF tests included in `npm test` — 231/231 PASS.

## Not verified / limitations

- No automated axe-core/contrast scanning exists in the repo; contrast relies on approved tokens in `app/globals.css`, and manual screenshot review.
- Full end-to-end upload/OCR against real Go API/worker/OCR provider is out of scope and was not run (provider calls prohibited). UI was verified against mocked contract responses plus existing local auth stack.
- `ocr_page_timeout_ms` warning/processing labels in the UI use the approved 30 s default rather than fetching the policy on the review workspace; dynamic policy value is used on the upload flow.
- Page warning mapping recognizes `OCR_EMPTY_PAGE`/timeout codes when the warning message carries a page number; server-provided localized messages are otherwise rendered verbatim.
