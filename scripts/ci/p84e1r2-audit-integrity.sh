#!/usr/bin/env bash
set -euo pipefail

repository_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
web_root="$repository_root/apps/web"
api_root="$repository_root/services/api"
evidence_dir="${E2E_EVIDENCE_DIR:-$repository_root/artifacts/p84-e1r2}"
run_key="$$-${RANDOM}"
postgres_container="p84e1r2-postgres-$run_key"
postgres_image="${P84E1R2_POSTGRES_IMAGE:-pgvector/pgvector:pg16}"
umask 077
mkdir -p "$evidence_dir"

cleanup() {
	status=$?
	if [[ "${P84E1R2_KEEP_DB:-}" != "1" ]]; then
		docker rm -f "$postgres_container" >/dev/null 2>&1 || true
	fi
	return "$status"
}
trap cleanup EXIT INT TERM

postgres_port="$(node - <<'NODE'
const net = require("node:net");
const server = net.createServer();
server.listen(0, "127.0.0.1", () => {
  const { port } = server.address();
  server.close(() => process.stdout.write(String(port)));
});
NODE
)"

docker run -d \
	--name "$postgres_container" \
	--publish "127.0.0.1:$postgres_port:5432" \
	--env POSTGRES_USER=alulum \
	--env POSTGRES_PASSWORD=alulum-local-e2e \
	--env POSTGRES_DB=alulum \
	"$postgres_image" >"$evidence_dir/postgres-container-id.txt"

ready=0
for _ in $(seq 1 120); do
	if docker exec "$postgres_container" pg_isready -U alulum -d alulum >/dev/null 2>&1; then
		sleep 0.5
		if docker exec "$postgres_container" pg_isready -U alulum -d alulum >/dev/null 2>&1; then
			ready=1
			break
		fi
	fi
	sleep 0.5
done
[[ "$ready" == 1 ]]

database_url="postgresql://alulum:alulum-local-e2e@127.0.0.1:$postgres_port/alulum?sslmode=disable"
export AUTH_DATABASE_URL="$database_url"
export BETTER_AUTH_URL=http://localhost:3000
export BETTER_AUTH_SECRET=p84e1r2-local-auth-secret-0123456789
export AUTH_JWT_ISSUER=http://localhost:3000
export AUTH_JWT_AUDIENCE=alulum-go-api
export NODE_ENV=test
export AUTH_E2E_TEST_MODE=true
export AUTH_EMAIL_TEST_CAPTURE_PATH="$evidence_dir/email-capture.ndjson"

(
	cd "$api_root"
	DATABASE_URL="$database_url" go run ./cmd/migrate -direction up
)
(
	cd "$web_root"
	npm run auth:migrate
)
DATABASE_URL="$database_url" \
	AUTH_EMAIL_TEST_CAPTURE_PATH="$evidence_dir/email-capture.ndjson" \
	node "$repository_root/scripts/ci/p84e1r2-audit-integrity-test.mjs"

DATABASE_URL="$database_url" \
	node "$repository_root/scripts/ci/p84e1-audit-reconcile-test.mjs"
