import assert from "node:assert/strict";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import {
  test,
  expect,
  type Browser,
  type BrowserContext,
  type Page,
  type Route,
} from "@playwright/test";

const webBaseURL = process.env.PLAYWRIGHT_BASE_URL;
const staffPassword = process.env.E2E_STAFF_PASSWORD;
assert.ok(webBaseURL, "PLAYWRIGHT_BASE_URL is required");
assert.ok(staffPassword, "E2E_STAFF_PASSWORD is required");
const password: string = staffPassword;

const ACCOUNTS = {
  none: "activity-none@alulum.test",
  monitoring: "activity-monitoring@alulum.test",
  knowledge: "activity-knowledge@alulum.test",
  admin: "activity-admin@alulum.test",
  monitoringKnowledge: "activity-monitoring-knowledge@alulum.test",
  knowledgeAdmin: "activity-knowledge-admin@alulum.test",
  monitoringAdmin: "activity-monitoring-admin@alulum.test",
  all: "activity-all@alulum.test",
} as const;
type Account = keyof typeof ACCOUNTS;

const TWO_HOURS_AGO = new Date(
  Date.now() - (2 * 60 + 5) * 60 * 1000,
).toISOString();
const OWNER_ID = "20000000-0000-4000-8000-000000000101";
const UNIT_ID = "21000000-0000-4000-8000-000000000001";
const SCREENSHOT_DIR = process.env.EVIDENCE_SCREENSHOT_DIR;

function fixture(name: string): Record<string, unknown> {
  const url = new URL(
    `../../../packages/contracts/mocks/admin-mvp/${name}`,
    import.meta.url,
  );
  return JSON.parse(readFileSync(url, "utf8")) as Record<string, unknown>;
}

function version(id: string, documentId: string, overrides: Record<string, unknown> = {}) {
  return {
    id: `${id}-v1`,
    document_id: documentId,
    version_number: 1,
    status: "failed",
    original_filename: "dokumen.txt",
    mime_type: "text/plain",
    size_bytes: 100,
    extraction_char_count: 100,
    extraction_byte_count: 100,
    language: "id",
    revision: 1,
    created_by: OWNER_ID,
    created_at: "2026-12-20T03:40:00Z",
    updated_at: "2026-12-20T04:00:00Z",
    created_by_display_name: "Rina Maulani",
    academic_year: null,
    valid_from: null,
    valid_until: null,
    failure_code: null,
    extracted_at: null,
    approved_at: null,
    published_at: null,
    superseded_at: null,
    archived_at: null,
    reviewed_by: null,
    reviewed_by_display_name: null,
    published_by: null,
    published_by_display_name: null,
    content_sha256: null,
    version_notes: null,
    latest_job: {
      id: `${id}-job`,
      kind: "extract",
      state: "failed",
      attempts: 1,
      max_attempts: 3,
      available_at: "2026-12-20T04:00:00Z",
      lease_expires_at: null,
      last_error_code: "INTERNAL",
      updated_at: "2026-12-20T04:00:00Z",
      age_seconds: 120,
      attention: true,
    },
    ...overrides,
  };
}

function documentFixture(
  id: string,
  title: string,
  overrides: Record<string, unknown> = {},
) {
  return {
    id,
    title,
    category: "Umum",
    education_unit_id: UNIT_ID,
    status: "published",
    revision: 1,
    created_by: OWNER_ID,
    created_at: "2026-12-20T03:40:00Z",
    updated_at: TWO_HOURS_AGO,
    archived_at: null,
    latest_version: version(id, id),
    published_version: null,
    latest_version_status: "failed",
    has_published_version: true,
    version_count: 1,
    archive_reason: null,
    latest_review_decision: null,
    ...overrides,
  };
}

function knowledgePage(documents: unknown[], total = documents.length) {
  return {
    data: documents,
    meta: {
      pagination: { limit: Math.max(5, documents.length), offset: 0, total },
    },
  };
}

