#!/usr/bin/env bash
# Static validation for the production deployment manifest and Caddy proxy.
# Uses explicit dummy local values only; never contacts production or prints
# rendered environment values. Safe to run before owner activation.
set -euo pipefail
umask 077

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
# shellcheck source=production-common.sh
source "$ROOT/scripts/deploy/production-common.sh"
COMPOSE_FILE="$ROOT/deployments/production/docker-compose.yml"
R2_COMPOSE_FILE="$ROOT/deployments/production/docker-compose.r2.yml"
CADDYFILE="$ROOT/deployments/production/Caddyfile"
ENV_EXAMPLE="$ROOT/deployments/production/.env.example"
BACKUP_ENV_EXAMPLE="$ROOT/deployments/production/backup.env.example"
RELEASE_WORKFLOW="$ROOT/.github/workflows/production-release.yml"
CADDY_VALIDATOR_IMAGE="${CADDY_VALIDATOR_IMAGE:-caddy:2-alpine}"
OBS_DIR="$ROOT/deployments/production/observability"
PROM_VALIDATOR_IMAGE="${PROM_VALIDATOR_IMAGE:-prom/prometheus:v3.5.0}"
ALERTMANAGER_VALIDATOR_IMAGE="${ALERTMANAGER_VALIDATOR_IMAGE:-prom/alertmanager:v0.28.1}"
BLACKBOX_VALIDATOR_IMAGE="${BLACKBOX_VALIDATOR_IMAGE:-prom/blackbox-exporter:v0.27.0}"

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

