import "server-only";

import { randomBytes } from "node:crypto";
import {
  getServerAuth,
  getServerPool,
  getSessionFromHeaders,
} from "./server-auth";
import { sendSecurityEmail } from "./email";
import { isTrustedBFFMutation } from "../bff/policy";

type RecoveryInput = {
  target_user_id: string;
  current_password: string;
  reason: string;
};

type RecoveryResponse = {
  data: {
    id: string;
    target_auth_user_id: string;
    target_email: string;
  };
};

function apiURL(path: string): URL {
  const base = process.env.GO_API_INTERNAL_URL?.trim();
  if (!base) throw new Error("API_UNAVAILABLE");
  return new URL(path, base.endsWith("/") ? base : `${base}/`);
}

async function goRecovery(
  request: Request,
  assertion: string,
  path: string,
  body: unknown,
): Promise<Response> {
  return fetch(apiURL(path), {
    method: "POST",
    cache: "no-store",
    redirect: "manual",
    headers: {
      authorization: `Bearer ${assertion}`,
      accept: "application/json",
      "content-type": "application/json",
    },
    body: JSON.stringify(body),
    signal: request.signal,
  });
}

export async function resetStaffMFA(
  request: Request,
  input: RecoveryInput,
): Promise<void> {
  if (!isTrustedBFFMutation(request)) throw new Error("ORIGIN_FORBIDDEN");
  const auth = getServerAuth();
  const session = await getSessionFromHeaders(request.headers);
  if (!session) throw new Error("UNAUTHENTICATED");
  await auth.api
    .verifyPassword({
      headers: request.headers,
      body: { password: input.current_password },
    })
    .catch(() => {
      throw new Error("CURRENT_PASSWORD_INVALID");
    });
  const assertion = await auth.api.getToken({ headers: request.headers });
  const preparedResponse = await goRecovery(
    request,
    assertion.token,
    "api/v1/auth/recovery/mfa",
    {
      target_user_id: input.target_user_id,
      reason: input.reason,
    },
  );
  const prepared = (await preparedResponse
    .json()
    .catch(() => null)) as RecoveryResponse | null;
  if (!preparedResponse.ok || !prepared) {
    if (preparedResponse.status === 409)
      throw new Error("RECOVERY_ALREADY_ACTIVE");
    if (preparedResponse.status === 403) throw new Error("FORBIDDEN");
    if (preparedResponse.status === 400)
      throw new Error("INVALID_RECOVERY_TARGET");
    throw new Error("RECOVERY_UNAVAILABLE");
  }

  const temporaryPassword = `Tmp-${randomBytes(48).toString("base64url")}`;
  try {
    await auth.api.setUserPassword({
      headers: request.headers,
      body: {
        userId: prepared.data.target_auth_user_id,
        newPassword: temporaryPassword,
      },
    });
    const client = await getServerPool().connect();
    try {
      await client.query("BEGIN");
      await client.query('DELETE FROM auth.session WHERE "userId" = $1', [
        prepared.data.target_auth_user_id,
      ]);
      await client.query('DELETE FROM auth."twoFactor" WHERE "userId" = $1', [
        prepared.data.target_auth_user_id,
      ]);
      await client.query(
        'UPDATE auth."user" SET "twoFactorEnabled" = false, "updatedAt" = now() WHERE id = $1',
        [prepared.data.target_auth_user_id],
      );
      await client.query(
        `UPDATE users
         SET auth_onboarding_completed_at = NULL, updated_at = now()
         WHERE auth_user_id = $1`,
        [prepared.data.target_auth_user_id],
      );
      await client.query("COMMIT");
    } catch (error) {
      await client.query("ROLLBACK").catch(() => undefined);
      throw error;
    } finally {
      client.release();
    }

    await auth.api.requestPasswordReset({
      headers: request.headers,
      body: {
        email: prepared.data.target_email,
        redirectTo: "/reset-password",
      },
    });
    await sendSecurityEmail({
      to: session.user.email,
      subject: "Pemulihan MFA staf dijalankan",
      text: `MFA untuk akun ${prepared.data.target_email} telah direset. Semua sesi target dicabut dan email pemulihan kata sandi dikirim.`,
      category: "mfa_recovery_requested",
    });
    const finalized = await goRecovery(
      request,
      assertion.token,
      `api/v1/auth/recovery/mfa/${prepared.data.id}/transition`,
      { state: "completed", failure_code: "" },
    );
    if (!finalized.ok) throw new Error("RECOVERY_FINALIZE_FAILED");
  } catch (error) {
    await goRecovery(
      request,
      assertion.token,
      `api/v1/auth/recovery/mfa/${prepared.data.id}/transition`,
      {
        state: "failed",
        failure_code:
          error instanceof Error
            ? error.message.slice(0, 80)
            : "RECOVERY_FAILED",
      },
    ).catch(() => undefined);
    throw error;
  }
}
