# Docker Compose Implementation Plan

This is an infrastructure plan for coordination. No root Compose or shared infrastructure files are changed in this backend task.

## Service topology

Compose should define separate services for `web`, `api`, `agent-runtime`, `postgres`, `redis`, `proxy`, and later `worker` and `waha`. PostgreSQL, Redis, API, and ADK remain on a private network. Only the proxy publishes ports 80 and 443. The browser never routes directly to `agent-runtime`.

The proxy must not expose `/internal/*`. The API requires `AGENT_GO_INTERNAL_TOKEN` for Python-to-Go knowledge calls and `AGENT_RUNTIME_SERVICE_TOKEN` for Go-to-Python execution calls.

The API image uses `services/api/Dockerfile` and includes both `/app/api` and `/app/migrate`. A one-shot migration service should use the same image with `entrypoint: /app/migrate`, `DATABASE_URL`, and no restart policy.

## PostgreSQL and pgvector

Use a pinned PostgreSQL image that includes the `vector` extension, such as a `pgvector/pgvector` 16 release selected and pinned by the infrastructure owner. The initial migrations execute `CREATE EXTENSION IF NOT EXISTS vector` and require a database role allowed to install extensions. Knowledge embeddings remain dimension-neutral until ADR-009 is resolved.

Persist PostgreSQL data in a named volume. Do not publish port 5432. Backups must run outside the VPS and be tested for restore.

## Redis

Persist only transient cache, locks, and future queue state. Do not treat Redis as conversation or execution truth. The API does not ping Redis at startup and `/health/ready` covers PostgreSQL plus the exact migration schema only; a Redis outage is reported through the monitoring snapshot as degraded and must not fail auth-first readiness. The API does not implement Asynq or queue processing in this phase.

## Health and startup order

- PostgreSQL health check uses `pg_isready` with the configured database and user.
- Redis health check uses `redis-cli ping`.
- ADK supplies internal liveness and readiness endpoints on the private network.
- API liveness uses `GET /health/live` and readiness uses `GET /health/ready`.
- Web supplies a lightweight container health route.
- Migration completion gates API and worker startup.
- API readiness gates web and integration smoke tests.

Compose `depends_on` with health conditions can express startup order, but each application must still report readiness independently. Readiness failures should not expose dependency diagnostics publicly.

## Streaming configuration

The proxy and web client must disable response buffering for the conversation message stream. The API already sends `X-Accel-Buffering: no`, keep-alive SSE headers, and `X-Vercel-AI-UI-Message-Stream: v1`. Proxy read timeouts must exceed the configured `AGENT_RUNTIME_TIMEOUT`. API shutdown should wait for active streams up to `SHUTDOWN_TIMEOUT`.

## Secrets and networking

Runtime secrets belong in the host environment, Docker secrets, or an external secret manager. Do not commit `.env` files. Required secret values include the database URL, Redis URL where applicable, ADK service token, future production authentication secrets, and provider credentials. Enable `AGENT_RUNTIME_URL` and `AGENT_RUNTIME_SERVICE_TOKEN` only on the private API network.

## Deliberately deferred

This phase does not add WAHA, Asynq, outbox dispatch workers, or a production reverse-proxy configuration. Those services should be added only with their documented integration and acceptance work.
