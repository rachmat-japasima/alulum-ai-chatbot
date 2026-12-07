import "server-only";

import { headers } from "next/headers";
import { getServerAuth } from "@/lib/auth/server-auth";
import {
  ConversationApiError,
  conversationApiError,
  parseConversationDetail,
  parseConversationPage,
  parseEducationUnits,
  type Conversation,
  type ConversationPage,
  type EducationUnit,
} from "./conversations.ts";

/**
 * Server-side reads of the Go API using the short-lived identity assertion.
 * The browser never supplies identity; the Go API remains the authorization
 * boundary for every call.
 */

function upstreamURL(path: string): URL {
  const base = process.env.GO_API_INTERNAL_URL?.trim();
  if (!base) {
    throw new ConversationApiError(
      "API aplikasi belum dikonfigurasi.",
      503,
      "API_UNAVAILABLE",
    );
  }
  return new URL(`/api/v1${path}`, base.endsWith("/") ? base : `${base}/`);
}

async function upstreamGet(path: string): Promise<unknown> {
  const requestHeaders = await headers();
  const assertion = await getServerAuth()
    .api.getToken({ headers: requestHeaders })
    .catch(() => null);
  if (!assertion) {
    throw new ConversationApiError(
      "Autentikasi tidak tersedia.",
      503,
      "AUTH_UNAVAILABLE",
    );
  }

  let response: Response;
  try {
    response = await fetch(upstreamURL(path), {
      headers: {
        accept: "application/json",
        authorization: `Bearer ${assertion.token}`,
      },
      cache: "no-store",
    });
  } catch {
    throw new ConversationApiError(
      "API aplikasi tidak tersedia.",
      503,
      "API_UNAVAILABLE",
    );
  }

  const body: unknown = await response.json().catch(() => null);
  if (!response.ok) throw conversationApiError(response.status, body);
  return body;
}

export async function listConversations(params: {
  limit: number;
  offset: number;
  educationUnitId?: string;
}): Promise<ConversationPage> {
  const search = new URLSearchParams({
    limit: String(params.limit),
    offset: String(params.offset),
  });
  if (params.educationUnitId) {
    search.set("education_unit_id", params.educationUnitId);
  }
  return parseConversationPage(
    await upstreamGet(`/conversations?${search.toString()}`),
  );
}

export async function getConversation(id: string): Promise<Conversation> {
  return parseConversationDetail(
    await upstreamGet(`/conversations/${encodeURIComponent(id)}`),
  );
}

export async function listEducationUnits(): Promise<EducationUnit[]> {
  return parseEducationUnits(
    await upstreamGet("/education-units?status=active&limit=100"),
  );
}
