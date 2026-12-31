import assert from "node:assert/strict";
import {
  test,
  expect,
  type BrowserContext,
  type Page,
  type Request,
  type Route,
} from "@playwright/test";

const webBaseURL = process.env.PLAYWRIGHT_BASE_URL;
const staffPassword = process.env.E2E_STAFF_PASSWORD;

assert.ok(webBaseURL, "PLAYWRIGHT_BASE_URL is required");
assert.ok(staffPassword, "E2E_STAFF_PASSWORD is required");
const password: string = staffPassword;

const DOC_ID = "0190f5b0-0000-7000-8000-000000000100";
const VERSION_ID = "0190f5b0-0000-7000-8000-000000000101";
const USER_ID = "20000000-0000-4000-8000-000000000001";
const JOB_ID = "0190f5b0-0000-7000-8000-000000000102";
const HASH = "e4a9c712".padEnd(64, "0");
const VERSION_NOTES = "Catatan versi awal";
const REVIEWER = "Siti Rahmawati";

type VersionOverrides = Partial<Record<string, unknown>>;
type DocumentOverrides = Partial<Record<string, unknown>>;

const REVIEWS = [
  {
    decision: "approved",
    notes: "Sesuai sumber.",
    reviewer_id: USER_ID,
    reviewer_display_name: REVIEWER,
    created_at: "2026-12-12T05:00:00Z",
  },
  {
    decision: "changes_requested",
    notes: "Rentang tanggal tabel belum konsisten.",
    reviewer_id: USER_ID,
    reviewer_display_name: REVIEWER,
    created_at: "2026-12-12T04:00:00Z",
  },
];

function version(overrides: VersionOverrides = {}) {
  return {
    id: VERSION_ID,
    document_id: DOC_ID,
    version_number: 3,
    status: "pending_review",
    original_filename: "kalender-akademik-2027.docx",
    mime_type:
      "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
    size_bytes: 421_888,
    extraction_char_count: 1200,
    extraction_byte_count: 1300,
    language: "id",
    revision: 3,
    created_by: USER_ID,
    created_at: "2026-12-12T03:40:00Z",
    updated_at: "2026-12-12T04:00:00Z",
    created_by_display_name: "Rina Maulani",
    academic_year: "2027/2028",
    valid_from: "2027-07-01T00:00:00Z",
    valid_until: "2028-06-30T23:59:59Z",
    failure_code: null,
    extracted_at: "2026-12-12T04:00:00Z",
    approved_at: null,
    published_at: null,
    superseded_at: null,
    archived_at: null,
    reviewed_by: null,
    reviewed_by_display_name: null,
    published_by: null,
    published_by_display_name: null,
    content_sha256: HASH,
    version_notes: VERSION_NOTES,
    latest_job: {
      id: JOB_ID,
      kind: "extract",
      state: "queued",
      attempts: 1,
      max_attempts: 3,
      available_at: "2026-12-12T04:00:00Z",
      lease_expires_at: null,
      last_error_code: null,
      updated_at: "2026-12-12T04:00:00Z",
      age_seconds: 12,
      attention: false,
    },
    ...overrides,
  };
}

function extractionMetadata(overrides: Record<string, unknown> = {}) {
  return {
    extractor: "docx-v1",
    extractor_version: "1",
    content_sha256: HASH,
    extraction_char_count: 1200,
    extraction_byte_count: 1300,
    warnings: [
      {
        code: "DATE",
        message: "Dua tanggal pada tabel perlu diperiksa.",
      },
    ],
    manual_edited_by: null,
    manual_edited_at: null,
    latest_extraction_transition_reason: null,
    discarded_manual_edit: false,
    ...overrides,
  };
}

function document(overrides: DocumentOverrides = {}) {
  return {
    id: DOC_ID,
    title: "Kalender Akademik 2027/2028",
    category: "Kalender Akademik",
    education_unit_id: "21000000-0000-4000-8000-000000000001",
    status: "pending_review",
    revision: 3,
    created_by: USER_ID,
    created_at: "2026-12-12T03:40:00Z",
    updated_at: "2026-12-12T04:00:00Z",
    archived_at: null,
    latest_version: version(),
    published_version: null,
    latest_version_status: "pending_review",
    has_published_version: false,
    version_count: 3,
    archive_reason: null,
    latest_review_decision: null,
    ...overrides,
  };
}

function detail(overrides: DocumentOverrides = {}) {
  return {
    ...document({ latest_review_decision: "changes_requested", ...overrides }),
    latest_review: {
      decision: "changes_requested",
      notes: "Rentang tanggal tabel belum konsisten.",
      reviewer_id: USER_ID,
      reviewer_display_name: "Siti Rahmawati",
      created_at: "2026-12-12T04:00:00Z",
    },
    latest_extraction_metadata: extractionMetadata(),
    archive: null,
  };
}

function versionDetail(overrides: VersionOverrides = {}) {
  return {
    ...version(),
    extraction_metadata: extractionMetadata(),
    last_review: REVIEWS[0],
    reviews: REVIEWS,
    review_count: REVIEWS.length,
    previous_extraction_sha256: null,
    ...overrides,
  };
}

function pageEnvelope(data: unknown[]) {
  return {
    data,
    meta: {
      request_id: "req-e2e",
      trace_id: "0123456789abcdef0123456789abcdef",
      pagination: { limit: 50, offset: 0, total: data.length },
    },
  };
}

