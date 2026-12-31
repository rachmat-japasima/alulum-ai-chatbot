# ADR-008 — Authentication Strategy

- Status: Accepted — Revision R2 (owner decision recorded in Gate 3A/3 approval; 2026-12-31)
- Date: 2026-12-03; revised 2026-12-31
- Decision: Better Auth hosted in the Next.js BFF; server-issued short-lived JWT verified by Go via JWKS; Go remains the sole authorization authority.
- MFA policy (Revision R2): TOTP MFA is mandatory for active `super_admin` and `administrator` roles and optional for `authorized_staff`. Optional staff may skip MFA enrollment during onboarding and may enable or disable MFA from their profile. Mandatory roles may not skip onboarding MFA or disable MFA from the profile. Promotion to a mandatory role without MFA fails closed (`403 MFA_REQUIRED`) until enrollment succeeds.
- MFA disable security contract (Revision R2): profile disable requires fresh re-authentication with current password plus TOTP or recovery code, trusted same-origin mutation, rate limiting, durable audit (`authentication.mfa.disabled`), deletion of the MFA secret/recovery codes, security email notification, and revocation of all other sessions. The Better Auth native `/two-factor/disable` endpoint is not exposed through the BFF.
- Browser session policy (Revision R2): 60-minute idle timeout and 8-hour absolute lifetime, no session refresh, with the server-issued Go JWT remaining at most 60 seconds. Idle expiry is evaluated on the next authenticated server request from stored `lastActivityAt`; no session schema migration is required.
- Historical policies: Revision R1 (owner event `e5463`, 2026-12-26) adopted mandatory TOTP MFA for privileged staff; owner event `e5510` (2026-12-26) set 30-minute idle / 8-hour absolute / no refresh. Those earlier values remain historical record and are superseded by Revision R2.
- Proposal and disposition: [ADR-008 Production Authentication Proposal](ADR-008-PRODUCTION-AUTHENTICATION-PROPOSAL.md) (historical planning text remains; do not rewrite historical evidence).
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
