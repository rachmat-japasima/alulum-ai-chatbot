# Production Compose target — WS1 Gate 6

**Status: NOT APPLIED. Gate 6 remains closed and NOT APPROVED.** This directory
defines the owner-approved D1/D10 target (single VPS, Docker Compose, Caddy TLS
reverse proxy, owner-supplied secrets, digest-pinned images, protected manual
release and prior-image rollback) as reviewable code. It does not authorize
DNS/TLS/firewall changes, secret installation, image publication, a deploy, or
any live WAHA/provider/email smoke call. Owner activation is a separate step.

## Files

- `docker-compose.yml` — production services, private networks, volumes,
  healthchecks, no build contexts, digest-pinned image variables, and opt-in
  `bootstrap`/`recovery` profiles. Filesystem knowledge (`fs`) is the default
  shape when only this file is used.
 - `docker-compose.r2.yml` — Compose overlay applied automatically when
   `KNOWLEDGE_STORAGE_DRIVER=r2`. It resets `api`/`knowledge-worker`/
   `knowledge-ocr-worker` volumes so the rendered config has no `knowledgedata`
   top-level volume or local `/var/lib/alulum/knowledge` mount;
   `docker-compose.yml` plus this overlay is the owner-selected R2 production
   profile.
- `Caddyfile` — HTTPS reverse proxy with automatic ACME TLS, HSTS and security
  headers, explicit trusted proxies, ingress header overwrite, public
  `/internal/*` denial, and a single public `/_email/send` route to the
  internal email relay. It also serves the preserved legacy WAHA hostname
  (`https://<WAHA_LEGACY_HOSTNAME>`) to the edge alias `legacy-waha:3000` with
  the host nginx 64 MiB body limit and long timeouts; WAHA keeps its own API
  key/dashboard Basic-auth protection (no Caddy bypass, no new public dashboard
  or published port).
- `email-relay/` — permanent auth/security email HTTPS webhook relay
  (`relay.py`), deterministic no-network unit tests with a fake local Resend
  server (`test_relay.py`), and digest-pinned Python image definition
  (`Dockerfile`). It implements the app `AUTH_EMAIL_WEBHOOK_URL` contract over
  the Resend HTTPS API on port 443 using the owner-supplied `RESEND_API_KEY`; it
  has no dry-run/backdoor flag and never logs request data.
- `.env.example` — placeholder-only owner input contract. No real hostnames,
  credentials, digests, or generated secrets belong in this repository.
- `scripts/deploy/validate-production.sh` — static validation using explicit
  dummy local values; no production contact.
- `scripts/deploy/deploy-production.sh` — applies one immutable release
  manifest and retains `releases/current.env` / `releases/previous.env`.
- `scripts/deploy/rollback-production.sh` — restores `releases/previous.env`
  and archives the rolled-back manifest.
- `scripts/deploy/run-production-job.sh` — runs only the opted-in `bootstrap`
  or `recovery` profile against the active release.
- `.github/workflows/production-release.yml` — manual protected release/rollback
  workflow; builds/pushes immutable app images, records exact candidate SHA and
  digests, and invokes host deploy/rollback only after the `production`
  environment gate.
- `RELEASE-ACCEPTANCE.md` — WS7 owner-facing Gate 6 release acceptance, bounded
  live-smoke control sheet, rollback policy reference, and written waiver
  register template (status NOT APPROVED).
- `BACKUP-RESTORE.md` — encrypted backup/restore, separate private R2 backup
  bucket/prefix, 30-day R2 retention, bounded local staging, checksum
  verification, restore drill, Redis policy, and owner-input runbook (Gate 6
  remains closed).
- `backup.env.example` — placeholder-only backup staging, separate R2 backup
  bucket/prefix/credentials, encryption key, retention, and failure-hook
  configuration contract (legacy local-archive/rsync keys are rejected).
- `MIGRATION-000016-REHEARSAL.md` — WS3 controlled maintenance window,
  000016 rehearsal/rollback policy, guarded dirty-state repair, and owner-input
  runbook (Gate 6 remains closed).

## Topology and security boundaries

- **Public ports:** only `proxy` publishes host `80/tcp` and `443/tcp`.
  PostgreSQL, Redis, API, agent-runtime, WAHA, workers, and one-shot jobs
  publish **no host ports**. Caddy terminates HTTPS and automatically redirects
  HTTP to HTTPS; certificates live in the `caddy-data` volume, not in git.
 - **Networks:** `edge` is the bridge network used by Caddy and by services that
   need public egress (web, agent-runtime, WAHA, and the internal email-relay
   service). Every service attached to `edge` uses a unique static IPv4 address
   on `172.30.0.0/24` (`proxy` `.2`, `email-relay` `.3`, `agent-runtime` `.4`,
   `waha` `.5`, `web` `.6`) so dependency-ordered Compose startup cannot
   allocate a dynamic address collision. Caddy remains pinned at
   `172.30.0.2/32` so Next.js trusts only the Caddy container; validation
   fails closed on dynamic, duplicate, out-of-subnet, or wrong-subnet edge
   addresses. When attached during cutover, the legacy host WAHA container is
   pinned to `172.30.0.10` (`LEGACY_WAHA_EDGE_IP`, outside the Compose pins)
   rather than a dynamic address, so it can never occupy `.2`. `backend` is
   an internal bridge network (`internal: true`) carrying PostgreSQL, Redis,
   API, workers, migrations, bootstrap, recovery, and the backend side of
   web/agent-runtime/WAHA. `egress` is a dedicated non-internal bridge attached
   to `alertmanager` (outbound email SMTP), `blackbox-exporter` (host-gateway
   path for the public TLS probe), `api` + `knowledge-worker` + `knowledge-ocr-worker`
   (R2 knowledge object-storage probe/egress), and
   `knowledge-embedding-worker` (provider embedding calls when enabled);
   `knowledge-ocr-worker` is included only with its opt-in `ocr` profile; it does not carry PostgreSQL,
   Redis, `migrate`, `auth-migrate`, `whatsapp-worker`, WAHA, Prometheus, or
   node-exporter. All observability
   services still publish no host ports, and no service on `backend` publishes
   a port.
 - **Trusted proxies and ingress identity:** Caddy trusts only the
   owner-supplied `CADDY_TRUSTED_PROXIES` (`trusted_proxies static`), deletes
   browser-supplied `X-Alulum-Ingress-Secret` / `X-Alulum-Client-IP`, then
   overwrites them with `AUTH_INGRESS_SECRET` and `{client_ip}`. With the
   Cloudflare-proxied hostname, `CADDY_TRUSTED_PROXIES` is the published
   Cloudflare IPv4/IPv6 CIDR list (space-separated). Next.js trusts only the
   owner-supplied `AUTH_TRUSTED_PROXIES` list for forwarded client IP handling;
   it is `172.30.0.2/32` (the pinned Caddy container only, not the whole edge
   network). `AUTH_INGRESS_SECRET` and `BETTER_AUTH_SECRET` are independent
   owner-generated secrets.
 - **Public denial:** Caddy returns `404` for `/internal` and `/internal/*`
   before proxying. The Go API and ADK service remain private; Go `/internal/*`
   routes still require their service bearer tokens.
 - **Permanent email relay:** Caddy publishes only
   `https://<PRODUCTION_HOSTNAME>/_email/send` (existing hostname path; no new
   DNS/subdomain required) and strips `/_email` before proxying to
   `email-relay:8081` on `edge`. The relay requires the constant-time
   `Authorization: Bearer <AUTH_EMAIL_WEBHOOK_SECRET>` check, rejects wrong
   methods/invalid JSON/oversized bodies/invalid recipients, requires
   `from == AUTH_EMAIL_FROM`, and allows any valid staff/user recipient (no
   fixed allowlist). It sends through the Resend HTTPS API at
   `https://api.resend.com/emails` on port 443 using the owner-supplied
   `RESEND_API_KEY`, enforces an authenticated token-bucket limit (30/minute,
   burst 10) and bounded concurrent sends, bounds pre-auth connections (64
   connections) and enforces a 10s total header deadline plus per-read socket
   timeout before authentication, exposes no host port, and has no production
   dry-run/backdoor switch. `AUTH_EMAIL_FROM` must be a sender on a
   Resend-verified domain and match the configured relay sender. Each accepted
   request performs one provider POST with a bounded timeout; non-2xx,
   malformed/oversized responses, timeouts, and ambiguous submissions return a
   generic 502 and are never automatically retried or duplicated. Alertmanager
   still uses its separate `ALERT_SMTP_*` contract (`smtp.gmail.com:587`). The
   relay health endpoint is internal only; logs/responses contain no secrets,
   API keys, addresses, subjects, categories, or bodies.
