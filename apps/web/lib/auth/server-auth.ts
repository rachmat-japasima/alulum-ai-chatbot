import "server-only";

import { headers } from "next/headers";
import { createAppAuth, readAppAuthConfig, type AppAuth } from "./better-auth";
import { sessionPolicy } from "./session-policy";
import type { Pool } from "pg";

type ServerAuth = {
  auth: AppAuth;
  pool: Pool;
  close: () => Promise<void>;
};

let serverAuth: ServerAuth | null = null;

export function getServerAuth(): AppAuth {
  if (serverAuth) return serverAuth.auth;
  const instance = createAppAuth(readAppAuthConfig());
  serverAuth = {
    auth: instance.auth,
    pool: instance.pool,
    close: async () => {
      await instance.pool.end();
    },
  };
  return instance.auth;
}

export function getServerPool(): Pool {
  getServerAuth();
  return serverAuth!.pool;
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
    await auth.api.signOut({ headers: requestHeaders }).catch(() => undefined);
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
