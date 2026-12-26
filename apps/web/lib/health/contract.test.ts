import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import {
  HEALTH_ROUTES,
  HEALTH_TIMEOUT_MS,
  livenessResponse,
  readinessResponse,
} from "./contract.ts";

type FetchCall = { url: string; init?: RequestInit };

function captureFetch(response: Response): {
  calls: FetchCall[];
  fetchImpl: typeof fetch;
} {
  const calls: FetchCall[] = [];
  const fetchImpl = (async (input: string | URL | Request, init?: RequestInit) => {
    calls.push({ url: String(input), init });
    return response;
  }) as typeof fetch;
  return { calls, fetchImpl };
}

test("liveness returns 200 without upstream config or network", async (t) => {
  const originalFetch = globalThis.fetch;
  const originalBase = process.env.GO_API_INTERNAL_URL;
  t.after(() => {
    globalThis.fetch = originalFetch;
    if (originalBase === undefined) delete process.env.GO_API_INTERNAL_URL;
    else process.env.GO_API_INTERNAL_URL = originalBase;
  });
  delete process.env.GO_API_INTERNAL_URL;
  let called = false;
  globalThis.fetch = (async () => {
    called = true;
    throw new Error("unexpected fetch");
  }) as typeof fetch;

  const response = livenessResponse();

  assert.equal(response.status, 200);
  assert.equal(response.headers.get("cache-control"), "no-store");
  assert.deepEqual(await response.json(), { status: "ok" });
  assert.equal(called, false);
  assert.deepEqual(HEALTH_ROUTES, {
    live: "/api/health/live",
    ready: "/api/health/ready",
    readyAlias: "/api/health",
  });
  assert.equal(HEALTH_TIMEOUT_MS, 2000);
});

test("readiness returns generic 503 when upstream config is missing", async () => {
  const { calls, fetchImpl } = captureFetch(
    Response.json({ status: "ok" }, { status: 200 }),
  );

  const response = await readinessResponse({ env: {}, fetchImpl });

  assert.equal(response.status, 503);
  assert.equal(response.headers.get("cache-control"), "no-store");
  assert.deepEqual(await response.json(), { status: "unavailable" });
  assert.equal(calls.length, 0);
});

test("readiness returns generic 503 when upstream config is an invalid URL", async () => {
  const { calls, fetchImpl } = captureFetch(
    Response.json({ status: "ok" }, { status: 200 }),
  );

  const response = await readinessResponse({
    env: { GO_API_INTERNAL_URL: "http://[invalid" },
    fetchImpl,
  });

  assert.equal(response.status, 503);
  assert.equal(response.headers.get("cache-control"), "no-store");
  assert.deepEqual(await response.json(), { status: "unavailable" });
  assert.equal(calls.length, 0);
});

test("readiness proxies Go /health/ready and hides upstream body", async () => {
  const upstream = Response.json(
    { status: "ok", detail: "upstream-secret", upstream: "http://go.internal" },
    { status: 200, headers: { "x-upstream": "secret" } },
  );
  const { calls, fetchImpl } = captureFetch(upstream);

  const response = await readinessResponse({
    env: { GO_API_INTERNAL_URL: "http://go.internal/" },
    fetchImpl,
  });

  assert.equal(response.status, 200);
  assert.equal(response.headers.get("cache-control"), "no-store");
  assert.equal(response.headers.get("x-upstream"), null);
  assert.deepEqual(await response.json(), { status: "ok" });
  assert.equal(calls.length, 1);
  assert.equal(calls[0]?.url, "http://go.internal/health/ready");
  assert.equal(calls[0]?.init?.cache, "no-store");
  assert.ok(calls[0]?.init?.signal instanceof AbortSignal);
});

test("readiness returns generic 503 for a non-2xx upstream response", async () => {
  const upstream = Response.json(
    { error: "upstream-secret", detail: "http://go.internal" },
    { status: 503 },
  );
  const { calls, fetchImpl } = captureFetch(upstream);

  const response = await readinessResponse({
    env: { GO_API_INTERNAL_URL: "http://go.internal" },
    fetchImpl,
  });

  assert.equal(response.status, 503);
  assert.equal(response.headers.get("cache-control"), "no-store");
  assert.deepEqual(await response.json(), { status: "unavailable" });
  assert.equal(calls.length, 1);
  assert.equal(calls[0]?.url, "http://go.internal/health/ready");
});

test("readiness maps upstream network failure to generic 503", async () => {
  const fetchImpl = (async () => {
    throw new TypeError("connect failed");
  }) as typeof fetch;

  const response = await readinessResponse({
    env: { GO_API_INTERNAL_URL: "http://go.internal" },
    fetchImpl,
  });

  assert.equal(response.status, 503);
  assert.equal(response.headers.get("cache-control"), "no-store");
  assert.deepEqual(await response.json(), { status: "unavailable" });
});

test("readiness maps upstream timeout to generic 503", async () => {
  const fetchImpl = ((_input: string | URL | Request, init?: RequestInit) =>
    new Promise<Response>((_resolve, reject) => {
      const hold = setTimeout(() => reject(new Error("timeout did not fire")), 1000);
      init?.signal?.addEventListener("abort", () => {
        clearTimeout(hold);
        reject(new DOMException("The operation was aborted.", "TimeoutError"));
      });
    })) as typeof fetch;

  const response = await readinessResponse({
    env: { GO_API_INTERNAL_URL: "http://go.internal" },
    fetchImpl,
    timeoutMs: 10,
  });

  assert.equal(response.status, 503);
  assert.equal(response.headers.get("cache-control"), "no-store");
  assert.deepEqual(await response.json(), { status: "unavailable" });
});

test("health route modules expose the liveness/readiness contract", () => {
  const readRoute = (path: string) =>
    readFileSync(new URL(`../../app/api/health/${path}`, import.meta.url), "utf8");

  const live = readRoute("live/route.ts");
  assert.match(live, /import "server-only";/u);
  assert.match(live, /livenessResponse\(\)/u);
  assert.doesNotMatch(live, /readinessResponse|GO_API_INTERNAL_URL|fetch\(/u);

  for (const path of ["ready/route.ts", "route.ts"]) {
    const route = readRoute(path);
    assert.match(route, /import "server-only";/u);
    assert.match(route, /readinessResponse\(\)/u);
  }
});
