import { createStaffInvitation } from "@/lib/auth/staff-invitations";
import {
  enforceRateLimit,
  RateLimitExceededError,
} from "@/lib/auth/rate-limit";
import { runWithSecurityAudit } from "@/lib/auth/audit";
import { resolveSecurityAuditActor } from "@/lib/auth/server-auth";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

function response(status: number, code: string): Response {
  return Response.json(
    {
      error: {
        code,
        message:
          status === 201
            ? "Invitation sent."
            : "The invitation could not be created.",
      },
    },
    { status, headers: { "cache-control": "no-store" } },
  );
}

export async function POST(request: Request): Promise<Response> {
  const body = (await request.json().catch(() => null)) as Partial<{
    email: string;
    display_name: string;
    role_key: string;
    scope_type: string;
    education_unit_ids: string[];
  }> | null;
  const scopeType = body?.scope_type;
  if (
    !body ||
    typeof body.email !== "string" ||
    typeof body.display_name !== "string" ||
    (body.role_key !== "administrator" &&
      body.role_key !== "authorized_staff") ||
    (scopeType !== "all_units" &&
      scopeType !== "selected_units" &&
      scopeType !== "unit") ||
    !Array.isArray(body.education_unit_ids) ||
    body.education_unit_ids.some((value) => typeof value !== "string")
  ) {
    return response(400, "INVALID_REQUEST");
  }
  const invitationInput = {
    email: body.email,
    display_name: body.display_name,
    role_key: body.role_key,
    scope_type: scopeType,
    education_unit_ids: body.education_unit_ids,
  };
  const actor = await resolveSecurityAuditActor(request);
  return runWithSecurityAudit(
    request,
    {
      eventType: "staff.invitation.created",
      ...actor,
      subject: invitationInput.email,
      targetType: "staff_email",
      targetID: invitationInput.email.trim().toLowerCase(),
    },
    async () => {
      try {
        await enforceRateLimit(request, "invitation", invitationInput.email);
      } catch (error) {
        return response(
          error instanceof RateLimitExceededError ? 429 : 503,
          "RATE_LIMITED",
        );
      }
      try {
        const invitation = await createStaffInvitation(request, invitationInput);
        return Response.json(invitation, {
          status: 201,
          headers: { "cache-control": "no-store" },
        });
      } catch (error) {
        const code =
          error instanceof Error ? error.message : "INVITATION_UNAVAILABLE";
        const status =
          code === "UNAUTHENTICATED"
            ? 401
            : code === "ORIGIN_FORBIDDEN"
              ? 403
              : code === "INVITATION_ALREADY_PENDING"
                ? 409
                : code === "INVITATION_IDENTITY_CONFLICT"
                  ? 409
                  : 503;
        return response(status, code);
      }
    },
  );
}
