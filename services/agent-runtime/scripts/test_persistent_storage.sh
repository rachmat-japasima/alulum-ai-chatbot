#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
image="${RUNTIME_IMAGE:-alulum-agent-runtime:p83g-test}"
build_network="${DOCKER_BUILD_NETWORK:-default}"
suffix="$$"
volume="alulum-p83g-storage-${suffix}"
container="alulum-p83g-runtime-${suffix}"
test_container="alulum-p83g-probe-${suffix}"
token="p83g-container-token"
request_id="$(python3 -c 'import uuid; print(uuid.uuid4())')"
tombstone_id="$(python3 -c 'import uuid; print(uuid.uuid4())')"
active_id="$(python3 -c 'import uuid; print(uuid.uuid4())')"
conversation_id="$(python3 -c 'import uuid; print(uuid.uuid4())')"
port=""

cleanup() {
  status=$?
  docker rm -f "$container" "$test_container" >/dev/null 2>&1 || true
  docker volume rm -f "$volume" >/dev/null 2>&1 || true
  return "$status"
}
trap cleanup EXIT INT TERM

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

runtime_env() {
  printf '%s\n' \
    -e AGENT_ENVIRONMENT=test \
    -e "AGENT_INTERNAL_TOKEN=$token" \
    -e "AGENT_GO_INTERNAL_TOKEN=$token" \
    -e AGENT_LLM_API_KEY=deterministic-unused \
    -e AGENT_LLM_MODEL=deterministic/test \
    -e AGENT_GO_API_BASE_URL=http://127.0.0.1:18080 \
    -e AGENT_SESSION_DB_URL=memory \
    -e AGENT_DATA_DIR=/data \
    -e AGENT_RUN_REGISTRY_DB=/data/adk_runs.db \
    -e AGENT_REQUIRE_PERSISTENT_STORAGE=true
}

start_runtime() {
  mapfile -t env_args < <(runtime_env)
  docker run -d --name "$container" \
    --mount "type=volume,source=$volume,target=/data" \
    -p 127.0.0.1::8081 \
    "${env_args[@]}" \
    "$image" >/dev/null
  port=$(docker port "$container" 8081/tcp | awk -F: 'NR==1 {print $NF}')
  [[ -n "$port" ]] || fail "runtime port was not published"
  wait_ready
}

wait_ready() {
  for _ in $(seq 1 60); do
    port=$(docker port "$container" 8081/tcp | awk -F: 'NR==1 {print $NF}')
    [[ -n "$port" ]] || fail "runtime port is unavailable while waiting for readiness"
    if curl -fsS "http://127.0.0.1:${port}/health/ready" >/tmp/p83g-ready.json 2>/dev/null; then
      return 0
    fi
    if ! docker inspect -f '{{.State.Running}}' "$container" 2>/dev/null | grep -q true; then
      docker logs "$container" 2>&1 || true
      fail "runtime exited before readiness"
    fi
    sleep 0.5
  done
  docker port "$container" 8081/tcp >&2 || true
  docker logs "$container" 2>&1 || true
  fail "runtime readiness timed out"
}

remove_runtime() {
  docker stop "$container" >/dev/null
  docker rm "$container" >/dev/null
  port=""
}

get_run() {
  local id="$1"
  curl -fsS -H "Authorization: Bearer $token" \
    "http://127.0.0.1:${port}/internal/v1/runs/$id"
}

assert_completed() {
  python3 - "$1" <<'PY'
import json
import sys

snapshot = json.loads(sys.argv[1])
assert snapshot["status"] == "completed", snapshot
assert snapshot["terminal_result"]["content"] == "persistent answer", snapshot
assert snapshot["terminal_result"]["error_code"] is None, snapshot
PY
}

assert_tombstone() {
  python3 - "$1" <<'PY'
import json
import sys

snapshot = json.loads(sys.argv[1])
assert snapshot["status"] == "cancelled", snapshot
assert snapshot["cancel_requested"] is True, snapshot
assert snapshot["terminal_result"]["error_code"] == "ABANDONED_BEFORE_START", snapshot
PY
}

