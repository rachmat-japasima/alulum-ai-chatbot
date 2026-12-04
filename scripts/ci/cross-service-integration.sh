#!/usr/bin/env bash
set -euo pipefail

go_source="${1:?usage: cross-service-integration.sh <go-source> <python-source>}"
python_source="${2:?usage: cross-service-integration.sh <go-source> <python-source>}"
: "${DATABASE_URL:?DATABASE_URL is required}"
: "${CROSS_SERVICE_TOKEN:?CROSS_SERVICE_TOKEN is required}"

python_bin="${PYTHON_BIN:-python3}"
runtime_mode="${CROSS_SERVICE_RUNTIME_MODE:-process}"
adk_port=""
runtime_url=""
evidence_dir="${EVIDENCE_DIR:-$(pwd)/artifacts/cross-service}"
script_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
controller_api="$script_root/services/api"
go_api="$go_source/services/api"
python_runtime="$python_source/services/agent-runtime"
runtime_script="$script_root/scripts/ci/cross_service_runtime.py"
boundary_fixture="$script_root/scripts/ci/fixtures/cross_service_boundary_test.go"
runtime_pid=""
runtime_container=""
runtime_volume=""
runtime_image_owned=false
test_root=""
run_key="$$-${RANDOM}"
runtime_image="${CROSS_SERVICE_RUNTIME_IMAGE:-alulum-agent-runtime:p83i-${run_key}}"
docker_build_network="${DOCKER_BUILD_NETWORK:-default}"

mkdir -p "$evidence_dir"
summary="$evidence_dir/summary.log"
exec_summary() { printf '%s\n' "$*" | tee -a "$summary"; }
fail() { exec_summary "ERROR: $*"; exit 1; }
require_file() { [[ -f "$1" ]] || fail "required file is missing: $1"; }

command -v go >/dev/null || fail "go is required"
command -v curl >/dev/null || fail "curl is required"
command -v "$python_bin" >/dev/null || fail "$python_bin is required"
command -v python3 >/dev/null || fail "python3 is required for runtime orchestration"
case "$runtime_mode" in
  process) ;;
  docker)
    command -v docker >/dev/null || fail "docker is required for persistent runtime integration"
    ;;
  *) fail "unsupported CROSS_SERVICE_RUNTIME_MODE=$runtime_mode" ;;
esac
require_file "$go_api/go.mod"
require_file "$python_runtime/pyproject.toml"
require_file "$runtime_script"
require_file "$boundary_fixture"

test_root=$(mktemp -d /tmp/alulum-p83f-cross-service.XXXXXX)
mkdir -p "$test_root/services"
cp -a "$go_api" "$test_root/services/api"
cp "$boundary_fixture" "$test_root/services/api/internal/agent_gateway/p83f_boundary_test.go"
test_api="$test_root/services/api"

cleanup() {
  status=$?
  if [[ -n "$runtime_pid" ]] && kill -0 "$runtime_pid" 2>/dev/null; then
    kill "$runtime_pid" 2>/dev/null || true
    wait "$runtime_pid" 2>/dev/null || true
  fi
  if [[ -n "$runtime_container" ]]; then
    docker rm -f "$runtime_container" >/dev/null 2>&1 || true
  fi
  if [[ -n "$runtime_volume" ]]; then
    docker volume rm -f "$runtime_volume" >/dev/null 2>&1 || true
  fi
  if [[ "$runtime_image_owned" == true ]]; then
    docker image rm -f "$runtime_image" >/dev/null 2>&1 || true
  fi
  if [[ -n "$test_root" && "$test_root" == /tmp/alulum-p83f-cross-service.* ]]; then
    rm -rf "$test_root"
  fi
  return "$status"
}
trap cleanup EXIT INT TERM

choose_port() {
  python3 - <<'PY'
import socket

with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
    listener.bind(("127.0.0.1", 0))
    print(listener.getsockname()[1])
PY
}

assert_process_owns_listener() {
  local port="$1" pid="$2" owner
  command -v ss >/dev/null || fail "ss is required to verify runtime port ownership"
  owner=$(ss -ltnp "sport = :$port" 2>/dev/null | sed -n 's/.*pid=\([0-9][0-9]*\).*/\1/p' | head -1)
  [[ -n "$owner" ]] || fail "no listener was found on allocated port $port"
  [[ "$owner" == "$pid" ]] || fail "port $port is owned by pid $owner, expected child pid $pid"
}

