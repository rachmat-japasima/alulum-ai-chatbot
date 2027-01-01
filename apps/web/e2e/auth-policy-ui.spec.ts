import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdir } from "node:fs/promises";
import {
  test,
  expect,
  type Browser,
  type Page,
  type TestInfo,
} from "@playwright/test";
import { Pool } from "pg";
import { generateTotp } from "../b0-proof/totp.ts";

const webBaseURL = process.env.PLAYWRIGHT_BASE_URL;
const databaseURL = process.env.E2E_DATABASE_URL;
const staffPassword = process.env.E2E_STAFF_PASSWORD;
const screenshotDir = process.env.E2E_AUTH_UI_SCREENSHOT_DIR;

assert.ok(webBaseURL, "PLAYWRIGHT_BASE_URL is required");
assert.ok(databaseURL, "E2E_DATABASE_URL is required");
assert.ok(staffPassword, "E2E_STAFF_PASSWORD is required");
const password: string = staffPassword;

const db = new Pool({ connectionString: databaseURL, max: 4 });
const organizationID = "10000000-0000-0000-0000-000000000001";

type TestUser = {
  email: string;
  appUserId: string;
  authUserId: string;
};

async function createTestUser(input: {
  label: string;
  roleKey: string;
  scopeType: string;
  onboardingCompleted: boolean;
}): Promise<TestUser> {
  const template = await db.query<{
    name: string;
    role: string | null;
    password: string;
  }>(
    `SELECT u.name, u.role, a.password
     FROM auth."user" u
     JOIN auth.account a ON a."userId" = u.id
     WHERE lower(u.email) = 'staff-a@alulum.test'
       AND a.password IS NOT NULL
     LIMIT 1`,
  );
  const row = template.rows[0];
  assert.ok(row, "staff-a@alulum.test seeded credential account is required");
  const email = `auth-policy-ui-${input.label}-${Date.now()}-${randomUUID().slice(0, 8)}@alulum.test`;
  const displayName = `Auth Policy ${input.label}`;
  const authUserId = randomUUID();
  const appUserId = randomUUID();

  await db.query(
    `INSERT INTO auth."user"
       (id, name, email, "emailVerified", "createdAt", "updatedAt", role, "twoFactorEnabled")
     VALUES ($1, $2, $3, true, now(), now(), $4, false)`,
    [authUserId, displayName, email, row.role ?? "user"],
  );
  await db.query(
    `INSERT INTO auth.account
       (id, "accountId", "providerId", "userId", password, "createdAt", "updatedAt")
     VALUES ($1, $2, 'credential', $3, $4, now(), now())`,
    [randomUUID(), authUserId, authUserId, row.password],
  );
  await db.query(
    `INSERT INTO users
       (id, email, display_name, organization_id, auth_user_id,
        auth_onboarding_completed_at, status)
     VALUES ($1, $2, $3, $4, $5, $6, 'active')`,
    [
      appUserId,
      email,
      displayName,
      organizationID,
      authUserId,
      input.onboardingCompleted ? new Date() : null,
    ],
  );
  await db.query(
    `INSERT INTO user_role_assignments
       (id, user_id, role_id, scope_type, status, organization_id)
     SELECT $1, $2, roles.id, $3, 'active', $4
     FROM roles WHERE roles.key = $5`,
    [
      randomUUID(),
      appUserId,
      input.scopeType,
      organizationID,
      input.roleKey,
    ],
  );
  return { email, appUserId, authUserId };
}

let optionalPending: TestUser;
let mandatoryPending: TestUser;
let optionalProfile: TestUser;
let mandatoryProfile: TestUser;

test.beforeAll(async () => {
  optionalPending = await createTestUser({
    label: "optional-pending",
    roleKey: "authorized_staff",
    scopeType: "all_units",
    onboardingCompleted: false,
  });
  mandatoryPending = await createTestUser({
    label: "mandatory-pending",
    roleKey: "super_admin",
    scopeType: "system",
    onboardingCompleted: false,
  });
  optionalProfile = await createTestUser({
    label: "optional-profile",
    roleKey: "authorized_staff",
    scopeType: "all_units",
    onboardingCompleted: true,
  });
  mandatoryProfile = await createTestUser({
    label: "mandatory-profile",
    roleKey: "super_admin",
    scopeType: "system",
    onboardingCompleted: true,
  });
});

test.afterAll(async () => {
  await db.end();
});

