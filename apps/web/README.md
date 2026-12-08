# Al-Ulum Web Dashboard

Next.js App Router frontend for the Al-Ulum education service platform. It talks
to the Go API only; the browser never calls the Python ADK runtime directly.

## Setup

```bash
cd apps/web
npm install
cp .env.example .env.local
npm run dev
```

The app starts at http://localhost:3000 and redirects to `/login`.

## Commands

| Command | Purpose |
|---|---|
| `npm run dev` | Development server |
| `npm run build` | Production build |
| `npm run start` | Serve the production build |
| `npm run lint` | ESLint |
| `npm run typecheck` | TypeScript (`tsc --noEmit`) |
| `npm test` | Node test runner over `lib/` |
| `npm run test:e2e` | Playwright browser authentication and BFF E2E |
| `npm run auth:migrate` | Apply Better Auth PostgreSQL schema migrations |
| `npm run auth:bootstrap` | Create the one-time initial Super Admin |

## Environment

| Variable | Meaning |
|---|---|
| `BETTER_AUTH_URL` | Exact public application origin. Production requires HTTPS. |
| `BETTER_AUTH_SECRET` | Server-only Better Auth secret of at least 32 characters. |
| `AUTH_DATABASE_URL` | PostgreSQL URL for the dedicated Better Auth `auth` schema. |
| `AUTH_TRUSTED_ORIGINS` | Optional comma-separated exact additional origins. |
| `AUTH_TRUSTED_PROXIES` | Proxy IP addresses or CIDRs allowed to supply client-IP headers. |
| `AUTH_INGRESS_SECRET` | Ingress-only secret required in production for trusted client-IP headers. |
| `BETTER_AUTH_SECRETS` | Optional versioned comma-separated secrets during rotation. |
| `GO_API_INTERNAL_URL` | Private Go API origin used only by Next.js server code. |
| `AUTH_JWT_ISSUER` | Better Auth JWT issuer. Must match Go. |
| `AUTH_JWT_AUDIENCE` | Better Auth JWT audience. Must match Go. |
| `AUTH_EMAIL_WEBHOOK_URL` | HTTPS email-provider webhook used by production security email delivery. |
| `AUTH_EMAIL_WEBHOOK_SECRET` | Bearer secret for the production email webhook. |
| `AUTH_EMAIL_FROM` | Sender identity for security notifications. |

Bootstrap values are environment-only and must never be committed. Use
`AUTH_BOOTSTRAP_TOKEN_EXPECTED`, `AUTH_BOOTSTRAP_TOKEN_SUPPLIED`,
`AUTH_BOOTSTRAP_OPERATION_ID`, `AUTH_BOOTSTRAP_EMAIL`,
`AUTH_BOOTSTRAP_PASSWORD`, and optional `AUTH_BOOTSTRAP_NAME` only for the
one-time bootstrap command. Reuse the operation UUID only for the same bootstrap
email and organization.

Break-glass MFA recovery requires `AUTH_RECOVERY_OPERATION_ID` as a UUID. Reuse
the same UUID only when retrying the same interrupted recovery operation.

## Structure

- `app/` — routes. `(dashboard)` holds authenticated screens; `login/` is public.
- `components/` — shell, navigation, and shadcn-style UI primitives.
- `features/` — feature components (auth form, chat).
- `lib/api/` — Go API client and endpoint paths.
- `lib/auth/` — Better Auth configuration, session policy, and frontend permission checks.
- `lib/bff/` — same-origin session-authenticated proxy to Go.
- `lib/chat/` — idempotency lifecycle, UI stream transport, replay recovery, history mapping.

## Auth status

Better Auth owns staff authentication and PostgreSQL-backed browser sessions.
The browser sends only the Better Auth session cookie to same-origin Next.js
routes. The BFF validates the authoritative session, obtains a short-lived
signed identity assertion server-side, and forwards it to the private Go API.
The browser never receives the Go assertion or Better Auth session token in
JSON, URLs, headers, or browser storage.

Go remains the sole application authorization authority. It verifies the
Better Auth EdDSA JWT through JWKS, maps the subject to one active application
user, reloads roles and education-unit scopes from PostgreSQL, and rejects
missing, inactive, unprovisioned, or MFA-ineligible identities.

## Message submission integration

`POST /api/v1/conversations/{id}/messages` uses the Go contract, not the AI
SDK default body:

```json
{ "message": "…", "retry_of_run_id": "<optional UUID>" }
```

Every attempt sends `Idempotency-Key` (1–128 chars from `A-Za-z0-9._:-`). The
key lifecycle is handled by `lib/chat/idempotency.ts`:

- one key per logical submission;
- the same key is reused after a network or retryable failure;
- a new key is generated for a new message or an intentional retry;
- an intentional retry may reference the prior failed run with `retry_of_run_id`.

Response handling:

- `200` — AI SDK UI Message Stream v1 SSE (`X-Run-ID`, `X-Conversation-ID`,
  `X-Idempotency-Replay`, `X-Run-Status`). Transient `data-status` updates the
  activity indicator; persisted `data-sources` renders evidence.
- `409 ACTIVE_EXECUTION` — preserve the conversation, read `X-Run-ID`, poll
  `GET /api/v1/ai/runs/{id}` with bounded interval/timeout, then refresh
  `GET /api/v1/conversations/{id}/messages`. No second message is created.
- `409 IDEMPOTENCY_KEY_REUSED` — safe actionable error; no silent retry.
- Terminal replay (`failed`, `cancelled`, `timed_out`) — render persisted
  partial content and the terminal error, then refresh history.

Interrupted submissions store only `{ runId, conversationId, savedAt }` in
`sessionStorage`; message content and credentials are never persisted there.
On reload, the run is polled and persisted history is restored.

CORS: browser traffic uses same-origin `/api/v1` BFF routes. Next.js strips
browser cookies and authorization headers, adds the server-only Go assertion,
and streams the Go response body without buffering. The browser does not send
the Better Auth cookie directly to Go.

## Known limitations

- Conversation list pagination is offset-based; opening a deep page can shift
  when new conversations arrive. The responses carry no contact, channel, or
  last-message preview, so the UI shows title, status, unit, and activity time.
- Conversation create has no idempotency key. A network failure, timeout, or
  5xx is treated as ambiguous: the form disables submit and asks the user to
  reload the list instead of retrying automatically. Backend follow-up: add an
  idempotency key to `POST /api/v1/conversations`.
- Dashboard service health, knowledge, and AI usage sections remain
  placeholders.
- Production email delivery still requires deployment and live provider
  verification. Local and CI use the explicit capture transport.
- The PostgreSQL rate-limit table requires every Next.js instance to use the
  same database. Production ingress limits remain a defense-in-depth task.
- Queued/running crash survivors are reported as existing state by the backend;
  automatic execution recovery/stale-run reconciliation is not implemented.
