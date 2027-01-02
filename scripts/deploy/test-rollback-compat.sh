#!/usr/bin/env bash
# Deterministic rollback compatibility tests: deployment-file snapshot/restore,
# automatic/manual rollback ordering, email-relay env/image restoration,
# schema 17->16 and 18->16 guard/down (including ledger rows), and fail-closed
# paths. Uses fake docker/compose stubs only; never contacts a host, registry,
# database, or provider.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=production-common.sh
source "$SCRIPT_DIR/production-common.sh"

TMP="$(mktemp -d)"
chmod 700 "$TMP"
trap 'rm -rf "$TMP"' EXIT
BIN="$TMP/bin"
mkdir -p "$BIN"
export PATH="$BIN:$PATH"
cat > "$BIN/docker" <<'FAKE'
#!/usr/bin/env bash
if [ "${1:-}" = "image" ] && [ "${2:-}" = "inspect" ]; then
  ref="${3:-}"
  if [ -n "${FAKE_IMAGE_MISSING_REF:-}" ] && [ "$ref" = "$FAKE_IMAGE_MISSING_REF" ] \
    && [ ! -f "${FAKE_PULL_MARKER:-/nonexistent}" ]; then
    exit 1
  fi
  [ "${FAKE_IMAGE_INSPECT_EXIT:-0}" = "0" ] && exit 0
  exit 1
fi
if [ "${1:-}" = "pull" ]; then
  ref="${2:-}"
  printf 'pull %s\n' "$ref" >> "${PULL_LOG:-/dev/null}"
  [ "${FAKE_PULL_EXIT:-0}" = "0" ] || exit "$FAKE_PULL_EXIT"
  if [ -n "${FAKE_PULL_MARKER:-}" ]; then
    touch "$FAKE_PULL_MARKER"
  fi
  exit 0
fi
echo "fake docker: unexpected command: $*" >&2
exit 1
FAKE
chmod 700 "$BIN/docker"

OLD_SHA=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
NEW_SHA=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
OLD_MANIFEST="$TMP/old.env"
NEW_MANIFEST="$TMP/new.env"
BASE_ENV="$TMP/base.env"
COMPOSE_LOG="$TMP/compose.log"
APPLY_LOG="$TMP/apply.log"
PULL_LOG="$TMP/pull.log"
FAKE_SCHEMA=16
FAKE_DIRTY=false
FAKE_OCR=0
FAKE_LEDGER=0
FAKE_QUERY_EXIT=0
FAKE_LEDGER_EXIT=0
FAKE_DOWN_EXIT=0
FAKE_VERIFY_EXIT=0
export COMPOSE_LOG APPLY_LOG PULL_LOG
: > "$COMPOSE_LOG"
: > "$APPLY_LOG"
: > "$PULL_LOG"

make_base_env() {
  cat > "$BASE_ENV" <<'ENV'
PRODUCTION_PROJECT=rollback-test
PRODUCTION_HOSTNAME=app.dummy.invalid
WAHA_LEGACY_HOSTNAME=waha.dummy.invalid
WAHA_SESSION=Al-Ulum-Bot
WAHA_API_KEY=dummy-waha-api-key
WAHA_WEBHOOK_SECRET=dummy-waha-webhook-secret-1234567890
KNOWLEDGE_STORAGE_DRIVER=fs
ENV
}

make_manifest() {
  local sha="$1" path="$2" digest
  digest="$(printf 'd%.0s' {1..64})"
  cat > "$path" <<MANIFEST
RELEASE_CANDIDATE_SHA=$sha
API_IMAGE=dummy.invalid/api@sha256:$digest
WEB_IMAGE=dummy.invalid/web@sha256:$digest
WEB_TOOLS_IMAGE=dummy.invalid/web-tools@sha256:$digest
AGENT_RUNTIME_IMAGE=dummy.invalid/agent-runtime@sha256:$digest
EMAIL_RELAY_IMAGE=dummy.invalid/email-relay@sha256:$digest
MANIFEST
}

