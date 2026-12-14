import { test } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";

import {
  ApiError,
  apiRequest,
  filenameFromContentDisposition,
} from "./client.ts";
import { endpoints } from "./endpoints.ts";
import {
  archiveDocument,
  canRetryUpload,
  classifyUploadFailure,
  creatableKnowledgeUnits,
  documentNeedsAttention,
  downloadSource,
  getDocument,
  getExtraction,
  getIntakePolicy,
  getVersion,
  hasKnowledgeUnitPermission,
  hasPermission,
  initialUploadRecovery,
  knowledgeCreateScope,
  knowledgeExtractionEditable,
  knowledgePermissionScope,
  knowledgeUploadFingerprint,
  listDocuments,
  listVersions,
  lookupIntake,
  parseDocumentDetail,
  parseDocumentPage,
  parseIntakeLookup,
  parseVersionDetail,
  parseVersionPage,
  publishVersion,
  reprocessVersion,
  reviewVersion,
  updateExtraction,
  uploadAnnouncementBucket,
  uploadDocument,
  uploadProgressFromEvent,
  uploadRecoveryNext,
  uploadVersion,
  type KnowledgeDocumentSummary,
  type KnowledgeVersionSummary,
  type UploadProgress,
} from "./knowledge.ts";

const UUID = "0190f5b0-0000-7000-8000-000000000101";
const DOC_ID = "0190f5b0-0000-7000-8000-000000000100";
const USER_ID = "0190f5b0-0000-7000-8000-000000000002";

