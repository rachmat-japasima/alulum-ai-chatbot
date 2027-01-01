import assert from "node:assert/strict";
import { test, expect, type BrowserContext, type Page, type Route } from "@playwright/test";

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
const UNIT_ID = "21000000-0000-4000-8000-000000000001";

// 1x1 PNG (synthetic).
const PNG_1X1 = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAFgwJ/l9kqNwAAAABJRU5ErkJggg==",
  "base64",
);
// 2x2 PNG (synthetic) for dimension-limit rejection.
const PNG_2X2 = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAYAAABytg0kAAAAFElEQVR42mNkYPhfz0AMYBxVSF8AAH8ABf8B6n4AAAAASUVORK5CYII=",
  "base64",
);

function policy(ocrEnabled = true) {
  return {
    supported_formats: ocrEnabled
      ? ["txt", "md", "csv", "docx", "png", "jpg", "jpeg", "webp", "pdf"]
      : ["txt", "md", "csv", "docx"],
    max_file_bytes: 25_000_000,
    max_multipart_request_bytes: 27_000_000,
    max_extraction_bytes: 5_242_880,
    max_extraction_runes: 1_200_000,
    max_extraction_json_bytes: 12_582_912,
    extraction_default_limit: 50_000,
    extraction_max_limit: 1_000_000,
    body_read_timeout_ms: 120_000,
    max_upload_attempts: 3,
    ocr_enabled: ocrEnabled,
    max_image_pixels: 40_000_000,
    max_image_side_px: 8_192,
    max_pdf_pages: 50,
    max_ocr_pages_per_version: 50,
    ocr_page_timeout_ms: 30_000,
    ocr_job_timeout_ms: 600_000,
    max_ocr_response_bytes: 8_388_608,
  };
}