function resource(data: unknown) {
  return { data, meta: { request_id: "req-e2e", trace_id: "trace-e2e" } };
}

function error(code: string, status: number, details?: unknown) {
  return {
    status,
    contentType: "application/json",
    body: JSON.stringify({
      error: {
        code,
        message: code,
        request_id: "req-e2e",
        details,
      },
    }),
  };
}

async function json(route: Route, body: unknown, status = 200) {
  await route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });
}

let cachedCookies:
  | Awaited<ReturnType<BrowserContext["storageState"]>>["cookies"]
  | null = null;

async function login(page: Page, email = "staff-a@alulum.test") {
  if (cachedCookies && email === "staff-a@alulum.test") {
    await page.context().addCookies(cachedCookies);
    return;
  }
  await page.goto("/login");
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Kata sandi").fill(password);
  await page.getByRole("button", { name: "Masuk" }).click();
  await page.waitForURL("**/dashboard");
  if (email === "staff-a@alulum.test") {
    cachedCookies = (await page.context().storageState()).cookies;
  }
}

type MockOptions = {
  uploadResponse?: (
    request: Request,
    attempt: number,
  ) => { status: number; body: unknown };
  lookup?: (request: Request) =>
    | { status?: number; body: unknown }
    | Promise<{ status?: number; body: unknown }>;
  listMode?: "ready" | "error" | "empty" | "forbidden";
  documents?: () => unknown[];
  documentDetail?: () => unknown;
  versionDetail?: () => unknown;
  review?: () => { status: number; body: unknown };
  publish?: () => { status: number; body: unknown };
  archive?: () => { status: number; body: unknown };
  reprocess?: () => { status: number; body: unknown };
};

