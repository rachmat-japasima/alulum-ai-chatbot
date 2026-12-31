# Production Authentication Decision Gate

Status: Resolved architecture decision — [ADR-008](../../../docs/adr/ADR-008-authentication-strategy.md) is Accepted (Revision R2, owner decision recorded in Gate 3A/3 approval, 2026-12-31): 60-minute idle and 8-hour absolute lifetime, no refresh. Revision R1 (owner event `e5463`, 2026-12-26) and the earlier 30-minute policy (owner event `e5510`) remain historical record. Acceptance is an architecture decision, not production deployment or live verification.

## Current architecture

- Better Auth runs inside the existing Next.js application and owns staff authentication, password accounts, TOTP MFA, backup codes, and database-backed browser sessions.
- The browser calls a same-origin Next.js BFF and holds only a host-only HttpOnly Secure SameSite Better Auth session cookie. It never receives the short-lived JWT used between Next.js and Go.
- The BFF validates the authoritative Better Auth session and obtains a short-lived server-issued JWT (maximum lifetime 60 seconds) from Better Auth; Go verifies it via JWKS with `AUTH_MODE=jwt`.
- Go remains the sole application authorization authority: it maps the JWT subject to one active application user and reloads organization, roles, permissions, assignments, and education-unit scopes from PostgreSQL on every request. Better Auth organization roles are not application RBAC.
- TOTP MFA is mandatory for active `super_admin` and `administrator` staff and optional for `authorized_staff` (ADR-008 Revision R2). Optional staff may skip MFA during onboarding and enable or disable MFA later; mandatory roles cannot skip onboarding MFA or disable MFA, and promotion to a mandatory role without MFA fails closed (`403 MFA_REQUIRED`). Go's pending-onboarding check is role-aware and denies only mandatory roles missing MFA. Trusted-device bypass is rejected and magic-link flows are limited to server-only invitation acceptance. Staff onboarding, invitation, password recovery, MFA reset, break-glass recovery, and audit requirements are recorded in ADR-008.
- Browser session policy (Revision R2): 60-minute idle timeout and 8-hour absolute lifetime, no refresh, with the Go JWT remaining at most 60 seconds. Revision R1 history (30-minute idle, owner event `e5510`; 8-hour policy commit `51cee0b1bf21d32a040bdd57aa06d98badf456d0` merged via PR #39, merge `931aac3`, sync head `07f0698`) remains historical record.
- Development bearer `AUTH_DEV_BEARER_TOKEN` with `AUTH_DEV_USER_ID` remains accepted only when `APP_ENV` is `development` or `test`; production startup fails closed unless JWT authentication is configured. The old unsigned browser session and browser-visible dev bearer are removed from production paths.

Production prerequisites remain outstanding and are not verified live: TLS/ingress, secret injection and rotation, production email delivery/verification, backup/recovery, audit retention, monitoring/alert ownership, and operational ownership. See ADR-008 and its proposal for the full acceptance record.

## Historical planning record (superseded)

> Historical/superseded banner: the text below is the pre-approval planning record from before owner events `e5463`/`e5510`. It stated that ADR-008 was `Open` and that only development bearer authentication existed. That blocker is resolved by ADR-008 Revision R1. The planning blocker, options, and sequence below are retained for traceability only and are not the current status or plan.

## Exact blocker

The platform has not selected an identity owner or protocol. There is no decision for Go-owned credentials and sessions, an external OIDC identity provider, or Better Auth integrated with Go token validation. Without that decision, implementing password storage, token signing, refresh rotation, or session revocation would silently choose an authentication architecture.

The current implementation intentionally provides only `AUTH_DEV_BEARER_TOKEN` with `AUTH_DEV_USER_ID`. Configuration rejects this mode outside `APP_ENV=development` or `test`. With no development credential configured, protected endpoints return `503 AUTH_UNAVAILABLE`.

## Required decision

The ADR must specify all of the following before production implementation starts.

- Identity provider and ownership of password or federated identity flows.
- Token or session format, signing algorithm, issuer, audience, and key rotation.
- Access-token lifetime, refresh rotation, replay handling, logout, and revocation.
- How authenticated identities map to durable `users` records.
- Admin invitation, password recovery, MFA, and account disablement flows where applicable.
- Audit events for authentication, refresh, revocation, and identity-link changes.
- Required secrets and their deployment and rotation mechanism.

## Implementation sequence after approval

1. Update ADR-008 with the selected mechanism and accepted consequences.
2. Add the identity linkage columns or provider metadata required by that decision through a reversible migration.
3. Implement an authenticator behind the existing `auth.Authenticator` interface.
4. Keep Go as the authorization owner and load roles and scopes from PostgreSQL for every authenticated request.
5. Add authentication contract tests, revocation tests, and production-configuration rejection tests.
6. Add invitation, recovery, and security audit flows required by the approved decision.
7. Run security review before removing the development authentication gate.

This document records the blocker. It does not override ADR-008 and does not claim production authentication readiness.
