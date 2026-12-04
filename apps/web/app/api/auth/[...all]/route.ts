import { toNextJsHandler } from "better-auth/next-js";
import { getServerAuth, getSessionFromHeaders } from "@/lib/auth/server-auth";
import { recordSecurityEvent, trustedClientIP } from "@/lib/auth/audit";
import {
  authRateLimitAction,
  enforceRateLimit,
  RateLimitExceededError,
} from "@/lib/auth/rate-limit";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

const POST_PATHS = new Set([
  "/api/auth/sign-in/email",
  "/api/auth/sign-out",
  "/api/auth/change-password",
  "/api/auth/two-factor/enable",
  "/api/auth/two-factor/verify-totp",
  "/api/auth/two-factor/verify-backup-code",
  "/api/auth/request-password-reset",
  "/api/auth/reset-password",
  "/api/auth/send-verification-email",
]);

const GET_PATHS = new Set([
  "/api/auth/jwks",
  "/api/auth/magic-link/verify",
  "/api/auth/verify-email",
]);

const AUTHENTICATED_POST_PATHS = new Set([
  "/api/auth/change-password",
  "/api/auth/two-factor/enable",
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
  for (const cookie of source.getSetCookie())
    headers.append("set-cookie", cookie);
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
  if (
    !(response.headers.get("content-type") ?? "").includes("application/json")
  ) {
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

type AuthAuditBody = { user?: { id?: string } } | null;

function authEvent(
  path: string,
  status: number,
): { type: string; outcome: "success" | "failure" | "denied" } | null {
  const outcome =
    status < 400 ? "success" : status === 403 ? "denied" : "failure";
  if (path === "/api/auth/sign-in/email")
    return { type: "authentication.sign_in", outcome };
  if (path === "/api/auth/two-factor/enable")
    return { type: "authentication.mfa.enrollment", outcome };
  if (path === "/api/auth/two-factor/verify-totp")
    return { type: "authentication.mfa.totp", outcome };
  if (path === "/api/auth/two-factor/verify-backup-code")
    return { type: "authentication.mfa.backup_code", outcome };
  if (path === "/api/auth/request-password-reset")
    return { type: "recovery.password.requested", outcome };
  if (path === "/api/auth/reset-password")
    return { type: "recovery.password.completed", outcome };
  if (path === "/api/auth/send-verification-email")
    return { type: "authentication.email_verification.requested", outcome };
  return null;
}

function handlers() {
  return toNextJsHandler(getServerAuth());
}

export async function GET(request: Request): Promise<Response> {
  const path = new URL(request.url).pathname;
  if (!GET_PATHS.has(path)) {
    return errorResponse(404, "NOT_FOUND");
  }
  return sanitize(await handlers().GET(request));
}

export async function POST(request: Request): Promise<Response> {
  const path = new URL(request.url).pathname;
  if (!POST_PATHS.has(path)) return errorResponse(404, "NOT_FOUND");
  if (AUTHENTICATED_POST_PATHS.has(path)) {
    const session = await getSessionFromHeaders(request.headers).catch(
      () => null,
    );
    if (!session) return errorResponse(401, "UNAUTHENTICATED");
  }
  const requestBody = (await request
    .clone()
    .json()
    .catch(() => null)) as Record<string, unknown> | null;
  const auditSubject =
    typeof requestBody?.email === "string"
      ? requestBody.email.toLowerCase()
      : "";
  const limitAction = authRateLimitAction(path);
  if (limitAction) {
    try {
      await enforceRateLimit(request, limitAction, auditSubject);
    } catch (error) {
      const rateLimited = error instanceof RateLimitExceededError;
      await recordSecurityEvent({
        type: rateLimited
          ? "security.rate_limit.denied"
          : "security.rate_limit.unavailable",
        outcome: "denied",
        subject: auditSubject || null,
        ipAddress: trustedClientIP(request),
        requestID: request.headers.get("x-request-id"),
        traceID: request.headers.get("x-trace-id"),
        metadata: { path },
      });
      return Response.json(
        {
          error: {
            code: rateLimited ? "RATE_LIMITED" : "RATE_LIMIT_UNAVAILABLE",
            message: "Authentication is temporarily unavailable.",
          },
        },
        {
          status: rateLimited ? 429 : 503,
          headers: { "cache-control": "no-store" },
        },
      );
    }
  }

  if (
    path === "/api/auth/two-factor/verify-totp" ||
    path === "/api/auth/two-factor/verify-backup-code"
  ) {
    const body = await request
      .clone()
      .json()
      .catch(() => null);
    if (body?.trustDevice === true) {
      return errorResponse(403, "TRUSTED_DEVICE_FORBIDDEN");
    }
  }
  const rawResponse = await handlers().POST(request);
  const inspected = rawResponse.clone();
  const response = await sanitize(rawResponse);
  const event = authEvent(path, response.status);
  if (event) {
    const responseBody = (await inspected
      .json()
      .catch(() => null)) as AuthAuditBody;
    try {
      await recordSecurityEvent({
        ...event,
        actorAuthSubject: responseBody?.user?.id ?? null,
        subject: auditSubject || null,
        ipAddress: trustedClientIP(request),
        requestID: request.headers.get("x-request-id"),
        traceID: request.headers.get("x-trace-id"),
        metadata: { path },
      });
    } catch {
      return Response.json(
        {
          error: {
            code: "AUDIT_UNAVAILABLE",
            message: "Security auditing is unavailable.",
          },
        },
        { status: 503, headers: { "cache-control": "no-store" } },
      );
    }
  }
  audit(path, response.status);
  return response;
}