async function expectNoHorizontalOverflow(page: Page) {
  const overflow = await page.evaluate(
    () =>
      document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(1);
}

async function signIn(page: Page, email: string) {
  await page.goto("/login");
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Kata sandi").fill(password);
  await page.getByRole("button", { name: "Masuk" }).click();
}

async function totpFor(setupKey: string): Promise<string> {
  return generateTotp(setupKey.replace(/\s+/gu, ""), Date.now(), 30, 6);
}

async function enrollMfa(page: Page, currentPassword: string) {
  await page
    .getByLabel("Konfirmasi kata sandi", { exact: true })
    .fill(currentPassword);
  const enrollmentResponse = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/auth/two-factor/enable",
  );
  await page.getByRole("button", { name: "Mulai pendaftaran MFA" }).click();
  expect((await enrollmentResponse).ok()).toBe(true);
  await expect(page.getByTestId("totp-setup-key")).toBeVisible();
  const setupKey =
    (await page.getByTestId("totp-setup-key").textContent())?.trim() ?? "";
  assert.ok(setupKey.length > 0, "TOTP setup key must render");
  await page.getByLabel("Kode authenticator").fill(await totpFor(setupKey));
  const verifyResponse = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/auth/two-factor/verify-totp",
  );
  await page
    .getByRole("button", { name: "Verifikasi", exact: true })
    .click();
  expect((await verifyResponse).ok()).toBe(true);
}

async function assertMinTouchTarget(locator: ReturnType<Page["locator"]>) {
  const box = await locator.boundingBox();
  assert.ok(box, "control must have a bounding box");
  expect(Math.round(box.height)).toBeGreaterThanOrEqual(44);
}

async function maybeScreenshot(
  page: Page,
  testInfo: TestInfo,
  name: string,
) {
  if (!screenshotDir) return;
  await mkdir(screenshotDir, { recursive: true });
  await page.screenshot({
    path: `${screenshotDir}/${name}.png`,
    fullPage: true,
  });
  await testInfo.attach(name, {
    body: await page.screenshot({ fullPage: true }),
    contentType: "image/png",
  });
}

async function newPage(browser: Browser) {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  return { context, page };
}

test("optional staff invitation onboarding can skip, and 403 MFA_REQUIRED returns to enrollment", async ({
  browser,
}, testInfo) => {
  const { context, page } = await newPage(browser);
  await signIn(page, optionalPending.email);
  await page.waitForURL("**/login/mfa-setup?onboarding=1");

  await expect(
    page.locator("p", { hasText: "MFA opsional untuk peran staf Anda" }).first(),
  ).toBeVisible();
  const skipButton = page.getByRole("button", {
    name: "Lewati untuk sekarang",
  });
  await expect(skipButton).toBeVisible();
  await expect(page.getByText(/MFA wajib untuk semua/iu)).toHaveCount(0);
  await assertMinTouchTarget(skipButton);

  for (const width of [390, 768, 1280]) {
    await page.setViewportSize({ width, height: 900 });
    await expectNoHorizontalOverflow(page);
  }
  const lightBackground = await page.evaluate(
    () => getComputedStyle(document.body).backgroundColor,
  );
  await page.evaluate(() => {
    document.documentElement.dataset.theme = "dark";
  });
  const darkBackground = await page.evaluate(
    () => getComputedStyle(document.body).backgroundColor,
  );
  expect(darkBackground).not.toBe(lightBackground);
  await expectNoHorizontalOverflow(page);
  await maybeScreenshot(page, testInfo, "onboarding-optional-dark-1280");
  await page.evaluate(() => {
    document.documentElement.dataset.theme = "light";
  });
  await page.setViewportSize({ width: 1280, height: 900 });

  await page.route("**/api/auth/onboarding/complete", (route) =>
    route.fulfill({
      status: 403,
      contentType: "application/json",
      headers: { "cache-control": "no-store" },
      body: JSON.stringify({
        error: { code: "MFA_REQUIRED", message: "MFA is required." },
      }),
    }),
  );
  await skipButton.click();
  await expect(page.locator('p[role="alert"]')).toContainText(
    "MFA wajib untuk peran Anda",
  );
  await expect(page.getByLabel("Konfirmasi kata sandi")).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Lewati untuk sekarang" }),
  ).toHaveCount(0);
  expect(new URL(page.url()).pathname).toBe("/login/mfa-setup");

  await page.unroute("**/api/auth/onboarding/complete");
  await page.reload();
  await expect(
    page.getByRole("button", { name: "Lewati untuk sekarang" }),
  ).toBeVisible();
  const completion = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/auth/onboarding/complete" &&
      response.request().method() === "POST",
  );
  await page
    .getByRole("button", { name: "Lewati untuk sekarang" })
    .click();
  expect((await completion).status()).toBe(200);
  await page.waitForURL("**/dashboard");
  const completed = await db.query<{ completed: string | null }>(
    "SELECT auth_onboarding_completed_at AS completed FROM users WHERE id = $1",
    [optionalPending.appUserId],
  );
  assert.ok(completed.rows[0]?.completed, "onboarding must be completed");
  await context.close();
});