if [[ "${RUNTIME_SKIP_BUILD:-0}" != "1" ]]; then
  echo "building runtime image"
  docker build --network "$build_network" --tag "$image" "$root"
else
  echo "using runtime image $image"
fi
docker volume create "$volume" >/dev/null

echo "D1 start fresh named volume"
start_runtime
live=$(curl -fsS "http://127.0.0.1:${port}/health/live")
ready=$(curl -fsS "http://127.0.0.1:${port}/health/ready")
[[ "$live" == *'"status":"ok"'* ]] || fail "liveness failed"
[[ "$ready" == *'"status":"ready"'* ]] || fail "readiness failed"

uid=$(docker exec "$container" id -u)
[[ "$uid" != "0" ]] || fail "runtime container is running as root"

echo "creating completed registry record"
docker exec \
  -e P83G_REQUEST_ID="$request_id" \
  -e P83G_CONVERSATION_ID="$conversation_id" \
  "$container" python -c '
import os
from runtime.registry import RunRegistry
r = RunRegistry("/data/adk_runs.db", data_dir="/data", require_persistent_storage=True)
r.admit(request_id=os.environ["P83G_REQUEST_ID"], run_id="persistent-run", session_id=os.environ["P83G_CONVERSATION_ID"], instance_id="seed")
r.claim(os.environ["P83G_REQUEST_ID"])
r.finish(os.environ["P83G_REQUEST_ID"], status="completed", content="persistent answer")
r.close()
'
before=$(get_run "$request_id")
assert_completed "$before"

echo "creating cancellation tombstone through HTTP"
cancel_status=$(curl -sS -o /tmp/p83g-cancel.json -w '%{http_code}' \
  -X POST \
  -H "Authorization: Bearer $token" \
  -H "Idempotency-Key: $tombstone_id" \
  "http://127.0.0.1:${port}/internal/v1/runs/$tombstone_id/cancel")
[[ "$cancel_status" == "200" ]] || fail "tombstone cancellation status $cancel_status"
assert_tombstone "$(cat /tmp/p83g-cancel.json)"

