# P8.1 Post-Merge Integration Verification

Tanggal verifikasi 2026-12-03. Repository `rachmat-japasima/alulum-ai-chatbot`.

## 1. Final verdict

**PASS WITH LIMITATIONS** untuk verifikasi integrasi runtime lokal. Frontend, Go API, PostgreSQL, Python ADK, LiteLLM, Go knowledge search, SSE, replay, dan state persistensi bekerja bersama pada jalur utama. Dua defect integrasi yang ditemukan pada verifikasi ini sudah diperbaiki pada branch remediation terpisah.

**Production readiness remains BLOCKED.** ADR-008 belum menyelesaikan autentikasi produksi. Hard crash Go selama execution juga masih meninggalkan run `running` tanpa reconciliation otomatis. Repository `master` belum memiliki frontend Dockerfile, Docker Compose, atau konfigurasi Caddy, sehingga topology deployment lengkap belum dapat dinyatakan tervalidasi.

## 2. Repository baseline

| Item | Expected | Actual |
|---|---|---|
| Remote `master` | `f23ff40` | `f23ff4051d6e5ae0ffe2065a7573251389c601bf` |
| Go merge | `ffd97bf` | `ffd97bf3a15490e03938d70f97774408898a78c4` |
| Python merge | `8125371` | `81253718e35abe4867bcbfff36398330be4087d7` |
| Frontend merge | `f23ff40` | `f23ff4051d6e5ae0ffe2065a7573251389c601bf` |
| Python verified baseline | `f92b1ef` | `f92b1ef93d3099adaf74e7b016a589db56dd6b8c`, ancestor |

All expected commits are ancestors of `origin/master`. There were no commits after `f23ff40` when verification began. No reset, checkout force, merge, rebase, cherry-pick, or history rewrite was performed. `master` itself was not changed.

Additional work that had entered before merge was reviewed from the actual commits.

- Go merge includes the branch tip `6cad481`, adding CI, API environment documentation, bounded SSE input, and review follow-up.
- Python merge includes `f92b1ef` and hardening commit `f7d5f48` for ASGI body limits, SSE keepalive, and allowed-tool bounds.
- Frontend merge includes `75d3073`, which hardens development authentication, security headers, API fallback, and idempotency tests.

## 3. Service and infrastructure inventory

| Area | Present on `master` |
|---|---|
| Frontend | `apps/web`, Next.js 16.5, AI SDK UI Message Stream v1 client |
| Go API | `services/api`, Gin, GORM, PostgreSQL, Redis client |
| Python ADK | `services/agent-runtime`, Google ADK 2.15.1, LiteLLM 1.106.2, FastAPI |
| Contracts | `packages/contracts/openapi` and canonical v1.1 JSON Schemas |
| Migrations | `000001` through `000004` |
| Dockerfiles | API and Agent Runtime only |
| Docker Compose | absent |
| Reverse proxy | Caddy directory exists, configuration absent |
| CI | `.github/workflows/ci.yml` |
| Workers | `services/workers/document-processing` scaffold only |

## 4. Test topology

The verification used source from the detached `origin/master` worktree plus two isolated remediation commits for the defects found during testing.

| Component | Runtime used |
|---|---|
| Frontend | Next.js development server on `127.0.0.1:3000`, production build served separately on `3001` |
| Browser | Chromium 140 through Playwright 1.55.0 |
| Go API | `127.0.0.1:18080`, second user-B instance on `18083` |
| Python ADK | real `uvicorn runtime.server:app` on `18081` |
| Model provider | deterministic OpenAI-compatible provider on `18082` |
| PostgreSQL | isolated `pgvector/pgvector:pg16`, database `alulum_e2e` |
| Redis | isolated `redis:7-alpine` |
| Docker topology | separate isolated network with containerized API, ADK, PostgreSQL, and Redis |

The model provider was deterministic. The Python ADK, LiteLLM adapter, Agent, tool execution, FastAPI server, Go API, PostgreSQL, Redis, Next.js UI, and browser were real runtime components. The scripted `services/api/test/e2e/deterministic_adk.py` was not used as a substitute for ADK reasoning.

No live DeepSeek request was made. Deterministic output validates integration behavior only and does not validate model answer quality.

## 5. Baseline test results

