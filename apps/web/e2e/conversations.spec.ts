import assert from "node:assert/strict";
import { test, expect, type Page } from "@playwright/test";

const webBaseURL = process.env.PLAYWRIGHT_BASE_URL;
const staffPassword = process.env.E2E_STAFF_PASSWORD;

assert.ok(webBaseURL, "PLAYWRIGHT_BASE_URL is required");
assert.ok(staffPassword, "E2E_STAFF_PASSWORD is required");
const password: string = staffPassword;

async function login(page: Page, email: string, secret: string) {
  await page.goto("/login");
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Kata sandi").fill(secret);
  await page.getByRole("button", { name: "Masuk" }).click();
  await page.waitForURL("**/dashboard");
}

test("real conversation create, list, and detail persist @restart-phase-1", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page, "staff-a@alulum.test", password);

  const title = `E2E web conversation ${Date.now()}`;
  await page.goto("/conversations");
  await expect(
    page.getByRole("heading", { name: "Percakapan", level: 1 }),
  ).toBeVisible();

  await page.getByLabel("Unit pendidikan").selectOption({
    label: "E2E Unit 1",
  });
  await page.getByLabel("Judul (opsional)").fill(title);
  await page.getByRole("button", { name: "Buat percakapan" }).click();

  await expect(page).toHaveURL(/\/conversations\/[0-9a-f-]{36}$/u);
  await expect(
    page.getByRole("heading", { name: title, level: 1 }),
  ).toBeVisible();
  await expect(
    page.getByText("E2E Unit 1", { exact: false }).first(),
  ).toBeVisible();
  const detailURL = page.url();

  await page.reload();
  await expect(
    page.getByRole("heading", { name: title, level: 1 }),
  ).toBeVisible();

  await page.goto("/conversations");
  const row = page.getByRole("link", { name: new RegExp(title, "u") });
  await expect(row).toBeVisible();
  await row.click();
  await expect(page).toHaveURL(detailURL);
  await expect(
    page.getByRole("heading", { name: title, level: 1 }),
  ).toBeVisible();

  await context.close();
});