function conversationFixture(
  id: string,
  title: string,
  overrides: Record<string, unknown> = {},
) {
  return {
    id,
    title,
    status: "active",
    handling_mode: "human",
    assigned_user_id: null,
    assignee: null,
    handling_revision: 1,
    education_unit_id: UNIT_ID,
    unit_state: "resolved",
    channel: { key: "web", type: "web", provider: "alulum" },
    contact: null,
    owner_user_id: null,
    last_message_at: "2026-12-20T04:00:00.000Z",
    active_run: null,
    created_at: "2026-12-20T03:00:00.000Z",
    updated_at: "2026-12-20T04:00:00.000Z",
    ...overrides,
  };
}

function conversationPage(items: unknown[], total = items.length) {
  return {
    data: items,
    meta: {
      pagination: { limit: Math.max(5, items.length), offset: 0, total },
    },
  };
}

function monitoringSnapshot(overrides: {
  queued?: number;
  running?: number;
  inboundQueued?: number;
  inboundLeased?: number;
  inboundDead?: number;
  outboxPending?: number;
  outboxProcessing?: number;
  outboxDead?: number;
  attention?: number;
} = {}) {
  const body = fixture("monitoring-snapshot.json") as {
    data: {
      components: {
        agent_runs: { queued: number; running: number };
        queues: {
          inbound: { counts: { queued: number; leased: number; dead_lettered: number } };
          outbox: { counts: { pending: number; processing: number; dead_lettered: number } };
        };
        knowledge_attention: { attention_count: number };
      };
    };
  };
  const components = body.data.components;
  components.agent_runs.queued = overrides.queued ?? 0;
  components.agent_runs.running = overrides.running ?? 0;
  components.queues.inbound.counts = {
    queued: overrides.inboundQueued ?? 0,
    leased: overrides.inboundLeased ?? 0,
    dead_lettered: overrides.inboundDead ?? 0,
  };
  components.queues.outbox.counts = {
    pending: overrides.outboxPending ?? 0,
    processing: overrides.outboxProcessing ?? 0,
    dead_lettered: overrides.outboxDead ?? 0,
  };
  components.knowledge_attention.attention_count = overrides.attention ?? 0;
  return body;
}

type MockEndpoint = { status?: number; body?: unknown; delayMs?: number };
type MockConfig = {
  knowledge: MockEndpoint;
  humanConversations: MockEndpoint;
  activeConversations: MockEndpoint;
  monitoring: MockEndpoint;
};
type MockRequest = {
  kind: keyof MockConfig;
  limit: number;
  mode: string | null;
  status: string | null;
  jobAttention: string | null;
};

function emptyConfig(): MockConfig {
  return {
    knowledge: { body: knowledgePage([], 0) },
    humanConversations: { body: conversationPage([], 0) },
    activeConversations: { body: conversationPage([], 0) },
    monitoring: { body: monitoringSnapshot() },
  };
}

function richConfig(): MockConfig {
  return {
    knowledge: {
      body: knowledgePage(
        [
          documentFixture("doc-1", "Brosur SPMB 2026/2027"),
          documentFixture("doc-2", "Jadwal Kurikulum Semester Genap", {
            latest_version_status: "pending_review",
            latest_review_decision: "changes_requested",
          }),
        ],
        2,
      ),
    },
    humanConversations: {
      body: conversationPage(
        [conversationFixture("conv-human-1", "Pendaftaran SPMB Gelombang 1")],
        1,
      ),
    },
    activeConversations: {
      body: conversationPage(
        [
          conversationFixture("conv-run-1", "Pertanyaan biaya sekolah — SD", {
            active_run: { id: "run-1", status: "running" },
            assignee: { id: "u-1", display_name: "ANDI" },
          }),
          conversationFixture("conv-run-2", "Percakapan tanpa agen aktif"),
        ],
        2,
      ),
    },
    monitoring: {
      body: monitoringSnapshot({
        queued: 1,
        running: 2,
        inboundLeased: 1,
        outboxPending: 3,
        outboxProcessing: 1,
        inboundDead: 1,
        outboxDead: 1,
        attention: 2,
      }),
    },
  };
}

