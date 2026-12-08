import "server-only";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

const TIMEOUT_MS = 2000;

function response(status: number, body: object): Response {
  return Response.json(body, {
    status,
    headers: { "cache-control": "no-store" },
  });
}

export async function GET(): Promise<Response> {
  const base = process.env.GO_API_INTERNAL_URL?.trim();
  if (!base) return response(503, { status: "unavailable" });
  // Readiness, not liveness: PostgreSQL, Redis, and the schema must be usable.
  let target: URL;
  try {
    target = new URL("/health/ready", base.endsWith("/") ? base : `${base}/`);
  } catch {
    return response(503, { status: "unavailable" });
  }
  try {
    const upstream = await fetch(target, {
      cache: "no-store",
      signal: AbortSignal.timeout(TIMEOUT_MS),
    });
    return upstream.ok
      ? response(200, { status: "ok" })
      : response(503, { status: "unavailable" });
  } catch {
    return response(503, { status: "unavailable" });
  }
}