make_deploy_files() {
  local dir="$1" kind="$2" rel
  rm -rf "$dir/scripts" "$dir/observability" "$dir/docker-compose.yml" \
    "$dir/docker-compose.r2.yml" "$dir/Caddyfile"
  mkdir -p "$dir/releases" "$dir/scripts/deploy" "$dir/scripts/observability" "$dir/observability"
  if [ "$kind" = old ]; then
    cat > "$dir/docker-compose.yml" <<'YAML'
name: rollback-test
services:
  email-relay:
    image: ${EMAIL_RELAY_IMAGE}
    environment:
      SMTP_HOST: smtp.gmail.com
      SMTP_PORT: "587"
      SMTP_USERNAME: old-relay
      SMTP_PASSWORD: dummy-password
  migrate:
    image: ${API_IMAGE}
YAML
  else
    cat > "$dir/docker-compose.yml" <<'YAML'
name: rollback-test
services:
  email-relay:
    image: ${EMAIL_RELAY_IMAGE}
    environment:
      RESEND_API_KEY: re_dummy-resend-api-key
  migrate:
    image: ${API_IMAGE}
YAML
  fi
  printf 'name: rollback-test\nservices: {}\n' > "$dir/docker-compose.r2.yml"
  printf '# caddy %s\n' "$kind" > "$dir/Caddyfile"
  for rel in \
    scripts/deploy/production-common.sh \
    scripts/deploy/deploy-production.sh \
    scripts/deploy/rollback-production.sh \
    scripts/deploy/run-production-job.sh \
    scripts/deploy/cutover-legacy-waha.sh; do
    printf '# %s %s\n' "$kind" "$rel" > "$dir/$rel"
  done
  for rel in \
    observability/prometheus.yml \
    observability/alerts.yml \
    observability/blackbox.yml.tmpl \
    observability/alertmanager.yml.tmpl \
    observability/render-template.sh \
    scripts/observability/backup-metrics-lib.sh \
    scripts/observability/backup-failure-hook.sh \
    scripts/observability/backup-with-metrics.sh \
    scripts/observability/alert-test-lib.sh \
    scripts/observability/scan-logs.sh \
    scripts/observability/test-alert.sh; do
    printf '# %s %s\n' "$kind" "$rel" > "$dir/$rel"
  done
}

