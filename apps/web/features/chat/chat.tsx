"use client";

import { useChat } from "@ai-sdk/react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  AlertCircle,
  Bot,
  ExternalLink,
  FileText,
  Loader2,
  RefreshCw,
  Send,
  Square,
  User,
  UserCheck,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { apiUrl } from "@/lib/api/client";
import { endpoints } from "@/lib/api/endpoints";
import {
  HistorySyncGuard,
  executionErrorMessage,
  fetchConversationHistory,
  fetchExecution,
  reconcileHistory,
} from "@/lib/chat/api";
import {
  ActiveExecutionError,
  ChatApiError,
  IdempotencyKeyReusedError,
  isRetryableChatError,
  mapStreamErrorText,
  safeChatErrorMessage,
} from "@/lib/chat/errors";
import { SubmissionTracker } from "@/lib/chat/idempotency";
import {
  RecoveryTimeoutError,
  clearRecovery,
  readRecovery,
  recoverSubmission,
  saveRecovery,
  type RecoveryRecord,
  type StorageLike,
} from "@/lib/chat/recovery";
import {
  AlulumChatTransport,
  lastUserText,
  type TerminalKind,
} from "@/lib/chat/transport";
import type { AlulumMessage } from "@/lib/chat/types";
import { cn } from "@/lib/utils";
import { toast } from "@/lib/ui/toast";

type Part = AlulumMessage["parts"][number];
type RetryMode = "same" | "new" | null;

function browserStorage(): StorageLike | undefined {
  try {
    return typeof window === "undefined" ? undefined : window.sessionStorage;
  } catch {
    return undefined;
  }
}

function safeHttpUrl(value: string): string | null {
  try {
    const url = new URL(value);
    return url.protocol === "http:" || url.protocol === "https:"
      ? url.toString()
      : null;
  } catch {
    return null;
  }
}

type SourceItem = { key: string; title: string; href?: string };

function collectSources(parts: Part[]): SourceItem[] {
  const items = new Map<string, SourceItem>();

  for (const part of parts) {
    if (part.type === "data-sources") {
      for (const source of part.data.sources) {
        items.set(source.source_id, {
          key: source.source_id,
          title:
            source.document_title ?? source.reference ?? "Sumber pengetahuan",
          href: source.reference
            ? (safeHttpUrl(source.reference) ?? undefined)
            : undefined,
        });
      }
    } else if (part.type === "source-url") {
      items.set(part.sourceId, {
        key: part.sourceId,
        title: part.title ?? part.url,
        href: safeHttpUrl(part.url) ?? undefined,
      });
    } else if (part.type === "source-document") {
      items.set(part.sourceId, {
        key: part.sourceId,
        title: part.title,
      });
    }
  }

  return Array.from(items.values());
}

function SourceList({ parts }: { parts: Part[] }) {
  const sources = collectSources(parts);
  if (sources.length === 0) return null;

  return (
    <ul className="mt-2 space-y-1 border-t pt-2">
      {sources.map((source) => (
        <li
          key={source.key}
          className="flex items-start gap-1.5 text-xs text-muted-foreground"
        >
          {source.href ? (
            <ExternalLink className="mt-0.5 size-3 shrink-0" aria-hidden />
          ) : (
            <FileText className="mt-0.5 size-3 shrink-0" aria-hidden />
          )}
          {source.href ? (
            <a
              href={source.href}
              target="_blank"
              rel="noopener noreferrer"
              className="underline underline-offset-2 hover:text-foreground"
            >
              {source.title}
            </a>
          ) : (
            <span>{source.title}</span>
          )}
        </li>
      ))}
    </ul>
  );
}

