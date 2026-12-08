#!/usr/bin/env bash
# Generate .env.local atomically from the test-only template.
set -euo pipefail
umask 077

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

if [ -f .env.local ]; then
  echo ".env.local already exists; leaving it unchanged"
  exit 0
fi

tmp="$(mktemp "$ROOT/.env.local.XXXXXX")"
cleanup() { rm -f "$tmp"; }
trap cleanup EXIT

pg="$(openssl rand -hex 16)"
better="$(openssl rand -hex 32)"
ingress="$(openssl rand -hex 32)"
runtime="$(openssl rand -hex 32)"
go="$(openssl rand -hex 32)"
bootstrap="$(openssl rand -hex 32)"

sed \
  -e "s/__GENERATED_PG_PASSWORD__/$pg/g" \
  -e "s/__GENERATED_BETTER_AUTH_SECRET__/$better/g" \
  -e "s/__GENERATED_INGRESS_SECRET__/$ingress/g" \
  -e "s/__GENERATED_RUNTIME_TOKEN__/$runtime/g" \
  -e "s/__GENERATED_GO_INTERNAL_TOKEN__/$go/g" \
  -e "s/__GENERATED_BOOTSTRAP_TOKEN__/$bootstrap/g" \
  .env.local.example > "$tmp"

if grep -q '__GENERATED_[A-Z][A-Z_]*__' "$tmp"; then
  echo "error: .env.local still contains an unreplaced generated placeholder" >&2
  exit 1
fi

chmod 600 "$tmp"
mv "$tmp" .env.local
trap - EXIT
echo "created .env.local (untracked, mode 600)"