# Fake compose behavior for schema query/down/verify only. apply_release is
# stubbed below; snapshot/restore operate on real local fixtures.
compose_in_dir() {
  local deploy_dir="$1" env_file="$2"
  : "$deploy_dir" "$env_file"
  shift 2
  local sub="${1:-}"
  shift || true
  if [ "$sub" = "exec" ]; then
    [ "${1:-}" = "-T" ] || { echo "fake compose: postgres query must use exec -T" >&2; return 1; }
    shift
    [ "${1:-}" = "postgres" ] || { echo "fake compose: schema query must exec postgres" >&2; return 1; }
    shift
    [ "${1:-}" = "sh" ] || { echo "fake compose: postgres exec must use sh" >&2; return 1; }
    shift
    [ "${1:-}" = "-eu" ] || { echo "fake compose: postgres exec must use sh -eu" >&2; return 1; }
    shift
    [ "${1:-}" = "-c" ] || { echo "fake compose: postgres exec must use sh -c" >&2; return 1; }
    shift
    local script="${1:-}"
    shift || true
    [ "$#" -eq 0 ] || { echo "fake compose: unexpected postgres exec args" >&2; return 1; }
    if grep -Fq -- 'SELECT count(*) FROM knowledge_ocr_cost_ledger' <<<"$script"; then
      for required in \
        'PGPASSWORD="$POSTGRES_PASSWORD"' \
        'exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -A -t -v ON_ERROR_STOP=1' \
        'SELECT count(*) FROM knowledge_ocr_cost_ledger'; do
        grep -Fq -- "$required" <<<"$script" \
          || { echo "fake compose: ledger query missing psql env/args: $required" >&2; return 1; }
      done
      printf 'exec service=postgres mode=running_container args=sh -eu -c psql-ledger\n' >> "$COMPOSE_LOG"
      [ "$FAKE_LEDGER_EXIT" = "0" ] || return "$FAKE_LEDGER_EXIT"
      printf '%s\n' "$FAKE_LEDGER"
      return 0
    fi
    for required in \
      'PGPASSWORD="$POSTGRES_PASSWORD"' \
      'exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -X -A -t -F "|" -v ON_ERROR_STOP=1' \
      'SELECT version, dirty::text' \
      'knowledge_ingestion_jobs' \
      "job_kind = 'ocr'"; do
      grep -Fq -- "$required" <<<"$script" \
        || { echo "fake compose: postgres exec missing psql env/args: $required" >&2; return 1; }
    done
    printf 'exec service=postgres mode=running_container args=sh -eu -c psql\n' >> "$COMPOSE_LOG"
    [ "$FAKE_QUERY_EXIT" = "0" ] || return "$FAKE_QUERY_EXIT"
    printf '%s|%s|%s\n' "$FAKE_SCHEMA" "$FAKE_DIRTY" "$FAKE_OCR"
    return 0
  fi
  [ "$sub" = "run" ] || { echo "fake compose: expected exec or run, got $sub" >&2; return 1; }
  local service="" entrypoint="" arg
  local args=()
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --rm|-T|--no-deps|--no-TTY) shift ;;
      --entrypoint) entrypoint="${2:-}"; shift 2 ;;
      *) service="$1"; shift; break ;;
    esac
  done
  args=("$@")
  printf 'run service=%s entrypoint=%s args=%s\n' "$service" "$entrypoint" "${args[*]-}" >> "$COMPOSE_LOG"
  case "$service" in
    postgres)
      echo "fake compose: schema query must not use a serverless run postgres container" >&2
      return 1
      ;;
    migrate)
      case " ${args[*]-} " in
        *" -direction down "*)
          [ "$FAKE_DOWN_EXIT" = "0" ] || { echo "migration down failed" >&2; return "$FAKE_DOWN_EXIT"; }
          [ "$FAKE_OCR" = "0" ] || { echo "cannot roll back 000017: ocr jobs exist" >&2; return 1; }
          [ "$FAKE_LEDGER" = "0" ] || { echo "cannot roll back 000018: knowledge_ocr_cost_ledger rows exist" >&2; return 1; }
          FAKE_SCHEMA=16
          FAKE_DIRTY=false
          echo "database migration complete: version=16 dirty=false"
          ;;
        *" -direction verify "*)
          if [ "$FAKE_VERIFY_EXIT" != "0" ] || [ "$FAKE_SCHEMA" != "16" ] || [ "$FAKE_DIRTY" != "false" ]; then
            echo "database migration mismatch: version=$FAKE_SCHEMA dirty=$FAKE_DIRTY expected=16" >&2
            return 1
          fi
          echo "database migration verified: version=16 dirty=false"
          ;;
        *) echo "fake compose: unexpected migrate args: ${args[*]-}" >&2; return 1 ;;
      esac
      ;;
    *) echo "fake compose: unexpected service: $service" >&2; return 1 ;;
  esac
}

apply_release() {
  local deploy_dir="$1" base_env="$2" manifest="$3" merged="$4"
  : "$deploy_dir" "$base_env" "$merged"
  echo "apply_release $(env_value "$manifest" RELEASE_CANDIDATE_SHA)" >> "$APPLY_LOG"
  return 0
}

expect_contains() {
  grep -Fq -- "$2" "$1" || { echo "FAIL: $1 missing [$2]" >&2; exit 1; }
}

make_base_env
make_manifest "$OLD_SHA" "$OLD_MANIFEST"
make_manifest "$NEW_SHA" "$NEW_MANIFEST"

# 1. Snapshot old deployment files, overwrite with candidate files, restore
#    exact old files including email-relay SMTP Compose/image contract.
DEPLOY="$TMP/deploy"
make_deploy_files "$DEPLOY" old
snapshot_deployment_files "$DEPLOY" "$OLD_SHA" > "$TMP/snapshot.out"
expect_contains "$TMP/snapshot.out" "deployment_snapshot=created source_sha=$OLD_SHA"
OLD_COMPOSE_HASH="$(sha256sum "$DEPLOY/docker-compose.yml" | awk '{print $1}')"
make_deploy_files "$DEPLOY" new
printf '#!/usr/bin/env bash\n' > "$DEPLOY/scripts/deploy/snapshot-deployment-files.sh"
printf 'candidate-added\n' > "$DEPLOY/observability/candidate-extra.yml"
restore_deployment_files "$DEPLOY" "$OLD_SHA" > "$TMP/restore.out"
expect_contains "$TMP/restore.out" "deployment_files_restore=ok source_sha=$OLD_SHA"
expect_contains "$DEPLOY/docker-compose.yml" "SMTP_HOST: smtp.gmail.com"
if grep -Fq 'RESEND_API_KEY' "$DEPLOY/docker-compose.yml"; then
  echo "FAIL: restored Compose still has candidate Resend env" >&2; exit 1