function version(overrides: Record<string, unknown> = {}) {
  return {
    id: VERSION_ID,
    document_id: DOC_ID,
    version_number: 2,
    status: "pending_review",
    original_filename: "scan-dokumen.pdf",
    mime_type: "application/pdf",
    size_bytes: 3_400_000,
    extraction_char_count: 1200,
    extraction_byte_count: 1300,
    language: "id",
    revision: 2,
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
    version_notes: null,
    latest_job: {
      id: JOB_ID,
      kind: "ocr",
      state: "queued",
      attempts: 0,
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

function neuralwattMetadata(overrides: Record<string, unknown> = {}) {
  return {
    extractor: "pdf-v1",
    extractor_version: "1",
    content_sha256: HASH,
    extraction_char_count: 1200,
    extraction_byte_count: 1300,
    warnings: [],
    manual_edited_by: null,
    manual_edited_at: null,
    latest_extraction_transition_reason: null,
    discarded_manual_edit: false,
    media: {
      kind: "pdf",
      format: "pdf",
      page_count: 3,
      width: null,
      height: null,
      embedded_text_pages: 1,
      ocr_pages: 2,
      ocr_empty_pages: 0,
    },
    ocr: {
      provider: "neuralwatt",
      purpose: "text_recognition",
      attempts: 3,
      succeeded_pages: 2,
      input_tokens: 1800,
      output_tokens: 180,
      cached_input_tokens: 200,
      model: "deepseek-v4.1-flash-flex",
      service_tier: "flex-35",
      estimated_cost_usd: 0.000228,
    },
    ...overrides,
  };
}

function mediaMetadata(overrides: Record<string, unknown> = {}) {
  return {
    extractor: "pdf-v1",
    extractor_version: "1",
    content_sha256: HASH,
    extraction_char_count: 1200,
    extraction_byte_count: 1300,
    warnings: [],
    manual_edited_by: null,
    manual_edited_at: null,
    latest_extraction_transition_reason: null,
    discarded_manual_edit: false,
    media: {
      kind: "pdf",
      format: "pdf",
      page_count: 4,
      width: null,
      height: null,
      embedded_text_pages: 3,
      ocr_pages: 1,
      ocr_empty_pages: 0,
    },
    ocr: {
      provider: "deepseek",
      purpose: "text_recognition",
      attempts: 1,
      succeeded_pages: 1,
      input_tokens: 980,
      output_tokens: 210,
    },
    ...overrides,
  };
}

function versionDetail(overrides: Record<string, unknown> = {}) {
  return {
    ...version(),
    extraction_metadata: mediaMetadata(),
    last_review: null,
    reviews: [],
    review_count: 0,
    previous_extraction_sha256: null,
    ...overrides,
  };
}

function document(overrides: Record<string, unknown> = {}) {
  return {
    id: DOC_ID,
    title: "Panduan PPDB 2027/2028",
    category: "PPDB",
    education_unit_id: UNIT_ID,
    status: "pending_review",
    revision: 2,
    created_by: USER_ID,
    created_at: "2026-12-12T03:40:00Z",
    updated_at: "2026-12-12T04:00:00Z",
    archived_at: null,
    latest_version: version(),
    published_version: null,
    latest_version_status: "pending_review",
    has_published_version: false,
    version_count: 2,
    archive_reason: null,
    latest_review_decision: null,
    ...overrides,
  };
}

function resource(data: unknown) {
  return { data, meta: { request_id: "req-e2e", trace_id: "trace-e2e" } };
}

function pageEnvelope(data: unknown[]) {
  return {
    data,
    meta: {
      request_id: "req-e2e",
      trace_id: "trace-e2e",
      pagination: { limit: 50, offset: 0, total: data.length },
    },
  };
}

function errorBody(code: string, status: number, details?: unknown) {
  return { error: { code, message: code, request_id: "req-e2e", details } };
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
  policy?: () => Record<string, unknown>;
  uploadStatus?: number;
  uploadBody?: () => unknown;
  versionStatuses?: string[];
  versionDetail?: () => unknown;
  extractionText?: string;
  preview?: (route: Route) => Promise<void>;
};

async function installMocks(page: Page, options: MockOptions = {}) {
  let versionCalls = 0;
  await page.route("**/api/v1/knowledge/**", async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    const method = request.method();

    if (path.endsWith("/intake-policy")) {
      await json(route, resource(options.policy?.() ?? policy(true)));
      return;
    }
    if (path.match(/\/versions\/[^/]+\/preview$/u)) {
      if (options.preview) {
        await options.preview(route);
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: "image/png",
        body: PNG_1X1,
      });
      return;
    }
    if (path.match(/\/versions\/[^/]+\/extraction$/u) && method === "GET") {
      await json(
        route,
        resource({
          version_id: VERSION_ID,
          revision: 2,
          content_sha256: HASH,
          offset: 0,
          limit: 50_000,
          total_chars: 120,
          text:
            options.extractionText ??
            "[Halaman 1]\nPendaftaran peserta didik baru.\n\n[Halaman 2]\nJadwal pelayanan.",
          has_more: false,
          next_offset: null,
        }),
      );
      return;
    }
    if (path.match(/\/versions\/[^/]+\/reprocess$/u)) {
      await json(
        route,
        resource({
          version: version({ status: "processing", revision: 3 }),
          discarded_manual_edit: true,
          job: version().latest_job,
        }),
        202,
      );
      return;
    }
    if (path.match(/\/versions\/[^/]+\/source$/u)) {
      await route.fulfill({
        status: 200,
        headers: {
          "content-type": "application/pdf",
          "content-disposition": 'attachment; filename="scan-dokumen.pdf"',
        },
        body: "synthetic pdf bytes",
      });
      return;
    }
    if (path.match(/\/versions\/[^/]+$/u) && method === "GET") {
      versionCalls += 1;
      const statuses = options.versionStatuses;
      const base = options.versionDetail?.() ?? versionDetail();
      const body = statuses
        ? {
            ...(base as object),
            status: statuses[Math.min(versionCalls - 1, statuses.length - 1)],
          }
        : base;
      await json(route, resource(body));
      return;
    }
    if (path.endsWith("/knowledge/documents") && method === "GET") {
      await json(route, pageEnvelope([document()]));
      return;
    }
    if (path.endsWith("/knowledge/documents") && method === "POST") {
      await json(
        route,
        options.uploadBody?.() ??
          resource({
            document: document({ status: "processing" }),
            version: version({ status: "processing" }),
          }),
        options.uploadStatus ?? 201,
      );
      return;
    }
    if (path.match(/\/knowledge\/documents\/[^/]+$/u) && method === "GET") {
      await json(
        route,
        resource({
          ...document(),
          latest_review: null,
          latest_extraction_metadata: mediaMetadata(),
          archive: null,
        }),
      );
      return;
    }
    await route.fulfill({
      status: 404,
      contentType: "application/json",
      body: JSON.stringify(errorBody("NOT_FOUND", 404)),
    });
  });
}

async function fillMetadata(page: Page) {
  await page.getByLabel(/Judul dokumen/u).fill("Panduan PPDB 2027/2028");
  await page.getByLabel(/Kategori/u).fill("PPDB");
  await page.getByLabel(/Tahun ajaran/u).fill("2027/2028");
  await page.getByLabel(/Berlaku mulai/u).fill("2027-07-01");
}

test("upload image shows local preview, metadata note, processing state, and success", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page, {
    versionStatuses: ["processing", "pending_review"],
  });
  await page.goto("/knowledge/upload");

  await expect(
    page.getByText("TXT, MD, CSV, DOCX, PNG, JPG, WEBP, PDF · maks 25 MB"),
  ).toBeVisible();
  await expect(
    page.getByText("Format yang tersedia: TXT, MD, CSV, DOCX, PNG, JPG, WEBP, PDF."),
  ).toBeVisible();
  const input = page.getByLabel("Pilih berkas sumber");
  await expect(input).toHaveAttribute(
    "accept",
    ".txt,.md,.csv,.docx,.png,.jpg,.jpeg,.webp,.pdf",
  );

  await input.setInputFiles({
    name: "foto.png",
    mimeType: "image/png",
    buffer: PNG_1X1,
  });
  await expect(page.getByAltText("Pratinjau foto.png")).toBeVisible();
  await expect(page.getByText("Pratinjau lokal — belum diunggah.")).toBeVisible();
  await expect(page.getByText(/1 x 1 px/u)).toBeVisible();
  await expect(
    page.getByText(
      "Konten ini akan diproses terlebih dahulu. Anda meninjau dan menyetujui teks sebelum dipublikasikan.",
    ),
  ).toBeVisible();

  await fillMetadata(page);
  await page.getByRole("button", { name: "Unggah dan proses" }).click();
  await expect(
    page.getByRole("heading", { name: "Memproses berkas" }),
  ).toBeVisible();
  await expect(page.getByText("Mengekstrak teks dengan OCR…")).toBeVisible();
  await expect(
    page.getByRole("status").filter({ hasText: "Unggah selesai" }).first(),
  ).toBeVisible();
  await expect(
    page.getByText(/Berkas diterima\. Versi 2 sedang diproses/u),
  ).toBeVisible();
  await expect(page.getByRole("link", { name: "Tinjau versi" })).toBeVisible();

  await context.close();
});

