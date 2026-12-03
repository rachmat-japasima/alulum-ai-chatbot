import { isTerminalExecution, type ExecutionState } from "./history.ts";
import type { AlulumMessage } from "./types";

export const RECOVERY_MAX_AGE_MS = 30 * 60 * 1000;
export const DEFAULT_POLL_INTERVAL_MS = 1500;
export const DEFAULT_POLL_TIMEOUT_MS = 60_000;

export type RecoveryRecord = {
  runId: string;
  conversationId: string;
  savedAt: number;
};

export type StorageLike = {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
};

const keyFor = (conversationId: string) =>
  `alulum.recovery.${conversationId}`;

/**
 * Only the run identity is persisted across refreshes. No message content or
 * credentials are written to browser storage.
 */
export function saveRecovery(
  storage: StorageLike | undefined,
  conversationId: string,
  runId: string,
  now: number = Date.now(),
): void {
  try {
    storage?.setItem(
      keyFor(conversationId),
      JSON.stringify({ runId, conversationId, savedAt: now }),
    );
  } catch {
    // Storage can be unavailable in private contexts; recovery is best-effort.
  }
}

export function readRecovery(
  storage: StorageLike | undefined,
  conversationId: string,
  now: number = Date.now(),
): RecoveryRecord | null {
  if (!storage) return null;

  try {
    const raw = storage.getItem(keyFor(conversationId));
    if (!raw) return null;

    const value = JSON.parse(raw) as Partial<RecoveryRecord>;
    if (
      value.conversationId !== conversationId ||
      typeof value.runId !== "string" ||
      value.runId.length === 0 ||
      typeof value.savedAt !== "number" ||
      !Number.isFinite(value.savedAt) ||
      now - value.savedAt > RECOVERY_MAX_AGE_MS
    ) {
      storage.removeItem(keyFor(conversationId));
      return null;
    }

    return {
      runId: value.runId,
      conversationId,
      savedAt: value.savedAt,
    };
  } catch {
    return null;
  }
}

export function clearRecovery(
  storage: StorageLike | undefined,
  conversationId: string,
): void {
  try {
    storage?.removeItem(keyFor(conversationId));
  } catch {
    // Ignore storage failures.
  }
}

export class RecoveryTimeoutError extends Error {
  constructor(message = "Execution recovery timed out.") {
    super(message);
    this.name = "RecoveryTimeoutError";
  }
}

type PollArgs = {
  runId: string;
  fetchExecution: (runId: string) => Promise<ExecutionState>;
  signal?: AbortSignal;
  intervalMs?: number;
  timeoutMs?: number;
  now?: () => number;
  sleep?: (ms: number) => Promise<void>;
};

const defaultSleep = (ms: number) =>
  new Promise<void>((resolve) => setTimeout(resolve, ms));

/**
 * Bounded polling for a durable execution. Never depends on the original
 * interrupted stream and never creates a second message.
 */
export async function pollExecution(args: PollArgs): Promise<ExecutionState> {
  const intervalMs = args.intervalMs ?? DEFAULT_POLL_INTERVAL_MS;
  const timeoutMs = args.timeoutMs ?? DEFAULT_POLL_TIMEOUT_MS;
  const now = args.now ?? Date.now;
  const sleep = args.sleep ?? defaultSleep;
  const started = now();
  const maxAttempts = Math.max(1, Math.ceil(timeoutMs / intervalMs) + 1);

  for (let attempt = 0; attempt < maxAttempts; attempt += 1) {
    if (args.signal?.aborted) {
      throw new DOMException("Recovery aborted", "AbortError");
    }

    const execution = await args.fetchExecution(args.runId);
    if (isTerminalExecution(execution.status)) return execution;
    if (now() - started >= timeoutMs) break;

    await sleep(intervalMs);
  }

  throw new RecoveryTimeoutError();
}

type RecoveryArgs = PollArgs & {
  conversationId: string;
  fetchHistory: (conversationId: string) => Promise<AlulumMessage[]>;
};

export async function recoverSubmission(
  args: RecoveryArgs,
): Promise<{ execution: ExecutionState; messages: AlulumMessage[] }> {
  const execution = await pollExecution(args);
  const messages = await args.fetchHistory(args.conversationId);
  return { execution, messages };
}