fi
[ "$(sha256sum "$DEPLOY/docker-compose.yml" | awk '{print $1}')" = "$OLD_COMPOSE_HASH" ] \
  || { echo "FAIL: restored Compose hash mismatch" >&2; exit 1; }
[ ! -e "$DEPLOY/scripts/deploy/snapshot-deployment-files.sh" ] || { echo "FAIL: extra candidate deploy script survived restore" >&2; exit 1; }
[ ! -e "$DEPLOY/observability/candidate-extra.yml" ] || { echo "FAIL: extra candidate observability file survived restore" >&2; exit 1; }
echo "PASS: snapshot restores previous deployment files and email-relay SMTP Compose env contract"

# 2. Snapshot mismatch fails closed without touching active files.
rm -rf "$DEPLOY"
make_deploy_files "$DEPLOY" old
snapshot_deployment_files "$DEPLOY" "$OLD_SHA" >/dev/null
make_deploy_files "$DEPLOY" new
SNAP="$DEPLOY/releases/deployment-snapshots/$OLD_SHA"
printf 'tampered\n' >> "$SNAP/docker-compose.yml"
set +e
restore_deployment_files "$DEPLOY" "$OLD_SHA" > "$TMP/tamper.out" 2>&1
rc=$?
set -e
[ "$rc" -ne 0 ] || { echo "FAIL: tampered snapshot restore succeeded" >&2; exit 1; }
expect_contains "$TMP/tamper.out" "deployment_snapshot_verify=failed reason=hash_mismatch"
expect_contains "$TMP/tamper.out" "deployment_files_restore=failed reason=snapshot_invalid"
expect_contains "$DEPLOY/docker-compose.yml" "RESEND_API_KEY"
echo "PASS: snapshot hash mismatch fails closed before modifying active files"

# 3. Schema 17 -> 16 rollback with no OCR jobs succeeds; query guard, down,
#    restore, previous API verify, and apply happen in order.
run_rollback_case() {
  local label="$1"
  rm -rf "$DEPLOY"
  make_deploy_files "$DEPLOY" old
  snapshot_deployment_files "$DEPLOY" "$OLD_SHA" >/dev/null
  make_deploy_files "$DEPLOY" new
  cp "$OLD_MANIFEST" "$TMP/current-target.env"
  render_merged_env "$BASE_ENV" "$NEW_MANIFEST" "$TMP/current-schema.env"
  : > "$COMPOSE_LOG"; : > "$APPLY_LOG"
  local rc=0
  rollback_release_with_files "$DEPLOY" "$BASE_ENV" "$TMP/current-schema.env" \
    "$TMP/current-target.env" "$TMP/target.env" "$TMP/work-$label" > "$TMP/out-$label" 2>&1 || rc=$?
  printf '%s' "$rc"
}

