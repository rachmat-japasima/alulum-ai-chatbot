import "server-only";

import { getServerAuth, getServerPool, getSessionFromHeaders } from "./server-auth";
import { sendSecurityEmail } from "./email";
import { canManageOptionalMfa } from "./mfa-policy";
import { UPSTREAM_TIMEOUT_MS } from "../api/timeout.ts";
import { disableTwoFactorRecordsWithPool } from "./mfa-disable-store";

import {
  MfaDisableError,
  parseMfaDisableInput,
  type MfaDisableInput,
  type MfaDisableMethod,
} from "./mfa-disable-input";
export { MfaDisableError, parseMfaDisableInput };
export type { MfaDisableInput, MfaDisableMethod };

export async function disableTwoFactorRecords(
  authUserID: string,
  currentSessionID: string,
): Promise<number> {
  return disableTwoFactorRecordsWithPool(
    getServerPool(),
    authUserID,
    currentSessionID,
  );
}

async function activeRolesFromGo(
  request: Request,
): Promise<Array<{ role_key: string }>> {
  const auth = getServerAuth();
  let token: string;
  try {
    const assertion = await auth.api.getToken({ headers: request.headers });
    token = assertion.token;
  } catch {
    throw new MfaDisableError(
      "MFA_DISABLE_UNAVAILABLE",
      503,
      "MFA disable is unavailable.",
    );
  }
  const base = process.env.GO_API_INTERNAL_URL?.trim();
  if (!base) {
    throw new MfaDisableError(
      "MFA_DISABLE_UNAVAILABLE",
      503,
      "MFA disable is unavailable.",
    );
  }
  let response: Response;
  try {
    response = await fetch(
      new URL("api/v1/auth/me", base.endsWith("/") ? base : `${base}/`),
      {
        cache: "no-store",
        headers: {
          authorization: `Bearer ${token}`,
          accept: "application/json",
        },
        signal: AbortSignal.timeout(UPSTREAM_TIMEOUT_MS),
      },
    );
  } catch {
    throw new MfaDisableError(
      "MFA_DISABLE_UNAVAILABLE",
      503,
      "MFA disable is unavailable.",
    );
  }
  const body = (await response.json().catch(() => null)) as {
    data?: { roles?: unknown };
  } | null;
  if (!response.ok || !body?.data || !Array.isArray(body.data.roles)) {
    throw new MfaDisableError(
      "MFA_DISABLE_UNAVAILABLE",
      503,
      "MFA disable is unavailable.",
    );
  }
  const roles = body.data.roles.filter(
    (role): role is { role_key: string } =>
      Boolean(role) &&
      typeof role === "object" &&
      typeof (role as { role_key?: unknown }).role_key === "string",
  );
  if (roles.length !== body.data.roles.length) {
    throw new MfaDisableError(
      "MFA_DISABLE_UNAVAILABLE",
      503,
      "MFA disable is unavailable.",
    );
  }
  return roles;
}

export async function disableOwnMfa(
  request: Request,
  session: NonNullable<Awaited<ReturnType<typeof getSessionFromHeaders>>>,
  input: MfaDisableInput,
): Promise<{ revoked_other_sessions: number }> {
  const roles = await activeRolesFromGo(request);
  if (!canManageOptionalMfa(roles)) {
    throw new MfaDisableError(
      "MFA_REQUIRED_BY_ROLE",
      403,
      "MFA is required for this role.",
    );
  }
  const auth = getServerAuth();
  try {
    await auth.api.verifyPassword({
      headers: request.headers,
      body: { password: input.current_password },
    });
  } catch {
    throw new MfaDisableError(
      "CURRENT_PASSWORD_INVALID",
      401,
      "Current password is invalid.",
    );
  }
  if (session.user.twoFactorEnabled !== true) {
    throw new MfaDisableError("MFA_NOT_ENABLED", 409, "MFA is not enabled.");
  }
  try {
    if (input.method === "totp") {
      await auth.api.verifyTOTP({
        headers: request.headers,
        body: { code: input.code, trustDevice: false },
      });
    } else {
      await auth.api.verifyBackupCode({
        headers: request.headers,
        body: { code: input.code, disableSession: true },
      });
    }
  } catch {
    throw new MfaDisableError("INVALID_MFA_CODE", 401, "MFA code is invalid.");
  }

  const revokedOtherSessions = await disableTwoFactorRecords(
    session.user.id,
    session.session.id,
  );
  try {
    await sendSecurityEmail({
      to: session.user.email,
      subject: "MFA akun Al-Ulum dinonaktifkan",
      text: `MFA untuk akun Anda telah dinonaktifkan menggunakan ${
        input.method === "totp" ? "kode authenticator" : "kode pemulihan"
      }. Semua sesi lain telah dikeluarkan. Jika Anda tidak melakukan tindakan ini, segera atur ulang kata sandi atau hubungi administrator.`,
      category: "mfa_disabled",
    });
  } catch (error) {
    console.error(
      JSON.stringify({
        event: "mfa_disable_email_failed",
        error_code:
          error instanceof Error ? error.message.slice(0, 80) : "EMAIL_FAILED",
      }),
    );
  }
  return { revoked_other_sessions: revokedOtherSessions };
}
