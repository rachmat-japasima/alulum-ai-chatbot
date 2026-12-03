# ACTIVE_EXECUTION Full-Stack Reverification — 2026-12-03

## Verdict

The current frontend, Go API, PostgreSQL, Python ADK, and deterministic runtime
pass the required two-tab ACTIVE_EXECUTION recovery scenario.

Six valid concurrency rounds were run through two independent browser tabs.
Each round produced one winning execution, one losing `409 ACTIVE_EXECUTION`,
one persisted user message, and one persisted assistant message. Every losing
response identified the winning run. The frontend polled that exact run and
both tabs converged to the same persisted history with no stale processing
indicator.

The ten additional regression scenarios also passed. No implementation defect
was found during this reverification. No frontend, Go application, Python,
shared contract, or ADR file was changed.

This is not a production-readiness claim. The test used development
authentication and a deterministic scripted runner instead of a live model.

## Tested Revisions

| Component | Branch | Tested commit | Worktree at start |
| --- | --- | --- | --- |
| Frontend | `rachmat-japasima/frontend` | `d9a86f9d20cf0b3b989ba7bad4f290e5e8201468` | clean |
| Go API | `feat/backend-foundation` | `cd71682eeedd518f137997aa270113b3905285f3` | clean |
| Python ADK | `feat/agent-runtime-foundation` | `f92b1ef93d3099adaf74e7b016a589db56dd6b8c` | clean |

The frontend commit contains the active-execution recovery change. The Go
commit contains the persisted ACTIVE_EXECUTION response metadata change.

## Topology

- PostgreSQL ran in isolated container `alulum-reverify-postgres` using
  `pgvector/pgvector:pg16` on host port `55435`.
- Redis ran in isolated container `alulum-reverify-redis` using
  `redis:7-alpine` on host port `56381`.
- Go API ran through `go run ./cmd/api` on `127.0.0.1:8080`.
- Python ADK ran the committed FastAPI and `AgentEngine` boundaries on
  `127.0.0.1:18081`.
- The deterministic runner was
  `services/api/test/e2e/deterministic_adk.py`.
- Next.js ran the tested frontend on `127.0.0.1:3000` with development auth.
- Chromium was controlled through `agent-browser`. The primary scenario used
  two separate tabs, `t1` and `tab-b`, in one authenticated browser session.
- The PostgreSQL runtime source of truth was database `alulum_reverify`.
- A separate database, `alulum_reverify_tests`, was used for automated tests.
- No live DeepSeek or other model request was made.

The runtime database was at migration version `4`, `dirty=false`. Its schema
contains pgvector, but this test exercised full-text knowledge retrieval rather
than vector similarity.

## Primary Two-Tab Concurrency Scenario

### Method

For each round, a fresh Unit A conversation was created through the real Go API.
Tab A and Tab B both loaded that conversation. Tab A submitted a unique message.
The harness waited until PostgreSQL contained a `queued` or `running` execution
for the conversation. Tab B then submitted a different message with a different
idempotency key.

The winning run was allowed to complete. Tab B's frontend recovery polled the
run ID from the 409 headers every 1.5 seconds, then fetched persisted history.
Both tabs were read after terminal completion.

The first concurrency round used deterministic slow mode to guarantee a long
active window. Rounds two through six used deterministic concurrent mode.

One initial exploratory submission was excluded because its short normal
response completed before Tab B's POST arrived. It did not execute the primary
scenario. Six subsequent rounds met the requirement that Tab B submit while the
winner was active.

### Results

