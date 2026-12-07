import "server-only";

import { headers } from "next/headers";
import { getServerAuth, getSessionFromHeaders } from "@/lib/auth/server-auth";
import {
  ConversationApiError,
  parseConversationDetail,
  parseConversationPage,
  parseEducationUnits,
  type Conversation,
  type ConversationPage,
  type EducationUnit,
} from "./conversations.ts";
import { fetchUpstreamJson } from "./upstream.ts";

/**
 * Server-side reads of the Go API using the short-lived identity assertion.
 * The browser never supplies identity; the Go API remains the authorization
 * boundary for every call.
 */

const UNIT_PAGE_SIZE = 100;
// ponytail: bounded at 1000 units; raise the cap if a tenant ever exceeds it.
const MAX_UNIT_PAGES = 10;

export type EducationUnitList = {
  units: EducationUnit[];
  complete: boolean;
};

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

  let session;
  try {
    session = await getSessionFromHeaders(requestHeaders);
  } catch {
    throw new ConversationApiError(
      "Autentikasi tidak tersedia.",
      503,
      "AUTH_UNAVAILABLE",
    );
  }
  if (!session) {
    throw new ConversationApiError(
      "Sesi tidak valid.",
      401,
      "UNAUTHENTICATED",
    );
  }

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

  return fetchUpstreamJson(upstreamURL(path), assertion.token);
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

export async function listEducationUnits(): Promise<EducationUnitList> {
  const units: EducationUnit[] = [];
  try {
    for (let page = 0; page < MAX_UNIT_PAGES; page += 1) {
      const body = await upstreamGet(
        `/education-units?status=active&limit=${UNIT_PAGE_SIZE}&offset=${page * UNIT_PAGE_SIZE}`,
      );
      const items = parseEducationUnits(body);
      units.push(...items);
      if (items.length < UNIT_PAGE_SIZE) return { units, complete: true };
    }
  } catch {
    return { units, complete: false };
  }
  return { units, complete: false };
}
