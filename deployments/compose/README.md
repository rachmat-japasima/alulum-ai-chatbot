# Local core Compose stack

Test-only, loopback-only Compose definition for the core MVP stack:
PostgreSQL + pgvector, Redis, Go migrations, Better Auth migrations, Go API,
Go knowledge worker, Go embedding worker (Gate 3A dark), deterministic
embedding harness, Go WhatsApp worker, deterministic WAHA harness, Python ADK
runtime, Next.js/BFF web, and a deterministic seed identity. The default stack
is deterministic and live-provider-free; Gate 3A embeddings default to feature
flag `false` with local harness base URLs and blank provider keys. Gate 3A
hybrid/evaluation is owner-parked (e5508): production and default local
retrieval remain FTS-only with `KNOWLEDGE_EMBEDDING_ENABLED=false`, dark code
stays disabled, no further provider/evaluation calls are authorized, and no
technical PASS or final 62-row test is claimed. The optional real-WAHA override
is manual only and never used by default or CI.

```bash
make local-config   # fresh or upgrade: adds K9/seed/WAHA defaults + test-only WAHA secrets
make local-up
make local-status
make local-logs
make local-test     # fresh volumes required; KEEP=1 to leave running
make local-waha-test  # explicit test-only deterministic WAHA acceptance
bash scripts/local/acceptance-admin.sh  # test-only deterministic takeover/admin/monitoring (merged migration 000016, routes, BFF, worker)
# Gate 3A embedding evaluation/hybrid is parked (e5508); do not run
# local-embed/backfill/requeue/evaluate or local-embedding-test.
make local-down     # preserves named volumes
make local-reset CONFIRM=1
```

One-command path: `make local-config` then `make local-test` (or `make local-up`).
`make local-status`, `make local-logs`, `make local-down`, and
`make local-reset CONFIRM=1` are the status, log, stop, and guarded reset
commands. `local-down` keeps named volumes. `local-reset` requires `CONFIRM=1`,
pins `--project-name alulum-local-core`, checks the Compose project label and
name prefix, and removes only the four core project volumes plus the optional
real-WAHA session volume when it exists and carries the project label.

Default project: `alulum-local-core`. Network: `alulum-local-core-internal`.
Core volumes: `alulum-local-core-pgdata`, `alulum-local-core-redisdata`,
`alulum-local-core-agentdata`, `alulum-local-core-knowledgedata`.
Optional real-WAHA volume (defined only in `docker-compose.waha.yml`):
`alulum-local-core-wahasessiondata`.
The Compose definitions accept `ALULUM_LOCAL_PROJECT` (default
`alulum-local-core`), `ALULUM_LOCAL_PG_PORT` (`55432`), `ALULUM_LOCAL_REDIS_PORT`
(`56379`), `ALULUM_LOCAL_API_PORT` (`18080`), `ALULUM_LOCAL_WEB_PORT` (`13000`),
`ALULUM_LOCAL_WAHA_CONTROL_PORT` (`18081`), and
`ALULUM_LOCAL_WAHA_REAL_PORT` (`18082`) so acceptance can run a disposable stack
with prefixed volume/network/image names without colliding with the persistent
default stack. Defaults and Makefile-pinned `--project-name alulum-local-core`
remain unchanged.

## Knowledge worker and shared storage

`knowledge-worker` uses the same API image (`alulum-local-core-api:local`) with
entrypoint `/app/knowledge-worker`. It depends only on `postgres` healthy and
`migrate` completed; it does not depend on Redis or `auth-migrate`, because
PostgreSQL is the ingestion queue and the API transaction writes the extraction
job. No host port is published. It runs on the internal Compose network with
the shared logging anchor, `mem_limit: 256m`, `restart: unless-stopped`, and
`stop_grace_period: 60s` paired with `KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT`
(default `10s`) and batch `5`: the release budget is `5 x 10s = 50s`, so SIGTERM
releases a claimed lease before SIGKILL. Its healthcheck is the binary
`["CMD", "/app/knowledge-worker", "healthcheck"]` (timeout `10s`): it loads the
worker configuration, verifies the knowledge storage root is writable through
the object store under UID/GID 65532, and runs PostgreSQL `SELECT 1`; it never
calls providers or Redis and never logs secrets.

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
existing `.env.local` without replacing existing values or secrets. This
local-development Compose remains filesystem-backed using named volume
`alulum-local-core-knowledgedata` (`KNOWLEDGE_STORAGE_DRIVER=fs`) and does not
require R2 credentials. Production's selected profile is Cloudflare R2
knowledge storage with the `docker-compose.r2.yml` overlay and a separate
private R2 backup bucket/prefix; see `deployments/production/README.md` and
`deployments/production/BACKUP-RESTORE.md`. Gate 6/live R2 remains owner-gated.

