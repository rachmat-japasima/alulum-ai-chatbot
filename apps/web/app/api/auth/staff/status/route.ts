import { setStaffStatus } from "@/lib/auth/staff-status";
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
    status: string;
    current_password: string;
  }> | null;
  if (
    !body ||
    typeof body.target_user_id !== "string" ||
    typeof body.current_password !== "string" ||
    (body.status !== "active" && body.status !== "inactive")
  ) {
    return Response.json(
      { error: { code: "INVALID_REQUEST" } },
      { status: 400, headers: { "cache-control": "no-store" } },
    );
  }
  const statusInput = {
    target_user_id: body.target_user_id,
    status: body.status as "active" | "inactive",
    current_password: body.current_password,
  };
  const actor = await resolveSecurityAuditActor(request);
  return runWithSecurityAudit(
    request,
    {
      eventType: "account.status.changed",
      ...actor,
      subject: statusInput.target_user_id,
      targetType: "application_user",
      targetID: statusInput.target_user_id,
      metadata: { requested_status: statusInput.status },
    },
    async () => {
      try {
        await enforceRateLimit(
          request,
          "staff_status",
          statusInput.target_user_id,
        );
        await setStaffStatus(request, statusInput);
        return Response.json(
          { data: { status: statusInput.status } },
          { headers: { "cache-control": "no-store" } },
        );
      } catch (error) {
        const code =
          error instanceof Error ? error.message : "STAFF_STATUS_UNAVAILABLE";
        const status =
          error instanceof RateLimitExceededError
            ? 429
            : code === "UNAUTHENTICATED" ||
                code === "CURRENT_PASSWORD_INVALID"
              ? 401
              : code === "ORIGIN_FORBIDDEN" || code === "FORBIDDEN"
                ? 403
                : code === "INVALID_STAFF_TARGET"
                  ? 400
                  : code === "LAST_SUPER_ADMIN"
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
