import { getSessionFromHeaders, resolveSecurityAuditActor } from "@/lib/auth/server-auth";
import { isTrustedBFFMutation } from "@/lib/bff/policy";
import {
  enforceRateLimit,
  RateLimitExceededError,
} from "@/lib/auth/rate-limit";
import {
  recordSecurityEvent,
  runWithSecurityAudit,
  trustedClientIP,
} from "@/lib/auth/audit";
import {
  disableOwnMfa,
  MfaDisableError,
  parseMfaDisableInput,
  type MfaDisableInput,
} from "@/lib/auth/mfa-disable";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

function errorResponse(
  status: number,
  code: string,
  message?: string,
): Response {
  return Response.json(
    { error: { code, ...(message ? { message } : {}) } },
    { status, headers: { "cache-control": "no-store" } },
  );
}

export async function POST(request: Request): Promise<Response> {
  if (!isTrustedBFFMutation(request)) {
    return errorResponse(403, "ORIGIN_FORBIDDEN", "Origin is not trusted.");
  }
  let session;
  try {
    session = await getSessionFromHeaders(request.headers);
  } catch {
    return errorResponse(503, "MFA_DISABLE_UNAVAILABLE", "MFA disable is unavailable.");
  }
  if (!session) {
    return errorResponse(401, "UNAUTHENTICATED", "A valid session is required.");
  }
  const actor = await resolveSecurityAuditActor(request);
  let input: MfaDisableInput | null = null;
  let completionMetadata: Record<string, unknown> = {};

  return runWithSecurityAudit(
    request,
    {
      eventType: "authentication.mfa.disabled",
      ...actor,
      targetType: "auth_user",
      targetID: session.user.id,
    },
    async () => {
      try {
        await enforceRateLimit(request, "mfa_disable", session.user.id);
      } catch (error) {
        const rateLimited = error instanceof RateLimitExceededError;
        await recordSecurityEvent({
          type: rateLimited
            ? "security.rate_limit.denied"
            : "security.rate_limit.unavailable",
          outcome: "denied",
          actorUserID: actor.actorUserID,
          actorAuthSubject: actor.actorAuthSubject,
          organizationID: actor.organizationID,
          sessionID: actor.sessionID,
          actorResolution: actor.actorResolution,
          subject: session.user.email,
          ipAddress: trustedClientIP(request),
          requestID: request.headers.get("x-request-id"),
          traceID: request.headers.get("x-trace-id"),
          metadata: { path: "/api/auth/mfa/disable" },
        }).catch(() => undefined);
        return errorResponse(
          rateLimited ? 429 : 503,
          rateLimited ? "RATE_LIMITED" : "RATE_LIMIT_UNAVAILABLE",
          rateLimited
            ? "Too many attempts. Try again later."
            : "Rate limiting is unavailable.",
        );
      }

      try {
        input = parseMfaDisableInput(await request.json().catch(() => null));
        completionMetadata = { method: input.method };
        const result = await disableOwnMfa(request, session, input);
        completionMetadata = {
          method: input.method,
          revoked_other_sessions: result.revoked_other_sessions,
        };
        return Response.json(
          {
            data: {
              mfa_disabled: true,
              revoked_other_sessions: result.revoked_other_sessions,
            },
          },
          { headers: { "cache-control": "no-store" } },
        );
      } catch (error) {
        if (error instanceof MfaDisableError) {
          return errorResponse(error.status, error.code, error.message);
        }
        throw error;
      }
    },
    {
      completionMetadata: () => completionMetadata,
    },
  );
}
