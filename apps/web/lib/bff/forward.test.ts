import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import {
  forwardWithDependencies,
  type BFFDependencies,
} from "./forward.ts";

const ORIGIN = "https://app.example.test";
const UPSTREAM = "http://go.internal";
const document = "22222222-2222-4222-8222-222222222222";
const version = "33333333-3333-4333-8333-333333333333";
const TRACE = "0123456789abcdef0123456789abcdef";

process.env.GO_API_INTERNAL_URL = UPSTREAM;

type FetchCall = { url: string; init: RequestInit };

function dependencies(
  fetchImpl: typeof fetch,
  overrides: Partial<BFFDependencies> = {},
): BFFDependencies {
  return {
    expectedOrigin: ORIGIN,
    getSession: async () => ({ user: { id: "user-1" } }),
    getToken: async () => ({ token: "token-1" }),
    fetchImpl,
    log: () => {},
    ...overrides,
  };
}

function capture(response: Response): { calls: FetchCall[]; fetchImpl: typeof fetch } {
  const calls: FetchCall[] = [];
  const fetchImpl: typeof fetch = async (input, init = {}) => {
    calls.push({ url: String(input), init });
    return response;
  };
  return { calls, fetchImpl };
}

function request(
  method: string,
  path: string,
  init: { body?: string; headers?: Record<string, string> } = {},
): Request {
  const headers = new Headers({
    origin: ORIGIN,
    "sec-fetch-site": "same-origin",
    "x-request-id": "req-1",
    "x-trace-id": TRACE,
    ...(init.headers ?? {}),
  });
  return new Request(`${ORIGIN}${path}`, {
    method,
    headers,
    body: init.body,
  });
}

function uploadRequest(path: string, body = "synthetic upload body", attempt = "1"): Request {
  return request("POST", path, {
    body,
    headers: {
      "content-type": "multipart/form-data; boundary=custom-boundary-123",
      "idempotency-key": "upload-key-1",
      "knowledge-upload-attempt": attempt,
    },
  });
}

function jsonRequest(method: string, path: string, body = "{}"): Request {
  return request(method, path, {
    body,
    headers: { "content-type": "application/json" },
  });
}

