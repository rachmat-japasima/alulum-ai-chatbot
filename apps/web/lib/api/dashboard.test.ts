import assert from "node:assert/strict";
import { test } from "node:test";
import { loadDashboardSections } from "./dashboard.ts";

test("Ringkasan starts all permitted section loads concurrently", async () => {
  const started: string[] = [];
  let resolveMonitoring: (value: unknown) => void = () => {};
  let rejectKnowledge: (error: unknown) => void = () => {};
  const promise = loadDashboardSections({
    monitoring: () => {
      started.push("monitoring");
      return new Promise((resolve) => {
        resolveMonitoring = resolve;
      });
    },
    conversations: () => {
      started.push("conversations");
      return Promise.resolve("conversations-value");
    },
    knowledge: () => {
      started.push("knowledge");
      return new Promise((_resolve, reject) => {
        rejectKnowledge = reject;
      });
    },
  });
  await Promise.resolve();
  assert.deepEqual(started, ["monitoring", "conversations", "knowledge"]);
  resolveMonitoring("monitoring-value");
  rejectKnowledge(new Error("knowledge down"));
  const outcomes = await promise;
  assert.deepEqual(outcomes.monitoring, {
    status: "ok",
    value: "monitoring-value",
  });
  assert.deepEqual(outcomes.conversations, {
    status: "ok",
    value: "conversations-value",
  });
  assert.equal(outcomes.knowledge?.status, "error");
  assert.match(
    outcomes.knowledge?.status === "error"
      ? String((outcomes.knowledge.error as Error).message)
      : "",
    /knowledge down/u,
  );
});

test("Ringkasan skips sections without permission and isolates all failures", async () => {
  const called: string[] = [];
  const outcomes = await loadDashboardSections({
    monitoring: () => {
      called.push("monitoring");
      return Promise.reject(new Error("monitoring down"));
    },
    knowledge: () => {
      called.push("knowledge");
      return Promise.reject(new Error("knowledge down"));
    },
  });
  assert.deepEqual(called, ["monitoring", "knowledge"]);
  assert.equal(outcomes.conversations, undefined);
  assert.equal(outcomes.monitoring?.status, "error");
  assert.equal(outcomes.knowledge?.status, "error");
});
