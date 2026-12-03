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

## Environment

| Variable | Meaning |
|---|---|
| `NEXT_PUBLIC_API_BASE_URL` | Go API origin. The client appends `/api/v1`. Unset/empty = same-origin; set it explicitly for local Go development. |
| `ALULUM_DEV_AUTH` | Explicit opt-in for the local login stub and bearer bridge. Disabled when unset; always disabled in production. |
| `ALULUM_API_DEV_TOKEN` | Must match the Go API's `AUTH_DEV_BEARER_TOKEN`. Served only by the dev-only `/api/dev-token` route; never in production. |

## Structure

- `app/` — routes. `(dashboard)` holds authenticated screens; `login/` is public.
- `components/` — shell, navigation, and shadcn-style UI primitives.
- `features/` — feature components (auth form, chat).
- `lib/api/` — Go API client and endpoint paths.
- `lib/auth/` — session types, permission checks, local dev session.
- `lib/chat/` — idempotency lifecycle, UI stream transport, replay recovery, history mapping.
- `lib/mock/` — temporary UI fixtures, always shown with a visible notice.

## Auth status

Production authentication is **not implemented**: ADR-008 is still open. The
login form establishes an unsigned local session only when dev auth is enabled.
`getSession()` fails closed: unless `devAuthEnabled()` is true, it returns
`null` before reading the cookie, so production builds reject every
`alulum_session` cookie, including forged ones. Development auth requires
`ALULUM_DEV_AUTH=true` explicitly; an unset value is disabled. There is currently
no production login path. Do not deploy this app to production.

The Go API currently accepts only a development bearer credential. The
dev-only `/api/dev-token` route exposes that credential to the browser only
while `devAuthEnabled()` is true; production builds return 404. The token is
kept in memory and is never written to browser storage.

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

CORS: the Go API allows `Authorization` and `Idempotency-Key`, and exposes
`X-Run-ID`, `X-Conversation-ID`, `X-Idempotency-Replay`, `X-Run-Status`, and
`X-Run-Error-Code`. The client uses `credentials: "same-origin"` because the
backend CORS policy does not allow credentialed cross-origin requests.

## Known limitations

- Conversation list and demo conversation entry points still use clearly
  labelled mock fixtures. Real message idempotency/replay applies to persisted
  UUID conversation IDs.
- No UI flow yet to create a conversation or browse server conversations.
- Dashboard pages beyond conversations are structural foundations only.
- No production authentication, knowledge upload, or user management flows.
- Queued/running crash survivors are reported as existing state by the backend;
  automatic execution recovery/stale-run reconciliation is not implemented.
