import assert from "node:assert/strict";
import { test } from "node:test";
import { INITIAL_QR_STATE, qrFailed, qrLoaded } from "./qr-state.ts";

test("QR state starts loading and becomes ready only with a data URL", () => {
  assert.deepEqual(INITIAL_QR_STATE, { status: "loading" });
  assert.deepEqual(qrLoaded("data:image/png;base64,abc"), {
    status: "ready",
    dataUrl: "data:image/png;base64,abc",
  });
  assert.deepEqual(qrLoaded(""), { status: "error" });
});

test("QR failure is a distinct error state, not an endless loading state", () => {
  const failed = qrFailed();
  assert.deepEqual(failed, { status: "error" });
  assert.notEqual(failed.status, INITIAL_QR_STATE.status);
});
