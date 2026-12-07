import { toNextJsHandler } from "better-auth/next-js";
import {
  getServerAuth,
  resolveSecurityAuditActor,
} from "@/lib/auth/server-auth";
import {
  recordSecurityEvent,
  runWithSecurityAudit,
  trustedClientIP,
  type SecurityAuditIntent,
} from "@/lib/auth/audit";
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

function authEventType(path: string): string | null {
  if (path === "/api/auth/sign-in/email") return "authentication.sign_in";
  if (path === "/api/auth/sign-out") return "authentication.session.signed_out";
  if (path === "/api/auth/change-password")
    return "authentication.password.changed";
  if (path === "/api/auth/two-factor/enable")
    return "authentication.mfa.enrollment";
  if (path === "/api/auth/two-factor/verify-totp")
    return "authentication.mfa.totp";
  if (path === "/api/auth/two-factor/verify-backup-code")
    return "authentication.mfa.backup_code";
  if (path === "/api/auth/request-password-reset")
    return "recovery.password.requested";
  if (path === "/api/auth/reset-password")
    return "recovery.password.completed";
  if (path === "/api/auth/send-verification-email")
    return "authentication.email_verification.requested";
  if (path === "/api/auth/magic-link/verify")
    return "authentication.invitation.completed";
  if (path === "/api/auth/verify-email")
    return "authentication.email_verification.completed";
  return null;
}

function handlers() {
  return toNextJsHandler(getServerAuth());
}

async function runAudited(
  request: Request,
  path: string,
  intentInput: Omit<SecurityAuditIntent, "eventType" | "metadata">,
  operation: () => Promise<Response>,
): Promise<Response> {
  const eventType = authEventType(path);
  if (!eventType) return sanitize(await operation());
  return runWithSecurityAudit(
    request,
    {
      eventType,
      ...intentInput,
      metadata: { path },
    },
    async () => sanitize(await operation()),
  );
}

export async function GET(request: Request): Promise<Response> {
  const path = new URL(request.url).pathname;
  if (!GET_PATHS.has(path)) {
    return errorResponse(404, "NOT_FOUND");
  }
  const actor = await resolveSecurityAuditActor(request);
  return runAudited(
    request,
    path,
    { ...actor, targetType: "authentication_route", targetID: path },
    () => handlers().GET(request),
  );
}

export async function POST(request: Request): Promise<Response> {
  const path = new URL(request.url).pathname;
  if (!POST_PATHS.has(path)) return errorResponse(404, "NOT_FOUND");
  const actor = await resolveSecurityAuditActor(request);
  const routeIntent = {
    ...actor,
    targetType: "authentication_route",
    targetID: path,
  };
  if (AUTHENTICATED_POST_PATHS.has(path) && !actor.actorAuthSubject) {
    return runAudited(
      request,
      path,
      routeIntent,
      async () => errorResponse(401, "UNAUTHENTICATED"),
    );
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
        ...actor,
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
  const response = await runAudited(
    request,
    path,
    {
      ...routeIntent,
      subject: auditSubject || null,
    },
    () => handlers().POST(request),
  );
  audit(path, response.status);
  return response;
}
