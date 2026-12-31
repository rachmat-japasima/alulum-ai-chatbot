# 10 — Security Baseline

## 1. Security principles

- Deny by default.
- Least privilege.
- Server-side authorization.
- Defense in depth.
- Secrets outside source control.
- Audit sensitive actions.
- Treat user content and documents as untrusted input.

## 2. Identity and access

- Authentication dilakukan melalui mekanisme yang dipilih untuk Go API.
- Semua endpoint privat memerlukan identity yang tervalidasi.
- Authorization memeriksa permission dan scope.
- Perubahan role/scope memerlukan audit.
- Session/token expiration dan revocation policy mengikuti ADR-008 R2 dan konfigurasi deployment. Kebijakan sesi browser (Revision R2): idle 60 menit dan absolute 8 jam, tanpa refresh; JWT Go maksimal 60 detik. Kebijakan lama (owner event `e5510`, 2026-12-26: idle 30 menit; commit `51cee0b1bf21d32a040bdd57aa06d98badf456d0` via PR #39, merge `931aac3`, sync head `07f0698`) tetap tercatat sebagai riwayat R1.

Arsitektur yang diterima (ADR-008 Revision R2, owner decision 2026-12-31; R1 owner event `e5463`, 2026-12-26): Better Auth berjalan di dalam Next.js sebagai pemilik sesi browser dan BFF same-origin; BFF menerbitkan JWT jangka pendek server-side; Go memverifikasi JWT melalui JWKS dan tetap menjadi satu-satunya otoritas authorization/RBAC berdasarkan data PostgreSQL. MFA TOTP wajib untuk `super_admin`/`administrator` aktif dan opsional untuk `authorized_staff`; Go menegakkan kebijakan role-aware yang sama pada pending onboarding. Lihat [ADR-008](adr/ADR-008-authentication-strategy.md) dan [usulan R1](adr/ADR-008-PRODUCTION-AUTHENTICATION-PROPOSAL.md).

Prasyarat deployment produksi tetap eksplisit dan belum terverifikasi live: TLS/ingress, injeksi dan rotasi secret, verifikasi serta pengiriman email produksi, backup/pemulihan, retensi audit, dan kepemilikan operasional/alert. Implementasi yang sudah di-merge bukan bukti deployment produksi siap.

## 3. Service-to-service security

- ADK runtime tidak public-facing.
- Go memanggil ADK melalui private Docker network.
- Gunakan service credential atau mTLS jika kebutuhan meningkat.
- Batasi tool access.
- Validasi payload dan ukuran request.
- Terapkan timeout, rate limit, dan cancellation.
- Jangan menyertakan secret yang tidak diperlukan dalam agent context.

## 4. Data protection

- TLS untuk public traffic.
- Database dan Redis tidak diekspos ke internet.
- Enkripsi backup.
- Masking/redaction PII pada logs.
- Batasi retensi pesan dan file.
- Secret provider disimpan dengan aman.
- R2 bucket policy mengikuti kebutuhan public/private access.

## 5. Prompt injection

- Dokumen dan pesan pengguna adalah untrusted content.
- Retrieval content tidak boleh mengubah system instructions.
- Tool menggunakan allowlist.
- Agent tidak boleh mengakses filesystem, database, atau network bebas.
- Tool output divalidasi sebelum digunakan.
- Data antar education unit difilter oleh Go, bukan hanya prompt.

## 6. WhatsApp security

- Validasi webhook.
- Deduplicate events.
- Lindungi WAHA dashboard dan API.
- Rotasi token.
- Batasi network exposure.
- Jangan mengirim credential dalam log.

## 7. Audit events

Minimal audit:
- Login/security events.
- Role/permission/scope changes.
- Document upload, review, publish, archive.
- Provider configuration changes.
- Manual conversation actions.
- Data export dan akses sensitif.
- Agent tool calls yang melakukan perubahan data.

## 8. Incident readiness

- Backup dan restore procedure.
- Secret rotation procedure.
- Dependency vulnerability scanning.
- Container image updates.
- Access revocation.
- Incident log dan owner escalation.