function MessageBubble({ message }: { message: AlulumMessage }) {
  if (message.role === "system") return null;

  const isUser = message.role === "user";
  const staffPart = message.parts.find((part) => part.type === "data-staff");
  const isStaff = staffPart !== undefined;
  const alignEnd = isUser || isStaff;
  const hasText = message.parts.some((part) => part.type === "text" && part.text.trim() !== "");
  const hasHandling = message.parts.some((part) => part.type === "data-handling");
  const hasContent = message.parts.some(
    (part) =>
      part.type === "text" ||
      part.type === "data-status" ||
      part.type === "data-handling" ||
      part.type === "data-sources" ||
      part.type === "source-url" ||
      part.type === "source-document",
  );

  if (!hasContent) return null;

  return (
    <article
      className={cn("flex gap-2.5", alignEnd ? "flex-row-reverse" : "flex-row")}
      aria-label={
        isUser
          ? "Pesan Anda"
          : isStaff
            ? "Pesan staf"
            : hasHandling && !hasText
              ? "Status mode manusia"
              : "Pesan asisten"
      }
    >
      <div
        className={cn(
          "mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-full",
          isUser
            ? "bg-primary text-primary-foreground"
            : isStaff
              ? "bg-primary/10 text-primary"
              : "bg-muted text-muted-foreground",
        )}
        aria-hidden
      >
        {isUser ? (
          <User className="size-4" />
        ) : isStaff ? (
          <UserCheck className="size-4" />
        ) : (
          <Bot className="size-4" />
        )}
      </div>

      <div
        className={cn(
          "min-w-0 max-w-[85%] rounded-xl px-3.5 py-2.5 text-sm",
          isUser
            ? "bg-primary text-primary-foreground"
            : isStaff
              ? "border border-primary/30 bg-primary/5 text-card-foreground"
              : "border bg-card text-card-foreground",
        )}
      >
        {isStaff ? (
          <p className="mb-1 text-[11px] font-medium text-primary">
            Staf{staffPart?.data.sender_name ? ` · ${staffPart.data.sender_name}` : ""}
          </p>
        ) : null}
        {message.parts.map((part, index) => {
          if (part.type === "data-status") {
            return (
              <p
                key={`status-${index}`}
                className="flex items-center gap-1.5 text-xs text-muted-foreground"
              >
                <Loader2 className="size-3.5 animate-spin" aria-hidden />
                {part.data.message}
              </p>
            );
          }

          if (part.type === "data-handling") {
            return (
              <p
                key={`handling-${index}`}
                className="flex items-start gap-1.5 text-xs text-warning-strong"
              >
                <Bot className="mt-0.5 size-3.5 shrink-0" aria-hidden />
                Mode manusia aktif — pesan tersimpan, AI dijeda.
              </p>
            );
          }

          if (part.type === "text") {
            return (
              <p
                key={`text-${index}`}
                className="whitespace-pre-wrap break-words [&:not(:first-child)]:mt-1.5"
              >
                {part.text}
              </p>
            );
          }

          // ponytail: reasoning and tool parts are deliberately never
          // rendered. Go only emits safe status and source data.
          return null;
        })}
        <SourceList parts={message.parts} />
      </div>
    </article>
  );
}

function ThinkingRow({ activity }: { activity: string | null }) {
  return (
    <p className="flex items-center gap-2 pl-9 text-xs text-muted-foreground">
      <Loader2 className="size-3.5 animate-spin" aria-hidden />
      {activity ?? "Asisten sedang menyiapkan jawaban..."}
    </p>
  );
}

