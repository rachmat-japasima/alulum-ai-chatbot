import { test } from "node:test";
import assert from "node:assert/strict";
import { apiFetch, ApiError } from "./client.ts";

const originalFetch = globalThis.fetch;

function stubFetch(response: Response) {
  globalThis.fetch = async () => response;
}

test("apiFetch parses successful JSON responses", async (t) => {
  t.after(() => {
    globalThis.fetch = originalFetch;
  });
  stubFetch(
    new Response(JSON.stringify({ id: "conversation-1" }), {
      status: 200,
      headers: { "content-type": "application/json" },
    }),
  );

  const result = await apiFetch<{ id: string }>("/conversations");

  assert.equal(result.id, "conversation-1");
});

test("apiFetch returns undefined for 204 responses", async (t) => {
  t.after(() => {
    globalThis.fetch = originalFetch;
  });
  stubFetch(new Response(null, { status: 204 }));

  const result = await apiFetch<void>("/conversations/1");

  assert.equal(result, undefined);
});

test("apiFetch maps the documented error envelope to ApiError", async (t) => {
  t.after(() => {
    globalThis.fetch = originalFetch;
  });
  stubFetch(
    new Response(
      JSON.stringify({
        error: {
          code: "FORBIDDEN",
          message: "Anda tidak memiliki izin",
          request_id: "req-123",
        },
      }),
      { status: 403, headers: { "content-type": "application/json" } },
    ),
  );

  await assert.rejects(apiFetch("/conversations"), (error: unknown) => {
    assert.ok(error instanceof ApiError);
    assert.equal(error.status, 403);
    assert.equal(error.code, "FORBIDDEN");
    assert.equal(error.requestId, "req-123");
    return true;
  });
});

test("apiFetch tolerates non-JSON error responses", async (t) => {
  t.after(() => {
    globalThis.fetch = originalFetch;
  });
  stubFetch(new Response("upstream unavailable", { status: 502 }));

  await assert.rejects(apiFetch("/conversations"), (error: unknown) => {
    assert.ok(error instanceof ApiError);
    assert.equal(error.status, 502);
    assert.equal(error.code, "UNKNOWN");
    return true;
  });
});
