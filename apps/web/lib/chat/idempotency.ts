const KEY_PATTERN = /^[A-Za-z0-9._:-]{1,128}$/;

export type SubmissionState =
  | "pending"
  | "completed"
  | "failed-terminal"
  | "network-error";

export type Submission = {
  /** Stable for the logical submission, including recoverable network retries. */
  key: string;
  text: string;
  retryOfRunId?: string;
  /** Durable Go run ID for this submission, once known. */
  runId?: string;
  state: SubmissionState;
};

export function isValidIdempotencyKey(value: string): boolean {
  return KEY_PATTERN.test(value);
}

/**
 * UUID-based keys contain only the backend-approved charset. No message
 * content or personal data is embedded.
 */
export function createIdempotencyKey(): string {
  const uuid =
    typeof globalThis.crypto?.randomUUID === "function"
      ? globalThis.crypto.randomUUID()
      : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`;
  const key = `msg-${uuid}`;

  if (!isValidIdempotencyKey(key)) {
    throw new Error("Generated idempotency key is invalid.");
  }
  return key;
}

/**
 * Tracks one logical submission at a time.
 *
 * The active key intentionally stays in memory only. After a reload the
 * persisted run ID recovers the execution; persisting message content just to
 * replay a failed key would add more privacy and duplicate risk than it
 * removes.
 *
 * - A network failure keeps the key so a retry cannot create a duplicate.
 * - A new logical message gets a new key.
 * - An intentional retry after a terminal outcome gets a new key and may
 *   reference the prior failed run via `retry_of_run_id`.
 */
export class SubmissionTracker {
  private active: Submission | null = null;

  get pending(): Submission | null {
    return this.active;
  }

  begin(text: string): Submission {
    if (
      this.active &&
      this.active.text === text &&
      (this.active.state === "pending" || this.active.state === "network-error")
    ) {
      return this.active;
    }

    this.active = { key: createIdempotencyKey(), text, state: "pending" };
    return this.active;
  }

  beginIntentionalRetry(text: string, retryOfRunId?: string): Submission {
    this.active = {
      key: createIdempotencyKey(),
      text,
      retryOfRunId,
      state: "pending",
    };
    return this.active;
  }

  markCompleted(): void {
    if (this.active) this.active.state = "completed";
  }

  markRunId(runId: string): void {
    if (this.active) this.active.runId = runId;
  }

  markNetworkError(): void {
    if (this.active) this.active.state = "network-error";
  }

  markTerminalError(): void {
    if (this.active) this.active.state = "failed-terminal";
  }

  reset(): void {
    this.active = null;
  }
}
