# Gate 6 WS7 — Admin Browser/A11y Evidence Plan and Waiver Template

**Project:** alulum-ai-chatbot
**Item:** #391 (WS7 Gate 6 readiness; parent #382)
**Scope:** Docs-only plan and templates. No browser run, deployment, live call, or code change is performed by this document.
**Gate status:** Gate 4 (push/PR), Gate 5 (merge), and Gate 6 (deploy) remain **CLOSED / NOT APPROVED**.
**Exact candidate SHA:** `<FINAL_CANDIDATE_SHA>` — **not frozen at time of writing (2026-12-27)**. Do not fill this with an earlier commit. The base of this document branch (`4a736102b575afb8f64533751fbe240b48161d0a`, WS6 head) is **not** a release candidate.
**Related inputs:** `/tmp/item382-gate6-blocker-plan-20261226.md` sections WS7 and D7; item #391 done-means; owner decisions D1–D11 accepted 2026-12-26.
**Related WS7 documents (separate branches, pending merge in final candidate):** `docs/delivery/GATE6-WS7-LIVE-SMOKE-MATRIX.md` (Anvil) and `deployments/production/RELEASE-ACCEPTANCE.md` (Rig). If those files are not present in the current checkout, treat them as cross-WS7 references pending merge.

---

## 1. Status and preconditions

| Item | Current state |
|---|---|
| Gate 4 / Gate 5 / Gate 6 | **CLOSED / NOT APPROVED** |
| Final candidate SHA | **NOT FROZEN** — placeholder `<FINAL_CANDIDATE_SHA>` |
| Admin browser/a11y evidence at exact candidate | **NOT RUN / NOT CLAIMED** (no final candidate exists yet) |
| Hosted CI admin browser/a11y suite | **NOT RUN** — see evidence below |
| Local deterministic browser/a11y evidence | Allowed only with explicit owner approval under **D7** (or a written owner waiver per section 6) |
| Live / production / owner-stack calls | **Not permitted** for this workstream; deterministic disposable stack only |

### Why this is needed

D7 accepts admin browser + a11y evidence **at the exact candidate** as part of WS7. Local deterministic evidence can count **only if explicitly approved by the owner**; hosted versus local must be recorded. The owner may instead issue a written waiver naming the area, rationale, residual risk, and exact Gate 6 scope limitation. Prior evidence from #383 is historical and does not satisfy the exact-candidate requirement (section 5).

### Hosted CI gap (read from this tree)

- `.github/workflows/ci.yml` job `frontend` runs only `npm test`, `npm run lint`, `npm run typecheck`, and `npm run build` in `apps/web`. No Playwright, no axe.
- `.github/workflows/ci.yml` job `p84-b1-auth-e2e` runs `scripts/ci/p84-b1-auth-e2e.sh`, which executes `npx playwright test --grep "@${phase}"` (`@restart-phase-1` and `@restart-phase-2`). The only tagged specs are `apps/web/e2e/auth.spec.ts`, `apps/web/e2e/conversations.spec.ts`, and `apps/web/e2e/restart-phase2.spec.ts`. `apps/web/e2e/admin-mvp.spec.ts` has **no tags** and is not selected.
- `.github/workflows/ci.yml` job `local-stack` runs `ACCEPT_RESET=1 bash scripts/local/acceptance-admin.sh` (deterministic **API-level** admin acceptance) and guard checks, but no browser suite and no axe scan.
- No workflow references `admin-mvp.spec.ts` or runs a runtime axe scan.
- Therefore hosted CI **cannot currently produce admin browser/a11y evidence**. Adding the admin browser/a11y suite to CI is a recommended follow-up, **not implemented here**.

### Preconditions before any exact-candidate run

1. Owner has frozen the exact final candidate SHA and named the scope (committed suite only, expanded matrix, or partial/full waiver).
2. Owner has given explicit D7 approval for **local deterministic** evidence at that SHA, or a written waiver is signed (section 6).
3. Runner and observer are named; evidence location is outside the repo and home directory.
4. Disposable deterministic stack only: deterministic ADK, fake WAHA/embedding harness, `KNOWLEDGE_EMBEDDING_ENABLED=false` (FTS-only), no live WAHA/provider/email, no production or owner-stack access.
5. Worktree is clean at `<FINAL_CANDIDATE_SHA>`; no uncommitted edits.
6. Evidence contains no secrets, TOTP secrets/backup codes, passwords, session cookies/storage state, real PII, or provider tokens.

---

## 2. Coverage matrix — what actually exists

There are two distinct coverage sources, and they must not be conflated:

- **Committed suite:** `apps/web/e2e/admin-mvp.spec.ts` (3 Playwright tests). This is the only admin browser test in the repo. It mocks `/api/v1/**` admin responses via `page.route` using fixtures in `packages/contracts/mocks/admin-mvp/`, but logs in against the real web/API stack. It has **no axe scans** and **no passing screenshots**.
- **Historical expanded harness:** the #383 one-off matrix script (`/tmp/alulum-pr27-v383-evidence-forge-20261226/tooling/matrix.mjs`) ran 32 scenarios per engine (Chromium + Firefox) at `b72676f`. It is **not committed to the repo**, so it is not automatically rerunnable and does not count as exact-candidate evidence.

### 2.1 Routes and surfaces

