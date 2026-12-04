#!/usr/bin/env bash
set -euo pipefail

go_source="${1:?usage: cross-service-integration.sh <go-source> <python-source>}"
python_source="${2:?usage: cross-service-integration.sh <go-source> <python-source>}"
: "${DATABASE_URL:?DATABASE_URL is required}"
: "${CROSS_SERVICE_TOKEN:?CROSS_SERVICE_TOKEN is required}"

python_bin="${PYTHON_BIN:-python3}"
adk_port="${E2E_ADK_PORT:-18081}"
runtime_url="http://127.0.0.1:${adk_port}"
evidence_dir="${EVIDENCE_DIR:-$(pwd)/artifacts/cross-service}"
script_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
controller_api="$script_root/services/api"
go_api="$go_source/services/api"
python_runtime="$python_source/services/agent-runtime"
runtime_script="$script_root/scripts/ci/cross_service_runtime.py"
boundary_fixture="$script_root/scripts/ci/fixtures/cross_service_boundary_test.go"
runtime_pid=""
test_root=""

mkdir -p "$evidence_dir"
summary="$evidence_dir/summary.log"
exec_summary() { printf '%s\n' "$*" | tee -a "$summary"; }
fail() { exec_summary "ERROR: $*"; exit 1; }
require_file() { [[ -f "$1" ]] || fail "required file is missing: $1"; }

command -v go >/dev/null || fail "go is required"
command -v curl >/dev/null || fail "curl is required"
command -v "$python_bin" >/dev/null || fail "$python_bin is required"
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
  if [[ -n "$test_root" && "$test_root" == /tmp/alulum-p83f-cross-service.* ]]; then
    rm -rf "$test_root"
  fi
  return "$status"
}
trap cleanup EXIT INT TERM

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

(
  cd "$python_runtime"
  AGENT_INTERNAL_TOKEN="$CROSS_SERVICE_TOKEN" \
  AGENT_GO_INTERNAL_TOKEN="$CROSS_SERVICE_TOKEN" \
  AGENT_GO_API_BASE_URL="http://127.0.0.1:18080" \
  E2E_ADK_PORT="$adk_port" \
  PYTHONPATH="$python_runtime${PYTHONPATH:+:$PYTHONPATH}" \
    "$python_bin" "$runtime_script"
) >"$evidence_dir/agent-runtime.log" 2>&1 &
runtime_pid=$!

runtime_ready=false
for _ in $(seq 1 60); do
  if ! kill -0 "$runtime_pid" 2>/dev/null; then
    cat "$evidence_dir/agent-runtime.log"
    fail "agent runtime exited before becoming healthy"
  fi
  if curl -fsS "$runtime_url/health/live" >"$evidence_dir/runtime-live.json" 2>/dev/null \
    && curl -fsS "$runtime_url/health/ready" >"$evidence_dir/runtime-ready.json" 2>/dev/null; then
    runtime_ready=true
    break
  fi
  sleep 0.5
done
[[ "$runtime_ready" == true ]] || fail "agent runtime health/readiness did not become ready"
exec_summary "agent_runtime_live=$(cat "$evidence_dir/runtime-live.json")"
exec_summary "agent_runtime_ready=$(cat "$evidence_dir/runtime-ready.json")"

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
    "$python_bin" -m pytest -q --junitxml="$junit" tests >"$python_log" 2>"$python_stderr"
)
python_status=$?
set -e
cat "$python_log"
if [[ $python_status -ne 0 ]]; then
  cat "$python_stderr" >&2 || true
  fail "Python schema-dependent tests failed with exit code $python_status"
fi

"$python_bin" - "$junit" <<'PY' | tee -a "$summary"
import sys
import xml.etree.ElementTree as ET

required = {
    "test_control_snapshots_match_go_schema_when_available",
    "test_events_and_request_match_canonical_schemas",
    "test_malformed_control_request_id_returns_400",
    "test_non_canonical_uuid_text_is_rejected",
    "test_terminal_content_boundaries_are_explicit",
    "test_cancel_before_admission_creates_tombstone_and_blocks_late_admit",
}
root = ET.parse(sys.argv[1]).getroot()
cases = list(root.iter("testcase"))
names = {case.attrib.get("name", "").split("[", 1)[0] for case in cases}
skipped = sum(1 for case in cases if case.find("skipped") is not None)
failed = sum(1 for case in cases if case.find("failure") is not None or case.find("error") is not None)
missing = sorted(required - names)
if not cases or skipped or failed or missing:
    raise SystemExit(
        f"python tests={len(cases)} failed={failed} skipped={skipped} missing_required={missing}"
    )
print(f"python_tests={len(cases)} passed={len(cases)} failed=0 skipped=0")
PY

exec_summary "cross_service_status=passed"