# Edge-network contract: every attached service must have a unique static
# address in the fixed subnet, with proxy fixed at 172.30.0.2 so
# AUTH_TRUSTED_PROXIES=172.30.0.2/32 stays accurate. Fail closed on dynamic
# addresses, duplicates, out-of-subnet values, or a wrong/missing subnet.
EDGE_NETWORK_CONTRACT_JQ='
  def ipv4_num:
    split(".")
    | if length != 4 or (map(test("^[0-9]{1,3}$")) | any(not)) then null
      else map(tonumber) as $o
      | if ($o | all(. >= 0 and . <= 255))
        then ($o[0]*16777216 + $o[1]*65536 + $o[2]*256 + $o[3])
        else null end
      end;
  def edge_services:
    [.services | to_entries[] | select((.value.networks // {}) | has("edge"))];
  def expected_edge_ips:
    {
      "agent-runtime": "172.30.0.4",
      "email-relay": "172.30.0.3",
      "proxy": "172.30.0.2",
      "web": "172.30.0.6"
    };
  (.networks.edge != null) and
  (.networks.edge.ipam.config | type == "array" and length == 1 and .[0].subnet == "172.30.0.0/24") and
  (edge_services | length) > 0 and
  (edge_services | all(.value.networks.edge | type == "object")) and
  (edge_services | all(.value.networks.edge.ipv4_address | type == "string")) and
  (edge_services | map(.value.networks.edge.ipv4_address | ipv4_num) | all(. != null)) and
  (edge_services | map(.value.networks.edge.ipv4_address | ipv4_num | . >= 172*16777216 + 30*65536 + 1 and . <= 172*16777216 + 30*65536 + 254) | all) and
  (edge_services | map(.value.networks.edge.ipv4_address) | length == (unique | length)) and
  (.services.proxy.networks.edge.ipv4_address == "172.30.0.2") and
  (edge_services | map({key: .key, value: .value.networks.edge.ipv4_address}) | sort_by(.key) | from_entries) == expected_edge_ips
'
assert_edge_network_contract() {
  local rendered="$1"
  jq -e "$EDGE_NETWORK_CONTRACT_JQ" "$rendered" >/dev/null
}

for f in "$COMPOSE_FILE" "$R2_COMPOSE_FILE" "$CADDYFILE" "$ENV_EXAMPLE" "$BACKUP_ENV_EXAMPLE" "$RELEASE_WORKFLOW" \
  "$ROOT/scripts/backup/lib.sh" "$ROOT/scripts/backup/backup.sh" \
  "$ROOT/scripts/backup/restore.sh" "$ROOT/scripts/backup/drill.sh" \
  "$ROOT/scripts/backup/tar-inventory.py" \
  "$ROOT/scripts/backup/r2-s3.py" "$ROOT/scripts/backup/fake-r2-server.py" \
  "$ROOT/scripts/backup/test-r2-s3-signature.py" \
   "$ROOT/deployments/production/email-relay/relay.py" \
   "$ROOT/deployments/production/email-relay/Dockerfile" \
   "$ROOT/deployments/production/email-relay/test_relay.py" \
   "$ROOT/services/api/Dockerfile.ocr" \
   "$ROOT/scripts/local/fake-ocr.mjs" \
   "$ROOT/scripts/local/fake-ocr-selftest.mjs" \
  "$OBS_DIR/prometheus.yml" "$OBS_DIR/alerts.yml" "$OBS_DIR/blackbox.yml.tmpl" \
  "$OBS_DIR/alertmanager.yml.tmpl" "$OBS_DIR/render-template.sh" \
  "$ROOT/scripts/observability/backup-failure-hook.sh" \
  "$ROOT/scripts/observability/backup-with-metrics.sh" \
  "$ROOT/scripts/observability/backup-metrics-lib.sh" \
  "$ROOT/scripts/observability/alert-test-lib.sh" \
  "$ROOT/scripts/observability/scan-logs.sh" \
  "$ROOT/scripts/observability/test-alert.sh" \
  "$ROOT/scripts/deploy/cutover-legacy-waha.sh" \
  "$ROOT/scripts/deploy/snapshot-deployment-files.sh" \
  "$ROOT/scripts/deploy/test-ingress-cutover.sh" \
  "$ROOT/scripts/deploy/test-rollback-compat.sh" \
  "$ROOT/scripts/deploy/test-deploy-failure-diagnostics.sh"; do
  [ -f "$f" ] || fail "missing required file: $f"
done

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
ENV_FILE="$TMP/dummy.env"
RENDERED="$TMP/compose.json"
RENDERED_ALL="$TMP/compose-all.json"
chmod 700 "$TMP"

DUMMY_DIGEST="$(printf 'a%.0s' {1..64})"
cat > "$ENV_FILE" <<EOF
PRODUCTION_PROJECT=dummy-production
PRODUCTION_HOSTNAME=app.dummy.invalid
WAHA_LEGACY_HOSTNAME=waha.dummy.invalid
LEGACY_WAHA_CONTAINER=waha
BETTER_AUTH_URL=https://app.dummy.invalid
ACME_EMAIL=owner@dummy.invalid
CADDY_TRUSTED_PROXIES=127.0.0.1/32
AUTH_TRUSTED_PROXIES=127.0.0.1/32
AUTH_TRUSTED_ORIGINS=
CADDY_IMAGE=dummy.invalid/caddy@sha256:$DUMMY_DIGEST
POSTGRES_IMAGE=dummy.invalid/postgres@sha256:$DUMMY_DIGEST
REDIS_IMAGE=dummy.invalid/redis@sha256:$DUMMY_DIGEST
PROMETHEUS_IMAGE=dummy.invalid/prometheus@sha256:$DUMMY_DIGEST
ALERTMANAGER_IMAGE=dummy.invalid/alertmanager@sha256:$DUMMY_DIGEST
NODE_EXPORTER_IMAGE=dummy.invalid/node-exporter@sha256:$DUMMY_DIGEST
BLACKBOX_EXPORTER_IMAGE=dummy.invalid/blackbox-exporter@sha256:$DUMMY_DIGEST
ALERT_ONCALL_NAME=owner-oncall-dummy
ALERT_SMTP_HOST=smtp.gmail.com
ALERT_SMTP_PORT=587
ALERT_SMTP_FROM=alerts@dummy.invalid
ALERT_SMTP_TO=oncall@dummy.invalid
ALERT_SMTP_USERNAME=dummy-user
ALERT_SMTP_PASSWORD=dummy-pass-not-real
ALERT_SMTP_REQUIRE_TLS=true
API_IMAGE=dummy.invalid/api@sha256:$DUMMY_DIGEST
WEB_IMAGE=dummy.invalid/web@sha256:$DUMMY_DIGEST
WEB_TOOLS_IMAGE=dummy.invalid/web-tools@sha256:$DUMMY_DIGEST
AGENT_RUNTIME_IMAGE=dummy.invalid/agent-runtime@sha256:$DUMMY_DIGEST
EMAIL_RELAY_IMAGE=dummy.invalid/email-relay@sha256:$DUMMY_DIGEST
OCR_WORKER_IMAGE=dummy.invalid/ocr-worker@sha256:$DUMMY_DIGEST
POSTGRES_USER=dummy
POSTGRES_DB=dummy
POSTGRES_PASSWORD=dummy
DATABASE_URL=postgres://dummy@postgres:5432/dummy?sslmode=disable
BETTER_AUTH_SECRET=dummy
BETTER_AUTH_SECRETS=
AUTH_INGRESS_SECRET=dummy
AUTH_JWT_AUDIENCE=dummy-audience
AUTH_EMAIL_WEBHOOK_URL=https://app.dummy.invalid/_email/send
AUTH_EMAIL_WEBHOOK_SECRET=dummy-auth-email-secret-1234567890
AUTH_EMAIL_FROM=security@dummy.invalid
RESEND_API_KEY=re_dummy-resend-api-key
AGENT_RUNTIME_SERVICE_TOKEN=dummy-runtime-service
AGENT_GO_INTERNAL_TOKEN=dummy-go-internal
AGENT_LLM_API_KEY=dummy
AGENT_LLM_MODEL=dummy-model
WAHA_API_KEY=dummy-waha-api-key
WAHA_WEBHOOK_SECRET=dummy-waha-webhook-secret-1234567890
WAHA_SESSION=legacy-session-dummy
VOYAGE_API_KEY=dummy-voyage-key
VOYAGE_API_BASE_URL=https://voyage.dummy.invalid/v1
NEURALWATT_API_KEY=dummy-neuralwatt-key
NEURALWATT_API_BASE_URL=https://neuralwatt.dummy.invalid/v1
KNOWLEDGE_OCR_ENABLED=false
KNOWLEDGE_OCR_PROVIDER=neuralwatt
KNOWLEDGE_OCR_SERVICE_TIER=flex-35
KNOWLEDGE_OCR_PAGE_TIMEOUT=6m
KNOWLEDGE_OCR_JOB_TIMEOUT=60m
KNOWLEDGE_OCR_BASE_URL=https://api.neuralwatt.com
KNOWLEDGE_OCR_API_KEY=
KNOWLEDGE_OCR_MODEL=deepseek-v4.1-flash-flex
KNOWLEDGE_OCR_CONCURRENCY=2
KNOWLEDGE_OCR_MAX_RESPONSE_BYTES=8388608
KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS=4096
KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES=20971520
KNOWLEDGE_OCR_INPUT_USD_PER_MILLION=0.15
KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION=0.015
KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION=0.60
KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00
KNOWLEDGE_OCR_FLEX_MULTIPLIER=0.65
KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD=10.00
KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD=0.01
KNOWLEDGE_OCR_COST_ALERT_USD=8.00
KNOWLEDGE_STORAGE_DRIVER=fs
LOG_LEVEL=info
EOF
chmod 600 "$ENV_FILE"

# Alertmanager still uses Gmail SMTP; reject non-Gmail host/port values there.
# The permanent email relay uses the Resend HTTPS API instead.
BAD_ALERT_ENV="$TMP/bad-alert.env"
grep -Ev '^ALERT_SMTP_HOST=' "$ENV_FILE" > "$BAD_ALERT_ENV"
printf 'ALERT_SMTP_HOST=smtp.example.test\n' >> "$BAD_ALERT_ENV"
if (validate_alert_contract "$BAD_ALERT_ENV") >/dev/null 2>&1; then
  fail "ALERT_SMTP_HOST other than smtp.gmail.com must be rejected for Alertmanager email"
fi
grep -Ev '^ALERT_SMTP_PORT=' "$ENV_FILE" > "$BAD_ALERT_ENV"
printf 'ALERT_SMTP_PORT=465\n' >> "$BAD_ALERT_ENV"
if (validate_alert_contract "$BAD_ALERT_ENV") >/dev/null 2>&1; then
  fail "ALERT_SMTP_PORT other than 587 must be rejected for Alertmanager email"
fi
rm -f "$BAD_ALERT_ENV"

BAD_EMAIL_ENV="$TMP/bad-email.env"
bad_email_case() {
  local description="$1" replacement="$2"
  local key="${replacement%%=*}"
  grep -Ev "^${key}=" "$ENV_FILE" > "$BAD_EMAIL_ENV"
  printf '%s\n' "$replacement" >> "$BAD_EMAIL_ENV"
  if (validate_email_webhook_env "$BAD_EMAIL_ENV") >/dev/null 2>&1; then
    fail "email webhook config accepted: $description"
  fi
}
bad_email_case "missing RESEND_API_KEY" "RESEND_API_KEY="
bad_email_case "placeholder RESEND_API_KEY" "RESEND_API_KEY=__OWNER_RESEND_API_KEY__"
bad_email_case "non-Resend RESEND_API_KEY" "RESEND_API_KEY=dummy-resend-api-key"
bad_email_case "short RESEND_API_KEY" "RESEND_API_KEY=re_short"
bad_email_case "whitespace in RESEND_API_KEY" "RESEND_API_KEY=re_bad token placeholder"
rm -f "$BAD_EMAIL_ENV"

R2_ENV_FILE="$TMP/dummy-r2.env"
grep -Ev '^KNOWLEDGE_STORAGE_DRIVER=' "$ENV_FILE" > "$R2_ENV_FILE"
cat >> "$R2_ENV_FILE" <<'EOF'
KNOWLEDGE_STORAGE_DRIVER=r2
KNOWLEDGE_R2_ENDPOINT=https://r2.dummy.invalid
KNOWLEDGE_R2_BUCKET=dummy-knowledge-bucket
KNOWLEDGE_R2_PREFIX=production/knowledge
KNOWLEDGE_R2_REGION=auto
KNOWLEDGE_R2_ACCESS_KEY_ID=dummy-r2-access-key
KNOWLEDGE_R2_SECRET_ACCESS_KEY=dummy-r2-secret-key
EOF
chmod 600 "$R2_ENV_FILE"

validate_base_env "$ENV_FILE" >/dev/null
validate_base_env "$R2_ENV_FILE" >/dev/null

# Gate 3A embedding env contract: default false (blank provider values allowed),
# explicit true requires both provider keys and base URLs; evaluation-live and
# verifier toggles are refused in production.
EMBEDDING_ENABLED_ENV="$TMP/embedding-enabled.env"
grep -Ev '^KNOWLEDGE_EMBEDDING_ENABLED=' "$ENV_FILE" > "$EMBEDDING_ENABLED_ENV"
printf 'KNOWLEDGE_EMBEDDING_ENABLED=true\n' >> "$EMBEDDING_ENABLED_ENV"
chmod 600 "$EMBEDDING_ENABLED_ENV"
( validate_base_env "$EMBEDDING_ENABLED_ENV" ) >/dev/null \
  || fail "explicit embedding activation env was rejected"

EMBEDDING_DEFAULT_ENV="$TMP/embedding-default.env"
grep -Ev '^(KNOWLEDGE_EMBEDDING_ENABLED|VOYAGE_API_KEY|VOYAGE_API_BASE_URL|NEURALWATT_API_KEY|NEURALWATT_API_BASE_URL)=' "$ENV_FILE" > "$EMBEDDING_DEFAULT_ENV"
chmod 600 "$EMBEDDING_DEFAULT_ENV"
( validate_base_env "$EMBEDDING_DEFAULT_ENV" ) >/dev/null \
  || fail "embedding default-disabled env with blank provider values was rejected"

check_bad_embedding_env() {
  local name="$1" key="$2" value="$3"
  local bad_file="$TMP/bad-embedding-${name}.env" bad_out="$TMP/bad-embedding-${name}.out"
  grep -Ev "^${key}=" "$ENV_FILE" > "$bad_file"
  if [ -n "$value" ]; then
    printf '%s=%s\n' "$key" "$value" >> "$bad_file"
  fi
  chmod 600 "$bad_file"
  set +e
  ( validate_embedding_env "$bad_file" ) >"$bad_out" 2>&1
  local bad_status=$?
  set -e
  if [ "$bad_status" -eq 0 ]; then
    fail "invalid embedding configuration accepted: $name"
  fi
  if grep -Eq 'dummy-voyage|dummy-neuralwatt|voyage\.dummy|neuralwatt\.dummy|secret' "$bad_out"; then
    fail "embedding validation output leaked provider values: $name"
  fi
}
check_bad_embedding_env invalid_flag KNOWLEDGE_EMBEDDING_ENABLED sometimes
check_bad_embedding_env eval_live_true KNOWLEDGE_EMBEDDING_EVAL_LIVE true
check_bad_embedding_env verifier_true KNOWLEDGE_VERIFIER_ENABLED true
check_bad_embedding_env placeholder_key VOYAGE_API_KEY __OWNER_VOYAGE_API_KEY__
check_bad_embedding_env quoted_placeholder_key VOYAGE_API_KEY '"__OWNER_VOYAGE_API_KEY__"'
check_bad_embedding_env whitespace_key NEURALWATT_API_KEY 'bad key'
check_bad_embedding_env non_http_base VOYAGE_API_BASE_URL ftp://voyage.dummy.invalid/v1
check_bad_embedding_env http_base VOYAGE_API_BASE_URL http://voyage.dummy.invalid/v1
check_bad_embedding_env bad_port VOYAGE_API_BASE_URL https://voyage.dummy.invalid:99999/v1
check_bad_embedding_env bad_host VOYAGE_API_BASE_URL 'https://evil\host/v1'
check_bad_embedding_env credentials_base NEURALWATT_API_BASE_URL https://user:pass@neuralwatt.dummy.invalid/v1
check_bad_embedding_env query_base VOYAGE_API_BASE_URL https://voyage.dummy.invalid/v1?x=1
check_bad_embedding_env quoted_base_url VOYAGE_API_BASE_URL '"https://voyage.dummy.invalid/v1"'
EMBEDDING_BLANK_ENV="$TMP/embedding-blank.env"
cp "$EMBEDDING_DEFAULT_ENV" "$EMBEDDING_BLANK_ENV"
cat >> "$EMBEDDING_BLANK_ENV" <<'EOF'
VOYAGE_API_KEY=
VOYAGE_API_BASE_URL=
NEURALWATT_API_KEY=
NEURALWATT_API_BASE_URL=
EOF
chmod 600 "$EMBEDDING_BLANK_ENV"
( validate_base_env "$EMBEDDING_BLANK_ENV" ) >/dev/null \
  || fail "embedding-disabled explicit blank provider values were rejected"
for missing in VOYAGE_API_KEY NEURALWATT_API_KEY VOYAGE_API_BASE_URL NEURALWATT_API_BASE_URL; do
  missing_file="$TMP/embedding-missing-${missing}.env"
  grep -Ev "^${missing}=" "$EMBEDDING_ENABLED_ENV" > "$missing_file"
  chmod 600 "$missing_file"
  if ( validate_embedding_env "$missing_file" ) >/dev/null 2>&1; then
    fail "embedding activation without $missing was accepted"
  fi
  rm -f "$missing_file"
done
EMBEDDING_BLANK_ENABLED="$TMP/embedding-enabled-blank-url.env"
grep -Ev '^VOYAGE_API_BASE_URL=' "$EMBEDDING_ENABLED_ENV" > "$EMBEDDING_BLANK_ENABLED"
printf 'VOYAGE_API_BASE_URL=\n' >> "$EMBEDDING_BLANK_ENABLED"
chmod 600 "$EMBEDDING_BLANK_ENABLED"
if ( validate_embedding_env "$EMBEDDING_BLANK_ENABLED" ) >/dev/null 2>&1; then
  fail "embedding activation with blank VOYAGE_API_BASE_URL was accepted"
fi
 rm -f "$EMBEDDING_BLANK_ENABLED"

# Neuralwatt OCR env contract: default false accepts omitted/blank key, blank
# worker rate/caps, and the owner-confirmed energy rate; activation requires a
# non-placeholder shared key, approved provider/tier/base host, bounded
# tunables, and every worker rate/cap including owner-confirmed energy rate.
# Blank/zero/negative/non-finite energy values fail closed. No value is printed
# on failure.
OCR_ENABLED_ENV="$TMP/ocr-enabled.env"
grep -Ev '^(KNOWLEDGE_OCR_ENABLED|KNOWLEDGE_OCR_API_KEY|KNOWLEDGE_OCR_ENERGY_USD_PER_KWH)=' "$ENV_FILE" > "$OCR_ENABLED_ENV"
cat >> "$OCR_ENABLED_ENV" <<'EOF'
KNOWLEDGE_OCR_ENABLED=true
KNOWLEDGE_OCR_API_KEY=dummy-neuralwatt-key
KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00
EOF
chmod 600 "$OCR_ENABLED_ENV"
( validate_base_env "$OCR_ENABLED_ENV" ) >/dev/null \
  || fail "explicit OCR activation env was rejected"

OCR_DEFAULT_ENV="$TMP/ocr-default.env"
grep -Ev '^(KNOWLEDGE_OCR_ENABLED|KNOWLEDGE_OCR_PROVIDER|KNOWLEDGE_OCR_SERVICE_TIER|KNOWLEDGE_OCR_PAGE_TIMEOUT|KNOWLEDGE_OCR_JOB_TIMEOUT|KNOWLEDGE_OCR_BASE_URL|KNOWLEDGE_OCR_API_KEY|KNOWLEDGE_OCR_MODEL|KNOWLEDGE_OCR_CONCURRENCY|KNOWLEDGE_OCR_MAX_RESPONSE_BYTES|KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS|KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES|KNOWLEDGE_OCR_INPUT_USD_PER_MILLION|KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION|KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION|KNOWLEDGE_OCR_ENERGY_USD_PER_KWH|KNOWLEDGE_OCR_FLEX_MULTIPLIER|KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD|KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD|KNOWLEDGE_OCR_COST_ALERT_USD)=' \
  "$ENV_FILE" > "$OCR_DEFAULT_ENV"
chmod 600 "$OCR_DEFAULT_ENV"
( validate_base_env "$OCR_DEFAULT_ENV" ) >/dev/null \
  || fail "OCR default-disabled env with omitted values was rejected"

check_bad_ocr_env() {
  local name="$1" base="$2" key="$3" value="$4"
  local bad_file="$TMP/bad-ocr-${name}.env" bad_out="$TMP/bad-ocr-${name}.out"
  grep -Ev "^${key}=" "$base" > "$bad_file"
  if [ -n "$value" ]; then
    printf '%s=%s\n' "$key" "$value" >> "$bad_file"
  fi
  chmod 600 "$bad_file"
  set +e
  ( validate_ocr_env "$bad_file" ) >"$bad_out" 2>&1
  local bad_status=$?
  set -e
  if [ "$bad_status" -eq 0 ]; then
    fail "invalid OCR configuration accepted: $name"
  fi
  if grep -Eq 'dummy-neuralwatt|dummy-other|secret|__OWNER_' "$bad_out"; then
    fail "OCR validation output leaked provider values: $name"
  fi
}
check_bad_ocr_env invalid_flag "$ENV_FILE" KNOWLEDGE_OCR_ENABLED sometimes
check_bad_ocr_env missing_key "$OCR_ENABLED_ENV" KNOWLEDGE_OCR_API_KEY ""
check_bad_ocr_env placeholder_key "$OCR_ENABLED_ENV" KNOWLEDGE_OCR_API_KEY __OWNER_KNOWLEDGE_OCR_API_KEY__
check_bad_ocr_env quoted_key "$OCR_ENABLED_ENV" KNOWLEDGE_OCR_API_KEY '"dummy-neuralwatt-key"'
check_bad_ocr_env whitespace_key "$OCR_ENABLED_ENV" KNOWLEDGE_OCR_API_KEY 'bad key'
check_bad_ocr_env shared_key_mismatch "$OCR_ENABLED_ENV" KNOWLEDGE_OCR_API_KEY dummy-other-key
check_bad_ocr_env bad_provider "$ENV_FILE" KNOWLEDGE_OCR_PROVIDER openai
check_bad_ocr_env bad_tier "$ENV_FILE" KNOWLEDGE_OCR_SERVICE_TIER flex-50
check_bad_ocr_env http_base "$ENV_FILE" KNOWLEDGE_OCR_BASE_URL http://api.neuralwatt.com
check_bad_ocr_env old_provider_host "$ENV_FILE" KNOWLEDGE_OCR_BASE_URL https://api.deepseek.com
check_bad_ocr_env other_host "$ENV_FILE" KNOWLEDGE_OCR_BASE_URL https://api.example.test
check_bad_ocr_env path_base "$ENV_FILE" KNOWLEDGE_OCR_BASE_URL https://api.neuralwatt.com/v1
check_bad_ocr_env query_base "$ENV_FILE" KNOWLEDGE_OCR_BASE_URL 'https://api.neuralwatt.com?x=1'
check_bad_ocr_env credentials_base "$ENV_FILE" KNOWLEDGE_OCR_BASE_URL https://user:pass@api.neuralwatt.com
check_bad_ocr_env page_timeout_low "$ENV_FILE" KNOWLEDGE_OCR_PAGE_TIMEOUT 300s
check_bad_ocr_env page_timeout_high "$ENV_FILE" KNOWLEDGE_OCR_PAGE_TIMEOUT 11m
check_bad_ocr_env job_timeout_high "$ENV_FILE" KNOWLEDGE_OCR_JOB_TIMEOUT 121m
check_bad_ocr_env concurrency_high "$ENV_FILE" KNOWLEDGE_OCR_CONCURRENCY 5
check_bad_ocr_env concurrency_low "$ENV_FILE" KNOWLEDGE_OCR_CONCURRENCY 0
check_bad_ocr_env response_bytes_high "$ENV_FILE" KNOWLEDGE_OCR_MAX_RESPONSE_BYTES 9000000
check_bad_ocr_env max_output_high "$ENV_FILE" KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS 8193
check_bad_ocr_env inline_high "$ENV_FILE" KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES 20971521
check_bad_ocr_env bad_model "$ENV_FILE" KNOWLEDGE_OCR_MODEL deepseek-v4.1-flash-flex-speed
check_bad_ocr_env missing_input_rate "$OCR_ENABLED_ENV" KNOWLEDGE_OCR_INPUT_USD_PER_MILLION ""
check_bad_ocr_env flex_multiplier_high "$ENV_FILE" KNOWLEDGE_OCR_FLEX_MULTIPLIER 1.01
check_bad_ocr_env monthly_cap_zero "$ENV_FILE" KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD 0
check_bad_ocr_env reservation_zero "$ENV_FILE" KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD 0
check_bad_ocr_env alert_negative "$ENV_FILE" KNOWLEDGE_OCR_COST_ALERT_USD -1
check_bad_ocr_env missing_energy "$OCR_ENABLED_ENV" KNOWLEDGE_OCR_ENERGY_USD_PER_KWH ""
check_bad_ocr_env zero_energy_enabled "$OCR_ENABLED_ENV" KNOWLEDGE_OCR_ENERGY_USD_PER_KWH 0
check_bad_ocr_env negative_energy_enabled "$OCR_ENABLED_ENV" KNOWLEDGE_OCR_ENERGY_USD_PER_KWH -1
check_bad_ocr_env nonfinite_energy_enabled "$OCR_ENABLED_ENV" KNOWLEDGE_OCR_ENERGY_USD_PER_KWH NaN
check_bad_ocr_env invalid_energy_disabled "$ENV_FILE" KNOWLEDGE_OCR_ENERGY_USD_PER_KWH -1
OCR_BLANK_ENV="$TMP/ocr-blank.env"
grep -Ev '^(KNOWLEDGE_OCR_ENABLED|KNOWLEDGE_OCR_BASE_URL|KNOWLEDGE_OCR_API_KEY|KNOWLEDGE_OCR_ENERGY_USD_PER_KWH|KNOWLEDGE_OCR_INPUT_USD_PER_MILLION|KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION|KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION|KNOWLEDGE_OCR_FLEX_MULTIPLIER|KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD|KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD|KNOWLEDGE_OCR_COST_ALERT_USD)=' "$ENV_FILE" > "$OCR_BLANK_ENV"
cat >> "$OCR_BLANK_ENV" <<'EOF'
KNOWLEDGE_OCR_ENABLED=false
KNOWLEDGE_OCR_BASE_URL=
KNOWLEDGE_OCR_API_KEY=
KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=
KNOWLEDGE_OCR_INPUT_USD_PER_MILLION=
KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION=
KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION=
KNOWLEDGE_OCR_FLEX_MULTIPLIER=
KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD=
KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD=
KNOWLEDGE_OCR_COST_ALERT_USD=
EOF
chmod 600 "$OCR_BLANK_ENV"
( validate_base_env "$OCR_BLANK_ENV" ) >/dev/null \
  || fail "OCR-disabled explicit blank key/base/rate values were rejected"

# Legacy WAHA preservation contract: required non-secret hostname distinct from
# PRODUCTION_HOSTNAME, plus a non-secret container name with default `waha`.
# Missing/placeholder/malformed/duplicate values fail closed.
check_bad_legacy_waha_env() {
  local name="$1" key="$2" value="$3"
  local bad_file="$TMP/bad-legacy-${name}.env" bad_out="$TMP/bad-legacy-${name}.out"
  grep -Ev "^${key}=" "$ENV_FILE" > "$bad_file"
  if [ -n "$value" ]; then
    printf '%s=%s\n' "$key" "$value" >> "$bad_file"
  fi
  chmod 600 "$bad_file"
  set +e
  ( validate_legacy_waha_env "$bad_file" ) >"$bad_out" 2>&1
  local bad_status=$?
  set -e
  if [ "$bad_status" -eq 0 ]; then
    fail "invalid legacy WAHA configuration accepted: $name"
  fi
}
check_bad_legacy_waha_env missing_hostname WAHA_LEGACY_HOSTNAME ""
check_bad_legacy_waha_env placeholder_hostname WAHA_LEGACY_HOSTNAME __OWNER_LEGACY_WAHA_HOSTNAME__
check_bad_legacy_waha_env duplicate_hostname WAHA_LEGACY_HOSTNAME app.dummy.invalid
check_bad_legacy_waha_env scheme_hostname WAHA_LEGACY_HOSTNAME https://waha.dummy.invalid
check_bad_legacy_waha_env path_hostname WAHA_LEGACY_HOSTNAME waha.dummy.invalid/path
check_bad_legacy_waha_env underscore_hostname WAHA_LEGACY_HOSTNAME waha_dummy.invalid
check_bad_legacy_waha_env single_label_hostname WAHA_LEGACY_HOSTNAME waha
check_bad_legacy_waha_env placeholder_container LEGACY_WAHA_CONTAINER __OWNER_LEGACY_WAHA_CONTAINER__
check_bad_legacy_waha_env bad_container LEGACY_WAHA_CONTAINER 'bad container'
# Legacy WAHA wiring env contract: session, API key and webhook HMAC secret
# must all be configured (placeholder/empty/weak fail closed).
check_bad_legacy_waha_wiring_env() {
  local name="$1" key="$2" value="$3"
  local bad_file="$TMP/bad-wiring-${name}.env"
  grep -Ev "^${key}=" "$ENV_FILE" > "$bad_file"
  if [ -n "$value" ]; then
    printf '%s=%s\n' "$key" "$value" >> "$bad_file"
  fi
  chmod 600 "$bad_file"
  if ( validate_legacy_waha_wiring_env "$bad_file" ) >/dev/null 2>&1; then
    fail "invalid legacy WAHA wiring configuration accepted: $name"
  fi
}
check_bad_legacy_waha_wiring_env missing_session WAHA_SESSION ""
check_bad_legacy_waha_wiring_env placeholder_session WAHA_SESSION __OWNER_WAHA_SESSION__
check_bad_legacy_waha_wiring_env unsafe_session WAHA_SESSION 'bad session'
check_bad_legacy_waha_wiring_env missing_key WAHA_API_KEY ""
check_bad_legacy_waha_wiring_env placeholder_key WAHA_API_KEY __OWNER_WAHA_API_KEY__
check_bad_legacy_waha_wiring_env short_secret WAHA_WEBHOOK_SECRET too-short
check_bad_legacy_waha_wiring_env placeholder_secret WAHA_WEBHOOK_SECRET __OWNER_WAHA_WEBHOOK_SECRET__
# Default `waha` remains accepted when LEGACY_WAHA_CONTAINER is absent.
DEFAULT_LEGACY_ENV="$TMP/default-legacy.env"
grep -Ev '^LEGACY_WAHA_CONTAINER=' "$ENV_FILE" > "$DEFAULT_LEGACY_ENV"
chmod 600 "$DEFAULT_LEGACY_ENV"
( validate_legacy_waha_env "$DEFAULT_LEGACY_ENV" ) >/dev/null \
  || fail "LEGACY_WAHA_CONTAINER default waha was rejected"
rm -f "$DEFAULT_LEGACY_ENV"

 # OCR production wiring docs and metadata-only observability documentation.
for doc in "$ROOT/deployments/production/README.md" "$ROOT/deployments/production/RELEASE-ACCEPTANCE.md"; do
  for required in 'Poppler' 'OCR_WORKER_IMAGE' 'knowledge-ocr-worker' 'KNOWLEDGE_OCR_ENABLED=false' 'KNOWLEDGE_OCR_API_KEY' 'Neuralwatt' 'KNOWLEDGE_OCR_SERVICE_TIER' 'KNOWLEDGE_OCR_PROVIDER' 'KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD' 'KNOWLEDGE_OCR_ENERGY_USD_PER_KWH' '000018'; do
    grep -Fq -- "$required" "$doc" || fail "$doc is missing OCR production wiring contract: $required"
  done
done
for doc in "$ROOT/deployments/production/OBSERVABILITY.md" "$ROOT/docs/16-monitoring.md"; do
  for required in 'knowledge_ocr_worker_metrics' 'alulum_knowledge_ocr_queue_age_seconds' 'AlulumKnowledgeOcrJobFailures' 'AlulumKnowledgeOcrProviderErrors' 'alulum_knowledge_ocr_enabled' 'AlulumKnowledgeOcrWorkerTargetDown' 'AlulumKnowledgeOcrTierMismatch' 'AlulumKnowledgeOcrCostCapReached' 'AlulumKnowledgeOcrEstimatedCostHigh' 'AlulumKnowledgeOcrUncertainBilling' 'alulum_knowledge_ocr_estimated_cost_usd_total' 'alulum_knowledge_ocr_uncertain_cost_usd' 'alulum_knowledge_ocr_tier_mismatch_total'; do
    grep -Fq -- "$required" "$doc" || fail "$doc is missing OCR metadata-only observability contract: $required"
  done
done
for required in 'KNOWLEDGE_OCR_ENABLED=false' 'KNOWLEDGE_OCR_API_KEY' 'knowledge-ocr-worker' 'Poppler' 'Gate 6' 'Neuralwatt' 'KNOWLEDGE_OCR_SERVICE_TIER' 'deepseek-v4.1-flash-flex' 'MIGRATION-000018-OCR-LEDGER'; do
  grep -Fq -- "$required" "$ROOT/docs/06-knowledge-rag.md" \
    || fail "docs/06-knowledge-rag.md is missing OCR infrastructure contract: $required"
done
for migration_file in \
  "$ROOT/services/api/migrations/000018_knowledge_ocr_cost_ledger.up.sql" \
  "$ROOT/services/api/migrations/000018_knowledge_ocr_cost_ledger.down.sql" \
  "$ROOT/deployments/production/MIGRATION-000018-OCR-LEDGER.md"; do
  [ -f "$migration_file" ] || fail "missing OCR migration 000018 contract/docs: $migration_file"
done
grep -Fq 'CREATE TABLE knowledge_ocr_cost_ledger' "$ROOT/services/api/migrations/000018_knowledge_ocr_cost_ledger.up.sql" \
  || fail "migration 000018 up is missing knowledge_ocr_cost_ledger"
grep -Fq 'cannot roll back 000018' "$ROOT/services/api/migrations/000018_knowledge_ocr_cost_ledger.down.sql" \
  || fail "migration 000018 down must refuse when ledger rows exist"
for required in '000018' 'UTC calendar month' '24 months' 'rollback' 'uncertain' 'no cascade'; do
  grep -Fq -- "$required" "$ROOT/deployments/production/MIGRATION-000018-OCR-LEDGER.md" \
    || fail "MIGRATION-000018-OCR-LEDGER.md missing contract: $required"
done

# Every required placeholder must remain documented in the example file.
required_names=(
  PRODUCTION_PROJECT PRODUCTION_HOSTNAME WAHA_LEGACY_HOSTNAME
  LEGACY_WAHA_CONTAINER BETTER_AUTH_URL ACME_EMAIL
  CADDY_TRUSTED_PROXIES AUTH_TRUSTED_PROXIES
   CADDY_IMAGE POSTGRES_IMAGE REDIS_IMAGE
  PROMETHEUS_IMAGE ALERTMANAGER_IMAGE NODE_EXPORTER_IMAGE BLACKBOX_EXPORTER_IMAGE
  ALERT_ONCALL_NAME ALERT_SMTP_HOST ALERT_SMTP_PORT ALERT_SMTP_FROM ALERT_SMTP_TO
  ALERT_SMTP_USERNAME ALERT_SMTP_PASSWORD ALERT_SMTP_REQUIRE_TLS
   API_IMAGE WEB_IMAGE WEB_TOOLS_IMAGE AGENT_RUNTIME_IMAGE EMAIL_RELAY_IMAGE
  POSTGRES_USER POSTGRES_DB POSTGRES_PASSWORD DATABASE_URL
  BETTER_AUTH_SECRET AUTH_INGRESS_SECRET AUTH_JWT_AUDIENCE
   AUTH_EMAIL_WEBHOOK_URL AUTH_EMAIL_WEBHOOK_SECRET AUTH_EMAIL_FROM \
   RESEND_API_KEY
   AGENT_RUNTIME_SERVICE_TOKEN AGENT_GO_INTERNAL_TOKEN
  AGENT_LLM_API_KEY AGENT_LLM_MODEL WAHA_API_KEY WAHA_WEBHOOK_SECRET WAHA_SESSION
  KNOWLEDGE_STORAGE_DRIVER KNOWLEDGE_R2_ENDPOINT KNOWLEDGE_R2_BUCKET \
  KNOWLEDGE_R2_PREFIX KNOWLEDGE_R2_REGION KNOWLEDGE_R2_ACCESS_KEY_ID \
  KNOWLEDGE_R2_SECRET_ACCESS_KEY \
   KNOWLEDGE_EMBEDDING_ENABLED VOYAGE_API_KEY VOYAGE_API_BASE_URL \
  NEURALWATT_API_KEY NEURALWATT_API_BASE_URL \
  OCR_WORKER_IMAGE KNOWLEDGE_OCR_ENABLED KNOWLEDGE_OCR_PROVIDER \
  KNOWLEDGE_OCR_SERVICE_TIER KNOWLEDGE_OCR_PAGE_TIMEOUT \
  KNOWLEDGE_OCR_JOB_TIMEOUT KNOWLEDGE_OCR_BASE_URL KNOWLEDGE_OCR_API_KEY \
  KNOWLEDGE_OCR_MODEL KNOWLEDGE_OCR_CONCURRENCY \
  KNOWLEDGE_OCR_MAX_RESPONSE_BYTES KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS \
  KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES KNOWLEDGE_OCR_INPUT_USD_PER_MILLION \
  KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION \
  KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION KNOWLEDGE_OCR_ENERGY_USD_PER_KWH \
  KNOWLEDGE_OCR_FLEX_MULTIPLIER KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD \
  KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD KNOWLEDGE_OCR_COST_ALERT_USD
)
for name in "${required_names[@]}"; do
  grep -Eq "^${name}=" "$ENV_EXAMPLE" || fail ".env.example is missing $name"
done
grep -Fxq 'KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00' "$ENV_EXAMPLE" \
  || fail ".env.example must record owner-confirmed KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00"
grep -Fq 'RESEND_API_KEY' "$ROOT/deployments/production/README.md" \
  || fail "production README is missing Resend API key owner contract"
grep -Fq 'Resend-verified domain' "$ROOT/deployments/production/README.md" \
  || fail "production README is missing Resend verified sender domain contract"
for doc in "$ROOT/deployments/production/README.md" \
  "$ROOT/deployments/production/RELEASE-ACCEPTANCE.md"; do
  grep -Fq 'WAHA_LEGACY_HOSTNAME' "$doc" \
    || fail "$doc is missing the legacy WAHA hostname contract"
  grep -Fq 'legacy-waha' "$doc" \
    || fail "$doc is missing the legacy-waha edge alias contract"
  grep -Fq 'LEGACY_WAHA_CONTAINER' "$doc" \
    || fail "$doc is missing the legacy WAHA container contract"
  grep -Fq 'cutover-legacy-waha.sh' "$doc" \
    || fail "$doc is missing the legacy WAHA wiring cutover contract"
  grep -Fq 'http://legacy-waha-internal:3000' "$doc" \
    || fail "$doc is missing the internal legacy WAHA worker URL contract"
  grep -Fq 'WAHA_SESSION' "$doc" \
    || fail "$doc is missing the WAHA_SESSION wiring contract"
done
grep -Fq 'legacy-waha' "$ROOT/deployments/production/BACKUP-RESTORE.md" \
  || fail "BACKUP-RESTORE.md is missing the legacy WAHA cutover note"
grep -Fq 'LEGACY_WAHA_CONTAINER' "$ROOT/deployments/production/BACKUP-RESTORE.md" \
  || fail "BACKUP-RESTORE.md is missing the legacy WAHA container note"
for required in 'BACKUP_WAHA_SESSION_DIR' 'waha_sessions.tar.gz.enc' '--waha-target-dir'; do
  grep -Fq -- "$required" "$ROOT/deployments/production/BACKUP-RESTORE.md" \
    || fail "BACKUP-RESTORE.md is missing legacy WAHA backup contract phrase: $required"
done
for required in 'BACKUP_WAHA_SESSION_DIR' 'waha_sessions.tar.gz.enc' '--waha-target-dir'; do
  grep -Fq -- "$required" "$ROOT/deployments/production/README.md" \
    || fail "production README is missing legacy WAHA backup contract phrase: $required"
done
grep -Fq 'waha_sessions.tar.gz.enc' "$ROOT/deployments/production/RELEASE-ACCEPTANCE.md" \
  || fail "RELEASE-ACCEPTANCE.md is missing legacy WAHA backup coverage"
if grep -Eq 'open gap|backup gap|cannot back up the legacy|outside.*backup.*scope' \
  "$ROOT/deployments/production/BACKUP-RESTORE.md" "$ROOT/deployments/production/README.md"; then
  fail "legacy WAHA backup gap wording remains in production docs"
fi
for name in \
  BACKUP_STAGING_DIR BACKUP_STAGING_MAX_BYTES BACKUP_ENCRYPTION_KEY_FILE \
  BACKUP_WAHA_SESSION_DIR BACKUP_R2_ENDPOINT BACKUP_R2_BUCKET BACKUP_R2_PREFIX BACKUP_R2_REGION \
  BACKUP_R2_ACCESS_KEY_ID BACKUP_R2_SECRET_ACCESS_KEY \
  BACKUP_RETENTION_DAYS BACKUP_FAILURE_HOOK BACKUP_COMPOSE_FILE \
  BACKUP_BASE_ENV_FILE BACKUP_RELEASE_MANIFEST; do
  grep -Eq "^${name}=" "$BACKUP_ENV_EXAMPLE" || fail "backup.env.example is missing $name"
done
if grep -Eq '^[[:space:]]*[^#[:space:]].*scripts/backup' "$RELEASE_WORKFLOW"; then
  fail "production release workflow must not install or upload root-owned scripts/backup"
fi
for required in 'scripts/deploy/production-common.sh' 'scripts/observability/.'; do
  grep -Fq -- "$required" "$RELEASE_WORKFLOW" \
    || fail "production release workflow is missing expected upload: $required"
done
for doc in README.md BACKUP-RESTORE.md; do
  grep -Fq -- 'root operator installs/updates' "$ROOT/deployments/production/$doc" \
    || fail "$doc is missing root-owned scripts/backup manual install contract"
  grep -Fq -- 'production-release workflow does not' "$ROOT/deployments/production/$doc" \
    || fail "$doc is missing release workflow does-not-manage scripts/backup contract"
done
grep -Fq -- 'sudo install -m 700' "$ROOT/deployments/production/BACKUP-RESTORE.md" \
  || fail "BACKUP-RESTORE.md is missing root-owned scripts/backup install command"
grep -Fq -- 'scripts/backup/test-r2-s3-signature.py' "$ROOT/deployments/production/BACKUP-RESTORE.md" \
  || fail "BACKUP-RESTORE.md is missing root-owned test-r2-s3-signature.py install contract"
if grep -Eq '^(BACKUP_LOCAL_DIR|BACKUP_OFFSITE_TARGET|BACKUP_OFFSITE_RSH)=' "$BACKUP_ENV_EXAMPLE"; then
  fail "backup.env.example still contains legacy local-archive/rsync keys"
fi
for required in \
  'docker-compose.r2.yml' '10 GB-month total storage' '1M Class A operations/month' \
  '10M Class B operations/month' 'free egress' 'no durable local archive' \
  'BACKUP_STAGING_MAX_BYTES'; do
  grep -Fq -- "$required" "$ROOT/deployments/production/README.md" \
    || fail "production README is missing R2 backup contract phrase: $required"
done
for required in \
  'Separate private backup bucket/prefix' 'no R2 object versioning' '30-day' \
  'Object Read & Write' 'includes Read/Write/List/DeleteObject' \
  'runtime code does not call Delete' 'Temporary action-scoped credentials' \
  'List/Read/Write/Delete' '--from-r2' 'BACKUP_STAGING_MAX_BYTES' \
  '30-day local archive'; do
  grep -Fq -- "$required" "$ROOT/deployments/production/BACKUP-RESTORE.md" \
    || fail "backup/restore runbook is missing R2 contract phrase: $required"
done
# Scheduled-backup unit contract: the runbook must schedule the WS5 metrics
# wrapper with the Compose-mounted textfile directory and use the WS5 failure
# hook, never call backup.sh directly from the systemd unit (a direct call
# writes no success metric and node-exporter sees zero alulum_backup series).
for required in \
  'ExecStart=/usr/bin/env bash /owner/production/dir/scripts/observability/backup-with-metrics.sh' \
  'Environment=OBSERVABILITY_TEXTFILE_DIR=/owner/production/dir/observability/textfile' \
  'exec /owner/production/dir/scripts/observability/backup-failure-hook.sh "$@"'; do
  grep -Fq -- "$required" "$ROOT/deployments/production/BACKUP-RESTORE.md" \
    || fail "backup/restore runbook is missing scheduled-metrics unit contract: $required"
done
if grep -Eq '^ExecStart=.*scripts/backup/backup\.sh' "$ROOT/deployments/production/BACKUP-RESTORE.md"; then
  fail "backup/restore runbook systemd unit must schedule backup-with-metrics.sh, not backup.sh directly"
fi
for required in \
  'Object Read & Write' 'includes Read/Write/List/DeleteObject' \
  'runtime code does not call Delete' 'Temporary action-scoped credentials'; do
  grep -Fq -- "$required" "$ROOT/deployments/production/README.md" \
    || fail "production README is missing R2 token contract phrase: $required"
done
for doc in \
  "$ROOT/deployments/production/.env.example" \
  "$ROOT/deployments/production/BACKUP-RESTORE.md" \
  "$ROOT/deployments/production/README.md" \
  "$ROOT/deployments/production/backup.env.example" \
  "$ROOT/docs/06-knowledge-rag.md"; do
  if grep -Eiq 'without delete|omit delete|tanpa izin delete' "$doc"; then
    fail "obsolete delete-permission claim remains in $doc"
  fi
done
for doc in \
  "$ROOT/deployments/production/.env.example" \
  "$ROOT/deployments/production/backup.env.example" \
  "$ROOT/docs/06-knowledge-rag.md"; do
  grep -Fq 'Object Read & Write' "$doc" \
    || fail "static Object Read & Write token contract missing from $doc"
done

# Knowledge R2 env contract: fs default passes; complete r2 passes; missing or
# invalid r2 fields fail closed without printing endpoint/bucket/keys/secrets.
if ! validate_knowledge_storage_env "$ENV_FILE" >/dev/null 2>&1; then
  fail "fs knowledge storage env validation failed"
fi
if ! validate_knowledge_storage_env "$R2_ENV_FILE" >/dev/null 2>&1; then
  fail "complete r2 knowledge storage env validation failed"
fi
check_bad_knowledge_env() {
  local name="$1" key="$2" value="$3"
  local bad_file="$TMP/bad-r2-${name}.env" bad_out="$TMP/bad-r2-${name}.out"
  grep -Ev "^${key}=" "$R2_ENV_FILE" > "$bad_file"
  if [ -n "$value" ]; then
    printf '%s=%s\n' "$key" "$value" >> "$bad_file"
  fi
  chmod 600 "$bad_file"
  set +e
  ( validate_knowledge_storage_env "$bad_file" ) >"$bad_out" 2>&1
  local bad_status=$?
  set -e
  if [ "$bad_status" -eq 0 ]; then
    fail "invalid/partial R2 configuration accepted: $name"
  fi
  if grep -Eq 'dummy-r2|r2\.dummy\.invalid|dummy-knowledge-bucket|production/knowledge|192\.168\.0\.1' "$bad_out"; then
    fail "R2 validation output leaked endpoint/bucket/key/secret values: $name"
  fi
}
check_bad_knowledge_env missing_endpoint KNOWLEDGE_R2_ENDPOINT ""
check_bad_knowledge_env missing_bucket KNOWLEDGE_R2_BUCKET ""
check_bad_knowledge_env ipv4_bucket KNOWLEDGE_R2_BUCKET 192.168.0.1
check_bad_knowledge_env missing_prefix KNOWLEDGE_R2_PREFIX ""
check_bad_knowledge_env missing_region KNOWLEDGE_R2_REGION ""
check_bad_knowledge_env missing_access KNOWLEDGE_R2_ACCESS_KEY_ID ""
check_bad_knowledge_env missing_secret KNOWLEDGE_R2_SECRET_ACCESS_KEY ""
check_bad_knowledge_env placeholder_access KNOWLEDGE_R2_ACCESS_KEY_ID __OWNER_KNOWLEDGE_R2_ACCESS_KEY_ID__
check_bad_knowledge_env placeholder_secret KNOWLEDGE_R2_SECRET_ACCESS_KEY __OWNER_KNOWLEDGE_R2_SECRET_ACCESS_KEY__
check_bad_knowledge_env invalid_driver KNOWLEDGE_STORAGE_DRIVER r2x
check_bad_knowledge_env insecure_endpoint KNOWLEDGE_R2_ENDPOINT http://r2.dummy.invalid
check_bad_knowledge_env loopback_http_endpoint KNOWLEDGE_R2_ENDPOINT http://127.0.0.1:9000
check_bad_knowledge_env path_endpoint KNOWLEDGE_R2_ENDPOINT https://r2.dummy.invalid/path
check_bad_knowledge_env traversal_prefix KNOWLEDGE_R2_PREFIX ../knowledge
check_bad_knowledge_env placeholder_bucket KNOWLEDGE_R2_BUCKET __OWNER_KNOWLEDGE_R2_BUCKET__

if ! ( validate_r2_bucket_separation dummy-knowledge-bucket dummy-backup-bucket ) >/dev/null 2>&1; then
  fail "valid distinct R2 buckets were rejected"
fi
SAME_BUCKET_OUT="$TMP/same-bucket.out"
set +e
( validate_r2_bucket_separation dummy-knowledge-bucket dummy-knowledge-bucket ) >"$SAME_BUCKET_OUT" 2>&1
SAME_BUCKET_STATUS=$?
set -e
[ "$SAME_BUCKET_STATUS" -ne 0 ] || fail "same R2 knowledge/backup bucket was accepted"
grep -Fq 'must be separate' "$SAME_BUCKET_OUT" \
  || fail "same-bucket validation failure did not explain separation"
if grep -Fq 'dummy-knowledge-bucket' "$SAME_BUCKET_OUT"; then
  fail "same-bucket validation output leaked bucket name"
fi

SIGV4_OUT="$(python3 "$ROOT/scripts/backup/test-r2-s3-signature.py" 2>&1)" \
  || { printf '%s\n' "$SIGV4_OUT" >&2; fail "R2 SigV4 known-answer test failed"; }

if grep -Fq 'smtp.gmail.com' "$ROOT/deployments/production/email-relay/relay.py"; then
  fail "email relay must use Resend HTTPS API, not SMTP"
fi
grep -Fq 'https://api.resend.com/emails' "$ROOT/deployments/production/email-relay/relay.py" \
  || fail "email relay is missing the Resend HTTPS API endpoint"
if grep -Eq 'gmail\.googleapis\.com|oauth2\.googleapis\.com|GMAIL_API_' "$ROOT/deployments/production/email-relay/relay.py"; then
  fail "email relay still references removed Gmail OAuth transport"
fi
for active_file in \
  deployments/production/docker-compose.yml \
  deployments/production/.env.example \
  deployments/production/README.md \
  deployments/production/RELEASE-ACCEPTANCE.md \
  deployments/production/OBSERVABILITY.md \
  docs/16-monitoring.md; do
  if grep -Fq 'GMAIL_API_' "$ROOT/$active_file"; then
    fail "$active_file still references removed GMAIL_API_* configuration"
  fi
done
EMAIL_RELAY_TEST_OUT="$TMP/email-relay-test.out"
if ! PYTHONDONTWRITEBYTECODE=1 python3 "$ROOT/deployments/production/email-relay/test_relay.py" >"$EMAIL_RELAY_TEST_OUT" 2>&1; then
  printf '%s\n' "$EMAIL_RELAY_TEST_OUT" >&2
  fail "email relay unit tests failed"
fi

# Host ingress cutover contract: fake-docker/fake-systemd regression tests for
# the nginx <-> Compose proxy cutover (phase-1 failure leaves nginx serving,
# proxy failure restores nginx, success leaves Caddy owning 80/443, nginx is
# never started while Caddy owns the ports). No host or Docker access needed.
CUTOVER_TEST_OUT="$TMP/ingress-cutover-test.out"
if ! bash "$ROOT/scripts/deploy/test-ingress-cutover.sh" >"$CUTOVER_TEST_OUT" 2>&1; then
  printf '%s\n' "$CUTOVER_TEST_OUT" >&2
  fail "ingress cutover tests failed"
fi
FAILURE_DIAG_TEST_OUT="$TMP/failure-diagnostics-test.out"
if ! bash "$ROOT/scripts/deploy/test-deploy-failure-diagnostics.sh" >"$FAILURE_DIAG_TEST_OUT" 2>&1; then
  printf '%s\n' "$FAILURE_DIAG_TEST_OUT" >&2
  fail "deploy failure diagnostics tests failed"
fi
ROLLBACK_COMPAT_TEST_OUT="$TMP/rollback-compat-test.out"
if ! bash "$ROOT/scripts/deploy/test-rollback-compat.sh" >"$ROLLBACK_COMPAT_TEST_OUT" 2>&1; then
  printf '%s\n' "$ROLLBACK_COMPAT_TEST_OUT" >&2
  fail "rollback compatibility tests failed"
fi

# Compose syntax and rendered shape. Never print the rendered environment.
docker compose -f "$COMPOSE_FILE" --env-file "$ENV_FILE" config --quiet >/dev/null
# The Caddy legacy WAHA hostname is required with no default: rendering the
# manifest without it must fail closed.
MISSING_LEGACY_ENV="$TMP/missing-legacy-hostname.env"
grep -Ev '^WAHA_LEGACY_HOSTNAME=' "$ENV_FILE" > "$MISSING_LEGACY_ENV"
chmod 600 "$MISSING_LEGACY_ENV"
if docker compose -f "$COMPOSE_FILE" --env-file "$MISSING_LEGACY_ENV" config --quiet >/dev/null 2>&1; then
  fail "compose rendered without WAHA_LEGACY_HOSTNAME (must fail closed)"
fi
rm -f "$MISSING_LEGACY_ENV"
echo "PASS: compose render fails closed when WAHA_LEGACY_HOSTNAME is missing"
docker compose -f "$COMPOSE_FILE" --env-file "$ENV_FILE" config --format json > "$RENDERED"
docker compose -f "$COMPOSE_FILE" --profile bootstrap --profile recovery \
  --env-file "$ENV_FILE" config --format json > "$RENDERED_ALL"
RENDERED_R2="$TMP/compose-r2.json"
docker compose -f "$COMPOSE_FILE" -f "$R2_COMPOSE_FILE" --env-file "$R2_ENV_FILE" config --quiet >/dev/null
docker compose -f "$COMPOSE_FILE" -f "$R2_COMPOSE_FILE" --env-file "$R2_ENV_FILE" config --format json > "$RENDERED_R2"
docker compose -f "$COMPOSE_FILE" -f "$R2_COMPOSE_FILE" --profile bootstrap --profile recovery \
  --env-file "$R2_ENV_FILE" config --quiet >/dev/null
RENDERED_EMBEDDING_ENABLED="$TMP/compose-embedding-enabled.json"
docker compose -f "$COMPOSE_FILE" --env-file "$EMBEDDING_ENABLED_ENV" config --format json > "$RENDERED_EMBEDDING_ENABLED"
RENDERED_OCR="$TMP/compose-ocr.json"
docker compose -f "$COMPOSE_FILE" --profile ocr --env-file "$ENV_FILE" config --format json > "$RENDERED_OCR"
RENDERED_OCR_R2="$TMP/compose-ocr-r2.json"
docker compose -f "$COMPOSE_FILE" -f "$R2_COMPOSE_FILE" --profile ocr --env-file "$R2_ENV_FILE" config --format json > "$RENDERED_OCR_R2"
RENDERED_OCR_ENABLED="$TMP/compose-ocr-enabled.json"
docker compose -f "$COMPOSE_FILE" --profile ocr --env-file "$OCR_ENABLED_ENV" config --format json > "$RENDERED_OCR_ENABLED"

RENDERED_EMBEDDING_DEFAULT="$TMP/compose-embedding-default.json"
docker compose -f "$COMPOSE_FILE" --env-file "$EMBEDDING_DEFAULT_ENV" config --format json > "$RENDERED_EMBEDDING_DEFAULT"
jq -e '
  (.services.api.environment.KNOWLEDGE_EMBEDDING_ENABLED == "true") and
  (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_ENABLED == "true") and
  (.services.api.environment.KNOWLEDGE_EMBEDDING_EVAL_LIVE == "false") and
  (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_EVAL_LIVE == "false") and
  (.services.api.environment.VOYAGE_API_KEY == "dummy-voyage-key") and
  (.services.api.environment.VOYAGE_API_BASE_URL == "https://voyage.dummy.invalid/v1") and
  (.services.api.environment.NEURALWATT_API_KEY == "dummy-neuralwatt-key") and
  (.services.api.environment.NEURALWATT_API_BASE_URL == "https://neuralwatt.dummy.invalid/v1") and
  (.services["knowledge-embedding-worker"].environment.VOYAGE_API_KEY == "dummy-voyage-key") and
  (.services["knowledge-embedding-worker"].environment.VOYAGE_API_BASE_URL == "https://voyage.dummy.invalid/v1") and
  (.services["knowledge-embedding-worker"].environment.NEURALWATT_API_KEY == "dummy-neuralwatt-key") and
  (.services["knowledge-embedding-worker"].environment.NEURALWATT_API_BASE_URL == "https://neuralwatt.dummy.invalid/v1") and
  ([.services | to_entries[] |
    select(((.value.environment // {}) | has("VOYAGE_API_KEY")) or
           ((.value.environment // {}) | has("VOYAGE_API_BASE_URL")) or
           ((.value.environment // {}) | has("NEURALWATT_API_KEY")) or
           ((.value.environment // {}) | has("NEURALWATT_API_BASE_URL"))) | .key] | sort) ==
    ["api","knowledge-embedding-worker"]
' "$RENDERED_EMBEDDING_ENABLED" >/dev/null \
  || fail "explicit embedding activation render did not map only to api and knowledge-embedding-worker"
jq -e '
  (.services.api.environment.KNOWLEDGE_EMBEDDING_ENABLED == "false") and
  (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_ENABLED == "false") and
  (.services.api.environment.VOYAGE_API_KEY == "") and
  (.services.api.environment.VOYAGE_API_BASE_URL == "") and
  (.services.api.environment.NEURALWATT_API_KEY == "") and
  (.services.api.environment.NEURALWATT_API_BASE_URL == "") and
  (.services["knowledge-embedding-worker"].environment.VOYAGE_API_KEY == "") and
  (.services["knowledge-embedding-worker"].environment.VOYAGE_API_BASE_URL == "") and
  (.services["knowledge-embedding-worker"].environment.NEURALWATT_API_KEY == "") and
  (.services["knowledge-embedding-worker"].environment.NEURALWATT_API_BASE_URL == "") and
  (.services["knowledge-embedding-worker"].networks | keys | sort) == ["backend","egress"]
' "$RENDERED_EMBEDDING_DEFAULT" >/dev/null \
  || fail "default embedding render must stay false with empty provider values and worker egress"

for edge_config in "$RENDERED" "$RENDERED_R2" "$RENDERED_ALL"; do
  if ! assert_edge_network_contract "$edge_config"; then
    fail "edge network contract invalid: every edge service needs a unique static IPv4 in 172.30.0.0/24 with proxy at 172.30.0.2"
  fi
done

EDGE_NEG="$TMP/edge-negative.json"
check_bad_edge_case() {
  local name="$1" filter="$2"
  jq "$filter" "$RENDERED" > "$EDGE_NEG"
  if assert_edge_network_contract "$EDGE_NEG"; then
    fail "edge network contract accepted negative case: $name"
  fi
  echo "PASS: edge network contract rejected negative case: $name"
}
check_bad_edge_case "missing static IPv4 address" '.services["email-relay"].networks.edge = {}'
check_bad_edge_case "duplicate edge IPv4 address" '.services["email-relay"].networks.edge.ipv4_address = "172.30.0.2"'
check_bad_edge_case "out-of-subnet edge IPv4 address" '.services.web.networks.edge.ipv4_address = "172.30.1.6"'
check_bad_edge_case "wrong edge subnet" '.networks.edge.ipam.config[0].subnet = "172.31.0.0/24"'
check_bad_edge_case "missing edge subnet" 'del(.networks.edge.ipam.config)'
check_bad_edge_case "proxy not 172.30.0.2" '.services.proxy.networks.edge.ipv4_address = "172.30.0.9"'

# Reject a textfile bind target nested under the read-only /host root bind:
# Docker cannot create/activate a nested mount under a read-only host root and
# node-exporter fails container init with EROFS.
if jq -e '
  any(.services[]? | (.volumes // [])[] | select(type == "object");
    ((.target // "") | sub("/+$"; "")) as $target |
    (($target == "/host/textfile") or
      (($target | startswith("/host/")) and ($target | endswith("/textfile")))))
' "$RENDERED" >/dev/null; then
  fail "textfile bind target must not be nested under the read-only /host mount"
fi

# OCR worker shape contract (rendered with the opt-in `ocr` profile). Flag-off
# default renders keep this service out of the default service set; activation
# requires this profile contract plus OCR_WORKER_IMAGE.
ocr_profile_jq() {
  local rendered="$1" driver="$2"
  jq -e --arg driver "$driver" '
    (.services["knowledge-ocr-worker"] != null) and
    (.services["knowledge-ocr-worker"].profiles == ["ocr"]) and
    (.services["knowledge-ocr-worker"].image | startswith("dummy.invalid/ocr-worker@sha256:")) and
    (.services["knowledge-ocr-worker"].entrypoint == ["/app/knowledge-ocr-worker"]) and
    (.services["knowledge-ocr-worker"].read_only == true) and
    (.services["knowledge-ocr-worker"].cap_drop == ["ALL"]) and
    (.services["knowledge-ocr-worker"].security_opt == ["no-new-privileges:true"]) and
    ((.services["knowledge-ocr-worker"].tmpfs | join(" ")) | contains("noexec") and contains("nosuid") and contains("nodev")) and
    (.services["knowledge-ocr-worker"].environment.APP_ENV == "production") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_ENABLED == "false") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_PROVIDER == "neuralwatt") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_SERVICE_TIER == "flex-35") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_PAGE_TIMEOUT == "6m") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_JOB_TIMEOUT == "60m") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_BASE_URL == "https://api.neuralwatt.com") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_API_KEY == "") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_MODEL == "deepseek-v4.1-flash-flex") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_CONCURRENCY == "2") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_MAX_RESPONSE_BYTES == "8388608") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS == "4096") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES == "20971520") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_INPUT_USD_PER_MILLION == "0.15") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION == "0.015") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION == "0.60") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_ENERGY_USD_PER_KWH == "10.00") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_FLEX_MULTIPLIER == "0.65") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD == "10.00") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD == "0.01") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_COST_ALERT_USD == "8.00") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_WORKER_OWNER == "production-knowledge-ocr-worker") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_WORKER_LEASE == "60s") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT == "40s") and
    (.services["knowledge-ocr-worker"].environment.METRICS_ADDR == ":9090") and
    (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_STORAGE_DRIVER == $driver) and
    (.services["knowledge-ocr-worker"].environment | has("REDIS_URL") | not) and
    (.services["knowledge-ocr-worker"].networks | keys | sort) == ["backend","egress"] and
    (.services["knowledge-ocr-worker"].ports == null) and
    (.services["knowledge-ocr-worker"].healthcheck.test == ["CMD", "/app/knowledge-ocr-worker", "healthcheck"]) and
    (.services["knowledge-ocr-worker"].healthcheck.timeout == "10s") and
    (.services["knowledge-ocr-worker"].stop_grace_period == "40s") and
    (if $driver == "fs" then
      ([.services["knowledge-ocr-worker"].volumes[] | select(.target == "/var/lib/alulum/knowledge" and .source == "knowledgedata")] | length) == 1
     else
      (((.services["knowledge-ocr-worker"].volumes // []) | length) == 0) and
      (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_R2_ENDPOINT == "https://r2.dummy.invalid")
     end) and
    (.services.api.environment.KNOWLEDGE_OCR_ENABLED == "false") and
    (.services.api.environment.KNOWLEDGE_OCR_PROVIDER == "neuralwatt") and
    (.services.api.environment.KNOWLEDGE_OCR_SERVICE_TIER == "flex-35") and
    (.services.api.environment.KNOWLEDGE_OCR_PAGE_TIMEOUT == "6m") and
    (.services.api.environment.KNOWLEDGE_OCR_JOB_TIMEOUT == "60m") and
    ([.services | to_entries[] | select((.value.environment // {}) | has("KNOWLEDGE_OCR_ENABLED") or has("KNOWLEDGE_OCR_PROVIDER") or has("KNOWLEDGE_OCR_SERVICE_TIER") or has("KNOWLEDGE_OCR_PAGE_TIMEOUT") or has("KNOWLEDGE_OCR_JOB_TIMEOUT")) | .key] | sort) == ["api","knowledge-ocr-worker"] and
    ([.services | to_entries[] | select((.value.environment // {}) | has("KNOWLEDGE_OCR_API_KEY") or has("KNOWLEDGE_OCR_BASE_URL") or has("KNOWLEDGE_OCR_MODEL") or has("KNOWLEDGE_OCR_CONCURRENCY") or has("KNOWLEDGE_OCR_MAX_RESPONSE_BYTES") or has("KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS") or has("KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES") or has("KNOWLEDGE_OCR_INPUT_USD_PER_MILLION") or has("KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION") or has("KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION") or has("KNOWLEDGE_OCR_ENERGY_USD_PER_KWH") or has("KNOWLEDGE_OCR_FLEX_MULTIPLIER") or has("KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD") or has("KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD") or has("KNOWLEDGE_OCR_COST_ALERT_USD")) | .key] | sort) == ["knowledge-ocr-worker"] and
    (.services.api.environment | has("KNOWLEDGE_OCR_API_KEY") | not) and
    (.services.api.environment | has("KNOWLEDGE_OCR_BASE_URL") | not) and
    (.services.api.environment | has("KNOWLEDGE_OCR_MODEL") | not) and
    (.services.api.environment | has("KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD") | not)
  ' "$rendered" >/dev/null
}

# Renders the production Compose shape contract. Exits non-zero when the
# rendered config violates any invariant; negative-case tests call this
# directly so a rejected mutation is proven without aborting the validator.
compose_shape_jq() {
  local rendered="$1" driver="$2" expected_volumes="$3"
  jq -e --arg driver "$driver" --argjson expected_volumes "$expected_volumes" '
  (.services | keys | sort) == [
    "agent-runtime","alertmanager","api","auth-migrate","blackbox-exporter",
    "email-relay","knowledge-embedding-worker","knowledge-worker","migrate","node-exporter",
    "postgres","prometheus","proxy","redis","web","whatsapp-worker"
  ] and
  (.services | has("waha") | not) and
  ([.services | to_entries[] | select(.key != "proxy") |
    select(((.value.ports // []) | length) > 0)] | length) == 0 and
  (.services.proxy.ports | length) == 2 and
  ([.services.proxy.ports[] | "\(.published)->\(.target)"] | sort) ==
    ["443->443","80->80"] and
  (.networks.backend.internal == true) and
  (.networks.edge != null) and
  (.networks.edge.ipam.config[0].subnet == "172.30.0.0/24") and
  (.networks.egress != null) and
  ((.networks.egress.internal // false) == false) and
  ([.services | to_entries[] | select(.key != "proxy") |
    (.value.networks // {}) | has("edge")] | any) and
  (.services.proxy.networks.edge.ipv4_address == "172.30.0.2") and
  (.services.proxy.depends_on["email-relay"].condition == "service_healthy") and
  (.services["email-relay"].networks | keys) == ["edge"] and
  (.services["email-relay"].ports == null) and
  (.services["email-relay"].expose == ["8081"]) and
  (.services["email-relay"].read_only == true) and
  (.services["email-relay"].cap_drop == ["ALL"]) and
  (.services["email-relay"].security_opt == ["no-new-privileges:true"]) and
  (.services["email-relay"].environment.AUTH_EMAIL_WEBHOOK_SECRET == "dummy-auth-email-secret-1234567890") and
  (.services["email-relay"].environment.AUTH_EMAIL_FROM == "security@dummy.invalid") and
  (.services["email-relay"].environment.RESEND_API_KEY == "re_dummy-resend-api-key") and
  (.services["email-relay"].environment | has("SMTP_HOST") | not) and
  (.services["email-relay"].environment | has("SMTP_PASSWORD") | not) and
  (.services["email-relay"].environment | has("ALERT_SMTP_PASSWORD") | not) and
  ([.services[].environment // {} | keys[] | select(test("^GMAIL_API_"))] | length) == 0 and
  ([.services | to_entries[] | select(.key != "email-relay") |
    (.value.environment // {}) | keys[] | select(test("^(RESEND_API_KEY|GMAIL_API_)"))] | length) == 0 and
  (.services["email-relay"].environment.EMAIL_RELAY_MAX_CONNECTIONS == "64") and
  (.services["email-relay"].environment.EMAIL_RELAY_CONNECTION_TIMEOUT_SECONDS == "10") and
  ((.services["email-relay"].healthcheck.test | tostring) | contains("/healthz")) and
  (.services.postgres.networks | keys) == ["backend"] and
  (.services.api.networks | keys | sort) == ["backend","egress"] and
  (.services["knowledge-worker"].networks | keys | sort) == ["backend","egress"] and
  (.services["knowledge-embedding-worker"].networks | keys | sort) == ["backend","egress"] and
  (.services.api.networks.egress == null) and
  (.services["knowledge-worker"].networks.egress == null) and
  (.services["knowledge-embedding-worker"].networks.egress == null) and
  ([.services | to_entries[] | select(((.value.networks // {}) | has("egress"))) | .key] | sort) ==
    ["alertmanager","api","blackbox-exporter","knowledge-embedding-worker","knowledge-worker"] and
  ([.services | to_entries[] |
    select(((.value.networks // {}) | has("egress")) | not) |
    select(((.value.networks // {}) | has("edge")) | not) | .key] | sort) ==
    ["auth-migrate","migrate","node-exporter","postgres","prometheus","redis","whatsapp-worker"] and
  (all(.services[]; (.image | test("@sha256:[0-9a-f]{64}$")))) and
  (all(.services[]; (has("build") | not))) and
  ([.services | keys[]] | map(select(test("seed|harness"))) | length) == 0 and
   (.services.api.environment.APP_ENV == "production") and
   (.services.api.environment.AUTH_MODE == "jwt") and
   (.services.api.environment.AUTH_JWT_ALGORITHM == "EdDSA") and
   (.services.api.environment.AUTH_JWT_JWKS_URL == "http://web:3000/api/auth/jwks") and
   ((.services.api.depends_on | has("redis")) | not) and
   (.services.api.depends_on.postgres.condition == "service_healthy") and
   (.services.api.depends_on.migrate.condition == "service_completed_successfully") and
   (.services.api.depends_on["auth-migrate"].condition == "service_completed_successfully") and
   (.services.api.environment.REDIS_URL == "redis://redis:6379/0") and
   (.services.redis.healthcheck.test == ["CMD", "redis-cli", "ping"]) and
   ((.services.api.healthcheck.test | tostring) | contains("/health/ready")) and
   (.services.api.stop_grace_period == "20s") and
  (.services.api.environment.KNOWLEDGE_EMBEDDING_ENABLED == "false") and
  (.services.api.environment.KNOWLEDGE_EMBEDDING_EVAL_LIVE == "false") and
  (.services.api.environment.VOYAGE_API_KEY == "dummy-voyage-key") and
  (.services.api.environment.VOYAGE_API_BASE_URL == "https://voyage.dummy.invalid/v1") and
  (.services.api.environment.NEURALWATT_API_KEY == "dummy-neuralwatt-key") and
  (.services.api.environment.NEURALWATT_API_BASE_URL == "https://neuralwatt.dummy.invalid/v1") and
  (.services.api.environment | has("KNOWLEDGE_VERIFIER_ENABLED") | not) and
  (.services.api.environment.KNOWLEDGE_OCR_ENABLED == "false") and
  (.services.api.environment.KNOWLEDGE_OCR_PROVIDER == "neuralwatt") and
  (.services.api.environment.KNOWLEDGE_OCR_SERVICE_TIER == "flex-35") and
  (.services.api.environment.KNOWLEDGE_OCR_PAGE_TIMEOUT == "6m") and
  (.services.api.environment.KNOWLEDGE_OCR_JOB_TIMEOUT == "60m") and
  ([.services | to_entries[] | select((.value.environment // {}) | has("KNOWLEDGE_OCR_API_KEY") or has("KNOWLEDGE_OCR_BASE_URL") or has("KNOWLEDGE_OCR_MODEL") or has("KNOWLEDGE_OCR_CONCURRENCY") or has("KNOWLEDGE_OCR_MAX_RESPONSE_BYTES") or has("KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS") or has("KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES") or has("KNOWLEDGE_OCR_INPUT_USD_PER_MILLION") or has("KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION") or has("KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION") or has("KNOWLEDGE_OCR_ENERGY_USD_PER_KWH") or has("KNOWLEDGE_OCR_FLEX_MULTIPLIER") or has("KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD") or has("KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD") or has("KNOWLEDGE_OCR_COST_ALERT_USD")) | .key] | length) == 0 and
  ([.services | to_entries[] | select((.value.environment // {}) | has("KNOWLEDGE_OCR_ENABLED") or has("KNOWLEDGE_OCR_PROVIDER") or has("KNOWLEDGE_OCR_SERVICE_TIER") or has("KNOWLEDGE_OCR_PAGE_TIMEOUT") or has("KNOWLEDGE_OCR_JOB_TIMEOUT")) | .key] | sort) == ["api"] and
  (.services.api.environment | has("WAHA_API_KEY") | not) and
  (.services.api.environment | has("WAHA_CONTROL_TOKEN") | not) and
  (.services.api.environment | has("AUTH_DEV_BEARER_TOKEN") | not) and
  (.services.web.environment.NODE_ENV == "production") and
   (.services.web.environment.AUTH_TRUSTED_PROXIES != "") and
   (.services.web.environment.AUTH_INGRESS_SECRET != "") and
   ((.services.web.healthcheck.test | tostring) | contains("/api/health/live")) and
   (((.services.web.healthcheck.test | tostring) | contains("/api/health/ready")) | not) and
  (.services.web.environment | has("AUTH_E2E_TEST_MODE") | not) and
  (.services.web.environment | has("AUTH_EMAIL_TEST_CAPTURE_PATH") | not) and
  (.services.proxy.environment.CADDY_TRUSTED_PROXIES != "") and
  (.services.proxy.environment.AUTH_INGRESS_SECRET != "") and
  (.services.proxy.environment.WAHA_LEGACY_HOSTNAME == "waha.dummy.invalid") and
  (.services.proxy.environment | has("LEGACY_WAHA_CONTAINER") | not) and
  ([.services | to_entries[] | select(.key != "proxy") |
    (.value.environment // {}) | keys[] |
    select(test("^(WAHA_LEGACY_HOSTNAME|LEGACY_WAHA_CONTAINER)$"))] | length) == 0 and
  (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_ENABLED == "false") and
  (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_EVAL_LIVE == "false") and
  (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_PROVIDER_MAX_ATTEMPTS == "3") and
  (.services["knowledge-embedding-worker"].environment.VOYAGE_API_KEY == "dummy-voyage-key") and
  (.services["knowledge-embedding-worker"].environment.VOYAGE_API_BASE_URL == "https://voyage.dummy.invalid/v1") and
  (.services["knowledge-embedding-worker"].environment.NEURALWATT_API_KEY == "dummy-neuralwatt-key") and
  (.services["knowledge-embedding-worker"].environment.NEURALWATT_API_BASE_URL == "https://neuralwatt.dummy.invalid/v1") and
  (.services["knowledge-embedding-worker"].environment | has("KNOWLEDGE_VERIFIER_ENABLED") | not) and
   ((.services["knowledge-worker"].stop_grace_period == "60s") or (.services["knowledge-worker"].stop_grace_period == "1m0s")) and
   (.services["knowledge-worker"].healthcheck.test == ["CMD", "/app/knowledge-worker", "healthcheck"]) and
   (.services["knowledge-worker"].healthcheck.timeout == "10s") and
   (.services["knowledge-worker"].environment.KNOWLEDGE_WORKER_BATCH == "5") and
   (.services["knowledge-worker"].environment.KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT == "10s") and
   ((.services["knowledge-worker"].depends_on | has("redis")) | not) and
   (.services["knowledge-embedding-worker"].environment | has("REDIS_URL") | not) and
   (.services["knowledge-embedding-worker"].healthcheck.test == ["CMD", "/app/knowledge-embedding-worker", "healthcheck"]) and
   (.services["knowledge-embedding-worker"].healthcheck.timeout == "10s") and
   ((.services["knowledge-embedding-worker"].stop_grace_period == "170s") or (.services["knowledge-embedding-worker"].stop_grace_period == "2m50s")) and
   (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_BATCH == "16") and
   (.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_SHUTDOWN_TIMEOUT == "10s") and
   (.services["whatsapp-worker"].environment.WAHA_BASE_URL == "http://legacy-waha-internal:3000") and
   (.services["whatsapp-worker"].environment.WAHA_SESSION == "legacy-session-dummy") and
   (.services.api.environment.WAHA_SESSION == "legacy-session-dummy") and
   (.services.api.environment.WAHA_WEBHOOK_SECRET == "dummy-waha-webhook-secret-1234567890") and
   (.services["whatsapp-worker"].environment | has("WAHA_WEBHOOK_SECRET") | not) and
   (.services["whatsapp-worker"].healthcheck.test == ["CMD", "/app/whatsapp-worker", "healthcheck"]) and
   (.services["whatsapp-worker"].healthcheck.timeout == "5s") and
   (.services["whatsapp-worker"].stop_grace_period == "30s") and
   (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_SHUTDOWN_TIMEOUT == "25s") and
   (.services["whatsapp-worker"].environment.WAHA_HTTP_TIMEOUT == "10s") and
  (.services["whatsapp-worker"].environment.WHATSAPP_WORKER_BATCH == "5") and
  (.services["knowledge-worker"].environment.METRICS_ADDR == ":9090") and
  (.services["knowledge-embedding-worker"].environment.METRICS_ADDR == ":9090") and
  (.services["whatsapp-worker"].environment.METRICS_ADDR == ":9090") and
  (.services.api.environment.HTTP_ADDR == ":8080") and
  (.services.prometheus.networks | keys) == ["backend"] and
  (.services.alertmanager.networks | keys | sort) == ["backend","egress"] and
  (.services["node-exporter"].networks | keys) == ["backend"] and
  (.services["blackbox-exporter"].networks | keys | sort) == ["backend","egress"] and
  (.services.prometheus.ports == null) and
  (.services.alertmanager.ports == null) and
  (.services["node-exporter"].ports == null) and
  (.services["blackbox-exporter"].ports == null) and
  (.services.prometheus.expose == ["9090"]) and
  (.services.alertmanager.expose == ["9093"]) and
  (.services["node-exporter"].expose == ["9100"]) and
  (.services["blackbox-exporter"].expose == ["9115"]) and
  (all(.services.prometheus, .services.alertmanager, .services["node-exporter"], .services["blackbox-exporter"]; .logging.driver == "json-file" and .logging.options."max-size" == "10m" and .logging.options."max-file" == "5")) and
  (.services.prometheus.volumes | length) == 3 and
  (.services.alertmanager.volumes | length) == 2 and
  (.services["node-exporter"].volumes | length) == 4 and
  (.services["blackbox-exporter"].volumes | length) == 2 and
  (all(.services.prometheus.volumes[]; .read_only == true and (.target | IN("/etc/prometheus/prometheus.yml", "/etc/prometheus/alerts.yml", "/etc/prometheus/render-template.sh")))) and
  (all(.services.alertmanager.volumes[]; .read_only == true)) and
  (all(.services["blackbox-exporter"].volumes[]; .read_only == true)) and
  (.services["node-exporter"].pid == "host") and
  ((.services["node-exporter"].command | join(" ")) | contains("--collector.textfile.directory=/textfile")) and
  (.services["node-exporter"].volumes | map(.target) | sort) == ["/host","/host/proc","/host/sys","/textfile"] and
  (all(.services["node-exporter"].volumes[]; .read_only == true)) and
  (any(.services["node-exporter"].volumes[]; .target == "/textfile" and .read_only == true and (.source | endswith("/deployments/production/observability/textfile")))) and
  (.services.alertmanager.environment.ALERT_ONCALL_NAME == "owner-oncall-dummy") and
  (.services.alertmanager.environment.ALERT_SMTP_HOST == "smtp.gmail.com") and
  (.services.alertmanager.environment.ALERT_SMTP_PORT == "587") and
  (.services.alertmanager.environment.ALERT_SMTP_FROM == "alerts@dummy.invalid") and
  (.services.alertmanager.environment.ALERT_SMTP_TO == "oncall@dummy.invalid") and
  (.services.alertmanager.environment.ALERT_SMTP_USERNAME == "dummy-user") and
  (.services.alertmanager.environment.ALERT_SMTP_PASSWORD == "dummy-pass-not-real") and
  (.services.alertmanager.environment.ALERT_SMTP_REQUIRE_TLS == "true") and
  ((.services.prometheus.entrypoint | join(" ")) | contains("render-template.sh")) and
  ((.services.prometheus.command | join(" ")) | contains("/tmp/prometheus.yml")) and
  ((.services.prometheus.command | join(" ")) | contains("__AGENT_GO_INTERNAL_TOKEN__")) and
  ((.services.prometheus.command | join(" ")) | contains("__AGENT_RUNTIME_SERVICE_TOKEN__")) and
  (.services.prometheus.environment.AGENT_GO_INTERNAL_TOKEN == "dummy-go-internal") and
  (.services.prometheus.environment.AGENT_RUNTIME_SERVICE_TOKEN == "dummy-runtime-service") and
  (.services.prometheus.environment | has("WAHA_API_KEY") | not) and
  ((.services.alertmanager.entrypoint | join(" ")) | contains("render-template.sh")) and
  ((.services.alertmanager.command | join(" ")) | contains("__ALERT_ONCALL_NAME__")) and
  ((.services.alertmanager.command | join(" ")) | contains("__ALERT_SMTP_HOST__")) and
  ((.services.alertmanager.command | join(" ")) | contains("__ALERT_SMTP_PORT__")) and
  ((.services.alertmanager.command | join(" ")) | contains("__ALERT_SMTP_FROM__")) and
  ((.services.alertmanager.command | join(" ")) | contains("__ALERT_SMTP_TO__")) and
  ((.services.alertmanager.command | join(" ")) | contains("__ALERT_SMTP_USERNAME__")) and
  ((.services.alertmanager.command | join(" ")) | contains("__ALERT_SMTP_PASSWORD__")) and
  ((.services.alertmanager.command | join(" ")) | contains("__ALERT_SMTP_REQUIRE_TLS__")) and
  ((.services["blackbox-exporter"].entrypoint | join(" ")) | contains("render-template.sh")) and
  ((.services["blackbox-exporter"].command | join(" ")) | contains("__PRODUCTION_HOSTNAME__")) and
  ((.services["blackbox-exporter"].command | join(" ")) | contains("PRODUCTION_HOSTNAME")) and
  (.services["blackbox-exporter"].environment.PRODUCTION_HOSTNAME == "app.dummy.invalid") and
  ((.services["blackbox-exporter"].extra_hosts | join(" ")) | test("proxy[:=]host-gateway")) and
  (.volumes | keys | sort) == $expected_volumes and
  (.services.api.environment.KNOWLEDGE_STORAGE_DRIVER == $driver) and
  (.services["knowledge-worker"].environment.KNOWLEDGE_STORAGE_DRIVER == $driver) and
  ([.services | to_entries[] | select(.key != "api" and .key != "knowledge-worker") |
    (.value.environment // {}) | keys[] | select(test("^KNOWLEDGE_R2_|^KNOWLEDGE_STORAGE_DRIVER$"))] | length) == 0 and
  (if $driver == "fs" then
    ([.services.api.volumes[] | select(.target == "/var/lib/alulum/knowledge" and .source == "knowledgedata")] | length) == 1 and
    ([.services["knowledge-worker"].volumes[] | select(.target == "/var/lib/alulum/knowledge" and .source == "knowledgedata")] | length) == 1
   elif $driver == "r2" then
    ([.services[] | (.volumes // [])[] |
      select((.source // "") == "knowledgedata" or (.target // "") == "/var/lib/alulum/knowledge")] | length) == 0 and
    (.services.api.environment.KNOWLEDGE_R2_ENDPOINT == "https://r2.dummy.invalid") and
    (.services.api.environment.KNOWLEDGE_R2_BUCKET == "dummy-knowledge-bucket") and
    (.services.api.environment.KNOWLEDGE_R2_PREFIX == "production/knowledge") and
    (.services.api.environment.KNOWLEDGE_R2_REGION == "auto") and
    (.services.api.environment.KNOWLEDGE_R2_ACCESS_KEY_ID == "dummy-r2-access-key") and
    (.services.api.environment.KNOWLEDGE_R2_SECRET_ACCESS_KEY == "dummy-r2-secret-key") and
    (.services["knowledge-worker"].environment.KNOWLEDGE_R2_ENDPOINT == "https://r2.dummy.invalid") and
    (.services["knowledge-worker"].environment.KNOWLEDGE_R2_BUCKET == "dummy-knowledge-bucket") and
    (.services["knowledge-worker"].environment.KNOWLEDGE_R2_PREFIX == "production/knowledge") and
    (.services["knowledge-worker"].environment.KNOWLEDGE_R2_REGION == "auto") and
    (.services["knowledge-worker"].environment.KNOWLEDGE_R2_ACCESS_KEY_ID == "dummy-r2-access-key") and
    (.services["knowledge-worker"].environment.KNOWLEDGE_R2_SECRET_ACCESS_KEY == "dummy-r2-secret-key")
   else false end) and
   (.services["agent-runtime"].environment.AGENT_REQUIRE_PERSISTENT_STORAGE == "true") and
   (.services["agent-runtime"].environment.AGENT_ENVIRONMENT == "production") and
   ((.services["agent-runtime"].healthcheck.test | tostring) | contains("/health/ready")) and
   ((.services["agent-runtime"].environment | has("AGENT_CONTRACTS_DIR")) | not) and
  ([.services | to_entries[] |
    select(((.value.environment // {}) | has("VOYAGE_API_KEY")) or
           ((.value.environment // {}) | has("VOYAGE_API_BASE_URL")) or
           ((.value.environment // {}) | has("NEURALWATT_API_KEY")) or
           ((.value.environment // {}) | has("NEURALWATT_API_BASE_URL"))) | .key] | sort) ==
    ["api","knowledge-embedding-worker"] and
  ([.services[] | (.environment // {}) | keys[]] |
    map(select(test("^(AUTH_E2E_|AUTH_EMAIL_TEST_CAPTURE_PATH$|AUTH_RECOVERY_TEST_TRACE_PATH$|LOCAL_SEED_|AUTH_DEV_BEARER_TOKEN$|AUTH_DEV_USER_ID$|KNOWLEDGE_A38$|WAHA_CONTROL_TOKEN$|KNOWLEDGE_VERIFIER_|KNOWLEDGE_EMBEDDING_EVAL_ADMIN_DATABASE_URL$)"))) |
    length) == 0
' "$rendered" >/dev/null
}

assert_compose_shape() {
  local rendered="$1" driver="$2" expected_volumes="$3" label="$4"
  compose_shape_jq "$rendered" "$driver" "$expected_volumes" || fail "$label"
}

FS_VOLUMES='["agentdata","caddy_config","caddy_data","knowledgedata","pgdata","redisdata"]'
R2_VOLUMES='["agentdata","caddy_config","caddy_data","pgdata","redisdata"]'
assert_compose_shape "$RENDERED" fs "$FS_VOLUMES" \
  "rendered production Compose shape assertions failed"
assert_compose_shape "$RENDERED_R2" r2 "$R2_VOLUMES" \
  "rendered R2 production Compose shape assertions failed"
ocr_profile_jq "$RENDERED_OCR" fs || fail "rendered OCR profile (fs) shape assertions failed"
ocr_profile_jq "$RENDERED_OCR_R2" r2 || fail "rendered OCR profile (R2) shape assertions failed"

jq -e '
  (.services.api.environment.KNOWLEDGE_OCR_ENABLED == "true") and
  (.services.api.environment.KNOWLEDGE_OCR_PROVIDER == "neuralwatt") and
  (.services.api.environment.KNOWLEDGE_OCR_SERVICE_TIER == "flex-35") and
  (.services.api.environment.KNOWLEDGE_OCR_PAGE_TIMEOUT == "6m") and
  (.services.api.environment.KNOWLEDGE_OCR_JOB_TIMEOUT == "60m") and
  (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_ENABLED == "true") and
  (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_PROVIDER == "neuralwatt") and
  (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_SERVICE_TIER == "flex-35") and
  (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_PAGE_TIMEOUT == "6m") and
  (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_JOB_TIMEOUT == "60m") and
  (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_API_KEY == "dummy-neuralwatt-key") and
  (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_BASE_URL == "https://api.neuralwatt.com") and
  (.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_ENERGY_USD_PER_KWH == "10.00") and
  (.services.api.environment | has("KNOWLEDGE_OCR_API_KEY") | not) and
  (.services.api.environment | has("KNOWLEDGE_OCR_BASE_URL") | not) and
  (.services.api.environment | has("KNOWLEDGE_OCR_MODEL") | not) and
  (.services.api.environment | has("KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD") | not) and
  ([.services | to_entries[] | select((.value.environment // {}) | has("KNOWLEDGE_OCR_ENABLED") or has("KNOWLEDGE_OCR_PROVIDER") or has("KNOWLEDGE_OCR_SERVICE_TIER") or has("KNOWLEDGE_OCR_PAGE_TIMEOUT") or has("KNOWLEDGE_OCR_JOB_TIMEOUT")) | .key] | sort) == ["api","knowledge-ocr-worker"] and
  ([.services | to_entries[] | select((.value.environment // {}) | has("KNOWLEDGE_OCR_API_KEY") or has("KNOWLEDGE_OCR_BASE_URL") or has("KNOWLEDGE_OCR_MODEL") or has("KNOWLEDGE_OCR_CONCURRENCY") or has("KNOWLEDGE_OCR_MAX_RESPONSE_BYTES") or has("KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS") or has("KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES") or has("KNOWLEDGE_OCR_INPUT_USD_PER_MILLION") or has("KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION") or has("KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION") or has("KNOWLEDGE_OCR_ENERGY_USD_PER_KWH") or has("KNOWLEDGE_OCR_FLEX_MULTIPLIER") or has("KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD") or has("KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD") or has("KNOWLEDGE_OCR_COST_ALERT_USD")) | .key] | sort) == ["knowledge-ocr-worker"]
' "$RENDERED_OCR_ENABLED" >/dev/null \
  || fail "explicit OCR activation render did not map shared policy to API/OCR worker and worker-only config/secrets to OCR worker only"

check_bad_ocr_profile_case() {
  local name="$1" expr="$2" bad="$TMP/bad-ocr-profile-${name}.json"
  jq "$expr" "$RENDERED_OCR" > "$bad"
  if ocr_profile_jq "$bad" fs; then
    fail "invalid OCR profile shape accepted: $name"
  fi
}
check_bad_ocr_profile_case "profile removed" 'del(.services["knowledge-ocr-worker"].profiles)'
check_bad_ocr_profile_case "image falls back to API" '.services["knowledge-ocr-worker"].image = .services.api.image'
check_bad_ocr_profile_case "read_only disabled" '.services["knowledge-ocr-worker"].read_only = false'
check_bad_ocr_profile_case "cap_drop missing" 'del(.services["knowledge-ocr-worker"].cap_drop)'
check_bad_ocr_profile_case "security_opt missing" '.services["knowledge-ocr-worker"].security_opt = []'
check_bad_ocr_profile_case "tmpfs options weakened" '.services["knowledge-ocr-worker"].tmpfs = []'
check_bad_ocr_profile_case "flag default true" '.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_ENABLED = "true"'
check_bad_ocr_profile_case "key leaked to API" '.services.api.environment.KNOWLEDGE_OCR_API_KEY = "dummy-neuralwatt-key"'
check_bad_ocr_profile_case "base URL leaked to web" '.services.web.environment.KNOWLEDGE_OCR_BASE_URL = "https://api.neuralwatt.com"'
check_bad_ocr_profile_case "model leaked to API" '.services.api.environment.KNOWLEDGE_OCR_MODEL = "deepseek-v4.1-flash-flex"'
check_bad_ocr_profile_case "cost cap leaked to API" '.services.api.environment.KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD = "10.00"'
check_bad_ocr_profile_case "energy rate altered in default" '.services["knowledge-ocr-worker"].environment.KNOWLEDGE_OCR_ENERGY_USD_PER_KWH = "0.12"'
check_bad_ocr_profile_case "API provider policy mismatch" '.services.api.environment.KNOWLEDGE_OCR_PROVIDER = "deepseek"'
check_bad_ocr_profile_case "API tier policy mismatch" '.services.api.environment.KNOWLEDGE_OCR_SERVICE_TIER = "flex-10"'
check_bad_ocr_profile_case "API page timeout policy mismatch" '.services.api.environment.KNOWLEDGE_OCR_PAGE_TIMEOUT = "30s"'
check_bad_ocr_profile_case "egress removed" 'del(.services["knowledge-ocr-worker"].networks.egress)'
check_bad_ocr_profile_case "backend removed" 'del(.services["knowledge-ocr-worker"].networks.backend)'
check_bad_ocr_profile_case "shutdown timeout weakened" '.services["knowledge-ocr-worker"].environment.KNOWLEDGE_WORKER_SHUTDOWN_TIMEOUT = "10s"'
check_bad_ocr_profile_case "fs volume removed" '.services["knowledge-ocr-worker"].volumes = []'

# Network shape negative cases: api and knowledge-worker must keep backend for
# internal dependencies and join the non-internal egress bridge for R2; no
# other service may silently gain egress or edge membership.
NET_NEG="$TMP/network-negative.json"
check_bad_network_case() {
  local name="$1" filter="$2"
  jq "$filter" "$RENDERED_R2" > "$NET_NEG"
  if compose_shape_jq "$NET_NEG" r2 "$R2_VOLUMES"; then
    fail "network shape contract accepted negative case: $name"
  fi
  echo "PASS: network shape contract rejected negative case: $name"
}
check_bad_network_case "api missing egress network" 'del(.services.api.networks.egress)'
check_bad_network_case "knowledge-worker missing egress network" 'del(.services["knowledge-worker"].networks.egress)'
check_bad_network_case "embedding-worker missing egress network" 'del(.services["knowledge-embedding-worker"].networks.egress)'
check_bad_network_case "api missing backend network" 'del(.services.api.networks.backend)'
check_bad_network_case "knowledge-worker missing backend network" 'del(.services["knowledge-worker"].networks.backend)'
check_bad_network_case "embedding-worker missing backend network" 'del(.services["knowledge-embedding-worker"].networks.backend)'
check_bad_network_case "api switched to edge" '.services.api.networks = {"backend": null, "edge": {"ipv4_address": "172.30.0.9"}}'
check_bad_network_case "unexpected postgres egress membership" '.services.postgres.networks = {"backend": null, "egress": null}'
check_bad_network_case "embedding-worker switched to edge" '.services["knowledge-embedding-worker"].networks = {"backend": null, "edge": null}'
check_bad_network_case "unexpected web egress membership" '.services.web.networks = {"edge": {"ipv4_address": "172.30.0.6"}, "backend": null, "egress": null}'
check_bad_network_case "egress network made internal" '.networks.egress.internal = true'

# Legacy WAHA preservation shape negative cases: the legacy hostname env is
# proxy-only and must remain present in the rendered proxy environment.
COMPOSE_NEG="$TMP/compose-negative.json"
check_bad_compose_case() {
  local name="$1" filter="$2"
  jq "$filter" "$RENDERED" > "$COMPOSE_NEG"
  if compose_shape_jq "$COMPOSE_NEG" fs "$FS_VOLUMES"; then
    fail "compose shape contract accepted negative case: $name"
  fi
  echo "PASS: compose shape contract rejected negative case: $name"
}
check_bad_compose_case "api embedding flag default changed" '.services.api.environment.KNOWLEDGE_EMBEDDING_ENABLED = "true"'
check_bad_compose_case "worker embedding flag default changed" '.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_ENABLED = "true"'
check_bad_compose_case "api evaluation live enabled" '.services.api.environment.KNOWLEDGE_EMBEDDING_EVAL_LIVE = "true"'
check_bad_compose_case "worker evaluation live enabled" '.services["knowledge-embedding-worker"].environment.KNOWLEDGE_EMBEDDING_EVAL_LIVE = "true"'
check_bad_compose_case "provider key leaked into web" '.services.web.environment.VOYAGE_API_KEY = "leaked"'
check_bad_compose_case "provider URL leaked into knowledge-worker" '.services["knowledge-worker"].environment.NEURALWATT_API_BASE_URL = "https://leak.invalid/v1"'
check_bad_compose_case "provider key leaked into whatsapp-worker" '.services["whatsapp-worker"].environment.NEURALWATT_API_KEY = "leaked"'
check_bad_compose_case "verifier flag added to api" '.services.api.environment.KNOWLEDGE_VERIFIER_ENABLED = "true"'
check_bad_compose_case "proxy missing legacy WAHA hostname" 'del(.services.proxy.environment.WAHA_LEGACY_HOSTNAME)'
check_bad_compose_case "legacy hostname leaked into web env" '.services.web.environment.WAHA_LEGACY_HOSTNAME = "waha.dummy.invalid"'
check_bad_compose_case "legacy container name leaked into proxy env" '.services.proxy.environment.LEGACY_WAHA_CONTAINER = "waha"'
check_bad_compose_case "worker points at retired Compose WAHA" '.services["whatsapp-worker"].environment.WAHA_BASE_URL = "http://waha:3000"'
check_bad_compose_case "worker uses edge alias instead of internal alias" '.services["whatsapp-worker"].environment.WAHA_BASE_URL = "http://legacy-waha:3000"'
check_bad_compose_case "worker missing WAHA_SESSION" 'del(.services["whatsapp-worker"].environment.WAHA_SESSION)'
check_bad_compose_case "api inherits WAHA_API_KEY" '.services.api.environment.WAHA_API_KEY = "leaked"'
check_bad_compose_case "worker receives WAHA_WEBHOOK_SECRET" '.services["whatsapp-worker"].environment.WAHA_WEBHOOK_SECRET = "leaked"'

jq -e '
  (.services | keys | sort) == [
    "agent-runtime","alertmanager","api","auth-migrate","blackbox-exporter",
    "bootstrap","email-relay","knowledge-embedding-worker","knowledge-worker","migrate",
    "node-exporter","postgres","prometheus","proxy","recovery","redis","web",
    "whatsapp-worker"
  ] and
  (.services.bootstrap.profiles == ["bootstrap"]) and
  (.services.bootstrap.command == ["npm","run","auth:bootstrap"]) and
  (.services.recovery.profiles == ["recovery"]) and
  (.services.recovery.command == ["npm","run","auth:recover-super-admin"]) and
  (.services.bootstrap.environment | has("AUTH_BOOTSTRAP_TOKEN_EXPECTED")) and
  (.services.bootstrap.environment | has("AUTH_BOOTSTRAP_OPERATION_ID")) and
  (.services.recovery.environment | has("AUTH_RECOVERY_TOKEN_EXPECTED")) and
  (.services.recovery.environment | has("AUTH_RECOVERY_OPERATION_ID")) and
  (all(.services[]; (.image | test("@sha256:[0-9a-f]{64}$")))) and
  (.networks.egress != null) and
  ((.networks.egress.internal // false) == false) and
  ([.services | to_entries[] | select(((.value.networks // {}) | has("egress"))) | .key] | sort) ==
    ["alertmanager","api","blackbox-exporter","knowledge-embedding-worker","knowledge-worker"] and
  (.services.api.networks | keys | sort) == ["backend","egress"] and
  (.services["knowledge-worker"].networks | keys | sort) == ["backend","egress"] and
  (.services["knowledge-embedding-worker"].networks | keys | sort) == ["backend","egress"] and
  ([.services | to_entries[] | select(.key != "proxy") |
    select(((.value.networks // {}) | has("edge")))] | any) and
  ([.services | to_entries[] | select(.key != "proxy") |
    select(((.value.ports // []) | length) > 0)] | length) == 0
 ' "$RENDERED_ALL" >/dev/null || fail "bootstrap/recovery profile assertions failed"

# Caddy proxy invariants.
for required in \
  'admin off' \
  'trusted_proxies static {$CADDY_TRUSTED_PROXIES}' \
  'https://{$PRODUCTION_HOSTNAME}' \
  'Strict-Transport-Security' \
  'X-Content-Type-Options' \
  'X-Frame-Options' \
  '@internal path /internal /internal/*' \
  'respond @internal 404' \
  'handle /_email/send' \
  'uri strip_prefix /_email' \
  'reverse_proxy email-relay:8081' \
  'reverse_proxy web:3000' \
  'header_up -X-Alulum-Ingress-Secret' \
  'header_up X-Alulum-Ingress-Secret {$AUTH_INGRESS_SECRET}' \
  'header_up -X-Alulum-Client-IP' \
  'header_up X-Alulum-Client-IP {client_ip}' \
  'https://{$WAHA_LEGACY_HOSTNAME}' \
  'reverse_proxy legacy-waha:3000' \
  'max_size 64MiB'; do
  grep -Fq -- "$required" "$CADDYFILE" || fail "Caddyfile is missing required directive: $required"
done
# The legacy WAHA upstream must use the unique edge alias (never the retired
# Compose `waha` service name), and the legacy site block must not receive the
# chat ingress secret or bypass WAHA auth.
if grep -Eq 'reverse_proxy[[:space:]]+waha:' "$CADDYFILE"; then
  fail "Caddyfile must reverse_proxy the unique legacy-waha alias, not waha"
fi
legacy_block="$(awk '/^https:\/\/\{\$WAHA_LEGACY_HOSTNAME\}/{inside=1; print; next} inside && /^}/{print; exit} inside{print}' "$CADDYFILE")"
[ -n "$legacy_block" ] || fail "Caddyfile is missing the legacy WAHA site block"
if grep -Fq 'AUTH_INGRESS_SECRET' <<<"$legacy_block"; then
  fail "legacy WAHA Caddy block must not inject the chat ingress secret"
fi
if grep -Eq 'WAHA_DASHBOARD|respond[[:space:]]+/dashboard' <<<"$legacy_block"; then
  fail "legacy WAHA Caddy block must not enable or special-case the WAHA dashboard"
fi

# Validate Caddy syntax with dummy values only (no network namespace needed).
if ! caddy_output="$(docker run --rm --network none --env-file "$ENV_FILE" \
  -v "$CADDYFILE:/etc/caddy/Caddyfile:ro" \
  "$CADDY_VALIDATOR_IMAGE" caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile 2>&1)"; then
  printf '%s\n' "$caddy_output" >&2
  fail "Caddyfile validation failed"
fi

for required in \
  'workflow_dispatch:' \
  'environment: production' \
  "if: github.ref == 'refs/heads/master'" \
  'RELEASE_CANDIDATE_SHA' \
  'validate_release_manifest' \
  'buildx build --push' \
  'deployments/production/docker-compose.r2.yml' \
  'deployments/production/email-relay/Dockerfile' \
  'EMAIL_RELAY_IMAGE' \
  'services/api/Dockerfile.ocr' \
  'OCR_WORKER_IMAGE' \
  'build_and_push OCR_WORKER_IMAGE ocr-worker services/api services/api/Dockerfile.ocr'; do
  grep -Fq -- "$required" "$RELEASE_WORKFLOW" || fail "production release workflow is missing: $required"
done
 if grep -Eq '^  (push|pull_request):' "$RELEASE_WORKFLOW"; then
   fail "production release workflow must be manual only (no push/pull_request triggers)"
 fi
 for required in \
   'deployments/production/observability/.' \
   'scripts/observability/.' \
   'scripts/deploy/cutover-legacy-waha.sh' \
   'scripts/deploy/snapshot-deployment-files.sh' \
   'observability/textfile' \
   'chmod 755 "$deploy_dir/observability/textfile"'; do
   grep -Fq -- "$required" "$RELEASE_WORKFLOW" || fail "production release workflow does not upload/install: $required"
 done
 snapshot_line="$(grep -n 'snapshot-deployment-files.sh.*DEPLOY_DIR\|snapshot-deployment-files.sh\|deployment_snapshot' "$RELEASE_WORKFLOW" | head -1 | cut -d: -f1)"
 upload_line="$(grep -n 'scp "${scp_opts\[@\]}" deployments/production/docker-compose.yml' "$RELEASE_WORKFLOW" | head -1 | cut -d: -f1)"
 [ -n "$snapshot_line" ] && [ -n "$upload_line" ] && [ "$snapshot_line" -lt "$upload_line" ] \
   || fail "production release workflow must snapshot active deployment files before candidate upload"
 for required in \
   'snapshot_deployment_files' \
   'verify_deployment_snapshot' \
   'restore_deployment_files' \
   'prepare_rollback_schema' \
   'rollback_release_with_files' \
   'knowledge_ingestion_jobs' \
   'ocr_jobs_present' \
   'query_rollback_ledger_rows' \
   'knowledge_ocr_cost_ledger' \
   'ledger_rows_present' \
   '-direction down -steps "$steps"' \
   '-direction verify' \
   'exec -T postgres sh -eu -c' \
   'PGPASSWORD="$POSTGRES_PASSWORD" exec psql' \
   'rollback_previous_image=unavailable'; do
   grep -Fq -- "$required" "$ROOT/scripts/deploy/production-common.sh" \
     || fail "rollback compatibility helper is missing: $required"
 done
 if grep -Fq -- 'run --rm -T --no-deps --entrypoint sh postgres' "$ROOT/scripts/deploy/production-common.sh"; then
   fail "rollback schema query must exec the running postgres container, not a serverless run container"
 fi
 grep -Fq -- 'verify_deployment_snapshot' "$ROOT/scripts/deploy/deploy-production.sh" \
   || fail "deploy-production.sh must verify the prior deployment snapshot before apply"
 grep -Fq -- 'rollback_release_with_files' "$ROOT/scripts/deploy/rollback-production.sh" \
   || fail "rollback-production.sh must restore deployment files through rollback_release_with_files"
 grep -Fq 'chmod 755 "$deploy_dir/observability/textfile"' \
   "$ROOT/scripts/deploy/production-common.sh" \
   || fail "production-common.sh does not set textfile directory mode 0755"
 for required in \
   'ingress_cutover_prepare' \
   'ingress_cutover_commit' \
   'ingress_cutover_restore' \
   'release_non_proxy_services' \
   'host_nginx_unit_present' \
   'host_ports_in_use' \
   'legacy_waha_preflight' \
   'legacy_waha_detach' \
   'legacy_waha_verify_session_wired' \
   'legacy_waha_backend_ensure' \
   'legacy_waha_backend_probes' \
   'legacy_waha_cutover_apply' \
   'legacy_waha_cutover_rollback' \
   'remove_unpaired_compose_waha' \
   'LEGACY_WAHA_ALIAS="legacy-waha"' \
   'LEGACY_WAHA_BACKEND_ALIAS="legacy-waha-internal"' \
   'LEGACY_WAHA_EDGE_IP="172.30.0.10"' \
   'LEGACY_WAHA_EDGE_SUBNET="172.30.0.0/24"' \
   'LEGACY_WAHA_EDGE_GATEWAY="172.30.0.1"' \
   'legacy_waha_valid_edge_address' \
   'docker network connect --alias "$LEGACY_WAHA_ALIAS" --ip "$LEGACY_WAHA_EDGE_IP"' \
   'docker network disconnect'; do
   grep -Fq -- "$required" "$ROOT/scripts/deploy/production-common.sh" \
     || fail "production-common.sh is missing host ingress cutover helper: $required"
 done
 legacy_waha_valid_edge_address "$LEGACY_WAHA_EDGE_IP" \
   || fail "legacy WAHA edge address is not a valid unreserved edge address: $LEGACY_WAHA_EDGE_IP"
 for bad_legacy_ip in 172.30.0.0 172.30.0.1 172.30.0.2 172.30.0.3 172.30.0.4 \
   172.30.0.5 172.30.0.6 172.30.0.255 172.30.1.10 172.31.0.10; do
   if legacy_waha_valid_edge_address "$bad_legacy_ip"; then
     fail "legacy WAHA edge address validator accepted reserved/invalid address: $bad_legacy_ip"
   fi
 done
 echo "PASS: legacy WAHA explicit edge address validated (172.30.0.10 outside gateway/.2-.6, within 172.30.0.0/24)"
 for script in deploy-production.sh rollback-production.sh; do
   grep -Fq 'ingress_cutover_restore' "$ROOT/scripts/deploy/$script" \
     || fail "$script is missing the ingress cutover EXIT trap restore"
   grep -Fq 'legacy_waha_detach' "$ROOT/scripts/deploy/$script" \
     || fail "$script is missing the legacy WAHA cleanup trap"
 done
 grep -Fq 'chmod 644 "$tmp"' \
   "$ROOT/scripts/observability/backup-metrics-lib.sh" \
   || fail "backup metrics library does not make final metrics readable (0644)"
 if grep -Eq '^  (push|pull_request):' "$RELEASE_WORKFLOW"; then
   fail "production release workflow must remain manual only"
 fi

# Render owner templates with dummy values into container-only paths and
# validate every observability config using pinned local images (no network).
OBS_TMP="$TMP/observability"
install -d -m 700 "$OBS_TMP"
cp "$OBS_DIR/alerts.yml" "$OBS_TMP/"
env AGENT_GO_INTERNAL_TOKEN=dummy-go-internal \
  AGENT_RUNTIME_SERVICE_TOKEN=dummy-runtime-service \
  sh "$OBS_DIR/render-template.sh" \
  "$OBS_DIR/prometheus.yml" "$OBS_TMP/prometheus.yml" \
  __AGENT_GO_INTERNAL_TOKEN__ AGENT_GO_INTERNAL_TOKEN \
  __AGENT_RUNTIME_SERVICE_TOKEN__ AGENT_RUNTIME_SERVICE_TOKEN -- /bin/true
env ALERT_ONCALL_NAME=owner-oncall-dummy \
  ALERT_SMTP_HOST=smtp.gmail.com \
  ALERT_SMTP_PORT=587 \
  ALERT_SMTP_FROM=alerts@dummy.invalid \
  ALERT_SMTP_TO=oncall@dummy.invalid \
  ALERT_SMTP_USERNAME=dummy-user \
  ALERT_SMTP_PASSWORD=dummy-pass-not-real \
  ALERT_SMTP_REQUIRE_TLS=true \
  sh "$OBS_DIR/render-template.sh" \
  "$OBS_DIR/alertmanager.yml.tmpl" "$OBS_TMP/alertmanager.yml" \
  __ALERT_ONCALL_NAME__ ALERT_ONCALL_NAME \
  __ALERT_SMTP_HOST__ ALERT_SMTP_HOST \
  __ALERT_SMTP_PORT__ ALERT_SMTP_PORT \
  __ALERT_SMTP_FROM__ ALERT_SMTP_FROM \
  __ALERT_SMTP_TO__ ALERT_SMTP_TO \
  __ALERT_SMTP_USERNAME__ ALERT_SMTP_USERNAME \
  __ALERT_SMTP_PASSWORD__ ALERT_SMTP_PASSWORD \
  __ALERT_SMTP_REQUIRE_TLS__ ALERT_SMTP_REQUIRE_TLS -- /bin/true
 env PRODUCTION_HOSTNAME=app.dummy.invalid \
   sh "$OBS_DIR/render-template.sh" \
   "$OBS_DIR/blackbox.yml.tmpl" "$OBS_TMP/blackbox.yml" \
   __PRODUCTION_HOSTNAME__ PRODUCTION_HOSTNAME -- /bin/true
 # Validation-only rendered files contain dummy values; the container validator
 # images run unprivileged, so make the temporary read-only mount readable.
 chmod 755 "$OBS_TMP"
cp "$OBS_DIR/alerts.test.yml" "$OBS_TMP/alerts.test.yml"
chmod 644 "$OBS_TMP/prometheus.yml" "$OBS_TMP/alerts.yml" "$OBS_TMP/alertmanager.yml" "$OBS_TMP/blackbox.yml" "$OBS_TMP/alerts.test.yml"
 if grep -Eq "__[A-Z0-9_]+__" "$OBS_TMP/prometheus.yml"; then
  fail "rendered Prometheus config still contains placeholders"
fi
job_block() {
  awk -v job="$1" '
    $0 == "  - job_name: " job {inside=1; print; next}
    inside && /^  - job_name: / {exit}
    inside {print}
  ' "$2"
}
api_block="$(job_block api_metrics "$OBS_TMP/prometheus.yml")"
grep -Fq "authorization:" <<<"$api_block" || fail "api_metrics scrape missing authorization"
grep -Fq 'credentials: "dummy-go-internal"' <<<"$api_block" || fail "api_metrics scrape missing AGENT_GO_INTERNAL_TOKEN"
runtime_block="$(job_block agent_runtime_metrics "$OBS_TMP/prometheus.yml")"
grep -Fq "authorization:" <<<"$runtime_block" || fail "agent_runtime_metrics scrape missing authorization"
grep -Fq 'credentials: "dummy-runtime-service"' <<<"$runtime_block" || fail "agent_runtime_metrics scrape missing AGENT_RUNTIME_SERVICE_TOKEN"
 for worker_job in knowledge_worker_metrics embedding_worker_metrics knowledge_ocr_worker_metrics whatsapp_worker_metrics; do
  worker_block="$(job_block "$worker_job" "$OBS_TMP/prometheus.yml")"
  [ -n "$worker_block" ] || fail "$worker_job scrape block is missing"
  if grep -Fq "authorization:" <<<"$worker_block"; then
    fail "$worker_job scrape must remain unauthenticated"
  fi
done
grep -Fq -- 'targets:' <<<"$(job_block knowledge_ocr_worker_metrics "$OBS_TMP/prometheus.yml")" \
  || fail "knowledge_ocr_worker_metrics scrape target is missing"
grep -Fq -- 'knowledge-ocr-worker:9090' <<<"$(job_block knowledge_ocr_worker_metrics "$OBS_TMP/prometheus.yml")" \
  || fail "knowledge_ocr_worker_metrics scrape must target knowledge-ocr-worker:9090"
for required in \
  'alert: AlulumKnowledgeOcrWorkerTargetDown' \
  'up{job="knowledge_ocr_worker_metrics"} == 0 and on() alulum_knowledge_ocr_enabled == 1' \
  'alert: AlulumKnowledgeOcrWorkerLoopStalled' \
  'worker="knowledge-ocr-worker"' \
  'alert: AlulumKnowledgeOcrQueueAgeHigh' \
  'alulum_knowledge_ocr_queue_age_seconds > 600' \
  'alert: AlulumKnowledgeOcrJobFailures' \
  'alulum_knowledge_ocr_jobs_total{result="failed"}' \
  'alert: AlulumKnowledgeOcrProviderErrors' \
  'alulum_knowledge_ocr_requests_total{result=~"timeout|rate_limited|auth|upstream|invalid|blocked|tier_mismatch|cost_limit"}' \
  'alert: AlulumKnowledgeOcrTierMismatch' \
  'alulum_knowledge_ocr_tier_mismatch_total' \
  'alert: AlulumKnowledgeOcrCostCapReached' \
  'alulum_knowledge_ocr_cost_cap_exceeded' \
  'alert: AlulumKnowledgeOcrEstimatedCostHigh' \
  'alulum_knowledge_ocr_estimated_cost_usd_total' \
  'alert: AlulumKnowledgeOcrUncertainBilling' \
  'alulum_knowledge_ocr_uncertain_cost_usd' \
  'metadata-only'; do
  grep -Fq -- "$required" "$OBS_DIR/alerts.yml" \
    || fail "OCR metadata-only alert/observability contract missing: $required"
done
if ! prom_output="$(docker run --rm --network none \
   -v "$OBS_TMP:/etc/prometheus:ro" --entrypoint /bin/promtool "$PROM_VALIDATOR_IMAGE" \
   check config /etc/prometheus/prometheus.yml 2>&1)"; then
   printf '%s\n' "$prom_output" >&2
   fail "Prometheus config/rules validation failed"
 fi
 if ! docker run --rm --network none -v "$OBS_TMP:/etc/prometheus:ro" \
   --entrypoint /bin/promtool "$PROM_VALIDATOR_IMAGE" \
   check rules /etc/prometheus/alerts.yml >/dev/null 2>&1; then
  fail "Prometheus alert rules validation failed"
fi
 if ! docker run --rm --network none -v "$OBS_TMP:/etc/prometheus:ro" \
   --entrypoint /bin/promtool "$PROM_VALIDATOR_IMAGE" \
   test rules /etc/prometheus/alerts.test.yml >/dev/null 2>&1; then
  fail "Prometheus alert rule tests failed"
fi
 if ! docker run --rm --network none -v "$OBS_TMP:/config:ro" \
   --entrypoint /bin/amtool "$ALERTMANAGER_VALIDATOR_IMAGE" \
   check-config /config/alertmanager.yml >/dev/null 2>&1; then
   fail "Alertmanager config validation failed"
 fi
if ! docker run --rm --network none -v "$OBS_TMP:/config:ro" \
  --entrypoint /bin/blackbox_exporter "$BLACKBOX_VALIDATOR_IMAGE" \
   --config.file=/config/blackbox.yml --config.check >/dev/null 2>&1; then
   fail "blackbox-exporter config validation failed"
 fi
 rm -f "$OBS_TMP/alertmanager.yml" "$OBS_TMP/blackbox.yml"

# WS6 dead-letter alert/runbook contract: current unresolved count and age
# alerts must exist alongside the 24h flow alerts, and docs must reference the
# exact CLI/policy contract without stale WS6-pending wording.
for required in \
  'alert: AlulumInboundDeadLetters' \
  'expr: alulum_inbound_dead_lettered > 0' \
  'alert: AlulumOutboxDeadLetters' \
  'expr: alulum_outbox_dead_lettered > 0' \
  'alert: AlulumInboundDeadLetters24h' \
  'expr: alulum_inbound_dead_lettered_24h > 0' \
  'alert: AlulumOutboxDeadLetters24h' \
  'expr: alulum_outbox_dead_lettered_24h > 0' \
  'alert: AlulumInboundDeadLetterAgeHigh' \
  'expr: alulum_inbound_oldest_dead_letter_age_seconds > 3600' \
  'alert: AlulumOutboxDeadLetterAgeHigh' \
  'expr: alulum_outbox_oldest_dead_letter_age_seconds > 3600'; do
  grep -Fq -- "$required" "$OBS_DIR/alerts.yml" \
    || fail "alerts.yml is missing WS6 dead-letter contract: $required"
done
for doc in "$OBS_DIR/alerts.yml" "$ROOT/deployments/production/OBSERVABILITY.md" \
  "$ROOT/docs/16-monitoring.md" "$ROOT/deployments/production/README.md"; do
  if grep -Fq 'WS6 tooling pending' "$doc"; then
    fail "stale WS6-pending wording in $doc"
  fi
done
for doc in "$OBS_DIR/alerts.yml" "$ROOT/deployments/production/OBSERVABILITY.md" \
  "$ROOT/docs/16-monitoring.md"; do
  if grep -Eiq '24h[[:space:]-]+flow' "$doc"; then
    fail "inaccurate 24h-flow wording in $doc (metric is a 24h window count of currently-unresolved rows)"
  fi
done
OBS_DOC="$ROOT/deployments/production/OBSERVABILITY.md"
MON_DOC="$ROOT/docs/16-monitoring.md"
for required in \
  '### Dead-letter triage' \
  '/app/dead-letter' \
  '--dry-run' \
  'AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL' \
  'SKIPPED_REQUIRES_OWNER_RESOLUTION' \
  'CANCELLED_REQUIRES_OWNER_RESOLUTION' \
  'UNCLASSIFIED_OUTBOX_ERROR' \
  'NOT_DEAD_LETTERED' \
  'INBOUND_HUMAN_MODE_REQUIRES_OWNER_RESOLUTION' \
  'OUTBOX_AGENT_FENCED_REQUIRES_OWNER_RESOLUTION' \
  'policy_context' \
  'handling_mode' \
  'handling_revision' \
  'sender_type' \
  'agent_run_handling_revision' \
  'whatsapp.dead_letter.requeue' \
  'audit_logs' \
  'alulum_inbound_dead_lettered' \
  'alulum_outbox_dead_lettered' \
  'alulum_inbound_oldest_dead_letter_age_seconds' \
  'alulum_outbox_oldest_dead_letter_age_seconds' \
  '24h-window' \
  'components.queues.inbound.counts.dead_lettered' \
  'components.queues.outbox.counts.dead_lettered'; do
  grep -Fq -- "$required" "$OBS_DOC" \
    || fail "OBSERVABILITY.md is missing WS6 runbook/metric contract: $required"
done
for required in \
  'alulum_inbound_dead_lettered' \
  'alulum_outbox_dead_lettered' \
  'alulum_inbound_oldest_dead_letter_age_seconds' \
  'alulum_outbox_oldest_dead_letter_age_seconds' \
  'components.queues.inbound.counts.dead_lettered' \
  'components.queues.outbox.counts.dead_lettered' \
  'AlulumInboundDeadLetterAgeHigh' \
  'AlulumOutboxDeadLetterAgeHigh' \
  '/app/dead-letter' \
  'AMBIGUOUS_DELIVERY_REQUIRES_OWNER_DUAL_CONTROL' \
  'UNCLASSIFIED_OUTBOX_ERROR' \
  'INBOUND_HUMAN_MODE_REQUIRES_OWNER_RESOLUTION' \
  'OUTBOX_AGENT_FENCED_REQUIRES_OWNER_RESOLUTION' \
  'policy_context' \
  'handling_mode' \
  'agent_run_handling_revision' \
  '24h-window'; do
  grep -Fq -- "$required" "$MON_DOC" \
    || fail "docs/16-monitoring.md is missing WS6 contract: $required"
done

 echo "PASS: production Compose config validated with dummy local values"
 echo "PASS: private services have no published ports; only proxy exposes 80/443"
 echo "PASS: edge network has unique static IPv4 addresses (proxy .2, email-relay .3, agent-runtime .4, web .6); negative edge-IP cases rejected"
 echo "PASS: image references are immutable @sha256 digests; no build contexts"
 echo "PASS: bootstrap/recovery are opt-in profiles; no seed/harness/test overrides"
 echo "PASS: Caddyfile validated (HTTPS/TLS, HSTS/security headers, ingress overwrite, /internal/* denial, trusted proxies)"
 echo "PASS: release workflow is manual, protected, master-only, digest-recording, and non-push triggered"
 echo "PASS: observability services are internal backend-only except alertmanager/blackbox-exporter egress, digest-pinned, log-rotated, and expose no host ports"
 echo "PASS: Prometheus config/rules, Alertmanager config, and blackbox exporter config validated with dummy values"
 echo "PASS: Prometheus API/ADK scrapes use bearer auth from rendered secrets; worker scrapes stay unauthenticated"
 echo "PASS: OCR worker image/profile/env/network/security and metadata-only scrape/alerts validated; negative OCR profile cases rejected"
 echo "PASS: WS6 dead-letter current count/age/24h alerts and runbook CLI contract validated"
 echo "PASS: R2 knowledge storage contract validated (r2 required fields; fs fallback; IPv4 bucket rejected; partial/invalid rejected without value leakage; knowledgedata absent in r2 config)"
 echo "PASS: R2 backup env/scripts contract files present; legacy local-archive/rsync keys absent"
 echo "PASS: legacy WAHA host session backup contract validated (BACKUP_WAHA_SESSION_DIR, waha_sessions.tar.gz.enc, --waha-target-dir, root-owned manual install; release workflow does not manage scripts/backup)"
 echo "PASS: backup scheduling contract validated (runbook unit schedules backup-with-metrics.sh with Compose-mounted OBSERVABILITY_TEXTFILE_DIR and WS5 failure hook; direct backup.sh ExecStart forbidden)"
 echo "PASS: R2 knowledge/backup bucket separation and static Object Read & Write permission contract validated"
 echo "PASS: R2 SigV4 known-answer signatures validated against published AWS and independent path-style vectors"
 echo "PASS: permanent email relay contract validated (Caddy /_email/send route, no public port, Resend HTTPS API/443, sender/auth checks, rate/send bounds, unit tests)"
 echo "PASS: api, knowledge-worker, and knowledge-embedding-worker join backend+egress; egress members are exactly alertmanager/blackbox-exporter/api/knowledge-embedding-worker/knowledge-worker; negative network cases rejected"
  echo "PASS: host ingress cutover contract validated (nginx stopped+disabled before proxy, nginx restored on failure, never started while 80/443 are bound; 50 fake-docker/curl/trap/rollback/no-nginx/detach-failure/reserved-IP/legacy-WAHA-wiring/cutover cases)"
 echo "PASS: legacy WAHA preservation validated (Caddy WAHA hostname/TLS/64MB/unique legacy-waha upstream, no dashboard bypass or new port, proxy-only env, fail-closed preflight + reversible non-persistent edge attach)"
 echo "PASS: legacy WAHA app wiring validated (worker URL http://legacy-waha-internal:3000 on internal backend, WAHA_SESSION required, API-only webhook secret, session/key/HMAC preflight, cutover snapshot/apply/rollback, unpaired Compose WAHA retired)"
