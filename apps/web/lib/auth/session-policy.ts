export type SessionPolicyInput = {
  createdAt: Date | string;
  lastActivityAt?: Date | string | null;
};

export const SESSION_IDLE_MS = 30 * 60 * 1000;
export const SESSION_ABSOLUTE_MS = 12 * 60 * 60 * 1000;

export function sessionPolicy(
  session: SessionPolicyInput,
  now = Date.now(),
): { valid: boolean; shouldTouch: boolean; idleExpired: boolean; absoluteExpired: boolean } {
  const createdAt = new Date(session.createdAt).getTime();
  const lastActivityAt = session.lastActivityAt
    ? new Date(session.lastActivityAt).getTime()
    : createdAt;
  const absoluteExpired = !Number.isFinite(createdAt) || createdAt + SESSION_ABSOLUTE_MS <= now;
  const idleExpired = !Number.isFinite(lastActivityAt) || lastActivityAt + SESSION_IDLE_MS <= now;
  return {
    valid: !absoluteExpired && !idleExpired,
    shouldTouch: now - lastActivityAt >= 60_000,
    idleExpired,
    absoluteExpired,
  };
}