Worker-owned defaults: `KNOWLEDGE_WORKER_OWNER=local-core-knowledge-worker`,
`KNOWLEDGE_WORKER_BATCH=5`, `KNOWLEDGE_WORKER_INTERVAL=2s`,
`KNOWLEDGE_WORKER_LEASE=60s`, and `KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT=10s`. The
worker polls the PostgreSQL queue, claims with `FOR UPDATE SKIP LOCKED`, leases
extraction jobs, fences writes by generation, and releases a claimed job on
shutdown. It logs stable identifiers and codes only. Redis remains an actual
Compose service and API `REDIS_URL` target for cache/monitoring only; it is not
an API readiness or startup dependency. API readiness requires PostgreSQL,
exact migration schema 16, and not-draining; a Redis outage is reported as
partial/degraded by monitoring while auth-first API/web readiness remains 200.
Knowledge ingestion does not require Redis.

The ADK `agent-runtime`, provider settings, Gate 3A, embeddings, and retrieval
behavior are unchanged in the default mode: `KNOWLEDGE_EMBEDDING_ENABLED` is
`false`, so retrieval remains FTS-only and no provider is called. Gate 3A
hybrid/evaluation is owner-parked (e5508); dark code remains disabled and no
technical PASS or final 62-row test is claimed.

## Takeover/admin and monitoring local acceptance

DLV-08/09 keeps the canonical health and readiness paths (`api` `/health/live`
and `/health/ready`; web `/api/health/live` for process liveness and
`/api/health/ready` for Go readiness; ADK `/health/live` and `/health/ready`
with config+engine checks), ports, and services. Web `/api/health` is only a
compatibility readiness alias and must not be used or documented as the process
healthcheck. API readiness requires PostgreSQL, exact schema version 16, and
not-draining; Redis is not a readiness dependency. The API starts without a
Redis startup gate: WS4 Compose removes `redis` from API `depends_on` while
keeping the Redis service and API `REDIS_URL` for cache/monitoring only, and
uses `stop_grace_period: 20s` above the default `SHUTDOWN_TIMEOUT=15s`. Forge's
UI/BFF needs no new environment variables, ports, or health routes. The API keeps
WAHA isolation: only `WAHA_WEBHOOK_SECRET` and `WAHA_SESSION`
reach `api`; `WAHA_API_KEY` stays on `whatsapp-worker` and `waha-harness`,
`WAHA_BASE_URL` stays on `whatsapp-worker`, and `WAHA_WEBHOOK_URL` stays on
`waha-harness` until Anvil confirms a cache/probe design. Gate 3A is owner-parked
(e5508): `KNOWLEDGE_EMBEDDING_ENABLED=false`, FTS-only, hybrid/evaluation
parked, dark code disabled, no further provider/evaluation calls, and no
technical PASS or final 62-row test claimed.

The deterministic WAHA harness also exposes read-only WAHA-shaped
`GET /api/sessions` and `GET /api/sessions/{session}` with `X-Api-Key` auth and
the current session status. It is test-only and never talks to a live WAHA.

Monitoring thresholds are non-secret API-only settings with defaults
`MONITORING_QUEUE_AGE_WARN_SECONDS=300` and `MONITORING_WAHA_STALE_SECONDS=120`.
Compose supplies `${VAR:-default}` values and `scripts/local/generate-env.sh`
adds missing defaults to fresh or existing `.env.local` without overwriting
owner values. No monitoring variable is passed to `web`, workers, harnesses, or
`agent-runtime`.

