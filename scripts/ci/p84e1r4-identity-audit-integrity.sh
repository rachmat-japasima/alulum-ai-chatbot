#!/usr/bin/env bash
set -euo pipefail

repository_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
web_root="$repository_root/apps/web"
api_root="$repository_root/services/api"
evidence_dir="${E2E_EVIDENCE_DIR:-$repository_root/artifacts/p84-e1r4}"
run_key="$$-${RANDOM}"
postgres_container="p84e1r4-postgres-$run_key"
postgres_image="${P84E1R4_POSTGRES_IMAGE:-pgvector/pgvector:pg16}"
started_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
candidate_commit="$(git -C "$repository_root" rev-parse HEAD)"
candidate_worktree_dirty=false
if [[ -n "$(git -C "$repository_root" status --porcelain --untracked-files=all)" ]]; then
	candidate_worktree_dirty=true
fi
umask 077
mkdir -p "$evidence_dir"
exec > >(tee "$evidence_dir/gate.log") 2>&1

cleanup() {
	status=$?
	finished_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
	gate_status=failed
	if [[ "$status" == 0 ]]; then gate_status=passed; fi
	node - "$evidence_dir/summary.json" "$candidate_commit" "$started_at" \
		"$finished_at" "$status" "$gate_status" "$evidence_dir/gate.log" \
		"$candidate_worktree_dirty" <<'NODE'
const fs = require("node:fs");
const [path, commit, startedAt, finishedAt, exitCode, status, logPath, dirty] =
  process.argv.slice(2);
const log = fs.readFileSync(logPath, "utf8");
const scenarioLine = log
  .trim()
  .split("\n")
  .findLast((line) => line.includes('"scenarios"'));
let scenarioCount = 0;
if (scenarioLine) {
  try {
    scenarioCount = JSON.parse(scenarioLine).scenarios ?? 0;
  } catch {}
}
fs.writeFileSync(
  path,
  `${JSON.stringify({
    candidate_commit: commit,
    candidate_worktree_dirty: dirty === "true",
    command: "scripts/ci/p84e1r4-identity-audit-integrity.sh",
    started_at: startedAt,
    finished_at: finishedAt,
    environment: {
      node: process.version,
      postgres_image: process.env.POSTGRES_IMAGE,
    },
    exit_code: Number(exitCode),
    status,
    test_count: scenarioCount + 1,
    skip_count: 0,
    failure_count: Number(exitCode) === 0 ? 0 : 1,
  })}\n`,
  { mode: 0o600 },
);
NODE
	if [[ "${P84E1R4_KEEP_DB:-}" != "1" ]]; then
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
export BETTER_AUTH_SECRET=p84e1r4-local-auth-secret-0123456789
export AUTH_JWT_ISSUER=http://localhost:3000
export AUTH_JWT_AUDIENCE=alulum-go-api
export NODE_ENV=test
export AUTH_E2E_TEST_MODE=true
export AUTH_EMAIL_TEST_CAPTURE_PATH="$evidence_dir/email-capture.ndjson"
export POSTGRES_IMAGE="$postgres_image"

(
	cd "$api_root"
	DATABASE_URL="$database_url" go run ./cmd/migrate -direction up
)
(
	cd "$web_root"
	npm run auth:migrate
)
DATABASE_URL="$database_url" \
	node "$repository_root/scripts/ci/p84e1r4-identity-audit-test.mjs"
DATABASE_URL="$database_url" \
	node "$repository_root/scripts/ci/p84e1-audit-reconcile-test.mjs"