- **No test-only production path:** the manifest has no local seed service, no
  `waha-harness`/`embedding-harness`/`ocr-harness`, no `AUTH_E2E_*`, no email
  test capture path, no `WAHA_CONTROL_TOKEN`, and no embedding evaluation/
  verifier toggles. Embedding + hybrid retrieval wiring is env-driven with
  production default `KNOWLEDGE_EMBEDDING_ENABLED=false` (FTS-only) and
  `KNOWLEDGE_EMBEDDING_EVAL_LIVE=false`; provider credentials/base URLs
  (`VOYAGE_API_KEY`, `VOYAGE_API_BASE_URL`, `NEURALWATT_API_KEY`,
  `NEURALWATT_API_BASE_URL`) are injected only into `api` and
  `knowledge-embedding-worker`. `KNOWLEDGE_VERIFIER_ENABLED` is absent.
  Activation is a separate owner-approved operation.

  Media/PDF OCR wiring is also dark by default: `KNOWLEDGE_OCR_ENABLED=false`.
  Shared non-secret policy (`KNOWLEDGE_OCR_PROVIDER=neuralwatt`,
  `KNOWLEDGE_OCR_SERVICE_TIER=flex-35`, `KNOWLEDGE_OCR_PAGE_TIMEOUT=6m`,
  `KNOWLEDGE_OCR_JOB_TIMEOUT=60m`) is injected into both `api` and the opt-in
  `knowledge-ocr-worker` (separate Poppler image built from
  `services/api/Dockerfile.ocr` as `OCR_WORKER_IMAGE`). Worker-only values
  (`KNOWLEDGE_OCR_BASE_URL=https://api.neuralwatt.com`,
  `KNOWLEDGE_OCR_API_KEY` — the shared Neuralwatt key with the same value as
  `NEURALWATT_API_KEY` when activated — `KNOWLEDGE_OCR_MODEL=deepseek-v4.1-flash-flex`,
  concurrency/response/output/inline-image limits, standard rate card,
  `KNOWLEDGE_OCR_FLEX_MULTIPLIER=0.65`, monthly cap/reservation/alert, and
  `KNOWLEDGE_OCR_ENERGY_USD_PER_KWH`) never reach API/web/general workers. The
  worker joins `backend`+`egress` under the opt-in `ocr` Compose profile, with
  read-only root filesystem, all capabilities dropped, no host port, and a
  128 MiB `noexec,nosuid,nodev` `/tmp` tmpfs. It is not started while the flag
  is off; activation is a separate owner-approved Gate 6 after Neuralwatt
  terms/retention/privacy, budget, and the owner-confirmed energy rate
  (`KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00`) are recorded
  (`OCR-ACTIVATION-PREFLIGHT.md`). Migration `000018` and its deploy /
  rollback rules are in `MIGRATION-000018-OCR-LEDGER.md`. `bootstrap` and
  `recovery` are one-shot profiles that run the production Better Auth scripts
  only when explicitly invoked.
- **Secrets:** owner copies `.env.example` to a root-owned runtime file outside
  the repository (recommended mode `0600`), fills values, and never commits it.
  All images in rendered config are checked for `@sha256:<64 hex>` references;
  the manifest has no `build:` contexts. No secret is written into the image,
  repository, workflow output, or CI artifact.

## Owner inputs still required

Do not invent final values. Owner supplies all of these on the target host or
in GitHub repository/environment configuration:

