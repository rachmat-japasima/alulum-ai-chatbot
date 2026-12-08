import "server-only";

import { cache } from "react";
import { headers } from "next/headers";
import { redirect } from "next/navigation";
import type { Session } from "./types";
import { getRequestSession, getServerAuth } from "./server-auth";
import {
  applicationSessionErrorState,
  fetchApplicationSession,
  type ApplicationSessionState,
  type GoSessionResponse,
} from "./application-session-fetch";

export type { ApplicationSessionState } from "./application-session-fetch";

async function loadApplicationSessionState(): Promise<ApplicationSessionState> {
  let current;
  try {
    current = await getRequestSession();
  } catch {
    return { status: "unavailable" };
  }
  if (!current) return { status: "unauthenticated" };

  const requestHeaders = await headers();
  const assertion = await getServerAuth()
    .api.getToken({ headers: requestHeaders })
    .catch(() => null);
  if (!assertion) return { status: "unavailable" };

  const result = await fetchApplicationSession(assertion.token);
  if (!result.ok) return applicationSessionErrorState(result.code);

  const body = result.body as GoSessionResponse;
  return {
    status: "authenticated",
    session: {
      user: {
        id: body.data.user.id,
        name: body.data.user.display_name,
        email: body.data.user.email,
      },
      roles: body.data.roles.map(
        ({ role_key, scope_type, education_unit_ids, permissions }) => ({
          role_key,
          scope_type,
          education_unit_ids: education_unit_ids ?? [],
          permissions: permissions as Session["permissions"],
        }),
      ),
      permissions: body.data.permissions as Session["permissions"],
      dev: false,
      expiresAt: new Date(current.session.expiresAt).getTime(),
    },
  };
}

/**
 * Shared per-request load. Redirects and thrown errors stay in the callers so
 * the cached value is a plain state result.
 */
export const getApplicationSessionState = cache(loadApplicationSessionState);

export async function getApplicationSession(): Promise<Session | null> {
  const state = await getApplicationSessionState();
  return state.status === "authenticated" ? state.session : null;
}

export async function requireApplicationSession(): Promise<Session> {
  const state = await getApplicationSessionState();
  switch (state.status) {
    case "authenticated":
      return state.session;
    case "unauthenticated":
      redirect("/login");
    case "mfa_required":
      redirect("/login/mfa-setup");
    case "onboarding_required":
      redirect("/login/access-denied?reason=onboarding");
    case "forbidden":
      redirect("/login/access-denied?reason=forbidden");
    case "unavailable":
      throw new Error("Application authentication is unavailable");
  }
}