test("disabled OCR policy rejects media with dynamic copy and format strip", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page, { policy: () => policy(false) });
  await page.goto("/knowledge/upload");

  await expect(page.getByText("TXT, MD, CSV, DOCX · maks 25 MB")).toBeVisible();
  await expect(page.getByLabel("Pilih berkas sumber")).toHaveAttribute(
    "accept",
    ".txt,.md,.csv,.docx",
  );
  await page
    .getByLabel("Pilih berkas sumber")
    .setInputFiles({
      name: "scan.pdf",
      mimeType: "application/pdf",
      buffer: Buffer.from("pdf"),
    });
  await expect(
    page.getByText("Format berkas tidak didukung. Gunakan: TXT, MD, CSV, DOCX."),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Unggah dan proses" }),
  ).toHaveCount(0);

  await context.close();
});

test("image dimension limit rejects before upload with policy copy", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page, {
    policy: () => ({ ...policy(true), max_image_pixels: 1, max_image_side_px: 1 }),
  });
  await page.goto("/knowledge/upload");
  await page
    .getByLabel("Pilih berkas sumber")
    .setInputFiles({
      name: "besar.png",
      mimeType: "image/png",
      buffer: PNG_2X2,
    });
  await expect(
    page.getByText(
      "Dimensi gambar melebihi batas (1 piksel total, sisi maksimal 1 px). Perkecil gambar lalu unggah ulang.",
    ),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Unggah dan proses" }),
  ).toHaveCount(0);
  await context.close();
});

