# Roadmap Delivery MVP Lokal Al-Ulum

Dokumen ini adalah urutan delivery dependency-first untuk MVP lokal. Sumber kebenaran status, bobot, dan bukti ada di [matriks penyelesaian](MVP-FEATURE-COMPLETION-MATRIX.md). Definisi label status juga hanya didefinisikan di sana.

- Repositori: `rachmat-japasima/alulum-ai-chatbot`
- Baseline dokumen: `6be5f167cda8d2ac9b51fbb7960b2b5b68d4e21e` (merge PR #9)
- Lingkup: MVP lokal; production eksplisit di luar lingkup
- Tanggal baseline: 2026-12-07
- Rekonsiliasi K10: 2026-12-14 (termasuk evidence K8 browser/axe lokal dengan API knowledge di-mock)
- Rekonsiliasi DLV-02: 2026-12-15 (PR #17 merged di `9e259ba`; commit E2E `1ab2bfb`; rekonsiliasi docs `8cff5bc`; UI nyata PR #12 dan CI `p84-b1` PR #16 tetap berlaku)
- Rekonsiliasi DLV-03: 2026-12-15 (PR #13 merged di `1910539` dari head `59713db`; 12 checks green; test parity OpenAPI lulus lokal)
- Rekonsiliasi WS8 Gate 6: 2026-12-26 (PR #27 merged di `b72676f`; master `c9f85a67` = PR #31 merge; CI run `51771780689` dan `51853926210`; owner event `e5439` D1–D11, `e5463` ADR-008 R1 & R-01 Opsi A (historis; disuperseded D-13/e5510), `e5194` Gate 3 assignees item #379; pembaruan `e5508` Gate 3A hybrid diparkir/FTS-only, `e5510` sesi absolut 8 jam `51cee0b` sudah merged via PR #39 `931aac3` dan R-01 fresh production store + D9 exception; Gate 6 NOT APPROVED)
- Sync master 2026-12-27 (master `d92b33c`; sebelumnya `24492e2`): PR #32 (`d06ac91`), PR #34 (`817212a`), PR #35 (`9762155`, termasuk fix `92eac00` Prometheus API/ADK metrics scrape bearer auth N1), PR #36 (`24492e2`), PR #37 (`e7cef89`), PR #38 (`bf70eb1`), PR #39 (`931aac3`, sesi 8 jam `51cee0b`, sync head `07f0698`), dan PR #33 (`d92b33c`, head `9e3e928`, sync `46b948d`, F4 `4dca6c1`) sudah merged. PR #40 masih belum merged — menunggu final Gate 5 batch 2. Gate 6 NOT APPROVED.

## Prinsip urutan

1. Stack lokal yang dapat diulang lebih dulu; tanpa itu acceptance lokal tidak dapat dibuktikan.
2. Permukaan produk yang sudah punya API dikerjakan sebelum pipeline baru.
3. Kontrak OpenAPI diselaraskan sebelum menambah rute publik baru.
4. Gate 3A hybrid/evaluasi diparkir owner event `e5508`; `KNOWLEDGE_EMBEDDING_ENABLED=false`/FTS-only tetap berlaku, kode gelap PR #25/#26 merged disabled, tanpa provider call lebih lanjut; final 62-row test tidak dijalankan; hybrid riset masa depan terpisah (bukan PASS teknis).
5. WhatsApp, takeover, dan admin read surfaces menyusul setelah conversation benar-benar dapat dipakai.
6. Acceptance A–E lokal dan release report adalah langkah terakhir, bukan pengganti bukti per area.

## Ringkasan 10 item

| ID | Item | Dependensi | Status | Stream |
|---|---|---|---|---|
| DLV-01 | Local core stack dan idempotent dev seed | — | `LOCALLY VERIFIED` | Rig |
| DLV-02 | Conversation create/list/detail wiring | DLV-01 untuk acceptance browser; API sudah ada | `LOCALLY VERIFIED` (PR #17 merged di `9e259ba`; deterministik) | Forge |
| DLV-03 | OpenAPI reconciliation untuk auth/staff/recovery/internal | — (DLV-02 bukan blocker; rute conversation sudah stabil) | `CI VERIFIED` (PR #13 merged di `1910539` dari head `59713db`; 12 checks green; test parity lokal lulus) | Forge |
| DLV-04 | Knowledge intake v1 dan publish loop | DLV-01 | `LOCALLY VERIFIED` (deterministic FTS; K8 browser+axe lulus dengan API knowledge di-mock) | Anvil + Forge |
| DLV-05 | Real provider spike dan evaluasi grounded Indonesian | DLV-04, keputusan kredensial owner | `PARTIAL` (spike lokal terbatas; live end-to-end belum) | Anvil |
| DLV-06 | Gate 3A embedding/hybrid retrieval | DLV-04, DLV-05 (untuk evaluasi provider live) | `IMPLEMENTED` (kode gelap PR #25/#26 merged disabled; flag `KNOWLEDGE_EMBEDDING_ENABLED=false`, FTS-only; deterministic embedding acceptance historis CI run `51771780689`); hybrid/evaluasi diparkir owner `e5508`, tanpa provider call lebih lanjut, final 62-row test tidak dijalankan, riset masa depan terpisah (bukan PASS teknis) | Anvil + owner |
| DLV-07 | WAHA adapter, webhook, inbound, outbox, delivery status | DLV-01 | `LOCALLY VERIFIED` deterministik (CI run `51771780689`); live WAHA session/nomor/ACK/reconnect `UNVERIFIED` | Anvil + Rig |
| DLV-08 | Human takeover dan return-to-AI | DLV-02; DLV-07 untuk live end-to-end | `LOCALLY VERIFIED` deterministik (migration 000016; CI run `51771780689`); live WAHA end-to-end `UNVERIFIED` | Forge + Anvil |
| DLV-09 | Admin read surfaces dan operational monitoring | DLV-02, DLV-07 | `LOCALLY VERIFIED` deterministik (users/roles/assignments, audit, conversation ops, monitoring snapshot; CI run `51771780689`); production monitoring/alerting/backup gap | Forge + Anvil |
| DLV-10 | Acceptance Scenario A–E lokal dan release report | DLV-01 sampai DLV-09 | `PARTIAL` (deterministic lokal/CI lulus; live WAHA/LLM/email, production backup/monitoring, rehearsal 000016, WebKit gap; release report pending) | Rig + Lens |

## Detail item

### DLV-01 — Local core stack dan idempotent dev seed

- **Dependensi:** tidak ada.
- **Unblock condition:** keputusan owner untuk menyediakan stack lokal; tidak ada keputusan teknis lain yang menahan.
- **Lingkup:** satu jalur start untuk PostgreSQL/pgvector, Redis, Go API, ADK, knowledge worker, dan Next.js; seed idempotent untuk education unit, web channel, super admin, dan identitas admin unit; bootstrap terdokumentasi; health/readiness yang dapat diperiksa.
- **Exit criteria:** clean install berhasil dalam satu jalur perintah, seed dapat dijalankan berulang tanpa duplikasi, seluruh service sehat, dan acceptance browser lokal dapat dijalankan tanpa langkah manual yang tidak terdokumentasi.
- **Status:** `LOCALLY VERIFIED`. Root Compose, Makefile, seed deterministik, worker knowledge, shared knowledge volume, dan acceptance satu perintah ada serta lulus lokal termasuk A38 pada `fd52ab7`/`055e71c`; panduan operasional ada di [LOCAL-DEVELOPMENT-GUIDE.md](LOCAL-DEVELOPMENT-GUIDE.md) dan [Compose README](../../deployments/compose/README.md). Acceptance browser A–E penuh belum dijalankan.
- **Owner/stream:** Rig.
- **Referensi:** [matriks](MVP-FEATURE-COMPLETION-MATRIX.md), [Compose README](../../deployments/compose/README.md), [acceptance script](../../scripts/local/acceptance.sh), [acceptance E](MVP-ACCEPTANCE-TEST-PLAN.md).

### DLV-02 — Conversation create/list/detail wiring

- **Dependensi:** DLV-01 untuk acceptance browser lokal. Backend sudah menyediakan `POST /api/v1/conversations`, `GET /api/v1/conversations`, `GET /api/v1/conversations/{id}`, dan BFF allowlist.
- **Unblock condition:** seed education unit dan super admin dari DLV-01 agar percakapan baru dapat dibuat tanpa SQL.
- **Lingkup:** kontrol create conversation, list server-backed, detail server-backed, chat UI di detail, dan daftar/count conversation di dashboard; tanpa fixture mock.
- **Exit criteria:** pengguna yang baru login dapat membuat percakapan, melihatnya di list dan dashboard, membuka detail, mengirim pesan lewat Chat UI, menerima balasan ter-stream, lalu memuat ulang dan melihat history persisten melalui jalur nyata; satu browser E2E produk lolos secara lokal.
- **Status:** `LOCALLY VERIFIED` untuk flow browser Chat UI yang sudah merge lewat PR #17 di `9e259ba` (merge parents `54df2be`/`8cff5bc`; commit E2E `1ab2bfb`; model `DETERMINISTIC`). UI create/list/detail nyata sudah merge lewat PR #12, termasuk daftar/count conversation di dashboard, dan tidak ada `apps/web/lib/mock/data.ts` di tree. CI `p84-b1` pada PR #16 menjalankan `apps/web/e2e/conversations.spec.ts` untuk create/list/detail dan lulus. Commit `1ab2bfb` menambah create, `/conversations`, `/dashboard` recent conversation, detail, kirim pesan Chat UI, balasan ADK deterministik ter-stream melalui Go API/BFF/SSE nyata, reload, dan history persisten; bukti CI/PR: `p84-b1` PR #16, PR #17 merged di `9e259ba` (commit E2E `1ab2bfb`), dan ringkasan audit WS8 2026-12-26 (arsip lokal Orca non-repo sebagai provenance, bukan tautan repositori tunggal). Flow ini sudah ada di primary `9e259ba`; provider live tetap di DLV-05. A38 membuat/membaca conversation lewat BFF untuk retrieval published-only.
- **Owner/stream:** Forge.
- **Referensi:** [create form](../../apps/web/features/conversations/create-conversation-form.tsx), [list page](<../../apps/web/app/(dashboard)/conversations/page.tsx>), [detail page](<../../apps/web/app/(dashboard)/conversations/[id]/page.tsx>), [conversation E2E](../../apps/web/e2e/conversations.spec.ts), [apps/web/README.md](../../apps/web/README.md), [BFF policy](../../apps/web/lib/bff/policy.ts), [matriks](MVP-FEATURE-COMPLETION-MATRIX.md), [acceptance C](MVP-ACCEPTANCE-TEST-PLAN.md).

### DLV-03 — OpenAPI reconciliation untuk auth/staff/recovery/internal

- **Dependensi:** tidak ada; DLV-02 bukan blocker. Rute conversation sudah stabil dan kontrak dapat diselaraskan secara independen.
- **Unblock condition:** inventaris rute live dari router Go dan handler Next.js.
- **Lingkup:** selaraskan `packages/contracts/openapi/openapi.yaml` dengan rute auth, staff, recovery, onboarding (`POST /api/v1/auth/onboarding/complete`), dan internal yang benar-benar berjalan; tandai rute internal sebagai private dan jangan mengekspos payload provider.
- **Exit criteria:** setiap rute live yang dikonsumsi web atau runtime memiliki kontrak; tidak ada rute terdokumentasi yang tidak ada; contract test tetap lulus.
- **Status:** `CI VERIFIED`. PR #13 merged seluruh rute live Go ke OpenAPI pada merge commit `1910539778523dcca28a1dd96069acf7e0552516` dari head `59713db19edade96fba441af95d2a02a850b6d8f`; 12 checks green. `packages/contracts/openapi/openapi.yaml` memuat auth/me (`GET /api/v1/auth/me`), onboarding completion (`POST /api/v1/auth/onboarding/complete`), staff invitations (`/api/v1/staff-invitations` serta link/sent/fail), staff status (`/api/v1/staff/{id}/status`), MFA recovery (`/api/v1/auth/recovery/mfa` dan transition), internal knowledge search (`POST /internal/v1/knowledge/search`), conversations, executions, health, dan seluruh operasi knowledge. Rute internal bertag `Internal`, memakai security scheme `serviceToken`, dan tidak mengekspos payload provider. Test lokal `go test ./internal/httpapi -run 'TestOpenAPIDocumentsEveryLiveRoute|TestOpenAPIParser' -count=1` (dari `services/api`) lulus pada current master. Drift `services/api/README.md` memiliki perbaikan terverifikasi (Anvil WS8 `ce000e38eec4031851f0d551b9e79465a8a3450e`) yang sudah merged via PR #33 (`d92b33c`, head `9e3e928`, sync `46b948d`, F4 `4dca6c1`); perbaikan dokumen R-10 lainnya sudah merged di master. R-10 sebagian besar ditutup dan tersisa PR #40 menunggu final Gate 5 batch 2.
- **Owner/stream:** Forge.
- **Referensi:** [OpenAPI](../../packages/contracts/openapi/openapi.yaml), [contracts README](../../packages/contracts/README.md), [risk R-10](MVP-RISK-REGISTER.md).

### DLV-04 — Knowledge intake v1 dan publish loop

- **Dependensi:** DLV-01.
- **Unblock condition:** stack lokal dan seed dari DLV-01. Gate 3A **tidak** diperlukan untuk intake, review, publish, dan full-text retrieval tanpa embedding.
- **Lingkup:** upload TXT/MD/CSV/DOCX, storage adapter lokal, worker extraction PostgreSQL, intake idempotensi dan lookup-before-retry, document/version record, koreksi extraction beraudit, review (self-review diizinkan), publish atomik dengan chunk dibentuk saat publish, archive via `knowledge.publish` dengan source retention, dan retrieval hanya dari versi published. PDF ditunda; OCR/structured-table extraction di luar v1.
- **Exit criteria:** dokumen dapat masuk, direview, dipublikasikan, dan muncul di retrieval tanpa SQL manual; draft dan versi superseded tidak muncul; perubahan versi dan koreksi tercatat.
- **Status:** `LOCALLY VERIFIED` (deterministic FTS; K8 browser+axe lulus dengan API knowledge di-mock; A38 membuktikan backend nyata lokal). Bukti K1–K10: migration `000012_knowledge_intake`/`000013_knowledge_version_notes`, worker [services/api/cmd/knowledge-worker/main.go](../../services/api/cmd/knowledge-worker/main.go), 15 operasi OpenAPI, test integrasi/handler/worker, UI knowledge, ADK `KnowledgeClient`, dan A38 lokal deterministik pada `fd52ab7`/`055e71c`: upload → processing (label **`Diproses`**) → worker extraction → `pending_review` → self-review → publish → supersede → source download → published-only retrieval, tanpa SQL manual dan dengan real TOTP MFA. Batas tercatat: berkas **25,000,000 byte** (multipart 27,000,000 byte), timeout **120 detik**, **tiga attempt** unggahan dan ekstraksi, **lookup-before-retry**, token low-emphasis light **4.60:1** (`#6B756D` pada `#F9FBF9`), archive memakai `knowledge.publish` dan mempertahankan source object. K8 browser E2E `apps/web/e2e/knowledge.spec.ts` pada commit `e825e3fd28839a01a96d2c8191eb053af7e4a734` (byte-identik terintegrasi di primary `1f2d788`) lulus lokal: Playwright 7/7 di Chromium, axe 20 run pada 10 layar (`1280x800`, `390x844`) dengan 0 violation, 144/144 unit test, lint, dan typecheck; ringkasan bukti ada di audit WS8 2026-12-26 dan `apps/web/e2e/knowledge.spec.ts` (arsip lokal Orca non-repo sebagai provenance, bukan tautan repositori tunggal). K8 memakai mock respons knowledge API di browser; autentikasi/BFF/login lokal nyata, dan A38 terpisah membuktikan backend, worker, storage, FTS, serta ADK deterministik nyata; K8 tidak menggantikan A38.
- **Owner/stream:** Anvil + Forge.
- **Referensi:** [docs/06](../06-knowledge-rag.md), [OpenAPI](../../packages/contracts/openapi/openapi.yaml), [worker](../../services/api/cmd/knowledge-worker/main.go), [migration 000012](../../services/api/migrations/000012_knowledge_intake.up.sql), [migration 000013](../../services/api/migrations/000013_knowledge_version_notes.up.sql), [acceptance script](../../scripts/local/acceptance.sh), [acceptance B](MVP-ACCEPTANCE-TEST-PLAN.md).

### DLV-05 — Real provider spike dan evaluasi grounded Indonesian

- **Dependensi:** DLV-04 (korpus nyata) dan keputusan owner atas kredensial/provider budget.
- **Unblock condition:** dokumen published dari DLV-04 dan kredensial provider yang disetujui owner.
- **Lingkup:** jalankan `provider_spike.py`, verifikasi tool calling/streaming/structured output/timeout/fallback, dan susun eval set FAQ Indonesia dengan citation dan refusal case.
- **Exit criteria:** setidaknya satu panggilan provider nyata terdokumentasi; eval set dijalankan dengan hasil yang dapat direproduksi; kegagalan provider menghasilkan fallback/error terkontrol.
- **Status:** `LOCALLY VERIFIED` untuk spike provider nyata (2026-12-15): `scripts/provider_spike.py` dan `scripts/grounded_eval.py` menjalankan tepat 12 panggilan model DeepSeek melalui ADK (satu provider, tanpa retry), memverifikasi text/streaming/tool calling/evidence, structured output, timeout 150 ms (`run.failed`/`timed_out`/`TIMEOUT`), usage, dan error path provider lokal (`PROVIDER_ERROR`). Eval FAQ Indonesia atas korpus sintetis published-only lulus 3/4 kasus (kedua refusal dan satu grounded citation lulus; satu kasus grounded memanggil tool dan sitasi benar tetapi cocok 2/3 substring fakta ketat). Sisa belum terverifikasi: cancel/abort DeepSeek nyata, rate-limit/retry, retrieval Go API nyata, dan embedding. Script tidak dijalankan CI; seluruh E2E termasuk A38 tetap deterministik.
- **Owner/stream:** Anvil.
- **Referensi:** [docs/05](../05-agent-runtime.md), [ADR-009](../adr/ADR-009-llm-and-embedding-providers.md), [provider spike](../../services/agent-runtime/scripts/provider_spike.py), [deterministic ADK](../../services/api/test/e2e/deterministic_adk.py), [risk R-04](MVP-RISK-REGISTER.md).

### DLV-06 — Gate 3A embedding/hybrid retrieval

- **Dependensi:** DLV-04; DLV-05 untuk evaluasi provider live jika riset hybrid dilanjutkan kelak.
- **Unblock condition:** tidak ada pekerjaan aktif; owner event `e5508` memarkir hybrid/evaluasi dan melanjutkan FTS-only. Kode gelap sudah merged disabled; kelanjutan hybrid adalah riset masa depan terpisah.
- **Lingkup:** embedding provider/model/dimensi gelap (1024 dimensi; Voyage primary, NeuralWatt fallback, Voyage comparison), strategi re-index, backfill, hybrid retrieval (FTS + pgvector), dan evaluasi kualitas retrieval Indonesia — saat ini dihentikan/diparkir.
- **Exit criteria:** kode gelap: migration `000015`, worker/CLI, flag default `false`; deterministic acceptance historis lulus (CI run `51771780689`). Hybrid/evaluasi: diparkir owner `e5508`; final 62-row test tidak dijalankan; bukan PASS teknis; riset masa depan terpisah.
- **Status:** `IMPLEMENTED` (kode gelap PR #25/#26 merged disabled) dan deterministic historically verified; `KNOWLEDGE_EMBEDDING_ENABLED=false`, retrieval FTS-only, profile seed `candidate`; hybrid/evaluasi diparkir owner `e5508`, tanpa provider call lebih lanjut, final 62-row test tidak dijalankan, hybrid adalah riset masa depan terpisah (bukan PASS teknis). ADR-009 tetap Partially Open.
- **Owner/stream:** Anvil + owner (parked; riset hybrid terpisah); review Lens.
- **Referensi:** [ADR-009](../adr/ADR-009-llm-and-embedding-providers.md), [docs/06](../06-knowledge-rag.md), [migration 000015](../../services/api/migrations/000015_knowledge_embeddings.up.sql), [embedding worker](../../services/api/cmd/knowledge-embedding-worker/main.go), [embedding acceptance](../../scripts/local/acceptance-embedding.sh), [keputusan D-04 dan D-11](MVP-DECISION-LOG.md), [risk R-05](MVP-RISK-REGISTER.md), audit WS8 2026-12-26.

### DLV-07 — WAHA adapter, webhook validation/dedup, inbound, outbound outbox, delivery status

- **Dependensi:** DLV-01. Instance WAHA live dan nomor resmi adalah keputusan owner terpisah dan tidak menahan stack deterministik.
- **Unblock condition:** implementasi deterministik berjalan lokal/CI; live smoke memerlukan kredensial/nomor owner dan keputusan D7 (bounded smoke atau waiver tertulis).
- **Lingkup:** implementasi adapter WAHA, validasi signature/token, validasi payload, deduplication, persist inbound sebelum AI, queue consumer, outbound outbox, retry, dan delivery status.
- **Exit criteria:** deterministic: webhook valid tersimpan sebelum AI; webhook duplikat tidak menggandakan jawaban; outbound retry tidak menggandakan pesan; status pengiriman tercatat; harness deterministik lulus lokal/CI. Live: smoke WAHA nyata sesuai keputusan owner D7.
- **Status:** `LOCALLY VERIFIED` deterministik (adapter, `POST /webhooks/whatsapp`, `cmd/whatsapp-worker`, migration 000014/000016, inbound/outbound outbox, dedup/retry/delivery status; CI run `51771780689`). Live WAHA session/nomor/HMAC/ACK/reconnect/keep-alive/idle `UNVERIFIED`.
- **Owner/stream:** Anvil + Rig + owner (live smoke).
- **Referensi:** [docs/07](../07-whatsapp-integration.md), [ADR-007](../adr/ADR-007-whatsapp-adapter.md), [adapter Go](../../services/api/internal/whatsapp/adapter.go), [whatsapp worker](../../services/api/cmd/whatsapp-worker/main.go), [migration 000014](../../services/api/migrations/000014_whatsapp_waha.up.sql), [acceptance WAHA](../../scripts/local/acceptance-waha.sh), [acceptance D](MVP-ACCEPTANCE-TEST-PLAN.md), [risk R-06](MVP-RISK-REGISTER.md).

### DLV-08 — Human takeover dan return-to-AI

- **Dependensi:** DLV-02 menyediakan basis percakapan nyata; DLV-07 diperlukan untuk live end-to-end.
- **Unblock condition:** scope owner D-03 sudah dicatat (human takeover dan return-to-AI dalam scope MVP; unified multi-channel inbox di luar scope); Gate 3 assignees addendum disetujui owner pada item #379 event `e5194`; live WAHA/nomor tetap diperlukan untuk live end-to-end.
- **Lingkup:** assignment, takeover state, staff reply, return-to-AI, inbox filter, audit, dan enforcement Go.
- **Exit criteria:** admin dapat mengambil alih, membalas sebagai manusia, dan mengembalikan percakapan ke AI; semua transisi teraudit; AI tidak membalas selama takeover aktif. Deterministic: lulus acceptance lokal/CI; live: lulus smoke WAHA end-to-end sesuai D7.
- **Status:** `LOCALLY VERIFIED` deterministik (migration 000016, Go route takeover/reassign/return-to-AI/assignees, admin UI, deterministic acceptance CI run `51771780689`; bukti termasuk takeover web, staff reply, return-to-AI, unresolved WAHA conversation, human-mode inbound skip, staff reply outbox/ACK/replay). Live WAHA end-to-end `UNVERIFIED`.
- **Owner/stream:** Forge + Anvil.
- **Referensi:** [docs/00](../00-project-overview.md), [docs/14](../14-roadmap.md), [docs/15](../15-dashboard.md), [migration 000016](../../services/api/migrations/000016_human_takeover_admin_read.up.sql), [admin acceptance](../../scripts/local/acceptance-admin.sh), [keputusan D-03 dan D-10](MVP-DECISION-LOG.md), [acceptance E](MVP-ACCEPTANCE-TEST-PLAN.md).

### DLV-09 — Admin read surfaces dan operational monitoring

- **Dependensi:** DLV-02 dan DLV-07.
- **Unblock condition:** data conversation dan channel tersedia untuk dibaca; data live WAHA memerlukan keputusan D7.
- **Lingkup:** user/role/scope listing dan editing, audit read API/UI, knowledge admin, conversation operations, monitoring health/metrics, dan provider connection status.
- **Exit criteria:** admin dapat mengoperasikan sistem tanpa akses langsung ke database; read surface memakai otorisasi Go; monitoring menampilkan status nyata, bukan placeholder.
- **Status:** `LOCALLY VERIFIED` deterministik untuk admin read surfaces (users/roles/assignments, audit read, conversation operations, monitoring snapshot; Go route + UI; CI run `51771780689`); production monitoring/alerting/backup/on-call dan sebagian provider connection status `UNVERIFIED` (owner D5/D11; Gate 6 gap).
- **Owner/stream:** Forge + Anvil.
- **Referensi:** [docs/15](../15-dashboard.md), [docs/16](../16-monitoring.md), [apps/web/README.md](../../apps/web/README.md), [acceptance E](MVP-ACCEPTANCE-TEST-PLAN.md), [risk R-02](MVP-RISK-REGISTER.md).

### DLV-10 — Acceptance Scenario A–E lokal dan release report

- **Dependensi:** DLV-01 sampai DLV-09.
- **Unblock condition:** seluruh prasyarat scenario tersedia dan stack lokal dapat dijalankan ulang dari clean state.
- **Lingkup:** eksekusi Scenario A–E di environment lokal, pengumpulan bukti, klasifikasi PASS/FAIL, dan release report.
- **Exit criteria:** setiap scenario memiliki bukti lokal yang dapat direproduksi; tidak ada verdict yang bersandar pada CI hosted saja; release report mencatat gap yang tersisa.
- **Status:** `PARTIAL` — deterministic lokal/CI lulus: A hosted CI + subset MFA lokal A38; B A38 deterministik + K8 browser mock; C browser conversation/chat deterministik (PR #17, `1ab2bfb`; ADK deterministik, provider live belum); D deterministic WAHA harness; E deterministic takeover/admin/monitoring; embedding acceptance deterministik historis (CI run `51771780689`; push CI `51853926210`), hybrid/evaluasi diparkir `e5508` dan final 62-row test tidak dijalankan. Belum: live WAHA/LLM/email smoke, production monitoring/alerting/backup/restore, rehearsal migration 000016 pada data produksi, bukti browser/a11y admin di repo/CI, dan WebKit gap; release report final pending. Gate 6 NOT APPROVED.
- **Owner/stream:** Rig + Lens.
- **Referensi:** [acceptance plan](MVP-ACCEPTANCE-TEST-PLAN.md), [docs/13](../13-testing-acceptance.md), [progress report](PROGRESS-REPORT.md).

## Gate dan keputusan yang mengikat roadmap

- Gate 3A hybrid/evaluasi diparkir owner event `e5508`: kode gelap PR #25/#26 merged disabled, `KNOWLEDGE_EMBEDDING_ENABLED=false`, retrieval FTS-only; tanpa provider call lebih lanjut, final 62-row test tidak dijalankan; hybrid riset masa depan terpisah (bukan PASS teknis). DLV-04 sudah dibuktikan lokal dengan FTS-only.
- Sesi absolut 8 jam tanpa refresh + idle 30 menit dipilih owner event `e5510`; kode `51cee0b1bf21d32a040bdd57aa06d98badf456d0` sudah merged via PR #39 (`931aac3`, sync head `07f0698`); 12 jam bukan perilaku aktif.
- R-01 ditutup di bawah D9 written owner exception (`e5510`): database/volume produksi Gate 6 fresh kosong tanpa reuse/import store lokal/legacy; residual risk production store belum diinspeksi dan limitasi agentdata transient sidecar diterima; WS2 backup/restore tetap wajib; `pr27mon-pg-634568` untouched/running.
- Nomor WhatsApp resmi, instance WAHA live, kredensial provider, dan transport email produksi adalah keputusan owner (D7); core stack deterministik tidak menunggu.
- Human takeover dan return-to-AI berada dalam scope MVP sesuai keputusan owner D-03; unified multi-channel inbox tetap di luar scope. Gate 3 assignees addendum disetujui owner pada item #379 event `e5194`.
- Rekonsiliasi WS8 2026-12-26 memperbarui dokumen delivery dan memisahkan bukti deterministic dari live; panduan lokal untuk DLV-01 tetap dimiliki Rig di [LOCAL-DEVELOPMENT-GUIDE.md](LOCAL-DEVELOPMENT-GUIDE.md).
- Gate 6 tetap **NOT APPROVED** — merge/CI/review bukan approval; lihat [GATE-6-APPROVAL-RECORD.md](GATE-6-APPROVAL-RECORD.md).