storage_json=$(docker exec "$container" python -c '
import json, os, pathlib, pwd, sqlite3
p = pathlib.Path("/data/adk_runs.db")
conn = sqlite3.connect(p)
print(json.dumps({
  "path": str(p),
  "parent": str(p.parent),
  "mode": oct(p.stat().st_mode & 0o777),
  "uid": pwd.getpwuid(p.stat().st_uid).pw_name,
  "journal_mode": conn.execute("PRAGMA journal_mode").fetchone()[0],
  "integrity": conn.execute("PRAGMA integrity_check").fetchone()[0],
  "wal": pathlib.Path(str(p) + "-wal").exists(),
  "shm": pathlib.Path(str(p) + "-shm").exists(),
}))
conn.close()
')
python3 - "$storage_json" <<'PY'
import json
import sys
value = json.loads(sys.argv[1])
assert value["path"] == "/data/adk_runs.db", value
assert value["parent"] == "/data", value
assert value["mode"] == "0o600", value
assert value["uid"] == "app", value
assert value["journal_mode"] == "wal", value
assert value["integrity"] == "ok", value
assert value["wal"] and value["shm"], value
PY

echo "removing and recreating container on the same volume"
remove_runtime
start_runtime
after_recreate=$(get_run "$request_id")
assert_completed "$after_recreate"
assert_tombstone "$(get_run "$tombstone_id")"

echo "restarting application process on the same storage directory"
docker restart "$container" >/dev/null
wait_ready
after_restart=$(get_run "$request_id")
assert_completed "$after_restart"

echo "checking duplicate admission and integrity after restart"
duplicate_status=$(curl -sS -o /tmp/p83g-duplicate.json -w '%{http_code}' \
  -X POST \
  -H "Authorization: Bearer $token" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: $request_id" \
  --data "{\"contract_version\":\"1.1\",\"request_id\":\"$request_id\",\"trace_id\":\"trace-p83g\",\"conversation_id\":\"$conversation_id\",\"channel\":\"web\",\"user_message\":\"duplicate check\",\"locale\":\"id-ID\",\"context\":{},\"validated_scope\":{\"type\":\"all_units\"},\"allowed_tools\":[],\"response_mode\":\"stream\",\"timeout_ms\":60000}" \
  "http://127.0.0.1:${port}/internal/v1/runs")
[[ "$duplicate_status" == "409" ]] || fail "duplicate admission status $duplicate_status"

integrity=$(docker exec "$container" python -c 'import sqlite3; c=sqlite3.connect("/data/adk_runs.db"); print(c.execute("PRAGMA integrity_check").fetchone()[0]); c.close()')
[[ "$integrity" == "ok" ]] || fail "integrity check after restart was $integrity"
row_count=$(docker exec -e P83G_REQUEST_ID="$request_id" "$container" python -c 'import os, sqlite3; c=sqlite3.connect("/data/adk_runs.db"); print(c.execute("SELECT COUNT(*) FROM agent_runtime_runs WHERE request_id=?", (os.environ["P83G_REQUEST_ID"],)).fetchone()[0]); c.close()')
[[ "$row_count" == "1" ]] || fail "expected one persisted record, got $row_count"

echo "creating active record then hard-killing container"
docker exec -e P83G_ACTIVE_ID="$active_id" "$container" python -c '
import os
from runtime.registry import RunRegistry
r = RunRegistry("/data/adk_runs.db", data_dir="/data", require_persistent_storage=True)
r.admit(request_id=os.environ["P83G_ACTIVE_ID"], run_id="crash-run", session_id="crash-session", instance_id="old-process")
r.claim(os.environ["P83G_ACTIVE_ID"])
r.record_event(os.environ["P83G_ACTIVE_ID"], {"event_type": "message.delta", "content_delta": "durable partial"})
r.close()
'
docker kill "$container" >/dev/null
docker rm "$container" >/dev/null
port=""
start_runtime
interrupted=$(get_run "$active_id")
python3 - "$interrupted" <<'PY'
import json
import sys
value = json.loads(sys.argv[1])
assert value["status"] == "interrupted", value
assert value["terminal_result"]["error_code"] == "RUNTIME_INTERRUPTED", value
assert value["terminal_result"]["content"] == "durable partial", value
PY

integrity=$(docker exec "$container" python -c 'import sqlite3; c=sqlite3.connect("/data/adk_runs.db"); print(c.execute("PRAGMA integrity_check").fetchone()[0]); c.close()')
[[ "$integrity" == "ok" ]] || fail "integrity check after hard restart was $integrity"

echo "checking missing nested directory creation"
docker exec "$container" python -c '
from runtime.registry import RunRegistry
r = RunRegistry("/data/new/nested/adk_runs.db", data_dir="/data/new/nested")
r.close()
'
docker exec "$container" test -d /data/new/nested

echo "checking startup fails without a persistent mount"
mapfile -t env_args < <(runtime_env)
if docker run --name "$test_container" "${env_args[@]}" "$image" >/tmp/p83g-no-mount.log 2>&1; then
  fail "runtime started without a persistent mount"
fi
grep -q "not a persistent mount" /tmp/p83g-no-mount.log || fail "unmounted storage error was not clear"
docker rm "$test_container" >/dev/null 2>&1 || true

echo "checking startup fails on read-only storage"
if docker run --name "$test_container" \
  --mount "type=volume,source=$volume,target=/data,readonly" \
  "${env_args[@]}" "$image" >/tmp/p83g-readonly.log 2>&1; then
  fail "runtime started with a read-only storage mount"
fi
grep -q "not writable" /tmp/p83g-readonly.log || fail "read-only storage error was not clear"
docker rm "$test_container" >/dev/null 2>&1 || true

echo "checking startup fails on an invalid registry path"
if docker run --name "$test_container" \
  --mount "type=volume,source=$volume,target=/data" \
  "${env_args[@]}" \
  -e AGENT_RUN_REGISTRY_DB=/data/noncanonical.db \
  "$image" >/tmp/p83g-invalid-path.log 2>&1; then
  fail "runtime started with a noncanonical registry path"
fi
grep -q "run registry must be" /tmp/p83g-invalid-path.log || fail "invalid path error was not clear"
docker rm "$test_container" >/dev/null 2>&1 || true

echo "PASS persistent runtime storage container lifecycle"
