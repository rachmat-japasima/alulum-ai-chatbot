import "server-only";

import {
  getServerAuth,
  getServerPool,
  getSessionFromHeaders,
} from "./server-auth";
import { isTrustedBFFMutation } from "../bff/policy";

async function activeInvitation(authUserID: string): Promise<boolean> {
  const result = await getServerPool().query<{ count: number }>(
    `SELECT count(*)::int AS count
     FROM staff_invitations
     WHERE auth_user_id = $1 AND state IN ('sent', 'claimed') AND expires_at > now()`,
    [authUserID],
  );
  return result.rows[0]?.count === 1;
}

export async function setInvitationPassword(
  request: Request,
  newPassword: unknown,
): Promise<void> {
  if (!isTrustedBFFMutation(request)) throw new Error("ORIGIN_FORBIDDEN");
  if (typeof newPassword !== "string") throw new Error("INVALID_PASSWORD");
  const auth = getServerAuth();
  const session = await getSessionFromHeaders(request.headers);
  if (!session) throw new Error("UNAUTHENTICATED");
  if (
    !session.user.emailVerified ||
    !(await activeInvitation(session.user.id))
  ) {
    throw new Error("INVITATION_NOT_ACTIVE");
  }
  await auth.api.setPassword({
    headers: request.headers,
    body: { newPassword },
  });
}

export async function completeInvitationOnboarding(
  request: Request,
): Promise<void> {
  if (!isTrustedBFFMutation(request)) throw new Error("ORIGIN_FORBIDDEN");
  const auth = getServerAuth();
  const session = await getSessionFromHeaders(request.headers);
  if (!session) throw new Error("UNAUTHENTICATED");
  if (!session.user.emailVerified) {
    throw new Error("ONBOARDING_INCOMPLETE");
  }
  const assertion = await auth.api.getToken({ headers: request.headers });
  const base = process.env.GO_API_INTERNAL_URL?.trim();
  if (!base) throw new Error("API_UNAVAILABLE");
  const response = await fetch(
    new URL(
      "api/v1/auth/onboarding/complete",
      base.endsWith("/") ? base : `${base}/`,
    ),
    {
      method: "POST",
      cache: "no-store",
      headers: {
        authorization: `Bearer ${assertion.token}`,
        accept: "application/json",
        "content-type": "application/json",
      },
      body: "{}",
    },
  );
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as {
      error?: { code?: string };
    } | null;
    if (response.status === 403 && body?.error?.code === "MFA_REQUIRED") {
      throw new Error("MFA_REQUIRED");
    }
    throw new Error(
      response.status === 403 ? "ONBOARDING_INCOMPLETE" : "API_UNAVAILABLE",
    );
  }
}
