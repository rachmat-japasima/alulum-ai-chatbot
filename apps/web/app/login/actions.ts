"use server";

import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import {
  SESSION_COOKIE,
  SESSION_TTL_MS,
  devAuthEnabled,
  devSession,
} from "@/lib/auth/session-cookie";
import { PERMISSIONS } from "@/lib/auth/types";

/**
 * Login form action. Production authentication is blocked on ADR-008; until
 * it is decided this only establishes a local, unsigned development session.
 */
export async function login(
  _previous: string | null,
  formData: FormData,
): Promise<string | null> {
  const email = String(formData.get("email") ?? "")
    .trim()
    .toLowerCase();

  if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) {
    return "Masukkan alamat email yang valid.";
  }

  if (!devAuthEnabled()) {
    return "Autentikasi produksi belum diimplementasikan (ADR-008 masih terbuka).";
  }

  // The password is intentionally not evaluated until ADR-008 lands.
  const session = devSession(email, PERMISSIONS);
  (await cookies()).set(
    SESSION_COOKIE,
    encodeURIComponent(JSON.stringify(session)),
    {
      httpOnly: true,
      sameSite: "lax",
      secure: process.env.NODE_ENV === "production",
      path: "/",
      maxAge: SESSION_TTL_MS / 1000,
    },
  );

  redirect("/dashboard");
}

export async function logout(): Promise<void> {
  (await cookies()).delete(SESSION_COOKIE);
  redirect("/login");
}