test("PDF review workspace shows provenance, page markers, warnings, and reprocess dialog", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page, {
    versionDetail: () =>
      versionDetail({
        extraction_metadata: mediaMetadata({
          warnings: [
            { code: "OCR_EMPTY_PAGE", message: "halaman 3 kosong" },
          ],
        }),
      }),
  });
  await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);

  await expect(page.getByRole("heading", { name: "Sumber" })).toBeVisible();
  await expect(page.getByText("OCR · DeepSeek Vision").first()).toBeVisible();
  await expect(page.getByText("4 halaman").first()).toBeVisible();
  await expect(
    page.getByText(
      "Teks berasal dari OCR dan mungkin mengandung kesalahan. Periksa sebelum menyetujui.",
    ),
  ).toBeVisible();
  await expect(
    page.getByText("Halaman 3: tidak ada teks terdeteksi. Periksa gambar sumber."),
  ).toBeVisible();
  await expect(
    page.getByText(
      "Penanda [Halaman N] dipertahankan agar kutipan menunjukkan halaman sumber.",
    ),
  ).toBeVisible();
  await expect(page.getByText("[Halaman 1]").first()).toBeVisible();
  await expect(
    page.getByText("4 halaman: 3 teks, 1 OCR").first(),
  ).toBeVisible();
  await expect(
    page.getByText("Pratinjau halaman PDF tidak tersedia di v1."),
  ).toBeVisible();
  await expect(
    page.getByText("Setujui hanya setelah memeriksa teks OCR."),
  ).toBeVisible();

  await page.getByRole("button", { name: "Proses ulang" }).first().click();
  const dialog = page.getByRole("dialog");
  await expect(
    dialog.getByText(
      "Koreksi manual dibuang dan versi kembali Diproses. OCR dijalankan ulang.",
    ),
  ).toBeVisible();
  await dialog.getByRole("button", { name: "Batal" }).click();

  await context.close();
});

test("image preview 415 shows PREVIEW_NOT_SUPPORTED copy", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  let previewRequests = 0;
  page.on("request", (request) => {
    if (new URL(request.url()).pathname.endsWith("/preview")) {
      previewRequests += 1;
    }
  });
  await login(page);
  const imageVersion = version({
    original_filename: "foto.png",
    mime_type: "image/png",
  });
  await installMocks(page, {
    versionDetail: () =>
      versionDetail({
        ...imageVersion,
        extraction_metadata: mediaMetadata({
          extractor: "png-v1",
          media: {
            kind: "image",
            format: "png",
            page_count: 1,
            width: 1200,
            height: 1600,
            embedded_text_pages: 0,
            ocr_pages: 1,
            ocr_empty_pages: 0,
          },
        }),
      }),
    preview: async (route) => {
      await json(route, errorBody("PREVIEW_NOT_SUPPORTED", 415), 415);
    },
  });
  await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);
  await expect(
    page.getByText(
      "Pratinjau gambar tidak tersedia untuk format ini. Unduh berkas sumber untuk membukanya.",
    ),
  ).toBeVisible();
  await page.waitForTimeout(200);
  const beforeTab = previewRequests;
  expect(beforeTab).toBeGreaterThan(0);
  await page.getByRole("tab", { name: "Berkas sumber" }).click();
  await expect(page.getByText("Ukuran & tipe")).toBeVisible();
  expect(
    previewRequests,
    "source tab must not fetch the preview again",
  ).toBe(beforeTab);
  await context.close();
});