async function installMock(page: Page, config: MockConfig) {
  const requests: MockRequest[] = [];
  const errorBody = (status: number) => ({
    error: {
      code:
        status === 401
          ? "UNAUTHENTICATED"
          : status === 403
            ? "FORBIDDEN"
            : "UNAVAILABLE",
      message: "mock error",
    },
  });
  await page.route("**/api/v1/**", async (route: Route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    let kind: keyof MockConfig | null = null;
    if (path === "/api/v1/knowledge/documents") kind = "knowledge";
    else if (path === "/api/v1/admin/conversations") {
      if (url.searchParams.get("mode") === "human") kind = "humanConversations";
      else if (url.searchParams.get("status") === "active") {
        kind = "activeConversations";
      }
    } else if (path === "/api/v1/admin/monitoring/snapshot") {
      kind = "monitoring";
    }
    if (!kind) {
      await route.continue();
      return;
    }
    const endpoint = config[kind];
    requests.push({
      kind,
      limit: Number(url.searchParams.get("limit") ?? 0),
      mode: url.searchParams.get("mode"),
      status: url.searchParams.get("status"),
      jobAttention: url.searchParams.get("job_attention"),
    });
    const delay = endpoint.delayMs ?? 0;
    const status = endpoint.status ?? 200;
    const body = endpoint.body ?? errorBody(status);
    if (delay > 0) await new Promise((resolve) => setTimeout(resolve, delay));
    await route.fulfill({
      status,
      contentType: "application/json",
      headers: { "cache-control": "no-store" },
      body: JSON.stringify(body),
    });
  });
  return { config, requests };
}

const storageStates: Partial<
  Record<Account, Awaited<ReturnType<BrowserContext["storageState"]>>>
> = {};

test.beforeAll(async ({ browser }) => {
  for (const account of Object.keys(ACCOUNTS) as Account[]) {
    const context = await browser.newContext({
      baseURL: webBaseURL,
      ignoreHTTPSErrors: true,
    });
    const page = await context.newPage();
    await page.goto("/login");
    await page.getByLabel("Email").fill(ACCOUNTS[account]);
    await page.getByLabel("Kata sandi").fill(password);
    await page.getByRole("button", { name: "Masuk" }).click();
    await page.waitForURL("**/dashboard");
    storageStates[account] = await context.storageState();
    await context.close();
  }
});

async function gotoProfile(page: Page) {
  await page.goto("/profile");
  await expect(page.getByRole("heading", { name: "Profil", level: 1 })).toBeVisible();
}

async function openTrigger(
  browser: Browser,
  account: Account,
  config: MockConfig,
  viewport?: { width: number; height: number },
) {
  const { context, page } = await newPageFor(browser, account, viewport);
  const mock = await installMock(page, config);
  await gotoProfile(page);
  const trigger = page.getByRole("button", { name: /^Pusat Aktivitas/u });
  await expect(trigger).toBeVisible();
  await trigger.click();
  const dialog = page.getByRole("dialog", { name: "Pusat Aktivitas" });
  await expect(dialog).toBeVisible();
  return { context, page, mock, trigger, dialog };
}

async function shot(page: Page, name: string) {
  if (!SCREENSHOT_DIR) return;
  mkdirSync(SCREENSHOT_DIR, { recursive: true });
  await page.screenshot({ path: join(SCREENSHOT_DIR, `${name}.png`) });
}

async function noHorizontalOverflow(page: Page) {
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(1);
}

async function newPageFor(
  browser: Browser,
  account: Account,
  viewport?: { width: number; height: number },
) {
  const storageState = storageStates[account];
  if (!storageState) throw new Error(`No session for ${account}`);
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
    storageState,
    ...(viewport ? { viewport } : {}),
  });
  return { context, page: await context.newPage() };
}

