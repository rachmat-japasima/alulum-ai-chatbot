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
- Session/token expiration dan revocation policy harus ditentukan.

**OPEN:** PRD awal pernah mempertimbangkan Better Auth. Karena Go menjadi pemilik API dan authorization, finalisasi mekanisme auth perlu prototype. Jangan mengasumsikan Better Auth otomatis menjadi auth server Go tanpa desain integrasi yang jelas.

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
