# Local Development Guide — Core MVP Stack

Local-only, reproducible core stack for the Alulum AI Chatbot:

PostgreSQL + pgvector, Redis, Go migrations, Better Auth migrations, Go API,
Python ADK runtime, Next.js/BFF web, and a deterministic test-only seed.

Out of scope: WAHA, R2/object storage, OCR, notifications, worker, Kubernetes,
and production infrastructure.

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
stays stable. `local-up` fails clearly if `.env.local` is missing.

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
| `make local-seed` | Re-run the idempotent seed job. |
| `make local-down` | Stop and remove project containers and network; **volumes are preserved**. |
| `make local-reset CONFIRM=1` | Remove only this project's containers, network, and three named volumes. |

`make local-test` defaults to stopping the stack at the end while preserving
volumes. `KEEP=1 make local-test` leaves it running. `ACCEPT_RESET=1 make
local-test` first resets only this project's own volumes. Because `local-test`
proves a fresh start, a second run without `ACCEPT_RESET=1` or a prior
`make local-reset CONFIRM=1` fails on existing project volumes.
`EVIDENCE_DIR=/absolute/path make local-test` additionally records Compose
status, health responses, migration version, legacy-state snapshots, and logs
after the secret assertion; the hosted CI job uploads that directory.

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
`agent-runtime`, `web`), not host names. Do not point this stack at
`host.docker.internal`; it is not needed and is unreliable on Docker Desktop.

## Ports and exposure

| Service | Host binding | Container port | Notes |
|---|---|---|---|
| web | `127.0.0.1:13000` | 3000 | Browser URL `http://localhost:13000`. |
| api | `127.0.0.1:18080` | 8080 | Debug/health access only. |
| postgres | `127.0.0.1:55432` | 5432 | Loopback only. |
| redis | `127.0.0.1:56379` | 6379 | Loopback only. |
| agent-runtime | none | 8081 | Internal Compose network only. |

No service publishes on `0.0.0.0`. The Compose network is
`alulum-local-core-internal`; named volumes are
`alulum-local-core-pgdata`, `alulum-local-core-redisdata`, and
`alulum-local-core-agentdata`.

## Health endpoints

| Service | Endpoint | Expected |
|---|---|---|
| PostgreSQL | `pg_isready -U alulum -d alulum` | exit 0 |
| Redis | `redis-cli ping` | `PONG` |
| API | `GET /health/live` | 200 `{"status":"ok"}` |
| API | `GET /health/ready` | 200 `{"status":"ready"}` when PostgreSQL, schema version 11, and Redis are ready |
| ADK | `GET /health/live` | 200 `{"status":"ok","service":"agent-runtime"}` |
| ADK | `GET /health/ready` | 200 `{"status":"ready"}` when config and engine initialize |
| web | `GET /api/health` | 200 `{"status":"ok"}` only when web can reach Go `GET /health/ready` (PostgreSQL, Redis, and schema), not merely process liveness |

`/api/health` returns only a generic 503 on failure; it does not expose
dependency names, diagnostics, or secrets.

## Startup order

1. `postgres` and `redis` start and become healthy.
2. `migrate` (Go API image, `/app/migrate -direction up`) applies Go migrations
   and exits. Expected version: **11**.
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
   healthy. Its healthcheck is `GET /health/ready` (PostgreSQL + Redis + schema
   version 11), so `depends_on: api: service_healthy` gates on readiness.
6. `agent-runtime` starts after the API is healthy, uses `/data` on
   `alulum-local-core-agentdata`, and becomes healthy.
7. `web` starts after API readiness, ADK health, Better Auth migration, and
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
  three named volumes. Data survives.
- `make local-reset CONFIRM=1` prints the exact resources and volumes it will
  remove, verifies each volume's Compose project label and name prefix, and
  removes only:
  - project `alulum-local-core` containers and network;
  - `alulum-local-core-pgdata`;
  - `alulum-local-core-redisdata`;
  - `alulum-local-core-agentdata`.
- Never use Compose `down -v`, `docker system prune`, `docker volume prune`, or
  `docker volume rm` against anything outside the three names above.
  Legacy volumes may hold unknown data. This stack and its acceptance script do
  not use those commands.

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
legacy access in this stack and its acceptance script is read-only container
state comparison (and project-label checks on the three new volumes); a change
in legacy container state fails acceptance.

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
make local-reset CONFIRM=1   # removes only the three alulum-local-core volumes
make local-config            # creates a new .env.local
make local-up
```

`local-reset` prints the resources first, checks each volume's Compose project
label and name prefix, and refuses anything outside this project. Never delete,
reuse, mount, or reset a legacy volume to recover this stack.

`local-reset` does not require `.env.local`, so it also works after the file
was already deleted. It still checks `CONFIRM=1` first.

### Port already in use

Check `127.0.0.1` ports `13000`, `18080`, `55432`, and `56379`. Do not stop
unrelated containers. Change the host-side port in
`deployments/compose/docker-compose.yml` only if you understand the matching
origin/JWT assumptions, or stop the process using the port.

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
(api), 640 MiB (ADK), 512 MiB (web), and small one-shot jobs. If Docker Desktop
is starved, stop unrelated containers you own, reduce build concurrency, and
retry. Do not run `prune`. The original host had ~1 GiB free before Docker
started; a full start may be slow on such a host.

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
tokens, bootstrap password, staff password, and both bootstrap tokens, and
fails if one appears. It skips only variables that are empty.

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

The application images are built locally:
`alulum-local-core-api:local`, `alulum-local-core-agent:local`,
`alulum-local-core-web:local`, and `alulum-local-core-web-tools:local`.

## Hosted CI coverage

`.github/workflows/ci.yml` runs a bounded `local-stack` job on pull requests and
pushes. It generates a disposable `.env.local`, checks shell syntax, validates
the rendered Compose project/network/volume names and loopback-only ports,
proves `COMPOSE_PROJECT_NAME=hostile make local-project-check` cannot redirect
the project, proves `make local-reset` without `CONFIRM=1` exits non-zero before
touching Docker, then runs the isolated acceptance stack with
`ACCEPT_RESET=1 EVIDENCE_DIR=... make local-test`. After acceptance it runs
`scripts/local/reset-acceptance.sh`, which invokes
`COMPOSE_PROJECT_NAME=hostile CONFIRM=1 make local-reset` and proves the three
project volumes existed with project labels, that only those volumes and the
project containers/network were removed, and that non-project
volumes/containers/networks and every legacy container state are unchanged. It
writes `reset-positive-*` snapshots and logs, then uploads Compose status,
health responses, migration version, legacy-state snapshots, and post-secret
logs as evidence. The job is part of the required `integration-required`
aggregate.
