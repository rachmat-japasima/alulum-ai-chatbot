# ADR-008 Proposal: Production Authentication

- Status: Proposed
- Date: 2026-12-04
- Baseline: 16651f49ccbfef70e7a4801ed20fc78160c9f6d0
- Supersedes no existing accepted decision
- Existing ADR: docs/adr/ADR-008-authentication-strategy.md remains Open and is
  intentionally not modified by this proposal

## Context

Al-Ulum uses Next.js as the dashboard, Go as the public API and authorization
owner, PostgreSQL as durable application truth, and Python ADK as an internal
execution service.

The current repository contains only development authentication:

- Next.js creates an unsigned local development session after checking email
  syntax.
- The browser obtains a development Go bearer.
- Go maps that bearer to one fixed database user.
- Go reloads RBAC and education-unit scopes from PostgreSQL.
- Python accepts a static internal bearer and does not authenticate users.

Production builds reject the development session and Go rejects the development
authenticator outside development or test. This fail-closed behavior is correct,
but there is no production login, session, revocation, MFA, recovery, or
security audit implementation.

The decision must preserve Go as the application authorization authority and
must not turn Next.js or Python into an independent public identity provider.

## Decision

Adopt an external OIDC identity provider for human authentication and pair it
with a Go-managed opaque server-side session for dashboard and API access.

The core rules are:

1. The OIDC provider authenticates users and owns passwords, MFA, password
   recovery, and federated identity.
2. Go performs Authorization Code with PKCE and validates the OIDC ID token.
3. Go maps OIDC issuer and subject to a local active users record.
4. Go creates a random opaque session and returns only its token in a hardened
   cookie.
5. PostgreSQL stores the session token hash and revocation state.
6. Go reloads current user status, roles, permissions, and unit scopes from
   PostgreSQL on each authenticated request.
7. Browser JavaScript receives no OIDC access token, refresh token, ID token, or
   internal service token.
8. Python remains an internal service and never authenticates browser users.

This is a deliberate hybrid of the external identity-provider and Go-managed
opaque-session alternatives. OIDC proves identity. Go owns the application
session and authorization.

## Why this decision

The browser dashboard needs immediate logout and role revocation, secure cookie
handling, and a simple same-origin API. An opaque PostgreSQL session provides
these properties without exposing JWTs to JavaScript.

The organization still needs password storage, MFA, recovery, credential
protection, and abuse controls. Those are identity-provider responsibilities
with specialized operational requirements. Building them inside Go would make
the application team responsible for a security product in addition to its
business API.

A Go-issued JWT with refresh rotation could serve future APIs, but it adds
access-token exposure, signing and key rotation, denylisting, refresh replay
handling, and browser storage choices without improving the dashboard session
model. OIDC can still support future mobile or third-party clients without
forcing those token patterns into the web dashboard now.