| Round | Conversation | Winning run | Winner status in 409 | 409 headers | Polls | Final DB state |
| ---: | --- | --- | --- | --- | ---: | --- |
| 1 | `1dca1b27-37b7-4307-85b0-cf82d8624243` | `8818a67f-3c1f-41fc-b7ea-8f33df7d1378` | `running` | all four correct | multiple, terminal completed | 1 run, 1 inbound, 1 assistant |
| 2 | `c35dcbb9-908e-409c-bd8b-f4f3ef3495e6` | `dad8ae63-3468-4b11-84e4-8988427c7901` | `running` | all four correct | 3 | 1 run, 1 inbound, 1 assistant |
| 3 | `966e89fd-065a-4ac7-b992-2b54da6c0c6f` | `7cd99e6b-d86e-4bcf-b2df-9acde95c4557` | `running` | all four correct | 3 | 1 run, 1 inbound, 1 assistant |
| 4 | `4db1e722-d28c-48dc-af9d-66b12f5b180c` | `f056c2dd-725a-48df-8e99-7f2989b7b6dd` | `running` | all four correct | 3 | 1 run, 1 inbound, 1 assistant |
| 5 | `4cad8b43-f3ec-49fa-873c-2005d42e74a7` | `619674e5-c683-42f8-ae6c-b9f0877a87d8` | `running` | all four correct | 3 | 1 run, 1 inbound, 1 assistant |
| 6, post-restart | `e30e0a05-ebea-4800-8663-287f4502c721` | `8d776ecf-bc59-4ca9-bf70-d8c1b9fdf217` | `running` | all four correct | 3 | 1 run, 1 inbound, 1 assistant |

The four expected losing-response headers were:

```text
X-Run-ID: <the persisted winning run>
X-Conversation-ID: <the tested conversation>
X-Run-Status: running
X-Idempotency-Replay: true
```

### Exact 409 Evidence

Round 6 produced this browser-captured response:

```http
HTTP/1.1 409 Conflict
Content-Type: application/json; charset=utf-8
X-Run-ID: 8d776ecf-bc59-4ca9-bf70-d8c1b9fdf217
X-Conversation-ID: e30e0a05-ebea-4800-8663-287f4502c721
X-Run-Status: running
X-Idempotency-Replay: true
X-Request-ID: 257574f594a19c79f1a9329502b360ac
```

```json
{
  "error": {
    "code": "ACTIVE_EXECUTION",
    "message": "This conversation already has an active execution.",
    "request_id": "257574f594a19c79f1a9329502b360ac",
    "details": {
      "conversation_id": "e30e0a05-ebea-4800-8663-287f4502c721",
      "run_id": "8d776ecf-bc59-4ca9-bf70-d8c1b9fdf217",
      "status": "running"
    }
  }
}
```

The HTTP run ID and body run ID match the winning SSE response and the
PostgreSQL `agent_runs.id`.

### Polling And Browser Convergence