async function installMocks(page: Page, options: MockOptions = {}) {
  let uploadPosts = 0;
  let lookups = 0;

  await page.route("**/api/v1/knowledge/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const method = request.method();

    if (path.endsWith("/intake-policy")) {
      await json(
        route,
        resource({
          supported_formats: ["txt", "md", "csv", "docx"],
          max_file_bytes: 25_000_000,
          max_multipart_request_bytes: 27_000_000,
          max_extraction_bytes: 5_242_880,
          max_extraction_runes: 1_200_000,
          max_extraction_json_bytes: 12_582_912,
          extraction_default_limit: 50_000,
          extraction_max_limit: 1_000_000,
          body_read_timeout_ms: 120_000,
          max_upload_attempts: 3,
          ocr_enabled: false,
          max_image_pixels: 40_000_000,
          max_image_side_px: 8_192,
          max_pdf_pages: 50,
          max_ocr_pages_per_version: 50,
          ocr_page_timeout_ms: 30_000,
          ocr_job_timeout_ms: 600_000,
          max_ocr_response_bytes: 8_388_608,
        }),
      );
      return;
    }

    if (path.includes("/intake-requests/")) {
      lookups += 1;
      const result = await options.lookup?.(request);
      const body =
        result?.body ??
        (lookups === 1
          ? { found: false, state: null, attempts: 1, result: null }
          : {
              found: true,
              state: "completed",
              attempts: 1,
              result: { document: document(), version: version() },
            });
      try {
        await json(route, resource(body), result?.status ?? 200);
      } catch {
        // The client aborted a superseded lookup; nothing left to deliver.
      }
      return;
    }

    if (path.endsWith("/knowledge/documents") && method === "GET") {
      if (options.listMode === "error") {
        await route.fulfill(error("KNOWLEDGE_UNAVAILABLE", 503));
        return;
      }
      if (options.listMode === "forbidden") {
        await route.fulfill(
          error("FORBIDDEN", 403, { required_permission: "knowledge.read" }),
        );
        return;
      }
      const latest = url.searchParams.get("latest_version_status");
      const decision = url.searchParams.get("latest_review_decision");
      const jobAttention = url.searchParams.get("job_attention") === "true";
      if (jobAttention) {
        await json(
          route,
          pageEnvelope([document({ latest_version_status: "failed" })]),
        );
        return;
      }
      let rows =
        options.documents?.() ??
        [
          document({ latest_review_decision: "changes_requested" }),
          document({
            id: "0190f5b0-0000-7000-8000-000000000200",
            title: "Panduan PPDB 2027/2028",
            status: "processing",
            latest_version_status: "processing",
            has_published_version: false,
          }),
          document({
            id: "0190f5b0-0000-7000-8000-000000000300",
            title: "Kontak & Jam Layanan Sekretariat",
            status: "published",
            latest_version_status: "failed",
            has_published_version: true,
            published_version: version({
              id: "0190f5b0-0000-7000-8000-000000000301",
            }),
          }),
          document({
            id: "0190f5b0-0000-7000-8000-000000000400",
            title: "Panduan Perpustakaan",
            status: "pending_review",
            latest_version_status: "pending_review",
            latest_review_decision: null,
          }),
        ];
      if (latest) {
        rows = rows.filter(
          (row) =>
            (row as { latest_version_status?: string }).latest_version_status ===
            latest,
        );
      }
      if (decision) {
        rows = rows.filter(
          (row) =>
            (row as { latest_review_decision?: string })
              .latest_review_decision === decision,
        );
      }
      if (options.listMode === "empty") rows = [];
      await json(route, pageEnvelope(rows));
      return;
    }

    if (path.endsWith("/knowledge/documents") && method === "POST") {
      uploadPosts += 1;
      const result = options.uploadResponse?.(request, uploadPosts);
      if (result) {
        await json(route, result.body, result.status);
        return;
      }
      if (uploadPosts === 1) {
        await route.fulfill(
          error("REQUEST_TIMEOUT", 408, {
            phase: "body",
            timeout_ms: 120_000,
          }),
        );
        return;
      }
      await json(
        route,
        resource({ document: document(), version: version() }),
        201,
      );
      return;
    }

    if (path.match(/\/knowledge\/documents\/[^/]+\/archive$/u)) {
      const result = options.archive?.();
      await json(
        route,
        result?.body ??
          resource({
            document: document({ status: "archived" }),
            archived_version_ids: [VERSION_ID],
            cancelled_job_ids: [],
            archive_reason: "Digantikan kebijakan baru.",
          }),
        result?.status ?? 200,
      );
      return;
    }

    if (path.endsWith("/versions") && method === "GET") {
      await json(
        route,
        pageEnvelope([version(), version({ id: "v2", version_number: 2 })]),
      );
      return;
    }

    if (path.match(/\/versions\/[^/]+\/extraction$/u) && method === "GET") {
      await json(
        route,
        resource({
          version_id: VERSION_ID,
          revision: 3,
          content_sha256: HASH,
          offset: 0,
          limit: 50_000,
          total_chars: 34,
          text: "Tahun ajaran dimulai 13 Juli 2027.",
          has_more: false,
          next_offset: null,
        }),
      );
      return;
    }

    if (path.match(/\/versions\/[^/]+\/extraction$/u) && method === "PUT") {
      await json(
        route,
        resource({
          version: version({ revision: 4, status: "pending_review" }),
          previous_sha256: HASH,
          content_sha256: "1".repeat(64),
          reason: "Tanggal dikoreksi.",
        }),
      );
      return;
    }

    if (path.match(/\/versions\/[^/]+\/review$/u)) {
      const result = options.review?.();
      await json(
        route,
        result?.body ??
          resource({
            version: version({ status: "approved", revision: 4 }),
            review: {
              decision: "approved",
              notes: "Sesuai sumber.",
              reviewer_id: USER_ID,
              reviewer_display_name: "Rina Maulani",
              created_at: "2026-12-12T05:00:00Z",
            },
          }),
        result?.status ?? 200,
      );
      return;
    }

    if (path.match(/\/versions\/[^/]+\/publish$/u)) {
      const result = options.publish?.();
      await json(
        route,
        result?.body ??
          resource({
            version: version({ status: "published", revision: 5 }),
            published_version: null,
          }),
        result?.status ?? 200,
      );
      return;
    }

    if (path.match(/\/versions\/[^/]+\/reprocess$/u)) {
      const result = options.reprocess?.();
      await json(
        route,
        result?.body ??
          resource({
            version: version({ status: "processing", revision: 4 }),
            discarded_manual_edit: false,
            job: version().latest_job,
          }),
        result?.status ?? 202,
      );
      return;
    }

    if (path.match(/\/versions\/[^/]+\/source$/u)) {
      await route.fulfill({
        status: 200,
        headers: {
          "content-type":
            "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
          "content-disposition":
            'attachment; filename="kalender-akademik-2027.docx"',
        },
        body: "synthetic source bytes",
      });
      return;
    }

    if (path.match(/\/versions\/[^/]+$/u) && method === "GET") {
      await json(route, resource(options.versionDetail?.() ?? versionDetail()));
      return;
    }

    if (path.match(/\/knowledge\/documents\/[^/]+$/u) && method === "GET") {
      await json(route, resource(options.documentDetail?.() ?? detail()));
      return;
    }

    await route.fulfill(error("NOT_FOUND", 404));
  });
}

async function uploadFile(
  page: Page,
  name = "kalender-akademik-2027.docx",
  buffer = "synthetic source bytes",
) {
  await page.getByLabel("Pilih berkas sumber").setInputFiles({
    name,
    mimeType:
      "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
    buffer: Buffer.from(buffer),
  });
}

test("knowledge list, attention link, and six approved viewports", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  const listRequests: string[] = [];
  page.on("request", (request) => {
    if (
      request.method() === "GET" &&
      new URL(request.url()).pathname.endsWith("/knowledge/documents")
    ) {
      listRequests.push(request.url());
    }
  });
  await login(page);
  await installMocks(page);
  await page.goto("/knowledge");

  await expect(
    page.getByRole("heading", { name: "Basis Pengetahuan", level: 1 }),
  ).toBeVisible();
  await expect(
    page.getByPlaceholder("Cari judul dokumen"),
  ).toBeVisible();
  await expect(
    page.getByPlaceholder("Cari judul atau isi dokumen"),
  ).toHaveCount(0);
  await expect(page.getByText("Perlu tindakan").first()).toBeVisible();
  await expect(
    page.getByText("Kalender Akademik 2027/2028").first(),
  ).toBeVisible();
  await expect(
    page.locator("table").getByText("Dipublikasikan").first(),
  ).toBeVisible();
  await expect(page.locator("table").getByText("Gagal").first()).toBeVisible();
  await expect(page.getByRole("link", { name: "Buka antrean" })).toBeVisible();

  for (const [width, height] of [
    [360, 800],
    [390, 844],
    [768, 1024],
    [1024, 768],
    [1280, 800],
    [1920, 1080],
  ] as const) {
    await page.setViewportSize({ width, height });
    await page.waitForTimeout(150);
    const overflow = await page.evaluate(
      () => globalThis.document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(
      overflow,
      `${width}x${height} must not scroll horizontally`,
    ).toBeLessThanOrEqual(1);
    await page.screenshot({
      path: `test-results/knowledge-list-${width}x${height}.png`,
      fullPage: true,
    });
  }

  await expect(
    page.locator("table").getByText("Perlu koreksi").first(),
  ).toBeVisible();
  await expect(
    page.locator("table").getByText("Menunggu tinjauan").first(),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "Perlu koreksi", exact: true })
    .click();
  await expect(page).toHaveURL(/status=changes_requested/u);
  await expect
    .poll(() =>
      listRequests.some((href) => {
        const params = new URL(href).searchParams;
        return (
          params.get("latest_version_status") === "pending_review" &&
          params.get("latest_review_decision") === "changes_requested"
        );
      }),
    )
    .toBe(true);

  await context.close();
});

