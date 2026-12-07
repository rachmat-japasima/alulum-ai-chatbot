import { resetStaffMFA } from "@/lib/auth/recovery";
import {
  enforceRateLimit,
  RateLimitExceededError,
} from "@/lib/auth/rate-limit";
import { runWithSecurityAudit } from "@/lib/auth/audit";
import { resolveSecurityAuditActor } from "@/lib/auth/server-auth";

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
  const recoveryInput = {
    target_user_id: body.target_user_id,
    current_password: body.current_password,
    reason: body.reason,
  };
  const actor = await resolveSecurityAuditActor(request);
  return runWithSecurityAudit(
    request,
    {
      eventType: "authentication.mfa_recovery.request",
      ...actor,
      subject: recoveryInput.target_user_id,
      targetType: "application_user",
      targetID: recoveryInput.target_user_id,
    },
    async () => {
      if (recoveryInput.target_user_id) {
        try {
          await enforceRateLimit(
            request,
            "mfa_recovery",
            recoveryInput.target_user_id,
          );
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
        await resetStaffMFA(request, recoveryInput);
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
        return Response.json(
          { error: { code } },
          { status, headers: { "cache-control": "no-store" } },
        );
      }
    },
  );
}
