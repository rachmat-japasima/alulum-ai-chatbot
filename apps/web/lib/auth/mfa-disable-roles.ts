import { MfaDisableError } from "./mfa-disable-input.ts";

export type ActiveRole = { role_key: string };

function unavailable(): MfaDisableError {
  return new MfaDisableError(
    "MFA_DISABLE_UNAVAILABLE",
    503,
    "MFA disable is unavailable.",
  );
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

/**
 * Maps Go authority responses for `GET /api/v1/auth/me`.
 *
 * A valid session whose mandatory role lacks MFA receives 403 MFA_REQUIRED
 * before roles are returned; that must stay a role denial, not an outage.
 * Missing/malformed data or other Go errors remain 503 unavailable.
 */
export function activeRolesFromGoResponse(
  status: number,
  body: unknown,
): ActiveRole[] {
  const data = isRecord(body) && isRecord(body.data) ? body.data : null;
  if (data && Array.isArray(data.roles)) {
    const roles = data.roles.filter(
      (role): role is ActiveRole =>
        isRecord(role) && typeof role.role_key === "string",
    );
    if (roles.length !== data.roles.length) throw unavailable();
    return roles;
  }
  if (
    status === 403 &&
    isRecord(body) &&
    isRecord(body.error) &&
    body.error.code === "MFA_REQUIRED"
  ) {
    throw new MfaDisableError(
      "MFA_REQUIRED_BY_ROLE",
      403,
      "MFA is required for this role.",
    );
  }
  throw unavailable();
}
