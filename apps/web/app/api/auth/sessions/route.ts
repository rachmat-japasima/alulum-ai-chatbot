import {
  getRequestSession,
  getServerAuth,
  resolveSecurityAuditActor,
} from "@/lib/auth/server-auth";
import { isTrustedBFFMutation } from "@/lib/bff/policy";
import { runWithSecurityAudit } from "@/lib/auth/audit";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/u;

function errorResponse(
  status: number,
  code: string,
  message: string,
): Response {
  return Response.json(
    { error: { code, message } },
    { status, headers: { "cache-control": "no-store" } },
  );
}

export async function GET(request: Request): Promise<Response> {
  const current = await getRequestSession().catch(() => null);
  if (!current) {
    return errorResponse(
      401,
      "UNAUTHENTICATED",
      "A valid session is required.",
    );
  }
  const sessions = await getServerAuth().api.listSessions({
    headers: request.headers,
  });
  return Response.json(
    {
      data: sessions.map((session) => ({
        id: session.id,
        createdAt: session.createdAt,
        expiresAt: session.expiresAt,
        ipAddress: session.ipAddress ?? null,
        userAgent: session.userAgent ?? null,
        current: session.id === current.session.id,
      })),
    },
    { headers: { "cache-control": "no-store" } },
  );
}

export async function DELETE(request: Request): Promise<Response> {
  const body = (await request.json().catch(() => null)) as {
    session_id?: unknown;
  } | null;
  const sessionID = typeof body?.session_id === "string" ? body.session_id : "";
  const actor = await resolveSecurityAuditActor(request);
  return runWithSecurityAudit(
    request,
    {
      eventType: "authentication.session.revoked",
      ...actor,
      targetType: "session",
      targetID: sessionID || null,
    },
    async () => {
      if (!isTrustedBFFMutation(request)) {
        return errorResponse(
          403,
          "ORIGIN_FORBIDDEN",
          "The request origin is not allowed.",
        );
      }
      const current = await getRequestSession().catch(() => null);
      if (!current) {
        return errorResponse(
          401,
          "UNAUTHENTICATED",
          "A valid session is required.",
        );
      }
      if (!UUID.test(sessionID)) {
        return errorResponse(
          400,
          "INVALID_SESSION_ID",
          "session_id must be a canonical UUID.",
        );
      }
      if (sessionID === current.session.id) {
        return errorResponse(
          400,
          "CURRENT_SESSION_REQUIRES_SIGN_OUT",
          "Use sign-out to revoke the current session.",
        );
      }

      const sessions = await getServerAuth().api.listSessions({
        headers: request.headers,
      });
      const target = sessions.find((session) => session.id === sessionID);
      if (!target) {
        return errorResponse(
          404,
          "SESSION_NOT_FOUND",
          "The session was not found.",
        );
      }
      await getServerAuth().api.revokeSession({
        headers: request.headers,
        body: { token: target.token },
      });
      // Raw auth session_id is intentionally omitted from application logs;
      // durable security audit records session target metadata separately.
      console.info(
        JSON.stringify({
          event: "authentication_session_revoked",
          auth_subject: current.user.id,
        }),
      );
      return new Response(null, {
        status: 204,
        headers: { "cache-control": "no-store" },
      });
    },
  );
}
