# Local Development Guide — Core MVP Stack

Local-only, reproducible core stack for the Alulum AI Chatbot:

PostgreSQL + pgvector, Redis, Go migrations, Better Auth migrations, Go API,
Go knowledge worker, Go embedding worker (Gate 3A dark), deterministic
embedding harness, Go WhatsApp worker, deterministic WAHA harness, Python
ADK runtime, Next.js/BFF web, and a deterministic test-only seed.

The default stack is deterministic and live-provider-free. Gate 3A embedding
wiring is dark by default: `KNOWLEDGE_EMBEDDING_ENABLED=false`, provider API
keys are blank, and provider base URLs point at the local deterministic harness
(`embedding-harness`), so the default stack never calls Voyage or NeuralWatt.
The optional `docker-compose.waha.yml` real-WAHA override is manual only
(owner-supplied credentials/QR pairing) and is never started by default,
`make local-test`, `make local-waha-test`, `make local-embedding-test`, or CI.
Out of scope without a separate owner-approved evaluation check: live embedding
provider calls, Cloudflare R2/object storage (future; v1 uses filesystem
storage), OCR, notifications, Kubernetes, and production infrastructure.

## Prerequisites

- Docker Engine 24.0.6+ and Docker Compose v2.22+ (Docker Desktop/WSL2 is fine).
- `make`, `bash`, `curl`, `jq`, and `openssl` on the host (`nc` is not required).
- At least ~3 GiB free inside the Docker VM. The host in the original setup had
  ~11 GiB RAM with low free memory; the stack uses bounded memory limits and
  should not be treated as a production sizing baseline.
- The Makefile and acceptance script pass `--project-name alulum-local-core` to
  every Compose command. A hostile `COMPOSE_PROJECT_NAME` cannot redirect them.
- This stack only reads legacy container/volume metadata and running state.
  Starting, mounting, connecting to, querying, copying, renaming, deleting, or
  modifying legacy containers/volumes/databases is prohibited.

## Configure

```bash
make local-config
```

`scripts/local/generate-env.sh` creates `.env.local` atomically with `umask
077`: it substitutes every `__GENERATED_*__` placeholder into a temporary file
in the same directory, verifies none remain, sets mode 600, then renames it.
An `openssl`, `sed`, or substitution failure leaves no usable-looking
`.env.local`. It never overwrites an existing file, so the seeded password
stays stable. On an existing `.env.local` upgrade it atomically appends only
missing K9/local-seed/WAHA non-secret defaults and generates real random
test-only values for missing `WAHA_API_KEY`, `WAHA_WEBHOOK_SECRET`, and `WAHA_CONTROL_TOKEN`
(preserving all existing values, mode 600, rejecting literal placeholder
values). It never prints secret values. `local-up` fails clearly if `.env.local`
is missing. The same command emits and preserves Gate 3A non-secret embedding
defaults (`KNOWLEDGE_EMBEDDING_ENABLED=false`, provider base URLs pointing at
`http://embedding-harness:8090/voyage` and
`http://embedding-harness:8090/neuralwatt`, bounded worker settings) and leaves
`VOYAGE_API_KEY=` / `NEURALWATT_API_KEY=` blank. It never generates, prints, or
overwrites provider secrets; real provider keys or external base URLs are
owner-supplied only for a separate explicit evaluation checkpoint.

`AUTH_BOOTSTRAP_EMAIL`, `AUTH_BOOTSTRAP_PASSWORD`,
`LOCAL_SEED_STAFF_EMAIL`, and `LOCAL_SEED_STAFF_PASSWORD` are deliberately
obvious local test credentials. Never reuse them outside this stack. The LLM
key is readiness-only; no external model call is part of acceptance.

## Commands

| Command | Effect |
|---|---|
| `make local-config` | Create `.env.local` once, atomically, with random local secrets. |
| `make local-project-check` | Prove `COMPOSE_PROJECT_NAME=hostile` cannot override the CLI project name. |
| `make local-up` | Build missing images and start with `docker compose --project-name alulum-local-core up -d --wait`. |
| `make local-status` | Show Compose service state. |
| `make local-logs` | Show the last 200 log lines from every service. |
| `make local-test` | Run `scripts/local/acceptance.sh` (fresh volumes required). |
| `make local-waha-test` | Explicit test-only deterministic WAHA acceptance using `docker-compose.waha-test.yml`; the merged repo includes `services/api/cmd/whatsapp-worker`, built by the API image and started by default local Compose/CI. No live provider. |
| `make local-embed ARGS='status'` | Run the Gate 3A admin CLI (`knowledge-embed`) inside the API image; the merged repo includes `services/api/cmd/knowledge-embed`. Use `ARGS='backfill --profile <uuid> --dry-run'` first, then without `--dry-run`, or `ARGS='requeue --profile <uuid>'` / `ARGS='evaluate --manifest <path>'`. |
| `make local-embedding-test` | Explicit test-only deterministic embedding acceptance hook using `embedding-harness`; the merged repo includes `cmd/knowledge-embedding-worker` and `cmd/knowledge-embed`, and CI's `local-stack` job runs this target. Uses a guarded project reset (`ACCEPT_RESET=1`) and no live provider; a checkout without those binaries gets a clear SKIP fallback. |
| `make local-seed` | Re-run the idempotent seed job. |
| `make local-down` | Stop and remove project containers and network; **volumes are preserved**. |
| `make local-reset CONFIRM=1` | Remove only this project's containers, network, four core volumes, and the optional real-WAHA volume when present and project-labeled. |

