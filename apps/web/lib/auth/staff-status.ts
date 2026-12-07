import "server-only";

import { getServerAuth, getSessionFromHeaders } from "./server-auth";
import { sendSecurityEmail } from "./email";
import { isTrustedBFFMutation } from "../bff/policy";

type StaffStatusInput = {
  target_user_id: string;
  status: "active" | "inactive";
  current_password: string;
};

type GoStatusResponse = {
  data: {
    user_id: string;
    auth_user_id: string;
    email: string;
    status: string;
  };
};

function goURL(path: string): URL {
  const base = process.env.GO_API_INTERNAL_URL?.trim();
  if (!base) throw new Error("API_UNAVAILABLE");
  return new URL(path, base.endsWith("/") ? base : `${base}/`);
}

export async function setStaffStatus(
  request: Request,
  input: StaffStatusInput,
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
  const response = await fetch(
    goURL(`api/v1/staff/${input.target_user_id}/status`),
    {
      method: "POST",
      cache: "no-store",
      headers: {
        authorization: `Bearer ${assertion.token}`,
        accept: "application/json",
        "content-type": "application/json",
      },
      body: JSON.stringify({ status: input.status }),
    },
  );
  const body = (await response
    .json()
    .catch(() => null)) as GoStatusResponse | null;
  if (!response.ok || !body) {
    if (response.status === 403) throw new Error("FORBIDDEN");
    if (response.status === 409) throw new Error("LAST_SUPER_ADMIN");
    if (response.status === 400) throw new Error("INVALID_STAFF_TARGET");
    throw new Error("STAFF_STATUS_UNAVAILABLE");
  }
  if (input.status === "inactive") {
    await auth.api.banUser({
      headers: request.headers,
      body: {
        userId: body.data.auth_user_id,
        banReason: "administrative deactivation",
      },
    });
    await auth.api.revokeUserSessions({
      headers: request.headers,
      body: { userId: body.data.auth_user_id },
    });
  } else {
    await auth.api.unbanUser({
      headers: request.headers,
      body: { userId: body.data.auth_user_id },
    });
  }
  await sendSecurityEmail({
    to: body.data.email,
    subject:
      input.status === "active"
        ? "Akses Al-Ulum diaktifkan"
        : "Akses Al-Ulum dinonaktifkan",
    text:
      input.status === "active"
        ? "Akun staf Anda telah diaktifkan kembali oleh Super Admin."
        : "Akun staf Anda telah dinonaktifkan dan semua sesi telah dicabut.",
    category: `account_${input.status}`,
  });
  await sendSecurityEmail({
    to: session.user.email,
    subject: "Status akun staf diubah",
    text: `Status akun ${body.data.email} diubah menjadi ${input.status}.`,
    category: "account_status_changed",
  });
}
