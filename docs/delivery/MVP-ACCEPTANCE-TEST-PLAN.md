# Acceptance Test Plan MVP Lokal

Rencana acceptance untuk Scenario A–E pada MVP lokal. Definisi status ada di [matriks](MVP-FEATURE-COMPLETION-MATRIX.md). Dokumen ini membedakan **verdict acceptance** (`PASS`, `FAIL`, `PARTIAL`) dari **label status implementasi** (`CI VERIFIED`, `LOCALLY VERIFIED`, `BLOCKED`, `UNVERIFIED`, dan seterusnya).

## Catatan pemetaan A–E

Teks persis Scenario A–E tidak ada di handoff. Pemetaan di bawah mengikuti `alulum-milestone0-acceptance-trace.md:18` dan modul MVP pada brief. Jika owner memakai wording berbeda, label baris dapat disesuaikan tanpa mengubah verdict dan evidence gap.

| Scenario | Pemetaan yang dipakai | Verdict acceptance | Status implementasi | Evidence gap |
|---|---|---|---|---|
| A | Staff authentication + RBAC: login, MFA, invite, recovery, session, Go enforcement | **PASS** di hosted CI; lokal belum lengkap | `CI VERIFIED`; lokal `UNVERIFIED` (A38 membuktikan sign-in BFF + real TOTP MFA) | Tidak ada eksekusi browser lokal penuh pada head ini; bootstrap/seed masih manual. |
| B | Knowledge upload → extract → review → publish → grounded retrieval (v1: TXT/MD/CSV/DOCX, FTS-only) | **PASS** lokal deterministik A38; belum `ACCEPTED` | `LOCALLY VERIFIED` (deterministic FTS; K8 browser+axe lulus dengan API knowledge di-mock; A38 membuktikan backend nyata lokal) | K8 Playwright 7/7 Chromium dan axe 0 violation (20 run, 10 layar) lulus pada `e825e3fd`/`1f2d788` dengan mock respons API knowledge; A38 terpisah membuktikan backend/worker/storage/FTS/ADK nyata. Real provider/R2, run browser ke backend nyata, dan Gate 3A tetap belum/blocked. |
| C | Web conversation dengan grounded RAG answer, history, SSE, retry | **PARTIAL** | `PARTIAL`; model `DETERMINISTIC` | Create/list/detail/dashboard browser nyata sudah merge (PR #12) dan lulus CI `p84-b1` pada PR #16; PR #17 merged di `9e259ba` (commit E2E `1ab2bfb`, rekonsiliasi docs `8cff5bc`) membuktikan Chat UI send, stream ADK deterministik lewat Go API/BFF/SSE nyata, reload, dan history persisten. Provider nyata belum dijalankan; DLV-05 terbuka. A38 create/read via BFF tetap bukti terpisah. |
| D | WhatsApp inbound / grounded reply / outbound | **FAIL** | `BLOCKED` | Interface saja; tidak ada WAHA, webhook, queue, outbox, atau delivery status. |
| E | Admin operations + human takeover + local acceptance | **PARTIAL**; takeover **FAIL**, acceptance A–E lokal belum lengkap | `PARTIAL`; takeover `NOT STARTED`; local stack `LOCALLY VERIFIED` | Admin selain staff invite/status dan UI knowledge masih shell; takeover absen; A–E lokal penuh belum dijalankan; WAHA/provider nyata belum ada. |

## A — Staff authentication dan RBAC

- **Preconditions:** PostgreSQL dan Better Auth schema termigrasi; super admin di-bootstrap; environment lokal dari DLV-01; browser test runner tersedia.
- **Steps:** login; enroll/verifikasi MFA; undang staff dan terima invitation; jalankan recovery MFA; uji session timeout; uji penolakan lintas unit pada API Go, bukan hanya UI.
- **Expected evidence:** hasil browser E2E lokal dengan test auth/session/BFF/SSE; ringkasan identity/audit gate; respons API `403`/penolakan scope untuk unit yang tidak berwenang; log dan screenshot yang dapat direproduksi.
- **Verdict saat ini:** **PASS** di hosted CI run `47813320047` (45 scenario identity/audit, 0 gagal, 0 skip; phase 1 satu test, phase 2 dua test). Lokal `UNVERIFIED` untuk alur penuh; A38 lokal membuktikan sign-in BFF, `403 MFA_REQUIRED` sebelum enrollment, dan enrollment TOTP nyata.
- **Evidence gap:** tidak ada eksekusi browser lokal penuh pada head ini; bootstrap bergantung pada script manual/seed deterministik dan email capture. CI hosted membuktikan auth, bukan acceptance lokal lengkap.
- **Exit criteria menuju `ACCEPTED`:** jalankan seluruh langkah di atas pada stack lokal yang dapat diulang dari clean state, lampirkan output gate dan browser, dan pastikan tidak ada langkah manual yang tidak terdokumentasi.

## B — Knowledge upload sampai grounded retrieval

- **Preconditions:** DLV-01 local stack (Compose/Make/seed) dan DLV-04 selesai; storage adapter filesystem lokal; fixture **TXT atau DOCX** (bukan PDF/XLSX/gambar); identitas dengan permission `knowledge.create`, `knowledge.review`, `knowledge.publish` pada unit dan MFA TOTP nyata; untuk stack lokal deterministik gunakan override A38 (`KNOWLEDGE_A38=1`). PDF, OCR, embedding, vector, dan hybrid retrieval **bukan** prasyarat DLV-04; PDF ditunda ke dependency terpisah dan Gate 3A/DLV-06 tetap `BLOCKED`.
- **Batas yang diuji:** file maksimal **25,000,000 byte** (envelope multipart 27,000,000 byte), deadline unggahan **120 detik**, satu unggahan awal ditambah paling banyak **dua retry** setelah queue lookup (`Idempotency-Key` sama, `Knowledge-Upload-Attempt` 1..3), dan bukti **tiga attempt ekstraksi** maksimal (lease/fencing/retry).
- **Steps:**
  1. Jalankan clean stack lokal deterministik: `KNOWLEDGE_A38=1 ACCEPT_RESET=1 EVIDENCE_DIR=/tmp/knowledge-a38-evidence make local-test` (tanpa SQL manual).
  2. Buktikan BFF/identity: `/api/v1/auth/me` `403 MFA_REQUIRED` sebelum enrollment, lalu enrollment TOTP nyata; sign-in sebagai administrator ter-seed.
  3. Unggah TXT v1 dengan `Idempotency-Key` dan `Knowledge-Upload-Attempt: 1`; verifikasi respons 201 dan label awal **`Diproses`**.
  4. Tunggu worker PostgreSQL mengekstrak ke `pending_review`; verifikasi extraction/hash/counts.
  5. Self-review sebagai pengunggah yang memegang `knowledge.review` (`approved`), lalu publish eksplisit (`knowledge.publish`).
  6. Unggah TXT v2 dengan `version_notes`; tunggu extraction, self-review, publish; verifikasi v1 menjadi `superseded`, chunk v1 tetap ada, dan retrieval hanya mengembalikan v2.
  7. Unduh source v2 lewat endpoint version-addressed; verifikasi bytes identik dan header canonical (`Content-Type`, `Content-Disposition: attachment`, `private, no-store`).
  8. Buat conversation dan kirim pertanyaan yang jawabannya hanya ada di v2 melalui BFF + ADK `KnowledgeClient`; verifikasi jawaban berisi v2 dan tidak pernah memuat token v1/superseded (published-only FTS). Ulangi pertanyaan yang hanya ada di v1; verifikasi jawaban no-source dan token v1 tidak bocor.
  9. Verifikasi correction audit (hash sebelumnya/pengganti, aktor, waktu, alasan 3..500) dan recovery ambiguitas: timeout/network ambigu menonaktifkan retry, copy **120 detik**, lookup-before-retry dengan key sama, retry hanya setelah `found=false`, maksimal 3 attempt, lalu jalur UI/HTTP yang sesuai.
- **Expected evidence:** record document/version dengan status lifecycle dan `created_by` uploader; hasil extraction/metadata; jejak reviewer/approval/publish/supersede; chunk published dan hash; respons retrieval dengan citation ke chunk published; bukti draft/expired/cross-unit/superseded tidak ikut; source download exact bytes + headers; log tanpa secret; evidence file `knowledge-a38.txt`, `knowledge.txt`, `migration.txt`; test integrasi/unit untuk batas 25,000,000/27,000,000/5,242,880/12,582,912 byte, 120 detik, tiga attempt, lookup-before-retry, correction audit, dan archive/source retention.
- **Verdict saat ini:** **PASS** lokal pada deterministic A38 stack (FTS-only, deterministic ADK) dengan evidence `scripts/local/acceptance.sh`; A38 lulus lokal pada `fd52ab7` dan byte-identik pada primary `055e71c`. Status implementasi `LOCALLY VERIFIED`; belum `ACCEPTED`.
- **Evidence gap:** K8 browser E2E (`apps/web/e2e/knowledge.spec.ts`) lulus lokal pada commit `e825e3fd28839a01a96d2c8191eb053af7e4a734` (terintegrasi byte-identik di primary `1f2d788`): Playwright 7/7 di Chromium, axe 20 run pada 10 layar (`1280x800`, `390x844`) dengan 0 violation, 144/144 unit test, lint, dan typecheck. Evidence lokal: `/home/rachmat/.orca/agent-session-attachments/k8-evidence/app-shell-fix/k8-junit.xml` (`tests=7`, `failures=0`, `errors=0`), `/home/rachmat/.orca/agent-session-attachments/k8-evidence/app-shell-fix/axe-results.json`, dan enam screenshot `/home/rachmat/.orca/agent-session-attachments/k8-evidence/knowledge-list-*.png` (`360x800`, `390x844`, `768x1024`, `1024x768`, `1280x800`, `1920x1080`). K8 memakai mock respons knowledge API di browser; autentikasi/BFF/login lokal nyata, dan A38 terpisah membuktikan backend, worker, storage, FTS, serta ADK deterministik nyata; K8 tidak menggantikan A38. Gap tersisa: run browser terintegrasi ke backend nyata, real provider/R2, embedding/vector/hybrid (Gate 3A/DLV-06) yang tetap `BLOCKED` dan bukan bagian acceptance v1. Acceptance ini tidak mengklaim approval owner atau Gate 4 produk.
- **Exit criteria menuju `ACCEPTED`:** jalankan alur yang sama dari clean state dengan hasil browser E2E knowledge terhadap backend nyata (bukan API mock), lampirkan evidence yang dapat direproduksi, dan pastikan tidak ada SQL manual; Gate 3A tetap terpisah dan tidak menjadi prasyarat v1 FTS.

## C — Web conversation dengan grounded answer, history, SSE, retry

- **Preconditions:** DLV-01 dan DLV-02; education unit dan user seeded; conversation dapat dibuat dari UI; provider nyata tersedia atau batas deterministik dinyatakan eksplisit.
- **Steps:** buat conversation dari UI; kirim pertanyaan; amati status streaming dan jawaban; cek citation/evidence; putuskan koneksi dan pulihkan; ulangi dengan idempotency key yang sama; coba retry setelah kegagalan.
- **Expected evidence:** conversation muncul di list dan detail server-backed; SSE stream berisi status aman dan terminal event; history persisten; replay idempoten tidak memanggil ulang model; jawaban grounded dengan citation.
- **Verdict saat ini:** **PARTIAL**; model `DETERMINISTIC`.
- **Evidence gap:** create/list/detail/dashboard memakai backend nyata tanpa fixture mock. Flow browser create/list/detail lulus CI `p84-b1` pada PR #16; PR #17 merged di `9e259ba` (commit E2E `1ab2bfb`, merge parents `54df2be`/`8cff5bc`) mencakup dashboard recent, detail, kirim pesan Chat UI, balasan ADK deterministik melalui Go API/BFF/SSE nyata, reload, dan history persisten, dengan evidence `/home/rachmat/orca/workspaces/alulum-ai-chatbot/dlv02-evidence/playwright-conversations-junit.xml` (`tests="1" failures="0" skipped="0" errors="0"`) dan `runtime-test-stats.json` (`runs=1`, completed). Yang belum: provider nyata/DLV-05, citation grounded dari provider, dan pembuktian retry/replay end-to-end lewat UI. A38 create/read conversation via BFF dan deterministic ADK tetap bukti backend terpisah.
- **Exit criteria menuju `ACCEPTED`:** jawaban berasal dari provider nyata atas knowledge published; citation dan history benar; retry/replay terbukti tidak menggandakan jawaban.

## D — WhatsApp inbound, grounded reply, outbound

- **Preconditions:** DLV-07; instance WAHA dan nomor resmi dari keputusan owner; webhook endpoint lokal yang dapat dijangkau.
- **Steps:** kirim pesan masuk; verifikasi persist sebelum AI; kirim webhook duplikat; amati pemrosesan berurutan per conversation; verifikasi balasan grounded; uji outbound retry dan delivery status.
- **Expected evidence:** inbound tersimpan dengan provider message ID; duplikat tidak menghasilkan jawaban ganda; outbound outbox dan status pengiriman tercatat; balasan punya citation; retry tidak menggandakan pesan.
- **Verdict saat ini:** **FAIL**; status `BLOCKED`.
- **Evidence gap:** hanya interface dan tabel skema; tidak ada client WAHA, webhook route, queue consumer, outbound dispatcher, atau delivery-status processing; nomor/kredensial belum ada.
- **Exit criteria menuju `ACCEPTED`:** alur masuk-keluar nyata berjalan end-to-end di lokal atau staging dengan WAHA, dedup terbukti, dan retry idempoten terbukti.

## E — Admin operations, human takeover, local acceptance

- **Preconditions:** DLV-01, DLV-02, DLV-07, dan DLV-08; akun admin dengan permission yang sesuai; WAHA/nomor untuk jalur takeover end-to-end.
- **Steps:** uji staff invite/status dan MFA recovery yang sudah ada; uji read surface user/role/scope, audit, knowledge admin, conversation operations, dan monitoring; ambil alih percakapan; balas sebagai staff; kembalikan ke AI; jalankan ulang acceptance dari clean install.
- **Expected evidence:** read surface menampilkan data nyata; audit mencatat perubahan permission dan lifecycle; takeover state terlihat dan AI berhenti membalas; return-to-AI mengembalikan kontrol; clean install acceptance dapat direproduksi.
- **Verdict saat ini:** **PARTIAL**; takeover **FAIL**; local stack `LOCALLY VERIFIED` dan A38 lulus deterministik, tetapi acceptance A–E lokal belum lengkap.
- **Evidence gap:** staff invitation/status, MFA recovery, UI knowledge, dan stack lokal satu perintah berjalan; user/role/scope, audit read, conversation operations, monitoring, dan provider status lain masih shell; takeover dan return-to-AI tidak ada; WAHA/provider nyata belum ada; browser E2E conversation ke backend nyata lulus lokal pada commit `1ab2bfb` yang sudah merge via PR #17 di `9e259ba`, sedangkan browser E2E knowledge K8 memakai mock API knowledge.
- **Exit criteria menuju `ACCEPTED`:** admin dapat mengoperasikan sistem tanpa akses database langsung; takeover/return-to-AI teraudit dan ditegakkan backend; acceptance lokal A–E berjalan dari clean state.

## Urutan eksekusi yang disarankan

1. A di environment lokal setelah DLV-01; bandingkan dengan bukti hosted.
2. B sudah lulus lokal deterministik A38 dan browser K8 (API knowledge di-mock). C create/list/detail/chat browser lulus lokal pada commit `1ab2bfb` yang sudah merge via PR #17 di `9e259ba`; provider nyata untuk C menunggu DLV-05.
3. D setelah DLV-07 dan kredensial WAHA.
4. E setelah DLV-08 dan DLV-09.
5. DLV-10 merangkum seluruh bukti menjadi release report.

## Batas klaim

Tidak ada verdict `ACCEPTED` pada dokumen ini. PASS hosted untuk A bukan acceptance lokal penuh; PASS lokal deterministik A38 untuk B bukan bukti provider nyata, R2, atau Gate 3A. K8 browser+axe lulus dengan API knowledge di-mock dan tidak menggantikan A38; browser conversation ke backend nyata lulus lokal pada commit `1ab2bfb` yang sudah merge via PR #17 di `9e259ba` dan memakai ADK deterministik, jadi itu bukan provider nyata atau `ACCEPTED`. Gate 3A/DLV-06 tetap `BLOCKED` dan tidak menjadi prasyarat v1 FTS. Setiap perpindahan ke `ACCEPTED` memerlukan bukti eksekusi lokal yang dapat direproduksi dan, bila relevan, keputusan owner yang tercatat di [decision log](MVP-DECISION-LOG.md).