`make local-test` defaults to stopping the stack at the end while preserving
volumes. `KEEP=1 make local-test` leaves it running. `ACCEPT_RESET=1 make
local-test` first resets only this project's own volumes. Because `local-test`
proves a fresh start, a second run without `ACCEPT_RESET=1` or a prior
`make local-reset CONFIRM=1` fails on existing project volumes.
`EVIDENCE_DIR=/absolute/path make local-test` additionally records Compose
status, health responses, migration version, legacy-state snapshots, and logs
after the secret assertion; the hosted CI job uploads that directory.

`ACCEPT_RESET=1 EVIDENCE_DIR=/tmp/waha-evidence make local-waha-test` runs the
explicit test-only deterministic WAHA flow (base Compose +
`docker-compose.waha-test.yml`): deterministic ADK, harness fixtures, persisted
inbound before AI, dedup, ACK monotonicity/ERROR terminal rule, 503 retry,
ambiguous timeout no-resend, API-key precedence, knowledge citation/exclusions,
session status, and log leak scan. It writes `waha.txt` evidence markers under
`EVIDENCE_DIR`, stops preserving named volumes unless `KEEP=1`, and never uses a
live WAHA/provider. The merged repo includes the Go worker at
`services/api/cmd/whatsapp-worker/main.go`; `services/api/Dockerfile` builds and
copies `/app/whatsapp-worker`, default Compose/local-up starts and healthchecks
`whatsapp-worker`, and CI's `local-stack` job runs `make local-waha-test`. The
script and CI retain a clear SKIP fallback only for an older checkout missing
that binary. Live real-WAHA smoke remains unverified and requires explicit
Gate 6/owner action; it is never default or CI.

A browser should use <http://localhost:13000>. The host port is bound to
`127.0.0.1`, and the Better Auth origin is `http://localhost:13000`; do not mix
`127.0.0.1` and `localhost` for authenticated browser requests.

## Environment variables

All values live in `.env.local`; `.env.local.example` documents names and
test-only placeholders. Every Compose command receives
`--project-name alulum-local-core`; every command except `local-reset` also
receives `--env-file .env.local`. `local-reset` intentionally uses
`COMPOSE_NO_ENV`, so it does not require `.env.local` and still works after the
file is deleted. It still requires `CONFIRM=1` and checks project labels and
names before removing anything.

| Variable | Used by | Purpose |
|---|---|---|
| `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB` | postgres | Local database bootstrap. |
| `DATABASE_URL` | migrate, api, auth-migrate, seed, web (`AUTH_DATABASE_URL`) | Internal PostgreSQL URL. |
| `REDIS_URL` | api | Internal Redis URL. |
| `BETTER_AUTH_URL` | web, auth-migrate | Host-visible origin; also Go JWT issuer. |
| `BETTER_AUTH_SECRET` | web, auth-migrate, seed | Better Auth signing secret. |
| `AUTH_INGRESS_SECRET` | web, auth-migrate, seed | Production-mode ingress secret (test value locally). |
| `AUTH_JWT_ISSUER`, `AUTH_JWT_AUDIENCE`, `AUTH_JWT_ALGORITHM` | web, api, auth-migrate, seed | JWT contract shared by Better Auth and Go. |
| `AUTH_JWT_JWKS_URL` | api | Internal JWKS URL (`http://web:3000/api/auth/jwks`). |
| `GO_API_INTERNAL_URL` | web | Internal Go API URL for the BFF and health route. |
| `AGENT_RUNTIME_URL` | api | Internal ADK URL. |
| `AGENT_RUNTIME_SERVICE_TOKEN` | api, agent-runtime | Same value as ADK `AGENT_INTERNAL_TOKEN`. |
| `AGENT_GO_INTERNAL_TOKEN` | api, agent-runtime | Internal knowledge endpoint token. |
| `AGENT_LLM_API_KEY`, `AGENT_LLM_MODEL` | agent-runtime | Test-only readiness values. |
| `AGENT_GO_API_BASE_URL` | agent-runtime | Internal Go API URL. |
| `WAHA_SESSION` | api, whatsapp-worker, waha-harness | Session name; default `default`. |
| `WAHA_BASE_URL` | whatsapp-worker | Default `http://waha-harness:3000`; real override sets `http://waha-real:3000`. Never API/web. |
| `WAHA_WEBHOOK_URL` | waha-harness | Default `http://api:8080/webhooks/whatsapp`. |
| `WAHA_HTTP_TIMEOUT` | whatsapp-worker | Default `10s`; deterministic override `2s`. |
| `WAHA_API_KEY` | whatsapp-worker, waha-harness, optional real-WAHA | Generated random test-only secret; never API/web, never literal placeholder. |
| `WAHA_WEBHOOK_SECRET` | api, waha-harness, optional real-WAHA `WHATSAPP_HOOK_HMAC_KEY` | Generated random test-only secret; never whatsapp-worker/web, never literal placeholder. |
| `WAHA_CONTROL_TOKEN` | waha-harness only | Generated random test-only secret sent as `X-WAHA-Control-Token` for all `/__control/*`; never API/worker/web, never literal placeholder. |
| `WHATSAPP_WORKER_OWNER`, `_BATCH`, `_INTERVAL`, `_LEASE`, `_RETRY_INTERVAL`, `_SHUTDOWN_TIMEOUT`, `_MAX_ATTEMPTS` | whatsapp-worker | Defaults `local-core-whatsapp-worker`, `5`, `2s`, `30s`, `5s`, `10s`, `5`; deterministic override `5`, `1s`, `10s`, `1s`, `5s`, `5`. |
| `KNOWLEDGE_EMBEDDING_ENABLED` | api, knowledge-embedding-worker | Dark feature flag; default `false` (FTS-only). Only the isolated embedding acceptance hook overrides it in-process for its test stack; default acceptance and normal CI keep it false. |
| `VOYAGE_API_BASE_URL`, `NEURALWATT_API_BASE_URL` | api, knowledge-embedding-worker | Defaults `http://embedding-harness:8090/voyage` and `http://embedding-harness:8090/neuralwatt` (local harness only). Never web/knowledge-worker/whatsapp-worker. |
| `VOYAGE_API_KEY`, `NEURALWATT_API_KEY` | api, knowledge-embedding-worker | Blank/unset by default in generated local env; real values are owner-supplied for explicit evaluation only, never committed or printed. Never web/knowledge-worker/whatsapp-worker/waha-harness/embedding-harness. |
| `KNOWLEDGE_EMBEDDING_VECTOR_BUDGET`, `KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT`, `KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS`, `KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE` | api, knowledge-embedding-worker | Bounded provider/query controls; defaults `2s`, `10s`, `3`, `200ms`. API uses vector budget for query embedding; both use provider timeout/retry settings. |
| `KNOWLEDGE_EMBEDDING_WORKER_OWNER`, `KNOWLEDGE_EMBEDDING_BATCH`, `KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS`, `KNOWLEDGE_EMBEDDING_LEASE`, `KNOWLEDGE_EMBEDDING_INTERVAL`, `KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT` | knowledge-embedding-worker | Defaults `local-core-embedding-worker`, `16`, `5`, `60s`, `2s`, `10s`. No Redis, no knowledge storage mount. |
| `AUTH_BOOTSTRAP_*` | seed | Deterministic local Super Admin identity (MFA-gated by design). |
| `LOCAL_SEED_STAFF_EMAIL`, `LOCAL_SEED_STAFF_PASSWORD` | seed | Deterministic scoped staff identity used for local BFF round-trips. |
| `NODE_ENV`, `AUTH_E2E_ALLOW_INSECURE_HTTP`, `AUTH_E2E_TEST_MODE`, `AUTH_EMAIL_TEST_CAPTURE_PATH` | web, auth-migrate, seed | Local HTTP and email-capture test toggles. |