exec_summary "go_source=$(git -C "$go_source" rev-parse HEAD)"
exec_summary "python_source=$(git -C "$python_source" rev-parse HEAD)"

mapfile -t shared_schemas < <(cd "$go_source/packages/contracts" && find . -type f -name '*.json' | sort)
[[ ${#shared_schemas[@]} -gt 0 ]] || fail "no shared JSON schemas were found"
for relative in "${shared_schemas[@]}"; do
  cmp -s "$go_source/packages/contracts/$relative" "$python_source/packages/contracts/$relative" \
    || fail "shared schema differs between candidates: ${relative#./}"
done
exec_summary "shared_json_schema_count=${#shared_schemas[@]} all_byte_identical=true"

(
  cd "$go_api"
  DATABASE_URL="$DATABASE_URL" go run ./cmd/migrate -direction up
) 2>&1 | tee "$evidence_dir/migrate-up.log"
expected_migration=$(find "$go_api/migrations" -maxdepth 1 -name '*.up.sql' -printf '%f\n' | sed -E 's/^0+([0-9]+)_.*/\1/' | sort -n | tail -1)
[[ -n "$expected_migration" ]] || fail "could not derive expected migration version from Go candidate"
(
  cd "$controller_api"
  DATABASE_URL="$DATABASE_URL" go run ./cmd/schemaverify -expected "$expected_migration"
) 2>&1 | tee "$evidence_dir/migrate-verify.log"
grep -q 'dirty=false' "$evidence_dir/migrate-verify.log" || fail "migration verification did not report a clean schema"
exec_summary "migration_preflight=clean_and_compatible"

if [[ "$runtime_mode" == "process" ]]; then
  adk_port="${CROSS_SERVICE_FIXED_PORT:-$(choose_port)}"
  runtime_url="http://127.0.0.1:${adk_port}"
  process_data_dir="$test_root/runtime-data"
  (
    cd "$python_runtime"
    exec env \
      AGENT_ENVIRONMENT=e2e \
      AGENT_INTERNAL_TOKEN="$CROSS_SERVICE_TOKEN" \
      AGENT_GO_INTERNAL_TOKEN="$CROSS_SERVICE_TOKEN" \
      AGENT_LLM_API_KEY=deterministic-unused \
      AGENT_LLM_MODEL=deterministic/test \
      AGENT_GO_API_BASE_URL="http://127.0.0.1:18080" \
      AGENT_DATA_DIR="$process_data_dir" \
      AGENT_RUN_REGISTRY_DB="$process_data_dir/adk_runs.db" \
      AGENT_REQUIRE_PERSISTENT_STORAGE=false \
      AGENT_SESSION_DB_URL=memory \
      E2E_ADK_HOST=127.0.0.1 \
      E2E_ADK_PORT="$adk_port" \
      PYTHONPATH="$python_runtime${PYTHONPATH:+:$PYTHONPATH}" \
      "$python_bin" "$runtime_script"
  ) >"$evidence_dir/agent-runtime.log" 2>&1 &
  runtime_pid=$!
  exec_summary "runtime_mode=process port=$adk_port"
elif [[ "$runtime_mode" == "docker" ]]; then
  runtime_container="p83i-cross-runtime-${run_key}"
  runtime_volume="p83i-cross-data-${run_key}"
  if [[ "${CROSS_SERVICE_SKIP_IMAGE_BUILD:-0}" != "1" ]] \
    && ! docker build --network "$docker_build_network" --tag "$runtime_image" "$python_runtime" \
      >"$evidence_dir/runtime-build.log" 2>&1; then
    cat "$evidence_dir/runtime-build.log"
    fail "persistent runtime image build failed"
  fi
  if [[ "${CROSS_SERVICE_SKIP_IMAGE_BUILD:-0}" != "1" ]]; then
    runtime_image_owned=true
  fi
  docker volume create "$runtime_volume" >/dev/null
  if ! docker run -d --name "$runtime_container" \
    --mount "type=volume,source=$runtime_volume,target=/data" \
    --mount "type=bind,source=$runtime_script,target=/tmp/cross_service_runtime.py,readonly" \
    --publish 127.0.0.1::8081 \
    --env PYTHONPATH=/app \
    --env AGENT_ENVIRONMENT=e2e \
    --env AGENT_INTERNAL_TOKEN="$CROSS_SERVICE_TOKEN" \
    --env AGENT_GO_INTERNAL_TOKEN="$CROSS_SERVICE_TOKEN" \
    --env AGENT_LLM_API_KEY=deterministic-unused \
    --env AGENT_LLM_MODEL=deterministic/test \
    --env AGENT_GO_API_BASE_URL=http://127.0.0.1:18080 \
    --env AGENT_DATA_DIR=/data \
    --env AGENT_RUN_REGISTRY_DB=/data/adk_runs.db \
    --env AGENT_REQUIRE_PERSISTENT_STORAGE=true \
    --env AGENT_SESSION_DB_URL=memory \
    --env E2E_ADK_HOST=0.0.0.0 \
    --env E2E_ADK_PORT=8081 \
    "$runtime_image" python /tmp/cross_service_runtime.py \
    >"$evidence_dir/runtime-container-id.txt" 2>&1; then
    cat "$evidence_dir/runtime-container-id.txt"
    fail "persistent runtime container failed to start"
  fi
  adk_port=$(docker port "$runtime_container" 8081/tcp | awk -F: 'NR==1 {print $NF}')
  [[ -n "$adk_port" ]] || fail "persistent runtime container did not publish a host port"
  runtime_url="http://127.0.0.1:${adk_port}"
  exec_summary "runtime_mode=docker container=$runtime_container volume=$runtime_volume port=$adk_port"
fi

runtime_ready=false
for _ in $(seq 1 120); do
  if [[ "$runtime_mode" == "process" ]] && ! kill -0 "$runtime_pid" 2>/dev/null; then
    cat "$evidence_dir/agent-runtime.log"
    fail "agent runtime exited before becoming healthy"
  fi
  if [[ "$runtime_mode" == "docker" ]] \
    && [[ "$(docker inspect -f '{{.State.Running}}' "$runtime_container" 2>/dev/null)" != "true" ]]; then
    docker logs "$runtime_container" >"$evidence_dir/agent-runtime.log" 2>&1 || true
    cat "$evidence_dir/agent-runtime.log"
    fail "persistent runtime container exited before becoming healthy"
  fi
  if curl -fsS "$runtime_url/health/live" >"$evidence_dir/runtime-live.json" 2>/dev/null \
    && curl -fsS "$runtime_url/health/ready" >"$evidence_dir/runtime-ready.json" 2>/dev/null; then
    if [[ "$runtime_mode" == "process" ]]; then
      assert_process_owns_listener "$adk_port" "$runtime_pid"
    else
      mapped=$(docker port "$runtime_container" 8081/tcp | awk -F: 'NR==1 {print $NF}')
      [[ "$mapped" == "$adk_port" ]] || fail "runtime port mapping changed during readiness check"
    fi
    runtime_ready=true
    break
  fi
  sleep 0.5
done
[[ "$runtime_ready" == true ]] || fail "agent runtime health/readiness did not become ready"
exec_summary "agent_runtime_live=$(cat "$evidence_dir/runtime-live.json")"
exec_summary "agent_runtime_ready=$(cat "$evidence_dir/runtime-ready.json")"

if [[ "$runtime_mode" == "docker" ]]; then
  docker exec -i "$runtime_container" python - >"$evidence_dir/runtime-storage.json" <<'PY'
import json
import sqlite3
from pathlib import Path

from runtime.config import Config

config = Config.from_env()
database = Path(config.run_registry_path)
connection = sqlite3.connect(database)
print(
    json.dumps(
        {
            "data_dir": config.data_dir,
            "registry": str(database),
            "persistent_mount": Path(config.data_dir).is_mount(),
            "journal_mode": connection.execute("PRAGMA journal_mode").fetchone()[0],
            "integrity": connection.execute("PRAGMA integrity_check").fetchone()[0],
        },
        sort_keys=True,
    )
)
connection.close()
PY
  python3 - "$evidence_dir/runtime-storage.json" <<'PY'
import json
import sys

storage = json.load(open(sys.argv[1], encoding="utf-8"))
assert storage["data_dir"] == "/data", storage
assert storage["registry"] == "/data/adk_runs.db", storage
assert storage["persistent_mount"] is True, storage
assert storage["journal_mode"] == "wal", storage
assert storage["integrity"] == "ok", storage
print(
    "persistent_storage="
    f"mount:{storage['data_dir']} registry:{storage['registry']} "
    f"journal:{storage['journal_mode']} integrity:{storage['integrity']}"
)
PY
  exec_summary "persistent_storage=$(cat "$evidence_dir/runtime-storage.json")"
fi

run_go_test() {
  label="$1"
  package="$2"
  pattern="$3"
  set +e
  (
    cd "$test_api"
    TEST_DATABASE_URL="$DATABASE_URL" \
    TEST_AGENT_RUNTIME_URL="$runtime_url" \
    TEST_AGENT_RUNTIME_TOKEN="$CROSS_SERVICE_TOKEN" \
      go test -race -count=1 -json -run "$pattern" "$package" \
        >"$evidence_dir/go-$label.json" 2>"$evidence_dir/go-$label.stderr.log"
  )
  status=$?
  set -e
  if [[ $status -ne 0 ]]; then
    cat "$evidence_dir/go-$label.stderr.log" >&2 || true
    fail "Go test group $label failed with exit code $status"
  fi
  exec_summary "go_test_group=$label status=passed"
}

run_go_test control ./internal/agent_gateway '^TestControlClientAgainstDeterministicRuntime$'
run_go_test recovery ./internal/recovery '^TestRecoveryWorkerAgainstDeterministicRuntime$'
run_go_test truncation-mapping ./internal/recovery '^TestWorkerDoesNotRepresentTruncatedCompletionAsComplete$'
run_go_test local-uuid ./internal/agent_gateway '^TestControlRejectsInvalidRunUUIDBeforeHTTP$'
run_go_test runtime-boundary ./internal/agent_gateway '^TestP83FCrossServiceTruncationBoundary$'

"$python_bin" - "$evidence_dir" <<'PY' | tee -a "$summary"
import glob
import json
import sys

required = {
    "TestControlClientAgainstDeterministicRuntime",
    "TestRecoveryWorkerAgainstDeterministicRuntime",
    "TestWorkerDoesNotRepresentTruncatedCompletionAsComplete",
    "TestControlRejectsInvalidRunUUIDBeforeHTTP",
    "TestP83FCrossServiceTruncationBoundary",
}
passed, skipped = set(), set()
for path in glob.glob(sys.argv[1] + "/go-*.json"):
    with open(path, encoding="utf-8") as stream:
        for line in stream:
            try:
                event = json.loads(line)
            except json.JSONDecodeError:
                continue
            test = event.get("Test")
            if not test:
                continue
            if event.get("Action") == "pass":
                passed.add(test)
            elif event.get("Action") == "skip":
                skipped.add(test)
missing = sorted(required - passed)
if missing or skipped & required:
    raise SystemExit(f"required Go tests missing={missing} skipped={sorted(skipped & required)}")
print(f"go_required_tests_passed={len(required)} skipped=0")
PY

junit="$evidence_dir/python-junit.xml"
python_log="$evidence_dir/python-tests.log"
python_stderr="$evidence_dir/python-tests.stderr.log"
set +e
(
  cd "$python_runtime"
  AGENT_CONTRACTS_DIR="$go_source/packages/contracts" \
  AGENT_CONTROL_SCHEMA="$go_source/packages/contracts/events/agent-runtime.control.v1.schema.json" \
  AGENT_REQUIRE_CONTRACT_SCHEMAS=true \
    "$python_bin" -m pytest -q --junitxml="$junit" tests >"$python_log" 2>"$python_stderr"
)
python_status=$?
set -e
cat "$python_log"
if [[ $python_status -ne 0 ]]; then
  cat "$python_stderr" >&2 || true
  fail "Python schema-dependent tests failed with exit code $python_status"
fi

python3 "$script_root/scripts/ci/assert-python-contract-junit.py" "$junit" \
  | tee -a "$summary"

exec_summary "cross_service_status=passed"