const OPERATIONS: Array<{ method: string; path: string; make: () => Request }> = [
  {
    method: "GET",
    path: "/api/v1/knowledge/intake-policy",
    make: () => request("GET", "/api/v1/knowledge/intake-policy"),
  },
  {
    method: "GET",
    path: "/api/v1/knowledge/intake-requests/key-1?operation=create_document",
    make: () =>
      request("GET", "/api/v1/knowledge/intake-requests/key-1?operation=create_document"),
  },
  {
    method: "POST",
    path: "/api/v1/knowledge/documents",
    make: () => uploadRequest("/api/v1/knowledge/documents"),
  },
  {
    method: "GET",
    path: "/api/v1/knowledge/documents",
    make: () => request("GET", "/api/v1/knowledge/documents"),
  },
  {
    method: "GET",
    path: `/api/v1/knowledge/documents/${document}`,
    make: () => request("GET", `/api/v1/knowledge/documents/${document}`),
  },
  {
    method: "GET",
    path: `/api/v1/knowledge/documents/${document}/versions`,
    make: () => request("GET", `/api/v1/knowledge/documents/${document}/versions`),
  },
  {
    method: "POST",
    path: `/api/v1/knowledge/documents/${document}/versions`,
    make: () => uploadRequest(`/api/v1/knowledge/documents/${document}/versions`),
  },
  {
    method: "GET",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}`,
    make: () =>
      request("GET", `/api/v1/knowledge/documents/${document}/versions/${version}`),
  },
  {
    method: "GET",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/extraction`,
    make: () =>
      request(
        "GET",
        `/api/v1/knowledge/documents/${document}/versions/${version}/extraction`,
      ),
  },
  {
    method: "PUT",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/extraction`,
    make: () =>
      jsonRequest(
        "PUT",
        `/api/v1/knowledge/documents/${document}/versions/${version}/extraction`,
      ),
  },
  {
    method: "POST",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/review`,
    make: () =>
      jsonRequest(
        "POST",
        `/api/v1/knowledge/documents/${document}/versions/${version}/review`,
      ),
  },
  {
    method: "POST",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/publish`,
    make: () =>
      jsonRequest(
        "POST",
        `/api/v1/knowledge/documents/${document}/versions/${version}/publish`,
      ),
  },
  {
    method: "POST",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/reprocess`,
    make: () =>
      jsonRequest(
        "POST",
        `/api/v1/knowledge/documents/${document}/versions/${version}/reprocess`,
      ),
  },
  {
    method: "GET",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/source`,
    make: () =>
      request(
        "GET",
        `/api/v1/knowledge/documents/${document}/versions/${version}/source`,
      ),
  },
  {
    method: "GET",
    path: `/api/v1/knowledge/documents/${document}/versions/${version}/preview`,
    make: () =>
      request(
        "GET",
        `/api/v1/knowledge/documents/${document}/versions/${version}/preview`,
      ),
  },
  {
    method: "POST",
    path: `/api/v1/knowledge/documents/${document}/archive`,
    make: () => jsonRequest("POST", `/api/v1/knowledge/documents/${document}/archive`),
  },
];

test("all 16 knowledge operations forward with auth and preserved headers", async () => {
  for (const operation of OPERATIONS) {
    const { calls, fetchImpl } = capture(
      Response.json({ data: {}, meta: {} }, { status: 200 }),
    );
    const response = await forwardWithDependencies(
      operation.make(),
      dependencies(fetchImpl),
    );
    assert.equal(response.status, 200, operation.path);
    assert.equal(calls.length, 1, operation.path);
    const call = calls[0];
    assert.equal(call.url, `${UPSTREAM}${operation.path}`);
    assert.equal(call.init.method, operation.method);
    const headers = new Headers(call.init.headers);
    assert.equal(headers.get("authorization"), "Bearer token-1");
    assert.equal(headers.get("x-request-id"), "req-1");
    assert.equal(headers.get("x-trace-id"), TRACE);
    if (
      operation.method === "POST" &&
      (operation.path.endsWith("/documents") || operation.path.endsWith("/versions"))
    ) {
      assert.equal(headers.get("idempotency-key"), "upload-key-1");
      assert.equal(headers.get("knowledge-upload-attempt"), "1");
    }
  }
});

test("route module exports GET, POST, and PUT with the server-only guard", () => {
  const source = readFileSync(
    new URL("../../app/api/v1/[...path]/route.ts", import.meta.url),
    "utf8",
  );
  assert.match(source, /export const GET = forwardToGo;/u);
  assert.match(source, /export const POST = forwardToGo;/u);
  assert.match(source, /export const PUT = forwardToGo;/u);
  assert.match(source, /export const PATCH = forwardToGo;/u);
  assert.match(source, /import "server-only";/u);
});

test("multipart boundary is forwarded byte-for-byte", async () => {
  const { calls, fetchImpl } = capture(Response.json({}, { status: 201 }));
  const exact = 'multipart/form-data; boundary="custom boundary 123"';
  const response = await forwardWithDependencies(
    request("POST", "/api/v1/knowledge/documents", {
      body: "synthetic",
      headers: {
        "content-type": exact,
        "idempotency-key": "upload-key-1",
        "knowledge-upload-attempt": "2",
      },
    }),
    dependencies(fetchImpl),
  );
  assert.equal(response.status, 201);
  const headers = new Headers(calls[0].init.headers);
  assert.equal(headers.get("content-type"), exact);
  assert.equal(headers.get("knowledge-upload-attempt"), "2");
});

async function readRequestBody(init: RequestInit): Promise<Uint8Array> {
  const reader = (init.body as ReadableStream<Uint8Array>).getReader();
  const chunks: Uint8Array[] = [];
  let length = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    chunks.push(value);
    length += value.byteLength;
  }
  const bytes = new Uint8Array(length);
  let offset = 0;
  for (const chunk of chunks) {
    bytes.set(chunk, offset);
    offset += chunk.byteLength;
  }
  return bytes;
}

test("document and version creation forward multipart version_notes untouched", async () => {
  const boundary = "custom-boundary-123";
  const body = [
    `--${boundary}`,
    'Content-Disposition: form-data; name="version_notes"',
    "",
    "Catatan versi awal",
    `--${boundary}`,
    'Content-Disposition: form-data; name="file"; filename="doc.txt"',
    "Content-Type: text/plain",
    "",
    "TXTBYTES",
    `--${boundary}--`,
    "",
  ].join("\r\n");

  for (const path of [
    "/api/v1/knowledge/documents",
    `/api/v1/knowledge/documents/${document}/versions`,
  ]) {
    let received: { body?: Uint8Array; contentType?: string | null } = {};
    const fetchImpl: typeof fetch = async (_input, init = {}) => {
      received = {
        body: await readRequestBody(init),
        contentType: new Headers(init.headers).get("content-type"),
      };
      return Response.json({ data: {} }, { status: 201 });
    };
    const response = await forwardWithDependencies(
      request("POST", path, {
        body,
        headers: {
          "content-type": `multipart/form-data; boundary=${boundary}`,
          "idempotency-key": "upload-key-1",
          "knowledge-upload-attempt": "1",
        },
      }),
      dependencies(fetchImpl),
    );
    assert.equal(response.status, 201, path);
    assert.equal(received.contentType, `multipart/form-data; boundary=${boundary}`);
    const forwarded = new TextDecoder().decode(received.body);
    assert.equal(forwarded, body, path);
    assert.match(forwarded, /name="version_notes"\r\n\r\nCatatan versi awal/u);
  }
});

test("documents list and version detail forward gen6 query and additive JSON unchanged", async () => {
  const sha =
    "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";
  const reviewer = {
    decision: "changes_requested",
    notes: "Perjelas bagian ruang lingkup",
    reviewer_id: "10000000-0000-4000-8000-000000000001",
    reviewer_display_name: "Rina Reviewer",
    created_at: "2026-01-02T03:04:05Z",
  };
  const versionSummary = {
    id: version,
    document_id: document,
    version_number: 1,
    status: "pending_review",
    original_filename: "doc.txt",
    mime_type: "text/plain",
    size_bytes: 8,
    extraction_char_count: 8,
    extraction_byte_count: 8,
    language: "id",
    revision: 1,
    created_by: "10000000-0000-4000-8000-000000000001",
    created_at: "2026-01-01T03:04:05Z",
    updated_at: "2026-01-01T03:04:05Z",
    created_by_display_name: "Rina Reviewer",
    academic_year: "2026/2027",
    valid_from: null,
    valid_until: null,
    failure_code: null,
    extracted_at: "2026-01-01T03:05:05Z",
    approved_at: null,
    published_at: null,
    superseded_at: null,
    archived_at: null,
    reviewed_by: null,
    reviewed_by_display_name: null,
    published_by: null,
    published_by_display_name: null,
    latest_job: null,
    content_sha256: sha,
    version_notes: "Catatan versi awal",
  };
  const query =
    "status=pending_review&latest_version_status=pending_review" +
    "&latest_review_decision=changes_requested&limit=25&offset=25";
  const listPayload = {
    data: [
      {
        id: document,
        title: "Kebijakan Akademik",
        category: "Kebijakan",
        education_unit_id: "44444444-4444-4444-8444-444444444444",
        status: "pending_review",
        revision: 1,
        created_by: "10000000-0000-4000-8000-000000000001",
        created_at: "2026-01-01T03:04:05Z",
        updated_at: "2026-01-01T03:04:05Z",
        archived_at: null,
        latest_version: versionSummary,
        published_version: null,
        latest_version_status: "pending_review",
        has_published_version: false,
        version_count: 1,
        archive_reason: null,
        latest_review_decision: "changes_requested",
      },
    ],
    meta: {
      request_id: "req-list-1",
      trace_id: TRACE,
      pagination: { limit: 25, offset: 25, total: 1 },
    },
  };
  const versionPayload = {
    data: {
      ...versionSummary,
      extraction_metadata: {
        extractor: "txt-v1",
        extractor_version: "1",
        content_sha256: sha,
        extraction_char_count: 8,
        extraction_byte_count: 8,
        warnings: [],
        manual_edited_by: null,
        manual_edited_at: null,
        latest_extraction_transition_reason: null,
        discarded_manual_edit: false,
      },
      last_review: reviewer,
      previous_extraction_sha256: null,
      reviews: [reviewer],
      review_count: 1,
    },
    meta: { request_id: "req-version-1", trace_id: TRACE },
  };

  const list = capture(Response.json(listPayload, { status: 200 }));
  const listResponse = await forwardWithDependencies(
    request("GET", `/api/v1/knowledge/documents?${query}`),
    dependencies(list.fetchImpl),
  );
  assert.equal(listResponse.status, 200);
  assert.equal(list.calls[0].url, `${UPSTREAM}/api/v1/knowledge/documents?${query}`);
  assert.deepEqual(await listResponse.json(), listPayload);

  const detail = capture(Response.json(versionPayload, { status: 200 }));
  const detailResponse = await forwardWithDependencies(
    request(
      "GET",
      `/api/v1/knowledge/documents/${document}/versions/${version}`,
    ),
    dependencies(detail.fetchImpl),
  );
  assert.equal(detailResponse.status, 200);
  assert.deepEqual(await detailResponse.json(), versionPayload);
});

test("content-type rules cover upload, extraction, and existing POST routes", async () => {
  const rejected = [
    ["POST", "/api/v1/knowledge/documents", "application/json", "UNSUPPORTED_MEDIA_TYPE"],
    [
      "POST",
      "/api/v1/knowledge/documents",
      "multipart/form-data",
      "UNSUPPORTED_MEDIA_TYPE",
    ],
    [
      "PUT",
      `/api/v1/knowledge/documents/${document}/versions/${version}/extraction`,
      "multipart/form-data; boundary=x",
      "UNSUPPORTED_MEDIA_TYPE",
    ],
    ["POST", "/api/v1/conversations", "multipart/form-data; boundary=x", "UNSUPPORTED_MEDIA_TYPE"],
  ] as const;
  for (const [method, path, contentType, code] of rejected) {
    const { calls, fetchImpl } = capture(Response.json({}, { status: 200 }));
    const response = await forwardWithDependencies(
      request(method, path, {
        body: "x",
        headers: {
          "content-type": contentType,
          "idempotency-key": "upload-key-1",
          "knowledge-upload-attempt": "1",
        },
      }),
      dependencies(fetchImpl),
    );
    assert.equal(response.status, 415, `${method} ${path} ${contentType}`);
    assert.equal(calls.length, 0);
    const body = (await response.json()) as { error: { code: string; request_id: string } };
    assert.equal(body.error.code, code);
    assert.ok(body.error.request_id.length > 0);
  }

  const { calls, fetchImpl } = capture(Response.json({}, { status: 200 }));
  const response = await forwardWithDependencies(
    request("PUT", `/api/v1/knowledge/documents/${document}/versions/${version}/extraction`, {
      body: "{}",
      headers: { "content-type": "application/json; charset=utf-8" },
    }),
    dependencies(fetchImpl),
  );
  assert.equal(response.status, 200);
  assert.equal(calls.length, 1);
});

test("malformed upload attempt is rejected locally and never synthesized", async () => {
  for (const attempt of ["", "0", "4", "abc"]) {
    const { calls, fetchImpl } = capture(Response.json({}, { status: 201 }));
    const headers: Record<string, string> = {
      "content-type": "multipart/form-data; boundary=x",
      "idempotency-key": "upload-key-1",
    };
    if (attempt !== "") headers["knowledge-upload-attempt"] = attempt;
    const response = await forwardWithDependencies(
      request("POST", "/api/v1/knowledge/documents", { body: "x", headers }),
      dependencies(fetchImpl),
    );
    assert.equal(response.status, 400, attempt);
    assert.equal(calls.length, 0);
    const body = (await response.json()) as {
      error: { code: string; request_id: string; details: { max_attempts: number } };
    };
    assert.equal(body.error.code, "INVALID_UPLOAD_ATTEMPT");
    assert.equal(body.error.details.max_attempts, 3);
    assert.equal(response.headers.get("x-request-id"), body.error.request_id);
  }
});

test("lookup query validation rejects bad operation and document_id", async () => {
  const cases = [
    ["", "INVALID_REQUEST"],
    ["?operation=publish", "INVALID_REQUEST"],
    ["?operation=create_version", "INVALID_ID"],
    ["?operation=create_version&document_id=nope", "INVALID_ID"],
    [`?operation=create_document&document_id=${document}`, "INVALID_REQUEST"],
  ] as const;
  for (const [query, code] of cases) {
    const { calls, fetchImpl } = capture(Response.json({}, { status: 200 }));
    const response = await forwardWithDependencies(
      request("GET", `/api/v1/knowledge/intake-requests/key-1${query}`),
      dependencies(fetchImpl),
    );
    assert.equal(response.status, 400, query);
    assert.equal(calls.length, 0);
    const body = (await response.json()) as { error: { code: string } };
    assert.equal(body.error.code, code);
  }
});

test("known Content-Length over each cap returns 413 before forwarding", async () => {
  const cases = [
    {
      request: request("POST", "/api/v1/knowledge/documents", {
        body: "x",
        headers: {
          "content-type": "multipart/form-data; boundary=x",
          "idempotency-key": "upload-key-1",
          "knowledge-upload-attempt": "1",
          "content-length": "27000001",
        },
      }),
      limit: 27_000_000,
    },
    {
      request: request(
        "PUT",
        `/api/v1/knowledge/documents/${document}/versions/${version}/extraction`,
        {
          body: "{}",
          headers: { "content-type": "application/json", "content-length": "12582913" },
        },
      ),
      limit: 12_582_912,
    },
  ];
  for (const { request: pending, limit } of cases) {
    const { calls, fetchImpl } = capture(Response.json({}, { status: 200 }));
    const response = await forwardWithDependencies(pending, dependencies(fetchImpl));
    assert.equal(response.status, 413);
    assert.equal(calls.length, 0);
    const body = (await response.json()) as {
      error: { code: string; request_id: string; details: { limit_bytes: number } };
    };
    assert.equal(body.error.code, "REQUEST_TOO_LARGE");
    assert.equal(body.error.details.limit_bytes, limit);
    assert.ok(body.error.request_id.length > 0);
  }
});

function streamedRequest(
  method: string,
  path: string,
  chunks: number,
  chunkSize: number,
  contentType: string,
): Request {
  let sent = 0;
  const body = new ReadableStream<Uint8Array>({
    pull(controller) {
      if (sent >= chunks) {
        controller.close();
        return;
      }
      sent += 1;
      controller.enqueue(new Uint8Array(chunkSize));
    },
  });
  return new Request(`${ORIGIN}${path}`, {
    method,
    headers: {
      origin: ORIGIN,
      "sec-fetch-site": "same-origin",
      "content-type": contentType,
    },
    body,
    duplex: "half",
  } as RequestInit & { duplex: "half" });
}

test("Content-Length exactly at each cap is forwarded", async () => {
  const cases = [
    {
      request: request("POST", "/api/v1/knowledge/documents", {
        body: "x",
        headers: {
          "content-type": "multipart/form-data; boundary=x",
          "idempotency-key": "upload-key-1",
          "knowledge-upload-attempt": "1",
          "content-length": "27000000",
        },
      }),
    },
    {
      request: request(
        "PUT",
        `/api/v1/knowledge/documents/${document}/versions/${version}/extraction`,
        {
          body: "{}",
          headers: { "content-type": "application/json", "content-length": "12582912" },
        },
      ),
    },
  ];
  for (const { request: pending } of cases) {
    const { calls, fetchImpl } = capture(Response.json({}, { status: 200 }));
    const response = await forwardWithDependencies(pending, dependencies(fetchImpl));
    assert.equal(response.status, 200, pending.url);
    assert.equal(calls.length, 1);
  }
});

test("existing non-knowledge routes keep their prior forwarding rules", async () => {
  const getCapture = capture(Response.json({ data: {} }, { status: 200 }));
  const getResponse = await forwardWithDependencies(
    request("GET", "/api/v1/auth/me"),
    dependencies(getCapture.fetchImpl),
  );
  assert.equal(getResponse.status, 200);
  assert.equal(getCapture.calls[0].url, `${UPSTREAM}/api/v1/auth/me`);

  const postCapture = capture(Response.json({ data: {} }, { status: 201 }));
  const postResponse = await forwardWithDependencies(
    jsonRequest("POST", "/api/v1/conversations"),
    dependencies(postCapture.fetchImpl),
  );
  assert.equal(postResponse.status, 201);
  assert.equal(postCapture.calls[0].init.method, "POST");
  const headers = new Headers(postCapture.calls[0].init.headers);
  assert.equal(headers.get("content-type"), "application/json");
});

test("unknown-length streaming enforces the extraction cap and forwards exactly cap bytes", async () => {
  const path = `/api/v1/knowledge/documents/${document}/versions/${version}/extraction`;
  const cap = 12_582_912;
  const chunkSize = 1024 * 1024;

  let forwardedBytes = 0;
  const overFetch: typeof fetch = async (_input, init = {}) => {
    const reader = (init.body as ReadableStream<Uint8Array>).getReader();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      forwardedBytes += value.byteLength;
    }
    return Response.json({}, { status: 200 });
  };
  const overflowResponse = await forwardWithDependencies(
    streamedRequest("PUT", path, cap / chunkSize + 1, chunkSize, "application/json"),
    dependencies(overFetch),
  );
  assert.equal(overflowResponse.status, 413);
  assert.equal(forwardedBytes, cap);
  const overflowBody = (await overflowResponse.json()) as {
    error: { code: string; details: { limit_bytes: number } };
  };
  assert.equal(overflowBody.error.code, "REQUEST_TOO_LARGE");
  assert.equal(overflowBody.error.details.limit_bytes, cap);

  forwardedBytes = 0;
  const exactFetch: typeof fetch = async (_input, init = {}) => {
    const reader = (init.body as ReadableStream<Uint8Array>).getReader();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      forwardedBytes += value.byteLength;
    }
    return Response.json({}, { status: 200 });
  };
  const exactResponse = await forwardWithDependencies(
    streamedRequest("PUT", path, cap / chunkSize, chunkSize, "application/json"),
    dependencies(exactFetch),
  );
  assert.equal(exactResponse.status, 200);
  assert.equal(forwardedBytes, cap);
});

test("response headers and raw source bytes pass through unchanged", async () => {
  const payload = new Uint8Array([0, 1, 2, 3, 255]);
  const upstream = new Response(payload, {
    status: 200,
    headers: {
      "content-type": "application/pdf",
      "content-disposition": 'attachment; filename="source.pdf"; filename*=UTF-8\'\'source.pdf',
      "content-length": String(payload.byteLength),
      "cache-control": "private, no-store",
      "x-request-id": "req-upstream-1",
      "x-trace-id": TRACE,
      "x-idempotency-replay": "true",
    },
  });
  const { fetchImpl } = capture(upstream);
  const response = await forwardWithDependencies(
    request("GET", `/api/v1/knowledge/documents/${document}/versions/${version}/source`),
    dependencies(fetchImpl),
  );
  assert.equal(response.status, 200);
  assert.equal(response.headers.get("content-type"), "application/pdf");
  assert.equal(
    response.headers.get("content-disposition"),
    'attachment; filename="source.pdf"; filename*=UTF-8\'\'source.pdf',
  );
  assert.equal(response.headers.get("content-length"), String(payload.byteLength));
  assert.equal(response.headers.get("cache-control"), "private, no-store");
  assert.equal(response.headers.get("x-request-id"), "req-upstream-1");
  assert.equal(response.headers.get("x-trace-id"), TRACE);
  assert.equal(response.headers.get("x-idempotency-replay"), "true");
  assert.deepEqual(new Uint8Array(await response.arrayBuffer()), payload);
});

test("missing-source JSON error keeps status, body, and headers", async () => {
  const upstream = Response.json(
    {
      error: {
        code: "SOURCE_OBJECT_NOT_FOUND",
        message: "The source file is missing.",
        request_id: "req-missing",
        details: { version_id: version },
      },
    },
    { status: 404, headers: { "x-request-id": "req-missing" } },
  );
  const { fetchImpl } = capture(upstream);
  const response = await forwardWithDependencies(
    request("GET", `/api/v1/knowledge/documents/${document}/versions/${version}/source`),
    dependencies(fetchImpl),
  );
  assert.equal(response.status, 404);
  assert.equal(response.headers.get("content-type"), "application/json");
  assert.equal(response.headers.get("x-request-id"), "req-missing");
  const text = await response.text();
  assert.match(text, /SOURCE_OBJECT_NOT_FOUND/u);
  assert.match(text, /req-missing/u);
});

test("origin rejection happens before auth or upstream", async () => {
  const { calls, fetchImpl } = capture(Response.json({}, { status: 200 }));
  const response = await forwardWithDependencies(
    new Request(`${ORIGIN}/api/v1/knowledge/documents`, {
      method: "POST",
      headers: {
        origin: "https://evil.example.test",
        "sec-fetch-site": "cross-site",
        "content-type": "multipart/form-data; boundary=x",
        "knowledge-upload-attempt": "1",
      },
      body: "x",
    }),
    dependencies(fetchImpl),
  );
  assert.equal(response.status, 403);
  assert.equal(calls.length, 0);
  const body = (await response.json()) as { error: { code: string } };
  assert.equal(body.error.code, "ORIGIN_FORBIDDEN");
});

test("Go 408 stays 408 and transport aborts map to 503", async () => {
  const go408 = Response.json(
    {
      error: {
        code: "REQUEST_TIMEOUT",
        message: "The upload took too long.",
        request_id: "req-408",
      },
    },
    { status: 408 },
  );
  const { fetchImpl } = capture(go408);
  const preserved = await forwardWithDependencies(
    uploadRequest("/api/v1/knowledge/documents"),
    dependencies(fetchImpl),
  );
  assert.equal(preserved.status, 408);
  assert.match(await preserved.text(), /REQUEST_TIMEOUT/u);

  const failing: typeof fetch = async () => {
    throw new TypeError("fetch failed");
  };
  const unavailable = await forwardWithDependencies(
    uploadRequest("/api/v1/knowledge/documents"),
    dependencies(failing),
  );
  assert.equal(unavailable.status, 503);
  const body = (await unavailable.json()) as { error: { code: string; request_id: string } };
  assert.equal(body.error.code, "API_UNAVAILABLE");
  assert.ok(body.error.request_id.length > 0);

  const timingOut: typeof fetch = async (_input, init = {}) =>
    new Promise<Response>((_resolve, reject) => {
      init.signal?.addEventListener("abort", () => {
        reject(new DOMException("Aborted", "AbortError"));
      });
    });
  const timedOut = await forwardWithDependencies(
    uploadRequest("/api/v1/knowledge/documents"),
    dependencies(timingOut, { timeoutMs: 5 }),
  );
  assert.equal(timedOut.status, 503);
  assert.match(await timedOut.text(), /API_UNAVAILABLE/u);
});

test("auth failures and unconfigured upstream use safe envelopes", async () => {
  const { fetchImpl } = capture(Response.json({}, { status: 200 }));
  const unauthenticated = await forwardWithDependencies(
    request("GET", "/api/v1/knowledge/intake-policy"),
    dependencies(fetchImpl, { getSession: async () => null }),
  );
  assert.equal(unauthenticated.status, 401);
  assert.match(await unauthenticated.text(), /UNAUTHENTICATED/u);

  const noToken = await forwardWithDependencies(
    request("GET", "/api/v1/knowledge/intake-policy"),
    dependencies(fetchImpl, { getToken: async () => null }),
  );
  assert.equal(noToken.status, 503);
  assert.match(await noToken.text(), /AUTH_UNAVAILABLE/u);

  const previous = process.env.GO_API_INTERNAL_URL;
  delete process.env.GO_API_INTERNAL_URL;
  try {
    const unconfigured = await forwardWithDependencies(
      request("GET", "/api/v1/knowledge/intake-policy"),
      dependencies(fetchImpl),
    );
    assert.equal(unconfigured.status, 503);
    assert.match(await unconfigured.text(), /API_UNAVAILABLE/u);
  } finally {
    process.env.GO_API_INTERNAL_URL = previous ?? UPSTREAM;
  }
});

test("unapproved routes are rejected without a broad knowledge proxy", async () => {
  const { calls, fetchImpl } = capture(Response.json({}, { status: 200 }));
  const response = await forwardWithDependencies(
    request("GET", "/api/v1/knowledge"),
    dependencies(fetchImpl),
  );
  assert.equal(response.status, 404);
  assert.equal(calls.length, 0);
});


test("admin PATCH forwards JSON body, Idempotency-Key, and replay headers", async () => {
  const userId = "20000000-0000-4000-8000-000000000001";
  const assignmentId = "27000000-0000-4000-8000-000000000001";
  const { calls, fetchImpl } = capture(
    Response.json(
      { data: { id: assignmentId, revision: 2 } },
      { status: 200, headers: { "x-idempotency-replay": "true" } },
    ),
  );
  const response = await forwardWithDependencies(
    request("PATCH", `/api/v1/admin/users/${userId}/assignments/${assignmentId}`, {
      body: JSON.stringify({ expected_revision: 1, status: "active" }),
      headers: {
        "content-type": "application/json",
        "idempotency-key": "web-key-1",
      },
    }),
    dependencies(fetchImpl),
  );
  assert.equal(response.status, 200);
  assert.equal(calls[0]?.init.method, "PATCH");
  const headers = new Headers(calls[0]?.init.headers);
  assert.equal(headers.get("idempotency-key"), "web-key-1");
  assert.equal(response.headers.get("x-idempotency-replay"), "true");
});

test("admin mutation requires a valid Idempotency-Key before upstream", async () => {
  const { calls, fetchImpl } = capture(Response.json({}, { status: 200 }));
  const response = await forwardWithDependencies(
    request("POST", "/api/v1/admin/conversations/23000000-0000-4000-8000-000000000001/takeover", {
      body: "{}",
      headers: { "content-type": "application/json", "idempotency-key": "bad key!" },
    }),
    dependencies(fetchImpl),
  );
  assert.equal(response.status, 400);
  assert.equal(calls.length, 0);
  const body = (await response.json()) as { error: { code: string } };
  assert.equal(body.error.code, "INVALID_IDEMPOTENCY_KEY");
});


test("admin assignees GET forwards the optional conversation query with auth", async () => {
  const conversation = "23000000-0000-4000-8000-000000000001";
  const path = `/api/v1/admin/conversations/assignees?conversation=${conversation}`;
  const { calls, fetchImpl } = capture(Response.json({ data: [] }, { status: 200 }));
  const response = await forwardWithDependencies(
    request("GET", path),
    dependencies(fetchImpl),
  );
  assert.equal(response.status, 200);
  assert.equal(calls.length, 1);
  assert.equal(calls[0]?.url, `${UPSTREAM}${path}`);
  assert.equal(calls[0]?.init.method, "GET");
  const headers = new Headers(calls[0]?.init.headers);
  assert.equal(headers.get("authorization"), "Bearer token-1");
});


test("preview 200 forwards exact bytes and enforces exact security headers", async () => {
  const payload = new Uint8Array([137, 80, 78, 71, 1, 2, 3]);
  const upstream = new Response(payload, {
    status: 200,
    headers: {
      "content-type": "image/png",
      "content-disposition": 'inline; filename="photo.png"; filename*=UTF-8\'\'photo.png',
      "content-length": String(payload.byteLength),
      "cache-control": "private, no-store",
      "x-request-id": "req-preview-1",
      "x-trace-id": TRACE,
      "x-content-type-options": "wrong-value",
      "content-security-policy": "default-src *",
      "cross-origin-resource-policy": "cross-origin",
      "set-cookie": "session=secret",
      "x-internal-debug": "should-strip",
      "access-control-allow-origin": "*",
      "x-frame-options": "SAMEORIGIN",
    },
  });
  const { fetchImpl } = capture(upstream);
  const response = await forwardWithDependencies(
    request("GET", `/api/v1/knowledge/documents/${document}/versions/${version}/preview`),
    dependencies(fetchImpl),
  );
  assert.equal(response.status, 200);
  assert.equal(response.headers.get("content-type"), "image/png");
  assert.equal(
    response.headers.get("content-disposition"),
    'inline; filename="photo.png"; filename*=UTF-8\'\'photo.png',
  );
  assert.equal(response.headers.get("content-length"), String(payload.byteLength));
  assert.equal(response.headers.get("cache-control"), "private, no-store");
  assert.equal(response.headers.get("x-request-id"), "req-preview-1");
  assert.equal(response.headers.get("x-trace-id"), TRACE);
  assert.equal(response.headers.get("x-content-type-options"), "nosniff");
  assert.equal(response.headers.get("content-security-policy"), "default-src 'none'; sandbox");
  assert.equal(response.headers.get("cross-origin-resource-policy"), "same-origin");
  for (const stripped of ["set-cookie", "x-internal-debug", "access-control-allow-origin", "x-frame-options"]) {
    assert.equal(response.headers.get(stripped), null, stripped);
  }
  assert.deepEqual(new Uint8Array(await response.arrayBuffer()), payload);
});

test("preview 200 repairs missing security headers while non-preview source stays untouched", async () => {
  const image = new Response(new Uint8Array([1, 2, 3]), {
    status: 200,
    headers: { "content-type": "image/jpeg" },
  });
  const preview = await forwardWithDependencies(
    request("GET", `/api/v1/knowledge/documents/${document}/versions/${version}/preview`),
    dependencies(capture(image).fetchImpl),
  );
  assert.equal(preview.headers.get("x-content-type-options"), "nosniff");
  assert.equal(preview.headers.get("content-security-policy"), "default-src 'none'; sandbox");
  assert.equal(preview.headers.get("cross-origin-resource-policy"), "same-origin");

  const sourceUpstream = new Response(new Uint8Array([1, 2, 3]), {
    status: 200,
    headers: {
      "content-type": "application/pdf",
      "x-content-type-options": "nosniff",
    },
  });
  const source = await forwardWithDependencies(
    request("GET", `/api/v1/knowledge/documents/${document}/versions/${version}/source`),
    dependencies(capture(sourceUpstream).fetchImpl),
  );
  assert.equal(source.headers.get("x-content-type-options"), "nosniff");
  assert.equal(source.headers.get("content-security-policy"), null);
  assert.equal(source.headers.get("cross-origin-resource-policy"), null);
});

test("preview 415 JSON error keeps status, body, and does not synthesize security headers", async () => {
  const upstream = Response.json(
    {
      error: {
        code: "PREVIEW_NOT_SUPPORTED",
        message: "This source format does not have an image preview.",
        request_id: "req-preview-2",
      },
    },
    { status: 415, headers: { "x-request-id": "req-preview-2" } },
  );
  const response = await forwardWithDependencies(
    request("GET", `/api/v1/knowledge/documents/${document}/versions/${version}/preview`),
    dependencies(capture(upstream).fetchImpl),
  );
  assert.equal(response.status, 415);
  assert.equal(response.headers.get("content-type"), "application/json");
  assert.equal(response.headers.get("x-request-id"), "req-preview-2");
  assert.equal(response.headers.get("content-security-policy"), null);
  const body = (await response.json()) as { error: { code: string } };
  assert.equal(body.error.code, "PREVIEW_NOT_SUPPORTED");
});
