# Full-Stack Integration Test — 2026-12-03

## Verdict

The live browser → Go → PostgreSQL → Python ADK → Go knowledge search →
Python events → Go SSE → browser path completed for normal chat, durable
replay, terminal partial recovery, conversation history, knowledge retrieval,
and cross-scope rejection.

The current three revisions are not ready for an integration-complete
declaration. A real two-tab concurrency test found that a different-key request
which loses the one-active-execution race receives `409 ACTIVE_EXECUTION`
without the contract's `X-Run-ID` and `X-Run-Status` recovery headers. The
frontend shows a generic processing message and retains a stale banner after
the winning execution is loaded. The successful path and persistence behavior
are verified, but this recovery-contract defect must be fixed before the
frontend and Go API can be declared integration ready.

This is not a production-readiness claim. ADR-008 remains unresolved and this
run used deterministic, non-model execution.

## Tested Revisions

| Component | Branch | Commit | Worktree before test |
| --- | --- | --- | --- |
| Frontend | `rachmat-japasima/frontend` | `571fc4c459c39ba8b461327bb368a7676250caaf` | clean |
| Go application | `feat/backend-foundation` | `3d17ca8fe8c5b1c35e98a137faefcd1e7549e3e8` | clean |
| Python ADK | `feat/agent-runtime-foundation` | `f92b1ef93d3099adaf74e7b016a589db56dd6b8c` | clean |

The application behavior was tested at Go `3d17ca8`. The deterministic harness
and isolated fixtures were then added in a separate commit,
`44eee8e7d7b670332e2ee813fe6a531e22f95976`. That commit changes only test
infrastructure. It does not alter the API, contracts, migrations, frontend, or
Python runtime.

No branch was merged, rebased, cherry-picked, or rewritten. No file under
`apps/web/**` or `services/agent-runtime/**` was modified. No contract or
ADR-008 file was modified.

## Environment And Topology

- Host OS shell and browser ran locally from the shared workspace.
- PostgreSQL used `pgvector/pgvector:pg16` in the isolated container
  `alulum-e2e-postgres`, exposed on port `55433`.
- Redis used `redis:7-alpine` in the isolated container
  `alulum-e2e-redis`, exposed on port `56380`.
- Go API ran from `services/api` on `127.0.0.1:8080` through `go run ./cmd/api`.
- Python ADK ran from `services/agent-runtime` on `127.0.0.1:18081` through
  FastAPI and `AgentEngine`.
- The deterministic ADK runner in
  `services/api/test/e2e/deterministic_adk.py` replaced model reasoning while
  using the committed `runtime.server`, `runtime.engine`, and `KnowledgeClient`
  boundaries.
- Next.js ran from `apps/web` on `127.0.0.1:3000` with development auth enabled.
- Browser automation used Chromium through `agent-browser` and authenticated as
  `user-a@example.test`.
- Go `1.26.4`, Node `26.13.1`, npm `11.20.0`, and Python `3.11.15` were used.
- No DeepSeek or other live model call was made.

The isolated database URL was:

```text
postgres://alulum:alulum@127.0.0.1:55433/alulum_e2e?sslmode=disable
```

Redis was reachable at `redis://127.0.0.1:56380/0` and remained auxiliary. All
conversation, execution, idempotency, and message assertions came from
PostgreSQL.

## Database State And Migration Validation

The runtime database and a separate test database were isolated. The runtime
database remained at migration version `4`, `dirty=false` while the test
database executed a full migration cycle.

```text
runtime migration up:    version=4 dirty=false
test migration up:       version=4 dirty=false
test migration down all: version=0 dirty=false
test migration up again: version=4 dirty=false
```

The knowledge schema contains a nullable pgvector `knowledge_chunks.embedding`
column. The exercised retrieval path uses PostgreSQL full-text ranking over
`knowledge_chunks.search_vector`; it did not exercise vector similarity search.

The runtime fixtures were two users, two scoped education units, one web
channel, one valid Unit A conversation, one cross-unit conversation owned by
User A, one cross-user conversation owned by User B, and four knowledge chunks
representing valid, draft, expired, and cross-unit records.

