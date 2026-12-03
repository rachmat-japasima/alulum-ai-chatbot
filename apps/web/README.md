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
| `NEXT_PUBLIC_API_BASE_URL` | Go API origin. The client appends `/api/v1`. Empty = same-origin. |
| `ALULUM_DEV_AUTH` | Local login stub. Defaults on outside production. Never enable in production. |

## Structure

- `app/` — routes. `(dashboard)` holds authenticated screens; `login/` is public.
- `components/` — shell, navigation, and shadcn-style UI primitives.
- `features/` — feature components (auth form, chat).
- `lib/api/` — Go API client and endpoint paths.
- `lib/auth/` — session types, permission checks, local dev session.
- `lib/mock/` — temporary UI fixtures, always shown with a visible notice.

## Auth status

Production authentication is **not implemented**: ADR-008 is still open. The
login form establishes an unsigned local session only when dev auth is enabled.
`getSession()` fails closed: unless `devAuthEnabled()` is true, it returns
`null` before reading the cookie, so production builds reject every
`alulum_session` cookie, including forged ones. There is currently no
production login path. Do not deploy this auth path to production.

## API integration requirements

1. Publish final OpenAPI in `packages/contracts/openapi/`; replace provisional
   paths in `lib/api/endpoints.ts` and generate response types.
2. Serve `POST /api/v1/conversations/{id}/messages` as the AI SDK UI message
   stream protocol (the Go backend adapts ADK events).
3. Emit `data-activity` parts with safe labels such as
   `{ "label": "Mencari pengetahuan", "state": "running" }`; never send
   chain-of-thought or raw tool payloads.
4. Emit `source-url` / `source-document` parts for validated evidence.
5. Allow the web origin in CORS, and support credentials if cookie-based
   sessions are selected in ADR-008.

## Known limitations

- Dashboard pages beyond conversations are structural foundations only.
- Conversation list/detail use clearly-labelled mock fixtures.
- No production auth, no real API data, no upload flow yet.
