import type { UIMessage } from "ai";

/**
 * Safe agent activity emitted by Go as an AI SDK data part named
 * `data-activity`. Go must translate ADK tool/status events into these
 * human-readable labels; internal tool input/output and model reasoning
 * never reach the browser.
 */
export type AgentActivity = {
  label: string;
  state?: "running" | "done" | "error";
};

export type AlulumMessage = UIMessage<undefined, { activity: AgentActivity }>;