test("permission matrix controls trigger, badge, sections, and API calls", async ({
  browser,
}) => {
  const cases: Array<{
    account: Account;
    label: string | null;
    attention: boolean;
    running: boolean;
    monitoring: boolean;
    knowledge: boolean;
    admin: boolean;
  }> = [
    { account: "none", label: null, attention: false, running: false, monitoring: false, knowledge: false, admin: false },
    { account: "monitoring", label: "Pusat Aktivitas, 2 perlu tindakan", attention: true, running: true, monitoring: true, knowledge: false, admin: false },
    { account: "knowledge", label: "Pusat Aktivitas, 2 perlu tindakan", attention: true, running: false, monitoring: false, knowledge: true, admin: false },
    { account: "admin", label: "Pusat Aktivitas, 1 perlu tindakan", attention: true, running: true, monitoring: false, knowledge: false, admin: true },
    { account: "monitoringKnowledge", label: "Pusat Aktivitas, 2 perlu tindakan", attention: true, running: true, monitoring: true, knowledge: true, admin: false },
    { account: "knowledgeAdmin", label: "Pusat Aktivitas, 3 perlu tindakan", attention: true, running: true, monitoring: false, knowledge: true, admin: true },
    { account: "monitoringAdmin", label: "Pusat Aktivitas, 3 perlu tindakan", attention: true, running: true, monitoring: true, knowledge: false, admin: true },
    { account: "all", label: "Pusat Aktivitas, 3 perlu tindakan", attention: true, running: true, monitoring: true, knowledge: true, admin: true },
  ];

  for (const item of cases) {
    const { context, page } = await newPageFor(browser, item.account, {
      width: 1280,
      height: 900,
    });
    const mock = await installMock(page, richConfig());
    await gotoProfile(page);
    const trigger = page.getByRole("button", { name: /^Pusat Aktivitas/u });
    if (!item.label) {
      await expect(trigger).toHaveCount(0, { timeout: 5_000 });
      await expect(
        page.getByRole("group", { name: "Pilihan tema tampilan" }),
      ).toBeVisible();
      expect(mock.requests).toEqual([]);
      await context.close();
      continue;
    }
    await expect(page.getByRole("button", { name: item.label, exact: true })).toBeVisible();
    await trigger.click();
    const dialog = page.getByRole("dialog", { name: "Pusat Aktivitas" });
    await expect(dialog).toBeVisible();
    await expect(
      dialog.getByRole("heading", { name: "Perlu tindakan", level: 3 }),
    ).toHaveCount(item.attention ? 1 : 0);
    await expect(
      dialog.getByRole("heading", { name: "Sedang berjalan", level: 3 }),
    ).toHaveCount(item.running ? 1 : 0);
    await expect(
      dialog.getByRole("link", { name: "Buka Pemantauan →", exact: true }),
    ).toHaveCount(item.monitoring ? 1 : 0);
    await expect(
      dialog.getByRole("link", { name: "Antrean Pengetahuan →", exact: true }),
    ).toHaveCount(item.knowledge ? 1 : 0);
    const kinds = new Set(mock.requests.map((request) => request.kind));
    expect(kinds.has("monitoring")).toBe(item.monitoring);
    expect(kinds.has("knowledge")).toBe(item.knowledge);
    expect(kinds.has("humanConversations")).toBe(item.admin);
    expect(kinds.has("activeConversations")).toBe(item.admin);
    await context.close();
  }
});

test("badge caps at 9+ and healthy queued/processing work never badges", async ({
  browser,
}) => {
  const capped = richConfig();
  capped.knowledge = {
    body: knowledgePage([documentFixture("doc-1", "Brosur SPMB 2026/2027")], 12),
  };
  const first = await newPageFor(browser, "knowledge");
  await installMock(first.page, capped);
  await gotoProfile(first.page);
  const trigger = first.page.getByRole("button", {
    name: "Pusat Aktivitas, 12 perlu tindakan",
    exact: true,
  });
  await expect(trigger).toBeVisible();
  const badge = first.page.getByTestId("activity-center-badge");
  await expect(badge).toHaveText("9+");
  await expect(badge).toHaveAttribute("aria-hidden", "true");
  await first.context.close();

  const healthy = emptyConfig();
  healthy.monitoring = {
    body: monitoringSnapshot({
      queued: 3,
      running: 1,
      inboundQueued: 2,
      inboundLeased: 4,
      outboxPending: 5,
      outboxProcessing: 2,
      attention: 0,
    }),
  };
  const second = await newPageFor(browser, "monitoring");
  await installMock(second.page, healthy);
  await gotoProfile(second.page);
  await expect(
    second.page.getByRole("button", { name: "Pusat Aktivitas", exact: true }),
  ).toBeVisible();
  await expect(second.page.getByTestId("activity-center-badge")).toHaveCount(0);
  await second.context.close();
});

