# ADR-008 Proposal: Production Authentication with Better Auth

- Status: Accepted — Revision R1, owner event `e5463` (2026-12-26)
- Original status: Proposed, Revision R1 for Owner approval (2026-12-04)
- Date: 2026-12-04
- Verified baseline:
  16651f49ccbfef70e7a4801ed20fc78160c9f6d0
- Original P8.4-A1 audit documentation commit:
  c76fc8eebcb55695e652e0db5e84a5f378b5cfdd
- Existing ADR:
  `docs/adr/ADR-008-authentication-strategy.md` is now Accepted (owner event `e5463`, 2026-12-26); at proposal baseline it was Open and unmodified
- Superseded proposal:
  the external OIDC provider recommendation in Revision R0 is withdrawn

> Disposition (2026-12-26): Owner accepted Revision R1 (owner event `e5463`; recorded in `docs/delivery/MVP-DECISION-LOG.md` D-09). The historical planning text below remains for traceability. Acceptance records the architecture and R1 decisions, including Better Auth in the Next.js BFF, Go JWT/JWKS verification with Go as sole authorization authority, mandatory TOTP MFA, the R1 eight-hour absolute session with no refresh, one organization, same-origin deployment, invitation/bootstrap flow, email verification/provider, break-glass recovery, secret manager/rotation, audit retention, and alert ownership. Production prerequisites and live deployment verification remain outstanding; acceptance is not production deployment or Gate 6 approval.

## Context

Al-Ulum uses Next.js for the dashboard, Go for the public application API and
all application authorization, PostgreSQL for durable application data, and
Python ADK for internal agent execution.

The current implementation remains development-only:

- Next.js creates an unsigned local session after checking only email syntax.
- The browser obtains a development Go bearer from a Next.js route.
- Go maps that bearer to one configured database user.
- Go reloads current application roles and education-unit scopes from
  PostgreSQL.
- Python accepts a separate static internal bearer and does not authenticate
  browser users.
- Production builds fail closed because production authentication has not been
  implemented.

The Project Owner now selects Better Auth as the authentication framework.
Better Auth will authenticate staff identities inside the Next.js application.
Go remains the sole authority for application authorization. PostgreSQL remains
the source of truth for application users, roles, permissions, assignments,
organization membership, and education-unit scopes.

This ADR did not authorize implementation when this proposal was written. The
Project Owner accepted Revision R1 on 2026-12-26 (owner event `e5463`).

## Owner-approved decisions

The following decisions are already approved and are requirements:

1. Use Better Auth for authentication.
2. Host Better Auth in the existing Next.js application.
3. Do not use Auth0, Clerk, Keycloak, or another external identity platform for
   this MVP.
4. Do not build a custom authentication framework.
5. Permit only Super Admin, Administrator, and authorized staff identities.
6. Do not provide student login, student self-registration, student account
   provisioning, or student-facing authentication UI.
7. Keep Go as the sole application authorization authority.
8. Keep PostgreSQL authoritative for application users, roles, permissions,
   assignments, and education-unit scopes.
9. Treat frontend permission checks as presentation logic only.
10. Preserve a lightweight Yayasan Al-Ulum organization boundary.
11. Preserve education-unit RBAC scopes.
12. Do not implement organization switching, tenant onboarding, billing, or
    generic multi-tenant administration.

## Decision

Use Better Auth for staff authentication and adopt a Next.js backend-for-frontend
(BFF) boundary between the browser and Go.

The recommended request flow is:

    Browser
      |
      | HTTPS, host-only Better Auth session cookie
      v
    Next.js auth handler and BFF routes
      |-- validates the authoritative Better Auth session
      |-- obtains a short-lived Better Auth JWT server-side
      |-- enforces CSRF and Origin rules for its own mutating routes
      v
    Private Go API
      |-- verifies JWT signature, algorithm, issuer, audience, time, and key
      |-- maps the Better Auth subject to an application user
      |-- loads organization, roles, permissions, assignments, and unit scopes
      |-- authorizes the requested resource
      v
    PostgreSQL

The browser never receives the Better Auth JWT used for Go, JWKS private keys,
application service tokens, or better-auth administrator credentials.

Better Auth owns authentication identities, password accounts, verification
records, and browser sessions. It does not own application role assignments,
education-unit scopes, or resource authorization.

