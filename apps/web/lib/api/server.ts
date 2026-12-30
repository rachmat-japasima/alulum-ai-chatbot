import "server-only";

import { headers } from "next/headers";
import { getServerAuth, getSessionFromHeaders } from "@/lib/auth/server-auth";
import {
  ConversationApiError,
  collectEducationUnits,
  parseConversationDetail,
  parseConversationPage,
  parseEducationUnitsPage,
  type Conversation,
  type ConversationPage,
  type EducationUnit,
} from "./conversations.ts";
import { fetchUpstreamJson } from "./upstream.ts";
import {
  parseDocumentPage,
  type KnowledgeDocumentPage,
} from "./knowledge.ts";
import {
  parseAccessCatalogBody,
  parseAdminConversationDetailBody,
  parseAdminConversationPageBody,
  parseAdminMessagePageBody,
  parseAdminUserDetailBody,
  parseAdminUserPageBody,
  parseAuditEventPageBody,
  parseMonitoringSnapshotBody,
  type AccessCatalog,
  type AdminConversationDetail,
  type AdminConversationSummary,
  type AdminMessage,
  type AdminUserDetail,
  type AdminUserSummary,
  type AuditEvent,
  type MonitoringSnapshot,
  type PageMeta,
} from "./admin.ts";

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
  return collectEducationUnits(
    async (offset) =>
      parseEducationUnitsPage(
        await upstreamGet(
          `/education-units?status=active&limit=${UNIT_PAGE_SIZE}&offset=${offset}`,
        ),
      ),
    UNIT_PAGE_SIZE,
    MAX_UNIT_PAGES,
  );
}

export async function listAdminConversations(params: {
  limit: number;
  offset: number;
  mode?: string;
  assignee?: string;
  status?: string;
  unit?: string;
}): Promise<{ items: AdminConversationSummary[]; pagination: PageMeta }> {
  const search = new URLSearchParams({ limit: String(params.limit), offset: String(params.offset) });
  for (const key of ["mode", "assignee", "status", "unit"] as const) {
    if (params[key]) search.set(key, params[key] as string);
  }
  return parseAdminConversationPageBody(await upstreamGet(`/admin/conversations?${search.toString()}`));
}

export async function getAdminConversation(id: string): Promise<AdminConversationDetail> {
  return parseAdminConversationDetailBody(await upstreamGet(`/admin/conversations/${encodeURIComponent(id)}`));
}

export async function listAdminMessages(id: string, params: { limit: number; offset: number }): Promise<{ items: AdminMessage[]; pagination: PageMeta }> {
  const search = new URLSearchParams({ limit: String(params.limit), offset: String(params.offset) });
  return parseAdminMessagePageBody(await upstreamGet(`/admin/conversations/${encodeURIComponent(id)}/messages?${search.toString()}`));
}

export async function listAdminUsers(params: { limit: number; offset: number; status?: string; role?: string; unit?: string }): Promise<{ items: AdminUserSummary[]; pagination: PageMeta }> {
  const search = new URLSearchParams({ limit: String(params.limit), offset: String(params.offset) });
  for (const key of ["status", "role", "unit"] as const) {
    if (params[key]) search.set(key, params[key] as string);
  }
  return parseAdminUserPageBody(await upstreamGet(`/admin/users?${search.toString()}`));
}

export async function getAdminUser(id: string): Promise<AdminUserDetail> {
  return parseAdminUserDetailBody(await upstreamGet(`/admin/users/${encodeURIComponent(id)}`));
}

export async function getAccessCatalog(): Promise<AccessCatalog> {
  return parseAccessCatalogBody(await upstreamGet("/admin/access-catalog"));
}

export async function listAuditEvents(params: { limit: number; offset: number; unit?: string; actor_user_id?: string; action?: string; resource_type?: string; resource_id?: string; from?: string; to?: string; outcome?: string }): Promise<{ items: AuditEvent[]; pagination: PageMeta }> {
  const search = new URLSearchParams({ limit: String(params.limit), offset: String(params.offset) });
  for (const key of ["unit", "actor_user_id", "action", "resource_type", "resource_id", "from", "to", "outcome"] as const) {
    if (params[key]) search.set(key, params[key] as string);
  }
  return parseAuditEventPageBody(await upstreamGet(`/admin/audit-events?${search.toString()}`));
}

export async function getMonitoringSnapshot(): Promise<MonitoringSnapshot> {
  return parseMonitoringSnapshotBody(await upstreamGet("/admin/monitoring/snapshot"));
}

export async function listAttentionKnowledgeDocuments(
  limit = 5,
): Promise<KnowledgeDocumentPage> {
  const search = new URLSearchParams({
    limit: String(limit),
    offset: "0",
    job_attention: "true",
  });
  return parseDocumentPage(
    await upstreamGet(`/knowledge/documents?${search.toString()}`),
  );
}
