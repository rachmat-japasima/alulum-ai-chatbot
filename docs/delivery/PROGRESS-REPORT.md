# Progress Report Delivery MVP

Laporan status ringkas untuk baseline delivery MVP lokal. Angka resmi dan definisi status ada di [matriks](MVP-FEATURE-COMPLETION-MATRIX.md); urutan pekerjaan ada di [roadmap](MVP-DELIVERY-ROADMAP.md).

- Baseline: `6be5f167cda8d2ac9b51fbb7960b2b5b68d4e21e` (merge PR #9)
- Tanggal laporan: 2026-12-07; pembaruan DLV-02/DLV-03: 2026-12-15; rekonsiliasi WS8 Gate 6: 2026-12-26
- Skor historis (baseline 2026-12-07): **54.20 / 100 ≈ 54%** mengikuti [matriks](MVP-FEATURE-COMPLETION-MATRIX.md). Skor ini tidak dihitung ulang pada 2026-12-26 dan bukan skor resmi saat ini; tidak ada skor numerik baru tanpa approval owner. Angka **35.20 / 100 ≈ 35%** adalah baseline historis lebih awal.
- Provenance historis: arsip lokal Orca (non-repo) `baseline-evidence.md` dan `alulum-milestone0-acceptance-trace.md` tidak dijadikan bukti tunggal; rekonsiliasi 2026-12-26 merujuk repo, CI run `51771780689` (PR #27 pada `b72676f`), push CI `51853926210` (master `c9f85a67`), dan audit WS8 2026-12-26 SHA-256 `537e748366b9f6c81e08c598f0e3278f6b0460bcdbda8f48549f5a325083e22e` (artefak audit lokal non-repo).
- Gate 6: **NOT APPROVED** — lihat [GATE-6-APPROVAL-RECORD.md](GATE-6-APPROVAL-RECORD.md).
- Status rekonsiliasi: owner event `e5439` (D1–D11), `e5463` (ADR-008 R1, R-01 Opsi A historis/disuperseded D-13/e5510), `e5194` (Gate 3 assignees item #379), `e5508` (Gate 3A hybrid diparkir/FTS-only), `e5510` (sesi absolut 8 jam, kode `51cee0b` merged via PR #39 `931aac3`; R-01 fresh production store + D9 exception); detail di [decision log](MVP-DECISION-LOG.md).

## Milestone 0 yang sudah terbukti

- **PR #9 merged** pada exact reviewed head `54cd49422d728cb418db3e23da3321da57c3ae56`; merge commit dan `master` saat ini `6be5f167cda8d2ac9b51fbb7960b2b5b68d4e21e`. Lihat [PR #9](https://github.com/rachmat-japasima/alulum-ai-chatbot/pull/9).
- **Hosted CI run `47813320047`** lulus 11/11 job: identity/audit gate 45 scenario (0 gagal, 0 skip), Playwright phase 1 satu test, restart Next.js terkontrol, dan phase 2 dua test. Lihat [run 47813320047](https://github.com/rachmat-japasima/alulum-ai-chatbot/actions/runs/47813320047).
- **Final Lens verdict pada exact head** tidak menemukan BLOCKER atau HIGH. Residual MINOR/LOW tercantum di [risk register R-07](MVP-RISK-REGISTER.md).
- **Auth dan browser gate** membuktikan login, MFA, invitation, recovery, session, BFF isolation, SSE, rate limit, dan Go RBAC; arsitektur Better Auth R1 diterima owner event `e5463`; sesi absolut 8 jam tanpa refresh + idle 30 menit dipilih owner `e5510` (kode `51cee0b` sudah merged via PR #39 `931aac3`; 12 jam bukan perilaku aktif). Acceptance browser lokal penuh tetap `UNVERIFIED`; bukti deterministik lokal/CI (A38, K8 mock, deterministic WAHA/admin) dicatat terpisah.
- **Runtime deterministik** membuktikan streaming, idempotency, lease, recovery, dan migrasi. Tidak ada panggilan provider DeepSeek nyata.

## Defect dan risiko terbuka

- **Lens MINOR/LOW:** kemungkinan 500 pada orphaned authenticated session saat actor resolution; audit event belum ada untuk refused recovery; atribusi belum lengkap untuk successful sign-in dan TOTP; `skip_count` hardcoded di ringkasan identity gate.
- **Security residual:** ketergantungan retensi `BETTER_AUTH_SECRET(S)` untuk verifikasi legacy; bukan auth bypass atau eskalasi RBAC.
- **R-01 ditutup di bawah D9 written owner exception (`e5510`):** database/volume produksi Gate 6 diprovisioning baru kosong tanpa reuse/import store lokal/legacy; owner menerima residual risk production store belum diinspeksi dan limitasi agentdata transient sidecar; WS2 backup/restore tetap wajib. Owner-host capture 2026-12-26 14:57:50–14:58:44 WIB (private machine-local provenance; bukan inspeksi produksi) memverifikasi migration max 15 dirty=false, auth schema ada, 0 recovery/outbox/break-glass-versionless audit/interrupted-NULL-mismatch binding/identity-ownership mismatch, 1 bootstrap ownership konsisten; agentdata SQLite self-contained (`agent_runtime_runs` 0) satu transient sidecar 8,344 byte absent; knowledgedata 4 non-SQLite files/13 dirs/3,262,133 B; `pr27mon-pg-634568` untouched/running.
- **Documentation drift (R-10) sebagian besar sudah merged:** perbaikan terverifikasi yang sudah masuk master — Anvil WS4 `629cc3b4e948f00a8086e1699ad24ddbb457d2d0`, Anvil WS8 `ce000e38eec4031851f0d551b9e79465a8a3450e` (PR #33 `d92b33c`), Rig WS4 `ab1c5378f82af49f8dcff675b8bf9d2715babc67`, Rig WS8 `80cc66a5565aabcfb695bfbbea7ce9bf29d5a21e` (PR #36 `24492e2`), dan sesi 8 jam `51cee0b1bf21d32a040bdd57aa06d98badf456d0` (PR #39 `931aac3`). Tersisa belum merged: Forge WS8 delivery `18f88eca81f91155b7af0d8da679ba5d1c861f11` + R2 `611291ec5b980d938870652e4b0a8a51f93efd96` (PR #40), menunggu final Gate 5 batch 2. Bukan approval Gate 6.
- **Kapabilitas produk (status saat ini):** conversation UI, human takeover/return-to-AI, WAHA deterministik, admin read surfaces (users/roles/assignments, audit, monitoring snapshot), dan kode gelap Gate 3A PR #25/#26 merged disabled serta deterministic locally/CI historically verified (CI run `51771780689`; push CI `51853926210`). Gate 3A hybrid/evaluasi diparkir owner `e5508`, tanpa provider call lebih lanjut, final 62-row test tidak dijalankan, hybrid riset masa depan terpisah (bukan PASS teknis). R-01 ditutup di bawah D9 exception `e5510`; sesi absolut 8 jam `51cee0b` sudah merged via PR #39 (`931aac3`); kode WS4–WS7 (health, metrics/auth `92eac00`, dead-letter CLI, production Compose/alert/backup/rehearsal, admin browser spec) sudah merged via PR #32/#34–#38. Belum terverifikasi live: WAHA session/nomor/ACK/reconnect, LLM provider live end-to-end, email produksi, production monitoring/alerting/backup/restore, rehearsal migration 000016 pada data produksi, bukti browser/a11y admin di repo/CI, dan WebKit. Gate 6 **NOT APPROVED**.
- Detail lengkap: [risk register](MVP-RISK-REGISTER.md).

## Dependency aktif

| Dependency | Menahan | Owner | Status |
|---|---|---|---|
| Local core stack dan idempotent seed (DLV-01) | Acceptance deterministic lokal, B, C, D, E | Rig | `LOCALLY VERIFIED` (A38 `fd52ab7`/`055e71c`; CI run `51771780689`) |
| Conversation + takeover/admin/monitoring deterministik | DLV-02/08/09, acceptance D/E | Forge + Anvil | merged PR #17 (`9e259ba`) dan PR #27 (`b72676f`); deterministic `LOCALLY VERIFIED` (CI run `51771780689`) |
| Kredensial provider live dan budget | DLV-05, live LLM/email smoke | Owner | `UNVERIFIED` / belum diputuskan (D7) |
| Instance WAHA live dan nomor WhatsApp resmi | Live WAHA smoke dan takeover end-to-end | Owner | `UNVERIFIED` / belum diputuskan (D7) |
| Gate 3A hybrid/evaluasi (diparkir) + FTS-only Gate 6 scope | DLV-06; hybrid riset masa depan | Anvil + owner | `IMPLEMENTED` kode gelap PR #25/#26 merged disabled (`KNOWLEDGE_EMBEDDING_ENABLED=false`, FTS-only); deterministic acceptance historis CI run `51771780689`; hybrid/evaluasi diparkir owner `e5508`, tanpa provider call lebih lanjut, final 62-row test tidak dijalankan, bukan PASS teknis |
| R-01 legacy persistent data | Production store Gate 6 / WS2 | Owner + Atlas + Rig | **Ditutup — D9 written owner exception `e5510`:** production DB/volumes fresh empty tanpa reuse/import lokal/legacy; residual risk production store uninspected + agentdata transient sidecar limitation diterima; WS2 backup/restore mandatory; owner-host capture 2026-12-26 14:57:50–14:58:44 WIB (bukan inspeksi produksi) |
| Browser session absolut 8 jam R1 | Auth/session acceptance | Forge | Owner `e5510`: 8 jam tanpa refresh + idle 30 menit; kode `51cee0b1bf21d32a040bdd57aa06d98badf456d0` sudah merged via PR #39 (`931aac3`, sync head `07f0698`); 12 jam bukan perilaku aktif |
| Panduan local development | DLV-01 | Rig | dimiliki Rig; drift README/guide Rig WS8 `80cc66a` sudah merged via PR #36 (`24492e2`); Anvil WS8 `ce000e3` (PR #33 `d92b33c`) sudah merged |
| Gate 6 approval | Deploy/production readiness | Owner | **NOT APPROVED** — menunggu record owner di [GATE-6-APPROVAL-RECORD.md](GATE-6-APPROVAL-RECORD.md); WS1–WS8 prerequisites |

## Keputusan owner yang tercatat

- Merge PR #9 dan baseline arsitektur disetujui; merge berada di `6be5f167`.
- Delivery local-first; production eksplisit di luar lingkup.
- Human takeover dan return-to-AI termasuk scope MVP (D-03; teks PRD/roadmap diperbarui 2026-12-26); unified multi-channel inbox tetap di luar scope.
- Gate 3A: kode gelap PR #25/#26 merged disabled dengan `KNOWLEDGE_EMBEDDING_ENABLED=false`/FTS-only; hybrid/evaluasi diparkir owner event `e5508` tanpa provider call lebih lanjut, final 62-row test tidak dijalankan, hybrid riset masa depan terpisah (bukan PASS teknis).
- Owner event `e5439` pada #382: D1–D11 disetujui ("Setujui D1-D11, mulai non-deploy"); bukan approval Gate 6.
- Owner event `e5463`: ADR-008 Accept R1 dan R-01 Opsi A forensic clone read-only (R-01 Opsi A historis, disuperseded `e5510`).
- Owner event `e5194` pada item #379: Gate 3 addendum assignees endpoint disetujui; konflik PR #27 vs PR #29 selesai.
- Owner event `e5508` pada item #360: "Park hybrid, lanjut FTS-only"; Gate 3A hybrid/evaluasi dihentikan tanpa provider call lebih lanjut; D8 FTS-only Gate 6 scope berlaku; final 62-row test tidak dijalankan; bukan PASS teknis.
- Owner event `e5510` pada item #392: "Ubah kode ke R1 8 jam" (sesi absolut 8 jam tanpa refresh + idle 30 menit; kode `51cee0b1bf21d32a040bdd57aa06d98badf456d0` sudah merged via PR #39 `931aac3`) dan "Fresh production store + D9 exception" untuk R-01 (production DB/volumes fresh empty, residual risk diterima, WS2 backup/restore mandatory).
- Kredensial provider live, WAHA live, email produksi, dan live smoke/waiver (D7) menunggu keputusan owner.
- Rincian: [decision log](MVP-DECISION-LOG.md). Gate 6 tetap **NOT APPROVED**.

## Milestone berikutnya

**Tidak ada milestone produk baru yang dipilih di sini tanpa arahan owner.** PR #27 merged di `b72676f` (migration 000016, takeover/admin/monitoring, WAHA deterministik, kode gelap Gate 3A) dan PR #31 merged di `c9f85a67`; deterministic acceptance lulus CI run `51771780689` dan push CI `51853926210`. Gate 3A hybrid/evaluasi diparkir (`e5508`); R-01 ditutup di bawah D9 exception (`e5510`, WS2 backup/restore tetap mandatory); sesi absolut 8 jam `51cee0b` sudah merged via PR #39 (`931aac3`), dan PR #32/#33/#34–#39 sudah merged (termasuk fix `92eac00` Prometheus API/ADK metrics scrape bearer auth N1; PR #33 `d92b33c`, head `9e3e928`, sync `46b948d`, F4 `4dca6c1`); PR #40 masih belum merged — menunggu final Gate 5 batch 2. Pekerjaan berikutnya yang memerlukan owner: keputusan D7 (bounded live smoke WAHA/LLM/email atau waiver tertulis), WS2 backup/restore, WS5 observability/alerting, rehearsal migrasi 000016 pada data produksi, bukti browser/a11y admin/CI, dan approval Gate 6.

## Batas klaim

Tidak ada klaim production readiness, live provider/WAHA/email, production backup/monitoring, acceptance `ACCEPTED`, atau approval Gate 6 di luar yang tercatat. Semua approval tercatat di [decision log](MVP-DECISION-LOG.md); Gate 6 tetap **NOT APPROVED**. CI hijau/bukti deterministik bukan acceptance produk atau approval Gate 6. R-01 ditutup di bawah D9 written owner exception (`e5510`) dengan residual risk diterima; Gate 3A hybrid/evaluasi diparkir (`e5508`) dan bukan PASS teknis; sesi absolut 8 jam `51cee0b` sudah merged via PR #39 (`931aac3`); PR #33 sudah merged via `d92b33c`, PR #40 tetap belum merged (final Gate 5 batch 2).