test("upload timeout enters checking, performs lookup before retry, then succeeds", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  const uploadBodies: string[] = [];
  const uploadKeys: string[] = [];
  page.on("request", (request) => {
    if (
      request.method() === "POST" &&
      new URL(request.url()).pathname.endsWith("/knowledge/documents")
    ) {
      uploadBodies.push(request.postData() ?? "");
      uploadKeys.push(request.headers()["idempotency-key"] ?? "");
    }
  });
  await login(page);
  const calls = { lookups: 0 };
  await installMocks(page, {
    lookup: async () => {
      calls.lookups += 1;
      await new Promise((resolve) => setTimeout(resolve, 1_000));
      return {
        body: {
          found: false,
          state: null,
          attempts: 1,
          result: null,
        },
      };
    },
  });
  await page.goto("/knowledge/upload");
  await uploadFile(page);

  await page
    .getByLabel(/Judul dokumen/u)
    .fill("Kalender Akademik 2027/2028");
  await page.getByLabel(/Kategori/u).fill("Kalender Akademik");
  await page.getByLabel(/Tahun ajaran/u).fill("2027/2028");
  await page.getByLabel(/Berlaku mulai/u).fill("2027-07-01");
  await page.getByLabel(/Catatan versi/u).fill("  Catatan uji versi  ");
  await page.getByRole("button", { name: "Unggah dan proses" }).click();

  await expect(
    page.getByRole("heading", { name: "Unggahan tidak selesai" }),
  ).toBeVisible();
  await expect(page.getByText(/120 detik/u).first()).toBeVisible();
  await expect(page.getByText("60 detik")).toHaveCount(0);
  const retry = page.getByRole("button", { name: "Coba lagi" });
  await expect(retry).toBeDisabled();
  await expect(page.getByText("Belum ada")).toBeVisible();
  expect(calls.lookups).toBeGreaterThan(0);
  await expect(retry).toBeEnabled();

  await retry.click();
  await expect(
    page.getByRole("status").filter({ hasText: "Unggah selesai" }).first(),
  ).toBeVisible();
  await expect(page.getByText("Diproses").first()).toBeVisible();
  expect(uploadKeys.length).toBeGreaterThanOrEqual(2);
  assert.equal(
    uploadKeys[1],
    uploadKeys[0],
    "an unchanged retry reuses the same idempotency key",
  );
  assert.ok(
    uploadBodies.some(
      (body) =>
        body.includes('name="version_notes"') &&
        body.includes("Catatan uji versi"),
    ),
    "the multipart body carries the trimmed version_notes field",
  );

  await context.close();
});

test("processing, pending review, failed queues and safe error copy", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page);
  await page.goto("/knowledge/queue");

  await expect(
    page.getByRole("heading", { name: "Antrean pemrosesan", level: 1 }),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "Diproses" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await page.getByRole("button", { name: "Gagal" }).click();
  await expect(
    page.getByText("Kontak & Jam Layanan Sekretariat").first(),
  ).toBeVisible();
  await page.getByRole("button", { name: "Menunggu tinjauan" }).click();
  await expect(
    page.getByText("Kalender Akademik 2027/2028").first(),
  ).toBeVisible();

  await page.goto("/knowledge/review");
  await expect(
    page.getByRole("heading", { name: "Tinjauan Pengetahuan", level: 1 }),
  ).toBeVisible();

  await context.close();

  const errorContext = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const errorPage = await errorContext.newPage();
  await login(errorPage);
  await installMocks(errorPage, { listMode: "error" });
  await errorPage.goto("/knowledge");
  await expect(
    errorPage.getByRole("heading", {
      name: "Daftar dokumen tidak dapat dimuat",
    }),
  ).toBeVisible();
  await expect(
    errorPage.getByText(/Layanan pengetahuan sementara tidak tersedia/u),
  ).toBeVisible();
  await errorContext.close();

  const emptyContext = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const emptyPage = await emptyContext.newPage();
  await login(emptyPage);
  await installMocks(emptyPage, { listMode: "empty" });
  await emptyPage.goto("/knowledge");
  await expect(emptyPage.getByText("Belum ada dokumen")).toBeVisible();
  await emptyContext.close();

  const forbiddenContext = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const forbiddenPage = await forbiddenContext.newPage();
  await login(forbiddenPage);
  await installMocks(forbiddenPage, { listMode: "forbidden" });
  await forbiddenPage.goto("/knowledge");
  await expect(
    forbiddenPage.getByText(/Anda tidak memiliki izin untuk tindakan ini/u),
  ).toBeVisible();
  await expect(
    forbiddenPage.getByText(/required_permission|knowledge\.read/u),
  ).toHaveCount(0);
  await forbiddenContext.close();
});

