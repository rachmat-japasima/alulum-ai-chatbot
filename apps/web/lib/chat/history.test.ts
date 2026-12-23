import { test } from "node:test";
import assert from "node:assert/strict";
import {
  HistorySyncGuard,
  executionErrorMessage,
  historyToUIMessages,
  isTerminalExecution,
  latestHistoryOffset,
  reconcileHistory,
  type HistoryMessage,
} from "./history.ts";

function message(
  overrides: Partial<HistoryMessage> & Pick<HistoryMessage, "id" | "direction">,
): HistoryMessage {
  return {
    conversation_id: "conv-1",
    sender_type: overrides.direction === "inbound" ? "contact" : "agent",
    content_type: "text",
    content: "Isi pesan",
    status: "completed",
    metadata: {},
    created_at: "2026-12-03T04:00:00.000Z",
    ...overrides,
  };
}

test("maps persisted inbound and outbound messages, skipping internal", () => {
  const mapped = historyToUIMessages([
    message({ id: "user-1", direction: "inbound" }),
    message({ id: "internal-1", direction: "internal" }),
    message({ id: "assistant-1", direction: "outbound" }),
  ]);

  assert.deepEqual(
    mapped.map((item) => [item.id, item.role]),
    [
      ["user-1", "user"],
      ["assistant-1", "assistant"],
    ],
  );
});

test("persisted evidence becomes a data-sources part", () => {
  const [mapped] = historyToUIMessages([
    message({
      id: "assistant-1",
      direction: "outbound",
      metadata: {
        evidence: [
          {
            source_id: "doc-1",
            document_title: "Panduan PPDB",
            reference: "https://example.test/ppdb",
          },
        ],
      },
    }),
  ]);

  const sources = mapped.parts.find((part) => part.type === "data-sources");
  assert.ok(sources);
  assert.equal(sources.data.sources[0].source_id, "doc-1");
});

test("failed replay keeps persisted partial content", () => {
  const [mapped] = historyToUIMessages([
    message({
      id: "assistant-partial",
      direction: "outbound",
      status: "failed",
      content: "Jawaban sebagian",
    }),
  ]);

  assert.equal(mapped.parts[0].type, "text");
  assert.equal(
    mapped.parts[0].type === "text" ? mapped.parts[0].text : null,
    "Jawaban sebagian",
  );
});

test("reconcileHistory keeps only persisted identities, preventing duplication", () => {
  const streamedId = "streamed-assistant";
  const persisted = historyToUIMessages([
    message({ id: "user-1", direction: "inbound" }),
    message({
      id: "assistant-1",
      direction: "outbound",
      content: "Jawaban sama",
    }),
  ]);

  const reconciled = reconcileHistory(persisted);

  assert.deepEqual(
    reconciled.map((item) => item.id),
    ["user-1", "assistant-1"],
  );
  assert.equal(
    reconciled.some((item) => item.id === streamedId),
    false,
  );
  assert.equal(
    reconciled.filter((item) =>
      item.parts.some(
        (part) => part.type === "text" && part.text === "Jawaban sama",
      ),
    ).length,
    1,
  );
});

test("history refresh loads the newest page for long conversations", () => {
  assert.equal(latestHistoryOffset(0), 0);
  assert.equal(latestHistoryOffset(100), 0);
  assert.equal(latestHistoryOffset(150), 50);
  assert.equal(latestHistoryOffset(250), 150);
});

test("history refresh guard rejects a stale refresh after a new submission", () => {
  const guard = new HistorySyncGuard();
  const refresh = guard.begin();

  guard.invalidate();

  assert.equal(guard.isCurrent(refresh), false);
  assert.equal(guard.isCurrent(guard.begin()), true);
});

test("terminal execution states and safe messages", () => {
  assert.equal(isTerminalExecution("completed"), true);
  assert.equal(isTerminalExecution("failed"), true);
  assert.equal(isTerminalExecution("cancelled"), true);
  assert.equal(isTerminalExecution("timed_out"), true);
  assert.equal(isTerminalExecution("running"), false);

  assert.equal(executionErrorMessage({ status: "completed" }), null);
  assert.match(
    executionErrorMessage({ status: "cancelled" }) ?? "",
    /dibatalkan/,
  );
  assert.match(
    executionErrorMessage({ status: "timed_out" }) ?? "",
    /batas waktu/,
  );
  assert.match(
    executionErrorMessage({ status: "failed", error_code: "RUN_FAILED" }) ?? "",
    /gagal/,
  );
});


test("owner history marks admin replies as staff instead of assistant", () => {
  const [mapped] = historyToUIMessages([
    message({
      id: "staff-1",
      direction: "outbound",
      sender_type: "admin",
      sender_user_id: "user-1",
      sender_user: { id: "user-1", display_name: "Staff Unit A" },
      content: "Balasan staf",
    }),
  ]);
  assert.ok(mapped);
  assert.equal(mapped.role, "assistant");
  const staff = mapped.parts.find((part) => part.type === "data-staff");
  assert.ok(staff);
  assert.equal(staff.data.sender_name, "Staff Unit A");
  assert.equal(staff.data.sender_user_id, "user-1");
});