test("mandatory role onboarding shows mandatory enrollment and no skip control", async ({
  browser,
}) => {
  const { context, page } = await newPage(browser);
  await signIn(page, mandatoryPending.email);
  await page.waitForURL("**/login/mfa-setup");

  await expect(
    page.getByText("MFA wajib untuk peran Super Admin", { exact: false }).first(),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Lewati untuk sekarang" }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "Mulai pendaftaran MFA" }),
  ).toBeVisible();

  await page.goto("/login/mfa-setup?onboarding=1");
  await expect(
    page.getByRole("button", { name: "Lewati untuk sekarang" }),
  ).toHaveCount(0);
  await expect(page.getByText(/MFA wajib untuk semua/iu)).toHaveCount(0);
  await context.close();
});

test("mandatory role profile shows Aktif (Wajib) and hides disable action", async ({
  browser,
}) => {
  const { context, page } = await newPage(browser);
  await signIn(page, mandatoryProfile.email);
  await page.waitForURL("**/login/mfa-setup");
  await enrollMfa(page, password);
  await page.waitForURL("**/dashboard");

  await page.goto("/profile");
  await expect(page.getByText("Aktif (Wajib)", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Nonaktifkan MFA" }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "Mulai pendaftaran MFA" }),
  ).toHaveCount(0);
  await context.close();
});

test("optional staff profile enrollment and disable form validation, errors, success, and a11y", async ({
  browser,
}, testInfo) => {
  const { context, page } = await newPage(browser);
  await signIn(page, optionalProfile.email);
  await page.waitForURL("**/dashboard");

  await page.goto("/profile");
  await expect(page.getByText("Belum aktif", { exact: true })).toBeVisible();
  await expect(
    page.locator("p", { hasText: "MFA opsional untuk peran staf Anda" }).first(),
  ).toBeVisible();
  await expect(page.getByText(/MFA wajib untuk semua/iu)).toHaveCount(0);
  await enrollMfa(page, password);
  await page.waitForURL("**/profile");

  await expect(page.getByText("Aktif", { exact: true })).toBeVisible();
  const disableButton = page.getByRole("button", {
    name: "Nonaktifkan MFA",
  });
  await expect(disableButton).toBeVisible();
  await assertMinTouchTarget(disableButton);
  await disableButton.click();

  const form = page.locator("#mfa-disable-form");
  await expect(form).toBeVisible();
  const currentPassword = form.locator("#mfa-disable-current-password");
  const codeInput = form.locator("#mfa-disable-code");
  const totpRadio = form.getByRole("radio", {
    name: "Kode authenticator (TOTP)",
  });
  const backupRadio = form.getByRole("radio", { name: "Kode pemulihan" });
  const submit = form.getByRole("button", {
    name: "Konfirmasi nonaktifkan MFA",
  });
  const cancel = form.getByRole("button", { name: "Batal" });

  await expect(form.getByLabel("Kata sandi saat ini")).toHaveAttribute(
    "autocomplete",
    "current-password",
  );
  await expect(codeInput).toHaveAttribute("autocomplete", "one-time-code");
  await expect(totpRadio).toBeChecked();
  await expect(
    form.getByRole("group", { name: "Metode verifikasi" }),
  ).toBeVisible();

  await assertMinTouchTarget(currentPassword);
  await assertMinTouchTarget(codeInput);
  await assertMinTouchTarget(submit);
  await assertMinTouchTarget(cancel);
  await assertMinTouchTarget(
    form.locator("label", { hasText: "Kode authenticator (TOTP)" }),
  );
  await assertMinTouchTarget(
    form.locator("label", { hasText: "Kode pemulihan" }),
  );

  // Keyboard operates the method selection.
  await totpRadio.focus();
  await page.keyboard.press("ArrowRight");
  await expect(backupRadio).toBeChecked();
  await expect(codeInput).toHaveAttribute("inputmode", "text");
  await expect(
    form.getByRole("textbox", { name: "Kode pemulihan" }),
  ).toBeVisible();
  await page.keyboard.press("ArrowLeft");
  await expect(totpRadio).toBeChecked();

  // Responsive and light/dark checks with the disable form open.
  for (const width of [390, 768, 1280]) {
    await page.setViewportSize({ width, height: 900 });
    await expectNoHorizontalOverflow(page);
  }
  await page.evaluate(() => {
    document.documentElement.dataset.theme = "dark";
  });
  await expectNoHorizontalOverflow(page);
  await maybeScreenshot(page, testInfo, "profile-disable-dark-1280");
  await page.evaluate(() => {
    document.documentElement.dataset.theme = "light";
  });
  await page.setViewportSize({ width: 1280, height: 900 });
  await maybeScreenshot(page, testInfo, "profile-disable-light-1280");
  await page.setViewportSize({ width: 390, height: 844 });
  await maybeScreenshot(page, testInfo, "profile-disable-light-390");
  await page.setViewportSize({ width: 1280, height: 900 });

  const disableRequests: Array<Record<string, unknown>> = [];
  let nextResponse: { status: number; body: unknown } = {
    status: 200,
    body: { data: { mfa_disabled: true, revoked_other_sessions: 2 } },
  };
  let responseGate: Promise<void> | null = null;
  await page.route("**/api/auth/mfa/disable", async (route) => {
    disableRequests.push(
      (route.request().postDataJSON() as Record<string, unknown>) ?? {},
    );
    if (responseGate) await responseGate;
    await route.fulfill({
      status: nextResponse.status,
      contentType: "application/json",
      headers: { "cache-control": "no-store" },
      body: JSON.stringify(nextResponse.body),
    });
  });

  // Client validation focuses the first invalid field.
  await submit.click();
  await expect(form.getByRole("alert")).toContainText(
    "Kata sandi saat ini wajib diisi.",
  );
  await expect(currentPassword).toBeFocused();
  expect(disableRequests).toHaveLength(0);

  await currentPassword.fill(password);
  await submit.click();
  await expect(form.getByRole("alert")).toContainText(
    "Kode authenticator wajib diisi.",
  );
  await expect(codeInput).toBeFocused();
  expect(disableRequests).toHaveLength(0);

  await codeInput.fill("123456");

  nextResponse = {
    status: 401,
    body: {
      error: {
        code: "CURRENT_PASSWORD_INVALID",
        message: "Current password is invalid.",
      },
    },
  };
  await submit.click();
  await expect(form.getByRole("alert")).toContainText(
    "Kata sandi saat ini tidak valid.",
  );
  await expect(currentPassword).toBeFocused();
  expect(disableRequests.at(-1)).toEqual({
    current_password: password,
    method: "totp",
    code: "123456",
  });

  nextResponse = {
    status: 401,
    body: {
      error: { code: "INVALID_MFA_CODE", message: "MFA code is invalid." },
    },
  };
  await submit.click();
  await expect(form.getByRole("alert")).toContainText("Kode MFA tidak valid");
  await expect(codeInput).toBeFocused();

  nextResponse = {
    status: 429,
    body: {
      error: { code: "RATE_LIMITED", message: "Too many attempts." },
    },
  };
  await submit.click();
  await expect(form.getByRole("alert")).toContainText("Tunggu 15 menit");
  await expect(form.getByRole("alert")).toBeFocused();

  // Success only after the response, with the confirmation live region.
  let releaseResponse: () => void = () => undefined;
  responseGate = new Promise<void>((resolve) => {
    releaseResponse = resolve;
  });
  nextResponse = {
    status: 200,
    body: { data: { mfa_disabled: true, revoked_other_sessions: 2 } },
  };
  await submit.click();
  await expect(page.getByText(/MFA berhasil dinonaktifkan/iu)).toHaveCount(0);
  releaseResponse();
  responseGate = null;
  const success = page.locator('p[role="status"]');
  await expect(success).toContainText("MFA berhasil dinonaktifkan");
  await expect(success).toContainText("sesi lain telah dicabut");
  await expect(success).toContainText("email keamanan");
  await expect(success).toHaveAttribute("aria-live", "polite");
  await expect(form).toHaveCount(0);
  await expect(disableButton).toHaveCount(0);

  // Reload restores server state; role rejection hides the form.
  await page.reload();
  await expect(disableButton).toBeVisible();
  nextResponse = {
    status: 403,
    body: {
      error: {
        code: "MFA_REQUIRED_BY_ROLE",
        message: "MFA is required for this role.",
      },
    },
  };
  await disableButton.click();
  await page.locator("#mfa-disable-current-password").fill(password);
  await page.locator("#mfa-disable-code").fill("123456");
  await page
    .locator("#mfa-disable-form")
    .getByRole("button", { name: "Konfirmasi nonaktifkan MFA" })
    .click();
  await expect(page.locator('p[role="alert"]')).toContainText(
    "MFA wajib untuk peran Anda dan tidak dapat dinonaktifkan.",
  );
  await expect(page.locator("#mfa-disable-form")).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "Nonaktifkan MFA" }),
  ).toHaveCount(0);
  await context.close();
});