test("version history hash, version notes, and bounded review history", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page, {
    versionDetail: () => versionDetail({ review_count: 5 }),
  });

  await page.goto(`/knowledge/${DOC_ID}/versions`);
  await expect(
    page.getByRole("columnheader", { name: "Hash" }),
  ).toBeVisible();
  await expect(page.getByText("e4a9c712…").first()).toBeVisible();
  await expect(page.getByText(HASH, { exact: true }).first()).toBeAttached();

  await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);
  await expect(page.getByText("Catatan versi", { exact: true })).toBeVisible();
  await expect(page.getByText(VERSION_NOTES)).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Riwayat tinjauan" }),
  ).toBeVisible();
  await expect(page.getByText(/5 tinjauan tercatat/u)).toBeVisible();
  await expect(page.getByText(REVIEWER).first()).toBeVisible();
  await expect(page.getByText(/Sesuai sumber/u).first()).toBeVisible();
  await expect(
    page.getByText(/Rentang tanggal tabel belum konsisten/u).first(),
  ).toBeVisible();
  await expect(
    page.getByText(/Menampilkan 2 tinjauan terbaru dari 5 tinjauan/u),
  ).toBeVisible();

  await context.close();
});

test("extraction edit, self-review approval, and atomic publish", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);

  let approved = false;
  let published = false;
  await installMocks(page, {
    versionDetail: () =>
      versionDetail(
        approved
          ? {
              status: published ? "published" : "approved",
              revision: published ? 5 : 4,
            }
          : {},
      ),
    review: () => {
      approved = true;
      return {
        status: 200,
        body: resource({
          version: version({ status: "approved", revision: 4 }),
          review: {
            decision: "approved",
            notes: "Sesuai sumber.",
            reviewer_id: USER_ID,
            reviewer_display_name: "Rina Maulani",
            created_at: "2026-12-12T05:00:00Z",
          },
        }),
      };
    },
    publish: () => {
      published = true;
      return {
        status: 200,
        body: resource({
          version: version({ status: "published", revision: 5 }),
          published_version: null,
        }),
      };
    },
  });

  await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);

  await expect(
    page.getByRole("heading", {
      name: "Kalender Akademik 2027/2028",
      level: 1,
    }),
  ).toBeVisible();
  await expect(page.getByText(/Pengunggah = reviewer/u).first()).toBeVisible();

  await page.getByRole("button", { name: "Edit koreksi" }).click();
  const editor = page.getByLabel(/Teks ekstraksi/u);
  await editor.fill(
    "Tahun ajaran dimulai 13 Juli 2027. Tanggal telah dikoreksi.",
  );
  await page
    .getByLabel(/Alasan koreksi/u)
    .fill("Tanggal dikoreksi sesuai sumber.");
  await page.getByRole("button", { name: "Simpan koreksi" }).click();
  await expect(page.getByText(/Koreksi tersimpan/u).first()).toBeVisible();

  await page.getByRole("button", { name: "Setujui", exact: true }).click();
  const approveDialog = page.getByRole("dialog");
  await approveDialog
    .getByLabel(/Saya memeriksa ekstraksi dan berkas sumber/u)
    .check();
  await approveDialog
    .getByLabel(/Metadata dan masa berlaku sesuai tujuan dokumen/u)
    .check();
  await approveDialog.getByRole("button", { name: "Setujui v3" }).click();
  await expect(page.getByText(/Persetujuan tercatat/u).first()).toBeVisible();

  await page.getByRole("button", { name: "Publikasikan" }).click();
  const publishDialog = page.getByRole("dialog");
  await publishDialog
    .getByLabel(/Saya memahami bahwa/u)
    .check();
  await publishDialog
    .getByRole("button", { name: "Publikasikan", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "Publikasi berhasil" }),
  ).toBeVisible();
  await expect(
    page.getByText(/Versi 3 telah dipublikasikan/u).first(),
  ).toBeVisible();

  await context.close();
});

test("failed version reprocess, archive dialog, and source download", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page, {
    documentDetail: () =>
      detail({
        status: "published",
        has_published_version: true,
        latest_version_status: "failed",
        published_version: version({
          id: "v2",
          version_number: 2,
          status: "published",
        }),
        latest_version: version({
          status: "failed",
          failure_code: "EXTRACT_CORRUPT",
          revision: 4,
        }),
      }),
    archive: () => ({
      status: 200,
      body: resource({
        document: document({ status: "archived" }),
        archived_version_ids: [VERSION_ID],
        cancelled_job_ids: [],
        archive_reason: "Digantikan kebijakan baru.",
      }),
    }),
  });
  await page.goto(`/knowledge/${DOC_ID}`);

  await expect(
    page.getByText(/Konten aktif tetap aman/u).first(),
  ).toBeVisible();
  await expect(
    page.getByText(/Berkas tidak dapat dibaca/u).first(),
  ).toBeVisible();

  await page.getByRole("button", { name: "Proses ulang" }).first().click();
  await expect(page.getByText(/Proses ulang diterima/u).first()).toBeVisible();

  await page.getByRole("button", { name: "Arsipkan dokumen" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel(/Alasan arsip/u).fill("Digantikan kebijakan baru.");
  await dialog
    .getByRole("button", { name: "Arsipkan", exact: true })
    .click();
  await expect(page.getByText(/Dokumen diarsipkan/u).first()).toBeVisible();

  const download = page.waitForEvent("download");
  await page.getByRole("button", { name: "Unduh sumber" }).first().click();
  const file = await download;
  expect(file.suggestedFilename()).toBe("kalender-akademik-2027.docx");

  await context.close();
});