test("upload 422 IMAGE_PIXEL_LIMIT maps to failed state with actionable copy", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page, {
    uploadStatus: 422,
    uploadBody: () =>
      errorBody("IMAGE_PIXEL_LIMIT", 422, {
        max_pixels: 40_000_000,
        max_side_px: 8_192,
      }),
  });
  await page.goto("/knowledge/upload");
  await page
    .getByLabel("Pilih berkas sumber")
    .setInputFiles({ name: "foto.png", mimeType: "image/png", buffer: PNG_1X1 });
  await fillMetadata(page);
  await page.getByRole("button", { name: "Unggah dan proses" }).click();
  await expect(
    page.getByRole("heading", { name: "Unggah gagal" }),
  ).toBeVisible();
  await expect(page.getByText("Resolusi gambar terlalu besar")).toBeVisible();
  await expect(
    page.getByText(
      "Dimensi gambar melebihi batas (40000000 piksel total, sisi maksimal 8192 px). Perkecil gambar lalu unggah ulang.",
    ),
  ).toBeVisible();
  await expect(page.getByText("Kode: IMAGE_PIXEL_LIMIT")).toBeVisible();
  await expect(page.getByRole("button", { name: "Ganti berkas" })).toBeVisible();
  await context.close();
});

test("image without local preview shows a static placeholder, not a permanent loader", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page);
  await page.addInitScript(() => {
    Object.defineProperty(URL, "createObjectURL", {
      value: undefined,
      configurable: true,
    });
  });
  await page.goto("/knowledge/upload");
  await page
    .getByLabel("Pilih berkas sumber")
    .setInputFiles({ name: "foto.png", mimeType: "image/png", buffer: PNG_1X1 });
  await expect(page.getByText("foto.png").first()).toBeVisible();
  await expect(
    page.getByText("Pratinjau lokal — belum diunggah."),
  ).toHaveCount(0);
  await expect(page.locator('[aria-label="Memeriksa gambar"]')).toHaveCount(0);
  await expect(page.getByAltText("Pratinjau foto.png")).toHaveCount(0);
  await context.close();
});

test("upload 422 non-failure code uses neutral upload-failure title", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page, {
    uploadStatus: 422,
    uploadBody: () => errorBody("UNSUPPORTED_FILE_TYPE", 422),
  });
  await page.goto("/knowledge/upload");
  await page
    .getByLabel("Pilih berkas sumber")
    .setInputFiles({ name: "foto.png", mimeType: "image/png", buffer: PNG_1X1 });
  await fillMetadata(page);
  await page.getByRole("button", { name: "Unggah dan proses" }).click();
  await expect(
    page.getByText(
      "Format berkas tidak didukung. Gunakan salah satu format yang tertera pada halaman unggah.",
    ),
  ).toBeVisible();
  await expect(page.getByText("Kode: UNSUPPORTED_FILE_TYPE")).toBeVisible();
  await expect(page.getByText("Unggah gagal")).toHaveCount(2);
  await expect(page.getByText("Pemrosesan gagal")).toHaveCount(0);
  await context.close();
});

test("failed OCR version shows failure copy, code, and Proses ulang dialog", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page, {
    versionDetail: () =>
      versionDetail({
        status: "failed",
        failure_code: "OCR_TIMEOUT",
      }),
  });
  await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);
  await expect(page.getByText("Waktu proses OCR habis").first()).toBeVisible();
  await expect(
    page.getByText(
      "Proses ulang. Jika berulang, hubungi administrator sistem.",
    ).first(),
  ).toBeVisible();
  await expect(page.getByText("Kode: OCR_TIMEOUT")).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Proses ulang" }).first(),
  ).toBeVisible();
  await context.close();
});

