import type { AgentSource, AlulumMessage } from "./types";

export type ExecutionStatus =
  | "queued"
  | "running"
  | "completed"
  | "failed"
  | "cancelled"
  | "timed_out";

export type ExecutionState = {
  id: string;
  conversation_id: string;
  education_unit_id: string;
  external_run_id?: string;
  status: ExecutionStatus;
  error_code?: string;
  started_at?: string;
  completed_at?: string;
  created_at: string;
};

export type HistoryMessage = {
  id: string;
  conversation_id: string;
  direction: "inbound" | "outbound" | "internal";
  sender_type: "contact" | "agent" | "admin" | "system";
  content_type: string;
  content: string;
  status: string;
  metadata?: Record<string, unknown> | null;
  sender_user_id?: string | null;
  sender_user?: { id: string; display_name: string } | null;
  created_at: string;
};

const TERMINAL_STATUSES = new Set<ExecutionStatus>([
  "completed",
  "failed",
  "cancelled",
  "timed_out",
]);

export function isTerminalExecution(status: string): status is ExecutionStatus {
  return TERMINAL_STATUSES.has(status as ExecutionStatus);
}

function evidenceFrom(metadata: HistoryMessage["metadata"]): AgentSource[] {
  if (!metadata || typeof metadata !== "object") return [];
  const raw = (metadata as { evidence?: unknown }).evidence;
  if (!Array.isArray(raw)) return [];

  return raw.filter((item): item is AgentSource => {
    if (!item || typeof item !== "object") return false;
    return typeof (item as { source_id?: unknown }).source_id === "string";
  });
}

function roleFor(message: HistoryMessage): "user" | "assistant" | null {
  if (message.direction === "inbound") return "user";
  if (message.direction === "outbound") return "assistant";
  return null;
}

/**
 * Maps persisted Go messages to AI SDK UI messages. Persisted IDs are
 * preserved so a streamed message can be reconciled without duplication.
 */
export function historyToUIMessages(
  history: HistoryMessage[],
): AlulumMessage[] {
  const mapped = new Map<string, AlulumMessage>();

  for (const message of history) {
    const role = roleFor(message);
    if (!role) continue;

    const parts: AlulumMessage["parts"] = [];
    if (message.content) {
      parts.push({ type: "text", text: message.content });
    }

    const evidence = evidenceFrom(message.metadata);
    if (evidence.length > 0) {
      parts.push({
        type: "data-sources",
        id: `sources-${message.id}`,
        data: { sources: evidence },
      });
    }

    if (message.sender_type === "admin") {
      parts.push({
        type: "data-staff",
        id: `staff-${message.id}`,
        data: {
          sender_user_id: message.sender_user_id ?? message.sender_user?.id ?? null,
          sender_name: message.sender_user?.display_name ?? null,
        },
      });
    }

    if (parts.length === 0) continue;

    mapped.set(message.id, {
      id: message.id,
      role,
      parts,
    });
  }

  return Array.from(mapped.values());
}

/**
 * Persisted history is authoritative after a terminal outcome. Replacing
 * rather than appending prevents a streamed assistant message from being
 * duplicated when the same content is already persisted.
 */
export function reconcileHistory(
  persisted: AlulumMessage[],
): AlulumMessage[] {
  return Array.from(
    new Map(persisted.map((message) => [message.id, message])).values(),
  );
}

/**
 * The backend pages oldest-first. History refresh must load the newest page
 * or a long conversation would replace current messages with stale data.
 */
export function latestHistoryOffset(
  total: number,
  pageSize = 100,
): number {
  return Math.max(0, total - pageSize);
}

/**
 * Guards asynchronous history refreshes. A refresh that started before a
 * newer submission must not replace the messages added since.
 */
export class HistorySyncGuard {
  private sequence = 0;

  begin(): number {
    this.sequence += 1;
    return this.sequence;
  }

  invalidate(): void {
    this.sequence += 1;
  }

  isCurrent(token: number): boolean {
    return token === this.sequence;
  }
}

export function executionErrorMessage(
  execution: Pick<ExecutionState, "status" | "error_code">,
): string | null {
  switch (execution.status) {
    case "completed":
      return null;
    case "cancelled":
      return "Eksekusi dibatalkan. Muat ulang percakapan atau kirim ulang pesan sebagai percobaan baru.";
    case "timed_out":
      return "Eksekusi melewati batas waktu. Muat ulang percakapan atau kirim ulang pesan sebagai percobaan baru.";
    case "failed":
      return "Eksekusi gagal. Muat ulang percakapan atau kirim ulang pesan sebagai percobaan baru.";
    default:
      return "Eksekusi masih berjalan. Tunggu hingga selesai.";
  }
}
