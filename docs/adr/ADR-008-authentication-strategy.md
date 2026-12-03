# ADR-008 — Authentication Strategy

- Status: Open
- Date: 2026-12-03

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

Jangan mulai implementasi auth production sebelum keputusan ini ditetapkan. Authorization dan scope enforcement tetap dilakukan di Go.
