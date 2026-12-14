#!/usr/bin/env bash
set -euo pipefail

repository_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
web_root="$repository_root/apps/web"
api_root="$repository_root/services/api"
runtime_root="$repository_root/services/agent-runtime"
evidence_dir="${E2E_EVIDENCE_DIR:-$repository_root/artifacts/p84-b1}"
export AUTH_E2E_TEST_MODE=true
export AUTH_EMAIL_TEST_CAPTURE_PATH="$evidence_dir/email-capture.ndjson"
run_key="$$-${RANDOM}"
postgres_container="p84b1-postgres-$run_key"
redis_container="p84b1-redis-$run_key"
caddy_container="p84b1-caddy-$run_key"
test_root="$(mktemp -d /tmp/alulum-p84b1-e2e.XXXXXX)"
knowledge_storage_root="$test_root/knowledge-storage"
storage_state="$test_root/authenticated-state.json"
python_bin="${E2E_PYTHON_BIN:-python3}"
postgres_image="${P84B1_POSTGRES_IMAGE:-pgvector/pgvector:pg16}"
redis_image="${P84B1_REDIS_IMAGE:-redis:7-alpine}"
web_pid=""
go_pid=""
runtime_pid=""
playwright_image="${E2E_PLAYWRIGHT_IMAGE:-}"

umask 077
mkdir -p "$evidence_dir"

cleanup() {
	status=$?
	for pid in "$web_pid" "$go_pid" "$runtime_pid"; do
		if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
			kill "$pid" 2>/dev/null || true
			wait "$pid" 2>/dev/null || true
		fi
	done
	docker rm -f "$postgres_container" "$redis_container" "$caddy_container" >/dev/null 2>&1 || true
	if [[ "$test_root" == /tmp/alulum-p84b1-e2e.* ]]; then
		rm -rf "$test_root"
	fi
	return "$status"
}
trap cleanup EXIT INT TERM

require_command() {
	command -v "$1" >/dev/null || {
		echo "$1 is required" >&2
		exit 1
	}
}

choose_port() {
	python3 - <<'PY'
import socket

with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
    listener.bind(("127.0.0.1", 0))
    print(listener.getsockname()[1])
PY
}

choose_unique_port() {
	local candidate
	while true; do
		candidate="$(choose_port)"
		case " $* " in
		*" $candidate "*) ;;
		*)
			printf '%s\n' "$candidate"
			return 0
			;;
		esac
	done
}

wait_for_url() {
	local url="$1"
	local label="$2"
	for _ in $(seq 1 120); do
		if curl --connect-timeout 2 --max-time 5 -fsS "$url" >/dev/null 2>&1; then
			return 0
		fi
		sleep 0.5
	done
	echo "$label did not become ready" >&2
	return 1
}

for command in docker curl go npm node python3 ss timeout; do
	require_command "$command"
done
require_command "$python_bin"
test -d "$web_root/node_modules" || {
	echo "run npm ci in apps/web before the B1 E2E gate" >&2
	exit 1
}

postgres_port="$(choose_port)"
redis_port="$(choose_unique_port "$postgres_port")"
go_port="$(choose_unique_port "$postgres_port" "$redis_port")"
runtime_port="$(choose_unique_port "$postgres_port" "$redis_port" "$go_port")"
web_port="$(choose_unique_port "$postgres_port" "$redis_port" "$go_port" "$runtime_port")"
https_port="$(choose_unique_port "$postgres_port" "$redis_port" "$go_port" "$runtime_port" "$web_port")"

postgres_publish_address=127.0.0.1
runtime_bind_address=127.0.0.1
if [[ -n "$playwright_image" ]]; then
	docker_bridge_gateway="$(
		docker network inspect bridge \
			--format '{{(index .IPAM.Config 0).Gateway}}'
	)"
	playwright_host_gateway="$(
		docker run --rm \
			--add-host "host.docker.internal:host-gateway" \
			--entrypoint getent \
			"$playwright_image" ahostsv4 host.docker.internal |
			awk 'NR == 1 { print $1 }'
	)"
	printf '%s\n' "$docker_bridge_gateway" >"$evidence_dir/docker-bridge-gateway.txt"
	printf '%s\n' "$playwright_host_gateway" >"$evidence_dir/playwright-host-gateway.txt"
	if [[ -z "$docker_bridge_gateway" ||
		"$docker_bridge_gateway" == 0.0.0.0 ||
		"$docker_bridge_gateway" == 127.0.0.1 ||
		"$docker_bridge_gateway" != "$playwright_host_gateway" ]]; then
		echo "Playwright host.docker.internal ($playwright_host_gateway) does not match the Docker bridge gateway ($docker_bridge_gateway)" >&2
		exit 1
	fi
	postgres_publish_address="$docker_bridge_gateway"
	runtime_bind_address="$docker_bridge_gateway"
