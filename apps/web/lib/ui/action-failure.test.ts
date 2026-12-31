import assert from "node:assert/strict";
import { test } from "node:test";
import {
  ActionFailure,
  actionFailureMessage,
  requireOkResponse,
} from "./action-failure.ts";

test("requireOkResponse rejects non-OK responses so the tick cannot turn success", async () => {
  const ok = await requireOkResponse(new Response("{}", { status: 201 }), "Gagal.");
  assert.equal(ok.status, 201);
  for (const status of [400, 401, 403, 409, 500]) {
    await assert.rejects(
      () => requireOkResponse(new Response("{}", { status }), "Aksi gagal diproses."),
      (error: unknown) =>
        error instanceof ActionFailure && error.message === "Aksi gagal diproses.",
    );
  }
});

test("actionFailureMessage keeps safe application copy but hides raw non-app errors", () => {
  assert.equal(
    actionFailureMessage(new ActionFailure("Undangan tidak dapat dibuat."), "Fallback"),
    "Undangan tidak dapat dibuat.",
  );
  assert.equal(
    actionFailureMessage(new TypeError("Failed to fetch"), "Permintaan gagal."),
    "Permintaan gagal.",
  );
  assert.equal(actionFailureMessage("raw", "Permintaan gagal."), "Permintaan gagal.");
});
