import assert from "node:assert/strict";
import { test } from "node:test";
import { ConversationApiError } from "./conversations.ts";
import { fetchUpstreamJson } from "./upstream.ts";

const originalFetch = globalThis.fetch;

test("upstream abort maps to the safe unavailable state", async (t) => {
  t.after(() => {
    globalThis.fetch = originalFetch;
  });
  globalThis.fetch = ((_input: unknown, init?: RequestInit) =>
    new Promise((_resolve, reject) => {
      // A real timer keeps the event loop alive while the unref'd
      // AbortSignal.timeout timer fires.
      const hold = setTimeout(() => undefined, 100);
      init?.signal?.addEventListener("abort", () => {
        clearTimeout(hold);
        reject(new DOMException("The operation was aborted.", "TimeoutError"));
      });
    })) as typeof fetch;

  await assert.rejects(
    fetchUpstreamJson(
      new URL("http://go.test/api/v1/conversations"),
      "token",
      5,
    ),
    (error: unknown) =>
      error instanceof ConversationApiError &&
      error.status === 503 &&
      error.code === "API_UNAVAILABLE",
  );
});

test("upstream network failure maps to the safe unavailable state", async (t) => {
  t.after(() => {
    globalThis.fetch = originalFetch;
  });
  globalThis.fetch = (async () => {
    throw new TypeError("fetch failed");
  }) as typeof fetch;

  await assert.rejects(
    fetchUpstreamJson(new URL("http://go.test/api/v1/conversations"), "token"),
    (error: unknown) =>
      error instanceof ConversationApiError &&
      error.status === 503 &&
      error.code === "API_UNAVAILABLE",
  );
});

test("upstream error envelope keeps status and code", async (t) => {
  t.after(() => {
    globalThis.fetch = originalFetch;
  });
  globalThis.fetch = (async () =>
    new Response(
      JSON.stringify({ error: { code: "CONVERSATIONS_UNAVAILABLE" } }),
      { status: 503, headers: { "content-type": "application/json" } },
    )) as typeof fetch;

  await assert.rejects(
    fetchUpstreamJson(new URL("http://go.test/api/v1/conversations"), "token"),
    (error: unknown) =>
      error instanceof ConversationApiError &&
      error.status === 503 &&
      error.code === "CONVERSATIONS_UNAVAILABLE",
  );
});