| Fixture | Identifier |
| --- | --- |
| User A | `10000000-0000-4000-8000-000000000001` |
| User B | `10000000-0000-4000-8000-000000000002` |
| Unit A | `11000000-0000-4000-8000-000000000001` |
| Unit B | `11000000-0000-4000-8000-000000000002` |
| Valid Unit A conversation | `aa000000-0000-4000-8000-000000000001` |
| Cross-unit conversation | `aa000000-0000-4000-8000-000000000002` |
| Cross-user conversation | `bb000000-0000-4000-8000-000000000001` |
| Published valid Unit A chunk | `cc000000-0000-4000-8000-000000000001` |

## Scenario Results

### 1. Normal Chat And Persisted Assistant Response

The browser submitted `Halo deterministic E2E` with idempotency key
`msg-12d79577-1747-4f76-9693-5eeebf632c5a`.

- HTTP evidence was `200`, `Content-Type: text/event-stream`, and
  `X-Vercel-AI-UI-Message-Stream: v1`.
- Headers contained run ID `fb18393e-3d25-4e05-b3f4-09ba9f983bbe` and the
  expected conversation ID.
- The SSE sequence produced start, status, text start, text delta, text end,
  and finish chunks.
- PostgreSQL held one completed run, one inbound message, and one assistant
  message. The run reached `queued` then `running` then `completed`.
- The Python runner count increased by exactly one.
- The browser displayed
  `Jawaban deterministic untuk: Halo deterministic E2E`.

Result: pass.

### 2. Duplicate Submission With The Same Key

The same payload and key were delivered again after completion.

- HTTP evidence was `200`.
- Headers included `X-Idempotency-Replay: true`, the original `X-Run-ID`, and
  `X-Run-Status: completed`.
- The response contained one complete persisted `text-delta` followed by
  `finish`.
- No run, inbound message, or assistant message was added.
- The Python invocation count did not change.
- The browser-compatible stream parsed successfully.

Result: pass.

### 3. Network Interruption And Same-Key Retry

The browser submitted `slow network interruption` with key
`msg-7ca39e28-14a7-4200-ac58-dbc0c81fe7d5`, then went offline and stopped the
stream after the partial delta.

- Go persisted run `936f8b82-fa09-4508-9842-f8cd5b38b6ed` as `cancelled` with
  failure code `CLIENT_DISCONNECTED`.
- PostgreSQL retained inbound message `slow network interruption` and assistant
  partial content `Jawaban sedang diproses.`
- Reconnecting and replaying the same key returned `200`,
  `X-Idempotency-Replay: true`, `X-Run-ID` equal to the original run,
  `X-Run-Status: cancelled`, and
  `X-Run-Error-Code: CLIENT_DISCONNECTED`.
- The replay produced the persisted partial delta followed by a safe SSE error.
  It did not recreate provider deltas.
- The interrupted run increased the Python count by one. Replay added none.
- The UI retained the partial assistant content, and persisted history restored
  it after refresh.

Result: pass for disconnect, cancellation, and replay persistence. Automatic
resumption is not implemented.

### 4. Completed Replay After Both Processes Restarted

Go and Python were stopped and restarted against the same PostgreSQL database.
Python's in-memory counters reset to an empty object.

- Replaying the completed normal-chat key returned `200` with
  `X-Idempotency-Replay: true`, the original run ID,
  `X-Run-Status: completed`, one persisted text delta, and `finish`.
- PostgreSQL remained at four runs and eight messages for the original
  conversation before and after replay.
- Python's post-restart counter remained `{}` with no runs after the replay.
- Browser history reloaded the completed answer and terminal partial results.

Result: pass. Durable Go replay survived both restarts without invoking ADK.

### 5. Failed Execution And Partial Response Recovery

The browser submitted `partial failure test` with key
`msg-6fbaedb3-2e42-4e2d-abde-2d5ee66355e6`.

- PostgreSQL persisted run `fdadccd8-4356-44fe-ba0c-46807e729f24` as `failed`
  with failure code `PROVIDER_ERROR`.
- One inbound and one partial assistant message were persisted.
- The same-key replay returned `200`,
  `X-Idempotency-Replay: true`, `X-Run-Status: failed`, and
  `X-Run-Error-Code: PROVIDER_ERROR`.
- The replay rendered `Jawaban sebagian tersimpan.` followed by a safe SSE
  error requesting a new idempotency key.