| Route / surface | Committed `admin-mvp.spec.ts` | Historical #383 harness (not in repo) | Gap for exact-candidate WS7 evidence |
|---|---|---|---|
| `/login`, auth gate | Real UI login in all 3 tests; waits for `/dashboard` (email/password only) | Admin login with TOTP challenge; staff login without MFA | No invalid credentials, rate-limit, access-denied, onboarding, or session-expiry browser coverage in admin suite |
| `/login/two-factor`, `/login/mfa-setup` | Not covered; login helper has no TOTP step | Admin MFA login exercised; enrollment performed once in disposable stack | Enrollment/TOTP procedure is not committed; see 3.4 identity gap |
| `/dashboard` | Waited for after login only; no content/state/layout assertions | Landing page after login; h1 asserted | No dashboard content, empty/error/loading, responsive, dark, or axe coverage |
| `/admin/conversations` (inbox) | Test 1: heading `Percakapan`, fixture row, `Unit belum terdeteksi`, Assignee filter enabled/select/clear; horizontal overflow at `360x800` and `1280x800`. Test 3: assignees 503 error notice → filter disabled; assignees-empty state in reassign dialog | 6 viewports light (360x800, 390x844, 768x1024, 1024x768, 1280x800, 1920x1080), 2 dark (360/1280), loading skeleton, 503 error + retry, empty list, assignees error; axe at 360/1280 light + 360/1280 dark | Committed suite: 2 viewports only, no axe/dark/loading/empty/error-retry; historical: axe only on 360/1280 |
| `/admin/conversations/[id]` — detail, takeover, reply, reassign, return-to-AI, assign-unit | Test 1: fixture detail starts already in human mode (`mode = "human"` in mock), reply submit, reassign dialog (radios, disabled/enabled submit, focus checks, captured idempotency key/revision, success notice), return-to-AI confirmation. Test 3: reassign dialog assignees error → retry → empty; Escape closes dialog | AI → `Ambil alih` → human mode → reply → reassign dialog → Escape → return-to-AI; screenshot of AI/human/reassign states | Committed suite never clicks `Ambil alih`; no reply-failure assertion (mock hook `__setReplyFailOnce` exists but is unused); no assign-unit dialog; no 404 detail state; no axe; no dark/multi-viewport. Historical: only 1280 viewport, no axe |
| `/users`, `/users/[id]` — users, roles, assignments | Not covered | Only forbidden checks: staff → `/users` denied; unit-scoped administrator → `/users` denied (`Akses ditolak`) | No positive users list, role catalog, user detail/assignments, or create/update assignment coverage in committed suite or #383. Earlier `acdea8f` evidence had screenshots for these with `super_admin`, but that is historical and not in repo |
| `/audit` | Test 2: heading `Log Audit`, expand row, `Metadata aman (hasil redaksi API)`, redacted `conversation_id`, `MUST_NOT_APPEAR` absent. Runs after the monitoring width loop (implicitly `1280x900`); no explicit overflow assertion | 1280 light/dark + 360 light, axe at 1280 light/dark, empty state, forbidden staff | Error state not covered; committed suite has no axe and no overflow check on audit; historical only 360 + 1280 |
| `/monitoring` | Test 2: `monitoring-partial.json` → `Status sebagian`, `REDIS_UNAVAILABLE`, `OFF / FTS-only`; overflow at widths 360, 768, 1280 (height 900) | Partial snapshot at 1280 light/dark + 360 light; axe at 1280 light/dark; 503 error + retry | **Healthy (`ok`) and degraded states are not browser-covered** in committed suite or #383 (API-level coverage exists in `scripts/local/acceptance-admin.sh`; earlier `acdea8f` had screenshots but is historical). Stale WAHA is only part of the partial fixture |
| `/ai` (`settings.manage`) | Not covered | Not covered | Not covered |
| `/conversations/[id]` owner human-mode UI | Not covered | Not covered | Not covered in #383; earlier `acdea8f` had owner-conversation screenshots (historical) |
| `/knowledge*` | Separate suite `apps/web/e2e/knowledge.spec.ts` (6 viewports + historical axe evidence) | Not part of #383 admin matrix | Outside this admin-mvp suite; its own evidence trail must not be merged into admin browser/a11y claims |

### 2.2 Roles and permissions

| Role / identity | Committed suite | Historical #383 | Notes / gaps |
|---|---|---|---|
| `super_admin` (system scope) | Not explicitly exercised | Not exercised positively | Only `administrator` and `authorized_staff` were in #383. New exact-candidate run should cover `/users` and `/users/[id]` with `super_admin`, or explicitly waive |
| `administrator` (unit scope) | Intended admin identity, but **login/MFA precondition gap** (3.4) | Login with TOTP; inbox/detail/monitoring/audit; forbidden `/users` | Needs MFA per `services/api/internal/auth/jwt_authenticator.go` (`principalRequiresMFA`: `super_admin`, `administrator`) |
| `authorized_staff` (unit scope) | Default `staff-a@alulum.test` is seeded as `e2e_staff`, not `authorized_staff` (see 3.4) | Login without MFA; forbidden `/monitoring`, `/audit`, `/users` | Migration `000016` grants `authorized_staff` admin conversation permissions (`admin_read`, `takeover`, `reassign`, `return_to_ai`, `admin_reply`; not `assign_unit`) — this is not covered in either suite |
| Unauthenticated / forbidden redirects | Not covered | Permission-denied pages for staff/admin `/users` | No unauthenticated redirect or access-denied page assertions in admin suite |
| Mock-based positive identity (`e2e_staff`) | `apps/web/e2e/setup.ts` seeds `staff-a`/`staff-b` with `e2e_staff` permissions: `conversations.create/read/reply`, `education_units.read`, `knowledge.read/create/review/publish` — **lacks** `conversations.admin_read`, `conversations.admin_reply`, `conversations.reassign`, `conversations.return_to_ai`, `monitoring.read`, `audit.read` | Not used | Default `E2E_ADMIN_EMAIL` therefore cannot pass `PermissionGate` on admin pages without a disposable test fixture |

