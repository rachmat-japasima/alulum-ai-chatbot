import { apiFetch } from "@/lib/api/client";
import { endpoints } from "@/lib/api/endpoints";
import {
  historyToUIMessages,
  type ExecutionState,
  type HistoryMessage,
} from "./history";
import type { AlulumMessage } from "./types";

export type { ExecutionState, HistoryMessage } from "./history";
export {
  executionErrorMessage,
  historyToUIMessages,
  isTerminalExecution,
  reconcileHistory,
} from "./history";

export async function fetchConversationHistory(
  conversationId: string,
): Promise<AlulumMessage[]> {
  const response = await apiFetch<{ data: HistoryMessage[] }>(
    `${endpoints.conversations.messages(conversationId)}?limit=100&offset=0`,
  );
  return historyToUIMessages(response.data);
}

export async function fetchExecution(
  runId: string,
): Promise<ExecutionState> {
  const response = await apiFetch<{ data: ExecutionState }>(
    endpoints.executions.detail(runId),
  );
  return response.data;
}
