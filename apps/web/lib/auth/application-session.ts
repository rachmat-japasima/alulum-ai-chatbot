import "server-only";

import { headers } from "next/headers";
import { redirect } from "next/navigation";
import type { Session } from "./types";
import { getRequestSession, getServerAuth } from "./server-auth";

type GoSessionResponse = {
  data: {
    user: { id: string; email: string; display_name: string };
    roles: Array<{
      role_key: string;
      scope_type: string;
      education_unit_ids?: string[];
      permissions: string[];
    }>;
    permissions: string[];
  };
};

type GoErrorResponse = {
  error?: { code?: string };
};

export type ApplicationSessionState =
  | { status: "authenticated"; session: Session }
  | { status: "unauthenticated" }
  | { status: "mfa_required" }
  | { status: "onboarding_required" }
  | { status: "forbidden" }
  | { status: "unavailable" };

function upstreamURL(path: string): URL {
  const base = process.env.GO_API_INTERNAL_URL?.trim();
  if (!base) throw new Error("GO_API_INTERNAL_URL is required");
  return new URL(path, base.endsWith("/") ? base : `${base}/`);
}

export async function getApplicationSessionState(): Promise<ApplicationSessionState> {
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

  let response: Response;
  try {
    response = await fetch(upstreamURL("api/v1/auth/me"), {
      headers: {
        accept: "application/json",
        authorization: `Bearer ${assertion.token}`,
      },
      cache: "no-store",
    });
  } catch {
    return { status: "unavailable" };
  }
  if (!response.ok) {
    const body = (await response.json().catch(() => ({}))) as GoErrorResponse;
    switch (body.error?.code) {
      case "MFA_REQUIRED":
        return { status: "mfa_required" };
      case "ONBOARDING_REQUIRED":
        return { status: "onboarding_required" };
      case "FORBIDDEN":
        return { status: "forbidden" };
      default:
        return { status: "unavailable" };
    }
  }
  const body = (await response.json()) as GoSessionResponse;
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