| Area | Required input names | Notes |
|---|---|---|
| Project/origin | `PRODUCTION_PROJECT`, `PRODUCTION_HOSTNAME`, `BETTER_AUTH_URL`, `ACME_EMAIL` | Use a unique project name (never `alulum-local-core`); `BETTER_AUTH_URL` must be the exact `https://<PRODUCTION_HOSTNAME>` origin with no path. |
| Legacy WAHA preservation | `WAHA_LEGACY_HOSTNAME`, `LEGACY_WAHA_CONTAINER` | `WAHA_LEGACY_HOSTNAME` is the existing legacy host WAHA public hostname (non-secret; required, no default, lowercase DNS name distinct from `PRODUCTION_HOSTNAME`; placeholder/empty/malformed/duplicate values fail closed). `LEGACY_WAHA_CONTAINER` is the non-secret legacy host container name (exact value `waha`; default `waha`). Deploy preflight fails closed unless that container is running/healthy, is not in the production Compose project, publishes only `127.0.0.1:3000`, and answers `/ping` 200 with unauthenticated `/` and `/dashboard` still 401/403/404 from the edge-network path. Preflight requires the edge network to be `172.30.0.0/24` and rejects an explicit gateway other than `172.30.0.1` (Docker default when omitted), verifies the fixed legacy address `172.30.0.10` is unused by any other endpoint and distinct from `.2-.6`, attaches non-persistently with `docker network connect --alias legacy-waha --ip 172.30.0.10`, and re-verifies the address and alias before probing; an existing legacy attachment on a conflicting address or without the alias fails closed without being detached. This deploy detaches only the attachment it created when a failed cutover restores host nginx. Its container env, volumes, and paired session are never modified; only its session webhook is changed by the owner-approved `cutover-legacy-waha.sh` step. |
| TLS/proxy | `CADDY_IMAGE`, `CADDY_TRUSTED_PROXIES`, `AUTH_TRUSTED_PROXIES` | Caddy image digest; Cloudflare published CIDR list (space-separated) for `trusted_proxies static` when the hostname is Cloudflare-proxied; Next.js trusted proxy list `172.30.0.2/32` identifying only the pinned Caddy container. If Caddy is directly public, owner selects loopback-only trusted proxies; add real upstream proxy CIDRs only when another edge proxy fronts Caddy. |
| Base images | `POSTGRES_IMAGE`, `REDIS_IMAGE` | Owner-pinned immutable digests; never use mutable tags in production. The retired Compose WAHA service/volume pin is no longer part of the image contract; the canonical WAHA is the host-managed legacy container. |
| Database | `POSTGRES_USER`, `POSTGRES_DB`, `POSTGRES_PASSWORD`, `DATABASE_URL` | Database credentials and matching URL for the production PostgreSQL service. |
| Auth/ingress/email | `BETTER_AUTH_SECRET`, optional `BETTER_AUTH_SECRETS`, `AUTH_INGRESS_SECRET`, `AUTH_JWT_AUDIENCE`, `AUTH_EMAIL_WEBHOOK_URL`, `AUTH_EMAIL_WEBHOOK_SECRET`, `AUTH_EMAIL_FROM`, `RESEND_API_KEY`, optional `AUTH_TRUSTED_ORIGINS` | Independently generated secrets (>=32 characters where applicable); `AUTH_EMAIL_WEBHOOK_URL=https://<PRODUCTION_HOSTNAME>/_email/send`; `AUTH_EMAIL_WEBHOOK_SECRET` shared with the relay bearer check; `AUTH_EMAIL_FROM` must be a sender on a Resend-verified domain and match the configured relay sender; `RESEND_API_KEY` is root-only and sent only to `email-relay`; no Gmail OAuth credentials are required. `AUTH_JWT_AUDIENCE` must match web and Go (use the existing contract value unless owner changes it). |
| Internal service credentials | `AGENT_RUNTIME_SERVICE_TOKEN`, `AGENT_GO_INTERNAL_TOKEN` | Independent random service tokens shared only by the intended Go/Python components; Prometheus receives both only to authenticate its internal API/ADK metrics scrapes. |
| Agent/LLM | `AGENT_LLM_API_KEY`, `AGENT_LLM_MODEL`, optional `AGENT_LLM_API_BASE` | Owner-supplied production provider credentials/model; never test harness values. |
| Embedding/hybrid | `KNOWLEDGE_EMBEDDING_ENABLED`, `VOYAGE_API_KEY`, `VOYAGE_API_BASE_URL`, `NEURALWATT_API_KEY`, `NEURALWATT_API_BASE_URL` | Default `false` (FTS-only); set `true` only for the owner-approved activation. Explicit `true` requires both provider keys and both HTTPS base URLs (loopback HTTP only for local tests). Provider credentials/base URLs are server-only and injected only into `api` and `knowledge-embedding-worker`, which uses `backend`+`egress` for provider calls. `KNOWLEDGE_EMBEDDING_EVAL_LIVE` remains `false`; `KNOWLEDGE_VERIFIER_ENABLED` is absent. Never commit or print provider values. |
| Knowledge OCR/PDF | `OCR_WORKER_IMAGE`, `KNOWLEDGE_OCR_ENABLED=false`, `KNOWLEDGE_OCR_PROVIDER=neuralwatt`, `KNOWLEDGE_OCR_SERVICE_TIER=flex-35`, `KNOWLEDGE_OCR_PAGE_TIMEOUT=6m`, `KNOWLEDGE_OCR_JOB_TIMEOUT=60m`, `KNOWLEDGE_OCR_BASE_URL=https://api.neuralwatt.com`, `KNOWLEDGE_OCR_API_KEY`, `KNOWLEDGE_OCR_MODEL=deepseek-v4.1-flash-flex`, `KNOWLEDGE_OCR_CONCURRENCY=2`, `KNOWLEDGE_OCR_MAX_RESPONSE_BYTES=8388608`, `KNOWLEDGE_OCR_MAX_OUTPUT_TOKENS=4096`, `KNOWLEDGE_OCR_INLINE_IMAGE_MAX_BYTES=20971520`, `KNOWLEDGE_OCR_INPUT_USD_PER_MILLION=0.15`, `KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION=0.015`, `KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION=0.60`, `KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00`, `KNOWLEDGE_OCR_FLEX_MULTIPLIER=0.65`, `KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD=10.00`, `KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD=0.01`, `KNOWLEDGE_OCR_COST_ALERT_USD=8.00` | Default `false`; shared provider/tier/timeout policy goes to API + OCR worker only; worker receives provider key/base/model/rate card/caps only and runs with the opt-in `ocr` profile once enabled. `OCR_WORKER_IMAGE` is the digest-pinned Poppler image built by the release workflow. `KNOWLEDGE_OCR_API_KEY` is the shared Neuralwatt key (same protected-host value as `NEURALWATT_API_KEY`, required only when enabled; never sent to API/general workers/web). `KNOWLEDGE_OCR_ENERGY_USD_PER_KWH=10.00` is the owner-confirmed positive USD/kWh rate; activation validation fails closed on blank, zero, negative, or non-finite values. Monthly cap is UTC calendar month; ledger is metadata-only, immutable, retained at least 24 months, no cascade delete, and migration `000018` down refuses while ledger/OCR rows exist. Activation remains closed pending separate Gate 6 approval and `OCR-ACTIVATION-PREFLIGHT.md`. |
| WhatsApp | `WAHA_API_KEY`, `WAHA_WEBHOOK_SECRET`, `WAHA_SESSION` | Required and placeholder-refused. `WAHA_API_KEY` must be the preserved legacy host WAHA container's API key; `WAHA_SESSION` must be its WORKING session name (no `default` fallback; for this deployment `Al-Ulum-Bot`); `WAHA_WEBHOOK_SECRET` (>=32 chars) is also written as the legacy session webhook HMAC key by `cutover-legacy-waha.sh`. No live pairing or provider call occurs until owner approval. |
| Legacy WAHA app wiring | `WAHA_SESSION`, `WAHA_API_KEY`, `WAHA_WEBHOOK_SECRET` | `whatsapp-worker` sends over `http://legacy-waha-internal:3000` (internal backend alias, distinct from the edge `legacy-waha` alias, no published port); `api` receives HMAC-signed `message`, `message.ack`, `session.status` webhooks at `http://api:8080/webhooks/whatsapp`. Deploy/rollback preflight fails closed unless the legacy session is `WORKING`, the key authenticates, the session's only webhook is that app endpoint with the matching HMAC (verified by hash, never printed), and both internal probes pass. `scripts/deploy/cutover-legacy-waha.sh` snapshots and rewrites the obsolete n8n webhook targets. |
| Knowledge storage | `KNOWLEDGE_STORAGE_DRIVER=r2`, `KNOWLEDGE_R2_ENDPOINT`, `KNOWLEDGE_R2_BUCKET`, `KNOWLEDGE_R2_PREFIX`, `KNOWLEDGE_R2_REGION=auto`, `KNOWLEDGE_R2_ACCESS_KEY_ID`, `KNOWLEDGE_R2_SECRET_ACCESS_KEY` | Selected R2 profile (owner e5889): private knowledge bucket/prefix, `https://` endpoint with no path/query/fragment, static R2 API token with permission `Object Read & Write` scoped only to the private knowledge bucket (includes Read/Write/List/DeleteObject; no account-wide access and no access to the backup bucket). - Root-only credential is injected only into `api`, `knowledge-worker`, and `knowledge-ocr-worker` (the latter only when its opt-in `ocr` profile runs); runtime code does not call Delete, and explicit admin/cleanup tooling is separate. Compensating controls: no public access, immutable keys with conditional PUT, separate private backup bucket/token, usage/errors/quota monitoring, token rotation. Temporary action-scoped credentials with narrower permissions are not implemented and remain a future option only. With `r2`, `knowledgedata` must not exist in the rendered config. `fs` is only the fallback shape when the R2 overlay is not selected. |
| Backup R2 | `BACKUP_R2_ENDPOINT`, `BACKUP_R2_BUCKET`, `BACKUP_R2_PREFIX`, `BACKUP_R2_REGION`, `BACKUP_R2_ACCESS_KEY_ID`, `BACKUP_R2_SECRET_ACCESS_KEY` (root-only backup env, never in production `.env`) | Separate private backup bucket/prefix, distinct from the knowledge bucket, with a static `Object Read & Write` token scoped only to the backup bucket (includes List/Read/Write/Delete needed for retention and verification; no access to the knowledge bucket). Scripts restrict operations to the configured backup prefix. 30-day retention lives in R2; no durable local archive is kept on the VPS. |
| Operations | optional `LOG_LEVEL`, monitoring thresholds | Non-secret operational overrides documented in `.env.example`. |
| Registry/release | GitHub variables `PRODUCTION_REGISTRY_HOST` (use `ghcr.io`), `PRODUCTION_IMAGE_PREFIX`; built-in `GITHUB_TOKEN` (`packages: write`); workflow-injected `API_IMAGE`, `WEB_IMAGE`, `WEB_TOOLS_IMAGE`, `AGENT_RUNTIME_IMAGE`, `EMAIL_RELAY_IMAGE`, `OCR_WORKER_IMAGE` | GHCR push uses the workflow-scoped ephemeral `GITHUB_TOKEN` as `github.actor`; no registry PAT secret is required. Only `PRODUCTION_SSH_PRIVATE_KEY` and `PRODUCTION_SSH_KNOWN_HOSTS` remain as GitHub deploy secrets. The workflow builds/pushes and records immutable digests for all six application/relay/OCR images. |
| SSH deployment | GitHub variables `PRODUCTION_SSH_HOST`, `PRODUCTION_SSH_USER`, optional `PRODUCTION_SSH_PORT`, `PRODUCTION_DEPLOY_DIR`, `PRODUCTION_ENV_FILE`; secrets `PRODUCTION_SSH_PRIVATE_KEY`, `PRODUCTION_SSH_KNOWN_HOSTS` | Absolute deploy directory and root-only env path (no whitespace); use a dedicated deploy identity with only the access needed to run the production scripts and Docker. Pin the host key in `PRODUCTION_SSH_KNOWN_HOSTS`. When a host `nginx.service` owns `80/443` (for example a legacy ingress), the deploy identity also needs non-interactive `sudo -n systemctl` access for `nginx` (`cat`, `is-active`, `is-enabled`, `stop`, `disable`, `enable`, `start`); `ss` must be installed so the cutover can verify port ownership. |
| Bootstrap profile | `AUTH_BOOTSTRAP_TOKEN_EXPECTED`, `AUTH_BOOTSTRAP_TOKEN_SUPPLIED`, `AUTH_BOOTSTRAP_OPERATION_ID`, `AUTH_BOOTSTRAP_EMAIL`, `AUTH_BOOTSTRAP_PASSWORD`, optional `AUTH_BOOTSTRAP_NAME` | One-time production bootstrap only; set in root-only env for the approved run, then remove/rotate. No local seed is used. |
| Recovery profile | `AUTH_RECOVERY_TOKEN_SUPPLIED`, `AUTH_RECOVERY_TOKEN_EXPECTED`, `AUTH_RECOVERY_CONFIRM=RESET_SUPER_ADMIN_MFA`, `AUTH_RECOVERY_EMAIL`, `AUTH_RECOVERY_OPERATION_ID`, optional `AUTH_RECOVERY_REASON` | Offline owner-approved break-glass MFA recovery only; persist/reuse the same operation UUID only for retry. Never expose this as a public endpoint. |