| Service | Command | Passed | Failed | Skipped | Warnings |
|---|---|---:|---:|---:|---|
| Frontend unit/integration | `npm test` | 46 | 0 | 0 | 0 test warnings |
| Frontend lint | `npm run lint` | PASS | 0 | 0 | 0 |
| Frontend typecheck | `npm run typecheck` | PASS | 0 | 0 | 0 |
| Frontend production build | `npm run build` | PASS | 0 | 0 | 0 |
| Go with PostgreSQL | `go test -race ./... -count=1` | 78 | 0 | 0 | 0 |
| Go vet | `go vet ./...` | PASS | 0 | 0 | 0 |
| Go formatting | `test -z "$(gofmt -l .)"` | PASS | 0 | 0 | 0 |
| Python on `master` | `pytest -q -ra` | 77 | 0 | 0 | 1, Starlette TestClient deprecation |
| Python after remediation | `pytest -q` | 78 | 0 | 0 | 0 observed |
| Python Ruff | `ruff check .` | PASS | 0 | 0 | 0 |
| Python formatting | `ruff format --check .` | PASS | 0 | 0 | 0 |
| Python compile | `compileall` | PASS | 0 | 0 | 0 |
| OpenAPI | pinned Redocly CLI lint | PASS | 0 | 0 | 0 |

`npm ci` emitted peer dependency resolution warnings because the project declares ESLint 10 while some `eslint-config-next` plugins declare support through ESLint 9. Lint and build currently pass. This remains a dependency maintenance risk.

## 6. Database and migration verification

A fresh database `alulum_p81_migration_final` was created only for migration validation.

```text
database migration complete: version=4 dirty=false
database migration complete: version=0 dirty=false
database migration complete: version=4 dirty=false
```

Final schema evidence:

- `schema_migrations` version `4`, `dirty=false`
- `pgcrypto` `1.3`
- `vector` `0.8.7`
- 37 public base tables
- `agent_runs.idempotency_key varchar(128) NULL`
- `agent_runs.request_fingerprint char(64) NULL`
- `agent_runs.retry_of_run_id uuid NULL`
- `agent_runs.tool_policy jsonb NOT NULL`
- partial unique index on `(conversation_id, idempotency_key)`
- partial unique index permitting one `queued` or `running` run per conversation
- format and paired-null constraints for idempotency data
- FK from `agent_runs.retry_of_run_id` to `agent_runs.id`
- FK from `agent_runs.trigger_message_id` to `messages.id`

A marker row was inserted into `audit_logs` after migration version 4. Re-running migration up reported `database schema is current` and the marker row remained. Migration down/up was exercised only against the isolated verification database.

## 7. Docker and deployment validation

API and Agent Runtime images built successfully.

```bash
docker build -t alulum-api:p81 ./services/api
docker build -t alulum-agent-runtime:p81-fixed ./services/agent-runtime
```

An isolated Docker network `alulum-p81-net` ran PostgreSQL, Redis, Go API, and Agent Runtime. Only the Go API was published to the host. `docker port alulum-p81-docker-adk` returned no public mapping. API and ADK health checks reached `healthy`.

Normal chat and knowledge chat both completed through `browser/host -> API container -> ADK container -> host deterministic provider`. Knowledge returned source `cc000000-0000-4000-8000-000000000001` with document `dd000000-0000-4000-8000-000000000001`.

Container logs were scanned for the configured service, knowledge, provider, and development tokens. No token value was found in the API or ADK logs.

Deployment gaps remain. `master` has no frontend Dockerfile, no Docker Compose file, and no Caddy configuration. Full container topology and public reverse-proxy behavior therefore cannot be validated from committed deployment configuration.

## 8. Contract compatibility matrix

| Contract item | Result | Evidence |
|---|---|---|
| Canonical version | MATCH | Go schemas and Python require `1.1` |
| Required `timeout_ms` | MATCH | Required in Go and Python, maximum 300000 ms |
| Validated scope | MATCH | Same scope enum, UUID rules, cardinality, `extra=forbid` |
| Bearer service auth | MATCH | Go to ADK and ADK to Go use bearer tokens |
| Event names and fields | MATCH | Python canonical-schema tests pass |
| Status enum | MATCH | Same seven-status enum |
| Terminal semantics | MATCH | Exactly one terminal event observed in live runtime runs |
| `run.cancelled` | MATCH | Client disconnect persisted `CLIENT_DISCONNECTED` |
| Error envelope | MATCH | Shared `{error:{code,message,request_id}}` shape |
| Runtime `error_code` | MATCH | Persisted and replayed through status headers and SSE error |
| Usage schema | MATCH | Provider, model, input and output token fields observed |
| Session mapping | MATCH | ADK session ID equals conversation ID |
| Request IDs | MATCH | Go `request_id` equals persisted run ID and runtime idempotency header |
| Public OpenAPI | PASS | OpenAPI 3.1.0, info version 0.3.0 |
| Internal knowledge path | DOCUMENTED OUTSIDE PUBLIC OPENAPI | Dedicated request, response, and error JSON Schemas exist |

