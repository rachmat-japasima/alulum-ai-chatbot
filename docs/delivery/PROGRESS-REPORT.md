# Progress Report Delivery MVP

Laporan status ringkas untuk baseline delivery MVP lokal. Angka resmi dan definisi status ada di [matriks](MVP-FEATURE-COMPLETION-MATRIX.md); urutan pekerjaan ada di [roadmap](MVP-DELIVERY-ROADMAP.md).

- Baseline: `6be5f167cda8d2ac9b51fbb7960b2b5b68d4e21e` (merge PR #9)
- Tanggal laporan: 2026-12-07; pembaruan DLV-02/DLV-03: 2026-12-15
- Skor resmi: **54.20 / 100 ≈ 54%** mengikuti [matriks](MVP-FEATURE-COMPLETION-MATRIX.md). Angka **35.20 / 100 ≈ 35%** adalah baseline historis 2026-12-07, bukan skor resmi saat ini.
- Evidence lokal: `/home/rachmat/.orca/bots/atlas/.work/baseline-evidence.md`; acceptance trace historis: `/home/rachmat/.orca/bots/bug-investigation/reports/alulum-milestone0-acceptance-trace.md`

## Milestone 0 yang sudah terbukti

- **PR #9 merged** pada exact reviewed head `54cd49422d728cb418db3e23da3321da57c3ae56`; merge commit dan `master` saat ini `6be5f167cda8d2ac9b51fbb7960b2b5b68d4e21e`. Lihat [PR #9](https://github.com/rachmat-japasima/alulum-ai-chatbot/pull/9).
- **Hosted CI run `47813320047`** lulus 11/11 job: identity/audit gate 45 scenario (0 gagal, 0 skip), Playwright phase 1 satu test, restart Next.js terkontrol, dan phase 2 dua test. Lihat [run 47813320047](https://github.com/rachmat-japasima/alulum-ai-chatbot/actions/runs/47813320047).
- **Final Lens verdict pada exact head** tidak menemukan BLOCKER atau HIGH. Residual MINOR/LOW tercantum di [risk register R-07](MVP-RISK-REGISTER.md).
- **Auth dan browser gate** membuktikan login, MFA, invitation, recovery, session, BFF isolation, SSE, rate limit, dan Go RBAC. Acceptance browser lokal tetap `UNVERIFIED`.
- **Runtime deterministik** membuktikan streaming, idempotency, lease, recovery, dan migrasi. Tidak ada panggilan provider DeepSeek nyata.

## Defect dan risiko terbuka

- **Lens MINOR/LOW:** kemungkinan 500 pada orphaned authenticated session saat actor resolution; audit event belum ada untuk refused recovery; atribusi belum lengkap untuk successful sign-in dan TOTP; `skip_count` hardcoded di ringkasan identity gate.
- **Security residual:** ketergantungan retensi `BETTER_AUTH_SECRET(S)` untuk verifikasi legacy; bukan auth bypass atau eskalasi RBAC.
- **`PR9-R7-1` inventory INCOMPLETE:** tidak ada database, replica, backup, atau arsip persisten yang diidentifikasi atau dibuka. Fresh-database CI tidak membuktikan legacy recovery rows absen.
- **Dokumentasi drift:** `services/api/README.md:64` masih menyatakan production auth belum diimplementasikan; `:85` menyatakan migration version 5 padahal ada 13 migration. OpenAPI sudah memuat seluruh rute live lewat DLV-03 (PR #13 merged di `1910539`).
- **Kapabilitas produk:** knowledge intake/publish, vector/hybrid retrieval, WhatsApp, takeover, dan admin read surface selain staff invite/status belum ada atau masih shell.
- Detail lengkap: [risk register](MVP-RISK-REGISTER.md).

## Dependency aktif

| Dependency | Menahan | Owner | Status |
|---|---|---|---|
| Local core stack dan idempotent seed (DLV-01) | Acceptance browser lokal, B, C, D, E | Rig | `LOCALLY VERIFIED` (A38 `fd52ab7`/`055e71c`) |
| Conversation `1ab2bfb` (PR #17) | DLV-02 penuh dan run browser pasca-merge | Forge | merged di `9e259ba` (`LOCALLY VERIFIED`, deterministik) |
| Kredensial provider nyata dan budget | DLV-05, C dengan model nyata | Owner | `UNVERIFIED` / belum diputuskan |
| Instance WAHA dan nomor WhatsApp resmi | DLV-07, D | Owner | belum diputuskan |
| Gate 3A embedding/provider/dimensi | DLV-06, hybrid retrieval | Owner | `BLOCKED` |
| Panduan local development | DLV-01 | Rig | dimiliki Rig, tidak dibuat di PR ini |

## Keputusan owner yang tercatat

- Merge PR #9 dan baseline arsitektur disetujui; merge berada di `6be5f167`.
- Delivery local-first; production eksplisit di luar lingkup.
- Human takeover dan return-to-AI ditambahkan ke scope MVP oleh direktif yang lebih baru; teks PRD/roadmap lama digantikan untuk scope.
- Gate 3A wajib sebelum keputusan embedding/vector persisten.
- Kredensial provider, WAHA, dan nomor resmi menunggu keputusan owner berikutnya.
- Enam dokumen delivery diterbitkan di PR ini; panduan lokal dimiliki Rig.
- Rincian: [decision log](MVP-DECISION-LOG.md).

## Milestone berikutnya

**Tidak ada milestone produk baru yang dipilih di sini; milestone berikutnya menunggu arahan owner.** DLV-02 create/list/detail UI sudah merge lewat PR #12. PR #17 merged di `9e259ba` (commit E2E `1ab2bfb`, merge parents `54df2be`/`8cff5bc`) membuktikan browser Chat UI send, stream ADK deterministik lewat Go API/BFF/SSE nyata, reload, dan history persisten; flow ini sudah ada di primary `9e259ba` dan tidak lagi menunggu review/merge. Scenario C tetap **PARTIAL** karena provider nyata belum dijalankan dan DLV-05 masih terbuka. WAHA, takeover, dan keputusan embedding juga masih gap dan tidak dipilih sebagai milestone baru di laporan ini.

## Batas klaim

Tidak ada klaim production readiness, provider nyata, acceptance lokal, atau owner approval di luar yang tercatat. CI hijau adalah bukti fondasi auth dan orkestrasi deterministik, bukan acceptance produk.
