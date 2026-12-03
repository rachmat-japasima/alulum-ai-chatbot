# Production Authentication Decision Gate

Status: blocked by [ADR-008](../../../docs/adr/ADR-008-authentication-strategy.md), which remains `Open`.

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