No canonical v1.1 incompatibility was found between the committed Go schemas and committed Python implementation.

## 9. Full-stack E2E results

### A. Normal chat

PASS. Browser request returned HTTP 200 with `Content-Type: text/event-stream` and `X-Vercel-AI-UI-Message-Stream: v1`. The stream contained `start`, status, `text-start`, text deltas, `text-end`, and `finish`. PostgreSQL contained one run, one inbound message, and one outbound assistant message. Browser and refreshed history displayed the persisted pair.

### B. Idempotency

PASS after retry remediation.

- Same key while active returned `409 ACTIVE_EXECUTION` with the actual winning `X-Run-ID`, `X-Conversation-ID`, `X-Run-Status`, and `X-Idempotency-Replay: true`.
- Completed replay returned the original run ID, `X-Run-Status: completed`, persisted answer, and `finish`. Provider requests remained unchanged.
- Same key with different payload returned `409 IDEMPOTENCY_KEY_REUSED` and mutated no row.
- Intentional retry used a new idempotency key, persisted `retry_of_run_id`, and invoked ADK once for the new attempt.
- Before remediation, intentional retry inserted another inbound message. After remediation both runs shared the same trigger message and refreshed UI showed one user prompt.

### C. ACTIVE_EXECUTION concurrency

PASS. Ten direct HTTP rounds and ten independent two-tab browser rounds were completed. Every round had one HTTP 200 winner, one HTTP 409 loser, one provider call, one persisted run, one inbound message, and one assistant message. No losing message or execution was inserted.

| Round | Browser loser run ID | Persisted loser status | Provider delta | Both tabs converged |
|---:|---|---|---:|---|
| 1 | `4c80a3d6-29ab-46dc-9013-dc46b8832778` | `running` | 1 | PASS |
| 2 | `ea3748b3-ae26-4c5a-8b95-9f55c1606cb7` | `running` | 1 | PASS |
| 3 | `5feffeba-aada-4c20-9af2-e40608689cea` | `running` | 1 | PASS |
| 4 | `5ab3a3f9-3ac1-4a7b-887b-fdc1d48816b2` | `running` | 1 | PASS |
| 5 | `a1f49af7-932d-4523-a952-0694ec67e97d` | `running` | 1 | PASS |
| 6 | `84a056c5-47d4-490b-89de-fc28922e1844` | `running` | 1 | PASS |
| 7 | `3a0d08ae-25da-446a-a97b-751bbcf1fbae` | `running` | 1 | PASS |
| 8 | `ef8d4046-9fd3-4dbd-a8da-ed12ccccd837` | `running` | 1 | PASS |
| 9 | `9e4af59d-8f9b-412b-94b7-c95041ed6ca9` | `running` | 1 | PASS |
| 10 | `23136527-74ba-40d9-8570-6db26d8f668c` | `running` | 1 | PASS |

The direct race also observed `queued` status in nine rounds and `running` in one round. Both are valid persisted active states. Database aggregate for the ten verified browser conversations was `10 conversations -> 10 runs -> 10 inbound -> 10 outbound -> 0 active -> 0 losing prompts`.

### D. Failure and recovery

| Scenario | Result |
|---|---|
| Network interruption and same-key retry | PASS, run cancelled, partial persisted, replay did not invoke provider |
| Browser refresh during terminal history | PASS, persisted pair restored, provider delta 0 |
| User cancellation through UI | PASS, partial text remained, cancellation message displayed, provider delta remained one |
| Provider failure and partial response | PASS, run failed with `PROVIDER_ERROR`, partial persisted, replay safe |
| Go API restart after terminal result | PASS, completed replay returned original run and provider delta 0 |
| ADK restart during run | PARTIAL, run failed, partial persisted, replay after restart had provider delta 0 |
| Go hard crash during run | FAIL, run remained `running`, no reconciliation, both same and different keys later returned 409 |

