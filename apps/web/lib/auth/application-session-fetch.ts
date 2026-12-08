import { UPSTREAM_TIMEOUT_MS } from "../api/timeout.ts";
import type { Session } from "./types.ts";

export type GoErrorResponse = { error?: { code?: string } };

export type GoSessionResponse = {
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

export type ApplicationSessionState =
  | { status: "authenticated"; session: Session }
  | { status: "unauthenticated" }
  | { status: "mfa_required" }
  | { status: "onboarding_required" }
  | { status: "forbidden" }
  | { status: "unavailable" };

export type ApplicationSessionFetchResult =
  | { ok: true; body: unknown }
  | { ok: false; code?: string };

function upstreamURL(path: string): URL {
  const base = process.env.GO_API_INTERNAL_URL?.trim();
  if (!base) throw new Error("GO_API_INTERNAL_URL is required");
  return new URL(path, base.endsWith("/") ? base : `${base}/`);
}

/**
 * Bounded `/auth/me` fetch. Timeout and transport failures become an
 * unavailable result, never an unhandled rejection.
 */
export async function fetchApplicationSession(
  token: string,
  timeoutMs = UPSTREAM_TIMEOUT_MS,
): Promise<ApplicationSessionFetchResult> {
  try {
    const response = await fetch(upstreamURL("api/v1/auth/me"), {
      headers: {
        accept: "application/json",
        authorization: `Bearer ${token}`,
      },
      cache: "no-store",
      signal: AbortSignal.timeout(timeoutMs),
    });
    if (response.ok) return { ok: true, body: await response.json() };
    const body = (await response.json().catch(() => ({}))) as GoErrorResponse;
    return { ok: false, code: body.error?.code };
  } catch {
    return { ok: false };
  }
}

export function applicationSessionErrorState(
  code: string | undefined,
): ApplicationSessionState {
  switch (code) {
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