### Resend API setup for application email

The auth email relay uses the Resend HTTPS API at `https://api.resend.com/emails`
on port 443, so the owner provides `RESEND_API_KEY` and sets `AUTH_EMAIL_FROM`
to a sender on a Resend-verified domain. Verify the sending domain (DNS records)
in Resend, create a sending-scoped API key, and place both values only in the
root-only production env. Never log, commit, or paste the API key into chat. No
Gmail account, OAuth client, client secret, or refresh token is required.
Before Gate 6, owner confirms `RESEND_API_KEY` and the verified sender are
present and the relay starts cleanly without sending mail; live send
verification remains a separate approved smoke step.

## Owner activation prerequisites (all must be satisfied before deploy)

1. **Gate 6 owner approval:** owner signs the separate Gate 6 approval record
   (or explicit written exception/waivers); CI/merge/review success is not Gate
   6 approval. The WS0 candidate evidence and Lens review must be tied to the
   exact candidate SHA.
2. **DNS/TLS:** owner creates the public DNS record for `PRODUCTION_HOSTNAME`
   pointing at the VPS; ports `80/tcp` and `443/tcp` must reach Caddy so ACME
   HTTP-01/TLS-ALPN can issue/renew certificates. Do not pre-create a proof
   file or copy private keys into the repository. Verify TLS expiry, renewal,
   and HSTS behavior only after approval.
