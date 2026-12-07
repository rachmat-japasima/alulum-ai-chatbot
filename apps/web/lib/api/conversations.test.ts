import assert from "node:assert/strict";
import { test } from "node:test";
import { ApiError } from "./client.ts";
import {
  ConversationApiError,
  conversationApiError,
  conversationCreateErrorMessage,
  conversationLoadErrorMessage,
  conversationStatusLabel,
  conversationStatusVariant,
  createConversation,
  formatDateTime,
  paginationRange,
  paginationSummary,
  parseConversationDetail,
  parseConversationPage,
  parseConversationPageNumber,
} from "./conversations.ts";

const originalFetch = globalThis.fetch;

const conversation = {
  id: "0f3b1c2d-4e5f-4a6b-8c9d-0e1f2a3b4c5d",
  owner_user_id: "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5e",
  education_unit_id: "2b3c4d5e-6f7a-4b8c-9d0e-1f2a3b4c5d6e",
  title: "Pendaftaran PPDB",
  status: "active" as const,
  created_at: "2026-12-03T02:15:00Z",
  updated_at: "2026-12-03T02:15:00Z",
};

function stubFetch(
  response: Response,
  capture?: (url: string, init?: RequestInit) => void,
) {
  globalThis.fetch = (async (
    input: string | URL | Request,
    init?: RequestInit,
  ) => {
    capture?.(String(input), init);
    return response;
  }) as typeof fetch;
}

test("parseConversationPage reads the list envelope and pagination", () => {
  const page = parseConversationPage({
    data: [conversation],
    meta: { pagination: { limit: 20, offset: 0, total: 21 } },
  });

  assert.equal(page.conversations.length, 1);
  assert.equal(page.conversations[0].title, "Pendaftaran PPDB");
  assert.deepEqual(page.pagination, { limit: 20, offset: 0, total: 21 });
});

test("parseConversationPage accepts an empty list", () => {
  const page = parseConversationPage({
    data: [],
    meta: { pagination: { limit: 20, offset: 0, total: 0 } },
  });

  assert.deepEqual(page.conversations, []);
  assert.deepEqual(paginationRange(page.pagination), {
    start: 0,
    end: 0,
    total: 0,
  });
});

test("parseConversationDetail reads the detail envelope", () => {
  const detail = parseConversationDetail({ data: conversation });

  assert.equal(detail.id, conversation.id);
  assert.equal(detail.education_unit_id, conversation.education_unit_id);
  assert.equal(detail.status, "active");
});

test("parseConversationPage rejects a malformed envelope", () => {
  assert.throws(
    () => parseConversationPage({ data: null }),
    (error: unknown) =>
      error instanceof ConversationApiError &&
      error.code === "INVALID_RESPONSE",
  );
});

test("conversationApiError carries status and code for 403, 404 and 503", () => {
  const forbidden = conversationApiError(403, {
    error: { code: "FORBIDDEN", message: "denied" },
  });
  assert.equal(forbidden.status, 403);
  assert.equal(forbidden.code, "FORBIDDEN");

  const missing = conversationApiError(404, {
    error: { code: "CONVERSATION_NOT_FOUND" },
  });
  assert.equal(missing.status, 404);
  assert.equal(missing.code, "CONVERSATION_NOT_FOUND");

  const unavailable = conversationApiError(503, {
    error: { code: "CONVERSATIONS_UNAVAILABLE" },
  });
  assert.equal(unavailable.status, 503);
  assert.equal(unavailable.code, "CONVERSATIONS_UNAVAILABLE");

  assert.equal(conversationApiError(503, null).code, "API_UNAVAILABLE");
  assert.equal(
    conversationApiError(401, "plain text").code,
    "UNAUTHENTICATED",
  );
});

test("conversationLoadErrorMessage maps 403, 404 and 503", () => {
  assert.match(
    conversationLoadErrorMessage(
      new ConversationApiError("denied", 403, "FORBIDDEN"),
    ),
    /izin/i,
  );
  assert.match(
    conversationLoadErrorMessage(
      new ConversationApiError("missing", 404, "CONVERSATION_NOT_FOUND"),
    ),
    /tidak ditemukan/i,
  );
  assert.match(
    conversationLoadErrorMessage(
      new ConversationApiError("down", 503, "API_UNAVAILABLE"),
    ),
    /tidak tersedia/i,
  );
  assert.match(
    conversationLoadErrorMessage(new Error("boom")),
    /tidak dapat dimuat/i,
  );
});