Hard-crash evidence is preserved in `docs/e2e/evidence/post-merge-2026-12-03/api-crash-running-db.txt`. The database had one inbound `queued` message and no outbound message while the run remained `running`. This limitation matches the earlier documented absence of automatic crash recovery.

### E. Knowledge retrieval and authorization

| Check | Result |
|---|---|
| Published, currently valid Unit A document | PASS, source `cc000000-...001` returned |
| Draft document | EXCLUDED |
| Expired document | EXCLUDED |
| Archived document | EXCLUDED |
| Future-effective document | EXCLUDED |
| Unpublished document | EXCLUDED |
| Superseded version | EXCLUDED |
| Cross-unit result | EXCLUDED from user A and returned only to authorized user B |
| Cross-unit public conversation | HTTP 403, no execution |
| Cross-user public conversation | HTTP 404, no execution |
| Missing or wrong internal token | HTTP 401 |
| Unknown execution request ID | HTTP 404 `RUN_NOT_FOUND` |
| Caller-supplied scope field | HTTP 400, unknown field rejected |
| Tool absent from execution policy | HTTP 403 `TOOL_NOT_ALLOWED` |
| Result limit | PASS, six matching chunks returned only five |
| Evidence propagation | PASS, chunk/document IDs and title reached frontend and PostgreSQL |

The implementation uses PostgreSQL full-text search. No vector retrieval assertion was made. Direct search using the natural sentence `Apa syarat PPDB SD?` returned no rows because `websearch_to_tsquery` applied all tokens. The deterministic provider used a normalized query for the positive retrieval scenario. Retrieval relevance with natural model-generated queries remains a risk.

## 10. Database consistency evidence

| Invariant | Evidence |
|---|---|
| One active run per conversation | Unique partial index present, 20 concurrency rounds produced one winner each |
| Idempotency key uniqueness | No duplicate `(conversation_id, idempotency_key)` rows |
| Completed replay | No new message, run, or provider request |
| Same-key replay after restart | Original run ID and terminal state restored |
| Concurrent different keys | One run, one inbound, one outbound in every verified round |
| Partial failure | One failed run, one inbound, one partial outbound |
| Cancellation | One cancelled run, one inbound, one partial outbound |
| Intentional retry before fix | Two inbound messages with identical text, defect reproduced |
| Intentional retry after fix | Two runs, one inbound trigger, two attempted assistant outputs |
| Hard Go crash | One stale `running` run, one queued inbound, no fabricated terminal row |

## 11. Security verification

- Production Next.js server returned 404 for the development token bridge even with `ALULUM_DEV_AUTH=true`.
- A forged development session cookie redirected to `/login` in production.
- Production login page stated that production authentication is unavailable.
- `/internal/v1/knowledge/search` rejected missing and invalid service tokens.
- ADK container exposed no host port.
- API CORS is an explicit origin allowlist.
- Browser code receives only the development bearer token bridge. Internal service and knowledge tokens remain server-side.
- Container log scan found no configured token values.
- Knowledge tool is the only executable Agent tool in `build_tools`.
- There is no SQL, shell, filesystem, or unrestricted HTTP tool.
- Hidden reasoning and raw tool content are filtered by event translation tests.
- Cross-user and cross-unit checks failed closed.

Prompt injection boundary review found explicit untrusted-data instructions and a `untrusted_content: true` tool response. The deterministic provider cannot establish whether a live model will obey those instructions. This remains a live-model evaluation requirement.

ADR-008 remains unresolved. Production authentication must not be treated as complete.

## 12. Defects and remediation

| Severity | Defect | Root cause | Status |
|---|---|---|---|
| HIGH | Real ADK tool path failed with `ModuleNotFoundError: mcp` | Pinned LiteLLM imports `mcp.types.CacheableResult` in the tool path, but `mcp` was absent from project requirements and lockfiles | FIXED on `fix/p8.1-litellm-mcp-dependency`, commit `db9fa75` |
| MEDIUM | Intentional retry duplicated the inbound user prompt | `StartExecution` always inserted a new inbound message even when `retry_of_run_id` identified a prior terminal run | FIXED on `fix/p8.1-retry-message-dedup`, commit `70fa42d` |
| HIGH | Hard Go crash leaves a conversation permanently blocked by stale `running` state | No stale-run reconciler, lease expiry, worker recovery, or admin terminalization exists | OPEN |
| MEDIUM | Deployment topology is incomplete in repository | No frontend Dockerfile, Docker Compose, or Caddy configuration exists on `master` | OPEN |
| MEDIUM | Natural-sentence knowledge query can miss valid rows | `websearch_to_tsquery('simple', ...)` requires all extracted terms and retrieval is full-text only | OPEN, retrieval design risk |
| LOW | One knowledge tool call emits duplicate `tool.started` statuses | ADK emits a partial function-call event and a finalized function-call event, and the translator maps both as status events | OPEN, transient UI duplication only |
| LOW | Frontend dependency peer mismatch | Project uses ESLint 10 while `eslint-config-next` plugins declare support through ESLint 9 | OPEN, lint currently passes |

