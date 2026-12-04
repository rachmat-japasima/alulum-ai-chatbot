import { toNextJsHandler } from "better-auth/next-js";
import { getServerAuth } from "@/lib/auth/server-auth";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

const POST_PATHS = new Set([
  "/api/auth/sign-in/email",
  "/api/auth/sign-out",
  "/api/auth/change-password",
  "/api/auth/two-factor/enable",
  "/api/auth/two-factor/verify-totp",
  "/api/auth/two-factor/verify-backup-code",
]);

function errorResponse(status: number, code: string): Response {
  return Response.json(
    { error: { code, message: status === 404 ? "Not found" : "Forbidden" } },
    { status, headers: { "cache-control": "no-store" } },
  );
}

function copyHeaders(source: Headers): Headers {
  const headers = new Headers();
  source.forEach((value, key) => {
    if (key !== "set-cookie") headers.append(key, value);
  });
  for (const cookie of source.getSetCookie()) headers.append("set-cookie", cookie);
  headers.delete("set-auth-jwt");
  headers.set("cache-control", "no-store");
  return headers;
}

function stripTokens(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(stripTokens);
  if (!value || typeof value !== "object") return value;
  return Object.fromEntries(
    Object.entries(value).flatMap(([key, child]) => {
      if (key === "token") return [];
      return [[key, stripTokens(child)]];
    }),
  );
}

async function sanitize(response: Response): Promise<Response> {
  if (!(response.headers.get("content-type") ?? "").includes("application/json")) {
    return new Response(response.body, {
      status: response.status,
      statusText: response.statusText,
      headers: copyHeaders(response.headers),
    });
  }
  const body = await response.json().catch(() => null);
  return Response.json(stripTokens(body), {
    status: response.status,
    statusText: response.statusText,
    headers: copyHeaders(response.headers),
  });
}

function audit(path: string, status: number): void {
  console.info(
    JSON.stringify({
      event: "authentication_request",
      path,
      status,
    }),
  );
}

function handlers() {
  return toNextJsHandler(getServerAuth());
}

export async function GET(request: Request): Promise<Response> {
  const path = new URL(request.url).pathname;
  if (path !== "/api/auth/jwks") {
    return errorResponse(404, "NOT_FOUND");
  }
  return sanitize(await handlers().GET(request));
}

export async function POST(request: Request): Promise<Response> {
  const path = new URL(request.url).pathname;
  if (!POST_PATHS.has(path)) return errorResponse(404, "NOT_FOUND");

  if (
    path === "/api/auth/two-factor/verify-totp" ||
    path === "/api/auth/two-factor/verify-backup-code"
  ) {
    const body = await request.clone().json().catch(() => null);
    if (body?.trustDevice === true) {
      return errorResponse(403, "TRUSTED_DEVICE_FORBIDDEN");
    }
  }
  const response = await sanitize(await handlers().POST(request));
  audit(path, response.status);
  return response;
}
