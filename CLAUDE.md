# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Repository state

Frontend foundation lives in `apps/web`; `services/*` and `packages/contracts` are still empty scaffolds.

### apps/web commands

Run from `apps/web`:

```bash
npm install
npm run dev        # http://localhost:3000
npm run lint
npm run typecheck
npm test           # node --test lib/
npm run build
```

Copy `.env.example` to `.env.local` first. Dev login is an unsigned local stub; production authentication is blocked on ADR-008. Add commands here when another service gets a manifest.

## Read first

- `AGENT_GUIDE.md` — implementation rules, architecture boundaries, definition of done. Normative.
- `docs/00-project-overview.md` through `docs/16-monitoring.md` — product and technical baseline. Read the docs for the area you touch; the PRD and architecture are the entry points.
- `docs/adr/` — accepted decisions. Check the relevant ADR before changing a boundary.

## Architecture

Monorepo with independently deployable containers:

- `apps/web` — Next.js + Vercel AI SDK UI. Talks to the Go API only.
- `services/api` — Go + Gin. Owns business rules, authorization, conversations, knowledge lifecycle, WhatsApp adapters, and public APIs. Go calls the agent runtime over an authenticated internal API; the browser never does.
- `services/agent-runtime` — Python + Google ADK. Agent execution only; reaches business data through authorized Go tools.
- `packages/contracts` — OpenAPI, JSON Schema, event contracts shared across services.
- `infrastructure` — Docker, Caddy, scripts, monitoring.

PostgreSQL + pgvector is the source of truth; Redis is transient cache/queue/lock; Cloudflare R2 stores files. MVP runs on Docker Compose on one VPS.

## Documentation conventions

- Docs are one numbered set: `docs/NN-name.md`. Add new docs there; don't create a parallel series.
- Decisions go in `docs/adr/ADR-NNN-*.md` and the index in `docs/adr/README.md`. There is no combined decisions file.
- Update `README.md` and `AGENT_GUIDE.md` pointers when adding or renaming docs.

## Open decisions

Check `docs/adr/` for current status. Authentication/session mechanism (ADR-008) and embedding provider/dimensions (ADR-009) are open; don't implement production auth or fix a vector dimension before they are decided.
