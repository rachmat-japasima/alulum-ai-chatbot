import "server-only";

import { getServerAuth, getServerPool, getSessionFromHeaders } from "./server-auth";
import { isTrustedBFFMutation } from "../bff/policy";
import {
  claimIdentityOwnership,
  identityOwnerToken,
} from "./identity-ownership";

type InviteRequest = {
  email: string;
  display_name: string;
  role_key: string;
  scope_type: string;
  education_unit_ids: string[];
};

type InvitationResponse = {
  data: { id: string; email: string; expires_at: string };
};

function goURL(path: string): URL {
  const base = process.env.GO_API_INTERNAL_URL?.trim();
  if (!base) throw new Error("GO_API_INTERNAL_URL is required");
  return new URL(path, base.endsWith("/") ? base : `${base}/`);
}

async function goRequest<T>(
  path: string,
  method: "POST",
  token: string,
  body?: unknown,
): Promise<{ response: Response; body: T | null }> {
  const response = await fetch(goURL(path), {
    method,
    cache: "no-store",
    redirect: "manual",
    headers: {
      authorization: `Bearer ${token}`,
      accept: "application/json",
      "content-type": "application/json",
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const payload = (await response.json().catch(() => null)) as T | null;
  return { response, body: payload };
}

export async function createStaffInvitation(
  request: Request,
  input: InviteRequest,
): Promise<InvitationResponse> {
  if (!isTrustedBFFMutation(request)) throw new Error("ORIGIN_FORBIDDEN");
  const requestHeaders = new Headers(request.headers);
  const auth = getServerAuth();
  const session = await getSessionFromHeaders(requestHeaders);
  if (!session) throw new Error("UNAUTHENTICATED");
  const assertion = await auth.api.getToken({ headers: requestHeaders });

  const prepared = await goRequest<InvitationResponse>(
    "api/v1/staff-invitations",
    "POST",
    assertion.token,
    input,
  );
  if (!prepared.response.ok || !prepared.body) {
    const status = prepared.response.status;
    throw new Error(
      status === 409 ? "INVITATION_ALREADY_PENDING" : "INVITATION_FORBIDDEN",
    );
  }
  const invitation = prepared.body;

  try {
    const created = await auth.api
      .createUser({
        headers: requestHeaders,
        body: {
          email: input.email.trim().toLowerCase(),
          name: input.display_name.trim(),
          role: "user",
          data: {
            emailVerified: false,
            trustedProvisioningOwner: identityOwnerToken(
              "staff_invitation",
              invitation.data.id,
            ),
          },
        },
      })
      .catch((error: unknown) => {
        const message =
          error instanceof Error ? error.message.toLowerCase() : "";
        if (
          message.includes("exist") ||
          message.includes("duplicate") ||
          message.includes("unique")
        ) {
          throw new Error("INVITATION_IDENTITY_CONFLICT");
        }
        throw error;
      });
    const ownershipClient = await getServerPool().connect();
    try {
      await ownershipClient.query("BEGIN");
      await claimIdentityOwnership(ownershipClient, {
        operation: "staff_invitation",
        operationID: invitation.data.id,
        authUserID: created.user.id,
        invitationID: invitation.data.id,
      });
      await ownershipClient.query("COMMIT");
    } catch (error) {
      await ownershipClient.query("ROLLBACK").catch(() => undefined);
      throw error;
    } finally {
      ownershipClient.release();
    }
    const linked = await goRequest<InvitationResponse>(
      `api/v1/staff-invitations/${invitation.data.id}/link`,
      "POST",
      assertion.token,
      { auth_user_id: created.user.id },
    );
    if (!linked.response.ok || !linked.body)
      throw new Error("INVITATION_LINK_FAILED");

    const internalHeaders = new Headers(requestHeaders);
    internalHeaders.set("origin", process.env.BETTER_AUTH_URL ?? "");
    internalHeaders.set("sec-fetch-site", "same-origin");
    internalHeaders.set("content-type", "application/json");
    await auth.api.signInMagicLink({
      headers: internalHeaders,
      body: {
        email: input.email.trim().toLowerCase(),
        name: input.display_name.trim(),
        callbackURL: "/accept-invitation",
        newUserCallbackURL: "/accept-invitation",
        errorCallbackURL: "/accept-invitation?error=INVALID_INVITATION",
        metadata: { invitation_id: invitation.data.id },
      },
    });
    const sent = await goRequest<{ data: { state: string } }>(
      `api/v1/staff-invitations/${invitation.data.id}/sent`,
      "POST",
      assertion.token,
      {},
    );
    if (!sent.response.ok) throw new Error("INVITATION_SEND_STATE_FAILED");
    return invitation;
  } catch (error) {
    await goRequest(
      `api/v1/staff-invitations/${invitation.data.id}/fail`,
      "POST",
      assertion.token,
      {
        code:
          error instanceof Error
            ? error.message.slice(0, 80)
            : "PROVISIONING_FAILED",
      },
    ).catch(() => undefined);
    throw error;
  }
}
