# Matriks Penyelesaian Fitur MVP

Dokumen ini adalah satu-satunya matriks resmi penyelesaian MVP. Roadmap, risk register, acceptance plan, dan progress report merujuk ke sini; tidak ada matriks resmi kedua.

- Baseline: `6be5f167cda8d2ac9b51fbb7960b2b5b68d4e21e` (merge PR #9)
- Tanggal: 2026-12-07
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
| Knowledge lifecycle | 20 | 5% | 1.00 | `NOT STARTED` | [docs/06](../06-knowledge-rag.md), [router](../../services/api/internal/httpapi/router.go), [worker placeholder](../../services/workers/document-processing/.gitkeep), [seed SQL](../../services/api/test/e2e/seed.sql) |
| AI/RAG | 15 | 45% | 6.75 | `PARTIAL` + `DETERMINISTIC` | [docs/05](../05-agent-runtime.md), [provider spike](../../services/agent-runtime/scripts/provider_spike.py), [deterministic ADK](../../services/api/test/e2e/deterministic_adk.py), [knowledge postgres](../../services/api/internal/knowledge/postgres.go) |
| Conversation + human takeover | 15 | 50% | 7.50 | `PARTIAL` (takeover `NOT STARTED`) | [apps/web/README.md](../../apps/web/README.md), [BFF policy](../../apps/web/lib/bff/policy.ts), [docs/15](../15-dashboard.md), [docs/00](../00-project-overview.md) |
| WhatsApp channel | 15 | 3% | 0.45 | `NOT STARTED` | [docs/07](../07-whatsapp-integration.md), [ADR-007](../adr/ADR-007-whatsapp-adapter.md), [adapter Go](../../services/api/internal/whatsapp/adapter.go) |
| Admin + local operations | 15 | 35% | 5.25 | `PARTIAL` (local `NOT STARTED`) | [docs/15](../15-dashboard.md), [docs/16](../16-monitoring.md), [apps/web/README.md](../../apps/web/README.md), [services/api/README.md](../../services/api/README.md) |
| Acceptance + quality | 5 | 30% | 1.50 | `CI VERIFIED` untuk auth; produk `UNVERIFIED` | [docs/13](../13-testing-acceptance.md), [auth E2E](../../apps/web/e2e/auth.spec.ts), hosted run 47813320047 |
| **Total** | **100** | | **35.20** | | |

### Aritmetika

- 15 × 85% = 12.75
- 20 × 5% = 1.00
- 15 × 45% = 6.75
- 15 × 50% = 7.50
- 15 × 3% = 0.45
- 15 × 35% = 5.25
- 5 × 30% = 1.50
- Jumlah: 12.75 + 1.00 + 6.75 + 7.50 + 0.45 + 5.25 + 1.50 = **35.20 dari 100**, yaitu sekitar **35%**, dihitung dari bobot tetap di atas.

### Dasar skor singkat

- **Authentication + RBAC 85%:** login, MFA, invitation, recovery, session, JWT verification, dan enforcement scope terbukti di hosted CI; acceptance browser lokal belum dijalankan.
- **Knowledge lifecycle 5%:** skema, published-only FTS, dan retrieval terotorisasi ada; intake, upload, extraction, review, approve, publish, dan worker belum ada.
- **AI/RAG 45%:** runtime ADK, streaming, tool search, timeout/cancel, recovery, dan retrieval FTS nyata; provider nyata, embedding, vector, dan hybrid retrieval belum ada. Seluruh bukti E2E memakai runtime deterministik.
- **Conversation + human takeover 50%:** API conversation, SSE, idempotency, history, recovery, dan BFF nyata; list/detail/dashboard UI masih mock dan create flow belum ada; takeover belum ada.
- **WhatsApp 3%:** hanya interface dan tabel skema; tidak ada adapter WAHA, webhook, queue, outbox, atau delivery status.
- **Admin + local operations 35%:** staff invitation/status dan MFA recovery berjalan; read surface admin lain dan monitoring masih shell; stack lokal satu perintah belum ada.
- **Acceptance + quality 30%:** tiga browser test auth/BFF/SSE dan hosted CI 11/11 lulus; tidak ada acceptance produk knowledge, chat UI, WhatsApp, atau takeover.

## Pernyataan diagnostik (bukan matriks kedua)

Angka berikut adalah diagnosis terpisah dan **tidak** ditambahkan ke total 100 poin resmi serta tidak dihitung dua kali.

- **Technical/platform/code foundation ≈ 40%.** Ukuran ini mencerminkan volume kode dan infrastruktur yang ada: 11 migration, kontrak lintas service, 11 job CI, auth, graceful shutdown, deterministic runtime orchestration.
- **Demonstrable user-facing acceptance ≈ 24%.** Angka ini berasal dari baris user-facing pada tabel di `alulum-milestone0-acceptance-trace.md:84-99`: authentication 12.8, knowledge 1.0, web conversation 7.0, WhatsApp 0.4, takeover 0.0, admin/monitoring 2.0, local harness 0.5.
- **Mengapa berbeda:** fondasi teknis dan volume kode tidak sama dengan alur pengguna yang benar-benar dapat didemonstrasikan. CI hijau membuktikan auth dan orkestrasi deterministik, bukan bahwa pengguna dapat mempublikasikan dokumen, memulai percakapan dari UI, memakai model nyata, atau mengirim pesan WhatsApp. Selisih 16 poin adalah perbedaan definisi, bukan kontradiksi.

## Batas mock dan deterministik

1. Conversation list, conversation detail, dan dashboard memakai fixture di `apps/web/lib/mock/data.ts`; fixture diberi label, tetapi tetap terlihat pengguna.
2. Seluruh SSE chat, recovery, dan knowledge-search E2E memakai `services/api/test/e2e/deterministic_adk.py`, bukan DeepSeek.
3. Test retrieval knowledge memakai baris published/draft/expired/cross-unit yang di-seed SQL; tidak ada publish workflow yang diuji.
4. Browser E2E hanya mencakup auth/session/BFF/SSE, total tiga test; tidak ada E2E chat UI, knowledge, WhatsApp, takeover, atau admin.
5. Email lokal adalah capture file; transport email produksi belum diverifikasi.
6. Tidak ada kredensial provider, R2, OCR, atau embedding yang dijalankan di mana pun.

## Empat pernyataan ketidakpastian

- **A–E wording:** teks persis Scenario A–E tidak ada di handoff. Pemetaan di [acceptance plan](MVP-ACCEPTANCE-TEST-PLAN.md) mengikuti `alulum-milestone0-acceptance-trace.md:18`; jika owner memakai wording berbeda, label baris dapat diubah tanpa mengubah verdict.
- **Takeover scope:** `docs/00-project-overview.md:61`, `docs/01-prd.md:143-147`, dan `docs/14-roadmap.md:95-105` mengecualikan human takeover dari MVP; direktif owner yang lebih baru menambahkannya. Direktif baru adalah otoritas, tetapi wording acceptance dan permission detail belum ditetapkan.
- **Credentials/number:** ketersediaan kredensial DeepSeek/provider, R2, WAHA, dan nomor WhatsApp resmi belum diketahui. Core stack tidak diblokir olehnya, tetapi DLV-05 dan DLV-07 bergantung padanya.
- **Legacy inventory:** inventaris persistent legacy `PR9-R7-1` berstatus INCOMPLETE. Tidak ada database, replica, backup, atau arsip persisten yang diidentifikasi atau dibuka; fresh-database CI tidak membuktikan legacy recovery rows tidak ada.

## Batas klaim

Matriks ini tidak mengklaim approval owner, test lokal, provider nyata, production readiness, atau acceptance produk yang tidak didukung evidence. Satu-satunya approval yang tercatat adalah merge PR #9, baseline arsitektur, dan arah lokal-first.
