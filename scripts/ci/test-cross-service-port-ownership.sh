#!/usr/bin/env bash
set -euo pipefail

go_source="${1:?usage: test-cross-service-port-ownership.sh <go-source> <python-source>}"
python_source="${2:?usage: test-cross-service-port-ownership.sh <go-source> <python-source>}"
: "${DATABASE_URL:?DATABASE_URL is required}"
: "${CROSS_SERVICE_TOKEN:?CROSS_SERVICE_TOKEN is required}"

evidence_dir="${EVIDENCE_DIR:-$(pwd)/artifacts/p83i-port-ownership}"
script_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
stale_port="${STALE_LISTENER_PORT:-18081}"
stale_pid=""
fake_runtime=""
mkdir -p "$evidence_dir"

cleanup() {
  status=$?
  if [[ -n "$stale_pid" ]] && kill -0 "$stale_pid" 2>/dev/null; then
    kill "$stale_pid" 2>/dev/null || true
    wait "$stale_pid" 2>/dev/null || true
  fi
  if [[ -n "$fake_runtime" ]]; then
    rm -f "$fake_runtime"
  fi
  return "$status"
}
trap cleanup EXIT INT TERM

python3 - "$stale_port" >"$evidence_dir/stale-listener.log" 2>&1 <<'PY' &
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        body = b'{"status":"ready"}'
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, format, *args):
        pass


HTTPServer(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
PY
stale_pid=$!

for _ in $(seq 1 40); do
  if curl -fsS "http://127.0.0.1:${stale_port}/health/ready" >/dev/null 2>&1; then
    break
  fi
  sleep 0.1
done
curl -fsS "http://127.0.0.1:${stale_port}/health/ready" >/dev/null \
  || { echo "FAIL: stale listener did not start" >&2; exit 1; }
kill -0 "$stale_pid" 2>/dev/null \
  || { echo "FAIL: stale listener process exited" >&2; exit 1; }
stale_owner=$(ss -ltnp "sport = :$stale_port" 2>/dev/null \
  | sed -n 's/.*pid=\([0-9][0-9]*\).*/\1/p' | head -1)
[[ "$stale_owner" == "$stale_pid" ]] \
  || { echo "FAIL: stale listener is not owned by the test process" >&2; exit 1; }

fake_runtime=$(mktemp /tmp/p83i-fake-runtime.XXXXXX)
printf '%s\n' '#!/bin/sh' 'exec sleep 30' >"$fake_runtime"
chmod +x "$fake_runtime"

set +e
CROSS_SERVICE_RUNTIME_MODE=process \
CROSS_SERVICE_FIXED_PORT="$stale_port" \
PYTHON_BIN="$fake_runtime" \
EVIDENCE_DIR="$evidence_dir/failed-runtime-owned-port" \
  "$script_root/scripts/ci/cross-service-integration.sh" "$go_source" "$python_source" \
  >"$evidence_dir/regression.log" 2>&1
status=$?
set -e

if [[ $status -eq 0 ]]; then
  echo "FAIL: stale listener satisfied a non-owning runtime" >&2
  cat "$evidence_dir/regression.log" >&2
  exit 1
fi
if ! grep -Fq "expected child pid" "$evidence_dir/regression.log"; then
  echo "FAIL: runtime failed for an unexpected reason" >&2
  cat "$evidence_dir/regression.log" >&2
  exit 1
fi

echo "PASS: stale listener was rejected by runtime PID ownership validation"