fi

docker run -d \
	--name "$postgres_container" \
	--publish "$postgres_publish_address:$postgres_port:5432" \
	--env POSTGRES_USER=alulum \
	--env POSTGRES_PASSWORD=alulum-local-e2e \
	--env POSTGRES_DB=alulum \
	"$postgres_image" >"$evidence_dir/postgres-container-id.txt"
postgres_published_endpoint="$(docker port "$postgres_container" 5432/tcp)"
expected_postgres_endpoint="$postgres_publish_address:$postgres_port"
printf '%s\n' "$postgres_published_endpoint" >"$evidence_dir/postgres-published-endpoint.txt"
[[ "$postgres_published_endpoint" == "$expected_postgres_endpoint" ]] || {
	echo "PostgreSQL published $postgres_published_endpoint instead of $expected_postgres_endpoint" >&2
	exit 1
}
docker run -d \
	--name "$redis_container" \
	--publish "127.0.0.1:$redis_port:6379" \
	"$redis_image" >"$evidence_dir/redis-container-id.txt"

for _ in $(seq 1 120); do
	if docker exec "$postgres_container" pg_isready -U alulum -d alulum >/dev/null 2>&1 &&
		docker exec "$redis_container" redis-cli ping 2>/dev/null | grep -qx PONG; then
		break
	fi
	sleep 0.5
done
docker exec "$postgres_container" pg_isready -U alulum -d alulum >/dev/null
docker exec "$redis_container" redis-cli ping | grep -qx PONG

database_url="postgresql://alulum:alulum-local-e2e@$postgres_publish_address:$postgres_port/alulum?sslmode=disable"
playwright_database_url="postgresql://alulum:alulum-local-e2e@host.docker.internal:$postgres_port/alulum?sslmode=disable"
redis_url="redis://127.0.0.1:$redis_port/0"
web_server_url="http://localhost:$web_port"
web_url="$web_server_url"
if [[ -n "$playwright_image" ]]; then
	web_url="https://host.docker.internal:$https_port"
fi
internal_url="http://127.0.0.1:$web_port"
go_url="http://127.0.0.1:$go_port"
runtime_url="http://$runtime_bind_address:$runtime_port"
playwright_runtime_url="http://host.docker.internal:$runtime_port"
auth_secret="$(node -e 'process.stdout.write(require("node:crypto").randomBytes(48).toString("base64url"))')"
ingress_secret="$(node -e 'process.stdout.write(require("node:crypto").randomBytes(32).toString("base64url"))')"
bootstrap_token="$(node -e 'process.stdout.write(require("node:crypto").randomBytes(32).toString("base64url"))')"
bootstrap_operation_id="$(node -e 'process.stdout.write(require("node:crypto").randomUUID())')"
bootstrap_password="$(node -e 'process.stdout.write(require("node:crypto").randomBytes(24).toString("base64url"))')"
staff_password="$(node -e 'process.stdout.write(require("node:crypto").randomBytes(24).toString("base64url"))')"
service_token="$(node -e 'process.stdout.write(require("node:crypto").randomBytes(32).toString("base64url"))')"
recovery_token="$(node -e 'process.stdout.write(require("node:crypto").randomBytes(32).toString("base64url"))')"
recovery_operation_id="$(node -e 'process.stdout.write(require("node:crypto").randomUUID())')"

(
	cd "$api_root"
	DATABASE_URL="$database_url" go run ./cmd/migrate -direction up
) 2>&1 | tee "$evidence_dir/go-migrate-up.log"

(
	cd "$web_root"
	DATABASE_URL="$database_url" \
		AUTH_DATABASE_URL="$database_url" \
		BETTER_AUTH_URL="$web_url" \
		BETTER_AUTH_SECRET="$auth_secret" \
		AUTH_JWT_ISSUER="$web_url" \
		AUTH_JWT_AUDIENCE="alulum-go-api" \
		npm run auth:migrate
) 2>&1 | tee "$evidence_dir/auth-migrate.log"

DATABASE_URL="$database_url" \
	node "$repository_root/scripts/ci/p84e1-audit-reconcile-test.mjs" \
	2>&1 | tee "$evidence_dir/audit-reconcile-concurrency.log"
remaining_trusted_fixtures="$(
	docker exec "$postgres_container" psql -U alulum -d alulum -qAtX -c \
		"SELECT count(*) FROM security_audit_operations WHERE event_type = 'test.trusted_script_pending'"
)"
[[ "$remaining_trusted_fixtures" == 0 ]] || {
	echo "audit reconciliation test leaked $remaining_trusted_fixtures trusted-script fixture(s)" >&2
	exit 1
}

