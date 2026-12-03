import "server-only";
import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import { PERMISSIONS, type Permission, type Session } from "./types";

export const SESSION_COOKIE = "alulum_session";

/**
 * Dev-only login. Enabled outside production unless explicitly disabled.
 * Production authentication is blocked on ADR-008.
 */
export function devAuthEnabled(): boolean {
  // Never allow the unsigned dev session in a production build.
  if (process.env.NODE_ENV === "production") return false;
  const flag = process.env.ALULUM_DEV_AUTH?.trim().toLowerCase();
  return flag !== "false" && flag !== "0";
}

// ponytail: unsigned, dev-only session. Replace with the ADR-008 auth
// mechanism before any production deployment.
export function devSession(email = "dev@alulum.local"): Session {
  return {
    user: { id: "dev-user", name: "Admin Pengembangan", email },
    permissions: [...PERMISSIONS],
    dev: true,
  };
}

export async function getSession(): Promise<Session | null> {
  const raw = (await cookies()).get(SESSION_COOKIE)?.value;
  if (!raw) return null;

  try {
    const parsed = JSON.parse(decodeURIComponent(raw)) as Partial<Session>;
    const user = parsed.user;
    if (
      !user ||
      typeof user.id !== "string" ||
      typeof user.name !== "string" ||
      typeof user.email !== "string" ||
      !Array.isArray(parsed.permissions)
    ) {
      return null;
    }

    const permissions = parsed.permissions.filter((permission): permission is Permission =>
      (PERMISSIONS as readonly string[]).includes(permission),
    );

    return { user, permissions, dev: parsed.dev === true };
  } catch {
    return null;
  }
}

export async function requireSession(): Promise<Session> {
  const session = await getSession();
  if (!session) redirect("/login");
  return session;
}
