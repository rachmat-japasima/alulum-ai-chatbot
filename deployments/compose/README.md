# Local core Compose stack

Test-only, loopback-only Compose definition for the core MVP stack:
PostgreSQL + pgvector, Redis, Go migrations, Better Auth migrations, Go API,
Go knowledge worker, Python ADK runtime, Next.js/BFF web, and a deterministic
seed identity.

```bash
make local-config   # once; appends missing K9 and local seed defaults to an existing .env.local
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
behavior are unchanged in the default mode.

Deterministic local seed identities (test-only; passwords are never logged):
`LOCAL_SEED_STAFF_EMAIL`/`LOCAL_SEED_STAFF_PASSWORD`
(default `local-staff@example.test`, `local-test-only-staff-password-12345`,
role `authorized_staff`) and `LOCAL_SEED_ADMIN_EMAIL`/`LOCAL_SEED_ADMIN_PASSWORD`
(default `local-admin@example.test`, `local-test-only-admin-password-12345`,
role `administrator`, unit scope `21000000-0000-4000-8000-000000000001`). The
admin seed does not enroll MFA; A38 enrolls TOTP through the BFF.

## Knowledge acceptance

`scripts/local/acceptance.sh` keeps the isolation and secret-log guards and
adds a deterministic K9 readiness smoke: static Compose wiring checks, worker
health, UID/GID 65532 and shared-volume marker persistence across worker
replacement, worker log checks, and a queued TXT ingestion fixture written
only for the isolated project database. The fixture proves worker claim,
lease, extraction completion, and `pending_review` transition. It is explicitly
a K9 readiness fixture, not A38.

The final A38 full workflow gate is on only when requested:
```bash
make local-config
KNOWLEDGE_A38=1 ACCEPT_RESET=1 EVIDENCE_DIR=/tmp/knowledge-a38-evidence make local-test
```
It uses the real BFF/HTTP flow as the seeded `administrator` identity: sign-in
through the BFF, prove `/api/v1/auth/me` is `403 MFA_REQUIRED` before
enrollment, enroll TOTP via `/api/auth/two-factor/enable` and
`/api/auth/two-factor/verify-totp` with a stdlib-only helper
(`scripts/local/totp.mjs`), then upload TXT v1, wait for worker extraction to
`pending_review`, self-review, publish, upload v2, extract, review, publish
(v1 becomes `superseded`, v1 chunks remain), download v2 source, and exercise
published-only retrieval through a real conversation run and the real ADK
`KnowledgeClient`. Default `KNOWLEDGE_A38=0` never mounts the deterministic
runtime and prints `SKIP: A38 full workflow not run` with
`knowledge-a38=not-run`; it does not claim A38 passed.

When `KNOWLEDGE_A38=1`, Make and acceptance add the test-only Compose override
`deployments/compose/docker-compose.a38.yml`. It runs
`services/api/test/e2e/deterministic_adk.py` inside the existing
`agent-runtime` image (mounted read-only at
`/test-e2e/deterministic_adk.py`), mounts `packages/contracts` read-only at
`/contracts` with `AGENT_CONTRACTS_DIR=/contracts`, sets `PYTHONPATH=/app`,
`E2E_ADK_HOST=0.0.0.0`, `E2E_ADK_PORT=8081`, and deterministic no-live-provider
values. The override adds no host port and does not bake the script into the
image. No manual SQL writes, MFA bypass, RBAC changes, or live provider calls
are used by A38; the separate K9 worker readiness SQL fixture is explicitly not
A38.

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