set +e
(
	cd "$web_root"
	AUTH_DATABASE_URL="$database_url" \
		BETTER_AUTH_URL="$web_url" \
		BETTER_AUTH_SECRET="$auth_secret" \
		AUTH_JWT_ISSUER="$web_url" \
		AUTH_JWT_AUDIENCE="alulum-go-api" \
		AUTH_BOOTSTRAP_EMAIL="admin@alulum.test" \
		AUTH_BOOTSTRAP_PASSWORD="$bootstrap_password" \
		AUTH_BOOTSTRAP_NAME="Super Admin" \
		AUTH_BOOTSTRAP_OPERATION_ID="$bootstrap_operation_id" \
		AUTH_BOOTSTRAP_TOKEN_SUPPLIED="wrong-bootstrap-token" \
		AUTH_BOOTSTRAP_TOKEN_EXPECTED="$bootstrap_token" \
		npm run auth:bootstrap
) >"$evidence_dir/bootstrap-wrong-token.log" 2>&1
wrong_token_status=$?
set -e
[[ $wrong_token_status -ne 0 ]] || {
	echo "wrong bootstrap token was accepted" >&2
	exit 1
}
grep -q 'BOOTSTRAP_FORBIDDEN' "$evidence_dir/bootstrap-wrong-token.log"

(
	cd "$web_root"
	AUTH_DATABASE_URL="$database_url" \
		BETTER_AUTH_URL="$web_url" \
		BETTER_AUTH_SECRET="$auth_secret" \
		AUTH_JWT_ISSUER="$web_url" \
		AUTH_JWT_AUDIENCE="alulum-go-api" \
		AUTH_BOOTSTRAP_EMAIL="admin@alulum.test" \
		AUTH_BOOTSTRAP_PASSWORD="$bootstrap_password" \
		AUTH_BOOTSTRAP_NAME="Super Admin" \
		AUTH_BOOTSTRAP_OPERATION_ID="$bootstrap_operation_id" \
		AUTH_BOOTSTRAP_TOKEN_SUPPLIED="$bootstrap_token" \
		AUTH_BOOTSTRAP_TOKEN_EXPECTED="$bootstrap_token" \
		npm run auth:bootstrap
) 2>&1 | tee "$evidence_dir/bootstrap-success.log"

set +e
(
	cd "$web_root"
	AUTH_DATABASE_URL="$database_url" \
		BETTER_AUTH_URL="$web_url" \
		BETTER_AUTH_SECRET="$auth_secret" \
		AUTH_JWT_ISSUER="$web_url" \
		AUTH_JWT_AUDIENCE="alulum-go-api" \
		AUTH_BOOTSTRAP_EMAIL="second-admin@alulum.test" \
		AUTH_BOOTSTRAP_PASSWORD="$bootstrap_password" \
		AUTH_BOOTSTRAP_NAME="Second Admin" \
		AUTH_BOOTSTRAP_OPERATION_ID="$(node -e 'process.stdout.write(require("node:crypto").randomUUID())')" \
		AUTH_BOOTSTRAP_TOKEN_SUPPLIED="$bootstrap_token" \
		AUTH_BOOTSTRAP_TOKEN_EXPECTED="$bootstrap_token" \
		npm run auth:bootstrap
) >"$evidence_dir/bootstrap-repeat.log" 2>&1
repeat_status=$?
set -e
[[ $repeat_status -ne 0 ]] || {
	echo "repeated bootstrap was accepted" >&2
	exit 1
}
grep -q 'BOOTSTRAP_ALREADY_COMPLETED' "$evidence_dir/bootstrap-repeat.log"

(
	cd "$web_root"
	E2E_DATABASE_URL="$database_url" \
		E2E_STAFF_PASSWORD="$staff_password" \
		AUTH_DATABASE_URL="$database_url" \
		BETTER_AUTH_URL="$web_url" \
		BETTER_AUTH_SECRET="$auth_secret" \
		AUTH_JWT_ISSUER="$web_url" \
		AUTH_JWT_AUDIENCE="alulum-go-api" \
		npm run e2e:seed
) 2>&1 | tee "$evidence_dir/e2e-seed.log"

(
	cd "$api_root"
	go build -o "$test_root/go-api" ./cmd/api
)
mkdir -p "$knowledge_storage_root"
printf '%s\n' "$knowledge_storage_root" >"$evidence_dir/knowledge-storage-root.txt"