`bash scripts/local/acceptance-admin.sh` is the test-only deterministic
takeover/admin/monitoring acceptance. In the merged repo its prerequisites are
present: migration `000016`, the admin/monitoring Go routes, Forge BFF
allowlist, and Anvil `whatsapp-worker`; CI's `local-stack` job runs it. The
script still prints `SKIP` and exits 0 only if a checkout is missing those
prerequisites, so pre-integration trees do not claim E2E. In the merged repo it
uses base Compose plus `docker-compose.waha-test.yml` and checks:

- existing canonical API/ADK/web liveness and readiness bodies (web
  `/api/health/live` and `/api/health/ready`); Redis stop leaves auth-first
  API/web readiness at 200;
- `local-admin` real TOTP enrollment and required admin/monitoring permissions;
- web AI -> human takeover -> web staff reply (`delivery: null`) and idempotent
  replay -> return-to-AI;
- unresolved-unit WAHA conversation fixture with deterministic AI reply;
- human-mode WAHA inbound fixture (SQL test state) persisted with inbound job
  `skipped`/`HUMAN_MODE`, no AI run, no outbox, no reply;
- WhatsApp staff reply outbox -> fake WAHA send/delivery ACK/idempotent replay,
  return-to-AI without old-message replay, and a new AI reply;
- monitoring snapshot healthy, stale on a backdated channel observation, partial
  on Redis stop while canonical API/web readiness remains 200, and degraded on
  WAHA disconnect; embedding reports disabled/FTS-only (Gate 3A parked, no PASS
  claimed); secret/content log scans.

`acceptance-admin.sh` is isolated from the persistent local stack by default:
project `alulum-local-core-accept`, volumes/network/images prefixed with that
project, and host ports `23000` (web), `28080` (api), `25432` (postgres),
`26379` (redis), and `28081` (WAHA control). Override with
`ALULUM_ACCEPT_PROJECT` and `ALULUM_ACCEPT_{WEB,API,PG,REDIS,WAHA_CONTROL}_PORT`;
the script rejects the persistent project name and default persistent ports.
It overrides the in-container `BETTER_AUTH_URL`/`AUTH_JWT_ISSUER`/
`CORS_ALLOWED_ORIGINS` for the disposable web origin, re-asserts its
disposable `ALULUM_LOCAL_*` interpolation after sourcing `.env.local`, rejects
`WAHA_BASE_URL`/`WAHA_WEBHOOK_URL` values that are not the local harness
endpoints, uses the guarded fresh-volume rule (`ACCEPT_RESET=1` only for this
acceptance project), and stops the stack unless `KEEP=1`. It never starts,
resets, or inspects the persistent `alulum-local-core` containers/volumes;
legacy containers/volumes and the optional real-WAHA volume are never touched.

## Gate 3A embedding worker and deterministic harness

`knowledge-embedding-worker` uses the same API image
(`alulum-local-core-api:local`) with entrypoint
`/app/knowledge-embedding-worker`. It depends only on `postgres` healthy and
`migrate` completed; it has no Redis dependency, no Redis environment, no host
port, and no knowledge storage mount (no `knowledgedata` volume). It runs on the
internal Compose network with `mem_limit: 256m`, `restart: unless-stopped`, and
`stop_grace_period: 170s` paired with
`KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT` (default `10s`) and batch `16`
(`16 x 10s = 160s` release budget with margin). Its healthcheck runs the binary
`/app/knowledge-embedding-worker healthcheck` (timeout `10s`, covering both 3s
config/PostgreSQL budgets), which exits 0 only when config loads and
PostgreSQL `SELECT 1` succeeds; it never calls any provider. Gate 3A
hybrid/evaluation is owner-parked (e5508): production/default remains FTS-only
with `KNOWLEDGE_EMBEDDING_ENABLED=false`, dark code stays disabled, no further
provider/evaluation calls are authorized, and no technical PASS or final 62-row
test is claimed. The worker image
packaging is conditional on the binaries:
`services/api/Dockerfile` builds and copies `/app/knowledge-embedding-worker`
and `/app/knowledge-embed` when
`services/api/cmd/knowledge-embedding-worker/main.go` and
`services/api/cmd/knowledge-embed/main.go` exist. Both are present in the
merged repo; the conditional branch keeps older checkouts buildable. The API
image also packages api, migrate, knowledge-worker, and WhatsApp-worker. These
binaries remain dark/unused for evaluation while Gate 3A is parked.