Test email capture is allowed only when `AUTH_E2E_TEST_MODE=true`, the capture
path is non-empty, **and** either `BETTER_AUTH_URL` has a loopback origin
(`localhost`, `127.0.0.1`, or `[::1]`) or `CI=true` marks a CI test runtime.
The local stack uses `http://localhost:13000`; the hosted B1 browser gate uses
`CI=true` with its HTTPS `host.docker.internal` origin. A production origin
with the test flag and capture path but neither condition fails closed to the
real email transport instead of capturing.

Container-internal URLs use Compose service names (`postgres`, `redis`, `api`,
`agent-runtime`, `whatsapp-worker`, `waha-harness`, `web`), not host names. Do
not point this stack at `host.docker.internal`; it is not needed and is
unreliable on Docker Desktop.

WAHA isolation rules: API receives only `WAHA_WEBHOOK_SECRET` and
`WAHA_SESSION`; whatsapp-worker receives `DATABASE_URL`, `APP_ENV`, `LOG_LEVEL`,
ADK/internal tokens, `AGENT_RUNTIME_TIMEOUT`, `WAHA_BASE_URL`, `WAHA_API_KEY`,
`WAHA_SESSION`, `WAHA_HTTP_TIMEOUT`, and all `WHATSAPP_WORKER_*` values, never
`WAHA_WEBHOOK_SECRET`; web receives no `WAHA_*` variables; waha-harness
receives `WAHA_API_KEY`, `WAHA_WEBHOOK_SECRET`, `WAHA_CONTROL_TOKEN`,
`WAHA_WEBHOOK_URL`, and `WAHA_SESSION`; only waha-harness receives
`WAHA_CONTROL_TOKEN`. `scripts/local/fake-waha.mjs` logs only safe
event/counter/ID/outcome fields and never logs API keys, control tokens, HMAC
secrets, headers, webhook bodies, or message text.

## Ports and exposure

| Service | Host binding | Container port | Notes |
|---|---|---|---|
| web | `127.0.0.1:13000` | 3000 | Browser URL `http://localhost:13000`. |
| api | `127.0.0.1:18080` | 8080 | Debug/health access only. |
| postgres | `127.0.0.1:55432` | 5432 | Loopback only. |
| redis | `127.0.0.1:56379` | 6379 | Loopback only. |
| agent-runtime | none | 8081 | Internal Compose network only. |
| whatsapp-worker | none | — | Internal Compose network only; no host port. |
| knowledge-embedding-worker | none | — | Internal Compose network only; no host port, no knowledge storage mount. |
| embedding-harness | none | 8090 | Internal Compose network only; no host port, no persistent volume, read-only script mount. |
| waha-harness | `127.0.0.1:18081` | 18081 control | Host publish is loopback-only; control on internal network requires `X-WAHA-Control-Token`. WAHA API port 3000 is internal only. No persistent volume. |
| waha-real (optional override only) | `127.0.0.1:18082` | 3000 | Manual real-WAHA smoke only; never default or CI. |