3. **Firewall/SSH:** provider firewall and host firewall allow only intended
   public ingress (`80/443` through Caddy) and separately secured SSH; block
   all private service ports. Do not change firewall/DNS/TLS as part of this
   code review.
4. **Secrets:** owner installs the runtime env file at
   `PRODUCTION_ENV_FILE` (root-owned `0600`, outside repository), populates
   placeholders, verifies no secret is in git/CI/artifacts, and ensures
   independent values for Better Auth/ingress/service/email/WAHA secrets.
5. **Backup/restore:** backup job using a separate private R2 backup
   bucket/prefix, root-only encryption key, bounded local staging, 30-day R2
   retention, and a tested drill must be available before first production
   data is relied upon. See `BACKUP-RESTORE.md` and `scripts/backup/` for the
   scripts, Redis policy, R2 immutable-key/checksum/no-versioning contract,
   owner inputs, and local fake-R2 drill. `pgdata` and `agentdata` are always
   backed up; `knowledgedata` is included only in `fs` mode and absent in `r2`
   mode. The legacy host WAHA session bind directory
   (`BACKUP_WAHA_SESSION_DIR`, production `/opt/waha/sessions`) is always
   archived as encrypted `waha_sessions.tar.gz.enc` with safe manifest
   inventory/ownership metadata; clean-target restore uses a separate
   `--waha-target-dir` and refuses source/in-place/non-empty targets. The
   retired Compose `wahasessiondata` volume is not treated as legacy WAHA
   session backup.

   **R2 free-tier envelope (owner constraint):** 10 GB-month total storage
   across buckets, 1M Class A operations/month, 10M Class B operations/month,
   free egress. Keep the private knowledge bucket and backup bucket separate;
   backup objects use immutable unique run-id keys because R2 has no object
   versioning, and remote ciphertext checksums are verified before success.
   Do not retain a 30-day local archive on the VPS: the host root disk is
   20 GB (~10.2 GiB free after cleanup), so local backup staging is bounded by
   `BACKUP_STAGING_MAX_BYTES` (default 2 GiB) and removed after each verified
   run or failure. `caddy_data`/`caddy_config` hold TLS material and remain
   protected by host access controls/backups per owner policy.
6. **Migration policy:** WS3 controlled maintenance window, pre-migration
   verified backup, migration 16 rehearsal/rollback policy, and dirty-state
   repair procedure must be approved; see `MIGRATION-000016-REHEARSAL.md` and
   `scripts/backup/rehearse-migration-16.sh`. Never run destructive `down` on
   live data or blindly restore over a dirty database.
7. **Auth/worker/observability prerequisites:** D4 worker/readiness contracts
   (including agent-runtime contract packaging and Redis readiness decision),
   D5 alert/monitoring channel and named owner, and the WS6 dead-letter
   recovery procedure/operator CLI (`/app/dead-letter`, alerts and runbook)
   must be ready; WS6 tooling is reviewable code on branch only (Gate 6 closed,
   no deployment); live WAHA/provider/email smoke remains unverified until
   separately approved (D7/D10).
8. **GitHub protection:** owner creates the GitHub Environment `production`
   with required reviewers (and deployment branch restriction to `master`),
   sets repository variables/secrets above, and confirms branch protection.
   The workflow refuses non-`master` refs but GitHub environment protection is
   still required for manual approval.

## Validation without touching production

Run from the repository/worktree root:

```bash
bash scripts/deploy/validate-production.sh
```

 This creates temporary dummy env values (mode `600`, deleted on exit), validates
 the `fs` default shape (including `knowledgedata`) and the selected `r2` shape
 (`docker-compose.yml -f deployments/production/docker-compose.r2.yml`), verifies
 every rendered image is an immutable `@sha256:<64 hex>` reference, rejects
 build contexts and test/harness services or environment keys, checks only
 `proxy` publishes `80/443`, checks the bootstrap/recovery opt-in profiles,
 ensures `KNOWLEDGE_R2_*` values reach only `api` and `knowledge-worker`, asserts
 the embedding flag/provider env maps only to `api` and
 `knowledge-embedding-worker` (default `false`, explicit `true` render,
 `KNOWLEDGE_EMBEDDING_EVAL_LIVE=false`, verifier absent, provider validation
 fail-closed), and asserts `knowledgedata` is absent in `r2` config. It also runs the email-relay
 deterministic unit tests (auth/method/URL/body/sender/recipient/rate/Resend
 API success/error/timeout/malformed response; local fake server only) and asserts
 the `/_email/send` Caddy route, relay hardening, and
 no public relay port. Negative knowledge R2 config
 cases (missing fields, invalid driver, non-loopback HTTP, path endpoint,
 traversal prefix, placeholders) must fail without printing endpoint/bucket/key/
 secret values. It also validates `backup.env.example` and validates
 `Caddyfile` with Caddy's `validate` adaptor using `--network none`. It does not
 contact any production endpoint and prints no rendered secrets. The Caddy
 validator image defaults to `caddy:2-alpine` and can be overridden with
 `CADDY_VALIDATOR_IMAGE` in CI. Network membership is pinned with negative
 cases (`api`, `knowledge-worker`, and `knowledge-embedding-worker` must be
 `backend`+`egress`; no service may gain unlisted `egress`/`edge` membership),
 the legacy WAHA env is pinned proxy-only, and
 `scripts/deploy/test-ingress-cutover.sh` runs fake-docker/fake-systemd cutover
 tests (phase-1 failure leaves nginx serving, legacy WAHA upstream failure,
 stopped-container, or attach failure leaves nginx serving and detaches, proxy
 failure restores nginx and detaches legacy WAHA, detach failure still restores
 nginx and reports the error, success leaves Caddy owning `80/443` with the
 `legacy-waha` alias attached, nginx is never started while `80/443` are
 bound, no-host-nginx and rollback cases pass).
 `scripts/deploy/test-deploy-failure-diagnostics.sh` runs fake-docker tests for
 failure diagnostics: failed/restarting/unhealthy state, exit/OOM/restart/health,
 redacted bounded logs, total size cap, timeout/log-failure best-effort, and
 rollback continuing after diagnostics failure.

Manual read-only preflight on the target (after owner activation approval
only; never print env values):

```bash
 docker compose -f /owner/path/docker-compose.yml \
  -f /owner/path/docker-compose.r2.yml \
  --env-file /owner/path/releases/current.env config --quiet
```

Use the `.r2.yml` overlay when `KNOWLEDGE_STORAGE_DRIVER=r2`; the deploy script
selects it automatically from the merged release env.

