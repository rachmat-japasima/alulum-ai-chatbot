import { ApiError, apiFetch } from "./client.ts";
import { endpoints } from "./endpoints.ts";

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

export function parseConversationPage(body: unknown): ConversationPage {
  if (!isRecord(body) || !Array.isArray(body.data)) throw invalidResponse();
  return {
    conversations: body.data as Conversation[],
    pagination: readPagination(body.meta, body.data.length),
  };
}

export function parseConversationDetail(body: unknown): Conversation {
  if (
    !isRecord(body) ||
    !isRecord(body.data) ||
    typeof body.data.id !== "string"
  ) {
    throw invalidResponse();
  }
  return body.data as unknown as Conversation;
}

export function parseEducationUnits(body: unknown): EducationUnit[] {
  if (!isRecord(body) || !Array.isArray(body.data)) throw invalidResponse();
  return body.data as EducationUnit[];
}

export async function createConversation(input: {
  education_unit_id: string;
  title?: string;
}): Promise<Conversation> {
  const body = await apiFetch<unknown>(endpoints.conversations.list, {
    method: "POST",
    body: JSON.stringify(input),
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