Remediation branches were created separately and were not merged. The shared contracts, frontend source, Python source outside the dependency manifests/test, and ADR-008 were not changed by the Go retry fix.

## 13. Files changed by remediation

### Dependency remediation `db9fa75`

- `services/agent-runtime/pyproject.toml`
- `services/agent-runtime/requirements.txt`
- `services/agent-runtime/requirements.lock`
- `services/agent-runtime/requirements-dev.lock`
- `services/agent-runtime/tests/test_dependencies.py`

### Retry remediation `70fa42d`

- `services/api/internal/conversations/postgres.go`
- `services/api/internal/conversations/idempotency_integration_test.go`
- `services/api/docs/idempotency.md`

### Verification report

- `docs/e2e/POST-MERGE-INTEGRATION-VERIFICATION.md`
- sanitized evidence under `docs/e2e/evidence/post-merge-2026-12-03/`
- reproduction scripts under `docs/e2e/tools/post-merge-2026-12-03/`

## 14. Reproduction commands

Run commands from a clean detached worktree at `f23ff40`. Apply the two remediation commits as separate reviewed branches. Do not merge them into `master` from this verification task.

### Static and unit suites

```bash
cd apps/web
npm ci
npm test
npm run lint
npm run typecheck
npm run build

cd ../../services/api
test -z "$(gofmt -l .)"
go vet ./...
TEST_DATABASE_URL='postgres://alulum:alulum@127.0.0.1:55432/alulum_e2e?sslmode=disable' \
  go test -race ./... -count=1

cd ../agent-runtime
python3.11 -m venv .venv
.venv/bin/python -m pip install -e '.[dev]'
AGENT_CONTRACTS_DIR="$PWD/../../packages/contracts" .venv/bin/python -m pytest -q -ra
.venv/bin/ruff check .
.venv/bin/ruff format --check .
.venv/bin/python -m compileall -q runtime agents tools sessions tests

cd ../..
npx --yes @redocly/cli@2.87.0 lint packages/contracts/openapi/openapi.yaml \
  --skip-rule no-empty-servers
```

### Migrations

```bash
docker run -d --name alulum-p81-postgres-20261203 \
  -e POSTGRES_USER=alulum -e POSTGRES_PASSWORD=alulum -e POSTGRES_DB=alulum \
  -p 55432:5432 pgvector/pgvector:pg16

docker exec alulum-p81-postgres-20261203 createdb -U alulum alulum_e2e
DATABASE_URL='postgres://alulum:alulum@127.0.0.1:55432/alulum_e2e?sslmode=disable' \
  go run ./services/api/cmd/migrate -direction up

docker exec -i alulum-p81-postgres-20261203 \
  psql -v ON_ERROR_STOP=1 -U alulum -d alulum_e2e \
  < services/api/test/e2e/seed.sql
```

### Deterministic provider and actual ADK

The provider script is `docs/e2e/tools/post-merge-2026-12-03/deterministic_provider.py`.

```bash
python /path/to/deterministic_provider.py

cd services/agent-runtime
AGENT_LLM_MODEL='openai/alulum-test' \
AGENT_LLM_API_BASE='http://127.0.0.1:18082/v1' \
AGENT_LLM_API_KEY='deterministic-key' \
AGENT_LLM_MAX_RETRIES=1 \
AGENT_INTERNAL_TOKEN='service-p81-token' \
AGENT_GO_INTERNAL_TOKEN='knowledge-p81-token' \
AGENT_GO_API_BASE_URL='http://127.0.0.1:18080' \
AGENT_SESSION_DB_URL='sqlite+aiosqlite:////tmp/alulum-p81-sessions.db' \
.venv/bin/uvicorn runtime.server:app --host 127.0.0.1 --port 18081
```

### API and frontend

