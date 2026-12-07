import "server-only";

import { headers } from "next/headers";
import { createAppAuth, readAppAuthConfig, type AppAuth } from "./better-auth";
import { sessionPolicy } from "./session-policy";
import {
  closeServerPoolForTests,
  getServerPool as getDatabasePool,
} from "./server-db";
import {
  beginSecurityAudit,
  settleSecurityAudit,
  type SecurityAuditActorContext,
} from "./audit";
import {
  anonymousSecurityAuditActor,
  authenticatedSecurityAuditActor,
} from "./audit-actor";

type ServerAuth = {
  auth: AppAuth;
  close: () => Promise<void>;
};

let serverAuth: ServerAuth | null = null;

export function getServerAuth(): AppAuth {
  if (serverAuth) return serverAuth.auth;
  const instance = createAppAuth(readAppAuthConfig(), getDatabasePool());
  serverAuth = {
    auth: instance.auth,
    close: async () => {
      await closeServerPoolForTests();
    },
  };
  return instance.auth;
}

export { getServerPool } from "./server-db";
export { anonymousSecurityAuditActor } from "./audit-actor";

export async function securityAuditActorFromSession(session: {
  user: { id: string };
  session: { id: string };
}): Promise<SecurityAuditActorContext> {
  const result = await getDatabasePool().query<{
    application_user_id: string;
    organization_id: string;
  }>(
    `SELECT id AS application_user_id, organization_id
     FROM users
     WHERE auth_user_id = $1 AND status = 'active' AND deleted_at IS NULL`,
    [session.user.id],
  );
  const identity = result.rows[0];
  if (result.rows.length !== 1 || !identity) {
    throw new Error("AUDIT_ACTOR_IDENTITY_NOT_FOUND");
  }
  return authenticatedSecurityAuditActor(session, identity);
}

export async function resolveSecurityAuditActor(
  request: Request,
): Promise<SecurityAuditActorContext> {
  const session = await getSessionFromHeaders(request.headers);
  return session
    ? securityAuditActorFromSession(session)
    : anonymousSecurityAuditActor();
}

export async function getSessionFromHeaders(
  requestHeaders: Headers,
  now = Date.now(),
) {
  const auth = getServerAuth();
  const session = await auth.api.getSession({ headers: requestHeaders });
  if (!session) return null;

  const policy = sessionPolicy(session.session, now);
  if (!policy.valid) {
    const actor = await securityAuditActorFromSession(session);
    let audit;
    try {
      audit = await beginSecurityAudit(
        new Request("https://internal.invalid/session-expired", {
          headers: requestHeaders,
        }),
        {
          eventType: "authentication.session.expired",
          actorUserID: actor.actorUserID,
          actorAuthSubject: actor.actorAuthSubject,
          organizationID: actor.organizationID,
          sessionID: actor.sessionID,
          actorResolution: "system",
          targetType: "session",
          targetID: session.session.id,
          metadata: {
            idle_expired: policy.idleExpired,
            absolute_expired: policy.absoluteExpired,
          },
        },
      );
    } catch {
      console.error(
        JSON.stringify({
          event: "security_audit_unavailable",
          operation: "session_expiry_revocation",
        }),
      );
      return null;
    }
    try {
      await auth.api.signOut({ headers: requestHeaders });
      await settleSecurityAudit(audit, {
        outcome: "success",
        actorUserID: actor.actorUserID,
        actorAuthSubject: actor.actorAuthSubject,
        organizationID: actor.organizationID,
        sessionID: actor.sessionID,
        actorResolution: "system",
        targetType: "session",
        targetID: session.session.id,
        metadata: {
          idle_expired: policy.idleExpired,
          absolute_expired: policy.absoluteExpired,
        },
      });
    } catch (error) {
      await settleSecurityAudit(audit, {
        outcome: "failure",
        actorUserID: actor.actorUserID,
        actorAuthSubject: actor.actorAuthSubject,
        organizationID: actor.organizationID,
        sessionID: actor.sessionID,
        actorResolution: "system",
        targetType: "session",
        targetID: session.session.id,
        failureCode:
          error instanceof Error ? error.message.slice(0, 80) : "SIGN_OUT_FAILED",
      });
    }
    return null;
  }

  if (policy.shouldTouch) {
    await auth.api.updateSession({
      headers: requestHeaders,
      body: { lastActivityAt: new Date(now) },
    });
    session.session.lastActivityAt = new Date(now);
  }
  return session;
}

export async function getRequestSession(now = Date.now()) {
  return getSessionFromHeaders(await headers(), now);
}

export async function closeServerAuthForTests(): Promise<void> {
  if (!serverAuth) return;
  const current = serverAuth;
  serverAuth = null;
  await current.close();
}
