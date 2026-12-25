import type { UIMessage } from "ai";

/**
 * Safe source reference emitted by Go in `data-sources` parts. This is the
 * shape of the persisted message evidence metadata.
 */
export type AgentSource = {
  source_id: string;
  document_title?: string;
  reference?: string;
};

/**
 * Persisted Go messages are mapped into AI SDK UI messages. Only these safe
 * data parts are consumed: transient `data-status` and persisted
 * `data-sources`. Reasoning and tool payloads are never rendered.
 */
export type AlulumMessage = UIMessage<
  undefined,
  {
    status: { message: string };
    sources: { sources: AgentSource[] };
    staff: {
      sender_user_id: string | null;
      sender_name: string | null;
    };
    handling: {
      mode: "human";
      conversation_id: string;
      message_id: string;
    };
  }
>;