No service publishes on `0.0.0.0`. The Compose network is
`alulum-local-core-internal`; core named volumes are
`alulum-local-core-pgdata`, `alulum-local-core-redisdata`,
`alulum-local-core-agentdata`, and `alulum-local-core-knowledgedata`. Optional
real-WAHA override volume: `alulum-local-core-wahasessiondata` (defined only in
`docker-compose.waha.yml`).

## Health endpoints

| Service | Endpoint | Expected |
|---|---|---|
| PostgreSQL | `pg_isready -U alulum -d alulum` | exit 0 |
| Redis | `redis-cli ping` | `PONG` |
| API | `GET /health/live` | 200 `{"status":"ok"}` |
| API | `GET /health/ready` | 200 `{"status":"ready"}` when PostgreSQL, schema, and Redis are ready (schema version 16, the latest embedded migration) |
| ADK | `GET /health/live` | 200 `{"status":"ok","service":"agent-runtime"}` |
| ADK | `GET /health/ready` | 200 `{"status":"ready"}` when config and engine initialize |
| whatsapp-worker | `/app/whatsapp-worker healthcheck` | exit 0 when PostgreSQL `SELECT 1` succeeds (3s timeout); never calls WAHA/ADK; never logs secrets |
| knowledge-embedding-worker | `/app/knowledge-embedding-worker healthcheck` | exit 0 when config loads and PostgreSQL `SELECT 1` succeeds (3s open + 3s query budgets, Compose timeout 10s); never calls providers; never logs secrets |
| embedding-harness | `GET /health`, `GET /ping` | 200 `{"status":"ok"}`; deterministic local only |
| waha-harness | `GET /health`, `GET /ping` | 200 `{"status":"ok"}` regardless session |
| web | `GET /api/health` | 200 `{"status":"ok"}` only when web can reach Go `GET /health/ready` (PostgreSQL, Redis, and schema), not merely process liveness |

`/api/health` returns only a generic 503 on failure; it does not expose
dependency names, diagnostics, or secrets.

## Startup order

1. `postgres` and `redis` start and become healthy.
2. `migrate` (Go API image, `/app/migrate -direction up`) applies Go migrations
   and exits. Expected version: **16** (latest embedded migration, including
   `000014_whatsapp_waha`, `000015_knowledge_embeddings`, and
   `000016_human_takeover_admin_read`).
3. `auth-migrate` (web tools image, `node --experimental-strip-types
   scripts/auth-migrate.ts`) creates/repairs the Better Auth `auth` schema and
   exits. It runs after Go migrations so the shared trigger migration sees the
   final schema.
4. `seed` (web tools image) runs `npm run auth:bootstrap`, then
   `scripts/local-seed-unit.ts`, then `scripts/local-seed-staff.ts`. It creates
   the deterministic Super Admin, the `LOCAL-CORE` education unit, and the
   scoped staff identity. It is idempotent: a repeated run resumes the
   completed bootstrap and never resets the password or duplicates rows.
5. `api` starts after both migration jobs complete and PostgreSQL/Redis are
   healthy. Its healthcheck is `GET /health/ready` (PostgreSQL + Redis + schema),
   so `depends_on: api: service_healthy` gates on readiness.
6. `agent-runtime` starts after the API is healthy, uses `/data` on
   `alulum-local-core-agentdata`, and becomes healthy.
7. `whatsapp-worker` starts after PostgreSQL is healthy and `migrate`
   completes; it does not depend on Redis or auth-migrate. `waha-harness` runs
   the deterministic Node harness on the internal network with control port
   `18081` (host-published loopback-only, token-gated with
   `X-WAHA-Control-Token`). The worker uses `/app/whatsapp-worker healthcheck`.
   `embedding-harness` runs `scripts/local/fake-embedding.mjs` on the internal
   network port `8090` (no host port, no persistent volume). The merged repo
   includes `services/api/cmd/knowledge-embedding-worker` and
   `services/api/cmd/knowledge-embed`; `knowledge-embedding-worker` starts
   after PostgreSQL is healthy and `migrate` completes, with no Redis and no
   knowledge storage mount. Default Compose/CI start and healthcheck it, and
   acceptance also checks its static wiring. If a checkout lacks those
   binaries, acceptance prints a clear SKIP only for that runtime worker.
8. `web` starts after API readiness, ADK health, Better Auth migration, and
   `seed` completion. `/api/health` proxies Go `/health/ready`, so web
   readiness also means API readiness.

One-shot jobs use `restart: "no"`. The API and web never run migrations
automatically.

## Seed identities

The seed job is deterministic and idempotent. It does not reset passwords or
duplicate rows on repeated `local-up`.

Super Admin (existing Better Auth bootstrap mechanism):

- Email: value of `AUTH_BOOTSTRAP_EMAIL` (`super-admin@example.test` by default).
- Password: value of `AUTH_BOOTSTRAP_PASSWORD` (obvious local test value).
- Application role: `super_admin` with `system` and `all_units` scopes.
- Existing auth rules require MFA enrollment for this role, so a fresh local
  browser session is redirected to MFA setup. That rule is intentionally not
  bypassed.

