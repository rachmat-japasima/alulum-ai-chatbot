import type { Permission, Session } from "./types";

export const SESSION_COOKIE = "alulum_session";
export const SESSION_TTL_MS = 8 * 60 * 60 * 1000;

type DevAuthEnv = {
  NODE_ENV?: string;
  ALULUM_DEV_AUTH?: string;
};

/**
 * Development-only authentication switch. Production is always false.
 * Development requires an explicit opt-in so the bearer bridge is never
 * enabled by accident on a shared host or tunnel.
 */
export function devAuthEnabled(env: DevAuthEnv = process.env): boolean {
  if (env.NODE_ENV === "production") return false;
  const flag = env.ALULUM_DEV_AUTH?.trim().toLowerCase();
  return flag === "true" || flag === "1" || flag === "yes" || flag === "on";
}

// ponytail: unsigned, dev-only session. Replace with the ADR-008 auth
// mechanism before any production deployment.
export function devSession(
  email: string,
  permissions: readonly Permission[],
  now: number = Date.now(),
): Session {
  return {
    user: { id: "dev-user", name: "Admin Pengembangan", email },
    permissions: [...permissions],
    dev: true,
    expiresAt: now + SESSION_TTL_MS,
  };
}

/**
 * Fail-closed session parser. The cookie is unsigned, so it is only honored
 * when development auth is enabled. Production therefore rejects every
 * development cookie, forged or not.
 */
export function parseSessionCookie(
  raw: string | undefined,
  options: {
    devAuthEnabled: boolean;
    allowedPermissions: readonly string[];
    now?: number;
  },
): Session | null {
  if (!options.devAuthEnabled || !raw) return null;

  const now = options.now ?? Date.now();

  try {
    const parsed = JSON.parse(decodeURIComponent(raw)) as Partial<Session>;
    const user = parsed.user;

    if (
      parsed.dev !== true ||
      !user ||
      typeof user.id !== "string" ||
      user.id.length === 0 ||
      typeof user.name !== "string" ||
      user.name.length === 0 ||
      typeof user.email !== "string" ||
      user.email.length === 0 ||
      typeof parsed.expiresAt !== "number" ||
      !Number.isFinite(parsed.expiresAt) ||
      parsed.expiresAt <= now ||
      !Array.isArray(parsed.permissions)
    ) {
      return null;
    }

    const permissions = Array.from(
      new Set(
        parsed.permissions.filter(
          (permission): permission is Permission =>
            typeof permission === "string" &&
            options.allowedPermissions.includes(permission),
        ),
      ),
    );

    return {
      user: { id: user.id, name: user.name, email: user.email },
      permissions,
      dev: true,
      expiresAt: parsed.expiresAt,
    };
  } catch {
    return null;
  }
}