export function Chat({
  conversationId,
  initialMessages,
}: {
  conversationId: string;
  initialMessages: AlulumMessage[];
}) {
  const storage = useMemo(() => browserStorage(), []);
  const [tracker] = useState(() => new SubmissionTracker());
  const [historyGuard] = useState(() => new HistorySyncGuard());
  const sendingRef = useRef(false);
  const refreshHistoryRef = useRef<() => Promise<void>>(async () => {});
  const terminalErrorRef = useRef<string | null>(null);

  const [input, setInput] = useState("");
  const [activity, setActivity] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [retryMode, setRetryMode] = useState<RetryMode>(null);
  const [handlingNotice, setHandlingNotice] = useState<string | null>(null);
  const [recovery, setRecovery] = useState<RecoveryRecord | null>(null);
  const listRef = useRef<HTMLDivElement>(null);

  const handleTerminal = useCallback(
    (kind: TerminalKind, errorText?: string) => {
      sendingRef.current = false;
      setActivity(null);

      if (kind === "finish") {
        terminalErrorRef.current = null;
        tracker.markCompleted();
        clearRecovery(storage, conversationId);
        setActionError(null);
        setRetryMode(null);
      } else {
        const message = mapStreamErrorText(errorText);
        terminalErrorRef.current = message;
        tracker.markTerminalError();
        clearRecovery(storage, conversationId);
        setActionError(message);
        setRetryMode("new");
      }

      void refreshHistoryRef.current();
    },
    [
      conversationId,
      storage,
      tracker,
      setActionError,
      setActivity,
      setRetryMode,
    ],
  );

  const handleMeta = useCallback(
    (meta: { runId?: string }) => {
      if (!meta.runId) return;
      tracker.markRunId(meta.runId);
      saveRecovery(storage, conversationId, meta.runId);
    },
    [conversationId, storage, tracker],
  );

  const transport = useMemo(
    () =>
      // eslint-disable-next-line react-hooks/refs -- these callbacks run after render, not during it
      new AlulumChatTransport<AlulumMessage>({
        api: apiUrl(endpoints.conversations.messages(conversationId)),
        getSubmission: () => tracker.pending,
        onMeta: handleMeta,
        onTerminal: handleTerminal,
      }),
    [conversationId, handleMeta, handleTerminal, tracker],
  );

  const {
    messages,
    sendMessage,
    setMessages,
    status,
    stop,
    regenerate,
    clearError,
  } = useChat<AlulumMessage>({
    id: conversationId,
    messages: initialMessages,
    transport,
    onData: (part) => {
      if (part.type === "data-status") setActivity(part.data.message);
      if (part.type === "data-handling") {
        setHandlingNotice(
          "Mode manusia aktif — pesan tersimpan, AI dijeda. Staf akan membalas dari kotak masuk.",
        );
      }
    },
    onFinish: (event) => {
      sendingRef.current = false;
      setActivity(null);

      if (event.isError || event.isAbort) return;

      if (event.isDisconnect || event.finishReason === "interrupted") {
        tracker.markNetworkError();
        const message =
          "Koneksi terputus. Coba lagi; pesan yang sama tidak akan dibuat ganda.";
        setActionError(message);
        toast.error(message);
        setRetryMode("same");
        return;
      }

      terminalErrorRef.current = null;
      tracker.markCompleted();
      clearRecovery(storage, conversationId);
      setActionError(null);
      setRetryMode(null);
      void refreshHistoryRef.current();
    },
    onError: (error) => {
      sendingRef.current = false;
      setActivity(null);
      if (!(error instanceof ActiveExecutionError)) {
        toast.error(safeChatErrorMessage(error));
      }

      if (error instanceof ActiveExecutionError) {
        // X-Idempotency-Replay marks an existing run. Recovery only polls and
        // refreshes history; it never submits another message or execution.
        if (error.runId) {
          tracker.markRunId(error.runId);
          saveRecovery(storage, conversationId, error.runId);
          setRecovery({
            runId: error.runId,
            conversationId,
            savedAt: Date.now(),
          });
          setActionError(null);
          setRetryMode(null);
        } else {
          tracker.reset();
          clearRecovery(storage, conversationId);
          setRecovery(null);
          setActionError(safeChatErrorMessage(error));
          setRetryMode(null);
        }
        return;
      }

      if (error instanceof IdempotencyKeyReusedError) {
        tracker.markTerminalError();
        clearRecovery(storage, conversationId);
        terminalErrorRef.current = null;
        setActionError(safeChatErrorMessage(error));
        setRetryMode(null);
        return;
      }

      if (error instanceof ChatApiError && error.code === "HANDLING_MODE_CONFLICT") {
        tracker.markTerminalError();
        clearRecovery(storage, conversationId);
        setActionError(safeChatErrorMessage(error));
        setRetryMode(null);
        // The server still persists the inbound message before returning 409.
        void refreshHistoryRef.current();
        return;
      }

      if (isRetryableChatError(error)) {
        tracker.markNetworkError();
        terminalErrorRef.current = null;
        setActionError(safeChatErrorMessage(error));
        setRetryMode("same");
        return;
      }

      tracker.markTerminalError();
      clearRecovery(storage, conversationId);
      if (terminalErrorRef.current) {
        setActionError(terminalErrorRef.current);
        setRetryMode("new");
        return;
      }

      setActionError(safeChatErrorMessage(error));
      setRetryMode("new");
    },
  });

  const isBusy = status === "submitted" || status === "streaming";

  const refreshHistory = useCallback(async () => {
    const token = historyGuard.begin();
    try {
      const persisted = await fetchConversationHistory(conversationId);
      // Do not replace messages added by a newer submission.
      if (!historyGuard.isCurrent(token)) return;
      setMessages(reconcileHistory(persisted));
      clearRecovery(storage, conversationId);
    } catch {
      // Keep the current streamed or partial content if refresh fails.
    }
  }, [conversationId, historyGuard, setMessages, storage]);

  useEffect(() => {
    refreshHistoryRef.current = refreshHistory;
  }, [refreshHistory]);

  // Load persisted history and any interrupted execution after a refresh.
  useEffect(() => {
    let cancelled = false;
    const token = historyGuard.begin();

    (async () => {
      try {
        const persisted = await fetchConversationHistory(conversationId);
        if (!cancelled && historyGuard.isCurrent(token)) {
          setMessages(reconcileHistory(persisted));
        }
      } catch {
        if (!cancelled && historyGuard.isCurrent(token)) {
          setActionError("Riwayat percakapan tidak dapat dimuat.");
        }
      }

      const stored = readRecovery(storage, conversationId);
      if (stored && !cancelled && historyGuard.isCurrent(token)) {
        setRecovery(stored);
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [conversationId, historyGuard, setMessages, storage]);

  // Recover an active execution using the persisted run ID. No new message
  // is ever created during recovery.
  useEffect(() => {
    if (!recovery) return;
    const controller = new AbortController();
    let active = true;
    const token = historyGuard.begin();

    (async () => {
      setActivity("Memulihkan eksekusi yang sedang berjalan...");
      try {
        const result = await recoverSubmission({
          runId: recovery.runId,
          conversationId,
          fetchExecution,
          fetchHistory: fetchConversationHistory,
          signal: controller.signal,
        });
        if (!active || !historyGuard.isCurrent(token)) return;

        setMessages(reconcileHistory(result.messages));
        clearRecovery(storage, conversationId);
        // The losing submission is finished; a later message must start a
        // fresh logical submission rather than reusing this run identity.
        tracker.reset();

        if (result.execution.status === "completed") {
          setActionError(null);
          setRetryMode(null);
        } else {
          tracker.markTerminalError();
          setActionError(executionErrorMessage(result.execution));
          setRetryMode(null);
        }
      } catch (error) {
        if (
          !active ||
          (error instanceof Error && error.name === "AbortError")
        ) {
          return;
        }
        clearRecovery(storage, conversationId);
        tracker.reset();
        setActionError(
          error instanceof RecoveryTimeoutError
            ? "Pemulihan eksekusi melewati batas waktu. Muat ulang halaman untuk mencoba lagi."
            : "Status eksekusi tidak dapat dipulihkan. Muat ulang halaman.",
        );
        setRetryMode(null);
      } finally {
        if (active) {
          setActivity(null);
          setRecovery(null);
        }
      }
    })();

    return () => {
      active = false;
      controller.abort();
    };
  }, [conversationId, historyGuard, recovery, setMessages, storage, tracker]);

  useEffect(() => {
    const element = listRef.current;
    if (element) element.scrollTop = element.scrollHeight;
  }, [messages, status, activity]);

  function submit() {
    const text = input.trim();
    if (!text || isBusy || sendingRef.current || recovery) return;

    sendingRef.current = true;
    tracker.begin(text);
    historyGuard.invalidate();
    terminalErrorRef.current = null;
    setInput("");
    setHandlingNotice(null);
    setActionError(null);
    setRetryMode(null);
    setActivity(null);
    clearError();

    void sendMessage({ text }).catch(() => {
      sendingRef.current = false;
    });
  }

  function retrySubmission() {
    if (isBusy || sendingRef.current || recovery) return;

    const lastUser = [...messages]
      .reverse()
      .find((message) => message.role === "user");
    if (!lastUser) return;

    const text = lastUserText([lastUser]);
    if (!text) return;

    // AI SDK regenerate() slices history back to this user message and
    // re-requests the assistant response; it never appends a second user
    // message. The tracker keeps the key for network retries and only
    // beginIntentionalRetry() rotates it.
    if (retryMode === "same") {
      tracker.markNetworkError();
    } else {
      tracker.beginIntentionalRetry(text, tracker.pending?.runId);
    }
    historyGuard.invalidate();

    sendingRef.current = true;
    terminalErrorRef.current = null;
    setActionError(null);
    setRetryMode(null);
    setActivity(null);
    clearError();

    void regenerate({ messageId: lastUser.id }).catch(() => {
      sendingRef.current = false;
    });
  }

  function stopStreaming() {
    stop();
    sendingRef.current = false;
    setActivity(null);
    tracker.markTerminalError();

    const runId = tracker.pending?.runId;
    if (runId) {
      saveRecovery(storage, conversationId, runId);
      setRecovery({
        runId,
        conversationId,
        savedAt: Date.now(),
      });
    } else {
      clearRecovery(storage, conversationId);
    }
  }

  const inputDisabled = isBusy || Boolean(recovery);

  return (
    <div className="flex h-full min-h-0 flex-col overflow-hidden rounded-xl border bg-card">
      <div
        ref={listRef}
        role="log"
        aria-live="polite"
        aria-relevant="additions text"
        aria-label="Riwayat percakapan"
        className="min-h-0 flex-1 space-y-4 overflow-y-auto p-4"
      >
        {messages.length === 0 ? (
          <div className="flex h-full items-center justify-center">
            <p className="max-w-sm text-center text-sm text-muted-foreground">
              Belum ada pesan. Mulai percakapan dengan menulis pertanyaan di
              bawah.
            </p>
          </div>
        ) : (
          messages.map((message) => (
            <MessageBubble key={message.id} message={message} />
          ))
        )}

        {status === "submitted" ? <ThinkingRow activity={activity} /> : null}
        {status === "streaming" && activity ? (
          <ThinkingRow activity={activity} />
        ) : null}
        <div />
      </div>

      {handlingNotice ? (
        <p
          role="status"
          className="border-t bg-warning/10 px-4 py-2 text-xs text-warning-strong"
        >
          {handlingNotice}
        </p>
      ) : null}

      {actionError ? (
        <div
          role="alert"
          className="flex flex-wrap items-center gap-2 border-t bg-destructive/5 px-4 py-2 text-sm text-destructive-strong"
        >
          <AlertCircle className="size-4 shrink-0" aria-hidden />
          <span className="min-w-0 flex-1">{actionError}</span>
          {retryMode ? (
            <Button size="sm" variant="outline" onClick={retrySubmission}>
              <RefreshCw aria-hidden />
              {retryMode === "same" ? "Coba lagi" : "Kirim ulang"}
            </Button>
          ) : recovery ? null : (
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                void refreshHistoryRef.current();
              }}
            >
              <RefreshCw aria-hidden />
              Muat ulang
            </Button>
          )}
        </div>
      ) : null}

      <form
        className="flex items-end gap-2 border-t p-3"
        onSubmit={(event) => {
          event.preventDefault();
          submit();
        }}
      >
        <label htmlFor="chat-message" className="sr-only">
          Tulis pesan
        </label>
        <Textarea
          id="chat-message"
          value={input}
          onChange={(event) => setInput(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter" && !event.shiftKey) {
              event.preventDefault();
              submit();
            }
          }}
          rows={1}
          placeholder={
            recovery ? "Memulihkan eksekusi..." : "Tulis pertanyaan..."
          }
          className="max-h-32 min-h-9 flex-1 resize-none py-2"
          disabled={inputDisabled}
        />
        {isBusy ? (
          <Button variant="outline" onClick={stopStreaming}>
            <Square aria-hidden />
            Hentikan
          </Button>
        ) : (
          <Button
            type="submit"
            disabled={!input.trim() || Boolean(recovery)}
          >
            <Send aria-hidden />
            Kirim
          </Button>
        )}
      </form>

      <p className="border-t px-4 py-2 text-[11px] text-muted-foreground">
        Jawaban AI dapat keliru. Sumber ditampilkan bila tersedia. Jangan
        bagikan data pribadi yang tidak diperlukan.
      </p>
    </div>
  );
}