Scoped staff identity (local acceptance round-trip):

- Email: value of `LOCAL_SEED_STAFF_EMAIL` (`local-staff@example.test`).
- Password: value of `LOCAL_SEED_STAFF_PASSWORD`.
- Application role: `authorized_staff` with a `unit` scope on `LOCAL-CORE`.
- This role does not require MFA and has conversation create/read/reply and
  education-unit read permissions, so acceptance can exercise the web BFF
  without weakening auth or RBAC rules.

Education unit: `LOCAL-CORE` / `Local Core Test Unit`
(`21000000-0000-4000-8000-000000000001`).

Acceptance verifies the Super Admin role exists, signs in as the scoped staff
identity through the web BFF, reads `/api/v1/auth/me`, creates a conversation
for the local unit, and reads it back.

## Safe stop vs destructive reset

- `make local-down` removes containers and the project network but keeps the
  four core named volumes (and optional real-WAHA volume when present). Data
  survives.
- `make local-reset CONFIRM=1` prints the exact resources and volumes it will
  remove, verifies each volume's Compose project label and name prefix, and
  removes only:
  - project `alulum-local-core` containers (including
    `knowledge-embedding-worker`, `embedding-harness`, `whatsapp-worker`,
    `waha-harness`, and `waha-real` when present) and network;
  - `alulum-local-core-pgdata`;
  - `alulum-local-core-redisdata`;
  - `alulum-local-core-agentdata`;
  - `alulum-local-core-knowledgedata`;
  - optional `alulum-local-core-wahasessiondata` only when it exists and has
    project label/name prefix.
- Never use Compose `down -v`, `docker system prune`, `docker volume prune`, or
  wildcard `docker volume rm`. Legacy volumes may hold unknown data. This stack
  and its acceptance scripts do not use those commands.

## Legacy data isolation

Read-only container/volume metadata and running-state checks are allowed.
Never start, mount, connect to, query, copy data from, rename, delete, or
otherwise modify these legacy resources or their databases:

Containers:

- `alulum-local-postgres`
- `alulum-local-redis`
- `alulum-p83g-pg`
- `alulum-p83g-cross-runtime`
- `alulum-p83i-pg`
- `alulum-p83i-full-runtime`
- `p84e1r4-devcheck`
- `waha`

Volumes:

- `alulum-local-postgres-data`
- `alulum-local-redis-data`
- `alulum-agent-runtime-data`
- `alulum-p83g-cross-data`
- `alulum-p83g-envfile-data`
- `alulum-p83i-full-data`
- `alulum-p81-pgdata-20261203`

Also never touch anonymous volumes attached to those containers. The only
legacy access in this stack and its acceptance scripts is read-only container
state comparison (and project-label checks on the four core volumes plus the
synthetic optional real-WAHA volume during reset acceptance); a change in legacy
container state fails acceptance.

## Troubleshooting

### Missing `.env.local`

`make local-up` exits with `missing .env.local: run 'make local-config' first`.
Run `make local-config`. Do not hand-copy `.env.local.example`; generated
secrets must match the URLs in the same file.

### Recreating `.env.local` with initialized volumes

Deleting or recreating `.env.local` while the project volumes exist generates a
new PostgreSQL password in the file, but the existing
`alulum-local-core-pgdata` volume keeps the old password. The API and auth
containers then fail to authenticate to PostgreSQL.

**Safe recovery destroys the current local stack data.** Run, in order:

```bash
make local-reset CONFIRM=1   # removes only the four alulum-local-core core volumes (+ optional labeled WAHA volume when present)
make local-config            # creates a new .env.local
make local-up
```

`local-reset` prints the resources first, checks each volume's Compose project
label and name prefix, and refuses anything outside this project. Never delete,
reuse, mount, or reset a legacy volume to recover this stack.

`local-reset` does not require `.env.local`, so it also works after the file
was already deleted. It still checks `CONFIRM=1` first.

### Port already in use

Check `127.0.0.1` ports `13000`, `18080`, `55432`, `56379`, and `18081`
(harness control; optional manual real WAHA adds `18082`). Do not stop
unrelated containers. Change the host-side port in
`deployments/compose/docker-compose.yml` only if you understand the matching
origin/JWT/harness assumptions, or stop the process using the port.

### Go migration failure

Inspect `make local-logs` and `docker compose --project-name alulum-local-core
-f deployments/compose/docker-compose.yml --env-file .env.local logs migrate`.
Confirm PostgreSQL is healthy and `DATABASE_URL` is the internal
`postgres:5432` URL. Migration and seed jobs are one-shot; `make local-seed`
does not run Go migrations. A dirty schema requires a project reset, not manual
SQL against legacy data.

### Auth/JWKS mismatch

The Go API must see exactly the same issuer and audience as Better Auth:
`AUTH_JWT_ISSUER=BETTER_AUTH_URL` and `AUTH_JWT_AUDIENCE=alulum-go-api`.
`AUTH_JWT_JWKS_URL` is the internal URL `http://web:3000/api/auth/jwks`.
Symptom: `/api/v1/auth/me` returns 401/503 after sign-in. Check web readiness
first, then API logs, then `docker compose --project-name alulum-local-core -f
deployments/compose/docker-compose.yml --env-file .env.local exec -T api wget
-qO- http://web:3000/api/auth/jwks`.

