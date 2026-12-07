import { setInvitationPassword } from "@/lib/auth/onboarding";
import {
  enforceRateLimit,
  RateLimitExceededError,
} from "@/lib/auth/rate-limit";
import { runWithSecurityAudit } from "@/lib/auth/audit";
import { resolveSecurityAuditActor } from "@/lib/auth/server-auth";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export async function POST(request: Request): Promise<Response> {
  const body = (await request.json().catch(() => null)) as {
    new_password?: unknown;
  } | null;
  const actor = await resolveSecurityAuditActor(request);
  return runWithSecurityAudit(
    request,
    {
      eventType: "authentication.invitation.password_set",
      ...actor,
      targetType: "authentication_route",
      targetID: "/api/auth/onboarding/password",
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
        await setInvitationPassword(request, body?.new_password);
        return Response.json(
          { data: { password_set: true } },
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
            : code === "ORIGIN_FORBIDDEN"
              ? 403
              : code === "INVITATION_NOT_ACTIVE" || code === "INVALID_PASSWORD"
                ? 400
                : 503;
        return Response.json(
          {
            error: {
              code,
              message: "Password onboarding could not be completed.",
            },
          },
          {
            status,
            headers: { "cache-control": "no-store" },
          },
        );
      }
    },
  );
}