- The UI displayed the partial answer, the Indonesian failure message, and the
  retry action.
- The replay added no run, message, or Python invocation.

Result: pass.

### 6. Concurrent Submissions With Different Keys

A clean conversation was exercised twice. A browser-context `Promise.all` sent
two different keys and messages simultaneously.

- The winning request returned `200` with an SSE run ID and completed.
- The competing request returned `409 ACTIVE_EXECUTION` in 21 ms.
- PostgreSQL contained exactly one run, one inbound message, and one assistant
  message for that clean conversation.
- The Python counter increased by exactly one.
- After the winning stream completed, the UI displayed only the accepted
  question and its answer.

A second attempt used two real UI tabs in the same conversation. The winning
tab displayed `concurrent ui first` and its answer. The losing tab received
`409 ACTIVE_EXECUTION`, showed
`Percakapan sedang diproses. Muat ulang pesan untuk melihat hasilnya.`, and its
reload restored the winning history. PostgreSQL still had one run, two total
messages, and the Python count increased by one.

The defect is in the losing response. It did not include the documented
`X-Run-ID` or `X-Run-Status`, and the UI recovery banner remained stale after
history was reloaded. The tested frontend could display history and avoid
duplicates, but could not use the intended run-specific recovery path.

Result: database and duplicate-prevention behavior pass; active-execution
recovery contract and visible-state cleanup fail.

### 7. Browser Refresh And Persisted History Recovery

The valid conversation was reloaded before and after service restarts.

- The history request returned `200` with the expected CORS response headers.
- The UI restored all three completed or terminal partial question/answer pairs.
- PostgreSQL retained one assistant record for each persisted terminal run.
- Refresh created no execution and invoked Python zero times.

Result: pass.

### 8. Knowledge Retrieval With Valid Unit Scope

The browser submitted `syarat PPDB SD` in the Unit A conversation.

- Go called `POST /internal/v1/knowledge/search` and returned `200` in 6 ms.
- The internal request carried the run `request_id`, query, and canonical
  result limit. It did not carry a caller identity or education-unit override.
- Go resolved User A, Unit A, the conversation, active execution, and persisted
  tool policy from PostgreSQL.
- Only draft, expired, and cross-unit chunks were present as exclusions. The
  returned result was chunk `cc000000-0000-4000-8000-000000000001` from
  `Syarat PPDB SD Unit A` in Unit A.
- The assistant message persisted evidence with document ID
  `dd000000-0000-4000-8000-000000000001`, source ID
  `cc000000-0000-4000-8000-000000000001`, and the stable title.
- Python reported three knowledge requests and three knowledge client calls in
  that harness process. One valid run completed. Two exploratory queries with
  the exact wording `Apa syarat PPDB SD?` failed because the PostgreSQL
  full-text query required the unseen stopword `apa`.
- The successful UI displayed
  `Berdasarkan sumber resmi, Syarat PPDB SD adalah akta kelahiran dan kartu
  keluarga. Dokumen harus dipublikasikan dan masih berlaku.` and rendered the
  source title `Syarat PPDB SD Unit A`.

Result: pass for a matching full-text query and unit isolation. Natural-language
recall is limited, and vector retrieval was not exercised.

### 9. Cross-User And Cross-Unit Authorization

The browser used User A's development bearer token.

- The Unit B conversation owned by User A returned `403` for history loading.
  CORS headers were present and the UI showed
  `Riwayat percakapan tidak dapat dimuat.`
- User B's conversation returned `404` for history loading. CORS headers were
  present and the same safe UI error appeared.
- Neither denied request created a run or message and neither invoked Python.

Result: pass. The 403 versus 404 split exposes scope failure only for an owned
conversation while concealing another user's resource.

### 10. Backend And ADK Process Restart Behavior

Go performed graceful shutdown, then restarted against the same database. The
Python ADK process was also stopped and restarted with the corrected Go API
base URL.

- Go `/health/live` and `/health/ready` each returned `200` after restart.
- PostgreSQL remained at migration `4`, `dirty=false`.
- Redis returned `PONG`; readiness covered PostgreSQL and Redis dependencies.
- Python `/health/ready` returned `200` with config and engine checks ready.
- Completed and terminal Go replays succeeded after restart without a new ADK
  run.