### ADK readiness fails

`/health/ready` returns 503 when `AGENT_INTERNAL_TOKEN`,
`AGENT_GO_INTERNAL_TOKEN`, or `AGENT_LLM_API_KEY` is empty, or the engine cannot
initialize. The key only needs to be non-empty for local readiness. Check
`make local-logs` and confirm `agentdata` is mounted at `/data`.

### Docker Desktop memory pressure

The stack caps memory at roughly 512 MiB (postgres), 96 MiB (redis), 256 MiB
(api), 256 MiB (whatsapp-worker), 256 MiB (knowledge-embedding-worker),
128 MiB (embedding-harness), 128 MiB (waha-harness), 640 MiB (ADK), 512 MiB
(web), and small one-shot jobs. If Docker Desktop is starved, stop unrelated
containers you own, reduce build concurrency, and retry. Do not run `prune`.
The original host had ~1 GiB free before Docker started; a full start may be
slow on such a host.

### `host.docker.internal` limitations

This stack deliberately uses Compose DNS names. `host.docker.internal` resolves
to the Docker Desktop gateway and differs between hosts; do not use it for
service-to-service URLs. If you need host access from a container, use the
bridge gateway explicitly and document it; the acceptance gate does not.

### Log inspection

```bash
make local-logs
docker compose --project-name alulum-local-core -f deployments/compose/docker-compose.yml --env-file .env.local logs --no-color migrate auth-migrate seed
```

Acceptance greps the logs for each non-empty configured secret it asserts,
including the PostgreSQL password, database URL, Better Auth/ingress/agent
tokens, bootstrap password, staff password, both bootstrap tokens, and
test-only `WAHA_API_KEY`/`WAHA_WEBHOOK_SECRET`/`WAHA_CONTROL_TOKEN`, and fails
if one appears. It skips only variables that are empty. `VOYAGE_API_KEY` and
`NEURALWATT_API_KEY` are asserted empty in default local acceptance, so no
provider secret is expected in default logs; never put real keys in generated
local env for acceptance. `acceptance-waha.sh` additionally scans service logs
and harness state for WAHA secrets and fixture message text markers; none may
appear.

### Identify only this project's resources

```bash
docker compose --project-name alulum-local-core -f deployments/compose/docker-compose.yml --env-file .env.local ps -a
docker volume ls --filter label=com.docker.compose.project=alulum-local-core
docker network ls --filter name=alulum-local-core-internal
```

Do not start, connect to, modify, or remove resources whose Compose project
label or name is not `alulum-local-core`.

## Base image tags and observed digests

The Compose file and Dockerfiles use mutable tags. This stack does **not**
enforce immutable base images or pin by digest. A mutable tag such as
`pgvector/pgvector:pg16` can resolve to a different image later. The digests
below are observations only, recorded on 2026-12-07 (`linux/amd64`) unless
noted otherwise:

| Image | Digest |
|---|---|
| `pgvector/pgvector:pg16` | `sha256:484e838076e04939d27d3e176e91c86eea96236126023be8d3059761122e579f` |
| `redis:7-alpine` | `sha256:6ab0b6e7381779332f97b8ca76193e45b0756f38d4c0dcda72dbb3c32061ab99` |
| `node:22.23.5-bookworm-slim` | `sha256:be979e5523c76fa4d5ca4ebd3099078f220aa47ec39c48ad5b5df9314debd6eb` |
| `golang:1.26.12-alpine` (re-observed 2026-12-15) | `sha256:d8fb4fff81351d1107e8cf6e1e542e556dcb78bb55e70631c65813e4a4e685dd` |
| `alpine:3.22` | `sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f` |
| `python:3.11-slim` | `sha256:7032841967d07aa3353905945dc186901c89b6b319c61425f4439f677a4a8a34` |
| `devlikeapro/waha:chrome-2026.11.1` (optional real override only; observed 2026-12-16) | manifest `sha256:f07838f2fc0f48982329d339117887d004555c0860dc1d2dc01cfe79e00a9323`; `linux/amd64` image `sha256:0527b8d44831c1ba2f473bfd740bfc562f1d675b7f630bfd5d3314f54f6a0e86` |

The application images are built locally:
`alulum-local-core-api:local`, `alulum-local-core-agent:local`,
`alulum-local-core-web:local`, and `alulum-local-core-web-tools:local`.
`docker-compose.waha.yml` pins WAHA by exact version tag, not by digest, in
line with the stack's mutable-tag policy; the observed digest above is
documentation only and no CI run pulls or starts real WAHA.

## Gate 3A embeddings (dark local mode)

Gate 3A is wired dark by default and does not change default retrieval
(FTS-only). The default environment has:

- `KNOWLEDGE_EMBEDDING_ENABLED=false`
- `VOYAGE_API_BASE_URL=http://embedding-harness:8090/voyage`
- `NEURALWATT_API_BASE_URL=http://embedding-harness:8090/neuralwatt`
- blank `VOYAGE_API_KEY=` and `NEURALWATT_API_KEY=`
- bounded controls: `KNOWLEDGE_EMBEDDING_VECTOR_BUDGET=2s`,
  `KNOWLEDGE_EMBEDDING_PROVIDER_TIMEOUT=10s`,
  `KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS=3`,
  `KNOWLEDGE_EMBEDDING_PROVIDER_RETRY_BASE=200ms`,
  `KNOWLEDGE_EMBEDDING_WORKER_OWNER=local-core-embedding-worker`,
  `KNOWLEDGE_EMBEDDING_BATCH=16`, `KNOWLEDGE_EMBEDDING_MAX_ATTEMPTS=5`,
  `KNOWLEDGE_EMBEDDING_LEASE=60s`, `KNOWLEDGE_EMBEDDING_INTERVAL=2s`, and
  `KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT=10s`.

