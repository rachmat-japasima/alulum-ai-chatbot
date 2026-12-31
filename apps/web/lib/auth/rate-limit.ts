import "server-only";

import { createHmac } from "node:crypto";
import { getServerPool } from "./server-auth";
import { trustedClientIP } from "./audit";

type Limit = { windowSeconds: number; maximum: number };

const LIMITS: Record<string, Limit> = {
  sign_in: { windowSeconds: 60, maximum: 5 },
  mfa_verify: { windowSeconds: 60, maximum: 12 },
  password_reset_request: { windowSeconds: 15 * 60, maximum: 5 },
  password_reset_complete: { windowSeconds: 15 * 60, maximum: 10 },
  email_verification: { windowSeconds: 15 * 60, maximum: 5 },
  invitation: { windowSeconds: 60 * 60, maximum: 20 },
  mfa_recovery: { windowSeconds: 60 * 60, maximum: 5 },
  onboarding: { windowSeconds: 60, maximum: 10 },
  staff_status: { windowSeconds: 60 * 60, maximum: 20 },
  mfa_disable: { windowSeconds: 15 * 60, maximum: 5 },
};

export class RateLimitExceededError extends Error {
  constructor() {
    super("RATE_LIMITED");
    this.name = "RateLimitExceededError";
  }
}

export class RateLimitUnavailableError extends Error {
  constructor() {
    super("RATE_LIMIT_UNAVAILABLE");
    this.name = "RateLimitUnavailableError";
  }
}

export function authRateLimitAction(path: string): string | null {
  if (path === "/api/auth/sign-in/email") return "sign_in";
  if (
    path.endsWith("/two-factor/verify-totp") ||
    path.endsWith("/two-factor/verify-backup-code")
  )
    return "mfa_verify";
  if (path === "/api/auth/request-password-reset")
    return "password_reset_request";
  if (path === "/api/auth/reset-password") return "password_reset_complete";
  if (path === "/api/auth/send-verification-email") return "email_verification";
  return null;
}

export async function enforceRateLimit(
  request: Request,
  action: keyof typeof LIMITS,
  subject = "",
): Promise<void> {
  const policy = LIMITS[action];
  const secret = process.env.BETTER_AUTH_SECRET;
  if (!policy || !secret) throw new RateLimitUnavailableError();
  const identity = `${action}\0${trustedClientIP(request)}\0${subject.toLowerCase()}`;
  const key = createHmac("sha256", secret).update(identity).digest();
  const now = Date.now();
  const windowMilliseconds = policy.windowSeconds * 1000;
  const windowStart = new Date(
    Math.floor(now / windowMilliseconds) * windowMilliseconds,
  );
  const expiresAt = new Date(windowStart.getTime() + windowMilliseconds);
  try {
    const result = await getServerPool().query<{ request_count: number }>(
      `INSERT INTO auth_rate_limit_buckets (key_hash, window_started_at, request_count, expires_at)
       VALUES ($1, $2, 1, $3)
       ON CONFLICT (key_hash) DO UPDATE SET
         request_count = CASE
           WHEN auth_rate_limit_buckets.window_started_at < $2 THEN 1
           ELSE auth_rate_limit_buckets.request_count + 1
         END,
         window_started_at = CASE
           WHEN auth_rate_limit_buckets.window_started_at < $2 THEN $2
           ELSE auth_rate_limit_buckets.window_started_at
         END,
         expires_at = CASE
           WHEN auth_rate_limit_buckets.window_started_at < $2 THEN $3
           ELSE auth_rate_limit_buckets.expires_at
         END
       RETURNING request_count`,
      [key, windowStart, expiresAt],
    );
    if (
      (result.rows[0]?.request_count ?? policy.maximum + 1) > policy.maximum
    ) {
      throw new RateLimitExceededError();
    }
  } catch (error) {
    if (error instanceof RateLimitExceededError) throw error;
    throw new RateLimitUnavailableError();
  }
}
