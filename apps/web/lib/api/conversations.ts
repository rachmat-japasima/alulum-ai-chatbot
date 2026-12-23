import { ApiError, apiFetch } from "./client.ts";
import { endpoints } from "./endpoints.ts";
import { UPSTREAM_TIMEOUT_MS } from "./timeout.ts";

/**
 * Conversation and education-unit shapes from the verified Go contract.
 * Browser-safe: imported by client forms and server pages; server-only
 * fetching lives in `server.ts`.
 */

export type ConversationStatus = "active" | "closed" | "archived";

export type Conversation = {
  id: string;
  owner_user_id: string;
  education_unit_id: string;
  title: string;
  status: ConversationStatus;
  last_message_at?: string;
  handling_mode?: "ai" | "human";
  assigned_user_id?: string | null;
  handling_revision?: number;
  created_at: string;
  updated_at: string;
};

export type EducationUnit = {
  id: string;
  code: string;
  name: string;
  slug: string;
  status: string;
};

/** Server-owned assignment data from `GET /api/v1/auth/me`. */
export type SessionRole = {
  role_key: string;
  scope_type: string;
  education_unit_ids?: string[];
  permissions: readonly string[];
};

export type CreateScope = {
  allUnits: boolean;
  unitIds: string[];
  allowed: boolean;
};

export function createScope(roles: readonly SessionRole[]): CreateScope {
  let allUnits = false;
  const unitIds = new Set<string>();

  for (const role of roles) {
    if (!role.permissions.includes("conversations.create")) continue;
    if (role.scope_type === "all_units") {
      allUnits = true;
    } else if (
      role.scope_type === "selected_units" ||
      role.scope_type === "unit"
    ) {
      for (const id of role.education_unit_ids ?? []) unitIds.add(id);
    }
    // `system` assignments never grant unit-scoped create (mirrors AllowsUnit).
  }

  return {
    allUnits,
    unitIds: Array.from(unitIds),
    allowed: allUnits || unitIds.size > 0,
  };
}

export function creatableEducationUnits(
  roles: readonly SessionRole[],
  units: EducationUnit[],
): EducationUnit[] {
  const scope = createScope(roles);
  return scope.allUnits
    ? units
    : units.filter((unit) => scope.unitIds.includes(unit.id));
}

export type Pagination = {
  limit: number;
  offset: number;
  total: number;
};

export type ConversationPage = {
  conversations: Conversation[];
  pagination: Pagination;
};