test("review conflict refetches and presents the current revision", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page, {
    review: () => ({
      status: 409,
      body: {
        error: {
          code: "REVISION_CONFLICT",
          message: "This item changed after it was loaded.",
          request_id: "req-409",
          details: {
            resource_type: "version",
            current_revision: 4,
            expected_revision: 3,
            current_status: "pending_review",
            latest_version_status: "pending_review",
          },
        },
      },
    }),
  });
  await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);

  await page.getByRole("button", { name: "Setujui", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog
    .getByLabel(/Saya memeriksa ekstraksi dan berkas sumber/u)
    .check();
  await dialog
    .getByLabel(/Metadata dan masa berlaku sesuai tujuan dokumen/u)
    .check();
  await dialog.getByRole("button", { name: "Setujui v3" }).click();

  await expect(page.getByText("Data telah berubah").first()).toBeVisible();
  await expect(page.getByText(/Revisi saat ini 4/u).first()).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Muat ulang versi terbaru" }),
  ).toBeVisible();

  await context.close();
});

test("upload recovery mints a new key when notes or source changes", async ({
  browser,
}) => {
  const notesContext = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const notesPage = await notesContext.newPage();
  const notesKeys: string[] = [];
  notesPage.on("request", (request) => {
    if (
      request.method() === "POST" &&
      new URL(request.url()).pathname.endsWith("/knowledge/documents")
    ) {
      notesKeys.push(request.headers()["idempotency-key"] ?? "");
    }
  });
  await login(notesPage);
  await installMocks(notesPage, {
    lookup: async () => {
      await new Promise((resolve) => setTimeout(resolve, 200));
      return {
        body: { found: false, state: null, attempts: 1, result: null },
      };
    },
  });
  await notesPage.goto("/knowledge/upload");
  await uploadFile(notesPage);
  await notesPage.getByLabel(/Judul dokumen/u).fill("Kalender Akademik 2027/2028");
  await notesPage.getByLabel(/Kategori/u).fill("Kalender Akademik");
  await notesPage.getByLabel(/Tahun ajaran/u).fill("2027/2028");
  await notesPage.getByLabel(/Berlaku mulai/u).fill("2027-07-01");
  await notesPage.getByLabel(/Catatan versi/u).fill("Catatan awal");
  await notesPage.getByRole("button", { name: "Unggah dan proses" }).click();
  await expect(
    notesPage.getByRole("heading", { name: "Unggahan tidak selesai" }),
  ).toBeVisible();
  await expect(
    notesPage.getByRole("button", { name: "Coba lagi" }),
  ).toBeEnabled();
  await notesPage.getByRole("button", { name: "Ganti berkas" }).click();
  await notesPage.getByLabel(/Catatan versi/u).fill("Catatan berubah");
  await notesPage.getByRole("button", { name: "Unggah dan proses" }).click();
  await expect(
    notesPage.getByRole("status").filter({ hasText: "Unggah selesai" }).first(),
  ).toBeVisible();
  expect(notesKeys.length).toBeGreaterThanOrEqual(2);
  assert.notEqual(
    notesKeys[1],
    notesKeys[0],
    "changing version notes mints a new idempotency key",
  );
  await notesContext.close();

  const sourceContext = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const sourcePage = await sourceContext.newPage();
  const sourceKeys: string[] = [];
  sourcePage.on("request", (request) => {
    if (
      request.method() === "POST" &&
      new URL(request.url()).pathname.endsWith("/knowledge/documents")
    ) {
      sourceKeys.push(request.headers()["idempotency-key"] ?? "");
    }
  });
  await login(sourcePage);
  await installMocks(sourcePage, {
    lookup: async () => {
      await new Promise((resolve) => setTimeout(resolve, 200));
      return {
        body: { found: false, state: null, attempts: 1, result: null },
      };
    },
  });
  await sourcePage.goto("/knowledge/upload");
  await uploadFile(sourcePage);
  await sourcePage
    .getByLabel(/Judul dokumen/u)
    .fill("Kalender Akademik 2027/2028");
  await sourcePage.getByLabel(/Kategori/u).fill("Kalender Akademik");
  await sourcePage.getByLabel(/Tahun ajaran/u).fill("2027/2028");
  await sourcePage.getByLabel(/Berlaku mulai/u).fill("2027-07-01");
  await sourcePage.getByRole("button", { name: "Unggah dan proses" }).click();
  await expect(
    sourcePage.getByRole("heading", { name: "Unggahan tidak selesai" }),
  ).toBeVisible();
  await expect(
    sourcePage.getByRole("button", { name: "Coba lagi" }),
  ).toBeEnabled();
  await sourcePage.getByRole("button", { name: "Ganti berkas" }).click();
  await sourcePage
    .getByRole("button", { name: "Ganti", exact: true })
    .click();
  await uploadFile(
    sourcePage,
    "kalender-revisi-2027.docx",
    "revised synthetic source bytes",
  );
  await sourcePage.getByRole("button", { name: "Unggah dan proses" }).click();
  await expect(
    sourcePage
      .getByRole("status")
      .filter({ hasText: "Unggah selesai" })
      .first(),
  ).toBeVisible();
  expect(sourceKeys.length).toBeGreaterThanOrEqual(2);
  assert.notEqual(
    sourceKeys[1],
    sourceKeys[0],
    "replacing the source file mints a new idempotency key",
  );
  await sourceContext.close();
});