const version: KnowledgeVersionSummary = {
  id: UUID,
  document_id: DOC_ID,
  version_number: 3,
  status: "pending_review",
  original_filename: "kalender.docx",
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
  content_sha256: "a".repeat(64),
  version_notes: null,
  latest_job: {
    id: "0190f5b0-0000-7000-8000-000000000102",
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
};

const document: KnowledgeDocumentSummary = {
  id: DOC_ID,
  title: "Kalender Akademik 2027/2028",
  category: "Kalender Akademik",
  education_unit_id: "0190f5b0-0000-7000-8000-000000000001",
  status: "processing",
  revision: 2,
  created_by: USER_ID,
  created_at: "2026-12-12T03:40:00Z",
  updated_at: "2026-12-12T04:00:00Z",
  archived_at: null,
  latest_version: version,
  published_version: null,
  latest_version_status: "pending_review",
  has_published_version: false,
  version_count: 1,
  archive_reason: null,
  latest_review_decision: null,
};

const pageMeta = {
  request_id: "req-1",
  trace_id: "0123456789abcdef0123456789abcdef",
  pagination: { limit: 50, offset: 0, total: 1 },
};

const originalFetch = globalThis.fetch;

function stubFetch(response: Response) {
  globalThis.fetch = async () => response;
}

type FakeProgressEvent = {
  loaded: number;
  total: number;
  lengthComputable: boolean;
};

class FakeXhr {
  upload: {
    onprogress: ((event: FakeProgressEvent) => void) | null;
  } = { onprogress: null };
  status = 0;
  responseText = "";
  timeout = 0;
  withCredentials = false;
  method = "";
  url = "";
  headers: Record<string, string> = {};
  responseHeaders = "";
  sentBody: unknown = null;
  sends = 0;
  afterSend: (() => void) | null = null;
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;
  ontimeout: (() => void) | null = null;
  onabort: (() => void) | null = null;

  open(method: string, url: string) {
    this.method = method;
    this.url = url;
  }

  setRequestHeader(name: string, value: string) {
    this.headers[name] = value;
  }

  getAllResponseHeaders() {
    return this.responseHeaders;
  }

  send(body?: unknown) {
    this.sentBody = body;
    this.sends += 1;
    this.afterSend?.();
  }

  abort() {
    this.onabort?.();
  }

  progress(loaded: number, total: number, lengthComputable = true) {
    this.upload.onprogress?.({ loaded, total, lengthComputable });
  }

  respond(status: number, body: unknown, headers: Record<string, string> = {}) {
    this.status = status;
    this.responseText =
      typeof body === "string" ? body : JSON.stringify(body);
    this.responseHeaders = Object.entries(headers)
      .map(([key, value]) => `${key}: ${value}`)
      .join("\r\n");
    this.onload?.();
  }
}

function asXhr(fake: FakeXhr): XMLHttpRequest {
  return fake as unknown as XMLHttpRequest;
}

function uploadEnvelope() {
  return {
    data: { document, version },
    meta: { request_id: "r", trace_id: "t" },
  };
}

test("endpoints expose every knowledge path with lower-case placeholders", () => {
  const knowledge = endpoints.knowledge;
  assert.equal(knowledge.intakePolicy, "/knowledge/intake-policy");
  assert.equal(
    knowledge.intakeLookup("a b"),
    "/knowledge/intake-requests/a%20b",
  );
  assert.equal(knowledge.documents, "/knowledge/documents");
  assert.equal(knowledge.document("x y"), "/knowledge/documents/x%20y");
  assert.equal(knowledge.versions("d"), "/knowledge/documents/d/versions");
  assert.equal(knowledge.version("d", "v"), "/knowledge/documents/d/versions/v");
  assert.equal(
    knowledge.extraction("d", "v"),
    "/knowledge/documents/d/versions/v/extraction",
  );
  assert.equal(
    knowledge.review("d", "v"),
    "/knowledge/documents/d/versions/v/review",
  );
  assert.equal(
    knowledge.publish("d", "v"),
    "/knowledge/documents/d/versions/v/publish",
  );
  assert.equal(
    knowledge.reprocess("d", "v"),
    "/knowledge/documents/d/versions/v/reprocess",
  );
  assert.equal(
    knowledge.source("d", "v"),
    "/knowledge/documents/d/versions/v/source",
  );
  assert.equal(knowledge.archive("d"), "/knowledge/documents/d/archive");
});

test("page parsers require data plus meta.pagination", () => {
  const parsed = parseDocumentPage({ data: [document], meta: pageMeta });
  assert.equal(parsed.documents.length, 1);
  assert.deepEqual(parsed.pagination, { limit: 50, offset: 0, total: 1 });

  const versionPage = parseVersionPage({ data: [version], meta: pageMeta });
  assert.equal(versionPage.versions[0].version_number, 3);

  assert.throws(
    () => parseDocumentPage({ data: [document] }),
    (error: unknown) =>
      error instanceof ApiError && error.code === "INVALID_RESPONSE",
  );
  assert.throws(
    () =>
      parseDocumentPage({
        data: [document],
        meta: { request_id: "r", trace_id: "t" },
      }),
    /Respons pengetahuan tidak valid/u,
  );
  assert.throws(
    () => parseDocumentPage({ items: [document], meta: pageMeta }),
    /Respons pengetahuan tidak valid/u,
  );
  assert.throws(
    () =>
      parseDocumentPage({
        data: [document],
        meta: { ...pageMeta, pagination: { limit: 50, offset: 0 } },
      }),
    /Respons pengetahuan tidak valid/u,
  );
});

function withoutKey(value: Record<string, unknown>, key: string) {
  const copy = { ...value };
  delete copy[key];
  return copy;
}

test("gen6 document fields require latest_review_decision with null support", () => {
  const parsed = parseDocumentPage({
    data: [{ ...document, latest_review_decision: "changes_requested" }],
    meta: pageMeta,
  });
  assert.equal(parsed.documents[0].latest_review_decision, "changes_requested");

  const legacy = parseDocumentPage({ data: [document], meta: pageMeta });
  assert.equal(legacy.documents[0].latest_review_decision, null);

  for (const invalid of [
    withoutKey(document, "latest_review_decision"),
    { ...document, latest_review_decision: "pending" },
  ]) {
    assert.throws(
      () => parseDocumentPage({ data: [invalid], meta: pageMeta }),
      /Respons pengetahuan tidak valid/u,
    );
  }
});

test("gen6 version summary fields require hash and notes with null support", () => {
  const parsed = parseVersionPage({
    data: [
      {
        ...version,
        content_sha256: "0123456789abcdef".repeat(4),
        version_notes: "Catatan versi awal",
      },
    ],
    meta: pageMeta,
  });
  assert.equal(
    parsed.versions[0].content_sha256,
    "0123456789abcdef".repeat(4),
  );
  assert.equal(parsed.versions[0].version_notes, "Catatan versi awal");

  const legacy = parseVersionPage({
    data: [{ ...version, content_sha256: null, version_notes: null }],
    meta: pageMeta,
  });
  assert.equal(legacy.versions[0].content_sha256, null);
  assert.equal(legacy.versions[0].version_notes, null);

  const maxNotes = parseVersionPage({
    data: [{ ...version, version_notes: "😀".repeat(2000) }],
    meta: pageMeta,
  });
  assert.equal(maxNotes.versions[0].version_notes, "😀".repeat(2000));

  for (const invalid of [
    withoutKey(version, "content_sha256"),
    { ...version, content_sha256: "A".repeat(64) },
    { ...version, content_sha256: "a".repeat(63) },
    withoutKey(version, "version_notes"),
    { ...version, version_notes: "😀".repeat(2001) },
  ]) {
    assert.throws(
      () => parseVersionPage({ data: [invalid], meta: pageMeta }),
      /Respons pengetahuan tidak valid/u,
    );
  }
});

test("version detail requires the bounded review history and total", () => {
  const newest = {
    decision: "approved" as const,
    notes: "Sesuai sumber.",
    reviewer_id: USER_ID,
    reviewer_display_name: "Rina Maulani",
    created_at: "2026-12-12T05:00:00Z",
  };
  const older = {
    ...newest,
    decision: "changes_requested" as const,
    notes: "Perbaiki tanggal.",
    created_at: "2026-12-12T04:00:00Z",
  };
  const body = {
    ...version,
    extraction_metadata: {
      extractor: "docx-v1",
      extractor_version: "1",
      content_sha256: "a".repeat(64),
      extraction_char_count: 1200,
      extraction_byte_count: 1300,
      warnings: [],
      manual_edited_by: null,
      manual_edited_at: null,
      latest_extraction_transition_reason: null,
      discarded_manual_edit: false,
    },
    last_review: newest,
    reviews: [newest, older],
    review_count: 2,
    previous_extraction_sha256: null,
  };

  const parsed = parseVersionDetail(body);
  assert.equal(parsed.reviews.length, 2);
  assert.equal(parsed.reviews[0].decision, "approved");
  assert.equal(parsed.review_count, 2);
  assert.equal(parsed.last_review?.decision, "approved");

  const legacy = parseVersionDetail({
    ...body,
    last_review: null,
    reviews: [],
    review_count: 0,
  });
  assert.deepEqual(legacy.reviews, []);
  assert.equal(legacy.review_count, 0);

  for (const invalid of [
    withoutKey(body, "reviews"),
    withoutKey(body, "review_count"),
    { ...body, reviews: "none" },
    { ...body, reviews: Array.from({ length: 101 }, () => newest) },
    { ...body, review_count: -1 },
    { ...body, review_count: 1 },
  ]) {
    assert.throws(
      () => parseVersionDetail(invalid),
      /Respons pengetahuan tidak valid/u,
    );
  }
});

test("listDocuments forwards the exact latest review decision filter", async (t) => {
  t.after(() => {
    globalThis.fetch = originalFetch;
  });
  let requested = "";
  globalThis.fetch = async (input) => {
    requested = new URL(String(input), "http://localhost").search;
    return new Response(
      JSON.stringify({ data: [document], meta: pageMeta }),
      { status: 200, headers: { "content-type": "application/json" } },
    );
  };

  await listDocuments({
    latestVersionStatus: "pending_review",
    latestReviewDecision: "changes_requested",
  });

  const query = new URLSearchParams(requested);
  assert.equal(query.get("latest_version_status"), "pending_review");
  assert.equal(query.get("latest_review_decision"), "changes_requested");
});

test("document detail validates archive shape and latest review", () => {
  const detail = parseDocumentDetail({
    ...document,
    latest_review: {
      decision: "changes_requested",
      notes: "Perbaiki tanggal.",
      reviewer_id: USER_ID,
      reviewer_display_name: "Rina Maulani",
      created_at: "2026-12-12T04:00:00Z",
    },
    latest_extraction_metadata: {
      extractor: "docx-v1",
      extractor_version: "1",
      content_sha256: "a".repeat(64),
      extraction_char_count: 1200,
      extraction_byte_count: 1300,
      warnings: [{ code: "DATE", message: "Tanggal perlu diperiksa." }],
      manual_edited_by: null,
      manual_edited_at: null,
      latest_extraction_transition_reason: null,
      discarded_manual_edit: false,
    },
    archive: null,
  });
  assert.equal(detail.latest_review?.decision, "changes_requested");
  assert.equal(detail.latest_extraction_metadata.warnings.length, 1);
  assert.equal(detail.archive, null);
});

test("intake lookup enforces found/state/result invariants", () => {
  const notFound = parseIntakeLookup({
    data: { found: false, state: null, attempts: 1, result: null },
  });
  assert.equal(notFound.found, false);
  assert.equal(notFound.attempts, 1);

  const completed = parseIntakeLookup({
    data: {
      found: true,
      state: "completed",
      attempts: 2,
      result: { document, version },
    },
  });
  assert.equal(completed.result?.document.id, DOC_ID);

  assert.throws(
    () =>
      parseIntakeLookup({
        data: { found: true, state: null, attempts: 1, result: null },
      }),
    /Respons pengetahuan tidak valid/u,
  );
  assert.throws(
    () =>
      parseIntakeLookup({
        data: {
          found: true,
          state: "completed",
          attempts: 1,
          result: null,
        },
      }),
    /Respons pengetahuan tidak valid/u,
  );
});

test("intake policy uses the approved limits", async (t) => {
  t.after(() => {
    globalThis.fetch = originalFetch;
  });
  stubFetch(
    new Response(
      JSON.stringify({
        data: {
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
        },
        meta: { request_id: "r", trace_id: "t" },
      }),
      { status: 200, headers: { "content-type": "application/json" } },
    ),
  );
  const policy = await getIntakePolicy();
  assert.equal(policy.max_file_bytes, 25_000_000);
  assert.equal(policy.body_read_timeout_ms, 120_000);
  assert.equal(policy.max_upload_attempts, 3);
});

test("FormData upload streams through XHR without a manual Content-Type", async () => {
  const xhr = new FakeXhr();
  xhr.afterSend = () =>
    xhr.respond(201, uploadEnvelope(), { "x-idempotency-replay": "true" });

  const result = await uploadDocument(
    {
      file: new File(["hello"], "policy.txt", { type: "text/plain" }),
      title: "Policy",
      educationUnitId: DOC_ID,
      category: "Admission",
      language: "id",
      versionNotes: "  Catatan versi awal  ",
    },
    {
      idempotencyKey: "logical-upload-1",
      attempt: 1,
      createXhr: () => asXhr(xhr),
    },
  );

  assert.equal(result.replayed, true);
  assert.equal(result.result.document.id, DOC_ID);
  assert.equal(xhr.method, "POST");
  assert.match(new URL(xhr.url, "http://localhost").pathname, /\/knowledge\/documents$/u);
  assert.equal(xhr.headers["Idempotency-Key"], "logical-upload-1");
  assert.equal(xhr.headers["Knowledge-Upload-Attempt"], "1");
  assert.equal(xhr.headers["Accept"], "application/json");
  assert.equal(xhr.headers["Content-Type"], undefined);
  assert.ok(xhr.sentBody instanceof FormData);
  assert.ok((xhr.sentBody as FormData).get("file") instanceof File);
  assert.equal(
    (xhr.sentBody as FormData).get("version_notes"),
    "Catatan versi awal",
  );
});

test("blank version notes are omitted from multipart form data", async () => {
  const xhr = new FakeXhr();
  xhr.afterSend = () => xhr.respond(201, uploadEnvelope());

  await uploadDocument(
    { file: new File(["hello"], "policy.txt"), versionNotes: "   " },
    {
      idempotencyKey: "logical-upload-2",
      attempt: 1,
      createXhr: () => asXhr(xhr),
    },
  );

  assert.equal((xhr.sentBody as FormData).get("version_notes"), null);
});

const uploadInput = {
  file: new File([new Uint8Array(421_888)], "kalender.docx"),
  title: "Policy",
  educationUnitId: DOC_ID,
  category: "Admission",
};

test("upload progress follows real byte events, milestones, and completion", async () => {
  const seen: UploadProgress[] = [];
  const buckets: Array<number | null> = [];
  const xhr = new FakeXhr();
  xhr.afterSend = () => {
    xhr.progress(0, 421_888);
    xhr.progress(270_336, 421_888);
    xhr.progress(421_888, 421_888);
    xhr.respond(201, uploadEnvelope());
  };

  const uploaded = await uploadDocument(uploadInput, {
    idempotencyKey: "logical-upload-1",
    attempt: 1,
    createXhr: () => asXhr(xhr),
    onProgress: (progress) => {
      seen.push(progress);
      buckets.push(uploadAnnouncementBucket(progress));
    },
  });

  assert.deepEqual(
    seen.map((progress) => progress.percent),
    [0, 64, 100],
  );
  assert.equal(seen[1].loaded, 270_336);
  assert.equal(seen[1].total, 421_888);
  assert.deepEqual(buckets, [0, 50, 100]);
  assert.equal(xhr.sends, 1, "one request per upload attempt");
  assert.equal(uploaded.result.document.id, DOC_ID);
});

test("unknown total stays indeterminate instead of guessing a percentage", () => {
  const progress = uploadProgressFromEvent({
    loaded: 1024,
    total: 0,
    lengthComputable: false,
  });
  assert.equal(progress.total, null);
  assert.equal(progress.percent, null);
  assert.equal(progress.lengthComputable, false);
  assert.equal(uploadAnnouncementBucket(progress), null);
});

test("cancel, timeout, and network failure stay ambiguous for lookup", async () => {
  const controller = new AbortController();
  const cancelXhr = new FakeXhr();
  cancelXhr.afterSend = () => controller.abort();
  await assert.rejects(
    uploadDocument(uploadInput, {
      idempotencyKey: "logical-upload-1",
      attempt: 1,
      signal: controller.signal,
      createXhr: () => asXhr(cancelXhr),
    }),
    (error: unknown) => {
      assert.equal((error as Error).name, "AbortError");
      assert.equal(classifyUploadFailure(error).kind, "ambiguous");
      return true;
    },
  );

  const timeoutXhr = new FakeXhr();
  timeoutXhr.afterSend = () => timeoutXhr.ontimeout?.();
  await assert.rejects(
    uploadDocument(uploadInput, {
      idempotencyKey: "logical-upload-1",
      attempt: 1,
      createXhr: () => asXhr(timeoutXhr),
    }),
    (error: unknown) => {
      assert.equal((error as Error).name, "TimeoutError");
      assert.equal(classifyUploadFailure(error).kind, "ambiguous");
      return true;
    },
  );

  const networkXhr = new FakeXhr();
  networkXhr.afterSend = () => networkXhr.onerror?.();
  await assert.rejects(
    uploadDocument(uploadInput, {
      idempotencyKey: "logical-upload-1",
      attempt: 1,
      createXhr: () => asXhr(networkXhr),
    }),
    (error: unknown) => {
      assert.ok(error instanceof TypeError);
      assert.equal(classifyUploadFailure(error).kind, "ambiguous");
      return true;
    },
  );
});

test("upload error responses keep status, code, request id, and headers", async () => {
  const xhr = new FakeXhr();
  xhr.afterSend = () =>
    xhr.respond(
      413,
      {
        error: {
          code: "FILE_TOO_LARGE",
          message: "Berkas terlalu besar.",
          request_id: "req-9",
          details: { max_file_bytes: 25_000_000 },
        },
      },
      { "x-request-id": "req-9" },
    );

  await assert.rejects(
    uploadDocument(uploadInput, {
      idempotencyKey: "logical-upload-1",
      attempt: 1,
      createXhr: () => asXhr(xhr),
    }),
    (error: unknown) => {
      assert.ok(error instanceof ApiError);
      assert.equal(error.status, 413);
      assert.equal(error.code, "FILE_TOO_LARGE");
      assert.equal(error.requestId, "req-9");
      assert.equal(error.headers.get("x-request-id"), "req-9");
      assert.equal(classifyUploadFailure(error).kind, "fatal");
      return true;
    },
  );
});

test("ApiError exposes details and response headers", async (t) => {
  t.after(() => {
    globalThis.fetch = originalFetch;
  });
  stubFetch(
    new Response(
      JSON.stringify({
        error: {
          code: "REVISION_CONFLICT",
          message: "This item changed after it was loaded. Reload and retry.",
          request_id: "req-3",
          details: {
            resource_type: "version",
            current_revision: 4,
            expected_revision: 3,
          },
        },
      }),
      {
        status: 409,
        headers: {
          "content-type": "application/json",
          "x-request-id": "req-3",
        },
      },
    ),
  );

  await assert.rejects(
    apiRequest("/knowledge/documents/x"),
    (error: unknown) => {
      assert.ok(error instanceof ApiError);
      assert.equal(error.status, 409);
      assert.equal(error.code, "REVISION_CONFLICT");
      assert.equal(error.requestId, "req-3");
      assert.equal(error.details?.current_revision, 4);
      assert.equal(error.headers.get("x-request-id"), "req-3");
      return true;
    },
  );
});

test("Content-Disposition filenames prefer RFC 5987 and strip paths/controls", () => {
  assert.equal(
    filenameFromContentDisposition(
      "attachment; filename=\"safe.docx\"; filename*=UTF-8''kalender%20akademik.docx",
    ),
    "kalender akademik.docx",
  );
  assert.equal(
    filenameFromContentDisposition('attachment; filename="../../etc/passwd"'),
    "passwd",
  );
  assert.equal(
    filenameFromContentDisposition(
      'attachment; filename="bad\r\nInjected.docx"',
    ),
    "badInjected.docx",
  );
  assert.equal(
    filenameFromContentDisposition(null, "fallback.bin"),
    "fallback.bin",
  );
});

test("upload recovery performs lookup before retry and stops at three attempts", () => {
  let state = initialUploadRecovery(3);
  assert.equal(state.phase, "idle");
  assert.equal(canRetryUpload(state), false);

  state = uploadRecoveryNext(state, { type: "start" });
  assert.equal(state.attempt, 1);
  assert.equal(state.phase, "uploading");

  state = uploadRecoveryNext(state, { type: "ambiguous" });
  assert.equal(state.phase, "checking");
  // No retry before the lookup completes.
  assert.equal(canRetryUpload(state), false);
  assert.equal(uploadRecoveryNext(state, { type: "start" }), state);

  state = uploadRecoveryNext(state, { type: "lookup_not_found" });
  assert.equal(state.phase, "retry_ready");
  assert.equal(canRetryUpload(state), true);

  state = uploadRecoveryNext(state, { type: "start" });
  assert.equal(state.attempt, 2);
  state = uploadRecoveryNext(state, { type: "ambiguous" });
  state = uploadRecoveryNext(state, { type: "lookup_not_found" });
  assert.equal(state.phase, "retry_ready");

  state = uploadRecoveryNext(state, { type: "start" });
  assert.equal(state.attempt, 3);
  state = uploadRecoveryNext(state, { type: "ambiguous" });
  state = uploadRecoveryNext(state, { type: "lookup_not_found" });
  assert.equal(state.phase, "exhausted");
  assert.equal(canRetryUpload(state), false);
  assert.equal(uploadRecoveryNext(state, { type: "start" }), state);

  const confirmed = uploadRecoveryNext(
    { attempt: 1, phase: "checking", maxAttempts: 3 },
    { type: "lookup_completed" },
  );
  assert.equal(confirmed.phase, "confirmed");
  assert.equal(canRetryUpload(confirmed), false);
});

test("document status and latest-version status remain distinct", () => {
  const base = {
    status: "published" as const,
    has_published_version: true,
  };
  assert.equal(
    documentNeedsAttention({ ...base, latest_version_status: "failed" }),
    true,
  );
  assert.equal(
    documentNeedsAttention({
      ...base,
      latest_version_status: "pending_review",
    }),
    true,
  );
  assert.equal(
    documentNeedsAttention({ ...base, latest_version_status: "processing" }),
    true,
  );
  assert.equal(
    documentNeedsAttention({ ...base, latest_version_status: "published" }),
    false,
  );
  assert.equal(
    documentNeedsAttention({
      status: "archived",
      has_published_version: true,
      latest_version_status: "failed",
    }),
    false,
  );
});

test("permission helpers use existing principal permissions and unit scope", () => {
  assert.equal(hasPermission(["knowledge.read"], "knowledge.read"), true);
  assert.equal(hasPermission(["knowledge.read"], "knowledge.publish"), false);

  assert.deepEqual(
    knowledgeCreateScope([
      {
        role_key: "staff",
        scope_type: "all_units",
        permissions: ["knowledge.create"],
      },
    ]),
    { allUnits: true, unitIds: [], allowed: true },
  );
  assert.deepEqual(
    knowledgeCreateScope([
      {
        role_key: "staff",
        scope_type: "unit",
        education_unit_ids: ["u1"],
        permissions: ["knowledge.create"],
      },
    ]),
    { allUnits: false, unitIds: ["u1"], allowed: true },
  );
  assert.equal(
    knowledgeCreateScope([
      {
        role_key: "staff",
        scope_type: "unit",
        education_unit_ids: ["u1"],
        permissions: ["knowledge.read"],
      },
    ]).allowed,
    false,
  );

  assert.deepEqual(
    creatableKnowledgeUnits(
      [
        {
          role_key: "staff",
          scope_type: "unit",
          education_unit_ids: ["u2"],
          permissions: ["knowledge.create"],
        },
      ],
      [
        { id: "u1", name: "Unit 1" },
        { id: "u2", name: "Unit 2" },
      ],
    ),
    [{ id: "u2", name: "Unit 2" }],
  );

  assert.deepEqual(
    knowledgePermissionScope(
      [
        {
          role_key: "staff",
          scope_type: "selected_units",
          education_unit_ids: ["u1", "u2"],
          permissions: ["knowledge.review", "knowledge.publish"],
        },
      ],
      "knowledge.review",
    ),
    { allUnits: false, unitIds: ["u1", "u2"], allowed: true },
  );
  const unitScopedRoles = [
    {
      role_key: "staff",
      scope_type: "selected_units",
      education_unit_ids: ["u1"],
      permissions: ["knowledge.review", "knowledge.publish"],
    },
    {
      role_key: "staff",
      scope_type: "all_units",
      permissions: ["knowledge.create"],
    },
  ];
  assert.equal(hasKnowledgeUnitPermission(unitScopedRoles, "knowledge.review", "u1"), true);
  assert.equal(hasKnowledgeUnitPermission(unitScopedRoles, "knowledge.review", "u2"), false);
  assert.equal(hasKnowledgeUnitPermission(unitScopedRoles, "knowledge.publish", "u2"), false);
  assert.equal(hasKnowledgeUnitPermission(unitScopedRoles, "knowledge.create", "u2"), true);
  assert.equal(
    hasKnowledgeUnitPermission(
      [
        {
          role_key: "staff",
          scope_type: "unit",
          education_unit_ids: ["u1"],
          permissions: ["knowledge.read"],
        },
      ],
      "knowledge.review",
      "u1",
    ),
    false,
  );
});

test("extraction correction is limited to pending_review and approved", () => {
  for (const status of ["pending_review", "approved"] as const) {
    assert.equal(knowledgeExtractionEditable(status), true, status);
  }
  for (const status of [
    "processing",
    "published",
    "rejected",
    "superseded",
    "archived",
    "failed",
  ] as const) {
    assert.equal(knowledgeExtractionEditable(status), false, status);
  }
});

test("upload fingerprint changes with source or metadata, stable for retry", () => {
  const base = {
    operation: "create_document" as const,
    file: { name: "kalender.docx", size: 120, lastModified: 10, type: "text/plain" },
    title: "Kalender",
    educationUnitId: "u1",
    category: "Kalender",
    language: "id",
    academicYear: "2027/2028",
    validFrom: "2027-07-01",
    validUntil: "2028-06-30",
    versionNotes: "Catatan awal",
  };
  const initial = knowledgeUploadFingerprint(base);
  assert.equal(
    knowledgeUploadFingerprint({ ...base, title: " Kalender " }),
    initial,
  );
  assert.equal(
    knowledgeUploadFingerprint({ ...base, versionNotes: "Catatan awal" }),
    initial,
  );
  assert.notEqual(
    knowledgeUploadFingerprint({
      ...base,
      file: { ...base.file, lastModified: 11 },
    }),
    initial,
  );
  assert.notEqual(
    knowledgeUploadFingerprint({ ...base, versionNotes: "Catatan baru" }),
    initial,
  );
  assert.notEqual(
    knowledgeUploadFingerprint({ ...base, title: "Kalender Baru" }),
    initial,
  );
  const versionBase = {
    operation: "create_version" as const,
    documentId: DOC_ID,
    file: base.file,
    language: "id",
    academicYear: "2027/2028",
    validFrom: "2027-07-01",
    validUntil: "2028-06-30",
    versionNotes: "",
  };
  assert.equal(
    knowledgeUploadFingerprint({ ...versionBase, versionNotes: "   " }),
    knowledgeUploadFingerprint(versionBase),
  );
  assert.notEqual(
    knowledgeUploadFingerprint({ ...versionBase, validFrom: "2027-07-02" }),
    knowledgeUploadFingerprint(versionBase),
  );
});

/* contrast ---------------------------------------------------------------- */

function channel(value: number): number {
  const normalized = value / 255;
  return normalized <= 0.04045
    ? normalized / 12.92
    : ((normalized + 0.055) / 1.055) ** 2.4;
}

function luminance(hex: string): number {
  const value = hex.replace("#", "");
  const red = channel(Number.parseInt(value.slice(0, 2), 16));
  const green = channel(Number.parseInt(value.slice(2, 4), 16));
  const blue = channel(Number.parseInt(value.slice(4, 6), 16));
  return 0.2126 * red + 0.7152 * green + 0.0722 * blue;
}

function contrast(foreground: string, background: string): number {
  const first = luminance(foreground);
  const second = luminance(background);
  const lighter = Math.max(first, second);
  const darker = Math.min(first, second);
  return (lighter + 0.05) / (darker + 0.05);
}

function cssVariable(block: string, name: string): string {
  const match = new RegExp(`--${name}:\\s*(#[0-9a-fA-F]{6})`, "u").exec(block);
  assert.ok(match, `--${name} must be an exact hex token`);
  return match[1].toLowerCase();
}

test("approved low-emphasis tokens keep AA contrast in light and dark", async () => {
  const cssPath = fileURLToPath(
    new URL("../../app/globals.css", import.meta.url),
  );
  const css = await readFile(cssPath, "utf8");
  const mediaIndex = css.indexOf("@media");
  assert.ok(mediaIndex > 0, "dark mode media query must exist");
  const light = css.slice(css.indexOf(":root"), mediaIndex);
  const dark = css.slice(mediaIndex);

  const lightBackground = cssVariable(light, "background");
  const lightMuted = cssVariable(light, "muted-foreground");
  const darkBackground = cssVariable(dark, "background");
  const darkMuted = cssVariable(dark, "muted-foreground");

  assert.equal(lightBackground, "#f9fbf9");
  assert.equal(lightMuted, "#6b756d");
  assert.equal(darkBackground, "#18231d");
  assert.equal(darkMuted, "#9aa9a0");

  const lightRatio = Math.round(contrast(lightMuted, lightBackground) * 100) / 100;
  const darkRatio = Math.round(contrast(darkMuted, darkBackground) * 100) / 100;
  assert.equal(lightRatio >= 4.6, true, `light ratio ${lightRatio}`);
  assert.equal(darkRatio >= 4.6, true, `dark ratio ${darkRatio}`);
  assert.equal(lightRatio, 4.6);
  assert.equal(darkRatio, 6.6);

  assert.equal(/#8a948c/iu.test(css), false);
  assert.equal(/3\.13:?1/u.test(css), false);
});

/* touch targets ------------------------------------------------------------ */

const webRoot = fileURLToPath(new URL("../..", import.meta.url));

test("knowledge actions keep 44px touch targets and visible labels", async () => {
  const files = [
    "features/knowledge/document-list.tsx",
    "features/knowledge/upload-flow.tsx",
    "features/knowledge/document-detail.tsx",
    "features/knowledge/version-workspace.tsx",
    "features/knowledge/version-history.tsx",
    "features/knowledge/queue-view.tsx",
  ];
  for (const file of files) {
    const source = await readFile(`${webRoot}/${file}`, "utf8");
    assert.match(source, /h-11/u, `${file} must use 44px controls`);
    assert.match(source, /min-w-11|size-11/u, `${file} must use 44px width`);
  }
});

test("approved 120-second copy is present and 60-second upload copy is absent", async () => {
  const source = await readFile(
    `${webRoot}/features/knowledge/upload-flow.tsx`,
    "utf8",
  );
  assert.match(source, /uploadTimeoutSeconds/u);
  assert.equal(/60 detik/u.test(source), false);
  assert.equal(/uploadTimeoutSeconds\(policy\)/u.test(source), true);
});

test("all 15 helpers use the exact K6 method, path, and envelope", async (t) => {
  t.after(() => {
    globalThis.fetch = originalFetch;
  });

  const detailBody = {
    ...document,
    latest_review: null,
    latest_extraction_metadata: {
      extractor: "docx-v1",
      extractor_version: "1",
      content_sha256: "a".repeat(64),
      extraction_char_count: 1200,
      extraction_byte_count: 1300,
      warnings: [],
      manual_edited_by: null,
      manual_edited_at: null,
      latest_extraction_transition_reason: null,
      discarded_manual_edit: false,
    },
    archive: null,
  };
  const versionDetailBody = {
    ...version,
    extraction_metadata: {
      extractor: "docx-v1",
      extractor_version: "1",
      content_sha256: "a".repeat(64),
      extraction_char_count: 1200,
      extraction_byte_count: 1300,
      warnings: [],
      manual_edited_by: null,
      manual_edited_at: null,
      latest_extraction_transition_reason: null,
      discarded_manual_edit: false,
    },
    last_review: null,
    reviews: [],
    review_count: 0,
    previous_extraction_sha256: null,
  };
  const policyBody = {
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
  };

  const calls: Array<{ method: string; path: string }> = [];
  globalThis.fetch = async (input, init) => {
    const url = new URL(String(input), "http://localhost");
    const path = url.pathname;
    const method = init?.method ?? "GET";
    calls.push({ method, path });

    const payload = (body: unknown, status = 200) =>
      new Response(JSON.stringify(body), {
        status,
        headers: { "content-type": "application/json" },
      });

    if (path.endsWith("/intake-policy")) {
      return payload({ data: policyBody, meta: { request_id: "r", trace_id: "t" } });
    }
    if (path.includes("/intake-requests/")) {
      return payload({
        data: { found: false, state: null, attempts: 1, result: null },
        meta: { request_id: "r", trace_id: "t" },
      });
    }
    if (path.endsWith("/knowledge/documents") && method === "GET") {
      return payload({ data: [document], meta: pageMeta });
    }
    if (path.endsWith("/knowledge/documents") && method === "POST") {
      return payload(
        {
          data: { document, version },
          meta: { request_id: "r", trace_id: "t" },
        },
        201,
      );
    }
    if (path.endsWith("/archive")) {
      return payload({
        data: {
          document,
          archived_version_ids: [UUID],
          cancelled_job_ids: [],
          archive_reason: "Superseded.",
        },
        meta: { request_id: "r", trace_id: "t" },
      });
    }
    if (path.endsWith("/versions") && method === "GET") {
      return payload({ data: [version], meta: pageMeta });
    }
    if (path.endsWith("/versions") && method === "POST") {
      return payload(
        {
          data: { document, version },
          meta: { request_id: "r", trace_id: "t" },
        },
        201,
      );
    }
    if (path.endsWith("/extraction") && method === "GET") {
      return payload({
        data: {
          version_id: UUID,
          revision: 3,
          content_sha256: "a".repeat(64),
          offset: 0,
          limit: 50_000,
          total_chars: 5,
          text: "hello",
          has_more: false,
          next_offset: null,
        },
        meta: { request_id: "r", trace_id: "t" },
      });
    }
    if (path.endsWith("/extraction") && method === "PUT") {
      return payload({
        data: {
          version,
          previous_sha256: null,
          content_sha256: "a".repeat(64),
          reason: "Corrected.",
        },
        meta: { request_id: "r", trace_id: "t" },
      });
    }
    if (path.endsWith("/review")) {
      return payload({
        data: {
          version,
          review: {
            decision: "approved",
            notes: "",
            reviewer_id: USER_ID,
            reviewer_display_name: "Rina Maulani",
            created_at: "2026-12-12T04:00:00Z",
          },
        },
        meta: { request_id: "r", trace_id: "t" },
      });
    }
    if (path.endsWith("/publish")) {
      return payload({
        data: { version, published_version: null },
        meta: { request_id: "r", trace_id: "t" },
      });
    }
    if (path.endsWith("/reprocess")) {
      return payload(
        {
          data: {
            version,
            discarded_manual_edit: false,
            job: version.latest_job,
          },
          meta: { request_id: "r", trace_id: "t" },
        },
        202,
      );
    }
    if (path.endsWith("/source")) {
      return new Response("bytes", {
        status: 200,
        headers: {
          "content-type": "text/plain",
          "content-disposition": 'attachment; filename="policy.txt"',
        },
      });
    }
    if (path.endsWith(`/versions/${UUID}`)) {
      return payload({
        data: versionDetailBody,
        meta: { request_id: "r", trace_id: "t" },
      });
    }
    if (path.endsWith(`/knowledge/documents/${DOC_ID}`)) {
      return payload({
        data: detailBody,
        meta: { request_id: "r", trace_id: "t" },
      });
    }
    return new Response("not found", { status: 404 });
  };

  const file = new File(["hello"], "policy.txt", { type: "text/plain" });
  const options = {
    idempotencyKey: "key-1",
    attempt: 1,
    createXhr: () => {
      const xhr = new FakeXhr();
      const open = xhr.open.bind(xhr);
      xhr.open = (method: string, url: string) => {
        open(method, url);
        calls.push({
          method,
          path: new URL(url, "http://localhost").pathname,
        });
      };
      xhr.afterSend = () => xhr.respond(201, uploadEnvelope());
      return asXhr(xhr);
    },
  };

  await getIntakePolicy();
  await lookupIntake("key-1", "create_document");
  await listDocuments({ limit: 1 });
  await getDocument(DOC_ID);
  await listVersions(DOC_ID);
  await getVersion(DOC_ID, UUID);
  await getExtraction(DOC_ID, UUID);
  await updateExtraction(DOC_ID, UUID, {
    expected_revision: 3,
    text: "hello",
    reason: "Corrected.",
  });
  await reviewVersion(DOC_ID, UUID, {
    expected_revision: 3,
    decision: "approved",
  });
  await publishVersion(DOC_ID, UUID, { expected_revision: 3 });
  await reprocessVersion(DOC_ID, UUID, 3);
  await downloadSource(DOC_ID, UUID);
  await archiveDocument(DOC_ID, {
    expected_revision: 2,
    reason: "Superseded.",
  });
  await uploadDocument(
    {
      file,
      title: "Policy",
      educationUnitId: DOC_ID,
      category: "Admission",
    },
    options,
  );
  await uploadVersion(DOC_ID, { file }, options);

  const called = calls.map((call) => `${call.method} ${call.path}`);
  const expected = [
    "GET /api/v1/knowledge/intake-policy",
    "GET /api/v1/knowledge/intake-requests/key-1",
    "GET /api/v1/knowledge/documents",
    `GET /api/v1/knowledge/documents/${DOC_ID}`,
    `GET /api/v1/knowledge/documents/${DOC_ID}/versions`,
    `GET /api/v1/knowledge/documents/${DOC_ID}/versions/${UUID}`,
    `GET /api/v1/knowledge/documents/${DOC_ID}/versions/${UUID}/extraction`,
    `PUT /api/v1/knowledge/documents/${DOC_ID}/versions/${UUID}/extraction`,
    `POST /api/v1/knowledge/documents/${DOC_ID}/versions/${UUID}/review`,
    `POST /api/v1/knowledge/documents/${DOC_ID}/versions/${UUID}/publish`,
    `POST /api/v1/knowledge/documents/${DOC_ID}/versions/${UUID}/reprocess`,
    `GET /api/v1/knowledge/documents/${DOC_ID}/versions/${UUID}/source`,
    `POST /api/v1/knowledge/documents/${DOC_ID}/archive`,
    "POST /api/v1/knowledge/documents",
    `POST /api/v1/knowledge/documents/${DOC_ID}/versions`,
  ];
  for (const entry of expected) assert.ok(called.includes(entry), entry);
});
