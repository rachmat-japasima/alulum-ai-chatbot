# Local core Compose stack

Test-only, loopback-only Compose definition for the core MVP stack:
PostgreSQL + pgvector, Redis, Go migrations, Better Auth migrations, Go API,
Go knowledge worker, Python ADK runtime, Next.js/BFF web, and a deterministic
seed identity.

```bash
make local-config   # once; appends missing K9 knowledge defaults to an existing .env.local
make local-up
make local-status
make local-logs
make local-test     # fresh volumes required; KEEP=1 to leave running
make local-down     # preserves named volumes
make local-reset CONFIRM=1
```

One-command path: `make local-config` then `make local-test` (or `make local-up`).
`make local-status`, `make local-logs`, `make local-down`, and
`make local-reset CONFIRM=1` are the status, log, stop, and guarded reset
commands. `local-down` keeps named volumes. `local-reset` requires `CONFIRM=1`,
pins `--project-name alulum-local-core`, checks the Compose project label and
name prefix, and removes only the four project volumes.

Project: `alulum-local-core`. Network: `alulum-local-core-internal`.
Volumes: `alulum-local-core-pgdata`, `alulum-local-core-redisdata`,
`alulum-local-core-agentdata`, `alulum-local-core-knowledgedata`.

## Knowledge worker and shared storage

`knowledge-worker` uses the same API image (`alulum-local-core-api:local`) with
entrypoint `/app/knowledge-worker`. It depends only on `postgres` healthy and
`migrate` completed; it does not depend on Redis or `auth-migrate`, because
PostgreSQL is the ingestion queue and the API transaction writes the extraction
job. No host port is published. It runs on the internal Compose network with
the shared logging anchor, `mem_limit: 256m`, `restart: unless-stopped`, and a
bounded `stop_grace_period: 15s` paired with
`KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT` (default `10s`) so SIGTERM releases a
claimed lease before SIGKILL. Its healthcheck verifies the knowledge root is
writable by UID/GID 65532.

`api` and `knowledge-worker` mount the named volume
`alulum-local-core-knowledgedata` at `KNOWLEDGE_STORAGE_LOCAL_ROOT` (default
`/var/lib/alulum/knowledge`). Both run as UID/GID 65532 and share one YAML
anchor for the knowledge environment, so storage and limits cannot drift:
`KNOWLEDGE_STORAGE_DRIVER=fs`, `KNOWLEDGE_STORAGE_LOCAL_ROOT`,
`KNOWLEDGE_MAX_FILE_BYTES=25000000`,
`KNOWLEDGE_MAX_MULTIPART_REQUEST_BYTES=27000000`,
`KNOWLEDGE_MAX_EXTRACTION_BYTES=5242880`,
`KNOWLEDGE_MAX_EXTRACTION_RUNES=1200000`,
`KNOWLEDGE_MAX_EXTRACTION_JSON_BYTES=12582912`,
`KNOWLEDGE_MAX_UPLOAD_ATTEMPTS=3`, `KNOWLEDGE_MAX_CHUNK_RUNES=1200`,
`KNOWLEDGE_MAX_CHUNKS=1000`, `KNOWLEDGE_MAX_DOCX_ENTRIES=500`,
`KNOWLEDGE_MAX_DOCX_ENTRY_BYTES=20971520`,
`KNOWLEDGE_MAX_DOCX_TOTAL_BYTES=52428800`,
`KNOWLEDGE_BODY_READ_TIMEOUT=120s`,
`KNOWLEDGE_JOB_ATTENTION_AFTER=10m`, and
`KNOWLEDGE_IDEMPOTENCY_IN_PROGRESS_TTL=130s`. Compose supplies
`${VAR:-contract-default}` defaults so an older `.env.local` still renders.
`scripts/local/generate-env.sh` adds the same non-secret K9 block to fresh or
existing `.env.local` without replacing existing values or secrets.

Worker-owned defaults: `KNOWLEDGE_WORKER_OWNER=local-core-knowledge-worker`,
`KNOWLEDGE_WORKER_BATCH=5`, `KNOWLEDGE_WORKER_INTERVAL=2s`,
`KNOWLEDGE_WORKER_LEASE=60s`, and `KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT=10s`. The
worker polls the PostgreSQL queue, claims with `FOR UPDATE SKIP LOCKED`, leases
extraction jobs, fences writes by generation, and releases a claimed job on
shutdown. It logs stable identifiers and codes only. Redis remains part of the
API stack for cache/readiness but is not required for knowledge ingestion.

The ADK `agent-runtime`, provider settings, Gate 3A, embeddings, and retrieval
behavior are unchanged.

## Knowledge acceptance

`scripts/local/acceptance.sh` keeps the isolation and secret-log guards and
adds a deterministic K9 readiness smoke: static Compose wiring checks, worker
health, UID/GID 65532 and shared-volume marker persistence across worker
replacement, worker log checks, and a queued TXT ingestion fixture written
only for the isolated project database. The fixture proves worker claim,
lease, extraction completion, and `pending_review` transition. It is explicitly
a K9 readiness fixture, not A38.

The final A38 full workflow gate is separate and off by default:
`KNOWLEDGE_A38=1 make local-test`. It signs in through the BFF, uploads TXT via
the API, waits for worker extraction, self-reviews, publishes, downloads the
source, and exercises published-only FTS retrieval. On the default run the
acceptance prints `SKIP: A38 full workflow not run` and records
`knowledge-a38=not-run`; it does not claim A38 passed.

At the K9 base, A38 awaits integration of the committed identity/gen6 contract:
the seeded `authorized_staff` identity has only `knowledge.read` (no
`knowledge.create`, `knowledge.review`, or `knowledge.publish`), the super
admin is MFA-gated, and `/internal/v1/knowledge/search` requires an active
running execution. `KNOWLEDGE_A38_EMAIL`/`KNOWLEDGE_A38_PASSWORD` can point the
gate at an approved committed identity, and `KNOWLEDGE_A38_REQUEST_ID` at a
committed active run, without manual SQL. Do not grant permissions or seed an
active run with SQL inside acceptance.

Evidence files under `EVIDENCE_DIR` include `knowledge.txt`,
`knowledge-worker-fixture.txt`, and `knowledge-a38.txt` in addition to the
existing compose/migration/health/secret/legacy evidence.

Every Make target and documented Compose command passes
`--project-name alulum-local-core`; a hostile `COMPOSE_PROJECT_NAME` cannot
redirect the stack.

Full prerequisites, environment variables, startup order, health endpoints,
reset safety, legacy-resource isolation, and troubleshooting:
[`docs/delivery/LOCAL-DEVELOPMENT-GUIDE.md`](../../docs/delivery/LOCAL-DEVELOPMENT-GUIDE.md).

Never use Compose `down -v`, any `prune`, or touch legacy Alulum
containers/volumes listed in the guide.