Shared Gate 3A provider settings are dark by default:
`KNOWLEDGE_EMBEDDING_ENABLED=false`,
`KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT=10s`,
`KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS=3`,
`KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE=200ms`,
`VOYAGE_API_BASE_URL=http://embedding-harness:8090/voyage`,
`NEURALWATT_API_BASE_URL=http://embedding-harness:8090/neuralwatt`, and blank
`VOYAGE_API_KEY=` / `NEURALWATT_API_KEY=`. The API additionally receives
`KNOWLEDGE_EMBEDDING_VECTOR_BUDGET=2s` (dark query-path config); the embedding worker
additionally receives `KNOWLEDGE_EMBEDDING_WORKER_OWNER=local-core-embedding-worker`,
`KNOWLEDGE_EMBEDDING_BATCH=16`, `KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS=5`,
`KNOWLEDGE_EMBEDDING_LEASE=60s`, `KNOWLEDGE_EMBEDDING_INTERVAL=2s`, and
`KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT=10s`. Provider settings are not passed to
`web`, `knowledge-worker`, `whatsapp-worker`, `waha-harness`, or
`embedding-harness`; the harness needs no credentials. These settings remain
dark configuration only while Gate 3A is parked.

`embedding-harness` runs `scripts/local/fake-embedding.mjs` (Node stdlib only)
on the existing `alulum-local-core-web-tools:local` image. It listens only on
the internal Compose network port `8090` (no host port), has no persistent
volume, mounts only the script read-only, and makes no network calls. It emulates
the exact Voyage `POST {baseURL}/embeddings` request
`{model,input,input_type,output_dimension}` and NeuralWatt
`POST {baseURL}/embeddings` request `{model,input,dimensions}` with bearer
auth, and returns the `{model,data:[{index,embedding}],usage}` response shape
with deterministic 1024-dimensional finite L2-normalized vectors. It rejects
missing auth, wrong paths/methods, mismatched provider/model, invalid
dimensions, unknown fields, and empty/invalid inputs; logs contain only safe
event/provider/model/count fields, never text, vectors, headers, or keys. Its
contract self-test runs without Docker:
`node scripts/local/fake-embedding-selftest.mjs`.

`scripts/local/generate-env.sh` emits and preserves the embedding defaults and
blank provider keys (mode 600), never generates or prints real provider
secrets, and never overwrites an existing user value. Real Voyage/NeuralWatt
credentials and external base URLs are out of scope while Gate 3A is parked;
no provider or evaluation calls are authorized, and none belong in the default
stack or CI.

Backfill/status/evaluation CLI flow is parked under owner park e5508: do not run
`backfill`, `requeue`, `evaluate`, hybrid retrieval, or the old embedding
acceptance hook, and do not claim a technical PASS or final 62-row evaluation.
Profiles seeded as candidates by migration `000015` remain inactive;
activation/cutover is not approved. The default/local CI contract keeps
`KNOWLEDGE_EMBEDDING_ENABLED=false`, FTS-only retrieval, dark code disabled, and
no further provider/evaluation calls.
Ownership boundary: Rig owns Compose/overrides, harness, env generation,
acceptance/reset scripts, Makefile, CI, local guide, and API Dockerfile worker
packaging; Anvil owns Go embedding providers, worker, backfill/evaluation CLI,
migration `000015`, hybrid retrieval, and OpenAPI/docs.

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
image. The default ADK image bakes `/app/packages/contracts` and sets
`AGENT_CONTRACTS_DIR=/app/packages/contracts` in image ENV. The A38/WAHA test
overrides intentionally bind-mount repository root contracts at `/contracts`
and set `AGENT_CONTRACTS_DIR=/contracts`; do not add a default Compose override
for that split. ADK local Compose healthcheck uses `/health/ready` (config and
engine health), not `/health/live`. No manual SQL writes, MFA bypass, RBAC
changes, or live provider calls are used by A38; the separate K9 worker
readiness SQL fixture is explicitly not A38.