(
	cd "$runtime_root"
	exec env \
		AGENT_ENVIRONMENT=e2e \
		AGENT_INTERNAL_TOKEN="$service_token" \
		AGENT_GO_INTERNAL_TOKEN="$service_token" \
		AGENT_GO_API_BASE_URL="$go_url" \
		AGENT_SESSION_DB_URL=memory \
		AGENT_RUN_TIMEOUT_SECONDS=30 \
		E2E_ADK_HOST="$runtime_bind_address" \
		E2E_ADK_PORT="$runtime_port" \
		PYTHONPATH="$runtime_root" \
		"$python_bin" "$api_root/test/e2e/deterministic_adk.py"
) >"$evidence_dir/agent-runtime.log" 2>&1 &
runtime_pid=$!

(
	exec env \
		APP_ENV=test \
		HTTP_ADDR="127.0.0.1:$go_port" \
		DATABASE_URL="$database_url" \
		REDIS_URL="$redis_url" \
		LOG_LEVEL=info \
		CORS_ALLOWED_ORIGINS="$web_url" \
		AUTH_MODE=jwt \
		AUTH_JWT_ISSUER="$web_url" \
		AUTH_JWT_AUDIENCE=alulum-go-api \
		AUTH_JWT_ALGORITHM=EdDSA \
		AUTH_JWT_JWKS_URL="$internal_url/api/auth/jwks" \
		AUTH_JWT_MAX_TTL=60s \
		AUTH_JWT_CLOCK_SKEW=5s \
		AUTH_JWKS_HTTP_TIMEOUT=3s \
		AUTH_JWKS_CACHE_TTL=5m \
		AGENT_RUNTIME_URL="$runtime_url" \
		AGENT_RUNTIME_SERVICE_TOKEN="$service_token" \
		AGENT_GO_INTERNAL_TOKEN="$service_token" \
		AGENT_RUNTIME_TIMEOUT=60s \
		AGENT_HEARTBEAT_INTERVAL=1s \
		AGENT_LEASE_DURATION=5s \
		RECOVERY_INTERVAL=1s \
		RECOVERY_RUNTIME_GRACE=2s \
		SHUTDOWN_DRAIN=1s \
		SHUTDOWN_TIMEOUT=10s \
		KNOWLEDGE_STORAGE_DRIVER=fs \
		KNOWLEDGE_STORAGE_LOCAL_ROOT="$knowledge_storage_root" \
		"$test_root/go-api"
) >"$evidence_dir/go-api.log" 2>&1 &
go_pid=$!

wait_for_url "$runtime_url/health/live" "agent runtime liveness"
wait_for_url "$runtime_url/health/ready" "agent runtime readiness"
wait_for_url "$go_url/health/live" "Go API liveness"
wait_for_url "$go_url/health/ready" "Go API readiness"
curl --connect-timeout 2 --max-time 5 -fsS "$runtime_url/test/stats" \
	>"$evidence_dir/runtime-test-stats-host.json"
node -e 'const value = JSON.parse(require("node:fs").readFileSync(process.argv[1], "utf8")); if (!Array.isArray(value.runs)) process.exit(1)' \
	"$evidence_dir/runtime-test-stats-host.json"
ss -ltnp "sport = :$runtime_port" >"$evidence_dir/runtime-listener.txt"
grep -Fq "$runtime_bind_address:$runtime_port" "$evidence_dir/runtime-listener.txt"
! grep -Fq "0.0.0.0:$runtime_port" "$evidence_dir/runtime-listener.txt"
! grep -Fq "*:$runtime_port" "$evidence_dir/runtime-listener.txt"

curl -sS -o /dev/null -w '%{http_code}' "$runtime_url/internal/v1/runs/00000000-0000-0000-0000-000000000000" \
	>"$evidence_dir/runtime-unauthenticated-status.txt"
[[ "$(cat "$evidence_dir/runtime-unauthenticated-status.txt")" == 401 ]]
curl -sS -o /dev/null -w '%{http_code}' \
	-H "Authorization: Bearer $service_token" \
	"$runtime_url/internal/v1/runs/00000000-0000-0000-0000-000000000000" \
	>"$evidence_dir/runtime-service-auth-status.txt"
[[ "$(cat "$evidence_dir/runtime-service-auth-status.txt")" == 404 ]]

(
	cd "$web_root"
	exec env \
		NODE_ENV=production \
		BETTER_AUTH_URL="$web_url" \
		BETTER_AUTH_SECRET="$auth_secret" \
		AUTH_DATABASE_URL="$database_url" \
		AUTH_TRUSTED_ORIGINS="$web_url" \
		AUTH_TRUSTED_PROXIES="127.0.0.1,::1,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16" \
		AUTH_JWT_ISSUER="$web_url" \
		AUTH_JWT_AUDIENCE=alulum-go-api \
		AUTH_INGRESS_SECRET="$ingress_secret" \
		GO_API_INTERNAL_URL="$go_url" \
		npm run build
) 2>&1 | tee "$evidence_dir/web-build.log"

