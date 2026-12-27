# Gate 6 Approval Record — Template

- Status: **NOT APPROVED — TEMPLATE**
- Gate 6: **CLOSED / NOT APPROVED**
- Item: 392 (parent #382), WS8 Gate 6 documentation/governance reconciliation
- Repository: `rachmat-japasima/alulum-ai-chatbot`
- Template date: 2026-12-26
- Template source: audit WS8 Gate 6 2026-12-26 (artefak lokal non-repo, SHA-256 `537e748366b9f6c81e08c598f0e3278f6b0460bcdbda8f48549f5a325083e22e`, section 5)
- Owner-only checkpoint: merge, CI green, dan review Ready bukan approval Gate 6. Hanya blok keputusan owner yang diisi yang dapat mengubah status Gate 6.

## Keputusan owner yang sudah tercatat (bukan approval Gate 6)

| Keputusan | Owner event | Cakupan tercatat |
|---|---|---|
| D1–D11 | `e5439` pada #382 ("Setujui D1-D11, mulai non-deploy") | Persetujuan arah rencana dan pekerjaan non-deploy; Gate 6 tetap NOT APPROVED; live smoke/waiver (D7) dan record ini tetap diperlukan |
| ADR-008 Accept R1 | `e5463` | Arsitektur Better Auth R1 (Next.js BFF, Go authorization via JWT/JWKS, TOTP MFA wajib); deployment produksi live belum diverifikasi |
| R-01 Opsi A | `e5463` | **Historis/disuperseded oleh `e5510` R-01 fresh production store + D9 exception**; forensic clone read-only tidak menjadi dasar penutupan R-01 |
| Gate 3 addendum assignees | `e5194` pada item #379 | `GET /api/v1/admin/conversations/assignees` Gate 3-approved; konflik PR #27 vs PR #29 selesai |
| Gate 3A hybrid diparkir | `e5508` pada item #360 | "Park hybrid, lanjut FTS-only": hybrid/evaluasi dihentikan tanpa provider call lebih lanjut; `KNOWLEDGE_EMBEDDING_ENABLED=false` dan D8 FTS-only Gate 6 scope tetap; kode gelap PR #25/#26 merged disabled; final 62-row test tidak dijalankan; hybrid riset masa depan terpisah; bukan PASS teknis |
| Sesi absolut 8 jam R1 | `e5510` pada item #392 | "Ubah kode ke R1 8 jam": absolute browser session 8 jam tanpa refresh, idle 30 menit tetap; kode `51cee0b1bf21d32a040bdd57aa06d98badf456d0` sudah merged via PR #39 (`931aac3`, sync head `07f0698`); dokumen tidak mengklaim 12 jam aktif |
| R-01 fresh production store + D9 exception | `e5510` pada item #392 | Written owner exception: database/volume produksi Gate 6 diprovisioning baru kosong tanpa reuse/import store lokal/legacy; residual risk production store belum diinspeksi dan limitasi agentdata transient sidecar diterima; WS2 backup/restore tetap wajib; R-01 ditutup di bawah D9 exception |
| Gate 6 | — | **NOT APPROVED**; blok keputusan owner belum diisi |

## 1. Identitas record

- Record ID: `[isi saat approval]`
- Dibuat (UTC / Asia/Jakarta): `[isi]`
- Versi template: 1 (2026-12-26)
- Supersedes: `[none / record lain]`

## 2. Blok keputusan owner (hanya owner yang mengisi)

- Owner/identitas: `[isi]`
- Keputusan: `[APPROVE | APPROVE WITH WAIVERS | REJECT]`
- Referensi owner event/pesan: `[isi]`
- Timestamp: `[isi]`
- Pernyataan eksplisit: "Gate 4/5 merge, CI green, dan review Ready bukan approval Gate 6."
- Status Gate 6 hanya berubah setelah blok ini terisi.

## 3. Kandidat exact

- Commit SHA: `[isi]`
- Tree SHA / merged master SHA: `[isi]`
- Branch/PR: `[isi]`
- Image digest per service (web, api, agent-runtime, knowledge-worker, embedding worker, whatsapp-worker): `[isi]`
- Migration version: `[16 saat template dibuat; verifikasi di kandidat]`
- OpenAPI/contracts version: `[0.6.0 saat template dibuat; verifikasi di kandidat]`
- Config/env schema reference: `[isi]`
- Defaults terkonfirmasi: `KNOWLEDGE_EMBEDDING_ENABLED=false`, `KNOWLEDGE_EMBEDDING_EVAL_LIVE=false`, tanpa seed produksi.

## 4. Scope

- In scope: `[mis. human takeover/return-to-AI, admin read surfaces, WAHA inbound/outbound deterministik + harness, monitoring snapshot, auth/MFA]`
- Out of scope: `[mis. R2 adapter, OCR, Gate 3A hybrid/evaluasi (diparkir e5508; FTS-only), multi-agent, unified multi-channel inbox, Kubernetes]`

## 5. Keputusan D1–D11

| ID | Keputusan owner | Tanggal/ref | Catatan/deviasi |
|---|---|---|---|
| D1 | `[isi]` | `[isi]` | `[isi]` |
| D2 | `[isi]` | `[isi]` | `[isi]` |
| D3 | `[isi]` | `[isi]` | `[isi]` |
| D4 | `[isi]` | `[isi]` | `[isi]` |
| D5 | `[isi]` | `[isi]` | `[isi]` |
| D6 | `[isi]` | `[isi]` | `[isi]` |
| D7 | `[isi]` | `[isi]` | `[isi]` |
| D8 | `[isi]` | `[isi]` | `[isi]` |
| D9 | `[isi]` | `[isi]` | `[isi]` |
| D10 | `[isi]` | `[isi]` | `[isi]` |
| D11 | `[isi]` | `[isi]` | `[isi]` |

Catatan update owner 2026-12-26: `e5508` (item #360) memarkir Gate 3A hybrid/evaluasi dan mempertahankan D8 FTS-only (`KNOWLEDGE_EMBEDDING_ENABLED=false`, tanpa provider call lebih lanjut, final 62-row test tidak dijalankan; bukan PASS teknis). `e5510` (item #392) memilih ADR-008 R1 sesi absolut 8 jam tanpa refresh + idle 30 menit (kode `51cee0b` sudah merged via PR #39 `931aac3`) dan R-01 fresh production store + D9 written owner exception.

## 6. Waiver

| Area | Rationale | Residual risk | Gate 6 scope limitation | Expiry/conditions |
|---|---|---|---|---|
| R-01 legacy persistent data — D9 written owner exception (`e5510`) | Fresh production DB/volumes diprovisioning kosong; tidak ada reuse/import store lokal/legacy | Production store belum diinspeksi; agentdata transient sidecar limitation diterima owner | Hanya store produksi fresh/empty; store lokal/legacy tidak diimpor | WS2 backup/restore tetap mandatory; Gate 6 approval tetap diperlukan |
| `[isi]` | `[isi]` | `[isi]` | `[isi]` | `[isi]` |

## 7. Evidence package (deterministic vs live)

- WS0 deterministic evidence at exact candidate: `[path/hash/run]`
- CI run link + jobs: `[isi]`
- Local browser/a11y evidence (browser/version, viewport, axe, WebKit gap): `[isi]`
- Migration rehearsal (up/down/up, 000016, produksi-like backup): `[isi]`
- Backup/restore drill evidence: `[isi]`
- Monitoring/alert test + dead-letter/requeue tooling evidence: `[isi]`
- Secret-log scan / no-live-call attestation: `[isi]`
- Live smoke evidence (hanya bila D7 approved; else "none — waiver #"): `[isi]`
- R-01 D9 exception evidence: owner event `e5510` (item #392) + owner-host capture 2026-12-26 14:57:50–14:58:44 WIB (private machine-local provenance, bukan file repo dan bukan inspeksi produksi): app DB migration max 15 dirty=false; auth schema ada; 0 auth_recovery_actions/recovery outbox/break-glass-versionless recovery audit/interrupted-NULL-mismatch recovery bindings/identity-ownership mismatch; 1 consistent bootstrap ownership; agentdata SQLite self-contained (`agent_runtime_runs` 0) dengan satu 8,344-byte transient sidecar absent; knowledgedata 4 non-SQLite files/13 dirs/3,262,133 B; `pr27mon-pg-634568` untouched/running.
- Sesi absolut 8 jam R1 evidence: owner event `e5510`; kode `51cee0b1bf21d32a040bdd57aa06d98badf456d0` sudah merged via PR #39 (`931aac3`, sync head `07f0698`); test lokal 11/11 fokus + 187/187 npm test, lint/typecheck/build lulus.
- Gate 3A parked evidence: owner event `e5508` (item #360); mode FTS-only tanpa provider call lebih lanjut; final 62-row test tidak dijalankan; bukan PASS teknis.
- Referensi baseline saat ini (bukan approval): CI run `51771780689` pada `b72676f`; push CI `51853926210` pada `c9f85a67`; audit WS8 2026-12-26 §3/§4.
- Status merge pasca-sync master 2026-12-27 (master `d92b33c`; sebelumnya `24492e2`): PR #32 (`d06ac91`), PR #34 (`817212a`), PR #35 (`9762155`, termasuk fix `92eac00` Prometheus API/ADK metrics scrape bearer auth N1), PR #36 (`24492e2`), PR #37 (`e7cef89`), PR #38 (`bf70eb1`), PR #39 (`931aac3`), dan PR #33 (`d92b33c5d1951fc03e6c3d45aabca61d092d9c58`, head `9e3e928`, sync `46b948d`, F4 `4dca6c1`) sudah merged. PR #40 masih belum merged (menunggu final Gate 5 batch 2). Merge/CI bukan approval Gate 6; status tetap **NOT APPROVED — TEMPLATE**.

## 8. Residual risks / unknowns accepted

- `[isi; mis. local-only browser evidence/WebKit gap, 000016 down guard, monitoring 503 precedence D11, single-org monitoring, session_id policy, single-host ADK SQLite, RTO/RPO]`
- R-01 residual risk diterima owner di bawah D9 exception (`e5510`): production store belum diinspeksi dan limitasi agentdata transient sidecar; WS2 backup/restore tetap mandatory; production store harus fresh/empty tanpa reuse/import lokal/legacy.
- Sesi absolut 8 jam R1 (`e5510`): kode `51cee0b` sudah merged via PR #39 (`931aac3`, sync head `07f0698`); verifikasi acceptance live/production tetap belum; idle 30 menit tetap kontrol tambahan.
- Gate 3A hybrid/evaluasi diparkir (`e5508`): FTS-only scope, tanpa provider call lebih lanjut, final 62-row test tidak dijalankan; hilir riset terpisah, bukan PASS teknis.

## 9. Prasyarat operasional terkonfirmasi

- `[produksi Compose/manifest, reverse proxy/TLS/DNS/firewall, secret injection, registry/digest pin, deploy/rollback workflow, separate private R2 backup bucket/prefix encryption/remote checksum verification/30-day retention, alert channel + on-call, maintenance window, stop conditions]`

## 10. Rencana rollback

- Previous image digests: `[isi]`
- Database restore path: `[isi]`
- Forward-fix/restore policy setelah data takeover ada: `[isi]`
- Owner/operator pemicu rollback & channel komunikasi: `[isi]`

## 11. Live smoke checklist (hanya bila approved dan bounded)

- WAHA session/nomor/reconnect/keep-alive/idle: `[isi]`
- LLM grounded/refusal/error/cost cap: `[isi]`
- Email delivery/retry: `[isi]`
- Allowlisted recipient, time window, secret/content log prohibition, stop/rollback condition: `[isi]`

## 12. Post-deploy verification & retention

- Health/JWKS/MFA/admin/queue/log-scan checks: `[isi]`
- Lokasi evidence & tanggal close: `[isi]`

## 13. Links

- Audit WS8 2026-12-26; [MVP-DECISION-LOG.md](MVP-DECISION-LOG.md); [MVP-RISK-REGISTER.md](MVP-RISK-REGISTER.md); [MVP-FEATURE-COMPLETION-MATRIX.md](MVP-FEATURE-COMPLETION-MATRIX.md); laporan WS0/WS1–WS7.
- Tidak ada klaim `ACCEPTED` atau "Gate 6 approved" di repo sebelum blok owner §2 terisi.
