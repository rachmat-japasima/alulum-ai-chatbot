"use server";

import { headers } from "next/headers";
import { redirect } from "next/navigation";
import { getServerAuth } from "@/lib/auth/server-auth";

export async function logout(): Promise<void> {
  const result = await getServerAuth()
    .api.signOut({ headers: await headers() })
    .catch(() => null);
  console.info(
    JSON.stringify({
      event: "authentication_session_signed_out",
      success: result?.success === true,
    }),
  );
  redirect("/login");
}