FAKE_SCHEMA=17; FAKE_DIRTY=false; FAKE_OCR=0; FAKE_LEDGER=0; FAKE_QUERY_EXIT=0; FAKE_DOWN_EXIT=0; FAKE_VERIFY_EXIT=0
rc="$(run_rollback_case after-migration)"
[ "$rc" = "0" ] || { cat "$TMP/out-after-migration" >&2; echo "FAIL: schema 17 rollback failed" >&2; exit 1; }
expect_contains "$TMP/out-after-migration" "rollback_schema_down=ok version=16"
expect_contains "$TMP/out-after-migration" "deployment_files_restore=ok source_sha=$OLD_SHA"
expect_contains "$TMP/out-after-migration" "rollback_schema_ready=ok version=16"
expect_contains "$DEPLOY/docker-compose.yml" "SMTP_HOST: smtp.gmail.com"
grep -Fq 'apply_release aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' "$APPLY_LOG" || { echo "FAIL: previous release not applied" >&2; exit 1; }
grep -Fq -- 'exec service=postgres mode=running_container args=sh -eu -c psql' "$COMPOSE_LOG" || { echo "FAIL: schema query did not exec running postgres with psql env/args" >&2; exit 1; }
if grep -Fq 'run service=postgres' "$COMPOSE_LOG"; then echo "FAIL: schema query ran a serverless postgres container" >&2; exit 1; fi
grep -Fq -- '-direction down' "$COMPOSE_LOG" || { echo "FAIL: migration down not invoked" >&2; exit 1; }
grep -Fq -- '-direction verify' "$COMPOSE_LOG" || { echo "FAIL: previous API schema verify not invoked" >&2; exit 1; }
echo "PASS: schema 17->16 rollback guards/down-verifies, restores files, verifies prior API, applies previous release"

# 3b. Schema 18 -> 16 rollback with zero OCR jobs and zero ledger rows succeeds.
FAKE_SCHEMA=18; FAKE_DIRTY=false; FAKE_OCR=0; FAKE_LEDGER=0; FAKE_QUERY_EXIT=0; FAKE_LEDGER_EXIT=0; FAKE_DOWN_EXIT=0; FAKE_VERIFY_EXIT=0
rc="$(run_rollback_case after-migration-18)"
[ "$rc" = "0" ] || { cat "$TMP/out-after-migration-18" >&2; echo "FAIL: schema 18 rollback failed" >&2; exit 1; }
expect_contains "$TMP/out-after-migration-18" "rollback_schema_down=starting from=18 to=16"
expect_contains "$TMP/out-after-migration-18" "rollback_schema_down=ok version=16"
expect_contains "$TMP/out-after-migration-18" "deployment_files_restore=ok source_sha=$OLD_SHA"
expect_contains "$TMP/out-after-migration-18" "rollback_schema_ready=ok version=16"
expect_contains "$DEPLOY/docker-compose.yml" "SMTP_HOST: smtp.gmail.com"
grep -Fq -- 'exec service=postgres mode=running_container args=sh -eu -c psql-ledger' "$COMPOSE_LOG" || { echo "FAIL: ledger row guard query not executed" >&2; exit 1; }
grep -Fq -- '-direction down -steps 2' "$COMPOSE_LOG" || { echo "FAIL: two-step down migration not invoked" >&2; exit 1; }
grep -Fq 'apply_release aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' "$APPLY_LOG" || { echo "FAIL: previous release not applied after schema 18 down" >&2; exit 1; }
echo "PASS: schema 18->16 rollback guards ledger/OCR emptiness, down-verifies, restores files, applies previous release"

# 3c. Schema 18 with ledger rows refuses rollback before any down/restore/apply.
FAKE_SCHEMA=18; FAKE_DIRTY=false; FAKE_OCR=0; FAKE_LEDGER=3; FAKE_QUERY_EXIT=0; FAKE_LEDGER_EXIT=0; FAKE_DOWN_EXIT=0; FAKE_VERIFY_EXIT=0
rc="$(run_rollback_case ledger-rows)"
[ "$rc" != "0" ] || { echo "FAIL: rollback accepted schema 18 ledger rows" >&2; exit 1; }
expect_contains "$TMP/out-ledger-rows" "rollback_schema_guard=ledger_rows_present version=18 count=3"
expect_contains "$TMP/out-ledger-rows" "rollback_failed=schema_guard_or_down"
expect_contains "$DEPLOY/docker-compose.yml" "RESEND_API_KEY"
if grep -Fq -- '-direction down' "$COMPOSE_LOG"; then echo "FAIL: down migration ran with ledger rows" >&2; exit 1; fi
[ ! -s "$APPLY_LOG" ] || { echo "FAIL: previous release applied despite ledger guard" >&2; exit 1; }
echo "PASS: schema 18 ledger-row guard refuses rollback without down/restore/apply"