Round 6's HAR contained three authenticated `GET
/api/v1/ai/runs/8d776ecf-bc59-4ca9-bf70-d8c1b9fdf217` requests. All returned
HTTP 200. The final poll returned:

```json
{
  "data": {
    "id": "8d776ecf-bc59-4ca9-bf70-d8c1b9fdf217",
    "conversation_id": "e30e0a05-ebea-4800-8663-287f4502c721",
    "education_unit_id": "11000000-0000-4000-8000-000000000001",
    "external_run_id": "c440ef3ba1624832a59a5b8082b2006c",
    "status": "completed"
  }
}
```

For all six rounds, both tab DOMs contained exactly one accepted inbound
message and exactly one persisted assistant answer. The losing message appeared
in neither tab. Neither tab contained `Percakapan sedang diproses`,
`Memulihkan eksekusi`, or the history-load failure text after completion.

The final concurrency query reported:

```text
round 1: runs=1 messages=2 inbound=1 assistant=1 status=completed
round 2: runs=1 messages=2 inbound=1 assistant=1 status=completed
round 3: runs=1 messages=2 inbound=1 assistant=1 status=completed
round 4: runs=1 messages=2 inbound=1 assistant=1 status=completed
round 5: runs=1 messages=2 inbound=1 assistant=1 status=completed
```

The post-restart round 6 independently reported `runs=1`, `messages=2`,
`inbound=1`, and `assistant=1`.

### Invocation Counts

The deterministic runtime count increased by one per concurrency round, never
by two. Tab B's 409 path performed polling and history GETs only and never
entered the runtime.

After the first five valid rounds, the runtime had one `slow` and four
`concurrent` entries from those rounds. After the backend and ADK restart, its
counter was empty. The post-restart sixth round changed it to:

```json
{"counters":{"runs":1,"mode:concurrent":1}}
```

## Additional Regression Scenarios

### 1. Normal Chat And Persistence

The browser submitted `Normal regression chat` to the seeded valid Unit A
conversation. Go returned HTTP 200 SSE with
`X-Vercel-AI-UI-Message-Stream: v1`, run
`00545c88-141a-4b0b-88c5-c67d4fc79b79`, and the expected conversation ID.
PostgreSQL stored one completed run, one inbound message, and one assistant
message. The runtime count increased by one. The browser displayed
`Jawaban deterministic untuk: Normal regression chat`.

### 2. Same-Key Duplicate While Active

A browser-initiated slow submission returned HTTP 200 and run
`534ba7e5-ab81-43ba-991c-c401ebf84d2f`. Repeating the same key and payload while
that run was active returned:

```text
HTTP 409 ACTIVE_EXECUTION
X-Run-ID: 534ba7e5-ab81-43ba-991c-c401ebf84d2f
X-Conversation-ID: 6a8c77c2-9efc-4d31-bdd6-1e200b1f66a0
X-Run-Status: running
X-Idempotency-Replay: true
```

The duplicate did not create another run or message. The runtime count increased
once for the original request. The original request was then aborted and Go
persisted one cancelled run with one inbound message.

### 3. Completed Same-Key Replay

Repeating the normal-chat key after completion returned HTTP 200 with
`X-Idempotency-Replay: true`, the original run ID, and
`X-Run-Status: completed`. The response contained one persisted text delta and
`finish`. PostgreSQL remained at one run and two messages for that conversation.
The runtime count remained unchanged.

### 4. Network Interruption And Same-Key Retry

The browser fetched the SSE response, consumed the partial
`Jawaban sedang diproses.` delta, and aborted the stream. Go persisted run
`939b172c-239a-4291-bc9f-d15ddf789509` as `cancelled` with
`CLIENT_DISCONNECTED`.

The same-key retry returned HTTP 200 with the original run,
`X-Idempotency-Replay: true`, `X-Run-Status: cancelled`, and the replayed partial
delta followed by a safe SSE error. PostgreSQL held one run, one inbound message,
and one assistant partial. The runtime count increased by one and replay added
none.

### 5. UI Cancellation And Partial Recovery

The browser submitted a slow message and clicked `Hentikan` after the partial
response appeared. Go persisted the run as `cancelled` with
`CLIENT_DISCONNECTED`. The UI showed `Jawaban sedang diproses.`, then
`Eksekusi dibatalkan. Muat ulang percakapan atau kirim ulang pesan sebagai
percobaan baru.` PostgreSQL held one run, one inbound message, and one assistant
partial. The runtime count increased once.

### 6. Provider Failure And Partial Recovery

The browser submitted `partial failure test`. Go persisted the run as `failed`
with `PROVIDER_ERROR`. The UI displayed `Jawaban sebagian tersimpan.` and the
retry guidance. PostgreSQL held one failed run, one inbound message, and one
assistant partial. The runtime count increased once.

### 7. Browser Refresh And History Restoration

Reloading the provider-failure conversation restored the persisted question and
partial assistant response from PostgreSQL. The runtime count stayed at 12
before and after reload, and PostgreSQL remained at one run and two messages.

### 8. Knowledge Retrieval And Evidence Persistence

The browser submitted `syarat PPDB SD`. Go called
`POST /internal/v1/knowledge/search` and received HTTP 200. Go then returned
HTTP 200 SSE and persisted run
`beb4fce2-e035-4a56-9852-87568f47d04a`.

The browser displayed:

```text
Berdasarkan sumber resmi, Syarat PPDB SD adalah akta kelahiran dan kartu
keluarga. Dokumen harus dipublikasikan dan masih berlaku.

