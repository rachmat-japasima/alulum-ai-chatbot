import assert from "node:assert/strict";
import { test } from "node:test";
import {
  SESSION_ABSOLUTE_MS,
  SESSION_IDLE_MS,
  sessionPolicy,
} from "./session-policy.ts";

const createdAt = new Date("2026-12-04T00:00:00Z");

test("session lifetime constants use 60-minute idle and 8-hour absolute", () => {
  assert.equal(SESSION_IDLE_MS, 60 * 60 * 1000);
  assert.equal(SESSION_ABSOLUTE_MS, 8 * 60 * 60 * 1000);
});

test("idle expiry occurs at 60 minutes and stays valid just before", () => {
  const atBoundary = sessionPolicy(
    { createdAt, lastActivityAt: new Date("2026-12-04T00:00:00Z") },
    Date.parse("2026-12-04T01:00:00Z"),
  );
  assert.equal(atBoundary.idleExpired, true);
  assert.equal(atBoundary.absoluteExpired, false);
  assert.equal(atBoundary.valid, false);

  const justBefore = sessionPolicy(
    { createdAt, lastActivityAt: new Date("2026-12-04T00:00:00Z") },
    Date.parse("2026-12-04T00:59:59.999Z"),
  );
  assert.equal(justBefore.idleExpired, false);
  assert.equal(justBefore.valid, true);
});

test("session remains valid just before the 8-hour absolute boundary with recent activity", () => {
  for (const now of ["2026-12-04T07:59:59Z", "2026-12-04T07:59:59.999Z"]) {
    const state = sessionPolicy(
      { createdAt, lastActivityAt: new Date("2026-12-04T07:59:00Z") },
      Date.parse(now),
    );
    assert.equal(state.absoluteExpired, false);
    assert.equal(state.idleExpired, false);
    assert.equal(state.valid, true);
  }
});

test("absolute expiry occurs at the 8-hour boundary", () => {
  const state = sessionPolicy(
    { createdAt, lastActivityAt: new Date("2026-12-04T07:59:00Z") },
    Date.parse("2026-12-04T08:00:00Z"),
  );
  assert.equal(state.absoluteExpired, true);
  assert.equal(state.idleExpired, false);
  assert.equal(state.valid, false);
});

test("session idle window still expires before 8 hours even with absolute time remaining", () => {
  const state = sessionPolicy(
    { createdAt, lastActivityAt: new Date("2026-12-04T01:00:00Z") },
    Date.parse("2026-12-04T02:00:00Z"),
  );
  assert.equal(state.idleExpired, true);
  assert.equal(state.absoluteExpired, false);
  assert.equal(state.valid, false);
});

test("session activity is touched no more than once per minute", () => {
  assert.equal(
    sessionPolicy(
      { createdAt, lastActivityAt: new Date("2026-12-04T00:10:00Z") },
      Date.parse("2026-12-04T00:10:59Z"),
    ).shouldTouch,
    false,
  );
  assert.equal(
    sessionPolicy(
      { createdAt, lastActivityAt: new Date("2026-12-04T00:10:00Z") },
      Date.parse("2026-12-04T00:11:00Z"),
    ).shouldTouch,
    true,
  );
});
