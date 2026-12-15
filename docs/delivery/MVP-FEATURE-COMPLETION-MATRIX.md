# Matriks Penyelesaian Fitur MVP

Dokumen ini adalah satu-satunya matriks resmi penyelesaian MVP. Roadmap, risk register, acceptance plan, dan progress report merujuk ke sini; tidak ada matriks resmi kedua.

- Baseline: `6be5f167cda8d2ac9b51fbb7960b2b5b68d4e21e` (merge PR #9)
- Tanggal baseline: 2026-12-07
- Rekonsiliasi K10: 2026-12-14 (evidence knowledge intake/publish, local stack, A38 lokal deterministik, dan K8 browser/axe lokal dengan API knowledge di-mock)
- Rekonsiliasi DLV-02: 2026-12-15 (UI conversation nyata PR #12; CI `p84-b1` PR #16; PR #17 merged di `9e259ba` dengan commit E2E `1ab2bfb` dan rekonsiliasi docs `8cff5bc`)
- Sumber angka: `/home/rachmat/.orca/bots/atlas/.work/baseline-evidence.md` dan `/home/rachmat/.orca/bots/bug-investigation/reports/alulum-milestone0-acceptance-trace.md`
- Catatan provenance: kedua berkas itu adalah evidence lokal Orca, bukan berkas repositori. Acceptance trace adalah laporan historis pra-merge; status merge saat ini mengikuti PR #9 dan `baseline-evidence.md`.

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
| `NOT STARTED` | Delivery flow belum ada; skema, interface, atau scaffolding boleh ada, tetapi tidak ada implementasi end-to-end yang dapat dipakai. |
| `UNVERIFIED` | Ada implementasi atau klaim, tetapi belum ada bukti eksekusi yang dapat direproduksi. |

## Matriks resmi 100 poin

Bobot resmi mengikuti `baseline-evidence.md:37`. Skor adalah penilaian berbasis bukti, bukan estimasi effort.

| Area | Bobot | Skor | Kontribusi | Status agregat | Bukti |
|---|---:|---:|---:|---|---|
| Authentication + RBAC enforcement | 15 | 85% | 12.75 | `CI VERIFIED` (lokal `UNVERIFIED`) | hosted run [47813320047](https://github.com/rachmat-japasima/alulum-ai-chatbot/actions/runs/47813320047), [PR #9](https://github.com/rachmat-japasima/alulum-ai-chatbot/pull/9), [apps/web/README.md](../../apps/web/README.md), [ADR-006](../adr/ADR-006-flexible-rbac-scope.md) |
| Knowledge lifecycle | 20 | 85% | 17.00 | `LOCALLY VERIFIED` (deterministic FTS; K8 browser+axe lulus dengan API knowledge di-mock; A38 membuktikan backend nyata lokal) | [docs/06](../06-knowledge-rag.md), [migration 000012](../../services/api/migrations/000012_knowledge_intake.up.sql), [migration 000013](../../services/api/migrations/000013_knowledge_version_notes.up.sql), [worker binary](../../services/api/cmd/knowledge-worker/main.go), [OpenAPI](../../packages/contracts/openapi/openapi.yaml), [intake integration tests](../../services/api/internal/knowledge/intake_postgres_test.go), [worker tests](../../services/api/internal/knowledge/worker_postgres_test.go), [handler tests](../../services/api/internal/httpapi/knowledge_handlers_test.go), [UI](../../apps/web/features/knowledge/document-list.tsx), [browser spec](../../apps/web/e2e/knowledge.spec.ts), [ADK client](../../services/agent-runtime/tools/knowledge.py), [A38 acceptance script](../../scripts/local/acceptance.sh) |
| AI/RAG | 15 | 45% | 6.75 | `PARTIAL` + `DETERMINISTIC` | [docs/05](../05-agent-runtime.md), [provider spike](../../services/agent-runtime/scripts/provider_spike.py), [deterministic ADK](../../services/api/test/e2e/deterministic_adk.py), [knowledge postgres](../../services/api/internal/knowledge/postgres.go), [ADK client](../../services/agent-runtime/tools/knowledge.py) |
| Conversation + human takeover | 15 | 50% | 7.50 | `PARTIAL` (conversation UI nyata; takeover `NOT STARTED`; E2E Chat UI `1ab2bfb` merged via PR #17 di `9e259ba`) | [create form](../../apps/web/features/conversations/create-conversation-form.tsx), [list page](<../../apps/web/app/(dashboard)/conversations/page.tsx>), [detail page](<../../apps/web/app/(dashboard)/conversations/[id]/page.tsx>), [conversation E2E](../../apps/web/e2e/conversations.spec.ts), [apps/web/README.md](../../apps/web/README.md), [BFF policy](../../apps/web/lib/bff/policy.ts) |
| WhatsApp channel | 15 | 3% | 0.45 | `NOT STARTED` | [docs/07](../07-whatsapp-integration.md), [ADR-007](../adr/ADR-007-whatsapp-adapter.md), [adapter Go](../../services/api/internal/whatsapp/adapter.go) |
| Admin + local operations | 15 | 50% | 7.50 | `PARTIAL` (local stack `LOCALLY VERIFIED`; admin read surfaces parsial) | [docs/15](../15-dashboard.md), [docs/16](../16-monitoring.md), [Compose README](../../deployments/compose/README.md), [local guide](LOCAL-DEVELOPMENT-GUIDE.md), [acceptance script](../../scripts/local/acceptance.sh), [apps/web/README.md](../../apps/web/README.md), [services/api/README.md](../../services/api/README.md) |
| Acceptance + quality | 5 | 45% | 2.25 | `CI VERIFIED` untuk auth; A38 lokal deterministik `LOCALLY VERIFIED`; browser K8 lokal `LOCALLY VERIFIED` (API knowledge di-mock); browser conversation ke backend nyata `LOCALLY VERIFIED` pada commit `1ab2bfb` yang sudah merge via PR #17 di `9e259ba`; provider nyata `UNVERIFIED` | [docs/13](../13-testing-acceptance.md), [auth E2E](../../apps/web/e2e/auth.spec.ts), [knowledge browser spec](../../apps/web/e2e/knowledge.spec.ts), [conversation E2E](../../apps/web/e2e/conversations.spec.ts), [A38 script](../../scripts/local/acceptance.sh), hosted run 47813320047 |
| **Total** | **100** | | **54.20** | | |

### Aritmetika

- 15 × 85% = 12.75
- 20 × 85% = 17.00
- 15 × 45% = 6.75
- 15 × 50% = 7.50
- 15 × 3% = 0.45
- 15 × 50% = 7.50
- 5 × 45% = 2.25
- Jumlah: 12.75 + 17.00 + 6.75 + 7.50 + 0.45 + 7.50 + 2.25 = **54.20 dari 100**, yaitu sekitar **54%**, dihitung dari bobot tetap di atas.

### Dasar skor singkat

- **Authentication + RBAC 85%:** login, MFA, invitation, recovery, session, JWT verification, dan enforcement scope terbukti di hosted CI; acceptance browser lokal belum dijalankan.
- **Knowledge lifecycle 85%:** migration 000012/000013, storage lokal, validation TXT/MD/CSV/DOCX, worker PostgreSQL dengan lease/fencing/retry, intake idempotensi dan lookup-before-retry, extraction/correction/review/publish atomik, published-only FTS, archive/source retention, UI knowledge, ADK client, dan 15 operation OpenAPI ada. A38 lulus lokal deterministik pada `fd52ab7` dan byte-identik pada primary `055e71c`: upload TXT v1/v2, worker extraction, self-review, publish/supersede, source download, published-only retrieval lewat ADK, tanpa SQL manual, MFA TOTP nyata. K8 Playwright/axe lulus lokal pada commit `e825e3fd28839a01a96d2c8191eb053af7e4a734` (byte-identik terintegrasi di primary `1f2d788`): 7/7 Chromium, 20 run axe pada 10 layar dengan 0 violation, 144/144 unit test, lint, dan typecheck. K8 memakai mock respons knowledge API di browser sehingga tidak membuktikan backend/worker/storage/FTS nyata lewat browser dan tidak menggantikan A38. Gap tersisa: run browser knowledge terintegrasi ke backend nyata, acceptance A–E penuh, provider nyata/R2; Gate 3A/DLV-06 tetap `BLOCKED`.
- **AI/RAG 45%:** runtime ADK, streaming, tool search, timeout/cancel, recovery, dan retrieval FTS published-only nyata (termasuk A38 lokal deterministik); provider nyata, embedding, vector, hybrid retrieval, dan evaluasi Indonesia belum ada.
- **Conversation + human takeover 50%:** API conversation, SSE, idempotency, history, recovery, dan BFF nyata. UI create/list/detail dan daftar/count conversation di dashboard sudah merge lewat PR #12 dan memakai backend Go nyata tanpa fixture mock; CI `p84-b1` pada PR #16 menjalankan `apps/web/e2e/conversations.spec.ts` untuk create/list/detail dan lulus. PR #17 merged di `9e259ba` (commit E2E `1ab2bfb`, merge parents `54df2be`/`8cff5bc`) memperluas E2E browser: create, list, dashboard recent, detail, kirim pesan lewat Chat UI, balasan ADK deterministik yang di-stream melalui Go API/BFF/SSE nyata, reload, dan history persisten. Takeover belum ada; provider nyata belum dijalankan. A38 memakai create/read conversation lewat BFF dan ADK deterministik.
- **WhatsApp 3%:** hanya interface dan tabel skema; tidak ada adapter WAHA, webhook, queue, outbox, atau delivery status.
- **Admin + local operations 50%:** staff invitation/status, MFA recovery, dan UI knowledge admin berjalan; stack lokal satu perintah (Compose, seed, worker, acceptance A38) ada dan terverifikasi lokal; user/role/scope listing, audit read, conversation operations, monitoring aggregate, dan provider status masih shell/kosong.
- **Acceptance + quality 45%:** auth/BFF/SSE hosted CI, A38 lokal deterministik, K8 Playwright/axe lokal (API knowledge di-mock: 7/7 Chromium, 0 violation axe, 144/144 unit, lint, typecheck), dan browser conversation create/list/detail/chat ke backend nyata lokal pada commit `1ab2bfb` yang sudah merge via PR #17 di `9e259ba` (`playwright-conversations-junit.xml` `tests="1" failures="0" errors="0"`) lulus; acceptance A–E lokal penuh, provider nyata, WAHA, dan takeover belum.

## Pernyataan diagnostik (bukan matriks kedua)

Angka diagnostik numerik baseline 2026-12-07 sudah tidak dipakai karena evidence K1–K10/A38 mengubah cakupan knowledge dan local stack. Skor resmi **54.20/100** di atas adalah satu-satunya angka matriks; tidak ada angka diagnostik kedua yang ditambahkan atau dihitung dua kali.

## Batas mock dan deterministik

1. Conversation create/list/detail dan daftar/count conversation di dashboard memakai backend Go nyata lewat BFF; tidak ada fixture conversation di tree ini (`apps/web/lib/mock/data.ts` tidak ada). Placeholder yang tersisa hanya bagian non-conversation di dashboard: status layanan, pekerjaan knowledge, dan penggunaan AI.
2. Seluruh SSE chat, recovery, dan knowledge-search E2E memakai `services/api/test/e2e/deterministic_adk.py`, bukan DeepSeek.
3. A38 lokal (`scripts/local/acceptance.sh`, `KNOWLEDGE_A38=1`) menjalankan upload → worker extraction → self-review → publish → supersede → source download → published-only retrieval tanpa SQL manual memakai deterministic ADK dan FTS-only. Test integrasi knowledge tetap memakai baris published/draft/expired/cross-unit ter-seed dan test Go untuk exclusion/retrieval.
4. Browser E2E auth/session/BFF/SSE tetap tiga test hosted. K8 browser E2E (`apps/web/e2e/knowledge.spec.ts`, commit `e825e3fd28839a01a96d2c8191eb053af7e4a734`, terintegrasi byte-identik di primary `1f2d788`) lulus lokal: Playwright 7/7 di Chromium, axe 20 run di 10 layar (`1280x800` dan `390x844`) dengan 0 violation, 144/144 unit test, lint, dan typecheck. Evidence: `/home/rachmat/.orca/agent-session-attachments/k8-evidence/app-shell-fix/k8-junit.xml` (`tests=7`, `failures=0`, `errors=0`), `/home/rachmat/.orca/agent-session-attachments/k8-evidence/app-shell-fix/axe-results.json`, dan enam screenshot `/home/rachmat/.orca/agent-session-attachments/k8-evidence/knowledge-list-*.png` (`360x800`, `390x844`, `768x1024`, `1024x768`, `1280x800`, `1920x1080`). K8 memakai mock respons knowledge API di browser; autentikasi/BFF/login lokal nyata. Backend, worker, storage, FTS, dan ADK deterministik nyata dibuktikan terpisah oleh A38; K8 tidak menggantikan A38.
5. Email lokal adalah capture file; transport email produksi belum diverifikasi.
6. Tidak ada kredensial provider, R2, OCR, embedding, atau vector/hybrid retrieval yang dijalankan di mana pun. Storage knowledge v1 memakai filesystem lokal, bukan R2.

## Empat pernyataan ketidakpastian

- **A–E wording:** teks persis Scenario A–E tidak ada di handoff. Pemetaan di [acceptance plan](MVP-ACCEPTANCE-TEST-PLAN.md) mengikuti `alulum-milestone0-acceptance-trace.md:18`; jika owner memakai wording berbeda, label baris dapat diubah tanpa mengubah verdict.
- **Takeover scope:** `docs/00-project-overview.md:61`, `docs/01-prd.md:143-147`, dan `docs/14-roadmap.md:95-105` mengecualikan human takeover dari MVP; direktif owner yang lebih baru menambahkannya. Direktif baru adalah otoritas, tetapi wording acceptance dan permission detail belum ditetapkan.
- **Credentials/number:** ketersediaan kredensial DeepSeek/provider, R2, WAHA, dan nomor WhatsApp resmi belum diketahui. Core stack tidak diblokir olehnya, tetapi DLV-05 dan DLV-07 bergantung padanya.
- **Legacy inventory:** inventaris persistent legacy `PR9-R7-1` berstatus INCOMPLETE. Tidak ada database, replica, backup, atau arsip persisten yang diidentifikasi atau dibuka; fresh-database CI tidak membuktikan legacy recovery rows tidak ada.

## Batas klaim

Matriks ini tidak mengklaim approval owner, `ACCEPTED`, Gate 4 produk, provider nyata, production readiness, R2, OCR, embedding/hybrid, WAHA, atau takeover. A38 adalah bukti lokal deterministik pada `fd52ab7`/`055e71c`; K8 adalah bukti browser lokal dengan API knowledge di-mock pada `e825e3fd`/`1f2d788`; browser conversation ke backend nyata hanya `LOCALLY VERIFIED` pada commit `1ab2bfb` yang sudah merge via PR #17 di `9e259ba` dan memakai ADK deterministik, bukan provider nyata; Gate 3A/DLV-06 tetap `BLOCKED`. Satu-satunya approval yang tercatat adalah merge PR #9, baseline arsitektur, dan arah lokal-first.
