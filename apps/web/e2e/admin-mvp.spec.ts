import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test, expect, type Page, type Route } from "@playwright/test";

const webBaseURL = process.env.PLAYWRIGHT_BASE_URL;
const staffPassword = process.env.E2E_STAFF_PASSWORD;
const staffEmail = process.env.E2E_ADMIN_EMAIL ?? "staff-a@alulum.test";

assert.ok(webBaseURL, "PLAYWRIGHT_BASE_URL is required");
assert.ok(staffPassword, "E2E_STAFF_PASSWORD is required");
const password: string = staffPassword;
const conversationId = "23000000-0000-4000-8000-000000000002";
const now = "2026-12-23T08:00:00.000Z";

function fixture(name: string): Record<string, unknown> {
  const url = new URL(`../../../packages/contracts/mocks/admin-mvp/${name}`, import.meta.url);
  return JSON.parse(readFileSync(url, "utf8")) as Record<string, unknown>;
}

async function login(page: Page) {
  await page.goto("/login");
  await page.getByLabel("Email").fill(staffEmail);
  await page.getByLabel("Kata sandi").fill(password);
  await page.getByRole("button", { name: "Masuk" }).click();
  await page.waitForURL("**/dashboard");
}

async function expectNoHorizontalOverflow(page: Page) {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(1);
}

async function installAdminMocks(page: Page) {
  const list = fixture("admin-conversations-list.json");
  const detailBase = fixture("admin-conversation-detail.json");
  const messages = fixture("admin-conversation-messages.json");
  const reply = fixture("staff-reply.json");
  const units = fixture("education-units.json");
  let mode: "human" | "ai" = "human";
  let revision = 2;

  await page.route("**/api/v1/**", async (route: Route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const fulfill = (body: unknown, status = 200, headers: Record<string, string> = {}) =>
      route.fulfill({
        status,
        contentType: "application/json",
        headers: { "cache-control": "no-store", ...headers },
        body: JSON.stringify(body),
      });

    if (path === "/api/v1/education-units") return fulfill(units);
    if (path === "/api/v1/admin/conversations" && request.method() === "GET") {
      return fulfill(list);
    }
    if (path === `/api/v1/admin/conversations/${conversationId}` && request.method() === "GET") {
      const data = detailBase.data as Record<string, unknown>;
      return fulfill({
        data: {
          ...data,
          handling_mode: mode,
          assigned_user_id: mode === "human" ? data.assigned_user_id : null,
          assignee: mode === "human" ? data.assignee : null,
          handling_revision: revision,
        },
        meta: detailBase.meta,
      });
    }
    if (path === `/api/v1/admin/conversations/${conversationId}/messages`) {
      if (request.method() === "GET") {
        const data = messages.data as unknown[];
        return fulfill({
          ...messages,
          meta: { ...(messages.meta as object), pagination: { limit: 100, offset: 0, total: data.length } },
        });
      }
      return fulfill(reply, 201);
    }
    if (path.endsWith("/takeover")) {
      mode = "human";
      revision += 1;
      return fulfill({
        data: {
          conversation_id: conversationId,
          handling_mode: "human",
          assigned_user_id: "20000000-0000-4000-8000-000000000001",
          assignee: { id: "20000000-0000-4000-8000-000000000001", display_name: "Staff Unit A" },
          handling_revision: revision,
          changed: true,
          fenced_run_id: null,
          updated_at: now,
        },
        meta: detailBase.meta,
      });
    }
    if (path.endsWith("/return-to-ai")) {
      mode = "ai";
      revision += 1;
      return fulfill({
        data: {
          conversation_id: conversationId,
          handling_mode: "ai",
          assigned_user_id: null,
          assignee: null,
          handling_revision: revision,
          changed: true,
          fenced_run_id: null,
          updated_at: now,
        },
        meta: detailBase.meta,
      });
    }
    if (path === "/api/v1/admin/monitoring/snapshot") {
      return fulfill(fixture("monitoring-partial.json"));
    }
    if (path === "/api/v1/admin/audit-events") {
      return fulfill(fixture("audit-events.json"));
    }
    return route.continue();
  });
}

test("admin inbox and detail takeover/reply/return are usable on mobile and desktop", async ({ browser }) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await installAdminMocks(page);
  await login(page);

  await page.goto("/admin/conversations");
  await expect(page.getByRole("heading", { name: "Percakapan", level: 1 })).toBeVisible();
  await expect(page.getByText("Siti Rahmawati").first()).toBeVisible();
  await expect(page.getByText("Unit belum terdeteksi").first()).toBeVisible();

  await page.setViewportSize({ width: 360, height: 800 });
  await expectNoHorizontalOverflow(page);
  await page.setViewportSize({ width: 1280, height: 800 });
  await expectNoHorizontalOverflow(page);

  await page.getByRole("link", { name: /Siti Rahmawati/ }).first().click();
  await expect(page).toHaveURL(new RegExp(`/admin/conversations/${conversationId}$`, "u"));
  await expect(page.getByRole("heading", { name: "Biaya pendidikan semester", level: 1 })).toBeVisible();
  await expect(page.getByText("Manusia · AI dijeda").first()).toBeVisible();

  await page.getByLabel("Tulis balasan sebagai staf").fill("Balasan staf dari Playwright");
  await page.getByRole("button", { name: "Kirim balasan" }).click();
  await expect(page.getByText("Terima kasih, kami bantu cek.")).toBeVisible();
  await expect(page.getByText(/Balasan masuk antrean|Balasan staf tersimpan/)).toBeVisible();

  await page.getByRole("button", { name: "Kembalikan ke AI" }).first().click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("heading", { name: "Kembalikan ke AI?" })).toBeVisible();
  await dialog.getByRole("button", { name: "Kembalikan ke AI" }).click();
  await expect(page.getByText("AI aktif").first()).toBeVisible();
  await expect(page.getByLabel("Tulis balasan sebagai staf")).toHaveCount(0);

  await context.close();
});

test("monitoring partial and audit metadata stay readable and secret-safe across widths", async ({ browser }) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await installAdminMocks(page);
  await login(page);

  await page.goto("/monitoring");
  await expect(page.getByRole("heading", { name: "Pemantauan Sistem", level: 1 })).toBeVisible();
  await expect(page.getByText(/Status sebagian/)).toBeVisible();
  await expect(page.getByText("REDIS_UNAVAILABLE").first()).toBeVisible();
  await expect(page.getByText(/OFF \/ FTS-only/).first()).toBeVisible();
  for (const width of [360, 768, 1280]) {
    await page.setViewportSize({ width, height: 900 });
    await expectNoHorizontalOverflow(page);
  }

  await page.goto("/audit");
  await expect(page.getByRole("heading", { name: "Log Audit", level: 1 })).toBeVisible();
  await page.getByRole("button", { name: /Staff Unit A/ }).first().click();
  await expect(page.getByText("Metadata aman (hasil redaksi API)")).toBeVisible();
  await expect(page.getByText("conversation_id").first()).toBeVisible();
  await expect(page.getByText("MUST_NOT_APPEAR")).toHaveCount(0);

  await context.close();
});
