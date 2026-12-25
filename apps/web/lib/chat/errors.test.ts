import { test } from "node:test";
import assert from "node:assert/strict";
import {
  ActiveExecutionError,
  IdempotencyKeyReusedError,
  NetworkError,
  isRetryableChatError,
  safeChatErrorMessage,
  toChatError,
} from "./errors.ts";

function jsonResponse(
  status: number,
  body: unknown,
  headers: Record<string, string> = {},
): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json", ...headers },
  });
}

test("ACTIVE_EXECUTION carries X-Run-ID and status for recovery", async () => {
  const error = await toChatError(
    jsonResponse(
      409,
      {
        error: {
          code: "ACTIVE_EXECUTION",
          message: "The original execution is still in progress.",
          request_id: "req-1",
        },
      },
      {
        "X-Run-ID": "run-123",
        "X-Run-Status": "running",
        "X-Conversation-ID": "conv-123",
        "X-Idempotency-Replay": "true",
      },
    ),
  );

  assert.ok(error instanceof ActiveExecutionError);
  assert.equal(error.runId, "run-123");
  assert.equal(error.runStatus, "running");
  assert.equal(error.conversationId, "conv-123");
  assert.equal(error.replayed, true);
  assert.equal(isRetryableChatError(error), false);
});

test("ACTIVE_EXECUTION falls back to error details when headers are absent", async () => {
  const error = await toChatError(
    jsonResponse(409, {
      error: {
        code: "ACTIVE_EXECUTION",
        message: "Active execution.",
        request_id: "req-1",
        details: {
          run_id: "run-456",
          status: "queued",
          conversation_id: "conv-456",
        },
      },
    }),
  );

  assert.ok(error instanceof ActiveExecutionError);
  assert.equal(error.runId, "run-456");
  assert.equal(error.runStatus, "queued");
  assert.equal(error.conversationId, "conv-456");
});

test("ACTIVE_EXECUTION prefers response headers over error details", async () => {
  const error = await toChatError(
    jsonResponse(
      409,
      {
        error: {
          code: "ACTIVE_EXECUTION",
          message: "Active execution.",
          request_id: "req-1",
          details: {
            run_id: "run-from-body",
            status: "queued",
            conversation_id: "conv-from-body",
          },
        },
      },
      {
        "X-Run-ID": "run-from-header",
        "X-Run-Status": "running",
        "X-Conversation-ID": "conv-from-header",
        "X-Idempotency-Replay": "true",
      },
    ),
  );

  assert.ok(error instanceof ActiveExecutionError);
  assert.equal(error.runId, "run-from-header");
  assert.equal(error.runStatus, "running");
  assert.equal(error.conversationId, "conv-from-header");
  assert.equal(error.replayed, true);
});

test("ACTIVE_EXECUTION without a run identity falls back to a recoverable error", async () => {
  const error = await toChatError(
    jsonResponse(409, {
      error: {
        code: "ACTIVE_EXECUTION",
        message: "Active execution.",
        request_id: "req-1",
      },
    }),
  );

  assert.ok(error instanceof ActiveExecutionError);
  assert.equal(error.runId, undefined);
  assert.match(safeChatErrorMessage(error), /Muat ulang/);
});

test("IDEMPOTENCY_KEY_REUSED is a safe non-retryable error", async () => {
  const error = await toChatError(
    jsonResponse(409, {
      error: {
        code: "IDEMPOTENCY_KEY_REUSED",
        message: "This idempotency key was already used for a different request.",
        request_id: "req-2",
      },
    }),
  );

  assert.ok(error instanceof IdempotencyKeyReusedError);
  assert.equal(isRetryableChatError(error), false);
  assert.match(safeChatErrorMessage(error), /Muat ulang percakapan/);
  assert.doesNotMatch(safeChatErrorMessage(error), /different request/);
});

test("network and 5xx failures are retryable, 4xx are not", async () => {
  assert.equal(isRetryableChatError(new NetworkError()), true);

  const serverError = await toChatError(jsonResponse(503, {}));
  assert.equal(isRetryableChatError(serverError), true);

  const clientError = await toChatError(
    jsonResponse(400, { error: { code: "INVALID_REQUEST" } }),
  );
  assert.equal(isRetryableChatError(clientError), false);
});


test("HANDLING_MODE_CONFLICT is a safe non-retryable conflict", async () => {
  const error = await toChatError(
    jsonResponse(409, {
      error: {
        code: "HANDLING_MODE_CONFLICT",
        message: "The conversation is in human handling mode.",
        request_id: "req-3",
      },
    }),
  );
  assert.equal(isRetryableChatError(error), false);
  assert.match(safeChatErrorMessage(error), /Mode manusia aktif/);
});
