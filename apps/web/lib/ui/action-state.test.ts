import assert from "node:assert/strict";
import { test } from "node:test";
import { nextActionPhase, ACTION_SUCCESS_HOLD_MS } from "./action-state.ts";

test("action tick only becomes success after an action was pending", () => {
  assert.equal(nextActionPhase("idle", "start"), "pending");
  assert.equal(nextActionPhase("pending", "success"), "success");
  assert.equal(nextActionPhase("idle", "success"), "idle");
  assert.equal(nextActionPhase("success", "start"), "pending");
  assert.equal(nextActionPhase("pending", "failure"), "idle");
  assert.equal(nextActionPhase("success", "reset"), "idle");
  assert.ok(ACTION_SUCCESS_HOLD_MS > 0);
});
