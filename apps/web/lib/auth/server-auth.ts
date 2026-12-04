import "server-only";

import { headers } from "next/headers";
import { createAppAuth, readAppAuthConfig, type AppAuth } from "./better-auth";
import { sessionPolicy } from "./session-policy";
import {
  closeServerPoolForTests,
  getServerPool as getDatabasePool,
} from "./server-db";
import { beginSecurityAudit, settleSecurityAudit } from "./audit";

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

export async function getSessionFromHeaders(
  requestHeaders: Headers,
  now = Date.now(),
) {
  const auth = getServerAuth();
  const session = await auth.api.getSession({ headers: requestHeaders });
  if (!session) return null;

  const policy = sessionPolicy(session.session, now);
  if (!policy.valid) {
    let audit;
    try {
      audit = await beginSecurityAudit(
        new Request("https://internal.invalid/session-expired", {
          headers: requestHeaders,
        }),
        {
          eventType: "authentication.session.expired",
          actorAuthSubject: session.user.id,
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
        actorAuthSubject: session.user.id,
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
        actorAuthSubject: session.user.id,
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
