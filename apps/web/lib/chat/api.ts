import { apiFetch } from "@/lib/api/client";
import { endpoints } from "@/lib/api/endpoints";
import {
  historyToUIMessages,
  latestHistoryOffset,
  type ExecutionState,
  type HistoryMessage,
} from "./history";
import type { AlulumMessage } from "./types";

export type { ExecutionState, HistoryMessage } from "./history";
export {
  HistorySyncGuard,
  executionErrorMessage,
  historyToUIMessages,
  isTerminalExecution,
  latestHistoryOffset,
  reconcileHistory,
} from "./history";

const HISTORY_PAGE_SIZE = 100;

export async function fetchConversationHistory(
  conversationId: string,
): Promise<AlulumMessage[]> {
  const path = endpoints.conversations.messages(conversationId);
  const first = await apiFetch<{
    data: HistoryMessage[];
    meta?: { pagination?: { total?: number } };
  }>(`${path}?limit=${HISTORY_PAGE_SIZE}&offset=0`);

  const total = first.meta?.pagination?.total ?? first.data.length;
  if (total <= HISTORY_PAGE_SIZE) {
    return historyToUIMessages(first.data);
  }

  const latest = await apiFetch<{ data: HistoryMessage[] }>(
    `${path}?limit=${HISTORY_PAGE_SIZE}&offset=${latestHistoryOffset(
      total,
      HISTORY_PAGE_SIZE,
    )}`,
  );
  return historyToUIMessages(latest.data);
}

export async function fetchExecution(
  runId: string,
): Promise<ExecutionState> {
  const response = await apiFetch<{ data: ExecutionState }>(
    endpoints.executions.detail(runId),
  );
  return response.data;
}
