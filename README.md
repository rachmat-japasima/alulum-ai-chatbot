# Al-Ulum AI-Powered Education Service Platform

A modular education service platform with WhatsApp AI customer service as its first module.

## Architecture at a glance

- **Frontend:** Next.js App Router, TypeScript, Vercel AI SDK UI
- **Core backend:** Go + Gin
- **Agent runtime:** Python + Google Agent Development Kit (ADK)
- **Database:** PostgreSQL + pgvector
- **Queue/cache:** PostgreSQL is the authoritative queue/state store; Redis is a non-authoritative monitoring/cache service
- **Knowledge storage:** local filesystem named volume `knowledgedata`, included in encrypted backups; Cloudflare R2 remains a future option with no active application adapter
- **WhatsApp:** WAHA initially; adapter boundary for a future WhatsApp Business Cloud API integration
- **Deployment:** Docker Compose on an Ubuntu VPS
- **Repository:** Monorepo; independently built and deployed containers

Go owns application business data, authorization, business rules, channel integrations, and public APIs. Python ADK owns agent execution and orchestration. The browser never calls the ADK service directly.

## Repository layout

```text
alulum-platform/
├── AGENT_GUIDE.md
├── README.md
├── apps/
│   └── web/
├── services/
│   ├── api/
│   └── agent-runtime/
├── packages/
│   └── contracts/
├── docs/
├── infrastructure/
│   ├── docker/
│   ├── proxy/
│   ├── scripts/
│   └── monitoring/
├── deployments/
│   └── compose/
├── .github/
│   └── workflows/
└── Makefile
```

The exact directory structure may evolve, but service boundaries in `docs/02-architecture.md` are normative.

## Documentation index

| Document | Purpose |
|---|---|
| [00 Overview](docs/00-project-overview.md) | Vision, principles, terminology |
| [01 PRD](docs/01-prd.md) | Product scope, users, requirements, acceptance criteria |
| [02 Architecture](docs/02-architecture.md) | System boundaries, runtime topology, data flow |
| [03 Tech stack](docs/03-tech-stack.md) | Languages, frameworks, services |
| [04 RBAC](docs/04-rbac-access-control.md) | Roles, permissions, scope model |
| [05 Agent runtime](docs/05-agent-runtime.md) | Google ADK execution service |
| [06 Knowledge & RAG](docs/06-knowledge-rag.md) | Ingestion, lifecycle, retrieval |
| [07 WhatsApp](docs/07-whatsapp-integration.md) | WAHA adapter and channel contracts |
| [08 Data model](docs/08-data-model.md) | Logical entities and ownership |
| [09 API contracts](docs/09-api-contracts.md) | Public and internal contracts |
| [10 Security](docs/10-security.md) | Identity, data protection, threat controls |
| [11 Deployment](docs/11-deployment-vps.md) | VPS topology and operations |
| [12 CI/CD](docs/12-cicd.md) | Pipeline and release strategy |
| [13 Testing](docs/13-testing-acceptance.md) | Test layers and acceptance scenarios |
| [14 Roadmap](docs/14-roadmap.md) | Phases and delivery gates |
| [15 Dashboard](docs/15-dashboard.md) | Frontend information architecture and UX |
| [16 Monitoring](docs/16-monitoring.md) | Logs, metrics, traces, alerts, operations |
| [ADRs](docs/adr/README.md) | Architecture decision records |
| [Agent guide](AGENT_GUIDE.md) | Instructions for coding agents and contributors |

## Local core MVP stack

For a local-only PostgreSQL/Redis/Go API/Python ADK/Next.js stack with
deterministic seed data, see
[`docs/delivery/LOCAL-DEVELOPMENT-GUIDE.md`](docs/delivery/LOCAL-DEVELOPMENT-GUIDE.md)
and [`deployments/compose/README.md`](deployments/compose/README.md).

```bash
make local-config
make local-up
make local-test
make local-down
```

The stack is loopback-only, uses project `alulum-local-core`, and must never
touch the legacy Alulum Docker containers or volumes. `make local-reset
CONFIRM=1` requires explicit confirmation, checks the `alulum-local-core`
project label and name prefix, and removes only this project's four named
volumes: `alulum-local-core-pgdata`, `alulum-local-core-redisdata`,
`alulum-local-core-agentdata`, and `alulum-local-core-knowledgedata` (plus
the optional project-labeled `alulum-local-core-wahasessiondata` when
present). Legacy containers and volumes remain untouched.

## Getting started

1. Read `AGENT_GUIDE.md`.
2. Read all documents under `docs/`.
3. Confirm unresolved implementation choices before introducing new infrastructure or dependencies.
4. Implement milestone by milestone; do not build future-phase functionality prematurely.
5. Keep API contracts and database migrations version-controlled.

Frontend setup and commands: [`apps/web/README.md`](apps/web/README.md).

## Core principles

1. **Go owns business truth.** User, unit, permission, conversation, message, and business records are managed by Go.
2. **ADK owns agent execution.** Agent reasoning, delegation, tool selection, and agent workflow state belong to the Python runtime.
3. **No direct browser-to-agent access.** All agent requests pass through Go.
4. **One repository does not mean one container.** Web, API, agent runtime, and infrastructure run as separate containers.
5. **Single-agent MVP, multi-agent-ready boundaries.** Do not implement specialist agents until a later milestone.
6. **Grounded answers only.** The assistant must not invent school policies, fees, schedules, or admission requirements.
7. **Least privilege.** User and agent access is restricted by explicit permissions and education-unit scope.