test("NeuralWatt PDF review shows provider/model/tier/cost estimate and remains readable with OCR disabled", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page, {
    policy: () => ({ ...policy(false), ocr_page_timeout_ms: 360_000 }),
    versionDetail: () =>
      versionDetail({ extraction_metadata: neuralwattMetadata() }),
  });
  await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);

  await expect(page.getByText("OCR · Neuralwatt (DeepSeek V4.1 Flash)").first()).toBeVisible();
  await expect(page.getByText("Neuralwatt").first()).toBeVisible();
  await expect(page.getByText("DeepSeek V4.1 Flash Flex (deepseek-v4.1-flash-flex)").first()).toBeVisible();
  await expect(page.getByText("Flex 35% (flex-35)").first()).toBeVisible();
  await expect(page.getByText("input 1.800 token · output 180 token · cache 200 token").first()).toBeVisible();
  await expect(page.getByText("Energi terukur")).toHaveCount(0);
  await expect(page.getByText("Estimasi biaya (bukan tagihan)").first()).toBeVisible();
  await expect(page.getByText("US$0,0002").first()).toBeVisible();
  await expect(page.getByText("Estimasi dari tarif yang dikonfigurasi.").first()).toBeVisible();
  await context.close();

  const energyContext = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const energyPage = await energyContext.newPage();
  await login(energyPage);
  await installMocks(energyPage, {
    versionDetail: () =>
      versionDetail({
        extraction_metadata: neuralwattMetadata({
          ocr: {
            ...neuralwattMetadata().ocr,
            energy_joules: 120,
            estimated_cost_usd: 0.000068,
          },
        }),
      }),
  });
  await energyPage.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);
  await expect(energyPage.getByText("Energi terukur").first()).toBeVisible();
  await expect(energyPage.getByText("120 J").first()).toBeVisible();
  await expect(energyPage.getByText("Konsumsi energi terukur, bukan tagihan.").first()).toBeVisible();
  await expect(energyPage.getByText("US$0,0001").first()).toBeVisible();
  await energyContext.close();
});

test("tier mismatch and cost limit failures hide Proses ulang while OCR timeout keeps it", async ({
  browser,
}) => {
  for (const [code, title, action] of [
    [
      "OCR_TIER_MISMATCH",
      "Tier layanan OCR tidak sesuai",
      "Permintaan dihentikan untuk mencegah biaya di luar kesepakatan. Hubungi administrator sistem sebelum memproses ulang.",
    ],
    [
      "OCR_COST_LIMIT",
      "Batas biaya OCR tercapai",
      "Batas biaya OCR tercapai atau belum dapat diverifikasi. Hubungi administrator sistem; berkas tidak dikirim ke penyedia.",
    ],
  ] as const) {
    const context = await browser.newContext({
      baseURL: webBaseURL,
      ignoreHTTPSErrors: true,
    });
    const page = await context.newPage();
    await login(page);
    await installMocks(page, {
      versionDetail: () =>
        versionDetail({ status: "failed", failure_code: code }),
    });
    await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);
    await expect(page.getByText(title).first()).toBeVisible();
    await expect(page.getByText(action).first()).toBeVisible();
    await expect(page.getByText(`Kode: ${code}`)).toBeVisible();
    await expect(page.getByRole("button", { name: "Proses ulang" })).toHaveCount(0);
    await expect(page.getByText("Proses ulang", { exact: true })).toHaveCount(0);
    await context.close();
  }
});

