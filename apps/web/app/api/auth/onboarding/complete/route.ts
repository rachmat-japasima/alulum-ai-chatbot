import { completeInvitationOnboarding } from "@/lib/auth/onboarding";
import {
  enforceRateLimit,
  RateLimitExceededError,
} from "@/lib/auth/rate-limit";
import { runWithSecurityAudit } from "@/lib/auth/audit";
import { resolveSecurityAuditActor } from "@/lib/auth/server-auth";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export async function POST(request: Request): Promise<Response> {
  const actor = await resolveSecurityAuditActor(request);
  return runWithSecurityAudit(
    request,
    {
      eventType: "authentication.invitation.onboarding_completed",
      ...actor,
      targetType: "authentication_route",
      targetID: "/api/auth/onboarding/complete",
    },
    async () => {
      try {
        await enforceRateLimit(request, "onboarding");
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
      try {
        await completeInvitationOnboarding(request);
        return Response.json(
          { data: { onboarding_completed: true } },
          {
            headers: { "cache-control": "no-store" },
          },
        );
      } catch (error) {
        const code =
          error instanceof Error ? error.message : "ONBOARDING_UNAVAILABLE";
        const status =
          code === "UNAUTHENTICATED"
            ? 401
            : code === "ORIGIN_FORBIDDEN" ||
                code === "ONBOARDING_INCOMPLETE" ||
                code === "MFA_REQUIRED"
              ? 403
              : 503;
        return Response.json(
          { error: { code, message: "Onboarding could not be completed." } },
          {
            status,
            headers: { "cache-control": "no-store" },
          },
        );
      }
    },
  );
}