test("stale queue lookup cannot leak into a replacement upload", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  const uploadKeys: string[] = [];
  page.on("request", (request) => {
    if (
      request.method() === "POST" &&
      new URL(request.url()).pathname.endsWith("/knowledge/documents")
    ) {
      uploadKeys.push(request.headers()["idempotency-key"] ?? "");
    }
  });
  await login(page);
  const timeoutBody = JSON.parse(
    error("REQUEST_TIMEOUT", 408, { phase: "body", timeout_ms: 120_000 })
      .body as string,
  );
  const unavailableBody = JSON.parse(
    error("KNOWLEDGE_UNAVAILABLE", 503).body as string,
  );
  const pending: Array<{
    key: string;
    resolve: (result: { status?: number; body: unknown }) => void;
  }> = [];
  await installMocks(page, {
    uploadResponse: () => ({ status: 408, body: timeoutBody }),
    lookup: (request) =>
      new Promise((resolve) => {
        pending.push({
          key: new URL(request.url()).pathname.split("/").pop() ?? "",
          resolve,
        });
      }),
  });
  await page.goto("/knowledge/upload");
  await uploadFile(page);
  await page.getByLabel(/Judul dokumen/u).fill("Kalender Akademik 2027/2028");
  await page.getByLabel(/Kategori/u).fill("Kalender Akademik");
  await page.getByLabel(/Tahun ajaran/u).fill("2027/2028");
  await page.getByLabel(/Berlaku mulai/u).fill("2027-07-01");

  async function replaceSource(name: string, notes: string) {
    await page.getByRole("button", { name: "Ganti", exact: true }).click();
    await uploadFile(page, name, `${name} synthetic bytes`);
    await page.getByLabel(/Catatan versi/u).fill(notes);
    await page.getByRole("button", { name: "Unggah dan proses" }).click();
    await expect(
      page.getByRole("heading", { name: "Unggahan tidak selesai" }),
    ).toBeVisible();
  }

  await page.getByRole("button", { name: "Unggah dan proses" }).click();
  await expect(
    page.getByRole("heading", { name: "Unggahan tidak selesai" }),
  ).toBeVisible();
  await expect.poll(() => pending.length).toBe(1);
  const firstKey = pending[0].key;

  await page.getByRole("button", { name: "Ganti berkas" }).click();
  await replaceSource("kalender-revisi-2027.docx", "Catatan kedua");
  await expect.poll(() => pending.length).toBe(2);
  const secondKey = pending[1].key;
  assert.notEqual(secondKey, firstKey, "replacement mints a new key");
  await expect(page.getByText(secondKey, { exact: true })).toBeVisible();

  // Stale failure from the replaced upload must not set lookup error or allow
  // retry for the new upload.
  pending[0].resolve({ status: 503, body: unavailableBody });
  await page.waitForTimeout(500);
  await expect(
    page.getByRole("heading", { name: "Unggahan tidak selesai" }),
  ).toBeVisible();
  await expect(page.locator("main").getByRole("alert")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Coba lagi" })).toBeDisabled();
  await expect(page.getByText(firstKey, { exact: true })).toHaveCount(0);

  // Only the replacement upload's lookup may drive recovery state.
  pending[1].resolve({
    body: { found: false, state: null, attempts: 1, result: null },
  });
  await expect(page.getByRole("button", { name: "Coba lagi" })).toBeEnabled();

  await page.getByRole("button", { name: "Coba lagi" }).click();
  await expect(
    page.getByRole("heading", { name: "Unggahan tidak selesai" }),
  ).toBeVisible();
  await expect.poll(() => pending.length).toBe(3);
  assert.equal(
    pending[2].key,
    secondKey,
    "an unchanged retry keeps the current key",
  );

  await page.getByRole("button", { name: "Ganti berkas" }).click();
  await replaceSource("kalender-final-2027.docx", "Catatan ketiga");
  await expect.poll(() => pending.length).toBe(4);
  const thirdKey = pending[3].key;
  assert.notEqual(thirdKey, secondKey, "replacement mints a new key");

  // Stale completed result from the previous key must not show success.
  pending[2].resolve({
    body: {
      found: true,
      state: "completed",
      attempts: 1,
      result: { document: document(), version: version() },
    },
  });
  await page.waitForTimeout(500);
  await expect(
    page.getByRole("heading", { name: "Unggahan tidak selesai" }),
  ).toBeVisible();
  await expect(page.getByRole("status").filter({ hasText: "Unggah selesai" })).toHaveCount(0);
  await expect(page.locator("main").getByRole("alert")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Coba lagi" })).toBeDisabled();
  await expect(page.getByText(secondKey, { exact: true })).toHaveCount(0);

  pending[3].resolve({
    body: { found: false, state: null, attempts: 2, result: null },
  });
  await expect(page.getByRole("button", { name: "Coba lagi" })).toBeEnabled();
  expect(uploadKeys).toHaveLength(4);

  await context.close();
});

test("unit-scoped roles hide actions for out-of-scope documents", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page, "staff-b@alulum.test");
  const approved = version({
    status: "approved",
    revision: 4,
    approved_at: "2026-12-12T05:00:00Z",
    reviewed_by: USER_ID,
    reviewed_by_display_name: "Rina Maulani",
  });
  await installMocks(page, {
    documentDetail: () =>
      detail({
        status: "approved",
        latest_version_status: "approved",
        latest_version: approved,
      }),
    versionDetail: () => versionDetail({ status: "approved" }),
  });

  await page.goto(`/knowledge/${DOC_ID}`);
  await expect(
    page.getByRole("heading", {
      name: "Kalender Akademik 2027/2028",
      level: 1,
    }),
  ).toBeVisible();
  await expect(page.getByRole("link", { name: "Unggah versi baru" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Tinjau ekstraksi" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Arsipkan dokumen" })).toHaveCount(0);

  await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);
  await expect(
    page.getByRole("heading", {
      name: "Kalender Akademik 2027/2028",
      level: 1,
    }),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "Edit koreksi" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Publikasikan" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Proses ulang" })).toHaveCount(0);

  await page.goto("/knowledge/review");
  await expect(
    page.getByRole("heading", { name: "Tinjauan Pengetahuan", level: 1 }),
  ).toBeVisible();
  await expect(page.getByRole("link", { name: "Tinjau", exact: true })).toHaveCount(0);

  await page.goto("/knowledge/queue?status=failed");
  await expect(
    page.getByText("Kontak & Jam Layanan Sekretariat").first(),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "Proses ulang" })).toHaveCount(0);

  await context.close();
});

