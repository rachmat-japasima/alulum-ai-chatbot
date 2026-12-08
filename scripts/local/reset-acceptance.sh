#!/usr/bin/env bash
# Positive guarded-reset acceptance. Requires the isolated acceptance to have
# left this project's three volumes behind; removes nothing except via
# `make local-reset` and fails on any non-project change.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

PROJECT=alulum-local-core
PROJECT_VOLUMES=(alulum-local-core-pgdata alulum-local-core-redisdata alulum-local-core-agentdata)
PROJECT_NETWORK="$PROJECT-internal"
LEGACY_CONTAINERS=(
  alulum-local-postgres
  alulum-local-redis
  alulum-p83g-pg
  alulum-p83g-cross-runtime
  alulum-p83i-pg
  alulum-p83i-full-runtime
  p84e1r4-devcheck
  waha
)
EVIDENCE_DIR="${EVIDENCE_DIR:-$ROOT/artifacts/local-stack}"
mkdir -p "$EVIDENCE_DIR"

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

pass() {
  echo "ok: $*"
}

nonproject_volumes() {
  docker volume ls --format '{{.Name}}\t{{.Label "com.docker.compose.project"}}' |
    awk -F '\t' -v p="$PROJECT" '$2 != p && $1 !~ "^" p "-" {print $1}' |
    sort
}

nonproject_containers() {
  docker ps -a --format '{{.Names}}\t{{.State}}\t{{.Label "com.docker.compose.project"}}' |
    awk -F '\t' -v p="$PROJECT" '$3 != p && $1 !~ "^" p "-" {print $1 "\t" $2}' |
    sort
}

nonproject_networks() {
  docker network ls --format '{{.Name}}\t{{.Label "com.docker.compose.project"}}' |
    awk -F '\t' -v p="$PROJECT" -v n="$PROJECT_NETWORK" '$2 != p && $1 != n {print $1}' |
    sort
}

legacy_states() {
  local name
  for name in "${LEGACY_CONTAINERS[@]}"; do
    printf '%s=%s\n' "$name" "$(docker ps -a --filter "name=^/$name$" --format '{{.State}}')"
  done | sort
}

project_containers() {
  {
    docker ps -a --filter "label=com.docker.compose.project=$PROJECT" --format '{{.Names}}'
    docker ps -a --filter "name=^/$PROJECT-" --format '{{.Names}}'
  } | sort -u
}

compare() {
  local label=$1 before=$2 after=$3
  if ! diff -u "$before" "$after"; then
    fail "$label changed during positive reset"
  fi
  pass "$label unchanged"
}

for volume in "${PROJECT_VOLUMES[@]}"; do
  docker volume inspect "$volume" >/dev/null 2>&1 ||
    fail "missing project volume $volume; run the isolated acceptance first"
  label="$(docker volume inspect -f '{{ index .Labels "com.docker.compose.project" }}' "$volume")"
  [ "$label" = "$PROJECT" ] || fail "project volume $volume has label '$label', expected $PROJECT"
  [[ "$volume" == "$PROJECT"-* ]] || fail "unexpected project volume name $volume"
done
printf '%s\n' "${PROJECT_VOLUMES[@]}" | sort >"$EVIDENCE_DIR/reset-positive-before.txt"
for volume in "${PROJECT_VOLUMES[@]}"; do
  printf '%s\t%s\n' "$volume" \
    "$(docker volume inspect -f '{{ index .Labels "com.docker.compose.project" }}' "$volume")"
done >"$EVIDENCE_DIR/reset-positive-volumes-before.txt"
pass "three project volumes exist with project label"

nonproject_volumes >"$EVIDENCE_DIR/reset-positive-nonproject-volumes-before.txt"
nonproject_containers >"$EVIDENCE_DIR/reset-positive-nonproject-containers-before.txt"
nonproject_networks >"$EVIDENCE_DIR/reset-positive-networks-before.txt"
legacy_states >"$EVIDENCE_DIR/reset-positive-legacy-before.txt"

while IFS='=' read -r name state; do
  [ -z "$state" ] || [ "$state" = "exited" ] || fail "legacy container $name is '$state', expected exited"
done <"$EVIDENCE_DIR/reset-positive-legacy-before.txt"

printf 'COMPOSE_PROJECT_NAME=hostile CONFIRM=1 make local-reset\n' \
  >"$EVIDENCE_DIR/reset-positive-output.log"
set +e
COMPOSE_PROJECT_NAME=hostile CONFIRM=1 make local-reset \
  >>"$EVIDENCE_DIR/reset-positive-output.log" 2>&1
rc=$?
set -e
[ "$rc" -eq 0 ] || fail "guarded reset exited $rc"
grep -Fq -- "docker compose --project-name $PROJECT" "$EVIDENCE_DIR/reset-positive-output.log" ||
  fail "reset output does not show pinned project $PROJECT"
if grep -Fq -- "--project-name hostile" "$EVIDENCE_DIR/reset-positive-output.log"; then
  fail "hostile COMPOSE_PROJECT_NAME redirected the reset"
fi
pass "hostile COMPOSE_PROJECT_NAME did not redirect the pinned reset"

for volume in "${PROJECT_VOLUMES[@]}"; do
  if docker volume inspect "$volume" >/dev/null 2>&1; then
    fail "project volume $volume survived reset"
  fi
done
pass "three project volumes removed"
[ -z "$(project_containers)" ] || fail "project containers remain after reset"
pass "no project container remains"
if docker network inspect "$PROJECT_NETWORK" >/dev/null 2>&1; then
  fail "project network $PROJECT_NETWORK survived reset"
fi
pass "project network removed"

nonproject_volumes >"$EVIDENCE_DIR/reset-positive-nonproject-volumes-after.txt"
nonproject_containers >"$EVIDENCE_DIR/reset-positive-nonproject-containers-after.txt"
nonproject_networks >"$EVIDENCE_DIR/reset-positive-networks-after.txt"
legacy_states >"$EVIDENCE_DIR/reset-positive-legacy-after.txt"
for volume in "${PROJECT_VOLUMES[@]}"; do
  if docker volume inspect "$volume" >/dev/null 2>&1; then
    printf '%s=present\n' "$volume"
  else
    printf '%s=absent\n' "$volume"
  fi
done >"$EVIDENCE_DIR/reset-positive-after.txt"

compare "non-project volumes" \
  "$EVIDENCE_DIR/reset-positive-nonproject-volumes-before.txt" \
  "$EVIDENCE_DIR/reset-positive-nonproject-volumes-after.txt"
compare "non-project containers" \
  "$EVIDENCE_DIR/reset-positive-nonproject-containers-before.txt" \
  "$EVIDENCE_DIR/reset-positive-nonproject-containers-after.txt"
compare "non-project networks" \
  "$EVIDENCE_DIR/reset-positive-networks-before.txt" \
  "$EVIDENCE_DIR/reset-positive-networks-after.txt"
compare "legacy container states" \
  "$EVIDENCE_DIR/reset-positive-legacy-before.txt" \
  "$EVIDENCE_DIR/reset-positive-legacy-after.txt"

echo "PASS: positive guarded reset removed only project $PROJECT resources"
