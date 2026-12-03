import { test } from "node:test";
import assert from "node:assert/strict";
import type { UIMessage, UIMessageChunk } from "ai";
import {
  ActiveExecutionError,
  IdempotencyKeyReusedError,
  NetworkError,
  isRetryableChatError,
} from "./errors.ts";
import { SubmissionTracker } from "./idempotency.ts";
import {
  AlulumChatTransport,
  buildSubmissionBody,
  type StreamMeta,
  type TerminalKind,
} from "./transport.ts";

const userMessage: UIMessage = {
  id: "user-1",
  role: "user",
  parts: [{ type: "text", text: "Halo" }],
};

const sendOptions = {
  trigger: "submit-message" as const,
  chatId: "conv-1",
  messageId: undefined,
  messages: [userMessage],
  abortSignal: undefined,
};

function sse(events: unknown[]): Response {
  const body = events
    .map((event) => `data: ${JSON.stringify(event)}\n\n`)
    .join("");
  return new Response(body, {
    status: 200,
    headers: {
      "content-type": "text/event-stream",
      "X-Run-ID": "run-1",
      "X-Conversation-ID": "conv-1",
      "X-Idempotency-Replay": "true",
    },
  });
}

async function collect(stream: ReadableStream<UIMessageChunk>) {
  const chunks: UIMessageChunk[] = [];
  const reader = stream.getReader();

  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    chunks.push(value);
  }
  return chunks;
}

test("new submission sends Idempotency-Key and the Go message body", async (t) => {
  const originalFetch = globalThis.fetch;
  t.after(() => {
    globalThis.fetch = originalFetch;
  });

  const tracker = new SubmissionTracker();
  const submission = tracker.begin("Halo");
  const captured: {
    input?: RequestInfo | URL;
    init?: RequestInit;
  } = {};

  globalThis.fetch = async (input, init) => {
    captured.input = input;
    captured.init = init;
    return sse([
      { type: "start" },
      {
        type: "data-status",
        id: "status-run-1",
        transient: true,
        data: { message: "Mencari informasi" },
      },
      { type: "text-start", id: "run-1" },
      { type: "text-delta", id: "run-1", delta: "Halo" },
      { type: "text-end", id: "run-1" },
      {
        type: "data-sources",
        id: "sources-run-1",
        data: {
          sources: [{ source_id: "doc-1", document_title: "Panduan" }],
        },
      },
      { type: "finish" },
    ]);
  };

  const meta: StreamMeta[] = [];
  const terminals: Array<[TerminalKind, string?]> = [];
  const transport = new AlulumChatTransport({
    api: "http://api.test/api/v1/conversations/conv-1/messages",
    getSubmission: () => tracker.pending,
    getToken: async () => "dev-token",
    onMeta: (value) => meta.push(value),
    onTerminal: (kind, errorText) => terminals.push([kind, errorText]),
  });

  const chunks = await collect(await transport.sendMessages(sendOptions));

  assert.ok(captured.input);
  const headers = new Headers(captured.init?.headers);
  assert.equal(headers.get("Idempotency-Key"), submission.key);
  assert.equal(headers.get("Authorization"), "Bearer dev-token");
  assert.deepEqual(JSON.parse(String(captured.init?.body)), {
    message: "Halo",
  });
  assert.equal(meta[0]?.runId, "run-1");
  assert.equal(meta[0]?.replayed, true);
  assert.deepEqual(terminals, [["finish", undefined]]);
  assert.ok(chunks.some((chunk) => chunk.type === "text-delta"));
  assert.ok(chunks.some((chunk) => chunk.type === "data-status"));
  assert.ok(chunks.some((chunk) => chunk.type === "data-sources"));
});

test("intentional retry body includes retry_of_run_id", () => {
  const tracker = new SubmissionTracker();
  const submission = tracker.beginIntentionalRetry("Halo", "run-previous");

  assert.deepEqual(buildSubmissionBody([userMessage], submission), {
    message: "Halo",
    retry_of_run_id: "run-previous",
  });
});

