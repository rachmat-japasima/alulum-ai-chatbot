import { test } from "node:test";
import assert from "node:assert/strict";
import {
  RECOVERY_MAX_AGE_MS,
  RecoveryTimeoutError,
  clearRecovery,
  pollExecution,
  readRecovery,
  recoverSubmission,
  saveRecovery,
  type StorageLike,
} from "./recovery.ts";
import type { ExecutionState } from "./history.ts";

function execution(
  status: ExecutionState["status"],
  overrides: Partial<ExecutionState> = {},
): ExecutionState {
  return {
    id: "run-1",
    conversation_id: "conv-1",
    education_unit_id: "unit-1",
    status,
    created_at: "2026-12-03T04:00:00.000Z",
    ...overrides,
  };
}

function memoryStorage(): StorageLike & { values: Map<string, string> } {
  const values = new Map<string, string>();
  return {
    values,
    getItem: (key) => values.get(key) ?? null,
    setItem: (key, value) => {
      values.set(key, value);
    },
    removeItem: (key) => {
      values.delete(key);
    },
  };
}

test("ACTIVE_EXECUTION recovery polls the supplied run ID and refreshes history", async () => {
  const runIds: string[] = [];
  let calls = 0;

  const result = await recoverSubmission({
    runId: "run-42",
    conversationId: "conv-1",
    fetchExecution: async (runId) => {
      runIds.push(runId);
      calls += 1;
      return execution(calls === 1 ? "running" : "completed", { id: runId });
    },
    fetchHistory: async () => [
      { id: "m1", role: "user", parts: [{ type: "text", text: "Halo" }] },
    ],
    sleep: async () => {},
    now: (() => {
      let value = 0;
      return () => {
        value += 500;
        return value;
      };
    })(),
    intervalMs: 500,
    timeoutMs: 10_000,
  });

  assert.deepEqual(runIds, ["run-42", "run-42"]);
  assert.equal(result.execution.status, "completed");
  assert.equal(result.messages.length, 1);
});

test("polling is bounded by the timeout", async () => {
  await assert.rejects(
    pollExecution({
      runId: "run-1",
      fetchExecution: async () => execution("running"),
      sleep: async () => {},
      now: () => 0,
      intervalMs: 500,
      timeoutMs: 1_000,
    }),
    (error: unknown) => error instanceof RecoveryTimeoutError,
  );
});

test("polling aborts cleanly", async () => {
  const controller = new AbortController();
  controller.abort();

  await assert.rejects(
    pollExecution({
      runId: "run-1",
      fetchExecution: async () => execution("running"),
      signal: controller.signal,
    }),
    (error: unknown) =>
      error instanceof Error && error.name === "AbortError",
  );
});

test("recovery storage keeps only run identity and expires", () => {
  const storage = memoryStorage();
  const now = Date.UTC(2026, 11, 3, 4, 0, 0);

  saveRecovery(storage, "conv-1", "run-1", now);
  assert.deepEqual(readRecovery(storage, "conv-1", now + 1_000), {
    runId: "run-1",
    conversationId: "conv-1",
    savedAt: now,
  });
  assert.equal(
    JSON.stringify([...storage.values.values()]).includes("Halo"),
    false,
  );

  assert.equal(
    readRecovery(storage, "conv-1", now + RECOVERY_MAX_AGE_MS + 1),
    null,
  );
  assert.equal(storage.values.size, 0);

  saveRecovery(storage, "conv-1", "run-2", now);
  clearRecovery(storage, "conv-1");
  assert.equal(readRecovery(storage, "conv-1", now), null);
});