The Better Auth organization plugin is not the Yayasan Al-Ulum organization
model for this MVP. Its memberships and roles would overlap the existing Go and
PostgreSQL authorization model and create two sources of truth.

## Why the BFF is selected over direct JWT use

### Option A: browser obtains Better Auth JWT and calls Go directly

Better Auth would issue a short-lived JWT after validating its browser session.
The browser would send that JWT to Go, where Go would verify it through the JWT
plugin's JWKS endpoint.

Advantages:

- Go performs local cryptographic verification without a Better Auth round trip.
- The path is straightforward for future non-browser API clients.
- Next.js does not need to proxy every application request.

Disadvantages for this dashboard MVP:

- The JWT becomes browser-readable by JavaScript and increases XSS impact.
- Better Auth session revocation does not retroactively invalidate an already
  issued JWT. Revocation therefore has a delay bounded by JWT lifetime unless
  Go performs a second live-session check.
- Direct browser-to-Go traffic requires credentialed cross-origin policy,
  origin handling, streaming support, and careful cookie or token placement.
- Better Auth's JWT plugin is explicitly not a replacement for its primary
  session. Treating the JWT as the browser session would blur the two token
  profiles.
- JWT key rotation, JWKS caching, and replay handling become browser-facing
  concerns.

Option A is retained as an alternative and as a possible future native or
third-party API integration. It is not selected for the staff dashboard.

### Option B: Next.js BFF and server-side Better Auth assertion

The browser holds only the Better Auth session cookie. A Next.js BFF route
validates the authoritative session before forwarding a request to Go. For MVP,
the forwarding identity is a Better Auth JWT retrieved server-side, with a
dedicated issuer and audience and a maximum lifetime of 60 seconds.

Advantages:

- The browser does not receive a Go bearer token.
- Better Auth remains the authentication authority.
- The BFF can reject a revoked session before issuing a new Go assertion.
- Go still verifies a signed identity rather than trusting an arbitrary
  frontend-supplied user ID or role header.
- Authorization stays in Go and relies on the existing PostgreSQL RBAC model.
- The same-origin Next.js boundary handles cookies and CSRF centrally.
- The browser path does not need credentialed cross-origin access to Go.

Disadvantages:

- Next.js becomes an operational and latency dependency for all staff API
  traffic.
- Every protected request performs a Better Auth session validation before Go.
- Streaming must be passed through without buffering.
- A stolen server-side JWT remains replayable until its short expiry if network
  or process boundaries are compromised.
- The BFF must apply its own Origin and Fetch Metadata checks to custom routes
  because Better Auth's built-in CSRF checks only cover requests that enter its
  handler.

This is the simplest secure MVP because the browser keeps one hardened session
cookie, Go gets a cryptographically verifiable identity, and application
authorization remains fully server-side.