```bash
cd services/api
DATABASE_URL='postgres://alulum:alulum@127.0.0.1:55432/alulum_e2e?sslmode=disable' \
REDIS_URL='redis://127.0.0.1:56379/0' \
AGENT_RUNTIME_URL='http://127.0.0.1:18081' \
AGENT_RUNTIME_SERVICE_TOKEN='service-p81-token' \
AGENT_GO_INTERNAL_TOKEN='knowledge-p81-token' \
AGENT_RUNTIME_TIMEOUT=30s \
AUTH_DEV_BEARER_TOKEN='dev-token-p81-user-a' \
AUTH_DEV_USER_ID='10000000-0000-4000-8000-000000000001' \
go run ./cmd/api

cd apps/web
NEXT_PUBLIC_API_BASE_URL='http://127.0.0.1:18080' \
ALULUM_DEV_AUTH=true \
ALULUM_API_DEV_TOKEN='dev-token-p81-user-a' \
npm run dev -- --hostname 127.0.0.1 --port 3000
```

### Browser and concurrency

```bash
mkdir -p /tmp/alulum-p81-playwright
cd /tmp/alulum-p81-playwright
npm init -y
npm install playwright@1.55.0
npx playwright install chromium

export NODE_PATH=/tmp/alulum-p81-playwright/node_modules
node docs/e2e/tools/post-merge-2026-12-03/browser_concurrency.js
node docs/e2e/tools/post-merge-2026-12-03/browser_recovery.js
node docs/e2e/tools/post-merge-2026-12-03/browser_retry.js
node docs/e2e/tools/post-merge-2026-12-03/browser_auth.js
```

On this host the downloaded Chromium required missing shared libraries. They were extracted into `/tmp/playwright-localdeps` and supplied through `LD_LIBRARY_PATH`. A standard Playwright Docker image or a host with `playwright install-deps` is recommended for clean reproduction.

## 15. Evidence and logs

Evidence files are retained under `docs/e2e/evidence/post-merge-2026-12-03/`.

- `baseline.txt` records Git ancestry.
- `concurrency-10.json` records direct HTTP concurrency.
- `browser-concurrency-10.json` records ten two-tab rounds, response headers, provider deltas, and both-tab UI state.
- `browser-recovery.json` records history refresh, visible knowledge evidence, cancellation, and provider failure.
- `browser-retry-sanitized.json` records new-key retry and one-trigger-message database state.
- `browser-auth.json` records cross-user and cross-unit browser failures.
- `knowledge-filter.json` and `knowledge-limit.json` record publication filters and the five-result limit.
- `api-crash-running-db.txt` records the unresolved hard-crash stale run.
- `adk-crash-db.txt` and `adk-restart-replay.*` record ADK restart and failed-result replay.
- `docker-network.txt`, `docker-inspect.json`, and deployment audit files record Docker validation.
- `contract-compatibility.txt`, `schema-audit.txt`, and migration files record contract and schema checks.

## 16. Known limitations and residual risks

- Production authentication remains blocked by ADR-008.
- Automatic recovery of a stale `queued` or `running` run after hard Go process death is not implemented.
- No frontend container image, Docker Compose topology, or Caddy routing exists in the committed repository.
- Knowledge retrieval is PostgreSQL full-text search. Vector retrieval and embedding quality were not tested.
- Natural sentence queries can miss valid documents because all extracted terms must match.
- Deterministic provider output does not establish live DeepSeek correctness, tool-choice quality, streaming quality, or prompt-injection resistance.
- Python request-id duplicate suppression is process-local and secondary to durable Go idempotency.
- ADK SQLite sessions are single-replica by default.
- Reconciliation of ADK conversation history after a hard Go crash is absent.
- Frontend ESLint peer dependency warnings remain.
- No production deployment or reverse-proxy test was performed.
- The committed CI trigger runs on `master`, `main`, and pull requests. Direct pushes to the new remediation branches do not start a run, so CI should be rerun when review PRs are opened.

## 17. Recommendation

1. Review and merge the two narrowly scoped remediation branches after CI passes.
2. Add a PostgreSQL-backed stale-run lease or reconciliation task before allowing production traffic.
3. Add frontend containerization, Docker Compose, Caddy routing, and health dependencies as a separate infrastructure milestone.
4. Complete ADR-008 before any production authentication claim.
5. Run the same P8.1 matrix against one approved live provider configuration and record model-specific failures separately.
6. Treat knowledge retrieval relevance and vector/RAG quality as the next AI quality milestone. Do not infer vector support from this report.
