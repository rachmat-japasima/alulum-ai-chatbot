import {
  DefaultChatTransport,
  type ChatTransport,
  type UIMessage,
  type UIMessageChunk,
} from "ai";
import {
  ChatApiError,
  NetworkError,
  toChatError,
} from "./errors.ts";
import type { Submission } from "./idempotency.ts";

export type StreamMeta = {
  runId?: string;
  runStatus?: string;
  conversationId?: string;
  replayed: boolean;
};

export type TerminalKind = "finish" | "error";

export function readStreamMeta(response: Response): StreamMeta {
  return {
    runId: response.headers.get("X-Run-ID") ?? undefined,
    runStatus: response.headers.get("X-Run-Status") ?? undefined,
    conversationId: response.headers.get("X-Conversation-ID") ?? undefined,
    replayed: response.headers.get("X-Idempotency-Replay") === "true",
  };
}

export function lastUserText(messages: UIMessage[]): string {
  for (let index = messages.length - 1; index >= 0; index -= 1) {
    const message = messages[index];
    if (message.role !== "user") continue;

    return message.parts
      .filter(
        (part): part is Extract<(typeof message.parts)[number], { type: "text" }> =>
          part.type === "text",
      )
      .map((part) => part.text)
      .join("\n")
      .trim();
  }
  return "";
}

export function buildSubmissionBody(
  messages: UIMessage[],
  submission: Submission | null,
): Record<string, unknown> {
  const message = submission?.text.trim() || lastUserText(messages);
  const body: Record<string, unknown> = { message };

  if (submission?.retryOfRunId) {
    body.retry_of_run_id = submission.retryOfRunId;
  }
  return body;
}

/**
 * Taps the AI SDK stream without changing it. Terminal chunks notify the
 * caller so persisted history can be refreshed and the key finalized.
 */
export function tapUIMessageStream(
  stream: ReadableStream<UIMessageChunk>,
  onTerminal: (kind: TerminalKind, errorText?: string) => void,
): ReadableStream<UIMessageChunk> {
  let settled = false;

  return stream.pipeThrough(
    new TransformStream<UIMessageChunk, UIMessageChunk>({
      transform(chunk, controller) {
        if (!settled && chunk.type === "finish") {
          settled = true;
          onTerminal("finish");
        } else if (!settled && chunk.type === "error") {
          settled = true;
          onTerminal("error", chunk.errorText);
        }
        controller.enqueue(chunk);
      },
    }),
  );
}

type TransportOptions = {
  api: string;
  getSubmission: () => Submission | null;
  getToken: () => Promise<string | null>;
  onMeta?: (meta: StreamMeta) => void;
  onTerminal?: (kind: TerminalKind, errorText?: string) => void;
};

/**
 * AI SDK UI stream transport for the Go endpoint.
 *
 * The Go contract takes `{ message, retry_of_run_id }`, not the AI SDK
 * default body, so the request is prepared explicitly. The idempotency key is
 * attached to every submission attempt.
 */
export class AlulumChatTransport<
  M extends UIMessage,
> extends DefaultChatTransport<M> {
  private readonly terminalHandler?: (
    kind: TerminalKind,
    errorText?: string,
  ) => void;

  constructor(options: TransportOptions) {
    super({
      api: options.api,
      // Bearer auth only. The backend CORS config does not allow credentials,
      // so cross-origin cookie mode must not be used.
      credentials: "same-origin",
      prepareSendMessagesRequest: async ({ messages }) => {
        const submission = options.getSubmission();
        if (!submission) {
          throw new ChatApiError("Tidak ada pengiriman pesan yang aktif.", {
            kind: "http",
            retryable: false,
          });
        }

        // Returning `headers` here replaces the transport base headers, so
        // the bearer token must be included alongside the idempotency key.
        const token = await options.getToken();
        return {
          body: buildSubmissionBody(messages, submission),
          headers: {
            "Idempotency-Key": submission.key,
            ...(token ? { Authorization: `Bearer ${token}` } : {}),
          },
        };
      },
      fetch: async (input, init) => {
        let response: Response;
        try {
          response = await fetch(input, init);
        } catch (error) {
          throw new NetworkError(
            error instanceof Error ? error.message : "Koneksi terputus.",
          );
        }

        options.onMeta?.(readStreamMeta(response));
        if (!response.ok) throw await toChatError(response);
        return response;
      },
    });

    this.terminalHandler = options.onTerminal;
  }

  async sendMessages(
    options: Parameters<ChatTransport<M>["sendMessages"]>[0],
  ): Promise<ReadableStream<UIMessageChunk>> {
    const stream = await super.sendMessages(options);
    return this.terminalHandler
      ? tapUIMessageStream(stream, this.terminalHandler)
      : stream;
  }
}