- Browser history remained available and displayed the original messages.

The run covers restart after terminal persistence. It does not claim automatic
recovery or terminalization of a run that was actively `running` when either
process died.

Result: pass for restart persistence and replay. Active-run crash recovery is
not implemented.

## Canonical Error And Idempotency Evidence

A completed key reused with different content returned `409` and the canonical
envelope:

```json
{
  "error": {
    "code": "IDEMPOTENCY_KEY_REUSED",
    "message": "This idempotency key was already used for a different request.",
    "request_id": "eb6f4bbcb4f9583999d59d8784365a50"
  }
}
```

No run or message count changed. The conversation remained at four runs and
eight messages.

The active-execution race used this safe body:

```json
{
  "error": {
    "code": "ACTIVE_EXECUTION",
    "message": "This conversation already has an active execution.",
    "request_id": "20e3a8017427955dd5a2ab592ff22049"
  }
}
```

The response exposed the standard request and trace IDs but omitted the
contractual recovery run headers described above.

## Relevant Database Assertions

The original valid conversation after normal, interrupted, failed, and an
earlier exploratory concurrent submission contained:

| State | Runs | Messages | Inbound | Assistant |
| --- | ---: | ---: | ---: | ---: |
| Original conversation | 4 | 8 | 4 | 4 |

Its idempotent replay and mismatch probes did not change those counts. The clean
concurrent conversation contained one completed run, one inbound message, and
one assistant message. The two-tab UI conversation also contained one completed
run and exactly one accepted inbound/assistant pair.

The valid knowledge assistant record persisted this evidence shape:

```json
{
  "evidence": [
    {
      "reference": "dd000000-0000-4000-8000-000000000001",
      "source_id": "cc000000-0000-4000-8000-000000000001",
      "document_title": "Syarat PPDB SD Unit A"
    }
  ],
  "usage": {
    "provider": "deterministic",
    "model": "deterministic/test",
    "input_tokens": 10,
    "output_tokens": 18
  }
}
```

## Logs And Failure Traces

Representative Python lifecycle records were:

```text
status=completed request_id=fb18393e-3d25-4e05-b3f4-09ba9f983bbe events=5
status=cancelled error_code=CANCELLED request_id=936f8b82-fa09-4508-9842-f8cd5b38b6ed events=3
status=failed error_code=PROVIDER_ERROR request_id=fdadccd8-4356-44fe-ba0c-46807e729f24 events=4
status=completed request_id=40c76063-0cfa-4aa9-8350-b15c69ac2196 events=7 tool_names=[search_knowledge]
```

Representative Go route records were:

```text
POST /internal/v1/knowledge/search status=200 request_id=40c76063-0cfa-4aa9-8350-b15c69ac2196
POST /api/v1/conversations/:id/messages status=200 request_id=53dcccb8afe230846db38bc455380adb
GET  /api/v1/conversations/:id/messages status=403 request_id=2898d857d40c2d44b733cf24aa4e6475
GET  /api/v1/conversations/:id/messages status=404 request_id=3b2fc6c27411d4e99cdedc01c36b233d
POST /api/v1/conversations/:id/messages status=200 request_id=ba6aeb21515be55cb695aa9b0f181a6d duration_ms=17
GET  /health/live status=200
GET  /health/ready status=200
```

The first exploratory knowledge attempt used the wrong temporary harness URL,
`http://127.0.0.1:18080`. The harness was corrected to the Go API at port
`8080`, the process was restarted, and the successful internal search above was
then captured. The two subsequent `Apa syarat PPDB SD?` failures were real query
recall failures from required-term full-text matching, not transport failures.

## Automated Checks

### Frontend

```text
npm test              PASS, 41 tests, 0 failures
npm run lint          PASS
npm run typecheck     PASS
npm run build         PASS, 12 routes generated
```

Node emitted module-type performance warnings during the test runner. They did
not fail the suite.

### Go And Contracts

```text
gofmt -l .                         PASS, no files listed
go vet ./...                       PASS
go test -race ./...                PASS
OpenAPI Redocly validation        PASS
git diff --check                   PASS
Docker build                       PASS, image alulum-api:e2e-3d17ca8
```

