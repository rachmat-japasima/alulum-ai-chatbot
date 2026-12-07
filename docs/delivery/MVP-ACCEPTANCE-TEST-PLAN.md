# Acceptance Test Plan MVP Lokal

Rencana acceptance untuk Scenario A–E pada MVP lokal. Definisi status ada di [matriks](MVP-FEATURE-COMPLETION-MATRIX.md). Dokumen ini membedakan **verdict acceptance** (`PASS`, `FAIL`, `PARTIAL`) dari **label status implementasi** (`CI VERIFIED`, `BLOCKED`, `UNVERIFIED`, dan seterusnya).

## Catatan pemetaan A–E

Teks persis Scenario A–E tidak ada di handoff. Pemetaan di bawah mengikuti `alulum-milestone0-acceptance-trace.md:18` dan modul MVP pada brief. Jika owner memakai wording berbeda, label baris dapat disesuaikan tanpa mengubah verdict dan evidence gap.

| Scenario | Pemetaan yang dipakai | Verdict acceptance | Status implementasi | Evidence gap |
|---|---|---|---|---|
| A | Staff authentication + RBAC: login, MFA, invite, recovery, session, Go enforcement | **PASS** di hosted CI; lokal belum | `CI VERIFIED`; lokal `UNVERIFIED` | Tidak ada eksekusi browser lokal pada head ini; bootstrap/seed masih manual. |
| B | Knowledge upload → extract/OCR → review → publish → grounded retrieval | **FAIL** | `BLOCKED` | Tidak ada upload/publish API, ingestion worker, OCR, embeddings, atau vector retrieval. |
| C | Web conversation dengan grounded RAG answer, history, SSE, retry | **PARTIAL** | `PARTIAL`; model `DETERMINISTIC` | Tidak ada create/list UI; list/detail/dashboard mock; model nyata belum dijalankan. |
| D | WhatsApp inbound / grounded reply / outbound | **FAIL** | `BLOCKED` | Interface saja; tidak ada WAHA, webhook, queue, outbox, atau delivery status. |
| E | Admin operations + human takeover + local acceptance | **PARTIAL**; takeover **FAIL**, local acceptance **FAIL/UNVERIFIED** | `PARTIAL`; takeover `NOT STARTED`; lokal `UNVERIFIED` | Admin selain staff invite/status masih shell; takeover absen; stack lokal tidak ada. |

## A — Staff authentication dan RBAC

- **Preconditions:** PostgreSQL dan Better Auth schema termigrasi; super admin di-bootstrap; environment lokal dari DLV-01; browser test runner tersedia.
- **Steps:** login; enroll/verifikasi MFA; undang staff dan terima invitation; jalankan recovery MFA; uji session timeout; uji penolakan lintas unit pada API Go, bukan hanya UI.
- **Expected evidence:** hasil browser E2E lokal dengan test auth/session/BFF/SSE; ringkasan identity/audit gate; respons API `403`/penolakan scope untuk unit yang tidak berwenang; log dan screenshot yang dapat direproduksi.
- **Verdict saat ini:** **PASS** di hosted CI run `47813320047` (45 scenario identity/audit, 0 gagal, 0 skip; phase 1 satu test, phase 2 dua test). Lokal `UNVERIFIED`.
- **Evidence gap:** tidak ada eksekusi browser lokal pada head ini; bootstrap bergantung pada script manual dan email capture. CI hosted membuktikan auth, bukan acceptance lokal.
- **Exit criteria menuju `ACCEPTED`:** jalankan seluruh langkah di atas pada stack lokal yang dapat diulang dari clean state, lampirkan output gate dan browser, dan pastikan tidak ada langkah manual yang tidak terdokumentasi.

## B — Knowledge upload sampai grounded retrieval

- **Preconditions:** DLV-04 selesai; storage adapter lokal; dokumen uji PDF teks (OCR boleh ditunda); reviewer account dengan permission knowledge.
- **Steps:** upload dokumen; ekstrak teks; review hasil; approve dan publish; cari pertanyaan yang jawabannya hanya ada di dokumen itu; pastikan draft dan versi superseded tidak muncul.
- **Expected evidence:** record document/version dengan status lifecycle; hasil extraction; jejak reviewer/approval/publish; respons retrieval dengan citation ke chunk published; bukti draft/expired/cross-unit tidak ikut.
- **Verdict saat ini:** **FAIL**; status `BLOCKED`.
- **Evidence gap:** tidak ada endpoint upload/publish, object storage, extraction/OCR, chunking, review, atau approve; worker hanya `.gitkeep`; retrieval hanya diuji dengan baris yang di-seed SQL.
- **Exit criteria menuju `ACCEPTED`:** publish loop lengkap berjalan tanpa SQL manual, retrieval hanya mengembalikan versi published yang valid, dan hasilnya dapat direproduksi di environment lokal. OCR dapat dikecualikan dari exit criteria v1 jika ditulis eksplisit.

## C — Web conversation dengan grounded answer, history, SSE, retry

- **Preconditions:** DLV-01 dan DLV-02; education unit dan user seeded; conversation dapat dibuat dari UI; provider nyata tersedia atau batas deterministik dinyatakan eksplisit.
- **Steps:** buat conversation dari UI; kirim pertanyaan; amati status streaming dan jawaban; cek citation/evidence; putuskan koneksi dan pulihkan; ulangi dengan idempotency key yang sama; coba retry setelah kegagalan.
- **Expected evidence:** conversation muncul di list dan detail server-backed; SSE stream berisi status aman dan terminal event; history persisten; replay idempoten tidak memanggil ulang model; jawaban grounded dengan citation.
- **Verdict saat ini:** **PARTIAL**; model `DETERMINISTIC`.
- **Evidence gap:** list/detail/dashboard memakai fixture mock; tidak ada create flow; model nyata tidak pernah dipanggil; retrieval hanya FTS. API/SSE/idempotency/recovery sudah nyata dan diuji.
- **Exit criteria menuju `ACCEPTED`:** percakapan dibuat dan dibuka dari UI tanpa fixture; jawaban berasal dari provider nyata atas knowledge published; citation dan history benar; retry/replay terbukti tidak menggandakan jawaban.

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
- **Verdict saat ini:** **PARTIAL**; takeover **FAIL**, local acceptance **FAIL/UNVERIFIED**.
- **Evidence gap:** hanya staff invitation/status dan MFA recovery yang berjalan; user/role/scope, audit read, knowledge admin, conversation operations, dan monitoring masih shell; takeover dan return-to-AI tidak ada; stack lokal tidak ada.
- **Exit criteria menuju `ACCEPTED`:** admin dapat mengoperasikan sistem tanpa akses database langsung; takeover/return-to-AI teraudit dan ditegakkan backend; acceptance lokal A–E berjalan dari clean state.

## Urutan eksekusi yang disarankan

1. A di environment lokal setelah DLV-01; bandingkan dengan bukti hosted.
2. B setelah DLV-04; C setelah DLV-02 dan DLV-05.
3. D setelah DLV-07 dan kredensial WAHA.
4. E setelah DLV-08 dan DLV-09.
5. DLV-10 merangkum seluruh bukti menjadi release report.

## Batas klaim

Tidak ada verdict `ACCEPTED` pada dokumen ini. PASS hosted untuk A bukan acceptance lokal; PASS deterministik untuk C bukan bukti provider nyata. Setiap perpindahan ke `ACCEPTED` memerlukan bukti eksekusi lokal yang dapat direproduksi dan, bila relevan, keputusan owner yang tercatat di [decision log](MVP-DECISION-LOG.md).