For an owner-supplied base file plus a release manifest, the deploy script
validates and uses a private temporary merged env and deletes it on exit.

## First deploy and bootstrap/recovery (owner-approved activation only)

The protected workflow is `.github/workflows/production-release.yml`. It runs
only on `master` and requires the protected `production` GitHub Environment
review. Use "Run workflow" with:

- `operation=release`
- `candidate_sha=<exact 40-hex master commit SHA>`

 It validates the manifest with dummy values, builds and pushes the six app
 images (`API_IMAGE`, `WEB_IMAGE`, `WEB_TOOLS_IMAGE`,
 `AGENT_RUNTIME_IMAGE`, `EMAIL_RELAY_IMAGE`, `OCR_WORKER_IMAGE`) by exact candidate SHA, resolves their immutable
`@sha256` digests into a release manifest artifact, and only after environment
approval snapshots the active deployment inputs before uploading candidate
files. The snapshot is stored under
`PRODUCTION_DEPLOY_DIR/releases/deployment-snapshots/<active-sha>/` with
`META`, `SHA256SUMS`, and copies of the active Compose/R2/Caddy files,
`scripts/deploy/`, `observability/` files (excluding runtime `textfile/`), and
`scripts/observability/`; the workflow verifies it before overwriting any
active file, and `deploy-production.sh` verifies it again before apply. The
workflow then uploads the candidate deployment files and manifest to
`PRODUCTION_DEPLOY_DIR` and runs `deploy-production.sh` over SSH. The workflow
summary/artifact records the exact candidate SHA and manifest hash; on a failed
apply it also records a bounded, redacted failure-diagnostics block (safe
container state/health plus recent logs) before automatic rollback. It never
prints env values, secrets, message/document content, or embeddings.

Manual equivalent command shape on a host where the deploy files and release
manifest are present (set owner paths; no secret value on the command line).
Before replacing active deployment files with candidate files, snapshot the
active inputs while `releases/current.env` still names the active release:

```bash
export PRODUCTION_DEPLOY_DIR=/owner/production/dir
export PRODUCTION_ENV_FILE=/owner/production/dir/production.env
bash scripts/deploy/snapshot-deployment-files.sh "$PRODUCTION_DEPLOY_DIR"
# Then place the candidate deployment files and immutable release manifest.
CONFIRM_PRODUCTION_DEPLOY=1 \
  bash scripts/deploy/deploy-production.sh \
  /owner/production/dir/releases/<candidate-sha>.env
```

`deploy-production.sh` refuses to apply when `current.env` exists and its
verified deployment snapshot is missing or invalid (fail-closed before
compose/migrations). A first deploy with no `current.env` skips the snapshot.

 The deploy script:

1. refuses without `CONFIRM_PRODUCTION_DEPLOY=1` and checks all image references
   are immutable digests;