test("NeuralWatt and new failure metadata stay within width at 390/768/1280 light and dark", async ({
  browser,
}) => {
  for (const width of [390, 768, 1280]) {
    for (const colorScheme of ["light", "dark"] as const) {
      const context = await browser.newContext({
        baseURL: webBaseURL,
        ignoreHTTPSErrors: true,
        colorScheme,
      });
      const page = await context.newPage();
      await login(page);
      await installMocks(page, {
        versionDetail: () =>
          versionDetail({
            status: "failed",
            failure_code: "OCR_TIER_MISMATCH",
            extraction_metadata: neuralwattMetadata(),
          }),
      });
      await page.setViewportSize({ width, height: width === 390 ? 844 : width === 768 ? 1024 : 800 });
      await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);
      await expect(page.getByText("OCR · Neuralwatt (DeepSeek V4.1 Flash)").first()).toBeVisible();
      await expect(page.getByText("Tier layanan OCR tidak sesuai").first()).toBeVisible();
      const overflow = await page.evaluate(
        () => globalThis.document.documentElement.scrollWidth - window.innerWidth,
      );
      expect(overflow, `${width}px ${colorScheme} must not scroll horizontally`).toBeLessThanOrEqual(1);
      await page.screenshot({
        path: `test-results/knowledge-neuralwatt-${width}-${colorScheme}.png`,
        fullPage: true,
      });
      await context.close();
    }
  }
});

test("upload processing timeout copy follows loaded policy (360s vs 30s)", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page, {
    policy: () => ({ ...policy(true), ocr_page_timeout_ms: 360_000 }),
    versionStatuses: ["processing", "processing"],
  });
  await page.goto("/knowledge/upload");
  await page.getByLabel("Pilih berkas sumber").setInputFiles({
    name: "foto.png",
    mimeType: "image/png",
    buffer: PNG_1X1,
  });
  await fillMetadata(page);
  await page.getByRole("button", { name: "Unggah dan proses" }).click();
  await expect(page.getByRole("heading", { name: "Memproses berkas" })).toBeVisible();
  await expect(page.getByText("Batas OCR 360 detik per halaman")).toBeVisible();
  await expect(page.getByText("Batas OCR 30 detik per halaman")).toHaveCount(0);
  await context.close();
});

test("media screenshots at 390, 768, 1280 light and dark", async ({
  browser,
}) => {
  const context = await browser.newContext({
    baseURL: webBaseURL,
    ignoreHTTPSErrors: true,
    colorScheme: "light",
  });
  const page = await context.newPage();
  await login(page);
  await installMocks(page);
  for (const [width, height] of [
    [390, 844],
    [768, 1024],
    [1280, 800],
  ] as const) {
    await page.setViewportSize({ width, height });
    await page.goto("/knowledge/upload");
    await page.getByLabel("Pilih berkas sumber").setInputFiles({
      name: "foto.png",
      mimeType: "image/png",
      buffer: PNG_1X1,
    });
    await expect(page.getByAltText("Pratinjau foto.png")).toBeVisible();
    let overflow = await page.evaluate(
      () => globalThis.document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(overflow, `${width}px upload must not scroll horizontally`).toBeLessThanOrEqual(1);
    await page.screenshot({
      path: `test-results/knowledge-media-upload-${width}-light.png`,
      fullPage: true,
    });

    await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);
    await expect(page.getByRole("heading", { name: "Sumber" })).toBeVisible();
    overflow = await page.evaluate(
      () => globalThis.document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(overflow, `${width}px review must not scroll horizontally`).toBeLessThanOrEqual(1);
    await page.screenshot({
      path: `test-results/knowledge-media-review-${width}-light.png`,
      fullPage: true,
    });
  }
  await page.emulateMedia({ colorScheme: "dark" });
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto("/knowledge/upload");
  await page.getByLabel("Pilih berkas sumber").setInputFiles({
    name: "foto.png",
    mimeType: "image/png",
    buffer: PNG_1X1,
  });
  await expect(page.getByAltText("Pratinjau foto.png")).toBeVisible();
  await page.screenshot({
    path: "test-results/knowledge-media-upload-1280-dark.png",
    fullPage: true,
  });
  await page.goto(`/knowledge/${DOC_ID}/versions/${VERSION_ID}`);
  await expect(page.getByRole("heading", { name: "Sumber" })).toBeVisible();
  await page.screenshot({
    path: "test-results/knowledge-media-review-1280-dark.png",
    fullPage: true,
  });
  await context.close();
});
