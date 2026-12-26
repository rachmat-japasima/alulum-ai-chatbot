# ADR-008 — Authentication Strategy

- Status: Accepted — Revision R1, owner event `e5463` (2026-12-26)
- Date: 2026-12-03
- Decision: Better Auth hosted in the Next.js BFF; server-issued short-lived JWT verified by Go via JWKS; mandatory TOTP MFA for privileged staff; Go remains the sole authorization authority.
- Final browser session policy (owner event `e5510`, 2026-12-26): 30-minute idle and 8-hour absolute lifetime, no refresh. The 8-hour policy commit `51cee0b1bf21d32a040bdd57aa06d98badf456d0` is merged via PR #39 (merge `931aac3`; sync head `07f0698`).
- Proposal and disposition: [ADR-008 Production Authentication Proposal](ADR-008-PRODUCTION-AUTHENTICATION-PROPOSAL.md)
- Accepted via owner event `e5463` (2026-12-26). Acceptance is an architecture decision, not production deployment or live verification.

## Context

PRD awal mempertimbangkan Better Auth, tetapi Go kini menjadi pemilik public API dan authorization. Integrasi auth perlu dipilih berdasarkan kompatibilitas dan ownership yang jelas.

## Options to evaluate

1. Go-owned authentication dengan session/JWT.
2. Dedicated identity provider dengan OIDC.
3. Better Auth pada layer TypeScript dengan token validation yang jelas di Go.

## Decision criteria

- Secure password/session handling.
- Refresh token rotation dan revocation.
- Go middleware compatibility.
- RBAC integration.
- Admin invitation/password reset.
- Auditability.
- Operational complexity.
- Long-term portability.

## Rule

Aturan historis (sebelum keputusan 2026-12-26): jangan mulai implementasi auth production sebelum keputusan ini ditetapkan. Keputusan kini ditetapkan melalui owner event `e5463` (Revision R1). Authorization dan scope enforcement tetap dilakukan di Go; prasyarat deployment produksi (TLS/ingress, injeksi dan rotasi secret, verifikasi email produksi, backup/pemulihan, kepemilikan operasional) tetap harus dipenuhi dan belum terverifikasi live.