2. validates the composed config and pulls the exact digest images;
3. **phase 1 (current ingress keeps serving):** runs
   `docker compose up -d --wait --wait-timeout 600` for every non-profile
   service except `proxy`, so `migrate` and `auth-migrate` one-shots and all
   API/web/worker/observability healthchecks run while host nginx (or the
   active release's Caddy proxy) still owns `80/443`. A failure here never
   stops host ingress;
4. **phase 1b (legacy WAHA preflight) and phase 2 (ingress cutover):** after
   phase 1, the deploy validates `WAHA_LEGACY_HOSTNAME`, checks the legacy host
   WAHA container (`LEGACY_WAHA_CONTAINER`, default `waha`) is running/healthy,
   is not in the production Compose project, and publishes only
   `127.0.0.1:3000`. Before any network change it verifies the legacy WAHA app
   wiring read-only through `127.0.0.1:3000`: `WAHA_API_KEY` must
   authenticate, `WAHA_SESSION` must be `WORKING`, and the session's only
   webhook must already be `http://api:8080/webhooks/whatsapp` with events
   `message,message.ack,session.status` and the `WAHA_WEBHOOK_SECRET` HMAC
   (run `cutover-legacy-waha.sh apply` first; legacy n8n targets or ambiguous
   state fail closed). It also validates the edge network subnet/gateway and
   that the fixed legacy address `172.30.0.10` is unused by other endpoints
   and outside the `.2-.6` Compose pins; then attaches that container
   non-persistently to the edge network with
   `docker network connect --alias legacy-waha --ip 172.30.0.10` and probes
   the exact route Caddy will use from the edge-network `web` container (alias
   resolves only to the legacy edge address, `/ping` returns 200, and
   unauthenticated `/` and `/dashboard` are 401/403/404). It then attaches the
   same container to the internal `backend` network under alias
   `legacy-waha-internal` (distinct from the edge alias so `web`, which joins
   both networks, still resolves `legacy-waha` to one edge address; no static
   IP, fails closed on alias conflicts or a pre-existing attachment without
   the alias) and probes both private directions:
   `whatsapp-worker` -> `http://legacy-waha-internal:3000/ping` and legacy container ->
   `http://api:8080/health/live`. After the ingress cutover commits, the deploy
   removes the retired unpaired Compose WAHA container (`docker rm -f`, keeping
   named volumes). A pre-existing legacy attachment
   on a different edge address or without the alias fails closed and is never
   detached by this deploy. A legacy WAHA
   container cannot be reached over host.docker.internal because the host
   listener is loopback-only; the alias attachments leave its env, volumes,
   session, and configuration untouched. Any preflight failure aborts before
   nginx changes (detaching the edge/backend attachments if this deploy
   created them). Immediately
   before the proxy can bind `80/443`, the deploy records host nginx
   `is-active`/`is-enabled`, stops and disables only `nginx.service`, then runs
   `docker compose up -d --wait --wait-timeout 600 proxy`. On success the proxy
   owns `80/443`, serves both `PRODUCTION_HOSTNAME` and `WAHA_LEGACY_HOSTNAME`,
   host nginx stays stopped and disabled, and the `legacy-waha` alias stays
   attached. If the proxy fails or does not end up bound to both `80` and
   `443`, the recorded nginx state is restored (also by the script EXIT trap on
   catchable exits) and the alias detach is attempted, so public ingress is not
   left down. Host nginx is never started while any of `80/443` is already
   bound, and the legacy WAHA container is never stopped, recreated, or
   reconfigured;
5. on success saves the release as `releases/current.env` and retains the
   prior `releases/previous.env`;
6. on failure leaves `current.env` unchanged, prints bounded/redacted diagnostics
   for failed, restarting, or unhealthy project containers (state/exit/OOM/
   restart/health/error plus at most 12 recent redacted log lines per selected
   container, hard-capped to 16 KiB) before rollback, then attempts automatic
   rollback to `releases/current.env` if it existed: it verifies the previous
   manifest's images and deployment snapshot, applies the schema compatibility
   guard, restores the previous deployment files, verifies the previous API's
   exact schema readiness, and applies the previous manifest (the rollback
   applies the same two-phase cutover and leaves the last active ingress path
   serving), and exits non-zero. Diagnostics are best-effort with a hard timeout
   (default 5s); capture failure/timeout never blocks rollback or hides the
   original failure. A failed snapshot/schema/file guard fails closed with
   fixed markers plus bounded redacted diagnostics; no data is deleted.

Host ingress ownership notes:

- The prior checklist wording "wait for Compose `proxy` to be healthy, then stop
  host nginx" is impossible: the proxy publishes `80:80`/`443:443`, so it cannot
  become healthy while host nginx holds those ports. The two-phase deploy above
  is the supported order: non-proxy services healthy → stop+disable host nginx
  → start proxy → proxy healthy owns `80/443`.
- The legacy host WAHA hostname is preserved by the Compose Caddy proxy during
  the cutover: `https://<WAHA_LEGACY_HOSTNAME>` gets its own Caddy site block
  with automatic ACME TLS, HSTS/security headers, the 64 MiB body limit, and
  `reverse_proxy legacy-waha:3000`. WAHA keeps its own API-key/dashboard
  Basic-auth protection; Caddy does not add a dashboard bypass, new public
  dashboard, or new published port. The deploy attaches the running legacy
  container to the edge network non-persistently (explicit address
  `172.30.0.10`, alias `legacy-waha`, never the retired Compose `waha` service
  name) and removes that attachment only when a failed cutover restores host
  nginx and this deploy created it.
  The legacy container is never stopped, removed, recreated, or reconfigured;
  its network attachments are idempotent and reversible. Its session webhook is
  changed only by the owner-approved `cutover-legacy-waha.sh` step. Caddy obtains a new
  certificate for `WAHA_LEGACY_HOSTNAME` through ACME once it owns `80/443`;
  the old host nginx vhost files remain on the host untouched for rollback.
  Retiring the legacy host WAHA and its temporary attachment is a separate
  owner-approved cutover.
- `api` and `knowledge-worker` join the non-internal `egress` network for R2
  object storage, and `knowledge-embedding-worker` joins it for provider
  embedding calls when enabled (all stay on `backend` for internal dependencies);
  `alertmanager` (SMTP) and `blackbox-exporter` (public TLS probe via
  host-gateway) are the only other egress members. `validate-production.sh`
  pins that membership.

**First production bootstrap (no local seed):**

After the stack is healthy and the owner has installed the one-time
`AUTH_BOOTSTRAP_*` values in the root-only `PRODUCTION_ENV_FILE`:

```bash
CONFIRM_PRODUCTION_BOOTSTRAP=1 \
PRODUCTION_DEPLOY_DIR=/owner/production/dir \
PRODUCTION_ENV_FILE=/owner/production/dir/production.env \
  bash scripts/deploy/run-production-job.sh bootstrap
```

This runs `npm run auth:bootstrap` in the `bootstrap` profile against the
active release. It creates the first production Super Admin through the
production auth flow (no local seed script, no deterministic test capture, no
test toggles). Remove/rotate the one-time `AUTH_BOOTSTRAP_*` values after
completion; keep only the production secrets needed by the running services.

**Offline break-glass MFA recovery (only when needed):**

Install one-time `AUTH_RECOVERY_*` values in the root-only env and run:

```bash
CONFIRM_PRODUCTION_RECOVERY=1 \
PRODUCTION_DEPLOY_DIR=/owner/production/dir \
PRODUCTION_ENV_FILE=/owner/production/dir/production.env \
  bash scripts/deploy/run-production-job.sh recovery
```

`AUTH_RECOVERY_CONFIRM` must be exactly `RESET_SUPER_ADMIN_MFA`; reuse
`AUTH_RECOVERY_OPERATION_ID` only to retry the exact same interrupted
operation. The recovery command is offline/profile-only, never exposed as an
HTTP route. Remove one-time recovery values after the operation and follow the
existing P8.4-C recovery runbook for operator/evidence rules.

**Legacy WAHA wiring cutover (Gate 6, owner-approved):** the preserved legacy
host WAHA session (`WAHA_SESSION=Al-Ulum-Bot` for this deployment) is the
single canonical WhatsApp endpoint. The production Compose `waha` service is
retired; `whatsapp-worker` resolves `http://legacy-waha-internal:3000` over the private
`backend` alias and legacy WAHA posts HMAC-signed webhooks to
`http://api:8080/webhooks/whatsapp`. Before deploying the release:

1. Owner aligns `WAHA_API_KEY` in the root-only production env with the legacy
   container's API key (a mismatch fails preflight with `api_key_mismatch`),
   sets `WAHA_SESSION=Al-Ulum-Bot`, and keeps the 32+ character
   `WAHA_WEBHOOK_SECRET`.
2. Run the read-only preflight on the host (no mutation, no secrets printed):
   ```bash
   PRODUCTION_DEPLOY_DIR=/owner/dir PRODUCTION_ENV_FILE=/owner/dir/production.env \
     bash scripts/deploy/cutover-legacy-waha.sh preflight
   ```
   `webhooks_state=obsolete` means the known n8n targets are present and ready
   to replace; `webhooks_state=ambiguous` fails closed and needs owner review.
3. With owner approval, apply the webhook cutover:
   ```bash
   CONFIRM_LEGACY_WAHA_CUTOVER=1 PRODUCTION_DEPLOY_DIR=/owner/dir \
     PRODUCTION_ENV_FILE=/owner/dir/production.env \
     bash scripts/deploy/cutover-legacy-waha.sh apply
   ```
   This verifies the backend DNS/probes, saves a root-only (600) snapshot of
   the full prior session config under `<deploy-dir>/legacy-waha-cutover/`,
   rewrites the session webhook to the single app endpoint with HMAC, verifies
   the readback, and waits for the session to return to `WORKING`. WAHA's
   session PUT stops and restarts the running session (`session.status` event)
   without unpairing, logging out, stopping the container, or touching its
   volumes. The obsolete n8n targets are removed for this session only; n8n
   itself is not changed. A re-run is idempotent (`already_configured`).
4. Run `bash scripts/deploy/cutover-legacy-waha.sh verify` (read-only) after
   the deploy: session `WORKING`, app-only webhook + HMAC, backend alias
   attached, both internal probes pass.
5. Rollback (owner-approved) restores the exact snapshot webhook config and
   detaches the backend attachment only when `apply` created it; it never stops
   or deletes the legacy container, session, or volumes:
   ```bash
   CONFIRM_LEGACY_WAHA_ROLLBACK=1 PRODUCTION_DEPLOY_DIR=/owner/dir \
     PRODUCTION_ENV_FILE=/owner/dir/production.env \
     bash scripts/deploy/cutover-legacy-waha.sh rollback
   ```
6. Post-cutover checks: monitoring freshness (`channels.updated_at` refreshed by
   `session.status` + the worker status heartbeat), `webhook_events` receives
   app events, no duplicate reply from n8n targets, and the retired Compose
   WAHA container is absent. Do not delete the host legacy WAHA session bind
   mount or the retired `wahasessiondata` volume.
- **Legacy WAHA backup coverage:** the legacy WAHA session lives in the host
  container's `/app/.sessions` bind mount (`/opt/waha/sessions` on the host);
  `scripts/backup` archives it as encrypted `waha_sessions.tar.gz.enc` when
  `BACKUP_WAHA_SESSION_DIR` is configured in the root-only backup env. The
  root operator installs/updates root-owned `scripts/backup` separately (the
  protected production-release workflow does not install or modify it);
  clean-target restore requires a separate `--waha-target-dir`. The retired
  Compose `wahasessiondata` volume is not a backup of the legacy session and is
  not archived.

**WAHA pairing and live smoke:** first WAHA session/QR pairing, provider/LLM
calls, email delivery, and admin browser/a11y live evidence are separate
owner-approved Gate 6/WS7 steps. Do not expose WAHA dashboard/ports publicly;
perform an approved bounded pairing/verification path and record only safe
evidence (never QR/session material, message text, or credentials).

## Rollback to the previous immutable image set

After a verified deploy, `releases/current.env` is active and
`releases/previous.env` is the prior known-good immutable set. Owner-approved
rollback command shape:

```bash
CONFIRM_PRODUCTION_ROLLBACK=1 \
PRODUCTION_DEPLOY_DIR=/owner/production/dir \
PRODUCTION_ENV_FILE=/owner/production/dir/production.env \
  bash scripts/deploy/rollback-production.sh
```

The protected workflow can run the same operation with `operation=rollback`
(leave `candidate_sha` empty); it resolves **no build**, does **not** upload or
overwrite active deployment files, invokes the host rollback under the
`production` GitHub Environment gate, and uploads a record artifact containing
`rolled_back_from_candidate_sha` and `rollback_candidate_sha`. Because the
rollback operation runs the resident host rollback helper, hosts deployed
before the rollback-compatibility fix (pre-PR-71) still run their older helper
until a release deployment installs the new scripts or an owner-approved
root-owned install updates them; those older helpers do not restore prior
deployment files or apply the schema guard. Verify the active helper is the
snapshot-aware version before relying on `operation=rollback`, or run the
owner-approved release workflow once to install it.

The rollback script validates the previous manifest's immutable digests and
deployment snapshot keyed by the previous SHA
(`releases/deployment-snapshots/<previous-sha>/`), checks previous image
availability and safely pulls any missing digest-pinned manifest image before
applying, applies the schema compatibility guard, restores the previous
Compose/R2/Caddy/deploy scripts/observability files before composing, verifies
the previous API's `migrate -direction verify` reports exact schema 16, then
recreates the active stack with `docker compose up -d --wait`. If a previous
image is still unavailable after the pull attempt, rollback fails closed with
`rollback_previous_image=unavailable`, `rollback_previous_images=unavailable
action=pull_target_manifest_images`, and
`rollback_failed=previous_image_unavailable
action=pull_target_manifest_images_failed`; the operator must restore registry
access or the image, then retry, with no schema change or file restore applied.
It archives the rolled-back manifest as `releases/rolled-back-<UTC>.env`, moves
the prior manifest to `current.env`, and removes `previous.env`. Restoring the
 previous files is required for bundle compatibility (for example the
pre-Resend SMTP `email-relay` image and Compose env). It uses the same
two-phase cutover/legacy-WAHA preflight as deploy: over an already-cut-over
Caddy ingress it keeps the existing `legacy-waha` alias and leaves host nginx
untouched; if a rollback cutover fails and restores host nginx, the alias it
attached is detached and the host nginx state is restored.

Schema migrations 000017 and 000018 are handled deterministically: the rollback
queries the running `postgres` service with `docker compose exec -T postgres
sh -eu -c` and `PGPASSWORD`/`POSTGRES_USER`/`POSTGRES_DB` from the container
environment (`psql -X -A -t -F "|" -v ON_ERROR_STOP=1`), reading
`schema_migrations` and counting `knowledge_ingestion_jobs` with
`job_kind='ocr'`; it never starts a serverless one-off postgres container. For
schema 18 it separately reads `SELECT count(*) FROM knowledge_ocr_cost_ledger`
using the running service. A clean schema 17 with zero OCR jobs runs the
candidate image's `/app/migrate -direction down -steps 1`; a clean schema 18
with zero OCR jobs and zero ledger rows runs `-steps 2`; both recheck schema 16
and no OCR jobs. A dirty schema, any OCR job, any ledger row at schema 18, an
unproven/unsupported schema state, or a failed down migration fails closed
before restoring files or applying the previous release, emits fixed markers
plus bounded redacted diagnostics, and never deletes data. A clean schema 16
release skips down migration (ordinary release rollback). It never removes
volumes and never changes production data automatically. Follow WS3/D3 policy:
if migration 000016 has run and takeover/application data exists, prefer
forward-fix or verified backup restore; do not blindly run destructive
migration-down or volume deletion. Migration 000018 deploy/retention/rollback
preconditions are in `MIGRATION-000018-OCR-LEDGER.md`. A failed automatic
rollback during deploy exits non-zero and requires owner/operator review
(restore procedure WS2/WS3).

## Known cross-bot dependencies before first production activation

- WS4: agent-runtime contract schema packaging (`AGENT_CONTRACTS_DIR`) and
  final worker readiness/health contract review; this WS1 manifest already uses
  `/health/ready` for agent-runtime and explicit healthchecks for workers.
- WS2/WS3: verified backup/restore drill (`BACKUP-RESTORE.md`) and migration 16
  maintenance/rehearsal policy (`MIGRATION-000016-REHEARSAL.md`) must exist
  before first deploy.
- WS5/WS6: monitoring/alert channel + owner; observability stack, WS6
  dead-letter `/app/dead-letter` operator CLI, dead-letter alerts and triage
  runbook are in the repo as reviewable code only (Gate 6 closed, not
  deployed). Owner approval is still required for SMTP activation, the
  synthetic test alert, and any production dead-letter action.
- WS7: bounded live WAHA/LLM/email/admin smoke approvals and evidence.
- **Gate 6 owner approval** and any owner waivers remain closed until signed in
  the Gate 6 record; this directory must not be applied from a code merge alone.