# 4. Failure before migration: schema stays 16, no down migration, restore/apply.
for f in "$TMP/work-before-migration" "$TMP/out-before-migration"; do rm -rf "$f"; done
FAKE_SCHEMA=16; FAKE_DIRTY=false; FAKE_OCR=0; FAKE_LEDGER=0; FAKE_QUERY_EXIT=0; FAKE_LEDGER_EXIT=0; FAKE_DOWN_EXIT=0; FAKE_VERIFY_EXIT=0
rc="$(run_rollback_case before-migration)"
[ "$rc" = "0" ] || { cat "$TMP/out-before-migration" >&2; echo "FAIL: pre-migration rollback failed" >&2; exit 1; }
if grep -Fq -- '-direction down' "$COMPOSE_LOG"; then echo "FAIL: down migration ran on schema 16" >&2; exit 1; fi
expect_contains "$DEPLOY/docker-compose.yml" "SMTP_HOST: smtp.gmail.com"
grep -Fq 'apply_release aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' "$APPLY_LOG" || { echo "FAIL: previous release not applied" >&2; exit 1; }
echo "PASS: candidate failure before migration rolls back files without down migration"

# 5. Guard refuses down migration when OCR jobs exist; nothing restored/applied.
FAKE_SCHEMA=17; FAKE_DIRTY=false; FAKE_OCR=2; FAKE_QUERY_EXIT=0; FAKE_DOWN_EXIT=0; FAKE_VERIFY_EXIT=0
rc="$(run_rollback_case ocr-jobs)"
[ "$rc" != "0" ] || { echo "FAIL: rollback accepted OCR jobs" >&2; exit 1; }
expect_contains "$TMP/out-ocr-jobs" "rollback_schema_guard=ocr_jobs_present version=17 count=2"
expect_contains "$TMP/out-ocr-jobs" "rollback_failed=schema_guard_or_down"
expect_contains "$DEPLOY/docker-compose.yml" "RESEND_API_KEY"
if grep -Fq -- '-direction down' "$COMPOSE_LOG"; then echo "FAIL: down migration ran with OCR jobs" >&2; exit 1; fi
[ ! -s "$APPLY_LOG" ] || { echo "FAIL: previous release applied despite OCR guard" >&2; exit 1; }
echo "PASS: OCR-job guard refuses schema 17 down migration without restoring/applying"

# 6. Dirty schema/unproven query/failed down migration fail closed.
FAKE_SCHEMA=17; FAKE_DIRTY=true; FAKE_OCR=0
rc="$(run_rollback_case dirty)"
[ "$rc" != "0" ] || { echo "FAIL: dirty schema accepted" >&2; exit 1; }
expect_contains "$TMP/out-dirty" "rollback_schema_guard=dirty_schema version=17"
FAKE_SCHEMA=17; FAKE_DIRTY=false; FAKE_OCR=0; FAKE_QUERY_EXIT=1
rc="$(run_rollback_case query-fail)"
[ "$rc" != "0" ] || { echo "FAIL: failed schema query accepted" >&2; exit 1; }
expect_contains "$TMP/out-query-fail" "rollback_schema_guard=unproven reason=query_failed"
FAKE_SCHEMA=17; FAKE_DIRTY=false; FAKE_OCR=0; FAKE_QUERY_EXIT=0; FAKE_DOWN_EXIT=1
rc="$(run_rollback_case down-fail)"
[ "$rc" != "0" ] || { echo "FAIL: failed migration down accepted" >&2; exit 1; }
expect_contains "$TMP/out-down-fail" "rollback_schema_down=failed"
expect_contains "$TMP/out-down-fail" "rollback_failed=schema_guard_or_down"
expect_contains "$DEPLOY/docker-compose.yml" "RESEND_API_KEY"
[ ! -s "$APPLY_LOG" ] || { echo "FAIL: previous release applied after failed down migration" >&2; exit 1; }
echo "PASS: dirty schema, unproven query, and failed down migration fail closed with bounded diagnostics"

