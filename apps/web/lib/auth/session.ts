import "server-only";
import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import { PERMISSIONS, type Session } from "./types";
import {
  SESSION_COOKIE,
  devAuthEnabled,
  parseSessionCookie,
} from "./session-cookie";

export async function getSession(): Promise<Session | null> {
  // Fail closed before reading the cookie. This keeps production builds from
  // ever honoring the unsigned development session, even if one is forged.
  if (!devAuthEnabled()) return null;

  const raw = (await cookies()).get(SESSION_COOKIE)?.value;
  return parseSessionCookie(raw, {
    devAuthEnabled: true,
    allowedPermissions: PERMISSIONS,
  });
}

export async function requireSession(): Promise<Session> {
  const session = await getSession();
  if (!session) redirect("/login");
  return session;
}