Evidence files under `EVIDENCE_DIR` include `knowledge.txt`,
`knowledge-worker-fixture.txt`, and `knowledge-a38.txt` in addition to the
existing compose/migration/health/secret/legacy evidence.

## DLV-07 WAHA local stack

`waha-harness` runs `scripts/local/fake-waha.mjs` (Node stdlib only) on the
existing `alulum-local-core-web-tools:local` image. Its WAHA API listens on
internal port `3000` (not host-published). Its deterministic control endpoints
listen on container port `18081` on the shared internal network and are
host-published loopback-only as `127.0.0.1:18081:18081`; every `/__control/*`
request requires the generated test-only `X-WAHA-Control-Token` header matching
`WAHA_CONTROL_TOKEN`, so sibling containers cannot call control unauthenticated.
It has no persistent volume, no Redis, no database access, and no live
network/provider calls; only the read-only script bind mount is mounted.
`/health` and `/ping` return `200 {"status":"ok"}`. Logs contain safe
event/counter/ID/outcome fields only and never log API keys, control tokens,
HMAC secrets, headers, webhook bodies, or message text.

`whatsapp-worker` uses the same API image with entrypoint `/app/whatsapp-worker`
and binary healthcheck `["CMD", "/app/whatsapp-worker", "healthcheck"]`
(timeout `10s`): loads worker config and proves PostgreSQL `SELECT 1` with 3s
open/query budgets; it never calls WAHA/ADK and never logs secrets. The binary is
packaged from `services/api/cmd/whatsapp-worker`, which is present in the
merged repo; `services/api/Dockerfile` builds and copies it (with a conditional
fallback for an older checkout missing the file). Default Compose/local-up and
CI's `local-stack` job start and healthcheck the worker. It depends on
`postgres` healthy and `migrate` completed, publishes no host port, uses the
internal network only, has no Redis, and never receives `WAHA_WEBHOOK_SECRET`.
Default worker environment (matching section 5 of the Gate 3 contract):
`WAHA_SESSION=default`, `WAHA_BASE_URL=http://waha-harness:3000`,
`WAHA_HTTP_TIMEOUT=10s`, `WHATSAPP_WORKER_OWNER=local-core-whatsapp-worker`,
`WHATSAPP_WORKER_BATCH=5`, `WHATSAPP_WORKER_INTERVAL=2s`,
`WHATSAPP_WORKER_LEASE=30s`, `WHATSAPP_WORKER_RETRY_INTERVAL=5s`,
`WHATSAPP_WORKER_SHUTDOWN_TIMEOUT=25s`, `WHATSAPP_WORKER_MAX_ATTEMPTS=5`,
`stop_grace_period: 30s` (covers worst-case inbound `5 x 5s = 25s` and outbox
`WAHA_HTTP_TIMEOUT 10s + detached outbox transaction 10s = 20s`),
plus `DATABASE_URL`, `APP_ENV`, `LOG_LEVEL`, `AGENT_RUNTIME_URL`,
`AGENT_RUNTIME_SERVICE_TOKEN`, `AGENT_GO_INTERNAL_TOKEN`,
`AGENT_RUNTIME_TIMEOUT`, `WAHA_API_KEY`, and `WAHA_SESSION`.

Environment isolation: `api` receives only `WAHA_WEBHOOK_SECRET` and
`WAHA_SESSION` (never `WAHA_API_KEY`/`WAHA_CONTROL_TOKEN`); `whatsapp-worker`
receives no `WAHA_WEBHOOK_SECRET`/`WAHA_CONTROL_TOKEN`; `web` receives no
`WAHA_*` variables; `waha-harness` receives `WAHA_API_KEY`, `WAHA_WEBHOOK_SECRET`,
`WAHA_CONTROL_TOKEN`, `WAHA_WEBHOOK_URL`, and `WAHA_SESSION`.
`WAHA_WEBHOOK_URL` defaults to `http://api:8080/webhooks/whatsapp`.
`scripts/local/generate-env.sh` generates distinct random test-only values for
`WAHA_API_KEY`, `WAHA_WEBHOOK_SECRET`, and `WAHA_CONTROL_TOKEN` on fresh
creation and appends missing names with real random values on upgrade
(preserving existing values and mode 600; rejects unreplaced placeholders).
These secrets are never literal placeholders in a generated `.env.local`.