- Syarat PPDB SD Unit A
```

The assistant metadata contained:

```json
{
  "reference": "dd000000-0000-4000-8000-000000000001",
  "source_id": "cc000000-0000-4000-8000-000000000001",
  "document_title": "Syarat PPDB SD Unit A"
}
```

The runtime counters increased by one `knowledge` run, one knowledge request,
and one knowledge client call.

### 9. Cross-User And Cross-Unit Authorization

User A received HTTP 403 for the Unit B conversation and HTTP 404 for User B's
conversation. Both browser pages displayed
`Riwayat percakapan tidak dapat dimuat.` The denied requests created no run or
message and did not invoke the runtime.

### 10. Backend And ADK Restart

Go and Python were stopped and restarted against the same PostgreSQL database.
Go and Python readiness endpoints both returned HTTP 200. The runtime counter
started empty. PostgreSQL remained at migration version `4`, `dirty=false`.

Replaying the completed normal-chat key after both restarts returned HTTP 200,
`X-Idempotency-Replay: true`, the original run,
`X-Run-Status: completed`, one persisted text delta, and `finish`. The runtime
counter remained empty. The browser restored both the normal answer and the
knowledge answer with source evidence.

## Logs

Representative Go records from round 6:

```text
POST /api/v1/conversations/:id/messages status=409
  request_id=257574f594a19c79f1a9329502b360ac
GET /api/v1/ai/runs/:id status=200
  request_id=51b47ff537cf83cdc0d5b47dfb41e00b
GET /api/v1/ai/runs/:id status=200
  request_id=892a1234c9da72205856a90889aea0fb
GET /api/v1/ai/runs/:id status=200
  request_id=6f8fa0833f677d143731cd7738362f2b
GET /api/v1/conversations/:id/messages status=200
  request_id=7ff2ef0e5978d0aa1c746964bacbde34
```

Representative Python records included completed, cancelled, failed, and
knowledge runs:

```text
status=completed request_id=8d776ecf-bc59-4ca9-bf70-d8c1b9fdf217 events=5
status=cancelled error_code=CANCELLED request_id=939b172c-239a-4291-bc9f-d15ddf789509 events=3
status=failed error_code=PROVIDER_ERROR request_id=98c4999c-51b7-4832-8392-c775106cb8b0 events=4
status=completed request_id=beb4fce2-e035-4a56-9852-87568f47d04a events=7 tool_names=[search_knowledge]
```

## Automated Checks

### Frontend

```text
npm test              PASS, 46 tests
npm run lint          PASS
npm run typecheck     PASS
npm run build         PASS, 12 routes generated
```

### Go And Contracts

```text
gofmt -l .                         PASS, no files listed
go vet ./...                       PASS
go test -race ./...                PASS
OpenAPI Redocly validation        PASS
git diff --check                   PASS
Docker build                       PASS
```

The Go race suite ran against `alulum_reverify_tests`, which was migrated to
version `4`. All packages passed.

### Python ADK

```text
pytest -q                         PASS, 74 tests
ruff check .                      PASS
ruff format --check .             PASS, 24 files formatted
```

## Reproduction

### Repositories

```bash
git -C /path/to/frontend checkout d9a86f9d20cf0b3b989ba7bad4f290e5e8201468
git -C /path/to/backend checkout cd71682eeedd518f137997aa270113b3905285f3
git -C /path/to/agent-runtime checkout f92b1ef93d3099adaf74e7b016a589db56dd6b8c
```

Do not use these checkout commands in worktrees that contain uncommitted work.
The reverification required clean worktrees at those commits.

### Isolated Dependencies

```bash
docker run --rm -d --name alulum-reverify-postgres \
  -e POSTGRES_USER=alulum -e POSTGRES_PASSWORD=alulum \
  -e POSTGRES_DB=alulum_reverify -p 55435:5432 pgvector/pgvector:pg16
docker run --rm -d --name alulum-reverify-redis \
  -p 56381:6379 redis:7-alpine
```

### Migrate And Seed

```bash
cd /path/to/backend/services/api
export DATABASE_URL='postgres://alulum:alulum@127.0.0.1:55435/alulum_reverify?sslmode=disable'
go run ./cmd/migrate -direction up
docker exec -i alulum-reverify-postgres psql \
  -U alulum -d alulum_reverify -v ON_ERROR_STOP=1 < test/e2e/seed.sql