test("loads on open only, shows skeleton, refreshes manually, and never polls", async ({
  browser,
}) => {
  const config = richConfig();
  const { context, page } = await newPageFor(browser, "knowledge");
  const mock = await installMock(page, config);
  await gotoProfile(page);
  await expect(
    page.getByRole("button", { name: "Pusat Aktivitas, 2 perlu tindakan", exact: true }),
  ).toBeVisible();
  expect(mock.requests.length).toBeGreaterThan(0);
  expect(mock.requests.every((request) => request.limit === 1)).toBe(true);
  mock.requests.length = 0;

  config.knowledge.delayMs = 500;
  const trigger = page.getByRole("button", { name: /^Pusat Aktivitas/u });
  await trigger.click();
  const panel = page.getByRole("dialog", { name: "Pusat Aktivitas" });
  await expect(panel).toHaveAttribute("aria-busy", "true");
  await expect(panel.getByRole("status")).toHaveText("Memuat aktivitas…");
  await expect(panel.getByText("Memuat aktivitas…").first()).toBeVisible();
  await expect(panel.locator("div.h-14")).toHaveCount(3);
  await expect(panel.getByRole("link", { name: /Brosur SPMB/u })).toBeVisible();
  await expect(panel).not.toHaveAttribute("aria-busy", "true");
  expect(mock.requests).toHaveLength(1);
  expect(mock.requests[0]).toMatchObject({ kind: "knowledge", limit: 5, jobAttention: "true" });

  await page.waitForTimeout(1100);
  expect(mock.requests).toHaveLength(1);

  config.knowledge.delayMs = 0;
  await panel.getByRole("button", { name: "Muat ulang aktivitas" }).click();
  await expect(panel.getByRole("status")).toHaveText("Aktivitas diperbarui.");
  await expect(panel.getByRole("link", { name: /Brosur SPMB/u })).toBeVisible();
  expect(mock.requests).toHaveLength(2);
  await page.waitForTimeout(1100);
  expect(mock.requests).toHaveLength(2);
  await context.close();
});

test("empty panel and empty running section use the approved copy", async ({
  browser,
}) => {
  const empty = await newPageFor(browser, "all");
  await installMock(empty.page, emptyConfig());
  await gotoProfile(empty.page);
  await empty.page.getByRole("button", { name: "Pusat Aktivitas", exact: true }).click();
  const emptyDialog = empty.page.getByRole("dialog", { name: "Pusat Aktivitas" });
  await expect(emptyDialog.getByText("Tidak ada aktivitas", { exact: true })).toBeVisible();
  await expect(emptyDialog.getByText("Semua pekerjaan berjalan normal.", { exact: true })).toBeVisible();
  await expect(
    emptyDialog.getByRole("heading", { name: "Perlu tindakan", level: 3 }),
  ).toHaveCount(0);
  await expect(
    emptyDialog.getByRole("heading", { name: "Sedang berjalan", level: 3 }),
  ).toHaveCount(0);
  await expect(
    emptyDialog.getByRole("link", { name: "Buka Pemantauan →", exact: true }),
  ).toBeVisible();
  await empty.context.close();

  const attentionOnly = await newPageFor(browser, "all");
  const config = emptyConfig();
  config.knowledge = {
    body: knowledgePage([documentFixture("doc-1", "Brosur SPMB 2026/2027")], 1),
  };
  await installMock(attentionOnly.page, config);
  await gotoProfile(attentionOnly.page);
  await attentionOnly.page
    .getByRole("button", { name: "Pusat Aktivitas, 1 perlu tindakan", exact: true })
    .click();
  const dialog = attentionOnly.page.getByRole("dialog", { name: "Pusat Aktivitas" });
  await expect(
    dialog.getByRole("heading", { name: "Perlu tindakan", level: 3 }),
  ).toBeVisible();
  await expect(
    dialog.getByRole("heading", { name: "Sedang berjalan", level: 3 }),
  ).toBeVisible();
  await expect(dialog.getByText("Tidak ada aktivitas berjalan.", { exact: true })).toBeVisible();
  await attentionOnly.context.close();
});