test("edit-correction action appears only for editable lifecycle states", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  let status = "pending_review";
  await login(page);
  await installMocks(page, {
    versionDetail: () => versionDetail({ status }),
  });

  for (const next of [
    "pending_review",
    "approved",
    "published",
    "rejected",
    "superseded",
    "archived",
    "failed",
    "processing",
  ]) {
    status = next;
    await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);
    const edit = page.getByRole("button", { name: "Edit koreksi" });
    if (next === "pending_review" || next === "approved") {
      await expect(edit, `${next} should allow edit-correction`).toBeVisible();
    } else {
      await expect(edit, `${next} must hide edit-correction`).toHaveCount(0);
    }
  }

  await context.close();
});

test("dialogs keep focus while typing on parent re-renders", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  let status = "pending_review";
  await login(page);
  await installMocks(page, {
    versionDetail: () => versionDetail({ status }),
  });

  await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);
  await page.getByRole("button", { name: "Setujui", exact: true }).click();
  let dialog = page.getByRole("dialog");
  const firstCheckbox = dialog.getByLabel(
    /Saya memeriksa ekstraksi dan berkas sumber/u,
  );
  await expect(firstCheckbox).toBeFocused();
  const approveNotes = dialog.getByLabel(/Catatan keputusan \(opsional\)/u);
  await approveNotes.focus();
  await page.keyboard.type("Catatan persetujuan");
  await page.waitForTimeout(50);
  await expect(approveNotes).toBeFocused();
  await expect(approveNotes).toHaveValue("Catatan persetujuan");
  await dialog.getByRole("button", { name: "Batal" }).click();

  await page.getByRole("button", { name: "Minta koreksi" }).click();
  dialog = page.getByRole("dialog");
  const changesReason = dialog.getByLabel(/Alasan koreksi/u);
  await expect(changesReason).toBeFocused();
  await changesReason.fill("");
  await changesReason.focus();
  await page.keyboard.type("Perbaiki tanggal");
  await page.waitForTimeout(50);
  await expect(changesReason).toBeFocused();
  await expect(changesReason).toHaveValue("Perbaiki tanggal");
  await dialog.getByRole("button", { name: "Batal" }).click();

  status = "approved";
  await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);
  await page.getByRole("button", { name: "Publikasikan" }).click();
  dialog = page.getByRole("dialog");
  const publishCheckbox = dialog.getByLabel(/Saya memahami bahwa/u);
  await expect(publishCheckbox).toBeFocused();
  await page.keyboard.press("Space");
  await page.waitForTimeout(50);
  await expect(publishCheckbox).toBeFocused();
  await expect(publishCheckbox).toBeChecked();
  await dialog.getByRole("button", { name: "Batal" }).click();

  await page.goto(`/knowledge/${DOC_ID}`);
  await page.getByRole("button", { name: "Arsipkan dokumen" }).click();
  dialog = page.getByRole("dialog");
  const archiveReason = dialog.getByLabel(/Alasan arsip/u);
  await expect(archiveReason).toBeFocused();
  await page.keyboard.type("Digantikan kebijakan baru.");
  await page.waitForTimeout(50);
  await expect(archiveReason).toBeFocused();
  await expect(archiveReason).toHaveValue("Digantikan kebijakan baru.");

  await context.close();
});