## Trust boundaries

    Browser
      |
      | HTTPS, HttpOnly session cookie, CSRF header
      v
    Same-origin reverse proxy
      |-- / and /api -> trusted application routes
      |-- /internal/* -> deny from public network
      |
      v
    Next.js and Go public application boundary
      |
      | server-side forwarded cookie or server-to-server request
      v
    Go API: authentication validation and authoritative authorization
      |-- PostgreSQL: users, identity links, sessions, RBAC, scopes, audit
      |-- mTLS plus scoped service bearer -> Python ADK
      |-- server-side OIDC exchange and token validation -> IdP

Next.js is trusted to render and forward the current session. It is not allowed
to invent permissions or user identity. Frontend permission gates remain UX
only.

Python is trusted to execute an already-authorized request. It cannot expand
scope. Knowledge retrieval continues to resolve request_id through Go and
re-check the persisted run owner and current RBAC.

## Identity model

Existing users remain the local application identity:

- users.id is the durable foreign-key identity.
- users.status controls account disablement.
- users.deleted_at prevents deleted identities from authenticating.
- roles, permissions, assignments, and education-unit scopes remain unchanged.

A proposed user_identities relation links external subjects:

- user_id
- issuer
- subject
- verified_email_at, if the IdP supplies verified email
- created_at and last_login_at
- unique constraint on issuer and subject

An identity is linked using a verified email only under an explicit provisioning
policy. Email alone never silently takes over an existing administrator account.
Administrator-controlled invitation or an existing authenticated user with
appropriate authority should approve links where risk requires it.

If the product becomes multi-tenant, add an explicit organization or tenant
identifier to users, identity links, sessions, scopes, conversations, knowledge,
and audit data. The current education-unit scope is not a replacement for a
multi-tenant organization boundary.

## Session model

The browser receives one opaque session token after successful OIDC validation.

Proposed auth_sessions fields:

- id
- user_id
- token_hash
- csrf_hash
- created_at
- last_seen_at
- idle_expires_at
- absolute_expires_at
- auth_time
- authentication_methods
- revoked_at
- revoke_reason
- user_agent_hash
- coarse source-address hash, where legally and operationally appropriate

Session token:

- At least 32 random bytes from a cryptographic random generator.
- Encoded using a URL-safe representation.
- Stored only as a SHA-256 or stronger keyed digest.
- Compared by server-side lookup, not JWT parsing.
- Never used as an authorization claim payload.

Proposed local policy defaults:

- OIDC transaction cookie lifetime: 10 minutes.
- Browser session idle timeout: 30 minutes.
- Absolute session lifetime: 12 hours.
- Administrator or high-risk action reauthentication age: 15 minutes.
- Maximum concurrent sessions: configurable, with a visible session-management
  screen.

These values are proposals for owner approval. They are not current behavior.

Session validation order:

1. Parse the host-only cookie.
2. Hash the token and locate the session.
3. Reject missing, unknown, revoked, idle-expired, or absolute-expired sessions.
4. Load the active users row.
5. Load current roles, permissions, and education-unit scopes.
6. Construct the principal and authorize the requested resource.
7. Update last_seen and idle expiry with bounded write frequency.

Permissions and scopes are not copied into the cookie. Role removal therefore
takes effect on the next API request.

## OIDC flow

1. The browser requests login from Go through the same public origin.
2. Go generates state, nonce, and PKCE code verifier.
3. Go stores the short-lived transaction in a Secure HttpOnly cookie or
   short-lived server-side record.
4. Go redirects to the IdP authorization endpoint.
5. The IdP authenticates the user and returns an authorization code.
6. Go verifies the state and exchanges the code at the token endpoint using PKCE
   and client authentication where configured.
7. Go validates the ID token signature, allowed algorithm, issuer, audience,
   expiry, issued-at time, nonce, and required authentication context.
8. Go maps issuer and subject to an active local user.
9. Go creates and rotates the opaque session.
10. Go redirects to an approved relative return path and never redirects to a
    caller-supplied external URL.

The backend validates one explicit asymmetric algorithm. It rejects none and
unexpected HMAC algorithms. It obtains keys from a configured HTTPS JWKS URI and
handles key rotation with bounded cache behavior.

## Cookie policy

Recommended browser cookie:

- Name: __Host-alulum_session
- Value: opaque session token
- Secure: required
- HttpOnly: required
- SameSite: Lax, or Strict if the selected IdP and product flow support it
- Path: /
- Domain: omitted
- Maximum-Age: bounded by the absolute session expiry

The production architecture should expose Next.js and Go under one HTTPS origin,
with /api routed to Go by the trusted proxy. This avoids third-party cookies,
permissive credentialed CORS, and cross-site SameSite exceptions.

If a separate API host is selected, the owner must explicitly approve Secure,
SameSite=None, exact-origin credentialed CORS, and cookie-domain constraints.

## CSRF policy

The session is carried in a cookie, so unsafe HTTP methods require a CSRF
control:

- Generate a random CSRF secret at session creation.
- Bind its hash to the session row.
- Provide the CSRF value to the trusted application page through a response
  payload or a separate narrowly scoped cookie.
- Require the X-CSRF-Token header on POST, PUT, PATCH, and DELETE.
- Reject missing, malformed, or mismatched values.
- Require allowed Origin and Sec-Fetch-Site metadata where browsers provide it.
- Use GET only for safe reads.
- Return no permissive cross-origin credentialed Access-Control-Allow-Origin.

Next.js Server Actions used for authentication must preserve framework origin
validation and must not bypass the Go session or CSRF boundary.

## Logout and revocation

Logout:

1. Validate session and CSRF.
2. Mark the local session revoked.
3. Clear the cookie with the same host-only attributes.
4. Redirect to the IdP end-session endpoint when supported.
5. Record the security audit event.

Logout all sessions marks every active local session for the user as revoked.

Administrative disablement, password or MFA recovery, identity-link changes, and
detected compromise should revoke relevant sessions. A user role downgrade takes
effect immediately through per-request RBAC reload.

## Password, MFA, and account recovery

Passwords and recovery are delegated to the OIDC provider:

- No password hashes are planned in the Go application database.
- Email verification is required before an identity can be linked.
- MFA is mandatory for system administrators and strongly recommended or
  mandatory for all privileged roles.
- Prefer phishing-resistant WebAuthn for administrators.
- Recovery tokens are single-use, expiring, rate-limited, and audited by the
  IdP.
- MFA-factor changes require recent authentication or administrator approval.
- Unknown, inactive, and recoverable identities receive non-enumerating
  responses.

If the owner later rejects an external IdP, the minimum alternative is Go-local
account management with Argon2id password hashing, MFA, recovery tokens, attempt
limits, and security operations. That fallback has substantially greater
operational risk and is not recommended.

## Internal Go-to-Python authentication

The public proxy must deny /internal/* on both Go and Python routes. Network
placement must also make Python unreachable from the internet.

Proposed controls:

- Private Docker network with no public Python port.
- Mutual TLS between Go and Python.
- Go client certificate identifies go-api.
- Python server certificate identifies adk-runtime.
- Python-to-Go knowledge calls use the reciprocal trusted service identity.
- Direction-specific bearer credentials remain as defense in depth and rotate
  independently.
- Tokens are scoped to endpoint purpose and cannot be reused for the other
  direction.
- Tokens and certificates have documented rotation and emergency revocation.
- Internal requests carry request_id and trace_id, not a client-provided
  authoritative user identity.

Python must never accept a browser cookie or act as a public session authority.

## RBAC and tenant isolation

The approved RBAC model remains:

- Go evaluates permission and scope.
- Scope types remain system, all_units, selected_units, and unit.
- System administration remains distinct from all-unit access.
- User status and assignments are loaded on every request.
- Conversation operations require owner and unit authorization.
- Knowledge retrieval rechecks run owner, tool policy, conversation, and unit.
- Denial by default applies to unknown permissions and scope values.

Production administration must include audited assignment workflows, removal
testing, and approval policy for system or all-unit grants.

## Secret management

Secrets must be environment-separated and stored outside source control:

- PostgreSQL credential.
- Redis credential when enabled.
- OIDC client credential if required by the provider.
- Database or external IdP session encryption material, if any.
- Internal service bearer credentials.
- Internal certificate authority and private keys.
- Provider and other external API credentials.

Use host Docker secrets, a VPS secret store, or an external managed secret
manager selected by the owner. Environment files in the repository contain only
placeholders.

Rotate credentials on a defined schedule and immediately after suspected
exposure. Use scoped service identities and staged key rotation. Development and
test credentials must never be valid in production.

## Production configuration

Proposed configuration names, subject to final implementation design:

- AUTH_MODE=oidc
- AUTH_OIDC_ISSUER
- AUTH_OIDC_CLIENT_ID
- AUTH_OIDC_CLIENT_SECRET, when the provider requires a confidential client
- AUTH_OIDC_REDIRECT_URL
- AUTH_SESSION_IDLE_TTL
- AUTH_SESSION_ABSOLUTE_TTL
- AUTH_SESSION_REAUTH_AGE
- AUTH_COOKIE_SECURE
- AUTH_TRUSTED_PROXY_CIDRS
- AUTH_CSRF_ENABLED
- AUTH_RATE_LIMIT_* values
- Internal service certificate and key paths

Production startup must fail if:

- AUTH_MODE is missing or invalid.
- The issuer or redirect URL is not HTTPS.
- Cookie requirements are disabled.
- Development authenticator variables are set.
- Required internal service credentials or certificate material is absent when
  the corresponding integration is enabled.

Readiness may remain dependent on local configuration and PostgreSQL. It should
not require a live IdP login call. The login endpoint can return a controlled
service-unavailable response during IdP outage while existing local sessions
continue until expiry.

## Database migration proposal

Add a reversible migration without changing current migration history:

- user_identities
- auth_sessions
- auth_audit_events
- indexes for issuer and subject, token hash, user session listing, expiry, and
  revocation cleanup
- foreign keys to users

No passwords are stored in the recommended design.

Existing users retain their UUIDs and role assignments. Production identities
are linked through issuer and subject after verified email or administrator
approval. Existing development bearer variables and the frontend session bridge
are removed or made build-time test-only after cutover.

## Migration sequence from development authentication

1. Approve this ADR and all owner-policy decisions.
2. Provision the OIDC provider, TLS proxy, domain routing, secret storage, and
   audit sink.
3. Add and test reversible identity and session migrations.
4. Implement Go OIDC, session, CSRF, logout, revocation, rate-limit, and audit
   behavior behind production configuration.
5. Implement identity linking and administrator invitation or approval.
6. Convert Next.js to consume Go session state and forward the current cookie.
7. Remove all use of the development bearer from the browser in production paths.
8. Apply mutual service authentication and public /internal/* denial.
9. Run the full security acceptance matrix and independent review.
10. Stage a non-production environment with synthetic accounts and no live
    provider calls during design verification.
11. Cut over production after the Project Owner accepts residual risks.

## Observability and audit

Required events:

- Login initiation.
- OIDC callback success and failure.
- ID token validation failure.
- Session created, rotated, revoked, expired, and logout-all.
- MFA and recovery changes observed from the IdP.
- Identity link and unlink.
- Role, permission, and unit-scope changes.
- Authentication and authorization denial.
- Internal service authentication failure.
- Rate-limit and lockout activation.

Logs must include request_id, trace_id, actor_user_id when known, session ID,
result, and coarse source metadata. They must not include raw cookies,
Authorization headers, OIDC codes or tokens, passwords, recovery secrets, or
private certificate key material.

Metrics should cover login success and failure, callback latency, active and
revoked sessions, IdP availability, CSRF failures, rate limits, and internal
authentication failures.

## Alternatives considered

### Go-managed opaque sessions with Go-managed credentials

Advantages:

- Strong immediate revocation.
- Simple browser model.
- No external identity-provider dependency.

Disadvantages:

- Requires secure password storage, MFA, recovery, credential stuffing defense,
  and account lifecycle inside the application.
- Makes Go an identity provider and increases security operational burden.

Decision: use the opaque-session portion but delegate human credential
authentication to OIDC.

### Go-issued JWT access token plus rotating refresh token

Advantages:

- Natural fit for future mobile or third-party API clients.
- Access tokens can be validated without a database round trip.

Disadvantages:

- Revocation requires short expiry, denylisting, or session records.
- Browser token storage increases XSS impact.
- Refresh rotation and replay detection are complex.
- Signing, issuer, audience, and key rotation must be designed and operated.

Decision: not selected for dashboard sessions. Use OIDC access and refresh
tokens only for future non-browser clients with a separately reviewed BFF or
native-client protocol.

### Better Auth or another frontend-owned identity service

Advantages:

- Strong TypeScript ecosystem integration.
- Potentially faster feature availability.

Disadvantages:

- Creates a second identity authority or requires careful token validation in
  Go.
- Confuses ownership of protected resources and authorization.
- Still requires production operations, revocation, audit, and internal-service
  boundaries.

Decision: not recommended unless it operates as the external OIDC provider and
Go validates its identity assertion. Next.js must not remain an independent
authorization authority.

## Consequences

Positive:

- Specialized credential security and MFA.
- Immediate local session revocation.
- Strong browser token isolation.
- Strong existing Go RBAC remains intact.
- Same architecture extends to future mobile clients through OIDC.

Negative:

- Adds an IdP dependency and production operational work.
- Requires TLS and reverse-proxy configuration.
- Adds session, CSRF, audit, and mutual-service-auth implementation.
- Requires account provisioning and identity-link policy.

## Owner decisions required before implementation

1. Select managed or self-hosted OIDC provider.
2. Define MFA requirements by role.
3. Define user provisioning and invitation policy.
4. Approve session timeouts and concurrent-device policy.
5. Approve same-origin routing or a separate credentialed API host.
6. Confirm whether explicit organization or tenant scope is required.
7. Define support and break-glass recovery policy.
8. Select secret manager and internal PKI.
9. Approve audit retention and security alerting.

## Approval criterion

This proposal is ready for design approval when the Project Owner accepts or
amends these decisions. Implementation must not begin merely because this
proposal document exists.
