import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import {
  test,
  expect,
  type BrowserContext,
  type Cookie,
  type Page,
} from "@playwright/test";
import { Pool } from "pg";
import { generateTotp } from "../b0-proof/totp.ts";

const webBaseURL = process.env.PLAYWRIGHT_BASE_URL;
const databaseURL = process.env.E2E_DATABASE_URL;
const superAdminEmail = process.env.E2E_SUPER_ADMIN_EMAIL;
const superAdminPassword = process.env.E2E_SUPER_ADMIN_PASSWORD;
const staffPassword = process.env.E2E_STAFF_PASSWORD;
const runtimeURL = process.env.E2E_AGENT_RUNTIME_URL;
const restartStorageState = process.env.E2E_RESTART_STORAGE_STATE;
const emailCapturePath = process.env.E2E_EMAIL_CAPTURE_PATH;

assert.ok(webBaseURL, "PLAYWRIGHT_BASE_URL is required");
assert.ok(databaseURL, "E2E_DATABASE_URL is required");
assert.ok(superAdminEmail, "E2E_SUPER_ADMIN_EMAIL is required");
assert.ok(superAdminPassword, "E2E_SUPER_ADMIN_PASSWORD is required");
assert.ok(staffPassword, "E2E_STAFF_PASSWORD is required");
assert.ok(runtimeURL, "E2E_AGENT_RUNTIME_URL is required");
assert.ok(restartStorageState, "E2E_RESTART_STORAGE_STATE is required");
if (!emailCapturePath) throw new Error("E2E_EMAIL_CAPTURE_PATH is required");
const emailCaptureFile: string = emailCapturePath;
const webRoot = fileURLToPath(new URL("..", import.meta.url));

const db = new Pool({ connectionString: databaseURL, max: 4 });
test.afterAll(async () => {
  await db.end();
});

async function login(page: Page, email: string, password: string) {
  await page.goto("/login");
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Kata sandi").fill(password);
  const responsePromise = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/auth/sign-in/email" &&
      response.request().method() === "POST",
  );
  await page.getByRole("button", { name: "Masuk" }).click();
  await expectSanitizedResponse(await responsePromise);
}

async function expectSanitizedResponse(
  response: import("@playwright/test").Response,
) {
  expect(response.status()).toBeLessThan(400);
  const body = await response.text();
  expect(body).not.toMatch(/"(?:token|sessionToken|accessToken|idToken)"\s*:/u);
  expect(body).not.toMatch(/eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+/u);
}

async function totpFor(text: string): Promise<string> {
  const trimmed = text.trim();
  if (!trimmed.startsWith("otpauth://")) {
    return generateTotp(trimmed.replace(/\s+/gu, ""), Date.now(), 30, 6);
  }
  const uri = new URL(trimmed);
  return generateTotp(
    uri.searchParams.get("secret") ?? "",
    Date.now(),
    Number(uri.searchParams.get("period") ?? 30),
    Number(uri.searchParams.get("digits") ?? 6),
  );
}

async function completeTotpChallenge(page: Page, uriText: string) {
  await page.getByLabel("Kode authenticator").fill(await totpFor(uriText));
  const responsePromise = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/auth/two-factor/verify-totp",
  );
  await page.getByRole("button", { name: "Verifikasi", exact: true }).click();
  await expectSanitizedResponse(await responsePromise);
  await page.waitForURL("**/dashboard");
}

async function logout(page: Page) {
  await page.getByRole("button", { name: "Keluar" }).click();
  await page.waitForURL("**/login*");
}

async function resetRateLimitBuckets() {
  await db.query("DELETE FROM auth_rate_limit_buckets");
}

function reconcileSecurityAudit(): void {
  execFileSync(
    process.execPath,
    [
      "--experimental-strip-types",
      "scripts/auth-audit-reconcile.ts",
      "--apply",
      "--stale-minutes=1",
    ],
    {
      cwd: webRoot,
      env: { ...process.env, AUTH_DATABASE_URL: databaseURL },
      stdio: "pipe",
    },
  );
}

async function getJSON<T>(
  page: Page,
  path: string,
): Promise<{ status: number; body: T }> {
  return page.evaluate(async (requestPath) => {
    const response = await fetch(requestPath, {
      credentials: "same-origin",
      cache: "no-store",
    });
    return {
      status: response.status,
      body: (await response.json().catch(() => null)) as T,
    };
  }, path);
}

async function capturedInvitationLink(email: string): Promise<string> {
  const lines = (await readFile(emailCaptureFile, "utf8")).trim().split("\n");
  const messages = lines.map(
    (
      line: string,
    ): {
      to: string;
      category: string;
      text: string;
    } => JSON.parse(line) as { to: string; category: string; text: string },
  );
  const message = messages.findLast(
    (candidate: { to: string; category: string; text: string }) =>
      candidate.to === email && candidate.category === "staff_invitation",
  );
  const link = message?.text.match(
    /https:\/\/\S+\/api\/auth\/magic-link\/verify\S*/u,
  )?.[0];
  assert.ok(link, "invitation email must contain a magic link");
  return link;
}

async function capturedResetLink(email: string): Promise<string> {
  const lines = (await readFile(emailCaptureFile, "utf8")).trim().split("\n");
  const messages = lines.map(
    (
      line: string,
    ): {
      to: string;
      category: string;
      text: string;
    } => JSON.parse(line) as { to: string; category: string; text: string },
  );
  const message = messages.findLast(
    (candidate: { to: string; category: string; text: string }) =>
      candidate.to === email && candidate.category === "password_reset",
  );
  const link = message?.text.match(
    /https:\/\/\S+\/reset-password\?token=\S*/u,
  )?.[0];
  assert.ok(link, "password reset email must contain a reset link");
  return link;
}