start_web() {
	(
		cd "$web_root"
		exec env \
			NODE_ENV=production \
			HOSTNAME=0.0.0.0 \
			PORT="$web_port" \
			BETTER_AUTH_URL="$web_url" \
			BETTER_AUTH_SECRET="$auth_secret" \
			AUTH_DATABASE_URL="$database_url" \
			AUTH_TRUSTED_ORIGINS="$web_url" \
			AUTH_TRUSTED_PROXIES="127.0.0.1,::1,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16" \
			AUTH_JWT_ISSUER="$web_url" \
			AUTH_JWT_AUDIENCE=alulum-go-api \
			AUTH_INGRESS_SECRET="$ingress_secret" \
			GO_API_INTERNAL_URL="$go_url" \
			npm run start -- --hostname 0.0.0.0 --port "$web_port"
	) >>"$evidence_dir/web-server.log" 2>&1 &
	web_pid=$!
	wait_for_url "$web_server_url/login" "Next.js application"
}

run_playwright() {
	local phase="$1"
	local junit_name="$2"
	if [[ -n "$playwright_image" ]]; then
		docker run --rm --ipc host \
			--add-host "host.docker.internal:host-gateway" \
			--mount "type=bind,source=$web_root,target=/work" \
			--mount "type=bind,source=$test_root,target=/state" \
			--mount "type=bind,source=$evidence_dir,target=/evidence" \
			--workdir /work \
			--env PLAYWRIGHT_BASE_URL="$web_url" \
			--env E2E_DATABASE_URL="$playwright_database_url" \
			--env E2E_SUPER_ADMIN_EMAIL="admin@alulum.test" \
			--env E2E_SUPER_ADMIN_PASSWORD="$bootstrap_password" \
			--env E2E_STAFF_PASSWORD="$staff_password" \
			--env E2E_AGENT_RUNTIME_URL="$playwright_runtime_url" \
			--env E2E_RESTART_STORAGE_STATE=/state/authenticated-state.json \
			--env E2E_USE_STORAGE_STATE="$([[ "$phase" == restart-phase-2 ]] && echo true || echo false)" \
			--env E2E_ARTIFACT_DIR=/evidence \
			--env E2E_EMAIL_CAPTURE_PATH=/evidence/email-capture.ndjson \
			--env E2E_PLAYWRIGHT_JUNIT="/evidence/$junit_name" \
			"$playwright_image" \
			npx playwright test --grep "@${phase}"
	else
		(
			cd "$web_root"
			PLAYWRIGHT_BASE_URL="$web_url" \
				E2E_DATABASE_URL="$database_url" \
				E2E_SUPER_ADMIN_EMAIL="admin@alulum.test" \
				E2E_SUPER_ADMIN_PASSWORD="$bootstrap_password" \
				E2E_STAFF_PASSWORD="$staff_password" \
				E2E_AGENT_RUNTIME_URL="$runtime_url" \
				E2E_RESTART_STORAGE_STATE="$storage_state" \
				E2E_USE_STORAGE_STATE="$([[ "$phase" == restart-phase-2 ]] && echo true || echo false)" \
				E2E_ARTIFACT_DIR="$evidence_dir" \
				E2E_EMAIL_CAPTURE_PATH="$evidence_dir/email-capture.ndjson" \
				E2E_PLAYWRIGHT_JUNIT="$evidence_dir/$junit_name" \
				npx playwright test --grep "@${phase}"
		)
	fi
}

start_web

