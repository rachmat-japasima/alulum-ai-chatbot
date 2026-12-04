import { resetStaffMFA } from "@/lib/auth/recovery";
import {
  enforceRateLimit,
  RateLimitExceededError,
} from "@/lib/auth/rate-limit";
import { recordSecurityEvent, trustedClientIP } from "@/lib/auth/audit";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export async function POST(request: Request): Promise<Response> {
  const body = (await request.json().catch(() => null)) as Partial<{
    target_user_id: string;
    current_password: string;
    reason: string;
  }> | null;
  if (
    !body ||
    typeof body.target_user_id !== "string" ||
    typeof body.current_password !== "string" ||
    typeof body.reason !== "string"
  ) {
    return Response.json(
      { error: { code: "INVALID_REQUEST" } },
      { status: 400, headers: { "cache-control": "no-store" } },
    );
  }
  if (body.target_user_id) {
    try {
      await enforceRateLimit(request, "mfa_recovery", body.target_user_id);
    } catch (error) {
      return Response.json(
        {
          error: {
            code:
              error instanceof RateLimitExceededError
                ? "RATE_LIMITED"
                : "RATE_LIMIT_UNAVAILABLE",
          },
        },
        {
          status: error instanceof RateLimitExceededError ? 429 : 503,
          headers: { "cache-control": "no-store" },
        },
      );
    }
  }
  try {
    await resetStaffMFA(request, {
      target_user_id: body.target_user_id,
      current_password: body.current_password,
      reason: body.reason,
    });
    return Response.json(
      { data: { mfa_reset: true } },
      { headers: { "cache-control": "no-store" } },
    );
  } catch (error) {
    const code =
      error instanceof Error ? error.message : "RECOVERY_UNAVAILABLE";
    const status =
      code === "UNAUTHENTICATED" || code === "CURRENT_PASSWORD_INVALID"
        ? 401
        : code === "ORIGIN_FORBIDDEN" || code === "FORBIDDEN"
          ? 403
          : code === "INVALID_RECOVERY_TARGET"
            ? 400
            : code === "RECOVERY_ALREADY_ACTIVE"
              ? 409
              : 503;
    await recordSecurityEvent({
      type: "authentication.mfa_recovery.request",
      outcome: status === 403 ? "denied" : "failure",
      subject: body.target_user_id,
      ipAddress: trustedClientIP(request),
      requestID: request.headers.get("x-request-id"),
      traceID: request.headers.get("x-trace-id"),
      metadata: { code },
    }).catch(() => undefined);
    return Response.json(
      { error: { code } },
      { status, headers: { "cache-control": "no-store" } },
    );
  }
}