The first Go race run failed because the newly created test database had no
migrations. After migration up/down/up the same suite passed. Runtime evidence
was never truncated.

### Python ADK

```text
pytest -q                         PASS, 74 tests, 0 failures
ruff check .                      PASS
ruff format --check .             PASS, 24 files formatted
```

Ruff was installed only into the temporary `/tmp` virtualenv used for this
test. The agent-runtime worktree stayed clean.

### Runtime Health

```text
GET http://127.0.0.1:8080/health/live   200 {"status":"ok"}
GET http://127.0.0.1:8080/health/ready  200 {"status":"ready"}
GET http://127.0.0.1:18081/health/ready 200 {"status":"ready","checks":{"config":"ok","engine":"ok"}}
Redis PING                              PONG
PostgreSQL migration                    4, dirty=false
```

## Known Limitations

- The active-execution `409` response for a different key lacks
  `X-Run-ID`, `X-Run-Status`, and `X-Idempotency-Replay`, despite the frontend
  recovery contract and API documentation. The UI's manual reload restores
  history but leaves its stale processing banner visible.
- Knowledge search uses full-text `websearch_to_tsquery` with all query terms
  required. A natural question containing a term absent from the chunk returns
  no evidence even when a shorter matching phrase would succeed.
- pgvector is installed and the embedding column exists, but this run exercised
  full-text retrieval only. No embedding, vector similarity, or provider path
  was validated.
- Restart persistence was verified after the run had reached `completed`,
  `failed`, or `cancelled`. Automatic recovery of a queued or running execution
  after process death remains undefined and unimplemented.
- The deterministic runner substitutes model reasoning. Live DeepSeek behavior,
  model output quality, tool-choice reliability, and provider streaming were not
  tested.
- Development bearer authentication was used. Production authentication remains
  blocked by ADR-008 and was not exercised.
- Conversation creation and numeric fixture IDs were prepared through the API
  and isolated SQL because the current frontend still relies on development
  conversation-list fixtures.
- TLS, reverse proxy routing, public `/internal/**` denial, multi-instance
  ordering, load, and long-duration soak behavior were outside this run.

## Reproduction

The harness requires a checked-out Agent Runtime with the tested commit and a
Python environment containing its current dependencies.

### 1. Start isolated dependencies

```bash
docker run --rm -d --name alulum-e2e-postgres \
  -e POSTGRES_USER=alulum -e POSTGRES_PASSWORD=alulum \
  -e POSTGRES_DB=alulum_e2e -p 55433:5432 pgvector/pgvector:pg16
docker run --rm -d --name alulum-e2e-redis \
  -p 56380:6379 redis:7-alpine
```

### 2. Migrate and seed

```bash
cd /path/to/alulum-ai-chatbot/backend/services/api
export DATABASE_URL='postgres://alulum:alulum@127.0.0.1:55433/alulum_e2e?sslmode=disable'
go run ./cmd/migrate -direction up
docker exec -i alulum-e2e-postgres psql \
  -U alulum -d alulum_e2e -v ON_ERROR_STOP=1 < test/e2e/seed.sql
```

The seed uses fixed fixture UUIDs and a transaction. Apply it to an isolated
database only.

### 3. Start Go

```bash
cd /path/to/alulum-ai-chatbot/backend/services/api
export DATABASE_URL='postgres://alulum:alulum@127.0.0.1:55433/alulum_e2e?sslmode=disable'
export REDIS_URL='redis://127.0.0.1:56380/0'
export AUTH_DEV_USER_ID='10000000-0000-4000-8000-000000000001'
export AUTH_DEV_BEARER_TOKEN='replace-with-local-token-a'
export AGENT_GO_INTERNAL_TOKEN='replace-with-local-internal-token'
export AGENT_RUNTIME_URL='http://127.0.0.1:18081'
export AGENT_RUNTIME_SERVICE_TOKEN='replace-with-runtime-service-token'
export AGENT_RUNTIME_TIMEOUT='30s'
export CORS_ALLOWED_ORIGINS='http://localhost:3000'
go run ./cmd/api
```

### 4. Start deterministic Python ADK