test("createConversation posts the unit and title and parses the response", async (t) => {
  t.after(() => {
    globalThis.fetch = originalFetch;
  });
  let captured: { url: string; init?: RequestInit } | undefined;
  stubFetch(
    Response.json({ data: conversation }, { status: 201 }),
    (url, init) => {
      captured = { url, init };
    },
  );

  const created = await createConversation({
    education_unit_id: conversation.education_unit_id,
    title: "Pendaftaran PPDB",
  });

  assert.equal(captured?.url, "/api/v1/conversations");
  assert.equal(captured?.init?.method, "POST");
  assert.equal(
    captured?.init?.body,
    JSON.stringify({
      education_unit_id: conversation.education_unit_id,
      title: "Pendaftaran PPDB",
    }),
  );
  assert.equal(created.id, conversation.id);
});

test("createConversation surfaces a 403 and maps safe messages", async (t) => {
  t.after(() => {
    globalThis.fetch = originalFetch;
  });
  stubFetch(
    Response.json(
      { error: { code: "FORBIDDEN", message: "denied" } },
      { status: 403 },
    ),
  );

  await assert.rejects(
    createConversation({ education_unit_id: conversation.education_unit_id }),
    (error: unknown) => error instanceof ApiError && error.status === 403,
  );

  assert.match(
    conversationCreateErrorMessage(new ApiError("denied", 403, "FORBIDDEN")),
    /izin/i,
  );
  assert.match(
    conversationCreateErrorMessage(
      new ApiError("down", 503, "CONVERSATIONS_UNAVAILABLE"),
    ),
    /tidak tersedia/i,
  );
  assert.match(
    conversationCreateErrorMessage(new ApiError("unauth", 401)),
    /Masuk kembali/i,
  );
});

test("status labels and variants map the three Go statuses", () => {
  assert.equal(conversationStatusLabel("active"), "Aktif");
  assert.equal(conversationStatusLabel("closed"), "Selesai");
  assert.equal(conversationStatusLabel("archived"), "Diarsipkan");

  assert.equal(conversationStatusVariant("active"), "success");
  assert.equal(conversationStatusVariant("closed"), "secondary");
  assert.equal(conversationStatusVariant("archived"), "outline");
});

test("parseConversationPageNumber clamps invalid pages to 1", () => {
  assert.equal(parseConversationPageNumber(undefined), 1);
  assert.equal(parseConversationPageNumber("-2"), 1);
  assert.equal(parseConversationPageNumber("0"), 1);
  assert.equal(parseConversationPageNumber("abc"), 1);
  assert.equal(parseConversationPageNumber("3"), 3);
});

test("paginationRange describes the visible window", () => {
  assert.deepEqual(paginationRange({ limit: 20, offset: 0, total: 42 }), {
    start: 1,
    end: 20,
    total: 42,
  });
  assert.deepEqual(paginationRange({ limit: 20, offset: 20, total: 42 }), {
    start: 21,
    end: 40,
    total: 42,
  });
  assert.deepEqual(paginationRange({ limit: 20, offset: 40, total: 42 }), {
    start: 41,
    end: 42,
    total: 42,
  });
});

test("paginationRange is empty when the requested page starts past the end", () => {
  assert.deepEqual(paginationRange({ limit: 20, offset: 40, total: 40 }), {
    start: 0,
    end: 0,
    total: 40,
  });
  assert.deepEqual(paginationRange({ limit: 20, offset: 60, total: 40 }), {
    start: 0,
    end: 0,
    total: 40,
  });
});

test("paginationSummary never prints an inverted range on a past-the-end page", () => {
  const emptyRange = paginationRange({ limit: 20, offset: 60, total: 40 });

  assert.equal(paginationSummary(emptyRange, true), "Halaman ini kosong");
  assert.equal(
    paginationSummary({ start: 21, end: 40, total: 40 }, false),
    "Menampilkan 21–40 dari 40 percakapan",
  );
  assert.equal(
    paginationSummary({ start: 0, end: 0, total: 0 }, false),
    "Tidak ada percakapan",
  );
});

test("formatDateTime formats ISO timestamps in Jakarta time", () => {
  const formatted = formatDateTime("2026-12-03T02:15:00Z");

  assert.match(formatted, /2026/);
  assert.doesNotMatch(formatted, /T/);
  assert.equal(formatDateTime("not-a-date"), "—");
});
