"use server";

import { headers } from "next/headers";
import { redirect } from "next/navigation";
import {
  anonymousSecurityAuditActor,
  getServerAuth,
  getSessionFromHeaders,
  securityAuditActorFromSession,
} from "@/lib/auth/server-auth";
import { beginSecurityAudit, settleSecurityAudit } from "@/lib/auth/audit";

export async function logout(): Promise<void> {
  const requestHeaders = await headers();
  const request = new Request("https://internal.invalid/logout", {
    headers: requestHeaders,
  });
  const session = await getSessionFromHeaders(requestHeaders);
  const actor = session
    ? await securityAuditActorFromSession(session)
    : anonymousSecurityAuditActor();
  let audit;
  try {
    audit = await beginSecurityAudit(request, {
      eventType: "authentication.session.signed_out",
      ...actor,
      targetType: "session",
      targetID: actor.sessionID,
    });
  } catch {
    throw new Error("AUDIT_UNAVAILABLE");
  }
  let result: Awaited<ReturnType<ReturnType<typeof getServerAuth>["api"]["signOut"]>> | null;
  try {
    result = await getServerAuth().api.signOut({ headers: requestHeaders });
  } catch {
    redirect("/login?security_audit=pending");
  }
  console.info(
    JSON.stringify({
      event: "authentication_session_signed_out",
      success: result?.success === true,
    }),
  );
  const auditStatus = await settleSecurityAudit(audit, {
    outcome: result?.success === true ? "success" : "failure",
    ...actor,
    targetType: "session",
    targetID: actor.sessionID,
    metadata: { auth_success: result?.success === true },
  });
  redirect(`/login?security_audit=${auditStatus}`);
}