```bash
cd /path/to/alulum-ai-chatbot/agent-runtime/services/agent-runtime
export AGENT_INTERNAL_TOKEN="$AGENT_RUNTIME_SERVICE_TOKEN"
export AGENT_GO_INTERNAL_TOKEN="$AGENT_GO_INTERNAL_TOKEN"
export AGENT_GO_API_BASE_URL='http://127.0.0.1:8080'
export E2E_ADK_PORT='18081'
PYTHONPATH=. /path/to/python /path/to/alulum-ai-chatbot/backend/services/api/test/e2e/deterministic_adk.py
```

`AGENT_GO_API_BASE_URL` must point to Go. The harness deliberately resets its
counters when the process starts and exposes `GET /test/stats` and
`POST /test/reset` for assertions.

### 5. Start frontend development auth

```bash
cd /path/to/alulum-ai-chatbot/frontend/apps/web
export NEXT_PUBLIC_API_BASE_URL='http://localhost:8080'
export ALULUM_DEV_AUTH='true'
export ALULUM_API_DEV_TOKEN="$AUTH_DEV_BEARER_TOKEN"
npm run dev -- -H 0.0.0.0 -p 3000
```

Log in as `user-a@example.test` and open
`http://localhost:3000/conversations/aa000000-0000-4000-8000-000000000001`.

### 6. Core HTTP probes

```bash
curl -sS http://127.0.0.1:8080/health/live
curl -sS http://127.0.0.1:8080/health/ready
curl -sS http://127.0.0.1:18081/test/stats

curl -sS -D - \
  -H "Authorization: Bearer $AUTH_DEV_BEARER_TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: msg-12d79577-1747-4f76-9693-5eeebf632c5a' \
  --data '{"message":"Halo deterministic E2E"}' \
  http://127.0.0.1:8080/api/v1/conversations/aa000000-0000-4000-8000-000000000001/messages

curl -sS -D - \
  -H "Authorization: Bearer $AUTH_DEV_BEARER_TOKEN" \
  http://127.0.0.1:8080/api/v1/conversations/aa000000-0000-4000-8000-000000000002/messages

curl -sS -D - \
  -H "Authorization: Bearer $AUTH_DEV_BEARER_TOKEN" \
  http://127.0.0.1:8080/api/v1/conversations/bb000000-0000-4000-8000-000000000001/messages
```

Repeat the first POST with the same body and key to exercise completed replay.
Use a different body with the same key to exercise
`IDEMPOTENCY_KEY_REUSED`. Submit `syarat PPDB SD` with a new key to exercise the
knowledge tool.

### 7. Database assertions

```bash
docker exec alulum-e2e-postgres psql -U alulum -d alulum_e2e -P pager=off -c "
SELECT r.id, r.status, r.failure_code, r.idempotency_key,
       r.trigger_message_id,
       (SELECT content FROM messages WHERE id = r.trigger_message_id) AS inbound,
       (SELECT count(*) FROM messages WHERE agent_run_id = r.id) AS assistant
FROM agent_runs r
WHERE r.conversation_id = 'aa000000-0000-4000-8000-000000000001'
ORDER BY r.created_at;"
```

### 8. Checks

```bash
cd /path/to/alulum-ai-chatbot/frontend/apps/web
npm test
npm run lint
npm run typecheck
npm run build

cd /path/to/alulum-ai-chatbot/backend/services/api
gofmt -l .
go vet ./...
TEST_DATABASE_URL='postgres://alulum:alulum@127.0.0.1:55433/alulum_e2e_tests?sslmode=disable' \
  go test -race ./...

cd /path/to/alulum-ai-chatbot/backend
npx --yes @redocly/cli@latest lint packages/contracts/openapi/openapi.yaml \
  --skip-rule no-empty-servers
git diff --check
docker build --tag alulum-api:e2e ./services/api

cd /path/to/alulum-ai-chatbot/agent-runtime/services/agent-runtime
AGENT_CONTRACTS_DIR=/path/to/alulum-ai-chatbot/backend/packages/contracts \
  python -m pytest -q
ruff check .
ruff format --check .
```

## Files Added By This Verification

- `services/api/test/e2e/deterministic_adk.py`
- `services/api/test/e2e/seed.sql`
- `docs/e2e/full-stack-integration-2026-12-03.md`

No application source or shared contract was changed.