`embedding-harness` runs `scripts/local/fake-embedding.mjs` (Node stdlib only)
on the existing local web-tools image, internal port `8090`, no host port, no
persistent volume, read-only script mount, and no network calls. It validates
bearer auth and implements the exact Voyage (`POST {baseURL}/embeddings` with
`model`, `input`, `input_type`, `output_dimension=1024`) and NeuralWatt
(`POST {baseURL}/embeddings` with `model`, `input`, `dimensions=1024`) request
shapes used by Anvil's provider adapters. Responses include deterministic
1024-dimensional finite L2-normalized vectors and token usage; logs contain only
safe event/provider/model/count fields. Run the no-Docker contract check with:

```bash
node scripts/local/fake-embedding-selftest.mjs
```

`knowledge-embedding-worker` uses the API image, entrypoint
`/app/knowledge-embedding-worker`, PostgreSQL-only dependencies (no Redis, no
knowledge storage mount), and a `/app/knowledge-embedding-worker healthcheck`
command that proves config/PostgreSQL `SELECT 1` without calling providers. The
merged repo includes `services/api/cmd/knowledge-embedding-worker` and
`services/api/cmd/knowledge-embed`; `services/api/Dockerfile` builds and copies
both when present (the conditional keeps older checkouts buildable).
Migration `000015` seeds candidate profiles
(`11111111-1111-4111-8111-111111111111` voyage-4-lite primary,
`22222222-2222-4222-8222-222222222222` qwen3-embedding-8b fallback, and
`33333333-3333-4333-8333-333333333333` voyage-4 evaluation), all inactive until
a separate owner activation checkpoint. Backfill/status/requeue/evaluate flow
(always dry-run first):

```bash
make local-config
make local-up
make local-embed ARGS='status'
make local-embed ARGS='backfill --profile 11111111-1111-4111-8111-111111111111 --dry-run'
make local-embed ARGS='backfill --profile 11111111-1111-4111-8111-111111111111'
make local-embed ARGS='requeue --profile 11111111-1111-4111-8111-111111111111'
make local-embed ARGS='evaluate --manifest <manifest.json> --output <report.json>'
```

`--dry-run` must make no provider calls and only report counts; default local
acceptance asserts flag false, blank provider keys, local-harness URLs, no host
port, no Redis, and no storage mount for the embedding worker, and writes
`$EVIDENCE_DIR/embedding.txt`. In the merged repo the required Gate 3A binaries
are present, so `make local-test` checks the runtime worker and
`ACCEPT_RESET=1 make local-embedding-test` creates a test-only published fixture,
activates the primary profile only in the disposable project database, proves
backfill dry-run enqueues nothing, runs the backfill and worker through the
local fake provider, verifies a 1024-dimensional stored vector with matching
content hash, and proves the API hybrid search returns that chunk (the query
has no FTS match, so the vector path is exercised). It scans service logs for
ephemeral provider keys and fixture content. If a checkout lacks those
binaries, acceptance and `make local-embedding-test` print a clear SKIP fallback
for the runtime step. No live provider evaluation runs in CI or local
acceptance. Real provider credentials or external base URLs require a separate
owner-approved evaluation checkpoint and must never be committed or logged.

## DLV-07 WAHA local deterministic stack and optional real smoke

Default `make local-up` and `make local-test` include `whatsapp-worker` and
`waha-harness`, but never a live provider. `waha-harness` runs
`scripts/local/fake-waha.mjs` on the existing
`alulum-local-core-web-tools:local` image with internal API port `3000` (not
host-published), control port `18081` on the shared internal network that is
host-published only on loopback `127.0.0.1:18081:18081`, and no persistent volume
(only a read-only bind mount of the script). It exposes `GET /health` and
`GET /ping` returning `200 {"status":"ok"}`, deterministic `POST /api/sendText`
with exact validation precedence and scripted `success|status|timeout` steps,
and control endpoints `POST /__control/reset`, `GET /__control/state`,
`POST /__control/outbound-sequence`, `POST /__control/emit` (`message`,
`message.ack`, `session.status` with WAHA envelope and raw-body HMAC-SHA512),
and `POST /__control/probe-auth`. Every `/__control/*` request must present
`X-WAHA-Control-Token` matching the generated test-only `WAHA_CONTROL_TOKEN`;
missing/wrong-token requests return `401 {"error":"unauthorized"}` without
mutating state or emitting webhooks, including from sibling containers on the
internal network. Control rejects unknown fields with `400`. The harness never
logs API keys, control tokens, HMAC secrets, headers, webhook bodies, raw
message text, or fixture message markers.