### 2.3 Viewports, engines, states, and a11y

| Dimension | Committed `admin-mvp.spec.ts` | Historical #383 | Gaps to record honestly |
|---|---|---|---|
| Viewports | Inbox: `360x800`, `1280x800`; monitoring widths 360/768/1280 at height 900; detail at `1280x800` (test 1) or Playwright default `1280x720` (test 3); no `390x844`, `1024x768`, `1920x1080` | Inbox: all 6 required viewports; monitoring/audit: 1280 light/dark + 360 light; detail: 1280 | Committed suite does not cover the memory test viewport set (360x800, 390x844, 768x1024, 1024x768, 1280x800, 1920x1080); #383 covered all 6 for inbox only |
| Engines | **Chromium only** (no `projects`/`browserName` in `apps/web/playwright.config.ts`; Playwright default) | Chromium + Firefox (32/32 each) | **WebKit/Safari still GAP** (host EGL/MiniBrowser limitation in #383). Committed suite has no Firefox. Touch/device presets, orientation, real mobile hardware unverified |
| Dark mode | None | Inbox 360/1280, monitoring 1280, audit 1280 | Committed suite has none; #383 did not cover detail/users dark |
| Zoom 200% | None | Inbox list/detail, monitoring, audit at `640x400` @ 2x DPR | Committed suite has none; #383 did not cover users or all surfaces |
| Loading states | None | Inbox skeleton `[role=status][aria-label="Memuat data"]` | Monitoring loading, detail loading, users loading not asserted |
| Error/retry states | Assignees 503/empty (inbox + dialog) | Inbox 503 retry, detail 404, monitoring 503 retry, assignees 503 | Audit error, users error, detail message error, reply 503, reassign POST failure, unit-assign errors not covered |
| Empty states | Assignees-empty dialog | Inbox empty, audit empty | Users empty, monitoring n/a, dashboard states not covered |
| Axe runtime scans | **0** — no axe import/injection; no `axe-core` in `apps/web/package.json` (only transitive lint dependency in lockfile) | 16 scans, 0 violations: axe-core 4.10.3, tags `wcag2a`, `wcag2aa`, `wcag21a`, `wcag21aa`, `wcag22aa`; 8 per engine (inbox 360/1280 light+dark, monitoring 1280 light+dark, audit 1280 light+dark) | Exact-candidate run must either use approved expanded tooling or explicitly report "no axe scans" / waive axe. Do not claim axe from committed suite |
| Screenshots | **0 on pass** — Playwright config `screenshot: "only-on-failure"`; pass artifacts only JUnit/line | 64 screenshots (32 scenarios × 2 engines) | Exact-candidate record must state screenshot count and paths (or "none — committed suite only") |
| Artifacts | JUnit via `E2E_PLAYWRIGHT_JUNIT` (default `apps/web/playwright-junit.xml`); failure artifacts in `E2E_ARTIFACT_DIR/playwright` (default `apps/web/test-results`); trace/video retain-on-failure | `results.json`, `screenshots/`, `axe/`, `logs/` | Exact-candidate evidence record must capture paths/checksums |

---

## 3. Exact rerun procedure at `<FINAL_CANDIDATE_SHA>`

> Execute only after the owner has frozen `<FINAL_CANDIDATE_SHA>` and given explicit D7 approval for local deterministic evidence (or accepted a written waiver). Do not touch persistent `alulum-local-core`, legacy containers/volumes, or production. Do not use live WAHA/provider/email endpoints.

### 3.1 Freeze and verify the candidate

Use a clean checkout/worktree at the exact candidate (outside the bot home). Confirm:

```bash
git -C <candidate-checkout> rev-parse HEAD   # must print <FINAL_CANDIDATE_SHA>
git -C <candidate-checkout> status --porcelain  # must be empty
```

Record the full 40-character SHA in the evidence record. Do not run from `main`, a feature head, or a dirty tree.

### 3.2 Prepare browser runner

From `apps/web`:

```bash
npm ci
npx playwright install --with-deps chromium          # committed suite (Chromium default)
# Firefox only if the approved expanded matrix is being run:
npx playwright install --with-deps firefox
npx playwright --version                              # record in evidence
```

Notice: `apps/web/playwright.config.ts` has no browser projects; `admin-mvp.spec.ts` runs Chromium only. Axe is not a project dependency and is not loaded by the committed suite; the committed suite produces no passing screenshots (failure artifacts only). Do not install new project dependencies in this docs-only workstream.

### 3.3 Start a disposable deterministic stack at the candidate

Use a dedicated disposable Compose project and ports — never the persistent `alulum-local-core` project. Example (operator may change the disposable names/ports, but must keep them distinct and record them):

```bash
export ALULUM_ACCEPT_PROJECT="alulum-gate6-ws7-$(date -u +%Y%m%d%H%M%S)"   # fresh unique name per candidate run
export ALULUM_ACCEPT_WEB_PORT=33000
export ALULUM_ACCEPT_API_PORT=38080
export ALULUM_ACCEPT_PG_PORT=35432
export ALULUM_ACCEPT_REDIS_PORT=36379
export ALULUM_ACCEPT_WAHA_CONTROL_PORT=38081
export KEEP=1
export ACCEPT_RESET=1
export EVIDENCE_DIR=/tmp/gate6-ws7-admin-evidence   # unique dir outside repo/home

make local-config   # writes mode-600 .env.local; never commit, copy to evidence, or print secrets
```

Build the web/API/tool/agent-runtime images from the exact candidate tree before starting, so an older local image tag cannot be reused. Images are project-scoped (`${ALULUM_LOCAL_PROJECT}-api:local`, `-web:local`, `-web-tools:local`, `-agent:local`), so building under the unique disposable project name ensures every service starts from the candidate tree. `web-tools` is an image anchor (`x-web-tools-image`), not a Compose service; building `auth-migrate` builds that `tools` target, and `seed`/harnesses reuse the same `web-tools` image. `agent-runtime` has its own build context (`services/agent-runtime`) and must be named explicitly in `build` — `docker compose build <service>` does not build `depends_on` services, so omitting it can reuse a stale `-agent:local` image on a same-project rerun:

```bash
ALULUM_LOCAL_PROJECT="$ALULUM_ACCEPT_PROJECT" \
ALULUM_LOCAL_WEB_PORT="$ALULUM_ACCEPT_WEB_PORT" \
ALULUM_LOCAL_API_PORT="$ALULUM_ACCEPT_API_PORT" \
ALULUM_LOCAL_PG_PORT="$ALULUM_ACCEPT_PG_PORT" \
ALULUM_LOCAL_REDIS_PORT="$ALULUM_ACCEPT_REDIS_PORT" \
ALULUM_LOCAL_WAHA_CONTROL_PORT="$ALULUM_ACCEPT_WAHA_CONTROL_PORT" \
docker compose --project-name "$ALULUM_ACCEPT_PROJECT" \
  -f deployments/compose/docker-compose.yml \
  -f deployments/compose/docker-compose.waha-test.yml \
  --env-file .env.local build api web auth-migrate agent-runtime
```

Record the exact disposable project name in the evidence record. Using a fresh timestamped project name per candidate run avoids reusing any prior candidate's images/volumes; if the same project name is deliberately reused, rebuild all four images first and remove its resources/images after the run.

Start the disposable stack and run the deterministic API-level baseline (it protects the persistent stack via project/port/volume guards, seeds local identities, enrolls admin TOTP for its API checks, and leaves the stack running when `KEEP=1`):

```bash
KEEP=1 ACCEPT_RESET=1 EVIDENCE_DIR="$EVIDENCE_DIR" \
  bash scripts/local/acceptance-admin.sh
```

Expected web origin for browser tests: `http://localhost:${ALULUM_ACCEPT_WEB_PORT}` (e.g. `http://localhost:33000`). API binds `127.0.0.1:${ALULUM_ACCEPT_API_PORT}`; WAHA is the deterministic harness. Seeded identities from `apps/web/scripts/local-seed-staff.ts`: `LOCAL_SEED_ADMIN_EMAIL` (default `local-admin@example.test`, role `administrator`, unit scope, MFA required on first login), `LOCAL_SEED_STAFF_EMAIL` (default `local-staff@example.test`, role `authorized_staff`, no MFA). Passwords come from `.env.local` (`LOCAL_SEED_ADMIN_PASSWORD`, `LOCAL_SEED_STAFF_PASSWORD`); keep them out of logs/evidence.

### 3.4 Identity prerequisite for the committed `admin-mvp.spec.ts`

The spec reads `PLAYWRIGHT_BASE_URL`, `E2E_STAFF_PASSWORD` (used as the password field), and `E2E_ADMIN_EMAIL` (default `staff-a@alulum.test`). Its `login()` helper fills email/password and waits for `/dashboard`; it has **no TOTP step**.

Facts established from the tree:

- `/admin/conversations` requires `conversations.admin_read`; the detail page renders reply/reassign/return-to-AI controls gated by `conversations.admin_reply`, `conversations.reassign`, and `conversations.return_to_ai` (`apps/web/app/(dashboard)/admin/conversations/[id]/page.tsx`); `/monitoring` requires `monitoring.read`; `/audit` requires `audit.read` (via `PermissionGate`).
- Roles `administrator` and `super_admin` require MFA (`principalRequiresMFA` in `services/api/internal/auth/jwt_authenticator.go`); login redirects to `/login/two-factor` (enrolled) or `/login/mfa-setup` (not enrolled). The committed login helper therefore cannot complete login as those roles.
- `apps/web/e2e/setup.ts` (`npm run e2e:seed`) creates `staff-a@alulum.test` with role `e2e_staff`, which does **not** grant the admin permissions above (`conversations.admin_read`, `conversations.admin_reply`, `conversations.reassign`, `conversations.return_to_ai`, `monitoring.read`, `audit.read`); using the default identity would hit `Akses ditolak` or render without the action controls.

Choose one of these during the exact-candidate run (record which one in the evidence record):

1. **Approved TOTP-capable harness (reproduces #383 level):** run the owner-approved matrix harness against the disposable stack using the real `administrator` identity. Note that after `scripts/local/acceptance-admin.sh` finishes, admin MFA is already enabled and its enrollment secret has been deleted, so reset MFA state in the **disposable project Postgres only** first (pattern from `apps/web/lib/auth/recovery.ts:102-109`), then enroll through `/login/mfa-setup` UI in the disposable stack and verify TOTP. Reset SQL (substitute the disposable admin email; never run against persistent/production DBs):

   ```sql
   DELETE FROM auth.session
   WHERE "userId" = (
     SELECT id FROM auth."user" WHERE lower(email) = lower('<local-admin-email>')
   );
   DELETE FROM auth."twoFactor"
   WHERE "userId" = (
     SELECT id FROM auth."user" WHERE lower(email) = lower('<local-admin-email>')
   );
   UPDATE auth."user"
   SET "twoFactorEnabled" = false, "updatedAt" = now()
   WHERE lower(email) = lower('<local-admin-email>');
   ```

   Before running, confirm the target container is the disposable project's `postgres` (e.g. `docker compose --project-name "$ALULUM_ACCEPT_PROJECT" ... exec -T postgres psql ...`) and record the fixture reset. Keep any TOTP secret/enrollment JSON and `storageState` in mode-600 temp files outside evidence, and delete them before finishing. The #383 harness is not committed; it must be supplied/approved for the candidate.
2. **Disposable test-only identity for the committed suite:** against the **disposable project DB only**, seed `staff-a@alulum.test` via `npm run e2e:seed` (with host-reachable `AUTH_DATABASE_URL` pointing to the disposable Postgres port and candidate `.env.local` auth settings; do not print secrets) and grant the required permissions to the test-only role. `setup.ts` requires `E2E_STAFF_PASSWORD` and Node does not auto-load `.env.local`; from the repo root, load it with `set -a` and run the seed without echoing secrets:

   ```bash
   set -a; . ./.env.local; set +a
   (
     cd apps/web
     AUTH_DATABASE_URL="postgres://${POSTGRES_USER}:${POSTGRES_PASSWORD}@127.0.0.1:${ALULUM_ACCEPT_PG_PORT}/${POSTGRES_DB:-alulum}?sslmode=disable" \
     BETTER_AUTH_URL="http://localhost:${ALULUM_ACCEPT_WEB_PORT}" \
     AUTH_JWT_ISSUER="http://localhost:${ALULUM_ACCEPT_WEB_PORT}" \
     E2E_STAFF_PASSWORD="$LOCAL_SEED_STAFF_PASSWORD" \
     npm run e2e:seed
   )
   ```

   Then grant the required permissions to the test-only role on the disposable project DB, for example:

   ```sql
   INSERT INTO role_permissions (role_id, permission_id)
   SELECT r.id, p.id
   FROM roles r
   JOIN permissions p
     ON p.key IN (
       'conversations.admin_read',
       'conversations.admin_reply',
       'conversations.reassign',
       'conversations.return_to_ai',
       'monitoring.read',
       'audit.read'
     )
   WHERE r.key = 'e2e_staff'
   ON CONFLICT DO NOTHING;
   ```

   `conversations.admin_read`, `conversations.admin_reply`, `conversations.reassign`, and `conversations.return_to_ai` are required for the committed detail-page controls (`apps/web/app/(dashboard)/admin/conversations/[id]/page.tsx:26-29`); `conversations.takeover` and `conversations.assign_unit` are optional and needed only if the chosen scope exercises takeover/assign-unit. Run the SQL via `docker compose --project-name "$ALULUM_ACCEPT_PROJECT" ... exec -T postgres psql -U <user> -d <db>` on the disposable project only. Then run the committed suite with `E2E_ADMIN_EMAIL=staff-a@alulum.test` and `E2E_STAFF_PASSWORD=<disposable e2e password>`. Record this fixture deviation. It changes only disposable test data, not app code or RBAC.

This identity/tooling gap is a known prerequisite; closing it in code (TOTP login helper, axe/screenshots, CI job) is a follow-up, not part of this docs-only task.

### 3.5 Run the committed admin suite (exact candidate)

```bash
mkdir -p "$EVIDENCE_DIR/committed"
cd apps/web
PLAYWRIGHT_BASE_URL="http://localhost:${ALULUM_ACCEPT_WEB_PORT}" \
E2E_ADMIN_EMAIL="staff-a@alulum.test" \
E2E_STAFF_PASSWORD='<disposable test identity password>' \
E2E_ARTIFACT_DIR="$EVIDENCE_DIR/committed" \
E2E_PLAYWRIGHT_JUNIT="$EVIDENCE_DIR/committed/playwright-junit.xml" \
npx playwright test e2e/admin-mvp.spec.ts
```

Expected for a clean run: JUnit `tests="3" failures="0" errors="0" skipped="0"`; `$EVIDENCE_DIR/committed/playwright/` contains failure artifacts only (none on pass); **0 axe scans** and **0 passing screenshots** — record this explicitly rather than implying #383-level coverage.

### 3.6 Optional approved expanded matrix

If the owner requires #383-level evidence (6 viewports, light/dark, zoom 200%, Firefox, axe, screenshots, expanded state/role matrix), run an owner-approved harness against the same disposable stack. The prior harness at `/tmp/alulum-pr27-v383-evidence-forge-20261226/tooling/matrix.mjs` is historical reference only and is not in the repo; it depends on ephemeral tooling (`@playwright/test`, `axe-core` 4.10.3) and hardcoded fixture IDs/titles that must be adapted to the candidate's seeded data. Record harness location/hash and tool versions in the evidence record. Expected historical baseline shape (for comparison only, not a guarantee): 32 scenarios/engine for Chromium and Firefox, screenshot and axe output per scenario; WebKit recorded as GAP unless the runner host can launch it.

### 3.7 Why hosted CI is not sufficient / current gap

Hosted CI runs deterministic unit/build checks and the tagged auth/conversation/restart browser specs plus API-level admin acceptance, but **does not run `admin-mvp.spec.ts` and has no axe step** (section 1). A hosted run therefore cannot be cited as admin browser/a11y evidence at the candidate. Recommendation for later (not implemented here): add a CI job that runs `admin-mvp.spec.ts` (with a TOTP-capable login helper or deterministic test identity), axe scans, screenshots, and Firefox/WebKit coverage where host dependencies allow; until then, D7 local deterministic evidence or a written waiver is the only path.

### 3.8 Cleanup and residual stack verification

Evidence is complete only after cleanup. Remove only the disposable project resources; never use `docker compose down -v`, `docker system prune`, `docker volume prune`, or wildcard volume removal, and never touch `alulum-local-core` or legacy resources.

```bash
ALULUM_LOCAL_PROJECT="$ALULUM_ACCEPT_PROJECT" \
docker compose --project-name "$ALULUM_ACCEPT_PROJECT" \
  -f deployments/compose/docker-compose.yml \
  -f deployments/compose/docker-compose.waha-test.yml \
  --env-file .env.local down --remove-orphans

# Remove only project-labeled disposable volumes after label/name check:
for v in "${ALULUM_ACCEPT_PROJECT}-pgdata" "${ALULUM_ACCEPT_PROJECT}-redisdata" \
         "${ALULUM_ACCEPT_PROJECT}-agentdata" "${ALULUM_ACCEPT_PROJECT}-knowledgedata"; do
  label="$(docker volume inspect -f '{{ index .Labels "com.docker.compose.project" }}' "$v" 2>/dev/null || true)"
  if [ "$label" = "$ALULUM_ACCEPT_PROJECT" ]; then docker volume rm "$v"; fi
done

# Remove only the disposable project network if present:
docker network rm "${ALULUM_ACCEPT_PROJECT}-internal" 2>/dev/null || true

# Remove the four exact project-scoped candidate image tags after containers are gone:
for image in "${ALULUM_ACCEPT_PROJECT}-api:local" "${ALULUM_ACCEPT_PROJECT}-web:local" \
             "${ALULUM_ACCEPT_PROJECT}-web-tools:local" "${ALULUM_ACCEPT_PROJECT}-agent:local"; do
  if docker image inspect "$image" >/dev/null 2>&1; then docker image rm "$image"; fi
done
```

Verify zero residual resources (containers, volumes, network, and the four project-scoped image tags) for the disposable project and unchanged persistent/legacy resources (capture read-only before/after snapshots in the evidence dir). If any image tag is deliberately retained for audit, report each exact tag in the evidence record; stale project images must not survive a rerun:

```bash
docker ps -a --filter "label=com.docker.compose.project=${ALULUM_ACCEPT_PROJECT}" --format '{{.Names}}'
docker volume ls --filter "label=com.docker.compose.project=${ALULUM_ACCEPT_PROJECT}" --format '{{.Name}}'
docker network ls --filter "label=com.docker.compose.project=${ALULUM_ACCEPT_PROJECT}" --format '{{.Name}}'
for image in "${ALULUM_ACCEPT_PROJECT}-api:local" "${ALULUM_ACCEPT_PROJECT}-web:local" \
             "${ALULUM_ACCEPT_PROJECT}-web-tools:local" "${ALULUM_ACCEPT_PROJECT}-agent:local"; do
  docker image inspect "$image" --format '{{.RepoTags}}' 2>/dev/null || true
done
```

Also delete: temp TOTP secrets/enrollment JSON/backup codes, browser `storageState`/session cookies, disposable `.env.local` if created only for this run, and any failed-run artifacts that may contain secrets. Confirm evidence dir contains no secret patterns (`BETTER_AUTH_SECRET`, `LOCAL_SEED_*_PASSWORD`, `WAHA_*_TOKEN`, `AUTH_INGRESS_SECRET`, TOTP URIs, cookies, real PII) and that `git status --porcelain` in the candidate checkout is clean.

---

## 4. Evidence record template

Copy this block into the exact-candidate evidence record (or link a sanitized Markdown/JSON report). Never paste secret values.

```markdown
# Gate 6 WS7 #391 — Admin Browser/A11y Evidence Record

- Candidate SHA (40-hex): <FINAL_CANDIDATE_SHA>
- Candidate checkout/worktree: <path> · clean? <yes/no>
- Doc/plan version: docs/delivery/GATE6-WS7-ADMIN-BROWSER-A11Y.md @ <commit>
- Evidence class: [ ] local deterministic (D7 approved)  [ ] hosted CI (not available for this suite)
- Owner D7 approval reference/date: <item/comment/event or waiver ID>
- Started (UTC, ISO 8601): <YYYY-MM-DDTHH:MM:SSZ>
- Finished (UTC, ISO 8601): <YYYY-MM-DDTHH:MM:SSZ>
- Executor: <name/agent> · Observer: <name>
- Scope run: [ ] committed admin-mvp.spec.ts (3 tests)  [ ] approved expanded matrix
  [ ] partial: <areas>  [ ] waiver reference: <waiver ID>

## Environment
- Host / OS: <...> · Docker: <...> · Compose: <...> · Node: <...>
- Playwright: <version> · Browser engines/versions: Chromium <...>, Firefox <...>, WebKit <GAP/version>
- Axe: <version> (or "not run")
- Disposable Compose project/network/ports: <name / ports>
- Stack shape: deterministic ADK + fake WAHA/embedding, embedding OFF/FTS-only; no live provider/WAHA/email
- Test identity role(s) + fixture deviation (no passwords/secrets): <...>

## Commands
- Exact candidate verify: `git rev-parse HEAD` → <sha>; `git status --porcelain` → empty
- Stack startup / baseline: `bash scripts/local/acceptance-admin.sh` → <PASS/FAIL>
- Browser command(s): <exact command(s), no secrets>
- Expanded harness (if any): <path, sha256, tool versions>

## Results
- Committed suite: tests=<3> pass=<...> fail=<...> error=<...> skip=<...>; JUnit: <path>
- Expanded matrix: Chromium pass/fail/gap = <...>; Firefox pass/fail/gap = <...>; WebKit = <GAP/...>
- Axe scans: <count> scans; violations total=<0 or ...>; files: <paths or "none — not run">
- Screenshot count and paths/checksums: <count>; `<sha256sum path>` or "none — committed suite only"
- Horizontal overflow findings: <0px / list>
- Dark mode / zoom 200% results: <...>
- Notable failures/gaps: <...>

## Cleanup and residual verification
- Disposable project name and containers/volumes/network/images removed: <name; yes/no, counts; exact retained image tags if any>
- Residual query result for disposable project (incl. four project-scoped image tags): <0 / ...>
- Persistent alulum-local-core / legacy before-after: <identical / differences>
- Temp secrets, TOTP data, storageState/cookies deleted: <yes/no>
- Worktree clean after run: <yes/no>

## Sanitization and limitations
- Secrets/PII/session data checked absent from evidence: <yes/no, method>
- Known limitations: <e.g. WebKit/Safari unverified, axe scope, fixture-based route mocks, headless only>
- Gate 6 status unchanged: CLOSED / NOT APPROVED; this record is not Gate 6 approval
```

---

## 5. Historical evidence versus exact-candidate WS7 requirement

| Evidence | Exact tree | Result | Why it does not satisfy WS7 exact-candidate evidence |
|---|---|---|---|
| Item #383 expanded browser matrix, 2026-12-26 (owner accepted and closed 2026-12-26 14:03 WIB, event `e5437`) | `b72676fe5640ef29cb098eb9bc4724ab4ce87d7f` (PR #27 merge; tree equals `acdea8f`) | Chromium 32/32 + Firefox 32/32 = **64/64 PASS**, 0 FAIL; **16 axe scans, 0 violations**; **64 screenshots**; overflow 0px; WebKit/Safari **GAP** (host EGL/MiniBrowser); cleanup 0 residual + persistent snapshot identical. Evidence: `/tmp/alulum-pr27-v383-evidence-forge-20261226/evidence` | Earlier tree; built from a one-off temporary matrix script not in the repo; predates WS1–WS6/WS8/WS0 candidate changes; no exact-candidate SHA/timestamp/approval record for WS7 |
| Earlier PR #27 `acdea8f` browser/a11y evidence (2026-12-25) | `acdea8faac2764dc583fbaabe9545d1b68a5eca8` (same tree as `b72676f`) | 23 axe JSON files (incl. summary: no axe findings), 63 screenshots, broader users/monitoring state captures | Same limitations: earlier tree, one-off tooling, not the final candidate |
| Hosted CI | Any merged commit | Frontend unit/build + tagged auth/conversation/restart browser specs + API-level admin acceptance | Does not run `admin-mvp.spec.ts` or axe (section 1); cannot produce admin browser/a11y evidence |
| Committed `apps/web/e2e/admin-mvp.spec.ts` | Any commit | 3 Playwright tests (mocked admin APIs), Chromium only, no axe, no pass screenshots | No historical execution record at exact candidate; identity/MFA prerequisite gap (3.4); narrow matrix (section 2) |

**Conclusion:** #383 and `acdea8f` are useful history and risk context, but **do not satisfy WS7**. Only a run at `<FINAL_CANDIDATE_SHA>` with the record in section 4, or a written waiver in section 6, closes this WS7 area for Gate 6 review.

---

## 6. Written waiver template (D7)

> A waiver cannot silently cover untested production claims. It must be signed by the owner and recorded with the Gate 6 review package (link it from `deployments/production/RELEASE-ACCEPTANCE.md`, pending merge). Gate 6 remains closed until separate owner approval.

```markdown
# Gate 6 WS7 — Written Waiver: Admin Browser/A11y (D7)

- Waiver ID: <WS7-A11Y-WAIVER-01>
- Project: alulum-ai-chatbot
- Related items/plan: #391, #382, plan D7
- Exact candidate SHA: <FINAL_CANDIDATE_SHA>
- Owner/approver: <name>
- Date (YYYY-MM-DD): <date>
- Gate status acknowledged: Gate 4/5/6 remain CLOSED / NOT APPROVED until separate approval

## Area waived (check all that apply)
- [ ] Full admin browser + a11y evidence at exact candidate
- [ ] Specific sub-areas only:
  - [ ] Committed `admin-mvp.spec.ts` run at candidate
  - [ ] Expanded engine matrix (Chromium / Firefox)
  - [ ] WebKit / Safari / iOS behavior
  - [ ] Axe / WCAG AA scans
  - [ ] Screenshots / visual and dark-mode review
  - [ ] Zoom 200% / responsive viewport matrix
  - [ ] Users / roles / assignments positive UI coverage
  - [ ] Monitoring healthy / degraded / stale browser states
  - [ ] Dashboard / owner human-mode UI coverage
  - [ ] Other: <...>

## Rationale
<Why the evidence is not being produced at the candidate, or why the listed
sub-areas are knowingly excluded (e.g. time, host WebKit limitation, no
committed TOTP/axe harness, candidate frozen late).>

## Residual risk
<Concrete unverified risks accepted by the owner, e.g.:
- admin UI regressions or horizontal overflow at the candidate may go undetected;
- WCAG AA accessibility violations on admin surfaces may exist;
- Safari/iOS rendering or keyboard/focus behavior unverified;
- users/roles/assignment or monitoring-state UI regressions unverified;
- route-mock tests prove UI handling only, not server error behavior.>

## Exact Gate 6 scope limitation
- No exact-candidate browser/a11y claim is made for the waived area(s).
- Historical #383 / `acdea8f` evidence and hosted CI are not substitutes and
  are not represented as exact-candidate verification.
- Gate 6 review and release decision exclude the waived verification; any
  production reliance on the waived admin browser/a11y behavior is
  unverified and accepted as residual risk by the owner.
- Non-waived WS7 areas (live smoke, rollback, etc., per their own records)
  remain required and are unaffected by this waiver.
- This waiver does not approve Gate 4, Gate 5, or Gate 6, and does not
  authorize deployment or live calls.

## Evidence reference (if any partial evidence exists)
- Partial evidence record path/commit: <path or "none">
- Areas still verified: <...>

## Acknowledgment and signature
I understand that no exact-candidate browser/a11y evidence exists for the
waived area(s) and that the residual risk above is accepted for Gate 6 scope.

Owner signature/name: ____________________   Date (UTC): ____________
Witness/Atlas: ___________________________   Date (UTC): ____________
```

---

## 7. Owner inputs and decisions checklist

Mark one decision per row before a WS7 admin browser/a11y run or waiver is recorded.

| # | Decision / input needed | Options | Current status |
|---|---|---|---|
| 1 | Freeze exact final candidate SHA | `<FINAL_CANDIDATE_SHA>` (40-hex) + date | **Blocked — SHA not frozen** |
| 2 | Evidence mode under D7 | (a) Approve **local deterministic** evidence at exact candidate; (b) sign **written waiver** (full or sub-areas, section 6); (c) defer/waive until follow-up CI work | **Needs owner decision** |
| 3 | Scope if local evidence approved | (a) Committed `admin-mvp.spec.ts` only (3 tests, Chromium, no axe/screenshots); (b) Approved **expanded matrix** equivalent to #383 (Chromium+Firefox, 6 viewports, dark, zoom, axe, screenshots, states/roles); (c) partial scope + explicit waivers for the rest | **Needs owner decision** |
| 4 | Known gaps acceptance | Explicitly accept or waive: WebKit/Safari unverified; users/roles/assignments positive UI; monitoring healthy/degraded browser states; dashboard/owner UI; axe scope; no pass screenshots from committed suite; identity/MFA fixture deviation | **Needs owner decision** |
| 5 | Executor and observer | Names/roles; local approved runner; who reviews artifacts; where evidence is stored/retained (sanitized, outside repo/home) | **Needs owner input** |
| 6 | Identity/harness approach | (a) Approved TOTP-capable harness with real `administrator` identity; (b) disposable test-only identity/role SQL fixture for committed suite (record deviation); (c) waive the committed-suite rerun and rely on expanded harness | **Needs owner decision** |
| 7 | Hosted runner addition (follow-up) | Whether to add admin browser/a11y suite + TOTP-capable login + axe/screenshots to CI later; note hosted CI currently does not run it and any CI change is separate code work, not part of this docs-only task | **Recommendation only; not implemented** |
| 8 | Waiver record placement | If waived, sign section 6 and link from Gate 6 release acceptance package (`deployments/production/RELEASE-ACCEPTANCE.md`, pending merge) | **Pending if waiver chosen** |

**Current claim:** none. Gate 6 remains **CLOSED / NOT APPROVED**, no exact-candidate browser/a11y evidence exists yet, and historical #383 / `acdea8f` evidence is recorded only as history.
