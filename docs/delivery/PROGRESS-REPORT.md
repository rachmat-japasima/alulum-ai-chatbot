# Progress Report Delivery MVP

Laporan status ringkas untuk baseline delivery MVP lokal. Angka resmi dan definisi status ada di [matriks](MVP-FEATURE-COMPLETION-MATRIX.md); urutan pekerjaan ada di [roadmap](MVP-DELIVERY-ROADMAP.md).

- Baseline: `6be5f167cda8d2ac9b51fbb7960b2b5b68d4e21e` (merge PR #9)
- Tanggal laporan: 2026-12-07; pembaruan DLV-02/DLV-03: 2026-12-15; rekonsiliasi WS8 Gate 6: 2026-12-26
- Skor historis (baseline 2026-12-07): **54.20 / 100 ≈ 54%** mengikuti [matriks](MVP-FEATURE-COMPLETION-MATRIX.md). Skor ini tidak dihitung ulang pada 2026-12-26 dan bukan skor resmi saat ini; tidak ada skor numerik baru tanpa approval owner. Angka **35.20 / 100 ≈ 35%** adalah baseline historis lebih awal.
- Provenance historis: arsip lokal Orca (non-repo) `baseline-evidence.md` dan `alulum-milestone0-acceptance-trace.md` tidak dijadikan bukti tunggal; rekonsiliasi 2026-12-26 merujuk repo, CI run `51771780689` (PR #27 pada `b72676f`), push CI `51853926210` (master `c9f85a67`), dan audit WS8 `/tmp/ws8-gate6-docs-governance-audit-20261226.md` SHA-256 `537e748366b9f6c81e08c598f0e3278f6b0460bcdbda8f48549f5a325083e22e` (artefak audit lokal non-repo).
- Gate 6: **NOT APPROVED** — lihat [GATE-6-APPROVAL-RECORD.md](GATE-6-APPROVAL-RECORD.md).
- Status rekonsiliasi: owner event `e5439` (D1–D11), `e5463` (ADR-008 R1, R-01 Opsi A), `e5194` (Gate 3 assignees item #379); detail di [decision log](MVP-DECISION-LOG.md).

## Milestone 0 yang sudah terbukti

- **PR #9 merged** pada exact reviewed head `54cd49422d728cb418db3e23da3321da57c3ae56`; merge commit dan `master` saat ini `6be5f167cda8d2ac9b51fbb7960b2b5b68d4e21e`. Lihat [PR #9](https://github.com/rachmat-japasima/alulum-ai-chatbot/pull/9).
- **Hosted CI run `47813320047`** lulus 11/11 job: identity/audit gate 45 scenario (0 gagal, 0 skip), Playwright phase 1 satu test, restart Next.js terkontrol, dan phase 2 dua test. Lihat [run 47813320047](https://github.com/rachmat-japasima/alulum-ai-chatbot/actions/runs/47813320047).
- **Final Lens verdict pada exact head** tidak menemukan BLOCKER atau HIGH. Residual MINOR/LOW tercantum di [risk register R-07](MVP-RISK-REGISTER.md).
- **Auth dan browser gate** membuktikan login, MFA, invitation, recovery, session, BFF isolation, SSE, rate limit, dan Go RBAC; arsitektur Better Auth R1 diterima owner event `e5463`. Acceptance browser lokal penuh tetap `UNVERIFIED`; bukti deterministik lokal/CI (A38, K8 mock, deterministic WAHA/admin/embedding) dicatat terpisah.
- **Runtime deterministik** membuktikan streaming, idempotency, lease, recovery, dan migrasi. Tidak ada panggilan provider DeepSeek nyata.

## Defect dan risiko terbuka

- **Lens MINOR/LOW:** kemungkinan 500 pada orphaned authenticated session saat actor resolution; audit event belum ada untuk refused recovery; atribusi belum lengkap untuk successful sign-in dan TOTP; `skip_count` hardcoded di ringkasan identity gate.
- **Security residual:** ketergantungan retensi `BETTER_AUTH_SECRET(S)` untuk verifikasi legacy; bukan auth bypass atau eskalasi RBAC.
- **`PR9-R7-1`/R-01 INCOMPLETE (evidence pending):** inventaris metadata-only Rig 2026-12-26 berstatus PARTIAL tanpa pembacaan isi data; owner event `e5463` menyetujui Opsi A forensic clone read-only; R-01 tetap terbuka sampai evidence Opsi A atau exception tertulis D9 tersedia.
- **Documentation drift:** dokumen delivery di file ini sudah direkonsiliasi WS8 2026-12-26 (deterministic vs live dipisah); sisa drift di `services/api/README.md` (auth/migration/worker), `docs/delivery/LOCAL-DEVELOPMENT-GUIDE.md`, `deployments/compose/README.md`, root `README.md`, ADR-008/security docs, dan wording OpenAPI `(proposal)` dimiliki Anvil/Rig/Atlas. Gate 6 menunggu semua drift selesai.
- **Kapabilitas produk (status saat ini):** conversation UI, human takeover/return-to-AI, WAHA deterministik, admin read surfaces (users/roles/assignments, audit, monitoring snapshot), dan implementasi gelap Gate 3A sudah merged serta deterministic locally/CI verified (CI run `51771780689`; push CI `51853926210`). Belum terverifikasi live: WAHA session/nomor/ACK/reconnect, LLM provider live end-to-end, email produksi, production monitoring/alerting/backup/restore, rehearsal migration 000016 pada data produksi, bukti browser/a11y admin di repo/CI, dan WebKit. Gate 6 **NOT APPROVED**.
- Detail lengkap: [risk register](MVP-RISK-REGISTER.md).

## Dependency aktif

| Dependency | Menahan | Owner | Status |
|---|---|---|---|
| Local core stack dan idempotent seed (DLV-01) | Acceptance deterministic lokal, B, C, D, E | Rig | `LOCALLY VERIFIED` (A38 `fd52ab7`/`055e71c`; CI run `51771780689`) |
| Conversation + takeover/admin/monitoring deterministik | DLV-02/08/09, acceptance D/E | Forge + Anvil | merged PR #17 (`9e259ba`) dan PR #27 (`b72676f`); deterministic `LOCALLY VERIFIED` (CI run `51771780689`) |
| Kredensial provider live dan budget | DLV-05, live LLM/email smoke | Owner | `UNVERIFIED` / belum diputuskan (D7) |
| Instance WAHA live dan nomor WhatsApp resmi | Live WAHA smoke dan takeover end-to-end | Owner | `UNVERIFIED` / belum diputuskan (D7) |
| Gate 3A embedding gelap dan aktivasi produksi | DLV-06; hybrid/cutover | Anvil + owner | `IMPLEMENTED` gelap merged (`KNOWLEDGE_EMBEDDING_ENABLED=false`, FTS-only); deterministic acceptance CI run `51771780689`; aktivasi produksi/cutover owner checkpoint terpisah |
| Panduan local development | DLV-01 | Rig | dimiliki Rig (drift README/guide masih ditangani Anvil/Rig) |
| Gate 6 approval | Deploy/production readiness | Owner | **NOT APPROVED** — menunggu record owner di [GATE-6-APPROVAL-RECORD.md](GATE-6-APPROVAL-RECORD.md); WS1–WS8 prerequisites |

## Keputusan owner yang tercatat

- Merge PR #9 dan baseline arsitektur disetujui; merge berada di `6be5f167`.
- Delivery local-first; production eksplisit di luar lingkup.
- Human takeover dan return-to-AI termasuk scope MVP (D-03; teks PRD/roadmap diperbarui 2026-12-26); unified multi-channel inbox tetap di luar scope.
- Gate 3A: implementasi gelap merged dengan `KNOWLEDGE_EMBEDDING_ENABLED=false`/FTS-only; aktivasi produksi/cutover owner checkpoint terpisah.
- Owner event `e5439` pada #382: D1–D11 disetujui ("Setujui D1-D11, mulai non-deploy"); bukan approval Gate 6.
- Owner event `e5463`: ADR-008 Accept R1 dan R-01 Opsi A forensic clone read-only; R-01 tetap terbuka sampai evidence.
- Owner event `e5194` pada item #379: Gate 3 addendum assignees endpoint disetujui; konflik PR #27 vs PR #29 selesai.
- Kredensial provider live, WAHA live, email produksi, dan live smoke/waiver (D7) menunggu keputusan owner.
- Rincian: [decision log](MVP-DECISION-LOG.md). Gate 6 tetap **NOT APPROVED**.

## Milestone berikutnya

**Tidak ada milestone produk baru yang dipilih di sini tanpa arahan owner.** PR #27 merged di `b72676f` (migration 000016, takeover/admin/monitoring, WAHA deterministik, Gate 3A embedding gelap) dan PR #31 merged di `c9f85a67`; deterministic acceptance lulus CI run `51771780689` dan push CI `51853926210`. Pekerjaan berikutnya yang memerlukan owner: keputusan D7 (bounded live smoke WAHA/LLM/email atau waiver tertulis), WS2 backup/restore, WS5 observability/alerting, rehearsal migrasi 000016 pada data produksi, bukti browser/a11y admin/CI, evidence R-01 Opsi A, dan approval Gate 6.

## Batas klaim

Tidak ada klaim production readiness, live provider/WAHA/email, production backup/monitoring, acceptance `ACCEPTED`, atau approval Gate 6 di luar yang tercatat. Semua approval tercatat di [decision log](MVP-DECISION-LOG.md); Gate 6 tetap **NOT APPROVED**. CI hijau/bukti deterministik bukan acceptance produk atau approval Gate 6.
