import { test } from "node:test";
import assert from "node:assert/strict";
import {
  SubmissionTracker,
  createIdempotencyKey,
  isValidIdempotencyKey,
} from "./idempotency.ts";

const KEY_PATTERN = /^[A-Za-z0-9._:-]{1,128}$/;

test("new submission creates a valid idempotency key", () => {
  const tracker = new SubmissionTracker();
  const submission = tracker.begin("Halo");

  assert.match(submission.key, KEY_PATTERN);
  assert.equal(isValidIdempotencyKey(submission.key), true);
  assert.equal(submission.state, "pending");
});

test("network retry reuses the same key", () => {
  const tracker = new SubmissionTracker();
  const first = tracker.begin("Halo");
  tracker.markNetworkError();

  const retry = tracker.begin("Halo");

  assert.equal(retry.key, first.key);
});

test("new logical message gets a different key", () => {
  const tracker = new SubmissionTracker();
  const first = tracker.begin("Halo");
  tracker.markRunId("run-previous");
  tracker.markCompleted();

  const second = tracker.begin("Halo");

  assert.notEqual(second.key, first.key);
  assert.equal(second.runId, undefined);
});

test("intentional retry references the current submission run, not a stale one", () => {
  const tracker = new SubmissionTracker();
  tracker.begin("Halo");
  tracker.markRunId("run-current");
  tracker.markTerminalError();
  const runId = tracker.pending?.runId;

  const retry = tracker.beginIntentionalRetry("Halo", runId);

  assert.equal(retry.retryOfRunId, "run-current");
  assert.equal(retry.runId, undefined);
});

test("intentional retry gets a new key and retry reference", () => {
  const tracker = new SubmissionTracker();
  const first = tracker.begin("Halo");
  tracker.markTerminalError();

  const retry = tracker.beginIntentionalRetry("Halo", "run-7");

  assert.notEqual(retry.key, first.key);
  assert.equal(retry.retryOfRunId, "run-7");
  assert.equal(retry.state, "pending");
});

test("generated keys stay unique and within the contract charset", () => {
  const keys = new Set(Array.from({ length: 100 }, () => createIdempotencyKey()));

  assert.equal(keys.size, 100);
  for (const key of keys) assert.match(key, KEY_PATTERN);
});