if [[ -n "$playwright_image" ]]; then
	openssl req -x509 -nodes -newkey rsa:2048 \
		-keyout "$test_root/caddy-key.pem" \
		-out "$test_root/caddy-cert.pem" \
		-days 1 \
		-subj "/CN=host.docker.internal" \
		-addext "subjectAltName=DNS:host.docker.internal,IP:127.0.0.1" \
		>/dev/null 2>&1
	printf '%s\n' \
		'https://:8443 {' \
		'  tls /certs/caddy-cert.pem /certs/caddy-key.pem' \
		"  reverse_proxy host.docker.internal:$web_port {" \
		"    header_up X-Alulum-Ingress-Secret $ingress_secret" \
		'    header_up X-Alulum-Client-IP {client_ip}' \
		'  }' \
		'}' >"$test_root/Caddyfile"
	docker run -d \
		--name "$caddy_container" \
		--add-host "host.docker.internal:host-gateway" \
		--publish "$docker_bridge_gateway:$https_port:8443" \
		--mount "type=bind,source=$test_root/Caddyfile,target=/etc/caddy/Caddyfile,readonly" \
		--mount "type=bind,source=$test_root,target=/certs,readonly" \
		caddy:2-alpine >"$evidence_dir/caddy-container-id.txt"
	published_endpoint="$(docker port "$caddy_container" 8443/tcp)"
	expected_endpoint="$docker_bridge_gateway:$https_port"
	printf '%s\n' "$published_endpoint" >"$evidence_dir/caddy-published-endpoint.txt"
	[[ "$published_endpoint" == "$expected_endpoint" ]] || {
		echo "Caddy published $published_endpoint instead of $expected_endpoint" >&2
		exit 1
	}
	for _ in $(seq 1 60); do
		if curl --connect-timeout 2 --max-time 5 -kfsS "https://$docker_bridge_gateway:$https_port/login" >/dev/null 2>&1; then
			break
		fi
		sleep 0.5
	done
	curl --connect-timeout 2 --max-time 5 -kfsS "https://$docker_bridge_gateway:$https_port/login" >/dev/null
	timeout 15s docker run --rm \
		--add-host "host.docker.internal:host-gateway" \
		--entrypoint curl \
		"$playwright_image" --connect-timeout 2 --max-time 5 -kfsS "$web_url/login" \
		>"$evidence_dir/playwright-host-gateway-readiness.html"
	timeout 15s docker run --rm \
		--add-host "host.docker.internal:host-gateway" \
		--entrypoint curl \
		"$playwright_image" --connect-timeout 2 --max-time 5 -fsS "$playwright_runtime_url/test/stats" \
		>"$evidence_dir/playwright-runtime-test-stats.json"
	node -e 'const value = JSON.parse(require("node:fs").readFileSync(process.argv[1], "utf8")); if (!Array.isArray(value.runs)) process.exit(1)' \
		"$evidence_dir/playwright-runtime-test-stats.json"
	timeout 15s docker run --rm \
		--add-host "host.docker.internal:host-gateway" \
		--mount "type=bind,source=$web_root,target=/work,readonly" \
		--workdir /work \
		--env E2E_DATABASE_URL="$playwright_database_url" \
		"$playwright_image" \
		node --input-type=commonjs -e '
const { Client } = require("pg");
(async () => {
  const client = new Client({
    connectionString: process.env.E2E_DATABASE_URL,
    connectionTimeoutMillis: 5000,
    query_timeout: 5000,
    statement_timeout: 5000,
  });
  try {
    await client.connect();
    const result = await client.query("SELECT 1 AS ok");
    if (result.rows[0]?.ok !== 1) throw new Error("PostgreSQL SELECT 1 returned an unexpected value");
    console.log("postgres_host_gateway=ready");
  } finally {
    await client.end();
  }
})().catch((error) => {
  console.error(`PostgreSQL host-gateway preflight failed: ${error.message}`);
  process.exitCode = 1;
});
' >"$evidence_dir/postgres-host-gateway-readiness.log"
fi

run_playwright restart-phase-1 playwright-junit.xml \
	2>&1 | tee "$evidence_dir/playwright-phase1.log"

kill "$web_pid"
wait "$web_pid" 2>/dev/null || true
web_pid=""
start_web

run_playwright restart-phase-2 playwright-restart-junit.xml \
	2>&1 | tee "$evidence_dir/playwright-phase2.log"

(
	cd "$web_root"
	AUTH_DATABASE_URL="$database_url" \
		BETTER_AUTH_URL="$web_url" \
		BETTER_AUTH_SECRET="$auth_secret" \
		AUTH_JWT_ISSUER="$web_url" \
		AUTH_JWT_AUDIENCE=alulum-go-api \
		npm run auth:reconcile
) 2>&1 | tee "$evidence_dir/auth-reconcile-clean.log"

