import assert from "node:assert/strict";
import { test } from "node:test";
import { sessionPolicy } from "./session-policy.ts";

const createdAt = new Date("2026-12-04T00:00:00Z");

test("session policy enforces idle and absolute expiry", () => {
  assert.equal(
    sessionPolicy(
      { createdAt, lastActivityAt: new Date("2026-12-04T00:30:00Z") },
      Date.parse("2026-12-04T00:59:59.999Z"),
    ).valid,
    true,
  );
  assert.equal(
    sessionPolicy(
      { createdAt, lastActivityAt: new Date("2026-12-04T00:30:00Z") },
      Date.parse("2026-12-04T00:59:59Z"),
    ).valid,
    true,
  );
  assert.equal(
    sessionPolicy(
      { createdAt, lastActivityAt: new Date("2026-12-04T00:00:00Z") },
      Date.parse("2026-12-04T00:30:00Z"),
    ).idleExpired,
    true,
  );
  assert.equal(
    sessionPolicy(
      { createdAt, lastActivityAt: new Date("2026-12-04T11:30:01Z") },
      Date.parse("2026-12-04T11:59:00Z"),
    ).valid,
    true,
  );
  assert.equal(
    sessionPolicy(
      { createdAt, lastActivityAt: new Date("2026-12-04T11:29:00Z") },
      Date.parse("2026-12-04T11:59:00Z"),
    ).idleExpired,
    true,
  );
  assert.equal(
    sessionPolicy(
      { createdAt, lastActivityAt: new Date("2026-12-04T11:59:00Z") },
      Date.parse("2026-12-04T12:00:00Z"),
    ).absoluteExpired,
    true,
  );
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