export class ConversationApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(message: string, status: number, code: string) {
    super(message);
    this.name = "ConversationApiError";
    this.status = status;
    this.code = code;
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function invalidResponse(): ConversationApiError {
  return new ConversationApiError(
    "Respons percakapan tidak valid.",
    502,
    "INVALID_RESPONSE",
  );
}

/**
 * Maps a Go/BFF error body to a typed error. The status fallback keeps the
 * code meaningful when an upstream returns a non-JSON body.
 */
export function conversationApiError(
  status: number,
  body: unknown,
): ConversationApiError {
  const error = isRecord(body) && isRecord(body.error) ? body.error : {};
  const code =
    typeof error.code === "string"
      ? error.code
      : status === 401
        ? "UNAUTHENTICATED"
        : status === 403
          ? "FORBIDDEN"
          : status === 404
            ? "NOT_FOUND"
            : status === 503
              ? "API_UNAVAILABLE"
              : "UNKNOWN";
  const message =
    typeof error.message === "string"
      ? error.message
      : `Permintaan gagal (${status})`;
  return new ConversationApiError(message, status, code);
}

function readPagination(meta: unknown, count: number): Pagination {
  const raw = isRecord(meta) && isRecord(meta.pagination) ? meta.pagination : {};
  return {
    limit: typeof raw.limit === "number" ? raw.limit : count,
    offset: typeof raw.offset === "number" ? raw.offset : 0,
    total: typeof raw.total === "number" ? raw.total : count,
  };
}

function isConversationStatus(value: unknown): value is ConversationStatus {
  return value === "active" || value === "closed" || value === "archived";
}

function isDateString(value: unknown): value is string {
  return typeof value === "string" && !Number.isNaN(new Date(value).getTime());
}

function parseConversation(value: unknown): Conversation {
  if (
    !isRecord(value) ||
    typeof value.id !== "string" ||
    typeof value.owner_user_id !== "string" ||
    typeof value.education_unit_id !== "string" ||
    typeof value.title !== "string" ||
    !isConversationStatus(value.status) ||
    !isDateString(value.created_at) ||
    !isDateString(value.updated_at)
  ) {
    throw invalidResponse();
  }
  const lastMessageAt = value.last_message_at;
  if (lastMessageAt !== undefined && typeof lastMessageAt !== "string") {
    throw invalidResponse();
  }
  const handlingMode = value.handling_mode;
  if (
    handlingMode !== undefined &&
    handlingMode !== "ai" &&
    handlingMode !== "human"
  ) {
    throw invalidResponse();
  }
  const assignedUserId = value.assigned_user_id;
  if (
    assignedUserId !== undefined &&
    assignedUserId !== null &&
    typeof assignedUserId !== "string"
  ) {
    throw invalidResponse();
  }
  const handlingRevision = value.handling_revision;
  if (
    handlingRevision !== undefined &&
    (typeof handlingRevision !== "number" ||
      !Number.isInteger(handlingRevision) ||
      handlingRevision < 1)
  ) {
    throw invalidResponse();
  }
  return {
    id: value.id,
    owner_user_id: value.owner_user_id,
    education_unit_id: value.education_unit_id,
    title: value.title,
    status: value.status,
    last_message_at: lastMessageAt,
    ...(handlingMode === undefined ? {} : { handling_mode: handlingMode }),
    ...(assignedUserId === undefined ? {} : { assigned_user_id: assignedUserId }),
    ...(handlingRevision === undefined ? {} : { handling_revision: handlingRevision }),
    created_at: value.created_at,
    updated_at: value.updated_at,
  };
}

function parseEducationUnit(value: unknown): EducationUnit {
  if (
    !isRecord(value) ||
    typeof value.id !== "string" ||
    typeof value.code !== "string" ||
    typeof value.name !== "string" ||
    typeof value.slug !== "string" ||
    typeof value.status !== "string"
  ) {
    throw invalidResponse();
  }
  return {
    id: value.id,
    code: value.code,
    name: value.name,
    slug: value.slug,
    status: value.status,
  };
}

export function parseConversationPage(body: unknown): ConversationPage {
  if (!isRecord(body) || !Array.isArray(body.data)) throw invalidResponse();
  const conversations = body.data.map(parseConversation);
  return {
    conversations,
    pagination: readPagination(body.meta, conversations.length),
  };
}

export function parseConversationDetail(body: unknown): Conversation {
  if (!isRecord(body)) throw invalidResponse();
  return parseConversation(body.data);
}

export type EducationUnitPage = {
  units: EducationUnit[];
  total: number;
};

export type EducationUnitCollection = {
  units: EducationUnit[];
  complete: boolean;
};

/**
 * Pages units until the server-reported total is reached or the cap is hit.
 * A complete 1000-unit set at 10×100 is complete; a 1001-unit set is not.
 */
export async function collectEducationUnits(
  fetchPage: (offset: number) => Promise<EducationUnitPage>,
  pageSize: number,
  maxPages: number,
): Promise<EducationUnitCollection> {
  const units: EducationUnit[] = [];
  try {
    for (let page = 0; page < maxPages; page += 1) {
      const result = await fetchPage(page * pageSize);
      units.push(...result.units);
      if (units.length >= result.total) return { units, complete: true };
      if (result.units.length === 0) return { units, complete: false };
    }
  } catch {
    return { units, complete: false };
  }
  return { units, complete: false };
}

export function parseEducationUnitsPage(body: unknown): EducationUnitPage {
  if (!isRecord(body) || !Array.isArray(body.data)) throw invalidResponse();
  const units = body.data.map(parseEducationUnit);
  const raw =
    isRecord(body.meta) && isRecord(body.meta.pagination)
      ? body.meta.pagination
      : {};
  return {
    units,
    total: typeof raw.total === "number" ? raw.total : units.length,
  };
}

export function parseEducationUnits(body: unknown): EducationUnit[] {
  return parseEducationUnitsPage(body).units;
}

export async function createConversation(input: {
  education_unit_id: string;
  title?: string;
}): Promise<Conversation> {
  const body = await apiFetch<unknown>(endpoints.conversations.list, {
    method: "POST",
    body: JSON.stringify(input),
    signal: AbortSignal.timeout(UPSTREAM_TIMEOUT_MS),
  });
  return parseConversationDetail(body);
}

const dateTimeFormatter = new Intl.DateTimeFormat("id-ID", {
  dateStyle: "medium",
  timeStyle: "short",
  timeZone: "Asia/Jakarta",
});

export function formatDateTime(iso: string): string {
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? "—" : dateTimeFormatter.format(date);
}

export function conversationActivityAt(
  conversation: Pick<Conversation, "last_message_at" | "created_at">,
): string {
  return conversation.last_message_at ?? conversation.created_at;
}

const STATUS_LABELS: Record<ConversationStatus, string> = {
  active: "Aktif",
  closed: "Selesai",
  archived: "Diarsipkan",
};

const STATUS_VARIANTS: Record<
  ConversationStatus,
  "success" | "secondary" | "outline"
> = {
  active: "success",
  closed: "secondary",
  archived: "outline",
};

export function conversationStatusLabel(status: ConversationStatus): string {
  return STATUS_LABELS[status] ?? status;
}

export function conversationStatusVariant(
  status: ConversationStatus,
): "success" | "secondary" | "outline" {
  return STATUS_VARIANTS[status] ?? "outline";
}

/** 1-based page query param; clamps negative, zero, and non-numeric input. */
export function parseConversationPageNumber(raw: string | undefined): number {
  const value = Number.parseInt(raw ?? "", 10);
  return Number.isFinite(value) && value > 0 ? value : 1;
}

export function paginationRange(pagination: Pagination): {
  start: number;
  end: number;
  total: number;
} {
  if (pagination.total <= 0 || pagination.offset >= pagination.total) {
    return { start: 0, end: 0, total: Math.max(0, pagination.total) };
  }
  const start = pagination.offset + 1;
  return {
    start,
    end: Math.min(pagination.offset + pagination.limit, pagination.total),
    total: pagination.total,
  };
}

export function paginationSummary(
  range: { start: number; end: number; total: number },
  pastEnd: boolean,
): string {
  if (pastEnd) return "Halaman ini kosong";
  if (range.total <= 0) return "Tidak ada percakapan";
  return `Menampilkan ${range.start}–${range.end} dari ${range.total} percakapan`;
}

export function conversationLoadErrorMessage(error: unknown): string {
  if (error instanceof ConversationApiError) {
    if (error.status === 401) {
      return "Sesi Anda tidak valid. Masuk kembali lalu coba lagi.";
    }
    if (error.status === 403) {
      return "Anda tidak memiliki izin untuk melihat percakapan ini.";
    }
    if (error.status === 404) return "Percakapan tidak ditemukan.";
    if (error.status === 503) {
      return "Layanan percakapan sedang tidak tersedia. Coba lagi.";
    }
  }
  return "Percakapan tidak dapat dimuat. Coba lagi.";
}

/**
 * Create has no idempotency-key contract. A network failure, timeout, or 5xx
 * may have committed the request, so callers must not auto-retry those.
 */
export function isAmbiguousCreateError(error: unknown): boolean {
  if (error instanceof ApiError) {
    return error.status === 408 || error.status >= 500;
  }
  return true;
}

export function conversationCreateErrorMessage(error: unknown): string {
  if (error instanceof ApiError) {
    switch (error.code) {
      case "FORBIDDEN":
        return "Anda tidak memiliki izin membuat percakapan di unit ini.";
      case "INVALID_EDUCATION_UNIT":
        return "Unit pendidikan tidak valid.";
      case "EDUCATION_UNIT_UNAVAILABLE":
        return "Unit pendidikan tidak aktif.";
      case "CONVERSATIONS_UNAVAILABLE":
      case "API_UNAVAILABLE":
        return "Layanan percakapan sedang tidak tersedia. Coba lagi.";
      case "AUTH_UNAVAILABLE":
      case "UNAUTHENTICATED":
        return "Sesi Anda tidak valid. Masuk kembali lalu coba lagi.";
    }
    if (error.status === 401) {
      return "Sesi Anda tidak valid. Masuk kembali lalu coba lagi.";
    }
    if (error.status === 403) {
      return "Anda tidak memiliki izin membuat percakapan di unit ini.";
    }
    if (error.status === 503) {
      return "Layanan percakapan sedang tidak tersedia. Coba lagi.";
    }
  }
  return "Percakapan tidak dapat dibuat. Coba lagi.";
}