(
	cd "$web_root"
	interrupted_invitation_id="$(node -p "require('node:crypto').randomUUID()")"
	AUTH_DATABASE_URL="$database_url" \
		BETTER_AUTH_URL="$web_url" \
		BETTER_AUTH_SECRET="$auth_secret" \
		AUTH_JWT_ISSUER="$web_url" \
		AUTH_JWT_AUDIENCE=alulum-go-api \
		node --experimental-strip-types --input-type=module - \
		"$evidence_dir/auth-reconcile-orphan.json" "$interrupted_invitation_id" <<'NODE'
import { randomUUID } from "node:crypto";
import { writeFile } from "node:fs/promises";
import { createAppAuth, readAppAuthConfig } from "./lib/auth/better-auth.ts";

const output = process.argv[2];
const invitationID = process.argv[3];
const email = `reconcile-${randomUUID()}@alulum.test`;
const { auth, pool } = createAppAuth(readAppAuthConfig());
try {
  const created = await auth.api.createUser({
    body: {
      email,
      name: "Interrupted Provisioning Staff",
      role: "user",
      data: {
        emailVerified: true,
        trustedProvisioningOwner: `staff_invitation:${invitationID}`,
      },
    },
  });
  await writeFile(
    output,
    `${JSON.stringify({
      auth_user_id: created.user.id,
      email,
      invitation_id: invitationID,
    })}\n`,
    { mode: 0o600 },
  );
} finally {
  await pool.end();
}
NODE
)
orphan_auth_user_id="$(node -p "require('$evidence_dir/auth-reconcile-orphan.json').auth_user_id")"
orphan_email="$(node -p "require('$evidence_dir/auth-reconcile-orphan.json').email")"
interrupted_invitation_id="$(node -p "require('$evidence_dir/auth-reconcile-orphan.json').invitation_id")"
docker exec "$postgres_container" psql -U alulum -d alulum -v ON_ERROR_STOP=1 -qAtX -c "
  INSERT INTO staff_invitations (
    id, email, email_normalized, display_name, organization_id, role_id,
    scope_type, created_by, state, auth_user_id, failure_code, expires_at
  )
  SELECT '$interrupted_invitation_id', '$orphan_email', lower('$orphan_email'),
         'Interrupted Provisioning Staff',
         organizations.id, roles.id, 'all_units', creators.id,
         'failed', '$orphan_auth_user_id', 'PROVISIONING_INTERRUPTED', now() + interval '1 hour'
  FROM organizations
  JOIN roles ON roles.key = 'administrator'
  JOIN users creators ON lower(creators.email) = 'admin@alulum.test'
  WHERE organizations.key = 'yayasan-al-ulum'
  RETURNING id
" >"$evidence_dir/auth-reconcile-interrupted-invitation-id.txt"
[[ "$(tr -d '[:space:]' <"$evidence_dir/auth-reconcile-interrupted-invitation-id.txt")" == "$interrupted_invitation_id" ]]

set +e
(
	cd "$web_root"
	AUTH_DATABASE_URL="$database_url" \
		BETTER_AUTH_URL="$web_url" \
		BETTER_AUTH_SECRET="$auth_secret" \
		AUTH_JWT_ISSUER="$web_url" \
		AUTH_JWT_AUDIENCE=alulum-go-api \
		npm run auth:reconcile
) >"$evidence_dir/auth-reconcile-before-repair.log" 2>&1
before_repair_status=$?
set -e
[[ $before_repair_status -ne 0 ]]
grep -q '"resumable":\[' "$evidence_dir/auth-reconcile-before-repair.log"

(
	cd "$web_root"
	AUTH_DATABASE_URL="$database_url" \
		BETTER_AUTH_URL="$web_url" \
		BETTER_AUTH_SECRET="$auth_secret" \
		AUTH_JWT_ISSUER="$web_url" \
		AUTH_JWT_AUDIENCE=alulum-go-api \
		npm run auth:reconcile -- --repair
) 2>&1 | tee "$evidence_dir/auth-reconcile-repair.log"

docker exec "$postgres_container" psql -U alulum -d alulum -Atc "
  SELECT state, application_user_id IS NOT NULL,
         EXISTS (SELECT 1 FROM user_role_assignments WHERE user_id = staff_invitations.application_user_id AND status = 'active')
  FROM staff_invitations WHERE id = '$interrupted_invitation_id'
" >"$evidence_dir/auth-reconcile-repaired-state.txt"
[[ "$(tr -d '[:space:]' <"$evidence_dir/auth-reconcile-repaired-state.txt")" == "ready|t|t" ]]

set +e
(
	cd "$web_root"
	AUTH_DATABASE_URL="$database_url" \
		BETTER_AUTH_URL="$web_url" \
		BETTER_AUTH_SECRET="$auth_secret" \
		AUTH_JWT_ISSUER="$web_url" \
		AUTH_JWT_AUDIENCE=alulum-go-api \
		AUTH_RECOVERY_TOKEN_SUPPLIED=wrong-recovery-token \
		AUTH_RECOVERY_TOKEN_EXPECTED="$recovery_token" \
		AUTH_RECOVERY_CONFIRM=RESET_SUPER_ADMIN_MFA \
		AUTH_RECOVERY_OPERATION_ID="$recovery_operation_id" \
		AUTH_RECOVERY_EMAIL=admin@alulum.test \
		AUTH_RECOVERY_REASON="Owner-approved offline break-glass verification" \
		npm run auth:recover-super-admin
) >"$evidence_dir/super-admin-recovery-wrong-token.log" 2>&1
wrong_recovery_status=$?
set -e
[[ $wrong_recovery_status -ne 0 ]]
grep -q 'RECOVERY_FORBIDDEN' "$evidence_dir/super-admin-recovery-wrong-token.log"