test("per-section error retries without hiding other sections; 403 is omitted", async ({
  browser,
}) => {
  const config = richConfig();
  config.monitoring = { status: 503, body: { error: { code: "MONITORING_UNAVAILABLE", message: "down" } } };
  const { context, page } = await newPageFor(browser, "all");
  const mock = await installMock(page, config);
  await gotoProfile(page);
  await page.getByRole("button", { name: /^Pusat Aktivitas/u }).click();
  const panel = page.getByRole("dialog", { name: "Pusat Aktivitas" });
  const monitoringError = panel
    .getByRole("alert")
    .filter({ hasText: "Pemantauan tidak dapat dimuat." });
  await expect(monitoringError).toBeVisible();
  await expect(panel.getByRole("link", { name: /Brosur SPMB/u })).toBeVisible();
  await expect(
    panel.getByRole("link", { name: /Pendaftaran SPMB Gelombang 1/u }),
  ).toBeVisible();
  mock.config.monitoring = richConfig().monitoring;
  await monitoringError.getByRole("button", { name: "Coba lagi" }).click();
  await expect(panel.getByRole("alert")).toHaveCount(0);
  await expect(panel.getByText("Antrean 1 · Berjalan 2", { exact: true })).toBeVisible();
  await expect(panel.getByRole("status")).toHaveText("Aktivitas diperbarui.");

  mock.config.knowledge = { status: 500, body: { error: { code: "INTERNAL", message: "down" } } };
  await panel.getByRole("button", { name: "Muat ulang aktivitas" }).click();
  const knowledgeError = panel
    .getByRole("alert")
    .filter({ hasText: "Pengetahuan tidak dapat dimuat." });
  await expect(knowledgeError).toBeVisible();
  await expect(panel.getByText("Antrean 1 · Berjalan 2", { exact: true })).toBeVisible();
  mock.config.knowledge = richConfig().knowledge;
  await knowledgeError.getByRole("button", { name: "Coba lagi" }).click();
  await expect(panel.getByRole("alert")).toHaveCount(0);
  await expect(panel.getByRole("link", { name: /Brosur SPMB/u })).toBeVisible();
  await context.close();
});

test("403 source is omitted without an error box", async ({ browser }) => {
  const { context, page } = await newPageFor(browser, "monitoringKnowledge");
  const config = richConfig();
  config.monitoring = { status: 403, body: { error: { code: "FORBIDDEN", message: "no" } } };
  await installMock(page, config);
  await gotoProfile(page);
  await page.getByRole("button", { name: /^Pusat Aktivitas/u }).click();
  const panel = page.getByRole("dialog", { name: "Pusat Aktivitas" });
  await expect(panel.getByRole("link", { name: /Brosur SPMB/u })).toBeVisible();
  await expect(
    panel.getByRole("heading", { name: "Sedang berjalan", level: 3 }),
  ).toHaveCount(0);
  await expect(panel.getByRole("alert")).toHaveCount(0);
  await expect(panel.getByText(/Pemantauan tidak dapat dimuat/u)).toHaveCount(0);
  await context.close();
});

test("401 shows the session message and hides sections and footer", async ({
  browser,
}) => {
  const config = richConfig();
  config.knowledge = { status: 401, body: { error: { code: "UNAUTHENTICATED", message: "invalid" } } };
  const { context, page } = await newPageFor(browser, "knowledge");
  await installMock(page, config);
  await gotoProfile(page);
  const trigger = page.getByRole("button", { name: "Pusat Aktivitas", exact: true });
  await expect(trigger).toBeVisible();
  await trigger.click();
  const panel = page.getByRole("dialog", { name: "Pusat Aktivitas" });
  await expect(
    panel.getByText("Sesi Anda tidak valid. Masuk kembali lalu coba lagi.", {
      exact: true,
    }),
  ).toBeVisible();
  await expect(panel.getByRole("heading", { level: 3 })).toHaveCount(0);
  await expect(
    panel.getByRole("link", { name: "Antrean Pengetahuan →", exact: true }),
  ).toHaveCount(0);
  await context.close();
});

