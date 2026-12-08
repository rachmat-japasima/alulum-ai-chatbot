# Local core Compose stack

Test-only, loopback-only Compose definition for the core MVP stack:
PostgreSQL + pgvector, Redis, Go migrations, Better Auth migrations, Go API,
Python ADK runtime, Next.js/BFF web, and a deterministic seed identity.

```bash
make local-config   # once
make local-up
make local-status
make local-logs
make local-test     # fresh volumes required; KEEP=1 to leave running
make local-down     # preserves volumes
make local-reset CONFIRM=1
```

Project: `alulum-local-core`. Network: `alulum-local-core-internal`.
Volumes: `alulum-local-core-pgdata`, `alulum-local-core-redisdata`,
`alulum-local-core-agentdata`.

Every Make target and documented Compose command passes
`--project-name alulum-local-core`; a hostile `COMPOSE_PROJECT_NAME` cannot
redirect the stack.

Full prerequisites, environment variables, startup order, health endpoints,
reset safety, legacy-resource isolation, and troubleshooting:
[`docs/delivery/LOCAL-DEVELOPMENT-GUIDE.md`](../../docs/delivery/LOCAL-DEVELOPMENT-GUIDE.md).

Never use Compose `down -v`, any `prune`, or touch legacy Alulum
containers/volumes listed in the guide.