(
	cd "$web_root"
	AUTH_DATABASE_URL="$database_url" \
		BETTER_AUTH_URL="$web_url" \
		BETTER_AUTH_SECRET="$auth_secret" \
		AUTH_JWT_ISSUER="$web_url" \
		AUTH_JWT_AUDIENCE=alulum-go-api \
		AUTH_RECOVERY_TOKEN_SUPPLIED="$recovery_token" \
		AUTH_RECOVERY_TOKEN_EXPECTED="$recovery_token" \
		AUTH_RECOVERY_CONFIRM=RESET_SUPER_ADMIN_MFA \
		AUTH_RECOVERY_OPERATION_ID="$recovery_operation_id" \
		AUTH_RECOVERY_EMAIL=admin@alulum.test \
		AUTH_RECOVERY_REASON="Owner-approved offline break-glass verification" \
		npm run auth:recover-super-admin
) 2>&1 | tee "$evidence_dir/super-admin-recovery.log"

docker exec "$postgres_container" psql -U alulum -d alulum -Atc "
  SELECT recovery_count, session_count, two_factor_enabled
  FROM (
    SELECT
      (SELECT count(*) FROM auth_recovery_actions WHERE action = 'break_glass_mfa_reset' AND state = 'completed') AS recovery_count,
      (SELECT count(*) FROM auth.session s JOIN users u ON u.auth_user_id = s.\"userId\" WHERE u.email = 'admin@alulum.test') AS session_count,
      (SELECT count(*) FROM auth.\"user\" au JOIN users u ON u.auth_user_id = au.id WHERE u.email = 'admin@alulum.test' AND au.\"twoFactorEnabled\" = true) AS two_factor_enabled
  ) checks
" >"$evidence_dir/super-admin-recovery-state.txt"
[[ "$(cat "$evidence_dir/super-admin-recovery-state.txt")" == "1|0|0" ]]

docker exec "$postgres_container" psql -U alulum -d alulum -Atc "
  SELECT count(*) FROM security_audit_events
  WHERE event_type = 'system.break_glass_mfa_reset' AND outcome = 'success'
" >"$evidence_dir/super-admin-recovery-audit-count.txt"
[[ "$(cat "$evidence_dir/super-admin-recovery-audit-count.txt")" == "1" ]]

node - "$evidence_dir/email-capture.ndjson" <<'NODE'
const fs = require("node:fs");
const messages = fs.readFileSync(process.argv[2], "utf8").trim().split("\n").map(JSON.parse);
const reset = messages.findLast((message) => message.to === "admin@alulum.test" && message.category === "password_reset");
if (!reset || !/\/reset-password\?token=/.test(reset.text)) {
  throw new Error("break-glass password reset email was not captured");
}
NODE

grep -q '"security_event":"identity_verified"' "$evidence_dir/go-api.log"
grep -q '"event":"authentication_request"' "$evidence_dir/web-server.log"
grep -q '"event":"bff_request_forwarded"' "$evidence_dir/web-server.log"

if grep -Fq -- "$bootstrap_token" "$evidence_dir"/*.log; then
	echo "bootstrap token leaked into a log" >&2
	exit 1
fi
if grep -Fq -- "$bootstrap_password" "$evidence_dir"/*.log; then
	echo "bootstrap password leaked into a log" >&2
	exit 1
fi
if grep -Fq -- "$recovery_token" "$evidence_dir"/*.log; then
	echo "Super Admin recovery token leaked into a log" >&2
	exit 1
fi
if grep -Fq -- "$staff_password" "$evidence_dir"/*.log; then
	echo "staff password leaked into a log" >&2
	exit 1
fi

cat >"$evidence_dir/summary.json" <<EOF
{
  "verdict": "PASS",
  "better_auth_version": "1.7.29",
  "go_commit": "$(git -C "$repository_root" rev-parse HEAD)",
  "python_revision": "$(git -C "$repository_root" rev-parse HEAD)",
  "web_commit": "$(git -C "$repository_root" rev-parse HEAD)",
  "web_port": "$web_port",
  "go_port": "$go_port",
  "runtime_port": "$runtime_port",
  "postgres_port": "$postgres_port",
  "redis_port": "$redis_port",
  "required_skips": 0,
  "phase1": "passed",
  "phase2_after_next_restart": "passed",
  "super_admin_break_glass": "passed"
}
EOF

echo "P8.4-B1 real-browser authentication E2E passed"