test("real browser Better Auth, MFA, sessions, BFF, isolation, and SSE @restart-phase-1", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();

  let totpURI = "";
  let firstBackupCode = "";
  let sessionCookies: Cookie[] = [];
  let invitedEmail = "";
  let invitedPassword = "";
  let invitedApplicationUserID = "";
  let invitedContext: BrowserContext | undefined;
  let expiredSessionID = "";
  let expiredRecoveryAuditID = "";
  let wrongPasswordSessionID = "";
  let wrongPasswordAuditID = "";
  let expiredPasswordChangeAuditID = "";
  let staffBPasswordChangeSessionID = "";
  let staffBPasswordChangeAuditID = "";

  await test.step("unauthenticated browser is redirected and public auth surfaces stay closed", async () => {
    await page.goto("/");
    await expect(page).toHaveURL(/\/login$/u);
    expect(await page.evaluate(() => document.cookie)).not.toContain(
      "session_token",
    );

    for (const path of [
      "/api/auth/sign-up/email",
      "/api/auth/token",
      "/api/auth/admin/create-user",
    ]) {
      const response = await page.request.post(path, {
        headers: {
          origin: webBaseURL,
          "sec-fetch-site": "same-origin",
          "content-type": "application/json",
        },
        data: {},
      });
      expect(response.status(), path).toBe(404);
    }
  });

  await test.step("administrator is denied before MFA enrollment", async () => {
    await resetRateLimitBuckets();
    await login(page, superAdminEmail, superAdminPassword);
    await page.waitForURL("**/login/mfa-setup");
    const response = await page.evaluate(async () => {
      const result = await fetch("/api/v1/auth/me");
      return {
        status: result.status,
        body: await result.json(),
      };
    });
    expect(response.status).toBe(403);
    expect(response.body.error.code).toBe("MFA_REQUIRED");
  });

  await test.step("TOTP and backup codes enroll through the real browser", async () => {
    const password = await page.getByLabel("Konfirmasi kata sandi");
    await password.fill(superAdminPassword);
    const enrollmentResponse = page.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === "/api/auth/two-factor/enable",
    );
    await page.getByRole("button", { name: "Mulai pendaftaran MFA" }).click();
    await expectSanitizedResponse(await enrollmentResponse);
    await expect(page.getByText("Kode pemulihan")).toBeVisible();
    totpURI = (await page.locator("code").first().textContent())?.trim() ?? "";
    firstBackupCode =
      (await page.locator("code").nth(1).textContent())
        ?.split(/\s+/u)[0]
        ?.trim() ?? "";
    expect(totpURI).toMatch(/^[A-Z2-7= ]+$/u);
    expect(firstBackupCode.length).toBeGreaterThanOrEqual(8);

    await completeTotpChallenge(page, totpURI);
    await expect(page.getByText(superAdminEmail)).toBeVisible();

    sessionCookies = await context.cookies();
    const sessionCookie = sessionCookies.find((cookie) =>
      cookie.name.includes("session_token"),
    );
    expect(sessionCookie).toMatchObject({
      httpOnly: true,
      secure: true,
      sameSite: "Lax",
      path: "/",
    });
    expect(sessionCookie?.domain).toBe(new URL(webBaseURL).hostname);
    expect(await page.evaluate(() => document.cookie)).not.toContain(
      "session_token",
    );
    const storage = await page.evaluate(() => ({
      local: JSON.stringify(localStorage),
      session: JSON.stringify(sessionStorage),
      url: location.href,
    }));
    expect(JSON.stringify(storage)).not.toMatch(
      /eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+/u,
    );
  });

  await test.step("idle-expired sessions cannot invoke authenticated custom routes directly", async () => {
    const authUser = await db.query<{ id: string; app_user_id: string }>(
      `SELECT auth_user.id, users.id AS app_user_id
       FROM auth."user" auth_user
       JOIN users ON users.auth_user_id = auth_user.id
       WHERE lower(auth_user.email) = lower($1)`,
      [superAdminEmail],
    );
    const target = await db.query<{ id: string }>(
      `SELECT id FROM users WHERE lower(email) = 'staff-a@alulum.test'`,
    );
    const authUserID = authUser.rows[0]?.id;
    const targetUserID = target.rows[0]?.id;
    expect(authUserID).toBeTruthy();
    expect(targetUserID).toBeTruthy();

    const activeSessions = await db.query<{ session_id: string }>(
      `SELECT id AS session_id
       FROM auth.session
       WHERE "userId" = $1 AND "expiresAt" > now()
       ORDER BY "createdAt" DESC`,
      [authUserID],
    );
    expect(activeSessions.rows).toHaveLength(1);
    expiredSessionID = activeSessions.rows[0]?.session_id ?? "";
    expect(expiredSessionID).toMatch(/^[0-9a-f-]{36}$/u);

    await db.query(
      `UPDATE auth.session
       SET "lastActivityAt" = now() - interval '31 minutes'
       WHERE "userId" = $1`,
      [authUserID],
    );

    const idleResults = await page.evaluate(
      async ({ targetUserID, password }) => {
        const request = (path: string, body: unknown) =>
          fetch(path, {
            method: "POST",
            headers: { "content-type": "application/json" },
            body: JSON.stringify(body),
          }).then((response) => ({
            status: response.status,
            auditID: response.headers.get("x-security-audit-id"),
            auditStatus: response.headers.get("x-security-audit-status"),
          }));
        const get = (path: string) =>
          fetch(path).then((response) => ({ status: response.status }));
        const results = await Promise.all([
          get("/api/v1/auth/me"),
          get("/api/auth/sessions"),
          request("/api/auth/staff/invitations", {
            email: `idle-${Date.now()}@alulum.test`,
            display_name: "Idle Staff",
            role_key: "authorized_staff",
            scope_type: "unit",
            education_unit_ids: ["21000000-0000-4000-8000-000000000001"],
          }),
          request("/api/auth/recovery/mfa", {
            target_user_id: targetUserID,
            current_password: password,
            reason: "Idle-session boundary regression check",
          }),
          request("/api/auth/staff/status", {
            target_user_id: targetUserID,
            status: "inactive",
            current_password: password,
          }),
          request("/api/auth/onboarding/password", {
            new_password: "Idle-password-2026!",
          }),
          request("/api/auth/onboarding/complete", {}),
          request("/api/auth/change-password", {}),
          request("/api/auth/two-factor/enable", {}),
        ]);
        const recovery = results[3];
        const passwordChange = results[7];
        return {
          statuses: results.map((result) => result.status),
          recoveryAuditID: recovery?.auditID ?? "",
          recoveryAuditStatus: recovery?.auditStatus ?? "",
          passwordChangeAuditID: passwordChange?.auditID ?? "",
          passwordChangeAuditStatus: passwordChange?.auditStatus ?? "",
        };
      },
      { targetUserID, password: superAdminPassword },
    );
    expect(idleResults.statuses).toEqual(Array.from({ length: 9 }, () => 401));
    expiredRecoveryAuditID = idleResults.recoveryAuditID;
    expect(expiredRecoveryAuditID).toMatch(/^[0-9a-f-]{36}$/u);
    expect(idleResults.recoveryAuditStatus).toBe("finalized");
    expiredPasswordChangeAuditID = idleResults.passwordChangeAuditID;
    expect(expiredPasswordChangeAuditID).toMatch(/^[0-9a-f-]{36}$/u);
    expect(idleResults.passwordChangeAuditStatus).toBe("finalized");

    await login(page, superAdminEmail, superAdminPassword);
    await page.waitForURL("**/login/two-factor");
    await completeTotpChallenge(page, totpURI);
  });

  await test.step("audit storage outage blocks a sensitive mutation before commit", async () => {
    const target = await db.query<{ id: string; status: string }>(
      `SELECT id, status FROM users WHERE lower(email) = 'staff-a@alulum.test'`,
    );
    const targetUserID = target.rows[0]?.id;
    expect(targetUserID).toBeTruthy();
    await db.query(
      "ALTER TABLE security_audit_operations RENAME TO security_audit_operations_unavailable",
    );
    try {
      const response = await page.evaluate(
        async ({ targetUserID, password }) => {
          const result = await fetch("/api/auth/staff/status", {
            method: "POST",
            headers: { "content-type": "application/json" },
            body: JSON.stringify({
              target_user_id: targetUserID,
              status: "inactive",
              current_password: password,
            }),
          });
          return { status: result.status, body: await result.json() };
        },
        { targetUserID, password: superAdminPassword },
      );
      expect(response.status).toBe(503);
      expect(response.body.error.code).toBe("AUDIT_UNAVAILABLE");
    } finally {
      await db.query(
        "ALTER TABLE security_audit_operations_unavailable RENAME TO security_audit_operations",
      );
    }
    const unchanged = await db.query<{ status: string }>(
      "SELECT status FROM users WHERE id = $1",
      [targetUserID],
    );
    expect(unchanged.rows[0]?.status).toBe("active");
  });

  await test.step("logout revokes the server-side session", async () => {
    await logout(page);
    const revokedContext = await browser.newContext({ baseURL: webBaseURL });
    await revokedContext.addCookies(sessionCookies);
    const revoked = await revokedContext.request.get("/api/v1/auth/me");
    expect(revoked.status()).toBe(401);
    await revokedContext.close();
  });

  await test.step("fresh login requires MFA and rejects trusted-device bypass", async () => {
    await login(page, superAdminEmail, superAdminPassword);
    await page.waitForURL("**/login/two-factor");

    const trustedDeviceStatus = await page.evaluate(async () => {
      const response = await fetch("/api/auth/two-factor/verify-totp", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ code: "000000", trustDevice: true }),
      });
      return response.status;
    });
    expect(trustedDeviceStatus).toBe(403);

    const invalidTotpStatus = await page.evaluate(async () => {
      const response = await fetch("/api/auth/two-factor/verify-totp", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ code: "000000", trustDevice: false }),
      });
      return response.status;
    });
    expect(invalidTotpStatus).toBe(401);

    const trustedBackupStatus = await page.evaluate(async () => {
      const response = await fetch("/api/auth/two-factor/verify-backup-code", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ code: "not-a-code", trustDevice: true }),
      });
      return response.status;
    });
    expect(trustedBackupStatus).toBe(403);

    await page.getByLabel("Gunakan kode pemulihan").fill(firstBackupCode);
    const backupResponse = page.waitForResponse(
      (response) =>
        new URL(response.url()).pathname ===
        "/api/auth/two-factor/verify-backup-code",
    );
    await page
      .getByRole("button", { name: "Verifikasi kode pemulihan" })
      .click();
    await expectSanitizedResponse(await backupResponse);
    await page.waitForURL("**/dashboard");
  });

  await test.step("backup code is single use", async () => {
    await logout(page);
    await login(page, superAdminEmail, superAdminPassword);
    await page.waitForURL("**/login/two-factor");
    await page.getByLabel("Gunakan kode pemulihan").fill(firstBackupCode);
    await page
      .getByRole("button", { name: "Verifikasi kode pemulihan" })
      .click();
    await expect(page.getByRole("alert")).toBeVisible();
    await completeTotpChallenge(page, totpURI);
  });

  await test.step("Super Admin invitation is single-use and activates only after password and MFA", async () => {
    invitedEmail = `invited-${Date.now()}@alulum.test`;
    invitedPassword = "Invited-password-2026!";
    const invitation = await page.evaluate(async (email) => {
      const response = await fetch("/api/auth/staff/invitations", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          email,
          display_name: "Invited Staff",
          role_key: "authorized_staff",
          scope_type: "unit",
          education_unit_ids: ["21000000-0000-4000-8000-000000000001"],
        }),
      });
      return { status: response.status, body: await response.json() };
    }, invitedEmail);
    expect(invitation.status).toBe(201);
    expect(JSON.stringify(invitation.body)).not.toMatch(/token|magic-link/iu);

    const magicLink = await capturedInvitationLink(invitedEmail);
    invitedContext = await browser.newContext({
      baseURL: webBaseURL,
      ignoreHTTPSErrors: true,
    });
    const invitedPage = await invitedContext.newPage();
    await invitedPage.goto(magicLink);
    await invitedPage.waitForURL("**/accept-invitation");
    await invitedPage.getByLabel("Kata sandi baru").fill(invitedPassword);
    await invitedPage
      .getByRole("button", { name: "Simpan kata sandi" })
      .click();
    await invitedPage.waitForURL("**/login/mfa-setup?onboarding=1");
    await invitedPage.getByLabel("Konfirmasi kata sandi").fill(invitedPassword);
    const enrollmentResponse = invitedPage.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === "/api/auth/two-factor/enable",
    );
    await invitedPage
      .getByRole("button", { name: "Mulai pendaftaran MFA" })
      .click();
    await expectSanitizedResponse(await enrollmentResponse);
    const invitedTotpURI =
      (await invitedPage.locator("code").first().textContent())?.trim() ?? "";
    await completeTotpChallenge(invitedPage, invitedTotpURI);

    const completed = await db.query<{
      application_user_id: string;
      onboarding_completed: boolean;
      invitation_state: string;
      role_key: string;
    }>(
      `SELECT users.id AS application_user_id,
	            users.auth_onboarding_completed_at IS NOT NULL AS onboarding_completed,
	            invitations.state AS invitation_state, roles.key AS role_key
	     FROM users
	     JOIN staff_invitations invitations ON invitations.application_user_id = users.id
	     JOIN user_role_assignments assignments ON assignments.user_id = users.id AND assignments.status = 'active'
	     JOIN roles ON roles.id = assignments.role_id
	     WHERE lower(users.email) = lower($1)`,
      [invitedEmail],
    );
    expect(completed.rows[0]).toMatchObject({
      onboarding_completed: true,
      invitation_state: "accepted",
      role_key: "authorized_staff",
    });
    invitedApplicationUserID = completed.rows[0]?.application_user_id ?? "";

    const replayContext = await browser.newContext({
      baseURL: webBaseURL,
      ignoreHTTPSErrors: true,
    });
    const replayPage = await replayContext.newPage();
    await replayPage.goto(magicLink);
    await replayPage.waitForURL(/\/accept-invitation\?error=/u);
    expect(replayPage.url()).not.toContain("token=");
    await replayContext.close();

    const concurrentEmail = `concurrent-ui-${Date.now()}@alulum.test`;
    const concurrentStatuses = await page.evaluate(async (email) => {
      const send = () =>
        fetch("/api/auth/staff/invitations", {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify({
            email,
            display_name: "Concurrent Staff",
            role_key: "authorized_staff",
            scope_type: "unit",
            education_unit_ids: ["21000000-0000-4000-8000-000000000001"],
          }),
        }).then((response) => response.status);
      return Promise.all([send(), send()]);
    }, concurrentEmail);
    expect(concurrentStatuses.sort()).toEqual([201, 409]);

    const duplicate = await page.evaluate(async () => {
      const response = await fetch("/api/auth/staff/invitations", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          email: "staff-a@alulum.test",
          display_name: "Duplicate Staff",
          role_key: "authorized_staff",
          scope_type: "unit",
          education_unit_ids: ["21000000-0000-4000-8000-000000000001"],
        }),
      });
      return response.status;
    });
    expect(duplicate).toBe(409);
  });

  await test.step("controlled MFA recovery revokes sessions and cannot bypass privileged MFA with email alone", async () => {
    expect(invitedContext).toBeTruthy();
    expect(invitedApplicationUserID).toMatch(/^[0-9a-f-]{36}$/u);
    const before = await invitedContext!.request.get("/api/v1/auth/me");
    expect(before.status()).toBe(200);

    const activeSessions = await db.query<{ session_id: string }>(
      `SELECT browser_session.id AS session_id
       FROM auth.session browser_session
       JOIN auth."user" auth_user ON auth_user.id = browser_session."userId"
       WHERE lower(auth_user.email) = lower($1)
         AND browser_session."expiresAt" > now()
       ORDER BY browser_session."createdAt" DESC`,
      [superAdminEmail],
    );
    expect(activeSessions.rows).toHaveLength(1);
    wrongPasswordSessionID = activeSessions.rows[0]?.session_id ?? "";
    expect(wrongPasswordSessionID).toMatch(/^[0-9a-f-]{36}$/u);

    const wrongPassword = await page.evaluate(async (targetUserID) => {
      const response = await fetch("/api/auth/recovery/mfa", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          target_user_id: targetUserID,
          current_password: "definitely-wrong-password",
          reason: "Verified target in approved helpdesk procedure",
        }),
      });
      return {
        status: response.status,
        auditID: response.headers.get("x-security-audit-id") ?? "",
        auditStatus: response.headers.get("x-security-audit-status") ?? "",
      };
    }, invitedApplicationUserID);
    expect(wrongPassword.status).toBe(401);
    wrongPasswordAuditID = wrongPassword.auditID;
    expect(wrongPasswordAuditID).toMatch(/^[0-9a-f-]{36}$/u);
    expect(wrongPassword.auditStatus).toBe("finalized");

    const recoveryStatuses = await page.evaluate(
      async ({ targetUserID, password }) => {
        const reset = () =>
          fetch("/api/auth/recovery/mfa", {
            method: "POST",
            headers: { "content-type": "application/json" },
            body: JSON.stringify({
              target_user_id: targetUserID,
              current_password: password,
              reason: "Verified target in approved helpdesk procedure",
            }),
          }).then(async (response) => ({
            status: response.status,
            body: await response.json().catch(() => null),
          }));
        return Promise.all([reset(), reset()]);
      },
      { targetUserID: invitedApplicationUserID, password: superAdminPassword },
    );
    expect(recoveryStatuses.map((result) => result.status).sort()).toEqual([
      200, 409,
    ]);

    const revoked = await invitedContext!.request.get("/api/v1/auth/me");
    expect(revoked.status()).toBe(401);
    const recoveryState = await db.query<{
      session_count: number;
      two_factor_enabled: boolean;
      onboarding_completed: boolean;
      recovery_state: string;
    }>(
      `SELECT
	       (SELECT count(*)::int FROM auth.session s WHERE s."userId" = users.auth_user_id) AS session_count,
	       (SELECT "twoFactorEnabled" FROM auth."user" au WHERE au.id = users.auth_user_id) AS two_factor_enabled,
	       users.auth_onboarding_completed_at IS NOT NULL AS onboarding_completed,
	       (SELECT state FROM auth_recovery_actions r WHERE r.target_user_id = users.id ORDER BY created_at DESC LIMIT 1) AS recovery_state
	     FROM users WHERE id = $1`,
      [invitedApplicationUserID],
    );
    expect(recoveryState.rows[0]).toMatchObject({
      session_count: 0,
      two_factor_enabled: false,
      onboarding_completed: false,
      recovery_state: "completed",
    });

    const resetLink = await capturedResetLink(invitedEmail);
    const resetContext = await browser.newContext({
      baseURL: webBaseURL,
      ignoreHTTPSErrors: true,
    });
    const resetPage = await resetContext.newPage();
    await resetPage.goto(resetLink);
    await resetPage
      .getByLabel("Kata sandi baru")
      .fill("Recovered-password-2026!");
    await resetPage.getByRole("button", { name: "Reset kata sandi" }).click();
    await resetPage.waitForURL("**/login?password_reset=complete");
    const resetToken = new URL(resetLink).searchParams.get("token");
    expect(resetToken).toBeTruthy();
    const replay = await resetContext.request.post("/api/auth/reset-password", {
      headers: {
        origin: webBaseURL,
        "sec-fetch-site": "same-origin",
        "content-type": "application/json",
      },
      data: { token: resetToken, newPassword: "Another-password-2026!" },
    });
    expect(replay.status()).toBe(400);

    await resetPage.getByLabel("Email").fill(invitedEmail);
    await resetPage.getByLabel("Kata sandi").fill("Recovered-password-2026!");
    await resetPage.getByRole("button", { name: "Masuk" }).click();
    await resetPage.waitForURL(/\/login\/mfa-setup(?:\?|$)/u);
    await resetContext.close();
    await invitedContext!.close();
  });

  await test.step("staff deactivation and reactivation keep application and Better Auth status aligned", async () => {
    const target = await db.query<{ id: string; auth_user_id: string }>(
      `SELECT id, auth_user_id FROM users WHERE lower(email) = 'staff-a@alulum.test'`,
    );
    const targetUserID = target.rows[0]?.id;
    const targetAuthUserID = target.rows[0]?.auth_user_id;
    expect(targetUserID).toBeTruthy();
    expect(targetAuthUserID).toBeTruthy();

    const staffContext = await browser.newContext({
      baseURL: webBaseURL,
      ignoreHTTPSErrors: true,
    });
    const staffPage = await staffContext.newPage();
    await login(staffPage, "staff-a@alulum.test", staffPassword);
    await staffPage.waitForURL("**/dashboard");

    const deactivated = await page.evaluate(
      async ({ targetUserID, password }) => {
        const response = await fetch("/api/auth/staff/status", {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify({
            target_user_id: targetUserID,
            status: "inactive",
            current_password: password,
          }),
        });
        return response.status;
      },
      { targetUserID, password: superAdminPassword },
    );
    expect(deactivated).toBe(200);
    expect((await staffContext.request.get("/api/v1/auth/me")).status()).toBe(
      401,
    );

    const inactive = await db.query<{
      status: string;
      banned: boolean;
      session_count: number;
    }>(
      `SELECT users.status, auth_user.banned,
              (SELECT count(*)::int FROM auth.session WHERE "userId" = auth_user.id) AS session_count
       FROM users JOIN auth."user" auth_user ON auth_user.id = users.auth_user_id
       WHERE users.id = $1`,
      [targetUserID],
    );
    expect(inactive.rows[0]).toMatchObject({
      status: "inactive",
      banned: true,
      session_count: 0,
    });

    const reactivated = await page.evaluate(
      async ({ targetUserID, password }) => {
        const response = await fetch("/api/auth/staff/status", {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify({
            target_user_id: targetUserID,
            status: "active",
            current_password: password,
          }),
        });
        return response.status;
      },
      { targetUserID, password: superAdminPassword },
    );
    expect(reactivated).toBe(200);
    await login(staffPage, "staff-a@alulum.test", staffPassword);
    await staffPage.waitForURL("**/dashboard");
    const active = await db.query<{ status: string; banned: boolean }>(
      `SELECT users.status, auth_user.banned
       FROM users JOIN auth."user" auth_user ON auth_user.id = users.auth_user_id
       WHERE users.id = $1`,
      [targetUserID],
    );
    expect(active.rows[0]).toMatchObject({ status: "active", banned: false });
    await staffContext.close();
  });

  await test.step("activity touch, idle timeout, and absolute timeout use PostgreSQL", async () => {
    const authUser = await db.query<{ id: string }>(
      'SELECT id FROM auth."user" WHERE lower(email) = lower($1)',
      [superAdminEmail],
    );
    const authUserId = authUser.rows[0]?.id;
    expect(authUserId).toBeTruthy();

    await db.query(
      `UPDATE auth.session
       SET "lastActivityAt" = now() - interval '2 minutes'
       WHERE "userId" = $1`,
      [authUserId],
    );
    const touched = await getJSON<{ data: { user: { email: string } } }>(
      page,
      "/api/v1/auth/me",
    );
    expect(touched.status).toBe(200);
    const activity = await db.query<{ age_seconds: number }>(
      `SELECT extract(epoch FROM (now() - "lastActivityAt"))::int AS age_seconds
       FROM auth.session
       WHERE "userId" = $1 AND "expiresAt" > now()
       ORDER BY "createdAt" DESC LIMIT 1`,
      [authUserId],
    );
    expect(activity.rows[0]?.age_seconds ?? 999).toBeLessThan(10);

    await db.query(
      `UPDATE auth.session
       SET "lastActivityAt" = now() - interval '31 minutes'
       WHERE "userId" = $1`,
      [authUserId],
    );
    const idleExpired = await page.evaluate(async () => {
      const response = await fetch("/api/v1/auth/me");
      return response.status;
    });
    expect(idleExpired).toBe(401);

    await resetRateLimitBuckets();
    await login(page, superAdminEmail, superAdminPassword);
    await page.waitForURL("**/login/two-factor");
    await completeTotpChallenge(page, totpURI);
    await db.query(
      `UPDATE auth.session
       SET "createdAt" = now() - interval '13 hours',
           "lastActivityAt" = now()
       WHERE "userId" = $1`,
      [authUserId],
    );
    const absoluteExpired = await page.evaluate(async () => {
      const response = await fetch("/api/v1/auth/me");
      return response.status;
    });
    expect(absoluteExpired).toBe(401);
  });

  await test.step("JWKS key rotation remains compatible with Go", async () => {
    await resetRateLimitBuckets();
    await login(page, superAdminEmail, superAdminPassword);
    await page.waitForURL("**/login/two-factor");
    await completeTotpChallenge(page, totpURI);
    const before = await db.query<{ count: number }>(
      "SELECT count(*)::int AS count FROM auth.jwks",
    );
    await db.query(`UPDATE auth.jwks SET "expiresAt" = '1970-01-01T00:00:00Z'`);
    const rotated = await getJSON<{ data: { user: { email: string } } }>(
      page,
      "/api/v1/auth/me",
    );
    expect(rotated.status).toBe(200);
    const after = await db.query<{ count: number }>(
      "SELECT count(*)::int AS count FROM auth.jwks",
    );
    expect(after.rows[0]?.count ?? 0).toBeGreaterThan(
      before.rows[0]?.count ?? 0,
    );
  });

  await test.step("same-origin BFF blocks CSRF and preserves SSE plus idempotency", async () => {
    await logout(page);
    await resetRateLimitBuckets();
    await login(page, "staff-a@alulum.test", staffPassword);
    await page.waitForURL("**/dashboard");

    const crossOrigin = await context.request.post("/api/v1/conversations", {
      headers: {
        origin: "https://evil.example.test",
        "sec-fetch-site": "cross-site",
        "content-type": "application/json",
      },
      data: {
        education_unit_id: "21000000-0000-4000-8000-000000000001",
        title: "blocked",
      },
    });
    expect(crossOrigin.status()).toBe(403);

    const first = await page.evaluate(async () => {
      const response = await fetch(
        "/api/v1/conversations/23000000-0000-4000-8000-000000000001/messages",
        {
          method: "POST",
          headers: {
            "content-type": "application/json",
            "idempotency-key": "p84b1-browser-stream-1",
          },
          body: JSON.stringify({ message: "browser SSE verification" }),
        },
      );
      const body = await response.text();
      return {
        status: response.status,
        runID: response.headers.get("x-run-id"),
        replayed: response.headers.get("x-idempotency-replay"),
        body,
      };
    });
    expect(first.status).toBe(200);
    expect(first.runID).toBeTruthy();
    expect(first.replayed).not.toBe("true");
    expect(first.body).toContain(
      "Jawaban deterministic untuk: browser SSE verification",
    );

    const replay = await page.evaluate(
      async ({ runID }) => {
        const response = await fetch(
          "/api/v1/conversations/23000000-0000-4000-8000-000000000001/messages",
          {
            method: "POST",
            headers: {
              "content-type": "application/json",
              "idempotency-key": "p84b1-browser-stream-1",
            },
            body: JSON.stringify({ message: "browser SSE verification" }),
          },
        );
        return {
          status: response.status,
          runID: response.headers.get("x-run-id"),
          replayRunID: runID,
          replayed: response.headers.get("x-idempotency-replay"),
          body: await response.text(),
        };
      },
      { runID: first.runID },
    );
    expect(replay.status).toBe(200);
    expect(replay.runID).toBe(replay.replayRunID);
    expect(replay.replayed).toBe("true");

    const conflict = await page.evaluate(async () => {
      const response = await fetch(
        "/api/v1/conversations/23000000-0000-4000-8000-000000000001/messages",
        {
          method: "POST",
          headers: {
            "content-type": "application/json",
            "idempotency-key": "p84b1-browser-stream-1",
          },
          body: JSON.stringify({ message: "different body" }),
        },
      );
      return {
        status: response.status,
        body: await response.json(),
      };
    });
    expect(conflict.status).toBe(409);
    expect(conflict.body.error.code).toBe("IDEMPOTENCY_KEY_REUSED");
  });

  await test.step("SSE disconnect preserves the active run and duplicate admission", async () => {
    const aborted = await page.evaluate(async () => {
      const controller = new AbortController();
      const request = fetch(
        "/api/v1/conversations/23000000-0000-4000-8000-000000000001/messages",
        {
          method: "POST",
          signal: controller.signal,
          headers: {
            "content-type": "application/json",
            "idempotency-key": "p84b1-browser-cancel-1",
          },
          body: JSON.stringify({ message: "slow integration cancellation" }),
        },
      ).then((response) => {
        const runID = response.headers.get("x-run-id");
        controller.abort();
        return runID;
      });
      const runID = await request.catch(() => null);
      return runID;
    });
    expect(aborted).toBeTruthy();

    const duplicate = await page.evaluate(async () => {
      const response = await fetch(
        "/api/v1/conversations/23000000-0000-4000-8000-000000000001/messages",
        {
          method: "POST",
          headers: {
            "content-type": "application/json",
            "idempotency-key": "p84b1-browser-cancel-1",
          },
          body: JSON.stringify({ message: "slow integration cancellation" }),
        },
      );
      return {
        status: response.status,
        body: await response.json(),
        runID: response.headers.get("x-run-id"),
      };
    });
    expect(duplicate.status).toBe(409);
    expect(duplicate.body.error.code).toBe("ACTIVE_EXECUTION");

    const stats = (await fetch(`${runtimeURL}/test/stats`).then((response) =>
      response.json(),
    )) as { runs: Array<{ status: string }> };
    expect(stats.runs.filter((run) => run.status === "running")).toHaveLength(
      1,
    );
  });

  await test.step("cross-user and cross-unit isolation remains enforced", async () => {
    const units = await getJSON<{ data: Array<{ id: string }> }>(
      page,
      "/api/v1/education-units",
    );
    expect(units.status).toBe(200);
    expect(units.body.data).toHaveLength(1);
    expect(units.body.data[0]?.id).toBe("21000000-0000-4000-8000-000000000001");

    const own = await page.evaluate(async () => {
      const response = await fetch(
        "/api/v1/conversations/23000000-0000-4000-8000-000000000001",
      );
      return response.status;
    });
    expect(own).toBe(200);

    for (const [conversationID, expectedStatus] of [
      ["23000000-0000-4000-8000-000000000002", 403],
      ["23000000-0000-4000-8000-000000000003", 404],
    ] as const) {
      const denied = await page.evaluate(async (id) => {
        const response = await fetch(`/api/v1/conversations/${id}`);
        return response.status;
      }, conversationID);
      expect(denied).toBe(expectedStatus);
    }

    await logout(page);
    await resetRateLimitBuckets();
    await login(page, "staff-b@alulum.test", staffPassword);
    await page.waitForURL("**/dashboard");
    const crossUser = await page.evaluate(async () => {
      const response = await fetch(
        "/api/v1/conversations/23000000-0000-4000-8000-000000000001",
      );
      return response.status;
    });
    expect(crossUser).toBe(404);
  });

  await test.step("concurrent sessions can be listed and revoked per device", async () => {
    const secondContext = await browser.newContext({
      baseURL: webBaseURL,
      ignoreHTTPSErrors: true,
    });
    const secondPage = await secondContext.newPage();
    await resetRateLimitBuckets();
    await login(secondPage, "staff-b@alulum.test", staffPassword);
    await secondPage.waitForURL("**/dashboard");

    const listed = await getJSON<{
      data: Array<{ id: string; current: boolean }>;
    }>(page, "/api/auth/sessions");
    expect(listed.status).toBe(200);
    expect(listed.body.data).toHaveLength(2);
    expect(JSON.stringify(listed.body)).not.toMatch(/token/iu);
    const current = listed.body.data.find((session) => session.current);
    const other = listed.body.data.find((session) => !session.current);
    expect(current).toBeTruthy();
    expect(other).toBeTruthy();

    const revoked = await page.evaluate(async (sessionID) => {
      const response = await fetch("/api/auth/sessions", {
        method: "DELETE",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ session_id: sessionID }),
      });
      return response.status;
    }, other!.id);
    expect(revoked).toBe(204);
    const revokedRequest = await secondContext.request.get("/api/v1/auth/me");
    expect(revokedRequest.status()).toBe(401);
    await secondContext.close();
  });

  await test.step("authenticated password-change failure retains actor context", async () => {
    const activeSessions = await db.query<{ session_id: string }>(
      `SELECT browser_session.id AS session_id
       FROM auth.session browser_session
       JOIN auth."user" auth_user ON auth_user.id = browser_session."userId"
       WHERE lower(auth_user.email) = 'staff-b@alulum.test'
         AND browser_session."expiresAt" > now()
       ORDER BY browser_session."createdAt" DESC`,
    );
    expect(activeSessions.rows).toHaveLength(1);
    staffBPasswordChangeSessionID = activeSessions.rows[0]?.session_id ?? "";
    expect(staffBPasswordChangeSessionID).toMatch(/^[0-9a-f-]{36}$/u);

    const passwordChange = await page.evaluate(async () => {
      const response = await fetch("/api/auth/change-password", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          currentPassword: "definitely-wrong-password",
          newPassword: "Replacement-password-2026!",
          revokeOtherSessions: false,
        }),
      });
      return {
        status: response.status,
        auditID: response.headers.get("x-security-audit-id") ?? "",
        auditStatus: response.headers.get("x-security-audit-status") ?? "",
      };
    });
    expect([400, 401]).toContain(passwordChange.status);
    staffBPasswordChangeAuditID = passwordChange.auditID;
    expect(staffBPasswordChangeAuditID).toMatch(/^[0-9a-f-]{36}$/u);
    expect(passwordChange.auditStatus).toBe("finalized");
  });

  await test.step("unauthenticated session mutation is recorded as anonymous", async () => {
    const anonymousContext = await browser.newContext({ baseURL: webBaseURL });
    const response = await anonymousContext.request.delete(
      "/api/auth/sessions",
      {
        headers: {
          origin: webBaseURL,
          "sec-fetch-site": "same-origin",
          "content-type": "application/json",
        },
        data: { session_id: "00000000-0000-4000-8000-000000000099" },
      },
    );
    expect(response.status()).toBe(401);
    await anonymousContext.close();
  });

  await test.step("browser-visible responses and storage never expose assertions", async () => {
    const summary = await getJSON<Record<string, unknown>>(
      page,
      "/api/v1/auth/me",
    );
    expect(summary.status).toBe(200);
    expect(JSON.stringify(summary.body)).not.toMatch(
      /(?:token|sessionToken|accessToken|idToken|set-auth-jwt)/iu,
    );
    expect(JSON.stringify(summary.body)).not.toMatch(
      /eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+/u,
    );
    const browserState = await page.evaluate(() => ({
      local: JSON.stringify(localStorage),
      session: JSON.stringify(sessionStorage),
      cookies: document.cookie,
      url: location.href,
    }));
    expect(JSON.stringify(browserState)).not.toMatch(
      /eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+/u,
    );
    expect(browserState.cookies).not.toContain("session_token");
  });

  await test.step("security audit is durable and excludes credentials and assertions", async () => {
    const events = await db.query<{
      event_type: string;
      outcome: string;
      actor_user_id: string | null;
      actor_auth_subject: string | null;
      organization_id: string | null;
      operation_id: string | null;
      metadata: Record<string, unknown>;
    }>(
      `SELECT event_type, outcome, actor_user_id, actor_auth_subject,
              organization_id, operation_id, metadata
       FROM security_audit_events ORDER BY created_at`,
    );
    const types = new Set(events.rows.map((row) => row.event_type));
    for (const required of [
      "system.bootstrap_super_admin",
      "authentication.sign_in",
      "authentication.password.changed",
      "authentication.mfa.enrollment",
      "authentication.mfa.totp",
      "staff.invitation.created",
      "staff.invitation.accepted",
      "account.activated",
      "account.deactivated",
      "authentication.session.revoked",
      "authentication.session.signed_out",
      "recovery.password.completed",
      "authentication.mfa_recovery.prepared",
      "authentication.mfa_recovery.completed",
    ]) {
      expect(types.has(required), `missing audit event ${required}`).toBe(true);
    }
    const serialized = JSON.stringify(events.rows);
    for (const secret of [
      superAdminPassword,
      invitedPassword,
      firstBackupCode,
      "session_token",
      "eyJ",
    ]) {
      expect(serialized).not.toContain(secret);
    }

    const identities = await db.query<{
      email: string;
      application_user_id: string;
      auth_user_id: string;
      organization_id: string;
    }>(
      `SELECT lower(email) AS email, id AS application_user_id,
              auth_user_id, organization_id
       FROM users
       WHERE lower(email) = ANY($1::text[])`,
      [[superAdminEmail, invitedEmail, "staff-b@alulum.test"]],
    );
    const identityByEmail = new Map(
      identities.rows.map((identity) => [identity.email, identity]),
    );
    const superAdminIdentity = identityByEmail.get(superAdminEmail.toLowerCase());
    const invitedIdentity = identityByEmail.get(invitedEmail.toLowerCase());
    const staffBIdentity = identityByEmail.get("staff-b@alulum.test");
    expect(superAdminIdentity).toBeTruthy();
    expect(invitedIdentity).toBeTruthy();
    expect(staffBIdentity).toBeTruthy();

    const authenticatedSessionEvents = events.rows.filter(
      (event) =>
        event.outcome === "success" &&
        event.operation_id !== null &&
        new Set([
          "authentication.invitation.password_set",
          "authentication.mfa.enrollment",
          "authentication.invitation.onboarding_completed",
          "staff.invitation.created",
          "account.status.changed",
          "authentication.session.revoked",
          "authentication.session.signed_out",
        ]).has(event.event_type),
    );
    expect(authenticatedSessionEvents.length).toBeGreaterThanOrEqual(8);
    for (const event of authenticatedSessionEvents) {
      expect(event.actor_user_id, event.event_type).toBeTruthy();
      expect(event.actor_auth_subject, event.event_type).toBeTruthy();
      expect(event.organization_id, event.event_type).toBeTruthy();
      expect(event.metadata.session_id, event.event_type).toMatch(
        /^[0-9a-f-]{36}$/u,
      );
      expect(event.metadata.actor_resolution, event.event_type).toBe(
        "authenticated",
      );
    }

    const hasActor = (eventType: string, identity: typeof superAdminIdentity) =>
      events.rows.some(
        (event) =>
          event.event_type === eventType &&
          event.outcome === "success" &&
          event.actor_user_id === identity?.application_user_id &&
          event.actor_auth_subject === identity?.auth_user_id &&
          event.organization_id === identity?.organization_id,
      );
    expect(hasActor("staff.invitation.created", superAdminIdentity)).toBe(true);
    expect(
      hasActor("authentication.invitation.password_set", invitedIdentity),
    ).toBe(true);
    expect(
      hasActor("authentication.invitation.onboarding_completed", invitedIdentity),
    ).toBe(true);
    expect(hasActor("account.status.changed", superAdminIdentity)).toBe(true);
    expect(
      hasActor("authentication.session.revoked", staffBIdentity),
    ).toBe(true);

    expect(expiredRecoveryAuditID).not.toBe(wrongPasswordAuditID);
    const eventByOperationID = (operationID: string) =>
      events.rows.find((event) => event.operation_id === operationID);

    const expiredRecovery = eventByOperationID(expiredRecoveryAuditID);
    expect(expiredRecovery).toMatchObject({
      event_type: "authentication.mfa_recovery.request",
      outcome: "failure",
      actor_user_id: null,
      actor_auth_subject: null,
      organization_id: null,
      operation_id: expiredRecoveryAuditID,
    });
    expect(expiredRecovery?.metadata.actor_resolution).toBe("anonymous");

    const failedRecovery = eventByOperationID(wrongPasswordAuditID);
    expect(failedRecovery).toMatchObject({
      event_type: "authentication.mfa_recovery.request",
      outcome: "failure",
      actor_user_id: superAdminIdentity?.application_user_id,
      actor_auth_subject: superAdminIdentity?.auth_user_id,
      organization_id: superAdminIdentity?.organization_id,
      operation_id: wrongPasswordAuditID,
    });
    expect(failedRecovery?.metadata).toMatchObject({
      actor_resolution: "authenticated",
      session_id: wrongPasswordSessionID,
    });

    const systemExpiry = events.rows.find(
      (event) =>
        event.event_type === "authentication.session.expired" &&
        event.outcome === "success" &&
        event.metadata.session_id === expiredSessionID,
    );
    expect(systemExpiry).toMatchObject({
      actor_user_id: superAdminIdentity?.application_user_id,
      actor_auth_subject: superAdminIdentity?.auth_user_id,
      organization_id: superAdminIdentity?.organization_id,
    });
    expect(systemExpiry?.metadata).toMatchObject({
      actor_resolution: "system",
      session_id: expiredSessionID,
    });

    expect(expiredPasswordChangeAuditID).not.toBe(staffBPasswordChangeAuditID);

    const expiredPasswordChange = eventByOperationID(
      expiredPasswordChangeAuditID,
    );
    expect(expiredPasswordChange).toMatchObject({
      event_type: "authentication.password.changed",
      outcome: "failure",
      actor_user_id: null,
      actor_auth_subject: null,
      organization_id: null,
      operation_id: expiredPasswordChangeAuditID,
    });
    expect(expiredPasswordChange?.metadata.actor_resolution).toBe("anonymous");

    const failedPasswordChange = eventByOperationID(
      staffBPasswordChangeAuditID,
    );
    expect(failedPasswordChange).toMatchObject({
      actor_user_id: staffBIdentity?.application_user_id,
      actor_auth_subject: staffBIdentity?.auth_user_id,
      organization_id: staffBIdentity?.organization_id,
      operation_id: staffBPasswordChangeAuditID,
    });
    expect(failedPasswordChange?.metadata).toMatchObject({
      actor_resolution: "authenticated",
      session_id: staffBPasswordChangeSessionID,
    });

    const anonymousSessionFailure = events.rows.find(
      (event) =>
        event.event_type === "authentication.session.revoked" &&
        event.outcome === "failure" &&
        event.metadata.actor_resolution === "anonymous",
    );
    expect(anonymousSessionFailure).toMatchObject({
      actor_user_id: null,
      actor_auth_subject: null,
      organization_id: null,
    });
  });

  await test.step("post-mutation audit failure remains recoverable without duplicate events", async () => {
    const recoveryContext = await browser.newContext({
      baseURL: webBaseURL,
      ignoreHTTPSErrors: true,
    });
    const recoveryPage = await recoveryContext.newPage();
    await resetRateLimitBuckets();
    await login(recoveryPage, "staff-b@alulum.test", staffPassword);
    await recoveryPage.waitForURL("**/dashboard");
    await db.query(`
      CREATE OR REPLACE FUNCTION p84e1_reject_signout_audit() RETURNS trigger AS $$
      BEGIN
        IF NEW.event_type = 'authentication.session.signed_out' THEN
          RAISE EXCEPTION 'injected post-mutation audit finalization failure';
        END IF;
        RETURN NEW;
      END;
      $$ LANGUAGE plpgsql
    `);
    await db.query(`
      CREATE TRIGGER p84e1_reject_signout_audit_insert
      BEFORE INSERT ON security_audit_events
      FOR EACH ROW EXECUTE FUNCTION p84e1_reject_signout_audit()
    `);
    let operationID = "";
    try {
      const response = await recoveryPage.evaluate(async () => {
        const result = await fetch("/api/auth/sign-out", { method: "POST" });
        return {
          status: result.status,
          auditID: result.headers.get("x-security-audit-id"),
          auditStatus: result.headers.get("x-security-audit-status"),
        };
      });
      expect(response.status).toBe(200);
      expect(response.auditStatus).toBe("pending");
      operationID = response.auditID ?? "";
      expect(operationID).toMatch(
        /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/u,
      );
    } finally {
      await db.query(
        "DROP TRIGGER IF EXISTS p84e1_reject_signout_audit_insert ON security_audit_events",
      );
      await db.query("DROP FUNCTION IF EXISTS p84e1_reject_signout_audit()");
    }
    const pending = await db.query<{ state: string; outcome: string }>(
      "SELECT state, outcome FROM security_audit_operations WHERE id = $1",
      [operationID],
    );
    expect(pending.rows[0]).toMatchObject({
      state: "completed",
      outcome: "success",
    });

    reconcileSecurityAudit();
    reconcileSecurityAudit();
    const recovered = await db.query<{ state: string; count: number }>(
      `SELECT operation.state, count(event.id)::int AS count
       FROM security_audit_operations operation
       LEFT JOIN security_audit_events event ON event.operation_id = operation.id
       WHERE operation.id = $1
       GROUP BY operation.state`,
      [operationID],
    );
    expect(recovered.rows[0]).toEqual({ state: "finalized", count: 1 });
    await recoveryContext.close();
  });

  await test.step("save the authenticated session for the application restart phase", async () => {
    await context.storageState({ path: restartStorageState });
  });

  await context.close();
});
