import assert from "node:assert/strict";
import { test } from "node:test";
import {
  applicationSessionErrorState,
  fetchApplicationSession,
} from "./application-session-fetch.ts";

const originalFetch = globalThis.fetch;
const originalBase = process.env.GO_API_INTERNAL_URL;

function withUpstream(t: { after: (fn: () => void) => void }) {
  process.env.GO_API_INTERNAL_URL = "http://go.test";
  t.after(() => {
    globalThis.fetch = originalFetch;
    if (originalBase === undefined) {
      delete process.env.GO_API_INTERNAL_URL;
    } else {
      process.env.GO_API_INTERNAL_URL = originalBase;
    }
  });
}

test("application session timeout maps to unavailable", async (t) => {
  withUpstream(t);
  globalThis.fetch = ((_input: unknown, init?: RequestInit) =>
    new Promise((_resolve, reject) => {
      const hold = setTimeout(() => undefined, 100);
      init?.signal?.addEventListener("abort", () => {
        clearTimeout(hold);
        reject(new DOMException("The operation was aborted.", "TimeoutError"));
      });
    })) as typeof fetch;

  assert.deepEqual(await fetchApplicationSession("token", 5), { ok: false });
});

test("application session network failure maps to unavailable", async (t) => {
  withUpstream(t);
  globalThis.fetch = (async () => {
    throw new TypeError("fetch failed");
  }) as typeof fetch;

  assert.deepEqual(await fetchApplicationSession("token"), { ok: false });
});

test("application session non-OK codes map to safe states", async (t) => {
  withUpstream(t);
  globalThis.fetch = (async () =>
    Response.json(
      { error: { code: "FORBIDDEN" } },
      { status: 403 },
    )) as typeof fetch;

  assert.deepEqual(await fetchApplicationSession("token"), {
    ok: false,
    code: "FORBIDDEN",
  });
  assert.deepEqual(applicationSessionErrorState("FORBIDDEN"), {
    status: "forbidden",
  });
  assert.deepEqual(applicationSessionErrorState("MFA_REQUIRED"), {
    status: "mfa_required",
  });
  assert.deepEqual(applicationSessionErrorState("ONBOARDING_REQUIRED"), {
    status: "onboarding_required",
  });
  assert.deepEqual(applicationSessionErrorState("OTHER"), {
    status: "unavailable",
  });
  assert.deepEqual(applicationSessionErrorState(undefined), {
    status: "unavailable",
  });
});

test("application session success returns the parsed body", async (t) => {
  withUpstream(t);
  const body = {
    data: {
      user: { id: "user-1", email: "staff@example.test", display_name: "Staff" },
      roles: [],
      permissions: [],
    },
  };
  globalThis.fetch = (async () => Response.json(body)) as typeof fetch;

  assert.deepEqual(await fetchApplicationSession("token"), { ok: true, body });
});