# 7. Missing previous image/manifest and previous API schema readiness failure.
FAKE_SCHEMA=16; FAKE_DIRTY=false; FAKE_OCR=0; FAKE_QUERY_EXIT=0; FAKE_DOWN_EXIT=0; FAKE_VERIFY_EXIT=0
rm -rf "$DEPLOY"
make_deploy_files "$DEPLOY" old
snapshot_deployment_files "$DEPLOY" "$OLD_SHA" >/dev/null
make_deploy_files "$DEPLOY" new
render_merged_env "$BASE_ENV" "$NEW_MANIFEST" "$TMP/current-schema.env"
: > "$COMPOSE_LOG"; : > "$APPLY_LOG"; : > "$PULL_LOG"
set +e
FAKE_IMAGE_INSPECT_EXIT=1 FAKE_PULL_EXIT=1 rollback_release_with_files "$DEPLOY" "$BASE_ENV" "$TMP/current-schema.env" \
  "$OLD_MANIFEST" "$TMP/target.env" "$TMP/work-image-missing" > "$TMP/out-image-missing" 2>&1
rc=$?
set -e
[ "$rc" -ne 0 ] || { echo "FAIL: missing image accepted" >&2; exit 1; }
expect_contains "$TMP/out-image-missing" "rollback_previous_image=missing key=API_IMAGE action=pull"
expect_contains "$TMP/out-image-missing" "rollback_previous_image=unavailable key=API_IMAGE action=pull_failed"
expect_contains "$TMP/out-image-missing" "rollback_failed=previous_image_unavailable action=pull_target_manifest_images_failed"
grep -Fq 'pull dummy.invalid/api@sha256:' "$PULL_LOG" || { echo "FAIL: missing image pull was not attempted" >&2; exit 1; }
[ ! -s "$COMPOSE_LOG" ] || { echo "FAIL: schema compose ran before missing image check" >&2; exit 1; }

# 7b. A pruned previous image is pulled safely by digest before rollback proceeds.
rm -rf "$DEPLOY"
make_deploy_files "$DEPLOY" old
snapshot_deployment_files "$DEPLOY" "$OLD_SHA" >/dev/null
make_deploy_files "$DEPLOY" new
render_merged_env "$BASE_ENV" "$NEW_MANIFEST" "$TMP/current-schema.env"
EMAIL_REF="$(env_value "$OLD_MANIFEST" EMAIL_RELAY_IMAGE)"
PULL_MARKER="$TMP/pulled-email.marker"
rm -f "$PULL_MARKER"
: > "$COMPOSE_LOG"; : > "$APPLY_LOG"; : > "$PULL_LOG"
FAKE_IMAGE_MISSING_REF="$EMAIL_REF" FAKE_PULL_MARKER="$PULL_MARKER" FAKE_PULL_EXIT=0 \
  rollback_release_with_files "$DEPLOY" "$BASE_ENV" "$TMP/current-schema.env" \
  "$OLD_MANIFEST" "$TMP/target.env" "$TMP/work-image-pulled" > "$TMP/out-image-pulled" 2>&1 \
  || { cat "$TMP/out-image-pulled" >&2; echo "FAIL: pullable missing image rejected" >&2; exit 1; }
expect_contains "$TMP/out-image-pulled" "rollback_previous_image=missing key=EMAIL_RELAY_IMAGE action=pull"
expect_contains "$TMP/out-image-pulled" "rollback_previous_image=pulled key=EMAIL_RELAY_IMAGE"
expect_contains "$TMP/out-image-pulled" "rollback_previous_images=present"
grep -Fq "pull $EMAIL_REF" "$PULL_LOG" || { echo "FAIL: email relay image not pulled by digest" >&2; exit 1; }
grep -Fq 'apply_release aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' "$APPLY_LOG" || { echo "FAIL: previous release not applied after image pull" >&2; exit 1; }
set +e
rollback_release_with_files "$DEPLOY" "$BASE_ENV" "$TMP/current-schema.env" \
  "$TMP/no-such-manifest.env" "$TMP/target.env" "$TMP/work-manifest-missing" > "$TMP/out-manifest-missing" 2>&1
rc=$?
set -e
[ "$rc" -ne 0 ] || { echo "FAIL: missing manifest accepted" >&2; exit 1; }
expect_contains "$TMP/out-manifest-missing" "rollback_failed=target_manifest_missing"
rm -rf "$DEPLOY"
make_deploy_files "$DEPLOY" old
snapshot_deployment_files "$DEPLOY" "$OLD_SHA" >/dev/null
make_deploy_files "$DEPLOY" new
: > "$COMPOSE_LOG"; : > "$APPLY_LOG"
set +e
FAKE_VERIFY_EXIT=1 rollback_release_with_files "$DEPLOY" "$BASE_ENV" "$TMP/current-schema.env" \
  "$OLD_MANIFEST" "$TMP/target.env" "$TMP/work-verify-fail" > "$TMP/out-verify-fail" 2>&1