## Trust boundaries

    Untrusted browser
      |
      | HTTPS only
      v
    Public reverse proxy and TLS boundary
      |
      +-- /api/auth/* -> Next.js Better Auth handler
      +-- /api/v1/*   -> Next.js authenticated BFF
      +-- /internal/* -> denied from the public internet
      |
      v
    Next.js host
      |-- Better Auth cookie and session validation
      |-- short-lived JWT minted server-side
      |
      | private network, TLS or mTLS, bearer JWT
      v
    Go API
      |-- authenticates the JWT as a Better Auth identity assertion
      |-- maps auth user to application user
      |-- derives organization, roles, permissions, and unit scopes from PG
      |
      +-- PostgreSQL application schema
      +-- PostgreSQL Better Auth schema
      +-- private authenticated Python ADK

Trust rules:

- The browser is untrusted.
- Better Auth in Next.js is trusted to authenticate the browser session.
- The BFF is trusted only after validating that session and applying CSRF rules.
- Go does not trust user IDs, roles, permissions, organization IDs, or unit
  scopes supplied by the browser or by arbitrary headers.
- Go validates the identity assertion itself.
- PostgreSQL is the application authorization source of truth.
- Python is an execution service and never becomes a public identity or
  authorization authority.

## Better Auth technical baseline

The architecture was checked against Better Auth 1.7.29 and its official 1.7
documentation on 2026-12-04.

Verified Better Auth capabilities relevant to this decision:

- Better Auth has a first-party Next.js integration.
- Database-backed sessions are server-side records identified by an opaque
  session cookie.
- Better Auth cookies are HttpOnly and become Secure when the configured base
  URL uses HTTPS or secure cookies are forced.
- The default cookie SameSite mode is Lax.
- Sessions have configurable expiry and refresh behavior.
- Session revocation removes or ends the server-side session.
- The JWT plugin provides JWT and JWKS endpoints and supports asymmetric keys,
  key rotation, issuer, audience, expiration, and payload customization.
- The JWT plugin is not a replacement for the Better Auth session.
- Better Auth includes Origin validation, Fetch Metadata, non-simple request,
  and same-site cookie protections for requests entering its handler.
- A custom Next.js route that calls auth.api directly bypasses Better Auth's
  route-level CSRF checks, so that route must perform its own Origin check.
- Email and password authentication supports scrypt password hashing and can
  disable public sign-up.
- Better Auth has built-in rate limiting and stricter rules for sensitive
  endpoints.
- Better Auth can use a PostgreSQL adapter and requires a schema for its user,
  session, account, verification, and optional JWKS records.

These are framework capabilities, not current application controls. None is
implemented in the verified baseline.

Better Auth is not being treated as an OIDC provider. The proposed JWT is a
Better Auth identity assertion for the private Next.js-to-Go boundary, not an
OIDC ID token or external federation protocol. The Better Auth browser session
remains the primary authentication session. A future external OIDC integration
would require a separate decision.

## Recommended data ownership

### Better Auth-owned authentication data

Treat the following as authentication-owned records:

- Better Auth user identity.
- Password account and hash.
- Email verification state.
- Browser session records.
- Recovery and verification tokens.
- JWT signing keys and key metadata.

Better Auth should use a dedicated PostgreSQL schema, proposed as auth, with a
database role limited to that schema. Better Auth's migration source and
version must be checked independently from the Go application migration
version before either service becomes ready.

Using the same PostgreSQL cluster reduces operational sprawl and keeps backups
consistent. The dedicated schema keeps Better Auth tables separate from Go's
business schema. A cross-service provisioning operation must be retryable and
must not assume one transaction spans Next.js and Go.

### Go and PostgreSQL application data

The following remain application-owned:

- users
- organizations
- education_units
- roles
- permissions
- role_permissions
- user_role_assignments
- user_role_assignment_scopes
- conversations, knowledge, runs, and all business resources
- authorization and security audit events

Add a durable mapping from a Better Auth user ID to the application users row.
The minimal proposal is a unique auth_user_id column on users, generated as a
UUID. A separate identity-link table can be introduced later if more
authentication methods are actually required.

Application user creation and role assignment must occur only through an
authorized Go provisioning path. The list of eligible staff roles is validated
against PostgreSQL before any auth identity is created.

A Better Auth login without an active, eligible application user remains
unauthenticated for application purposes and must not receive a usable dashboard
session. Account creation controls are therefore part of the authentication
boundary, while application authorization remains in Go.

## Identity assertion contract

The BFF obtains the JWT through Better Auth's supported server-side API after
validating the current session. The token must not be placed in browser storage,
returned to client JavaScript, placed in URLs, logged, or included in traces.

Required claims:

- iss: the canonical HTTPS authentication origin.
- aud: a dedicated value such as alulum-go-api.
- sub: the Better Auth user ID.
- sid: the Better Auth session record ID, not the opaque session token.
- iat and exp: issued and expiration time.

Required token properties:

- Asymmetric signing with EdDSA using Ed25519.
- exp no more than 60 seconds after iat.
- No application roles, permissions, organization membership, or unit scope
  claims.
- No raw Better Auth session token, password, recovery secret, or account data.
- Explicit issuer and audience configured in Better Auth.

The JWT is an identity assertion between trusted services. It is not the
browser's session and is not exposed to the browser.

## Go authentication requirements

Go must:

1. Accept only a Bearer JWT on protected API routes.
2. Fetch trusted signing keys from the pinned Better Auth JWKS URL.
3. Allow one configured asymmetric algorithm and reject none, HMAC, algorithm
   substitution, unknown key types, and token-selected key URLs.
4. Require a known kid and refresh the JWKS with single-flight and backoff when
   a valid rotation introduces a new kid.
5. Verify signature, issuer, audience, exp, nbf when present, and maximum token
   lifetime with a small configured clock skew.
6. Reject malformed, oversized, or unexpected token claims.
7. Map sub to exactly one application user with a unique database constraint.
8. Reject missing, inactive, deleted, or unprovisioned application users.
9. Derive organization, roles, permissions, assignments, and education-unit
   scopes from PostgreSQL on every authorized request.
10. Never accept roles, permissions, organization IDs, or unit IDs supplied by
    the browser as trusted claims.

The existing Go access service and resource-level unit checks should be reused.
The authenticator implementation is replaced behind the existing Authenticator
interface.

## Session model

Better Auth owns the browser session.

Proposed MVP defaults:

- Email and password authentication through Better Auth.
- Public sign-up disabled.
- Staff accounts provisioned only through an authorized administrative path.
- Email verification required before activation.
- Database-backed sessions, not stateless or database-less sessions.
- No cookie cache for the MVP, so protected BFF routes validate the authoritative
  session record.
- Eight-hour absolute session lifetime for the initial policy.
- Session refresh disabled for the absolute-lifetime policy.
- No remember-me extension.
- Logout revokes the Better Auth session and deletes the browser cookie.
- Administrators can revoke one session or all sessions for a user.
- Account disable in Go rejects requests immediately because Go rechecks the
  application user on every request.
- Disabling or deleting staff must also invoke Better Auth session revocation.
  If revocation reporting fails, Go must remain fail-closed and raise a security
  alert for retry.

Session times, device policy, and MFA requirements remain Owner decisions below.

## Cookie policy

Required production settings:

- HTTPS base URL.
- HttpOnly.
- Secure.
- SameSite=Lax.
- Path=/.
- Host-only cookie with no cross-subdomain Domain.
- No production localhost or wildcard trusted origin.
- Exact trustedOrigins allowlist.
- Proxy headers trusted only from the reviewed ingress and stripped or replaced
  for client requests.
- Better Auth secret supplied by a secret manager.
- Cookie attributes verified in integration and deployment tests.

Cross-subdomain cookies are disabled for the MVP.

## CSRF policy

Requests entering the Better Auth handler use its built-in Origin, Fetch
Metadata, non-simple request, and SameSite protections.

Custom BFF mutation routes must:

- Reject unsafe cookie-authenticated requests without a trusted Origin.
- Validate Sec-Fetch-Site where available.
- Reject requests marked cross-site.
- Require JSON content types where appropriate.
- Never accept cross-origin redirect or callback URLs from request input.
- Avoid disabling Better Auth CSRF or Origin checks.
- Add a synchronizer or double-submit CSRF token if testing shows that Origin
  and Fetch Metadata alone are insufficient for the supported browser matrix.

Disabling CSRF checks is not an accepted implementation option.

## JWT/JWKS and key-rotation policy

- Use Better Auth's asymmetric JWT plugin keys.
- Publish public keys through the Better Auth JWKS endpoint.
- Encrypt private keys at rest with Better Auth's versioned secret mechanism.
- Rotate on a defined schedule, proposed every 30 days.
- Keep old verification keys for a bounded overlap, proposed one hour, which is
  greater than the maximum JWT lifetime.
- Cache JWKS with a bounded TTL.
- Refresh on an unknown kid.
- Use single-flight refresh and rate-limited negative caching to avoid JWKS
  amplification or database pressure.
- Monitor JWKS fetch failure, unknown kid rate, signature failures, and key age.
- Test rotation with an in-flight token and an old key.

The exact rotation interval and grace period require Owner approval and must be
rechecked against the pinned Better Auth version used in implementation.

## Revocation semantics

Revocation has two layers:

1. Better Auth session revocation prevents the BFF from issuing a new JWT.
2. Go application status and RBAC changes take effect on the next Go request.

An already issued server-side JWT can remain valid for at most 60 seconds after
session revocation. It is not returned to the browser and is accepted only from
the private BFF network. The system must document this bounded delay. It must
not claim immediate invalidation of every signed assertion.

High-risk actions can require a fresh Better Auth session or an additional live
session check. Account disable must be checked by Go independently of JWT
revocation.

## Password, verification, and account recovery

Proposed MVP policy:

- Better Auth email/password authentication.
- Public registration disabled.
- Email verification required.
- Password minimum and breach-list policy configured explicitly.
- Recovery uses Better Auth verification tokens delivered by the approved email
  provider.
- Recovery responses do not reveal account existence.
- Recovery tokens are single-use, short-lived, stored only as protected
  verification data, and consumed atomically.
- A password change revokes other sessions.
- A successful password reset revokes relevant existing sessions.
- Rate limits apply to login, verification, reset, and token consumption.
- Recovery attempts produce durable security audit events.
- Support staff cannot view passwords or recovery secrets.
- Break-glass access requires an Owner-approved offline procedure with audit.

MFA is not selected by this ADR. Promoting mandatory MFA for Super Admin and
Administrator accounts is recommended before production exposure and is listed
as an Owner decision.

## Internal Go-to-Python authentication

The human Better Auth JWT is not reused as the Python service credential.

Go-to-Python execution remains private service-to-service traffic. Production
requirements are:

- Private network reachability.
- Explicit service identity.
- Separate scoped credentials for Go to Python and Python to Go.
- TLS or mTLS.
- Secret rotation and revocation procedure.
- No browser reachability to /internal/*.
- No user roles or permissions trusted from Python.
- Python requests carry only application execution context already authorized
  by Go.
- Python-to-Go knowledge calls resolve the persisted run and current permissions
  in Go.

Replacing static bearer secrets with mTLS or short-lived service identity is an
implementation acceptance requirement before production readiness.

## Organization and unit-scope boundary

The MVP has one organization, Yayasan Al-Ulum.

Recommended minimal model:

- Add an organizations table with one active row for Yayasan Al-Ulum.
- Add organization_id to users.
- Add organization_id to education_units.
- Add organization_id to user_role_assignments.
- Make scoped assignment rows reference units in the same organization, using
  composite database constraints where practical.
- Keep roles and permissions as the controlled application vocabulary for this
  installation.
- Derive a user's organization from the application user row.
- Never accept a browser-selected organization header.
- No organization switching, onboarding, billing, or tenant creation UI.
- Do not use the Better Auth organization plugin as the application authority.

Resources already tied to an education unit can derive organization from that
unit. New cross-unit resources must add an explicit organization reference only
when needed for correct isolation.

## Provisioning and identity linking

Only these identities may be provisioned:

- Super Admin
- Administrator
- Authorized staff user

Provisioning requirements:

- Go authorizes the initiating administrator and target role set.
- The target role must exist in PostgreSQL and be eligible for staff accounts.
- The target organization must be the active Yayasan Al-Ulum organization.
- Better Auth public sign-up remains disabled.
- Better Auth user creation occurs through a supported server-side admin or
  invitation flow, not by re-enabling public self-registration.
- Go persists the Better Auth UUID in the application users row.
- The operation is idempotent using an application idempotency key.
- A retry repairs an interrupted saga without creating duplicate auth users.
- Automatic matching by email is prohibited for existing privileged accounts.
- Role and scope grants remain Go/PostgreSQL operations.
- Provisioning and role changes create durable audit events.

The exact implementation of the supported Better Auth administrator creation
path is an implementation spike and must not invent or patch internal Better Auth
tables.

## Migration from the current development model

Implementation phases:

1. Approve this ADR, the BFF option, authentication database topology, staff
   credential policy, session lifetime, MFA decision, and organization schema.
2. Pin an audited Better Auth release and record its package integrity hash and
   source commit. Revalidate the 1.7 API assumptions against that release.
3. Add a dedicated Better Auth PostgreSQL schema and migration/version checks.
   Keep Go migration history unchanged.
4. Add the application organization boundary and unique Better Auth identity
   mapping through a reversible Go migration.
5. Configure Better Auth with disabled public sign-up, database sessions, secure
   cookies, trusted origins, rate limiting, email verification, recovery, and the
   JWT plugin.
6. Implement a server-only BFF authentication helper. It must validate the
   authoritative session and mint or retrieve only the required Go assertion.
7. Implement Go JWT verification through a maintained JOSE/JWT library, map the
   subject to the application user, and preserve the existing access.Service.
8. Add idempotent staff provisioning, disablement, session revocation, password
   recovery, and audit events.
9. Replace the frontend development login, unsigned session, and development
   bearer bridge with Better Auth and BFF routes.
10. Proxy normal and streaming Go responses through the authenticated BFF while
    preserving headers, request IDs, idempotency keys, error envelopes, and
    disconnect behavior.
11. Harden Go-to-Python and Python-to-Go service identity.
12. Run the security acceptance matrix, migration tests, staged deployment, and
    production startup validation before enabling traffic.

At no point should both development authentication and production authentication
be enabled in the same production deployment.

## Production configuration requirements

Production startup must fail closed when any required value is absent or unsafe:

- Better Auth base URL and secret
- Better Auth database connection and schema
- Auth database migration compatibility
- Auth user/session schema readiness
- Exact trusted origins
- Secure cookie configuration
- JWT issuer, audience, algorithm, JWKS URL, and key age
- Go JWT verification configuration
- Go application database and migration compatibility
- TLS ingress configuration
- Internal Go-to-Python service identity
- Email delivery configuration for verification and recovery
- Rate-limit storage configuration
- Audit sink and retention configuration

Development-only tokens, localhost origins, wildcard redirects, unsigned
sessions, cookie-cache authority, public sign-up, and static production service
secrets must be rejected outside development or test.

## Observability and audit

Required durable events include:

- Login success and failure
- Verification success and failure
- Password reset request and completion
- Session creation, refresh, logout, and revocation
- JWT issuance failure and verification failure
- Identity provisioning and linking
- Staff account disable and delete
- Role, permission, and unit-scope changes
- CSRF and Origin rejection
- Internal service authentication failure
- JWKS refresh, key rotation failure, and unknown kid events

Events include request_id, trace_id, actor ID when safely known, session record
ID, organization ID, result, and coarse source metadata. They must not contain
passwords, raw session cookies, JWTs, recovery tokens, verification secrets, or
private keys.

## Alternatives considered

### Direct browser Better Auth JWT to Go

This is technically compatible with Better Auth JWKS verification but exposes
the assertion to browser JavaScript and does not remove the revocation window.
Its directness is useful for a future API client, not the staff dashboard.

### Go-managed authentication and opaque sessions

This gives Go direct control but requires building and operating password
hashing, MFA, recovery, verification, abuse controls, and identity lifecycle.
It conflicts with the Owner's decision to use Better Auth and is not selected.

### External OIDC provider

This was the original R0 recommendation. It is superseded by the Owner's
explicit Better Auth decision for the MVP and is not selected.

### Better Auth organization plugin as application tenancy

This would create membership and role state in Better Auth that duplicates Go's
authoritative RBAC and unit boundaries. It is not selected. The application
organization is a lightweight Go/PostgreSQL boundary with one MVP tenant.

### Separate Next.js and auth hosts

This adds cookie-domain, trusted-origin, proxy, and TLS complexity without MVP
benefit. Use the same reviewed HTTPS origin for the dashboard and Better Auth
handler unless deployment review finds a concrete isolation requirement.

## Consequences

Positive:

- Authentication implementation uses a maintained framework.
- Browser tokens remain HttpOnly session cookies.
- Go remains the sole application authorization authority.
- Existing RBAC and education-unit checks can be preserved.
- Staff-only access has a concrete enforcement path.
- The BFF centralizes cookie, CSRF, and service identity handling.

Negative:

- Next.js becomes part of every authenticated API request path.
- Better Auth adds PostgreSQL schema and migration ownership.
- JWT/JWKS verification, rotation, and monitoring are still required.
- Custom BFF routes need explicit CSRF controls.
- Revoked sessions can leave a server-side JWT valid for up to 60 seconds.
- Staff provisioning and account lifecycle need an idempotent operational flow.
- TLS, secret management, email, and internal service identity remain deployment
  work.

## Security acceptance criteria

Implementation is acceptable only when all of the following are demonstrated:

- Public sign-up and student provisioning paths are absent or disabled.
- Only an authorized Go provisioning operation can create staff accounts.
- Better Auth sessions are database-backed and valid cookies are HttpOnly,
  Secure, SameSite=Lax, Path=/, and host-only.
- The BFF validates the authoritative Better Auth session before every protected
  Go request.
- No browser response, JavaScript object, storage, URL, or log contains the Go
  identity JWT.
- Custom BFF mutation routes pass cross-origin, Fetch Metadata, and CSRF tests.
- Go rejects missing, malformed, expired, wrong-issuer, wrong-audience,
  wrong-algorithm, unknown-kid, invalid-signature, and overlong-lifetime JWTs.
- Go retrieves JWKS only from the configured trusted endpoint and does not trust
  token-selected signing URLs.
- JWKS refresh handles rotation without accepting an unknown key.
- Go maps sub to exactly one active application user.
- No client-supplied user ID, role, permission, organization, or unit scope is
  trusted.
- Application roles, permissions, assignments, organization, and unit scopes are
  re-read from PostgreSQL on each request.
- Cross-user and cross-unit access tests deny every unauthorized resource.
- Role and unit changes take effect on the next request.
- Session logout and revoke prevent new BFF assertions. The remaining maximum
  assertion lifetime is documented and tested.
- Staff disable prevents Go access immediately and triggers Better Auth session
  revocation.
- Password change and reset revoke the required sessions.
- Login, reset, verification, and JWT endpoints have rate limits and abuse
  monitoring.
- JWT signing keys rotate with overlap longer than maximum token lifetime.
- Python and Go internal traffic uses private, authenticated, scoped service
  channels. Public /internal/* access is denied.
- Production startup fails closed for missing auth configuration, incompatible
  migrations, secret-store failure, insecure cookies, or development auth.
- Authentication and authorization events are durably audited without secrets.
- No frontend permission check is treated as authorization.

## Open Owner decisions required for implementation

> Disposition (2026-12-26): Owner accepted Revision R1 (owner event `e5463`); these planning-time decisions are preserved for history. Deployment prerequisites such as TLS/ingress, secret injection/rotation, production email verification, backup/recovery, and operational ownership remain required and are not claimed verified.

1. Approve the Next.js BFF plus server-side Better Auth JWT design.
2. Require mandatory TOTP MFA for Super Admin and Administrator accounts before
   production exposure, or explicitly accept the risk of deferring it.
3. Approve an eight-hour absolute browser session, or set another lifetime and
   idle policy.
4. Approve the proposed eight-hour no-refresh model or choose rolling session
   behavior.
5. Approve the one-organization schema with organization_id on users,
   education_units, and role assignments.
6. Approve same-origin deployment of Next.js auth, BFF, and public application
   routes under the reviewed domain.
7. Approve the exact staff account invitation/provisioning experience and initial
   Super Admin bootstrap procedure.
8. Approve mandatory email verification and the email delivery provider.
9. Approve break-glass recovery, including who may invoke it and what evidence
   is retained.
10. Approve secret-manager storage, key-rotation schedule, audit retention, and
    alert ownership.

## Deferred post-MVP items

- Student authentication
- Student self-registration
- Public or third-party API access
- Mobile application authentication
- Organization switching
- Generic tenant onboarding
- Billing
- External Identity Provider federation beyond Better Auth
- Passwordless authentication
- Passkeys
- Social login
- Multiple concurrent organization membership

## Approval criterion

This proposal is ready for Owner review when the Project Owner either accepts
the recommended defaults and the listed decisions or records amendments. The
approved implementation release must pin an exact Better Auth version and
revalidate the framework behavior against that version.

This document does not claim that Better Auth is configured, that the application
is production-ready, that TLS or service mTLS exists, or that a deployment has
been tested. No application source, migration, dependency, environment, or
production data was changed in this documentation phase.

## Sources reviewed

- Better Auth Next.js integration:
  <https://better-auth.com/docs/integrations/next>
- Better Auth session management:
  <https://better-auth.com/docs/concepts/session-management>
- Better Auth cookies:
  <https://better-auth.com/docs/concepts/cookies>
- Better Auth JWT plugin:
  <https://better-auth.com/docs/plugins/jwt>
- Better Auth security reference:
  <https://better-auth.com/docs/reference/security>
- Better Auth rate limiting:
  <https://better-auth.com/docs/concepts/rate-limit>
- Better Auth database and schema:
  <https://better-auth.com/docs/concepts/database>
- Better Auth email and password:
  <https://better-auth.com/docs/authentication/email-password>
- Better Auth email verification and recovery:
  <https://better-auth.com/docs/concepts/email>
- Official Better Auth package metadata inspected:
  better-auth 1.7.29, source tag commit
  1e479e3ef6690fac21e8e17b81eef2794c808d60
