# Matriks Penyelesaian Fitur MVP

Dokumen ini adalah satu-satunya matriks resmi penyelesaian MVP. Roadmap, risk register, acceptance plan, dan progress report merujuk ke sini; tidak ada matriks resmi kedua.

- Baseline: `6be5f167cda8d2ac9b51fbb7960b2b5b68d4e21e` (merge PR #9)
- Tanggal baseline: 2026-12-07
- Rekonsiliasi K10: 2026-12-14 (evidence knowledge intake/publish, local stack, A38 lokal deterministik, dan K8 browser/axe lokal dengan API knowledge di-mock)
- Rekonsiliasi DLV-02: 2026-12-15 (UI conversation nyata PR #12; CI `p84-b1` PR #16; PR #17 merged di `9e259ba` dengan commit E2E `1ab2bfb` dan rekonsiliasi docs `8cff5bc`)
- Rekonsiliasi WS8 Gate 6: 2026-12-26 (PR #27 merged di `b72676f`; master `c9f85a67` = PR #31 merge; CI run `51771780689` pada `b72676f` dan `51853926210` pada `c9f85a67`; owner event `e5439` D1–D11, `e5463` ADR-008 R1 & R-01 Opsi A, `e5194` Gate 3 assignees item #379; Gate 6 NOT APPROVED)
- Sumber angka historis: arsip lokal Orca (non-repo, provenance) `baseline-evidence.md` dan `alulum-milestone0-acceptance-trace.md`; rekonsiliasi 2026-12-26 merujuk repo, CI, dan audit WS8 `/tmp/ws8-gate6-docs-governance-audit-20261226.md` SHA-256 `537e748366b9f6c81e08c598f0e3278f6b0460bcdbda8f48549f5a325083e22e` (artefak audit lokal non-repo).
- Catatan provenance: berkas historis adalah evidence lokal Orca, bukan berkas repositori. Acceptance trace adalah laporan historis pra-merge; status merge saat ini mengikuti PR #9/#12/#17/#27/#31 dan bukti CI/repo terkait. Skor numerik tidak dihitung ulang pada 2026-12-26 tanpa approval owner.
- Status Gate 6: **NOT APPROVED** — lihat [GATE-6-APPROVAL-RECORD.md](GATE-6-APPROVAL-RECORD.md).

## Definisi status

Label berikut dipakai di seluruh dokumen delivery. Tidak ada definisi kedua di dokumen lain.

| Label | Arti |
|---|---|
| `IMPLEMENTED` | Kode dan kontrak ada di baseline dan dapat ditelusuri ke path nyata. Belum tentu dijalankan di environment lokal. |
| `LOCALLY VERIFIED` | Dibuktikan berjalan di environment lokal pada head yang disebut. |
| `CI VERIFIED` | Dibuktikan oleh hosted CI atau gate otomatis lain pada head yang disebut. |
| `ACCEPTED` | Memenuhi exit criteria produk dan buktinya diterima owner. Di luar klaim dokumen ini kecuali disebut eksplisit. |
| `PARTIAL` | Sebagian jalur nyata ada, tetapi ada bagian yang belum diimplementasikan, masih mock, atau belum dapat dipakai end-to-end. |
| `MOCKED` | Perilaku yang terlihat berasal dari fixture atau data demo, bukan dari backend nyata. |
| `DETERMINISTIC` | Dijalankan dengan runtime/model deterministik, bukan provider LLM nyata. |
| `BLOCKED` | Tidak dapat dimulai atau diselesaikan karena keputusan, dependency, atau prasyarat yang belum ada. |
| `UNVERIFIED` | Ada implementasi atau klaim, tetapi belum ada bukti eksekusi yang dapat direproduksi. |

## Matriks resmi 100 poin

Bobot historis mengikuti `baseline-evidence.md:37`; skor dan kontribusi adalah penilaian historis baseline 2026-12-07, bukan estimasi effort dan tidak dihitung ulang pada rekonsiliasi 2026-12-26.

| Area | Bobot | Skor | Kontribusi | Status agregat | Bukti |
|---|---:|---:|---:|---|---|
| Authentication + RBAC enforcement | 15 | 85% | 12.75 | `CI VERIFIED` (hosted) + lokal deterministik (A38/B1/BFF); arsitektur ADR-008 R1 diterima owner event `e5463`; production deployment live `UNVERIFIED` | hosted run [47813320047](https://github.com/rachmat-japasima/alulum-ai-chatbot/actions/runs/47813320047), [PR #9](https://github.com/rachmat-japasima/alulum-ai-chatbot/pull/9), [apps/web/README.md](../../apps/web/README.md), [ADR-006](../adr/ADR-006-flexible-rbac-scope.md), [auth E2E](../../apps/web/e2e/auth.spec.ts), [D-09](MVP-DECISION-LOG.md), CI run `51771780689` |
| Knowledge lifecycle | 20 | 85% | 17.00 | `LOCALLY VERIFIED` (deterministic FTS; K8 browser+axe lulus dengan API knowledge di-mock; A38 membuktikan backend nyata lokal) | [docs/06](../06-knowledge-rag.md), [migration 000012](../../services/api/migrations/000012_knowledge_intake.up.sql), [migration 000013](../../services/api/migrations/000013_knowledge_version_notes.up.sql), [worker binary](../../services/api/cmd/knowledge-worker/main.go), [OpenAPI](../../packages/contracts/openapi/openapi.yaml), [intake integration tests](../../services/api/internal/knowledge/intake_postgres_test.go), [worker tests](../../services/api/internal/knowledge/worker_postgres_test.go), [handler tests](../../services/api/internal/httpapi/knowledge_handlers_test.go), [UI](../../apps/web/features/knowledge/document-list.tsx), [browser spec](../../apps/web/e2e/knowledge.spec.ts), [ADK client](../../services/agent-runtime/tools/knowledge.py), [A38 acceptance script](../../scripts/local/acceptance.sh) |
| AI/RAG | 15 | 45% | 6.75 | `PARTIAL` + `DETERMINISTIC`; Gate 3A embedding gelap sudah merged (`KNOWLEDGE_EMBEDDING_ENABLED=false`, default FTS-only); aktivasi produksi/cutover dan provider live `UNVERIFIED` | [docs/05](../05-agent-runtime.md), [docs/06](../06-knowledge-rag.md), [ADR-009](../adr/ADR-009-llm-and-embedding-providers.md), [provider spike](../../services/agent-runtime/scripts/provider_spike.py), [deterministic ADK](../../services/api/test/e2e/deterministic_adk.py), [knowledge postgres](../../services/api/internal/knowledge/postgres.go), [embedding worker](../../services/api/cmd/knowledge-embedding-worker/main.go), [migration 000015](../../services/api/migrations/000015_knowledge_embeddings.up.sql), [embedding acceptance](../../scripts/local/acceptance-embedding.sh), CI run `51771780689` |
| Conversation + human takeover | 15 | 50% | 7.50 | `LOCALLY VERIFIED` deterministik + `PARTIAL` live (conversation UI nyata; human takeover/return-to-AI merged via migration 000016, Go admin routes, dan admin UI; deterministic acceptance CI run `51771780689`; live WAHA/LLM end-to-end `UNVERIFIED`) | [migration 000016](../../services/api/migrations/000016_human_takeover_admin_read.up.sql), [admin routes](../../services/api/internal/httpapi/router.go), [create form](../../apps/web/features/conversations/create-conversation-form.tsx), [list page](<../../apps/web/app/(dashboard)/conversations/page.tsx>), [detail page](<../../apps/web/app/(dashboard)/conversations/[id]/page.tsx>), [admin UI](../../apps/web/features/admin/admin-inbox.tsx), [admin acceptance](../../scripts/local/acceptance-admin.sh), [conversation E2E](../../apps/web/e2e/conversations.spec.ts), [BFF policy](../../apps/web/lib/bff/policy.ts) |
| WhatsApp channel | 15 | 3% | 0.45 | `LOCALLY VERIFIED` deterministik (adapter WAHA, webhook `POST /webhooks/whatsapp`, worker, inbound/outbound outbox, dedup/retry/delivery status; deterministic harness CI run `51771780689`); live WAHA session/nomor/ACK/reconnect `UNVERIFIED` | [docs/07](../07-whatsapp-integration.md), [ADR-007](../adr/ADR-007-whatsapp-adapter.md), [adapter Go](../../services/api/internal/whatsapp/adapter.go), [whatsapp worker](../../services/api/cmd/whatsapp-worker/main.go), [migration 000014](../../services/api/migrations/000014_whatsapp_waha.up.sql), [webhook route](../../services/api/internal/httpapi/router.go), [WAHA acceptance](../../scripts/local/acceptance-waha.sh) |
| Admin + local operations | 15 | 50% | 7.50 | `LOCALLY VERIFIED` deterministik (local stack satu perintah, seed, knowledge worker, harness WAHA/embedding, admin read surfaces users/roles/assignments + audit + monitoring snapshot + takeover UI; CI run `51771780689`); production monitoring/alerting/backup `UNVERIFIED` | [docs/15](../15-dashboard.md), [docs/16](../16-monitoring.md), [Compose README](../../deployments/compose/README.md), [local guide](LOCAL-DEVELOPMENT-GUIDE.md), [acceptance script](../../scripts/local/acceptance.sh), [admin acceptance](../../scripts/local/acceptance-admin.sh), [admin UI](../../apps/web/features/admin/admin-inbox.tsx), [router](../../services/api/internal/httpapi/router.go) |
| Acceptance + quality | 5 | 45% | 2.25 | `CI VERIFIED` untuk auth; deterministic local/CI `LOCALLY VERIFIED` (A38, K8 browser mock, deterministic WAHA, takeover/admin/monitoring, Gate 3A embedding); live WAHA/LLM/email, production backup/monitoring, rehearsal 000016 produksi, dan WebKit `UNVERIFIED` | [docs/13](../13-testing-acceptance.md), [auth E2E](../../apps/web/e2e/auth.spec.ts), [knowledge browser spec](../../apps/web/e2e/knowledge.spec.ts), [conversation E2E](../../apps/web/e2e/conversations.spec.ts), [A38 script](../../scripts/local/acceptance.sh), [admin acceptance](../../scripts/local/acceptance-admin.sh), hosted run 47813320047, CI run `51771780689`, push CI `51853926210` |
| **Total** | **100** | | **54.20** (historis baseline 2026-12-07, tidak dihitung ulang) | | |

Skor numerik dan kontribusi di atas adalah penilaian historis baseline 2026-12-07. Rekonsiliasi 2026-12-26 tidak menghitung skor numerik baru tanpa approval owner; kolom Status agregat/Bukti diperbarui untuk mencerminkan merged code/evidence deterministik dan gap live.

### Aritmetika (historis baseline 2026-12-07)

- 15 × 85% = 12.75; 20 × 85% = 17.00; 15 × 45% = 6.75; 15 × 50% = 7.50; 15 × 3% = 0.45; 15 × 50% = 7.50; 5 × 45% = 2.25
- Jumlah: 12.75 + 17.00 + 6.75 + 7.50 + 0.45 + 7.50 + 2.25 = **54.20 dari 100** (historis; tidak dihitung ulang pada 2026-12-26).

### Dasar status ringkas (rekonsiliasi 2026-12-26)

- **Authentication + RBAC:** hosted CI + lokal deterministik (A38/B1/BFF); ADR-008 R1 diterima owner event `e5463`; production deployment live (TLS/email/secret) `UNVERIFIED`.
- **Knowledge lifecycle:** migration 000012/000013, storage lokal, validation TXT/MD/CSV/DOCX, worker extraction PostgreSQL dengan lease/fencing/retry, intake idempotensi/lookup-before-retry, review/publish atomik, published-only FTS, archive/source retention, UI, ADK client, 15 operation OpenAPI; A38 deterministik lulus; K8 browser mock (7/7 Chromium, axe 0 violation) lulus lokal dan bukan backend nyata. Gap: run browser ke backend nyata, provider nyata/R2, dan acceptance A–E penuh.
- **AI/RAG:** runtime ADK, streaming, tool search, timeout/cancel, recovery, retrieval FTS published-only nyata (A38). Implementasi gelap Gate 3A merged (migration `000015`, embedding worker/CLI, deterministic acceptance CI run `51771780689`); default `KNOWLEDGE_EMBEDDING_ENABLED=false`/FTS-only. Provider live end-to-end, hybrid produksi, kualitas/biaya Indonesia, aktivasi/cutover belum (owner checkpoint terpisah).
- **Conversation + human takeover:** API conversation/SSE/idempotency/history/recovery/BFF dan UI create/list/detail/dashboard merged (PR #12/#17). Human takeover, reassign, staff reply, return-to-AI, assignment merged (migration 000016, Go admin routes, admin UI) dan deterministic acceptance lulus CI run `51771780689`. Live WAHA/LLM end-to-end `UNVERIFIED`.
- **WhatsApp:** adapter WAHA, webhook HMAC `POST /webhooks/whatsapp`, `cmd/whatsapp-worker`, inbound persist sebelum AI, dedup, outbound outbox, retry, delivery status (migration 000014/000016) merged dan deterministic WAHA acceptance lulus CI run `51771780689`. Live session/nomor/ACK/reconnect/keep-alive/idle `UNVERIFIED`.
- **Admin + local operations:** staff invitation/status, MFA recovery, UI knowledge, stack lokal deterministik (Compose/seed/worker/harness/acceptance), admin users/roles/assignments, audit read, conversation operations, monitoring snapshot merged dan deterministic verified (CI run `51771780689`); production monitoring/alerting/backup/restore dan sebagian provider status gap.
- **Acceptance + quality:** hosted auth/BFF/SSE CI, A38, K8 mock browser, browser conversation deterministik PR #17, deterministic WAHA/takeover/admin/monitoring/embedding lulus lokal/CI (`51771780689`; push CI `51853926210`). Acceptance A–E lokal penuh, live WAHA/LLM/email, production backup/monitoring, rehearsal 000016 produksi, bukti browser/a11y admin di repo/CI, dan WebKit belum.

## Pernyataan diagnostik (bukan matriks kedua)

Angka diagnostik numerik baseline 2026-12-07 sudah tidak dipakai karena evidence K1–K10/A38 mengubah cakupan knowledge dan local stack. Skor numerik **54.20/100** di atas adalah skor historis baseline 2026-12-07 dan tidak dihitung ulang pada rekonsiliasi 2026-12-26; tidak ada skor numerik baru yang diadopsi tanpa approval owner dan tidak ada angka diagnostik kedua yang dihitung dua kali.

## Batas mock dan deterministik

1. Conversation create/list/detail dan daftar/count conversation di dashboard memakai backend Go nyata lewat BFF; tidak ada fixture conversation di tree ini (`apps/web/lib/mock/data.ts` tidak ada). Placeholder yang tersisa hanya bagian non-conversation di dashboard: status layanan, pekerjaan knowledge, dan penggunaan AI.
2. Seluruh SSE chat, recovery, dan knowledge-search E2E memakai `services/api/test/e2e/deterministic_adk.py`, bukan DeepSeek.
3. A38 lokal (`scripts/local/acceptance.sh`, `KNOWLEDGE_A38=1`) menjalankan upload → worker extraction → self-review → publish → supersede → source download → published-only retrieval tanpa SQL manual memakai deterministic ADK dan FTS-only. Test integrasi knowledge tetap memakai baris published/draft/expired/cross-unit ter-seed dan test Go untuk exclusion/retrieval.
4. Browser E2E auth/session/BFF/SSE tetap tiga test hosted. K8 browser E2E (`apps/web/e2e/knowledge.spec.ts`, commit `e825e3fd28839a01a96d2c8191eb053af7e4a734`, terintegrasi byte-identik di primary `1f2d788`) lulus lokal: Playwright 7/7 di Chromium, axe 20 run di 10 layar (`1280x800` dan `390x844`) dengan 0 violation, 144/144 unit test, lint, dan typecheck. Ringkasan evidence ada di audit WS8 2026-12-26; arsip lokal Orca (non-repo) adalah provenance, bukan tautan repositori tunggal. K8 memakai mock respons knowledge API di browser; autentikasi/BFF/login lokal nyata. Backend, worker, storage, FTS, dan ADK deterministik nyata dibuktikan terpisah oleh A38; K8 tidak menggantikan A38.
5. Email lokal adalah capture file; transport email produksi belum diverifikasi.
6. Tidak ada kredensial provider nyata, R2, OCR, atau provider embedding nyata yang dijalankan; embedding/vector hanya deterministik lokal/CI dengan `KNOWLEDGE_EMBEDDING_ENABLED=false` (retrieval default FTS-only) dan profile seed `candidate`. Storage knowledge v1 memakai filesystem lokal, bukan R2.
7. Batas deterministic vs live (rekonsiliasi 2026-12-26): deterministic local/CI evidence mencakup ADK deterministik, A38, K8 mock browser, deterministic WAHA, takeover/admin/monitoring, dan Gate 3A embedding acceptance (CI run `51771780689` pada `b72676f`; push CI `51853926210` pada `c9f85a67`). Belum terverifikasi live: sesi/nomor/ACK/reconnect/keep-alive/idle WAHA nyata, LLM provider live end-to-end (di luar spike lokal terbatas DLV-05), email delivery produksi, production monitoring/alerting, production backup/restore, rehearsal migration 000016 pada data produksi, bukti browser/a11y admin di repo/CI, dan browser WebKit (gagal inisialisasi display/EGL di lokal). Gate 6 tetap NOT APPROVED; live smoke/waiver D7 hanya owner.

## Empat pernyataan ketidakpastian

- **A–E wording:** teks persis Scenario A–E tidak ada di handoff. Pemetaan di [acceptance plan](MVP-ACCEPTANCE-TEST-PLAN.md) mengikuti arsip historis non-repo `alulum-milestone0-acceptance-trace.md:18`; jika owner memakai wording berbeda, label baris dapat diubah tanpa mengubah verdict.
- **Takeover scope:** keputusan owner D-03 menetapkan human takeover dan return-to-AI dalam scope MVP; unified multi-channel inbox tetap di luar scope. Teks `docs/00`, `docs/01`, `docs/14`, dan `docs/15` telah diperbarui 2026-12-26; Gate 3 assignees addendum disetujui owner pada item #379 event `e5194`.
- **Credentials/number:** kredensial provider LLM/embedding, R2, instance WAHA, nomor WhatsApp resmi, dan transport email produksi belum tersedia/diverifikasi; live smoke atau waiver diputuskan owner (D7). Core stack deterministik tidak diblokir olehnya.
- **Legacy inventory:** `PR9-R7-1`/R-01 tetap INCOMPLETE dan belum selesai. Inventaris metadata-only Rig 2026-12-26 berstatus PARTIAL tanpa pembacaan data; owner event `e5463` menyetujui Opsi A forensic clone read-only; R-01 tetap terbuka sampai evidence Opsi A atau exception tertulis D9 tersedia.

## Batas klaim

Matriks ini tidak mengklaim approval owner di luar yang tercatat, `ACCEPTED`, Gate 4 produk, production readiness, R2, OCR, atau live WAHA/provider/email readiness. Gate 6 tetap **NOT APPROVED**. Bukti deterministik lokal/CI (A38, K8 mock browser, deterministic WAHA, takeover/admin/monitoring, embedding gelap, CI run `51771780689`/`51853926210`) dipisahkan dari live WAHA/LLM/email, production monitoring/backup, rehearsal 000016 produksi, bukti browser admin/CI, dan WebKit yang belum terverifikasi. Gate 3A sudah diimplementasikan gelap dengan `KNOWLEDGE_EMBEDDING_ENABLED=false`/FTS-only; aktivasi produksi/cutover adalah owner checkpoint terpisah (ADR-009). Approval yang tercatat saat ini: merge PR #9/baseline arsitektur dan arah lokal-first, owner D1–D11 event `e5439` (non-deploy), ADR-008 R1 dan R-01 Opsi A event `e5463`, serta Gate 3 assignees event `e5194`.