rc=$?
set -e
[ "$rc" -ne 0 ] || { echo "FAIL: previous API schema mismatch accepted" >&2; exit 1; }
expect_contains "$TMP/out-verify-fail" "rollback_schema_ready=failed reason=migration_verify"
expect_contains "$TMP/out-verify-fail" "rollback_failed=previous_schema_mismatch"
[ ! -s "$APPLY_LOG" ] || { echo "FAIL: previous release applied despite schema readiness failure" >&2; exit 1; }
echo "PASS: missing image/manifest, pruned-image pull, and schema-readiness failure paths fail closed"

# 8. Automatic handler restores files after schema down and reports success;
#    OCR guard failure preserves original candidate failure and marker.
run_release_failure_diagnostics() { echo "deploy_failure_diagnostics=available"; }
rm -rf "$DEPLOY"
make_deploy_files "$DEPLOY" old
snapshot_deployment_files "$DEPLOY" "$OLD_SHA" >/dev/null
make_deploy_files "$DEPLOY" new
cp "$OLD_MANIFEST" "$DEPLOY/releases/current.env"
render_merged_env "$BASE_ENV" "$NEW_MANIFEST" "$TMP/candidate-merged.env"
FAKE_SCHEMA=17; FAKE_DIRTY=false; FAKE_OCR=0; FAKE_QUERY_EXIT=0; FAKE_DOWN_EXIT=0; FAKE_VERIFY_EXIT=0
: > "$APPLY_LOG"
handle_candidate_release_failure "$DEPLOY" "$BASE_ENV" "$NEW_SHA" "$TMP/candidate-merged.env" \
  "$TMP" "$DEPLOY/releases/current.env" "$TMP/prior-merged.env" > "$TMP/out-auto" 2>&1
expect_contains "$TMP/out-auto" "deploy_failed_candidate_sha=$NEW_SHA"
expect_contains "$TMP/out-auto" "automatic_rollback_starting=current.env"
expect_contains "$TMP/out-auto" "rollback_schema_down=ok version=16"
expect_contains "$TMP/out-auto" "deployment_files_restore=ok source_sha=$OLD_SHA"
expect_contains "$TMP/out-auto" "automatic_rollback_succeeded_candidate_sha=$OLD_SHA"
expect_contains "$DEPLOY/docker-compose.yml" "SMTP_HOST: smtp.gmail.com"
make_deploy_files "$DEPLOY" new
cp "$OLD_MANIFEST" "$DEPLOY/releases/current.env"
FAKE_SCHEMA=17; FAKE_DIRTY=false; FAKE_OCR=1; FAKE_QUERY_EXIT=0; FAKE_DOWN_EXIT=0; FAKE_VERIFY_EXIT=0
: > "$APPLY_LOG"
set +e
handle_candidate_release_failure "$DEPLOY" "$BASE_ENV" "$NEW_SHA" "$TMP/candidate-merged.env" \
  "$TMP" "$DEPLOY/releases/current.env" "$TMP/prior-merged.env" > "$TMP/out-auto-ocr" 2>&1
rc=$?
set -e
[ "$rc" -eq 0 ] || true
expect_contains "$TMP/out-auto-ocr" "deploy_failed_candidate_sha=$NEW_SHA"
expect_contains "$TMP/out-auto-ocr" "rollback_schema_guard=ocr_jobs_present"
expect_contains "$TMP/out-auto-ocr" "automatic_rollback_failed_candidate_sha=$OLD_SHA"
expect_contains "$DEPLOY/docker-compose.yml" "RESEND_API_KEY"
[ ! -s "$APPLY_LOG" ] || { echo "FAIL: automatic rollback applied despite OCR guard" >&2; exit 1; }
echo "PASS: automatic rollback restores previous files after schema down; OCR refusal preserves original failure"

echo "PASS: rollback compatibility tests passed"