Deterministic WAHA acceptance uses only the explicit test override
`deployments/compose/docker-compose.waha-test.yml` via
`scripts/local/acceptance-waha.sh` / `make local-waha-test`. It mounts
`services/api/test/e2e/deterministic_adk.py` and `packages/contracts`
read-only, sets deterministic ADK env, applies exact worker overrides
(`WHATSAPP_WORKER_OWNER=local-core-whatsapp-worker`, batch `5`, interval `1s`,
lease `10s`, retry interval `1s`, shutdown timeout `5s`, max attempts `5`,
`WAHA_HTTP_TIMEOUT=2s`), keeps all host ports unchanged, and stops preserving
the four core volumes unless `KEEP=1`. Evidence markers are written to
`EVIDENCE_DIR/waha.txt`. Default `local-test`, `KNOWLEDGE_A38=0`, and CI never
include these mounts or a live provider; the merged repo includes
`services/api/cmd/whatsapp-worker/main.go`, so CI's `local-stack` job runs this
WAHA step (with a SKIP fallback only when that binary is absent from a checkout).

Optional real-WAHA manual smoke only (never default, never CI, owner-supplied
credentials/QR pairing; no production or legacy resources). Live real-WAHA
smoke remains unverified and requires explicit Gate 6/owner action before use:
```bash
make local-config
docker compose --project-name alulum-local-core \
  -f deployments/compose/docker-compose.yml \
  -f deployments/compose/docker-compose.waha.yml \
  --env-file .env.local config --quiet
docker compose --project-name alulum-local-core \
  -f deployments/compose/docker-compose.yml \
  -f deployments/compose/docker-compose.waha.yml \
  --env-file .env.local up -d
```
The override adds `waha-real` on pinned image
`devlikeapro/waha:chrome-2026.11.1` (observed digest above; exact tag pinned,
stack policy does not enforce digest pins), loopback port
`127.0.0.1:18082:3000`, session volume
`alulum-local-core-wahasessiondata` at `/app/.sessions`, env mapping
`WAHA_API_KEY` to WAHA `WAHA_API_KEY` and `WAHA_WEBHOOK_SECRET` to
`WHATSAPP_HOOK_HMAC_KEY`, and worker `WAHA_BASE_URL=http://waha-real:3000`.
First real smoke validates WAHA envelope fields (`id` for all three events, ACK
`ack`/`ackName`, `session.status` payload/status, `/health`/`/ping`,
`sendText` response ID shape) before any adapter mapping change; live provider
calls and QR pairing stay manual and are never committed or logged. Stop with
`make local-down`; clean up with guarded `make local-reset CONFIRM=1` (removes
the optional volume only if it exists and carries the project label) or
`acceptance-waha.sh`/`reset-acceptance.sh` for the deterministic path.

Ownership boundary: Rig owns Compose/overrides, harness/fixtures, env
generation, acceptance/reset scripts, Makefile, CI, local guide, and
`services/api/Dockerfile` worker packaging; Anvil owns Go webhook/worker logic,
knowledge authorization, migration `000014`, OpenAPI, and Go tests. The default
stack remains deterministic and live-provider-free.

## Hosted CI coverage

`.github/workflows/ci.yml` runs a bounded `local-stack` job on pull requests and
pushes. It generates a disposable `.env.local` (and verifies fresh/upgrade env
generation, secret preservation including the Gate 3A defaults and blank
provider keys, mode 600, and literal placeholder rejection in a temp copy),
checks shell syntax with `bash -n scripts/local/*.sh` and
`node --check scripts/local/fake-waha.mjs scripts/local/fake-embedding.mjs`,
runs `node scripts/local/fake-embedding-selftest.mjs`, checks the Dockerfile
conditional packaging lines for the Gate 3A binaries, validates rendered
default Compose shape (four core volumes, no optional volume/`waha-real`,
loopback-only ports, worker/harness shapes including dark embedding worker and
local embedding harness with empty provider keys, API/worker/web WAHA env
isolation, embedding provider env isolation, no deterministic mounts), validates
rendered `docker-compose.waha-test.yml` and `docker-compose.waha.yml` shapes,
proves `COMPOSE_PROJECT_NAME=hostile make local-project-check` cannot redirect the
project, and proves `make local-reset` without `CONFIRM=1` exits non-zero
before touching Docker. In the merged repo the Gate 3A embedding binaries are
present, so it first runs `ACCEPT_RESET=1 make local-embedding-test` (with a
clear SKIP fallback only for a checkout missing those binaries). It then runs
the isolated core acceptance stack with
`ACCEPT_RESET=1 EVIDENCE_DIR=... make local-test`. Because
`services/api/cmd/whatsapp-worker/main.go` is present in the merged repo, it
next runs `ACCEPT_RESET=1 make local-waha-test` (same SKIP fallback if that
binary is absent). It also runs
`ACCEPT_RESET=1 bash scripts/local/acceptance-admin.sh` against the disposable
acceptance project for deterministic takeover/admin/monitoring. Embedding
acceptance starts a subset stack that does not create the `agentdata` volume,
so it is ordered before the full-stack acceptances and never last before the
reset proof. It never starts real WAHA or calls live embedding providers in CI.
Finally it runs `scripts/local/reset-acceptance.sh`,
which creates a synthetic project-labeled
`alulum-local-core-wahasessiondata`, invokes
`COMPOSE_PROJECT_NAME=hostile CONFIRM=1 make local-reset`, and proves the four
project volumes plus synthetic optional volume existed/removed, that only
project resources were removed, and that non-project
volumes/containers/networks and every legacy container state are unchanged.
The job remains part of the required `integration-required` aggregate.