test("ACTIVE_EXECUTION rejects with the supplied X-Run-ID", async (t) => {
  const originalFetch = globalThis.fetch;
  t.after(() => {
    globalThis.fetch = originalFetch;
  });

  const tracker = new SubmissionTracker();
  tracker.begin("Halo");
  globalThis.fetch = async () =>
    new Response(
      JSON.stringify({
        error: {
          code: "ACTIVE_EXECUTION",
          message: "Active execution.",
          request_id: "req-1",
          details: { run_id: "run-body", status: "running" },
        },
      }),
      {
        status: 409,
        headers: {
          "content-type": "application/json",
          "X-Run-ID": "run-header",
          "X-Run-Status": "running",
          "X-Idempotency-Replay": "true",
        },
      },
    );

  const transport = new AlulumChatTransport({
    api: "http://api.test/api/v1/conversations/conv-1/messages",
    getSubmission: () => tracker.pending,
    getToken: async () => null,
  });

  await assert.rejects(transport.sendMessages(sendOptions), (error: unknown) => {
    assert.ok(error instanceof ActiveExecutionError);
    assert.equal(error.runId, "run-header");
    assert.equal(error.runStatus, "running");
    return true;
  });
});

test("IDEMPOTENCY_KEY_REUSED surfaces a safe non-retryable error", async (t) => {
  const originalFetch = globalThis.fetch;
  t.after(() => {
    globalThis.fetch = originalFetch;
  });

  const tracker = new SubmissionTracker();
  tracker.begin("Halo");
  globalThis.fetch = async () =>
    new Response(
      JSON.stringify({
        error: {
          code: "IDEMPOTENCY_KEY_REUSED",
          message: "Reused key.",
          request_id: "req-2",
        },
      }),
      { status: 409, headers: { "content-type": "application/json" } },
    );

  const transport = new AlulumChatTransport({
    api: "http://api.test/api/v1/conversations/conv-1/messages",
    getSubmission: () => tracker.pending,
    getToken: async () => null,
  });

  await assert.rejects(transport.sendMessages(sendOptions), (error: unknown) => {
    assert.ok(error instanceof IdempotencyKeyReusedError);
    assert.equal(isRetryableChatError(error), false);
    return true;
  });
});

test("failed replay keeps partial text and reports the terminal error", async (t) => {
  const originalFetch = globalThis.fetch;
  t.after(() => {
    globalThis.fetch = originalFetch;
  });

  const tracker = new SubmissionTracker();
  tracker.begin("Halo");
  globalThis.fetch = async () =>
    sse([
      { type: "start" },
      { type: "text-start", id: "run-1" },
      { type: "text-delta", id: "run-1", delta: "Sebagian" },
      { type: "error", errorText: "The assistant request was cancelled." },
    ]);

  const terminals: Array<[TerminalKind, string?]> = [];
  const transport = new AlulumChatTransport({
    api: "http://api.test/api/v1/conversations/conv-1/messages",
    getSubmission: () => tracker.pending,
    getToken: async () => null,
    onTerminal: (kind, errorText) => terminals.push([kind, errorText]),
  });

  const chunks = await collect(await transport.sendMessages(sendOptions));

  assert.ok(
    chunks.some(
      (chunk) => chunk.type === "text-delta" && chunk.delta === "Sebagian",
    ),
  );
  assert.deepEqual(terminals, [
    ["error", "The assistant request was cancelled."],
  ]);
});

test("transport network failures are retryable", async (t) => {
  const originalFetch = globalThis.fetch;
  t.after(() => {
    globalThis.fetch = originalFetch;
  });

  const tracker = new SubmissionTracker();
  tracker.begin("Halo");
  globalThis.fetch = async () => {
    throw new TypeError("fetch failed");
  };

  const transport = new AlulumChatTransport({
    api: "http://api.test/api/v1/conversations/conv-1/messages",
    getSubmission: () => tracker.pending,
    getToken: async () => null,
  });

  await assert.rejects(transport.sendMessages(sendOptions), (error: unknown) => {
    assert.ok(error instanceof NetworkError);
    assert.equal(isRetryableChatError(error), true);
    return true;
  });
});