```

### Start Go

```bash
cd /path/to/backend/services/api
export APP_ENV='test'
export HTTP_ADDR='0.0.0.0:8080'
export DATABASE_URL='postgres://alulum:alulum@127.0.0.1:55435/alulum_reverify?sslmode=disable'
export REDIS_URL='redis://127.0.0.1:56381/0'
export AUTH_DEV_USER_ID='10000000-0000-4000-8000-000000000001'
export AUTH_DEV_BEARER_TOKEN='reverify-dev-token'
export AGENT_GO_INTERNAL_TOKEN='adk-to-go-reverify'
export AGENT_RUNTIME_URL='http://127.0.0.1:18081'
export AGENT_RUNTIME_SERVICE_TOKEN='go-to-adk-reverify'
export AGENT_RUNTIME_TIMEOUT='30s'
export CORS_ALLOWED_ORIGINS='http://localhost:3000'
go run ./cmd/api
```

### Start Deterministic ADK

```bash
cd /path/to/agent-runtime/services/agent-runtime
export AGENT_INTERNAL_TOKEN='go-to-adk-reverify'
export AGENT_GO_INTERNAL_TOKEN='adk-to-go-reverify'
export AGENT_GO_API_BASE_URL='http://127.0.0.1:8080'
export E2E_ADK_PORT='18081'
PYTHONPATH=. /path/to/python \
  /path/to/backend/services/api/test/e2e/deterministic_adk.py
```

### Start Frontend

```bash
cd /path/to/frontend/apps/web
export NEXT_PUBLIC_API_BASE_URL='http://localhost:8080'
export ALULUM_DEV_AUTH='true'
export ALULUM_API_DEV_TOKEN='reverify-dev-token'
npm run dev -- -H 0.0.0.0 -p 3000
```

### Browser Flow

Create a conversation through Go, load it in two independent browser tabs,
submit a unique `slow` or `concurrent` message in Tab A, wait for its run to be
`queued` or `running`, then submit a different message and key in Tab B.

Capture network traffic before Tab B submits. Assert the Tab B POST is HTTP 409
and compare its `X-Run-ID`, `X-Conversation-ID`, `X-Run-Status`, and body details
against this query:

```sql
SELECT id, conversation_id, status
FROM agent_runs
WHERE conversation_id = '<conversation-id>'
  AND status IN ('queued', 'running');
```

Let the winning stream finish, then wait for Tab B to issue
`GET /api/v1/ai/runs/<X-Run-ID>`. Verify the terminal poll and history GET. Read
both tab DOMs and check that only the winning question and assistant answer
remain and that no processing or recovery text remains.

### Automated Checks

```bash
cd /path/to/frontend/apps/web
npm test
npm run lint
npm run typecheck
npm run build

cd /path/to/backend/services/api
gofmt -l .
go vet ./...
TEST_DATABASE_URL='postgres://alulum:alulum@127.0.0.1:55435/alulum_reverify_tests?sslmode=disable' \
  go test -race ./... -count=1

cd /path/to/backend
npx --yes @redocly/cli@latest lint packages/contracts/openapi/openapi.yaml \
  --skip-rule no-empty-servers
docker build --tag alulum-api:reverify-cd71682 ./services/api

cd /path/to/agent-runtime/services/agent-runtime
AGENT_CONTRACTS_DIR=/path/to/backend/packages/contracts \
  python -m pytest -q
ruff check .
ruff format --check .
```

## Limitations

- The language model was replaced by the deterministic runner. Live model
  reasoning, timing, tool selection, and provider streaming were not exercised.
- The primary full-stack run observed `running` in the losing 409 headers. Go's
  automated tests separately cover `queued` same-key and different-key active
  responses.
- Restart verification covered terminal replay and history recovery. Automatic
  recovery or terminalization of a run that was actively running during process
  death remains unimplemented.
- Development bearer authentication was used. ADR-008 remains unresolved and
  production authentication was not exercised.
- Knowledge retrieval used matching PostgreSQL full-text terms. pgvector,
  embeddings, and vector similarity were not exercised.
- The test used loopback services and two local Chromium tabs. TLS, reverse
  proxies, multiple API replicas, load, and long-duration soak tests were not
  included.

## Artifacts

This report is committed separately from the tested application revisions.
The deterministic runner and fixture seed remain under
`services/api/test/e2e/` from the previous integration work. No application or
contract file changed during this reverification.
