#!/usr/bin/env bash
set -euo pipefail

repository_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
web_root="$repository_root/apps/web"
api_root="$repository_root/services/api"
evidence_dir="${B0_EVIDENCE_DIR:-$repository_root/artifacts/p84-b0}"
run_key="$$-${RANDOM}"
container="p84b0-postgres-${run_key}"
fixture_root="$(mktemp -d /tmp/alulum-p84b0-fixture.XXXXXX)"
fixture_path="$fixture_root/auth-jwt-fixture.json"
postgres_image="${B0_POSTGRES_IMAGE:-pgvector/pgvector:pg16}"

umask 077
mkdir -p "$evidence_dir"

cleanup() {
  status=$?
  docker rm -f "$container" >/dev/null 2>&1 || true
  if [[ "$fixture_root" == /tmp/alulum-p84b0-fixture.* ]]; then
    rm -rf "$fixture_root"
  fi
  return "$status"
}
trap cleanup EXIT INT TERM

command -v docker >/dev/null || { echo "docker is required" >&2; exit 1; }
command -v node >/dev/null || { echo "node is required" >&2; exit 1; }
command -v go >/dev/null || { echo "go is required" >&2; exit 1; }
command -v python3 >/dev/null || { echo "python3 is required" >&2; exit 1; }
test -d "$web_root/node_modules" || { echo "run npm ci in apps/web first" >&2; exit 1; }

postgres_port="$(python3 - <<'PY'
import socket

with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
    listener.bind(("127.0.0.1", 0))
    print(listener.getsockname()[1])
PY
)"

docker run -d \
  --name "$container" \
  --publish "127.0.0.1:${postgres_port}:5432" \
  --env POSTGRES_USER=alulum_b0 \
  --env POSTGRES_PASSWORD=local-b0-postgres \
  --env POSTGRES_DB=alulum_b0 \
  "$postgres_image" >"$evidence_dir/postgres-container-id.txt"

database_ready=false
for _ in $(seq 1 60); do
  if docker exec "$container" pg_isready -U alulum_b0 -d alulum_b0 >/dev/null 2>&1; then
    database_ready=true
    break
  fi
  sleep 0.5
done
if [[ "$database_ready" != true ]]; then
  docker logs "$container" >"$evidence_dir/postgres.log" 2>&1 || true
  echo "isolated PostgreSQL did not become ready" >&2
  exit 1
fi

database_url="postgresql://alulum_b0:local-b0-postgres@127.0.0.1:${postgres_port}/alulum_b0?sslmode=disable"
auth_secret="$(node -e 'process.stdout.write(require("node:crypto").randomBytes(48).toString("base64url"))')"

(
  cd "$web_root"
  B0_DATABASE_URL="$database_url" \
  B0_AUTH_SECRET="$auth_secret" \
  B0_FIXTURE_PATH="$fixture_path" \
  B0_EVIDENCE_DIR="$evidence_dir" \
    npm run b0:foundation 2>&1 | tee "$evidence_dir/better-auth-tests.log"
)

(
  cd "$api_root"
  B0_AUTH_FIXTURE="$fixture_path" \
    go test -tags b0proof -race ./internal/auth -run '^TestB0' -count=1 -v 2>&1 \
    | tee "$evidence_dir/go-jwt-tests.log"
)

grep -q 'P8.4-B0 Better Auth foundation proof' "$evidence_dir/better-auth-tests.log"
grep -q 'fail 0' "$evidence_dir/better-auth-tests.log"
grep -q 'skipped 0' "$evidence_dir/better-auth-tests.log"
grep -q -- '--- PASS: TestB0BetterAuthJWTAgainstJWKS' "$evidence_dir/go-jwt-tests.log"
grep -q -- '--- PASS: TestB0RejectsInvalidJWTs' "$evidence_dir/go-jwt-tests.log"

cat >"$evidence_dir/summary.json" <<EOF
{
  "verdict": "PASS",
  "betterAuthVersion": "1.7.29",
  "database": "isolated PostgreSQL container with random host port",
  "betterAuthIntegration": "passed",
  "goJWKSIntegration": "passed",
  "requiredSkips": 0
}
EOF

echo "P8.4-B0 foundation proof passed"
