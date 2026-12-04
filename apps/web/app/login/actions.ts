"use server";

import { headers } from "next/headers";
import { redirect } from "next/navigation";
import { getServerAuth } from "@/lib/auth/server-auth";
import { recordSecurityEvent, trustedClientIP } from "@/lib/auth/audit";

export async function logout(): Promise<void> {
  const requestHeaders = await headers();
  const session = await getServerAuth()
    .api.getSession({ headers: requestHeaders })
    .catch(() => null);
  const result = await getServerAuth()
    .api.signOut({ headers: requestHeaders })
    .catch(() => null);
  console.info(
    JSON.stringify({
      event: "authentication_session_signed_out",
      success: result?.success === true,
    }),
  );
  await recordSecurityEvent({
    type: "authentication.session.signed_out",
    outcome: result?.success === true ? "success" : "failure",
    actorAuthSubject: session?.user.id ?? null,
    ipAddress: trustedClientIP(
      new Request("https://internal.invalid/", { headers: requestHeaders }),
    ),
    requestID: requestHeaders.get("x-request-id"),
    traceID: requestHeaders.get("x-trace-id"),
  }).catch(() => undefined);
  redirect("/login");
}
