"use client";

import { useChat } from "@ai-sdk/react";
import { DefaultChatTransport } from "ai";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  AlertCircle,
  Bot,
  ExternalLink,
  FileText,
  Loader2,
  Send,
  Square,
  User,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { apiUrl } from "@/lib/api/client";
import { endpoints } from "@/lib/api/endpoints";
import type { AlulumMessage } from "@/lib/chat/types";
import { cn } from "@/lib/utils";

type Part = AlulumMessage["parts"][number];
type SourcePart = Extract<
  Part,
  { type: "source-url" } | { type: "source-document" }
>;

function isSourcePart(part: Part): part is SourcePart {
  return part.type === "source-url" || part.type === "source-document";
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

function ActivityLine({
  label,
  state,
}: {
  label: string;
  state?: "running" | "done" | "error";
}) {
  return (
    <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
      {state === "running" ? (
        <Loader2 className="size-3.5 animate-spin" aria-hidden />
      ) : (
        <span
          className={cn(
            "size-1.5 rounded-full",
            state === "error" ? "bg-destructive" : "bg-success",
          )}
          aria-hidden
        />
      )}
      <span>{label}</span>
    </p>
  );
}

function SourceList({ parts }: { parts: SourcePart[] }) {
  if (parts.length === 0) return null;

  return (
    <ul className="mt-2 space-y-1 border-t pt-2">
      {parts.map((part, index) => {
        if (part.type === "source-url") {
          const href = safeHttpUrl(part.url);
          return (
            <li
              key={`${part.sourceId}-${index}`}
              className="flex items-start gap-1.5 text-xs text-muted-foreground"
            >
              <ExternalLink className="mt-0.5 size-3 shrink-0" aria-hidden />
              {href ? (
                <a
                  href={href}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="underline underline-offset-2 hover:text-foreground"
                >
                  {part.title ?? part.url}
                </a>
              ) : (
                <span>{part.title ?? "Sumber tidak valid"}</span>
              )}
            </li>
          );
        }

        return (
          <li
            key={`${part.sourceId}-${index}`}
            className="flex items-start gap-1.5 text-xs text-muted-foreground"
          >
            <FileText className="mt-0.5 size-3 shrink-0" aria-hidden />
            <span>{part.title}</span>
          </li>
        );
      })}
    </ul>
  );
}

function MessageBubble({ message }: { message: AlulumMessage }) {
  if (message.role === "system") return null;

  const isUser = message.role === "user";
  const sources = message.parts.filter(isSourcePart);
  const hasContent = message.parts.some(
    (part) =>
      part.type === "text" ||
      part.type === "data-activity" ||
      part.type === "source-url" ||
      part.type === "source-document",
  );

  if (!hasContent) return null;

  return (
    <article
      className={cn("flex gap-2.5", isUser ? "flex-row-reverse" : "flex-row")}
      aria-label={isUser ? "Pesan Anda" : "Pesan asisten"}
    >
      <div
        className={cn(
          "mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-full",
          isUser
            ? "bg-primary text-primary-foreground"
            : "bg-muted text-muted-foreground",
        )}
        aria-hidden
      >
        {isUser ? <User className="size-4" /> : <Bot className="size-4" />}
      </div>

      <div
        className={cn(
          "min-w-0 max-w-[85%] rounded-xl px-3.5 py-2.5 text-sm",
          isUser
            ? "bg-primary text-primary-foreground"
            : "border bg-card text-card-foreground",
        )}
      >
        {message.parts.map((part, index) => {
          if (part.type === "data-activity") {
            return (
              <ActivityLine
                key={`activity-${index}`}
                label={part.data.label}
                state={part.data.state}
              />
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
          // rendered here. Go must translate safe status into data-activity
          // so internal reasoning and tool payloads stay server-side.
          return null;
        })}
        <SourceList parts={sources} />
      </div>
    </article>
  );
}

function ThinkingRow() {
  return (
    <p className="flex items-center gap-2 pl-9 text-xs text-muted-foreground">
      <Loader2 className="size-3.5 animate-spin" aria-hidden />
      Asisten sedang menyiapkan jawaban...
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
  const transport = useMemo(
    () =>
      new DefaultChatTransport<AlulumMessage>({
        api: apiUrl(endpoints.conversations.messages(conversationId)),
        credentials: "include",
        // Auth headers are added here once ADR-008 selects a mechanism.
      }),
    [conversationId],
  );

  const { messages, sendMessage, status, error, stop, regenerate } =
    useChat<AlulumMessage>({
      id: conversationId,
      messages: initialMessages,
      transport,
    });

  const [input, setInput] = useState("");
  const listRef = useRef<HTMLDivElement>(null);
  const isBusy = status === "submitted" || status === "streaming";

  useEffect(() => {
    const element = listRef.current;
    if (element) element.scrollTop = element.scrollHeight;
  }, [messages, status]);

  function submit() {
    const text = input.trim();
    if (!text || isBusy) return;
    setInput("");
    void sendMessage({ text });
  }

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
        {status === "submitted" ? <ThinkingRow /> : null}
      </div>

      {error ? (
        <div
          role="alert"
          className="flex flex-wrap items-center gap-2 border-t bg-destructive/5 px-4 py-2 text-sm text-destructive"
        >
          <AlertCircle className="size-4 shrink-0" aria-hidden />
          <span className="min-w-0 flex-1">
            Gagal menghubungi layanan AI. Periksa koneksi lalu coba lagi.
          </span>
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              void regenerate();
            }}
          >
            Coba lagi
          </Button>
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
          placeholder="Tulis pertanyaan..."
          className="max-h-32 min-h-9 flex-1 resize-none py-2"
          disabled={isBusy}
        />
        {isBusy ? (
          <Button variant="outline" onClick={() => stop()}>
            <Square aria-hidden />
            Hentikan
          </Button>
        ) : (
          <Button type="submit" disabled={!input.trim()}>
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
