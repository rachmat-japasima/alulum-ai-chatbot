import assert from "node:assert/strict";
import { test, expect, type Cookie, type Page } from "@playwright/test";
import { Pool } from "pg";
import { generateTotp } from "../b0-proof/totp.ts";

const webBaseURL = process.env.PLAYWRIGHT_BASE_URL;
const databaseURL = process.env.E2E_DATABASE_URL;
const superAdminEmail = process.env.E2E_SUPER_ADMIN_EMAIL;
const superAdminPassword = process.env.E2E_SUPER_ADMIN_PASSWORD;
const staffPassword = process.env.E2E_STAFF_PASSWORD;
const runtimeURL = process.env.E2E_AGENT_RUNTIME_URL;
const restartStorageState = process.env.E2E_RESTART_STORAGE_STATE;

assert.ok(webBaseURL, "PLAYWRIGHT_BASE_URL is required");
assert.ok(databaseURL, "E2E_DATABASE_URL is required");
assert.ok(superAdminEmail, "E2E_SUPER_ADMIN_EMAIL is required");
assert.ok(superAdminPassword, "E2E_SUPER_ADMIN_PASSWORD is required");
assert.ok(staffPassword, "E2E_STAFF_PASSWORD is required");
assert.ok(runtimeURL, "E2E_AGENT_RUNTIME_URL is required");
assert.ok(restartStorageState, "E2E_RESTART_STORAGE_STATE is required");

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

async function expectSanitizedResponse(response: import("@playwright/test").Response) {
  expect(response.status()).toBeLessThan(400);
  const body = await response.text();
  expect(body).not.toMatch(/"(?:token|sessionToken|accessToken|idToken)"\s*:/u);
  expect(body).not.toMatch(/eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+/u);
}

async function totpFor(text: string): Promise<string> {
  const uri = new URL(text.trim());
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
    (response) => new URL(response.url()).pathname === "/api/auth/two-factor/verify-totp",
  );
  await page.getByRole("button", { name: "Verifikasi", exact: true }).click();
  await expectSanitizedResponse(await responsePromise);
  await page.waitForURL("**/dashboard");
}

async function logout(page: Page) {
  await page.getByRole("button", { name: "Keluar" }).click();
  await page.waitForURL("**/login");
}

async function getJSON<T>(page: Page, path: string): Promise<{ status: number; body: T }> {
  return page.evaluate(
    async (requestPath) => {
      const response = await fetch(requestPath, {
        credentials: "same-origin",
        cache: "no-store",
      });
      return {
        status: response.status,
        body: (await response.json().catch(() => null)) as T,
      };
    },
    path,
  );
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

  await test.step("unauthenticated browser is redirected and public auth surfaces stay closed", async () => {
    await page.goto("/");
    await expect(page).toHaveURL(/\/login$/u);
    expect(await page.evaluate(() => document.cookie)).not.toContain("session_token");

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
      (response) => new URL(response.url()).pathname === "/api/auth/two-factor/enable",
    );
    await page.getByRole("button", { name: "Mulai pendaftaran MFA" }).click();
    await expectSanitizedResponse(await enrollmentResponse);
    await expect(page.getByText("Kode pemulihan")).toBeVisible();
    totpURI = (await page.locator("code").first().textContent())?.trim() ?? "";
    firstBackupCode =
      (await page.locator("code").nth(1).textContent())?.split(/\s+/u)[0]?.trim() ?? "";
    expect(totpURI).toMatch(/^otpauth:\/\/totp\//u);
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
    expect(await page.evaluate(() => document.cookie)).not.toContain("session_token");
    const storage = await page.evaluate(() => ({
      local: JSON.stringify(localStorage),
      session: JSON.stringify(sessionStorage),
      url: location.href,
    }));
    expect(JSON.stringify(storage)).not.toMatch(/eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+/u);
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
        new URL(response.url()).pathname === "/api/auth/two-factor/verify-backup-code",
    );
    await page.getByRole("button", { name: "Verifikasi kode pemulihan" }).click();
    await expectSanitizedResponse(await backupResponse);
    await page.waitForURL("**/dashboard");
  });

  await test.step("backup code is single use", async () => {
    await logout(page);
    await login(page, superAdminEmail, superAdminPassword);
    await page.waitForURL("**/login/two-factor");
    await page.getByLabel("Gunakan kode pemulihan").fill(firstBackupCode);
    await page.getByRole("button", { name: "Verifikasi kode pemulihan" }).click();
    await expect(page.getByRole("alert")).toBeVisible();
    await completeTotpChallenge(page, totpURI);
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
    expect(after.rows[0]?.count ?? 0).toBeGreaterThan(before.rows[0]?.count ?? 0);
  });

  await test.step("same-origin BFF blocks CSRF and preserves SSE plus idempotency", async () => {
    await logout(page);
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

    const replay = await page.evaluate(async ({ runID }) => {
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
    }, { runID: first.runID });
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
    expect(stats.runs.filter((run) => run.status === "running")).toHaveLength(1);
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

  await test.step("browser-visible responses and storage never expose assertions", async () => {
    const summary = await getJSON<Record<string, unknown>>(page, "/api/v1/auth/me");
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
    expect(JSON.stringify(browserState)).not.toMatch(/eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+/u);
    expect(browserState.cookies).not.toContain("session_token");
  });

  await test.step("save the authenticated session for the application restart phase", async () => {
    await context.storageState({ path: restartStorageState });
  });

  await context.close();
});
