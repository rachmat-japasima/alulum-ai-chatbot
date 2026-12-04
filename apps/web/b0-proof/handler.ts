import { toNextJsHandler } from "better-auth/next-js";
import type { B0ProofAuth } from "./auth.ts";

const PUBLIC_PATHS = new Set([
  "/api/auth/sign-in/email",
  "/api/auth/sign-out",
  "/api/auth/two-factor/enable",
  "/api/auth/two-factor/verify-totp",
  "/api/auth/two-factor/verify-backup-code",
]);

function jsonError(status: number, code: string): Response {
  return Response.json(
    { error: { code, message: code === "NOT_FOUND" ? "Not found" : "Forbidden" } },
    { status, headers: { "cache-control": "no-store" } },
  );
}

function copyResponseHeaders(source: Headers): Headers {
  const headers = new Headers();
  source.forEach((value, key) => {
    if (key !== "set-cookie") headers.append(key, value);
  });
  for (const cookie of source.getSetCookie()) headers.append("set-cookie", cookie);
  headers.delete("set-auth-jwt");
  headers.set("cache-control", "no-store");
  return headers;
}

function stripSessionTokens(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(stripSessionTokens);
  if (!value || typeof value !== "object") return value;

  return Object.fromEntries(
    Object.entries(value).flatMap(([key, child]) => {
      if (key === "token") return [];
      if (key === "session" && child && typeof child === "object") {
        const sanitizedSession = stripSessionTokens(child) as Record<string, unknown>;
        delete sanitizedSession.token;
        return [[key, sanitizedSession]];
      }
      return [[key, stripSessionTokens(child)]];
    }),
  );
}

async function sanitizeResponse(response: Response): Promise<Response> {
  const contentType = response.headers.get("content-type") ?? "";
  if (!contentType.includes("application/json")) {
    return new Response(response.body, {
      status: response.status,
      statusText: response.statusText,
      headers: copyResponseHeaders(response.headers),
    });
  }

  const body = await response.json().catch(() => null);
  return Response.json(stripSessionTokens(body), {
    status: response.status,
    statusText: response.statusText,
    headers: copyResponseHeaders(response.headers),
  });
}

export function createB0SafeAuthHandlers(auth: B0ProofAuth) {
  const nextHandlers = toNextJsHandler(auth);

  return {
    async POST(request: Request): Promise<Response> {
      const path = new URL(request.url).pathname;
      if (!PUBLIC_PATHS.has(path)) return jsonError(404, "NOT_FOUND");

      if (path === "/api/auth/two-factor/verify-totp") {
        const body = await request.clone().json().catch(() => null);
        if (body && body.trustDevice === true) {
          return jsonError(403, "TRUSTED_DEVICE_FORBIDDEN");
        }
      }

      return sanitizeResponse(await nextHandlers.POST(request));
    },
  };
}