test("desktop popover geometry, keyboard focus order, Escape, outside click, and targets", async ({
  browser,
}) => {
  const { context, page, trigger } = await openTrigger(
    browser,
    "all",
    richConfig(),
    { width: 1280, height: 900 },
  );
  const panel = page.getByRole("dialog", { name: "Pusat Aktivitas" });
  await expect(panel).toHaveAttribute("aria-modal", "false");
  await expect(panel).toHaveAttribute("id", "activity-center-panel");
  await expect(panel).toHaveAttribute("aria-labelledby", "activity-center-title");
  await expect(panel.getByRole("heading", { name: "Pusat Aktivitas", level: 2 })).toBeVisible();
  await expect(panel.getByText(/^Diperbarui \d{2}\.\d{2}$/u)).toBeVisible();

  const triggerBox = await trigger.boundingBox();
  expect(triggerBox?.width).toBe(44);
  expect(triggerBox?.height).toBe(44);
  const iconBox = await trigger.locator("svg").boundingBox();
  expect(iconBox?.width).toBe(20);
  expect(iconBox?.height).toBe(20);

  const panelBox = await panel.boundingBox();
  expect(panelBox?.width).toBe(380);
  expect(panelBox?.height ?? 0).toBeLessThanOrEqual(560);
  const headerBox = await page.locator("header").boundingBox();
  expect(panelBox!.y).toBeGreaterThanOrEqual((headerBox?.y ?? 0) + (headerBox?.height ?? 0));
  expect(Math.round(panelBox!.x + panelBox!.width)).toBe(1280 - 24);

  const refresh = panel.getByRole("button", { name: "Muat ulang aktivitas" });
  const refreshBox = await refresh.boundingBox();
  expect(refreshBox?.width).toBe(36);
  expect(refreshBox?.height).toBe(36);
  await expect(refresh).toBeFocused();

  await page.keyboard.press("Tab");
  await expect(page.locator(":focus")).toContainText("Brosur SPMB 2026/2027");
  for (let index = 0; index < 12; index += 1) {
    if ((await panel.count()) === 0) break;
    await page.keyboard.press("Tab");
  }
  await expect(panel).toHaveCount(0);
  await expect(trigger).toBeFocused();

  await page.keyboard.press("Space");
  await expect(panel).toBeVisible();
  await expect(refresh).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(panel).toHaveCount(0);
  await expect(trigger).toBeFocused();

  await trigger.click();
  await expect(panel).toBeVisible();
  await page.getByRole("heading", { name: "Profil", level: 1 }).click();
  await expect(panel).toHaveCount(0);
  await context.close();
});

test("mobile sheet geometry, scrim, focus trap, targets, and close returns focus", async ({
  browser,
}) => {
  const { context, page, trigger } = await openTrigger(
    browser,
    "all",
    richConfig(),
    { width: 390, height: 844 },
  );
  const panel = page.getByRole("dialog", { name: "Pusat Aktivitas" });
  await expect(panel).toHaveAttribute("aria-modal", "true");
  await expect(page.getByTestId("activity-center-scrim")).toBeAttached();
  const panelBox = await panel.boundingBox();
  expect(panelBox?.x).toBe(0);
  expect(panelBox?.width).toBe(390);
  expect(panelBox?.y).toBe(64);
  expect(panelBox?.height).toBe(844 - 64);
  await noHorizontalOverflow(page);

  const triggerBox = await trigger.boundingBox();
  expect(triggerBox?.width).toBe(44);
  expect(triggerBox?.height).toBe(44);
  const refresh = panel.getByRole("button", { name: "Muat ulang aktivitas" });
  const close = panel.getByRole("button", { name: "Tutup Pusat Aktivitas" });
  for (const control of [refresh, close]) {
    const box = await control.boundingBox();
    expect(box?.width).toBe(44);
    expect(box?.height).toBe(44);
  }
  const row = panel.getByRole("link", { name: /Brosur SPMB/u });
  expect((await row.boundingBox())?.height ?? 0).toBeGreaterThanOrEqual(56);
  const footerLink = panel.getByRole("link", { name: "Buka Pemantauan →", exact: true });
  expect((await footerLink.boundingBox())?.height ?? 0).toBeGreaterThanOrEqual(44);

  await expect(refresh).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(panel.getByRole("link", { name: "Antrean Pengetahuan →", exact: true })).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(refresh).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(close).toBeFocused();

  await page.keyboard.press("Escape");
  await expect(panel).toHaveCount(0);
  await expect(trigger).toBeFocused();

  await trigger.click();
  await expect(panel).toBeVisible();
  await close.click();
  await expect(panel).toHaveCount(0);
  await expect(trigger).toBeFocused();
  await context.close();
});