Test-only deterministic override:
`deployments/compose/docker-compose.waha-test.yml` applied only by
`scripts/local/acceptance-waha.sh` / `make local-waha-test`. It mounts
`services/api/test/e2e/deterministic_adk.py` and `packages/contracts`
read-only, sets `AGENT_CONTRACTS_DIR=/contracts` and deterministic ADK env, and
overrides worker values to `WHATSAPP_WORKER_OWNER=local-core-whatsapp-worker`,
`WHATSAPP_WORKER_BATCH=5`, `WHATSAPP_WORKER_INTERVAL=1s`,
`WHATSAPP_WORKER_LEASE=10s`, `WHATSAPP_WORKER_RETRY_INTERVAL=1s`,
`WHATSAPP_WORKER_SHUTDOWN_TIMEOUT=5s`, `WHATSAPP_WORKER_MAX_ATTEMPTS=5`, and
`WAHA_HTTP_TIMEOUT=2s`. These shortened values are test-only for the disposable
deterministic stack and do not redefine the production/default contract
(`25s` shutdown timeout, `30s` grace); acceptance asserts the base defaults
separately. No host ports change. Default `make local-up` and
`KNOWLEDGE_A38=0` never include these deterministic mounts or a live provider.
`acceptance-waha.sh` requires `services/api/cmd/whatsapp-worker/main.go`; it is
present in the merged repo, and CI's `local-stack` job runs
`make local-waha-test` (with a SKIP fallback only when that file is absent from
a checkout). Gate 3A embedding acceptance is parked (e5508) and is not a
current validation claim.

Optional manual real-WAHA override: `deployments/compose/docker-compose.waha.yml`
adds `waha-real` using pinned image `devlikeapro/waha:chrome-2026.11.1` (exact
version tag; observed digest documented in the local guide), loopback port
`127.0.0.1:18082:3000`, session volume
`alulum-local-core-wahasessiondata` at `/app/.sessions`, env mapping
`WAHA_API_KEY` to WAHA `WAHA_API_KEY` and `WAHA_WEBHOOK_SECRET` to
`WHATSAPP_HOOK_HMAC_KEY`, and points `whatsapp-worker` `WAHA_BASE_URL` to
`http://waha-real:3000`. It is never default and never CI. Live real-WAHA smoke
remains unverified and requires explicit Gate 6/owner action; manual smoke only
after owner-supplied credentials/QR pairing. First smoke validates the WAHA
envelope fields before any adapter mapping change. Never use it with live
customer data in automated tests. Stop with `make local-down`; remove the
optional volume only through guarded `make local-reset CONFIRM=1`.

Ownership: Rig owns Compose/overrides, harness/fixtures, env generation,
acceptance/reset scripts, Makefile, CI, local guide, and API Dockerfile worker
packaging. Anvil owns Go webhook/worker/knowledge authorization, migration
`000014`, OpenAPI, and Go tests.

Every Make target and documented Compose command passes
`--project-name alulum-local-core`; a hostile `COMPOSE_PROJECT_NAME` cannot
redirect the stack.

Full prerequisites, environment variables, startup order, health endpoints,
reset safety, legacy-resource isolation, and troubleshooting:
[`docs/delivery/LOCAL-DEVELOPMENT-GUIDE.md`](../../docs/delivery/LOCAL-DEVELOPMENT-GUIDE.md).
DLV-07 exact commands include
`ACCEPT_RESET=1 EVIDENCE_DIR=/tmp/waha-evidence make local-waha-test`
(explicit deterministic override, no live provider) and manual real-WAHA smoke
with `-f deployments/compose/docker-compose.yml -f
deployments/compose/docker-compose.waha.yml`.

Never use Compose `down -v`, any `prune`, or touch legacy Alulum
containers/volumes listed in the guide.
