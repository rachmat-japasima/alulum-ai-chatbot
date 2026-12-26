export const HEALTH_TIMEOUT_MS = 2000;

/** Canonical web health paths; `/api/health` remains the readiness alias. */
export const HEALTH_ROUTES = {
  live: "/api/health/live",
  ready: "/api/health/ready",
  readyAlias: "/api/health",
} as const;

const NO_STORE = { "cache-control": "no-store" } as const;

export type ReadinessDependencies = {
  env?: Record<string, string | undefined>;
  fetchImpl?: typeof fetch;
  timeoutMs?: number;
};

type HealthBody = { status: "ok" | "unavailable" };

function healthResponse(status: number, body: HealthBody): Response {
  return Response.json(body, { status, headers: { ...NO_STORE } });
}

/**
 * Canonical liveness: process availability only. It must not read health
 * config or touch Go, PostgreSQL, Redis, ADK, or the network.
 */
export function livenessResponse(): Response {
  return healthResponse(200, { status: "ok" });
}

/**
 * Canonical readiness (also used by `/api/health`): proxies Go `/health/ready`
 * with a bounded timeout. Missing/invalid config, non-2xx upstream, and
 * timeouts all return the same generic 503 body without upstream details.
 */
export async function readinessResponse(
  dependencies: ReadinessDependencies = {},
): Promise<Response> {
  const env = dependencies.env ?? process.env;
  const fetchImpl = dependencies.fetchImpl ?? fetch;
  const timeoutMs = dependencies.timeoutMs ?? HEALTH_TIMEOUT_MS;
  const base = env.GO_API_INTERNAL_URL?.trim();
  if (!base) return healthResponse(503, { status: "unavailable" });
  let target: URL;
  try {
    target = new URL("/health/ready", base.endsWith("/") ? base : `${base}/`);
  } catch {
    return healthResponse(503, { status: "unavailable" });
  }
  try {
    const upstream = await fetchImpl(target, {
      cache: "no-store",
      signal: AbortSignal.timeout(timeoutMs),
    });
    return upstream.ok
      ? healthResponse(200, { status: "ok" })
      : healthResponse(503, { status: "unavailable" });
  } catch {
    return healthResponse(503, { status: "unavailable" });
  }
}