test("390, 768, and 1280 stay inside the viewport without overflow", async ({
  browser,
}) => {
  const { context, page, trigger } = await openTrigger(
    browser,
    "all",
    richConfig(),
    { width: 1280, height: 900 },
  );
  const panel = page.getByRole("dialog", { name: "Pusat Aktivitas" });
  for (const width of [1280, 768, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await expect(panel).toBeVisible();
    await noHorizontalOverflow(page);
    const box = await panel.boundingBox();
    expect(box!.x).toBeGreaterThanOrEqual(0);
    expect(box!.x + box!.width).toBeLessThanOrEqual(width);
    if (width === 390) {
      expect(box!.width).toBe(390);
      expect(await panel.getAttribute("aria-modal")).toBe("true");
    } else {
      expect(box!.width).toBe(380);
      expect(await panel.getAttribute("aria-modal")).toBe("false");
    }
  }
  await shot(page, "activity-center-mobile-390");
  await expect(trigger).toBeVisible();
  await context.close();
});

test("light and dark themes use distinct token colors; screenshots captured", async ({
  browser,
}) => {
  const { context, page } = await openTrigger(browser, "all", richConfig(), {
    width: 1280,
    height: 900,
  });
  const panel = page.getByRole("dialog", { name: "Pusat Aktivitas" });
  await expect(panel.getByRole("link", { name: /Brosur SPMB/u })).toBeVisible();
  const light = await panel.evaluate((element) => {
    const style = getComputedStyle(element);
    return { background: style.backgroundColor, color: style.color };
  });
  await shot(page, "activity-center-light-1280");

  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Tema gelap" }).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await page.getByRole("button", { name: /^Pusat Aktivitas/u }).click();
  await expect(panel.getByRole("link", { name: /Brosur SPMB/u })).toBeVisible();
  const dark = await panel.evaluate((element) => {
    const style = getComputedStyle(element);
    return { background: style.backgroundColor, color: style.color };
  });
  expect(dark.background).not.toBe(light.background);
  expect(dark.color).not.toBe(light.color);
  await shot(page, "activity-center-dark-1280");

  await page.setViewportSize({ width: 390, height: 844 });
  await expect(panel).toBeVisible();
  await shot(page, "activity-center-dark-390");
  await noHorizontalOverflow(page);
  await context.close();
});

test("reduced motion renders static skeletons", async ({ browser }) => {
  const config = richConfig();
  config.knowledge.delayMs = 500;
  const { context, page } = await newPageFor(browser, "knowledge");
  await page.emulateMedia({ reducedMotion: "reduce" });
  await installMock(page, config);
  await gotoProfile(page);
  await page.getByRole("button", { name: /^Pusat Aktivitas/u }).click();
  const panel = page.getByRole("dialog", { name: "Pusat Aktivitas" });
  const skeleton = panel.locator("div.h-14").first();
  await expect(skeleton).toBeVisible();
  const animation = await skeleton.evaluate(
    (element) => getComputedStyle(element).animationName,
  );
  expect(animation).toBe("none");
  await expect(panel.getByRole("link", { name: /Brosur SPMB/u })).toBeVisible();
  await context.close();
});
