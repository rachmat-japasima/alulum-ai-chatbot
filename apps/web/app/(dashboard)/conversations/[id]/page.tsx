import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { ArrowLeft } from "lucide-react";
import { DemoDataNotice } from "@/components/demo-data-notice";
import { PermissionGate } from "@/components/permission-gate";
import { Badge } from "@/components/ui/badge";
import { buttonVariants } from "@/components/ui/button";
import { Chat } from "@/features/chat/chat";
import { getDemoConversation, getDemoMessages } from "@/lib/mock/data";

export async function generateMetadata({
  params,
}: {
  params: Promise<{ id: string }>;
}): Promise<Metadata> {
  const { id } = await params;
  return {
    title: getDemoConversation(id)?.contactName ?? "Percakapan tersimpan",
  };
}

const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export default async function ConversationDetailPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  const demoConversation = getDemoConversation(id);
  // A real conversation ID is loaded from the Go API by the chat component.
  if (!demoConversation && !UUID_PATTERN.test(id)) notFound();

  return (
    <PermissionGate permission="conversations.read">
      <div className="flex min-h-0 flex-col gap-4">
        <div className="flex flex-wrap items-center gap-3">
          <Link
            href="/conversations"
            className={buttonVariants({ variant: "ghost", size: "sm" })}
          >
            <ArrowLeft aria-hidden />
            Kembali
          </Link>
          <div className="min-w-0">
            <h1 className="truncate text-lg font-semibold">
              {demoConversation?.contactName ?? "Percakapan tersimpan"}
            </h1>
            <p className="truncate text-xs text-muted-foreground">
              {demoConversation
                ? `${demoConversation.phoneMasked} · ${demoConversation.unit} · ${demoConversation.channel}`
                : `ID ${id}`}
            </p>
          </div>
          {demoConversation ? (
            <Badge variant="secondary" className="ml-auto">
              {demoConversation.status}
            </Badge>
          ) : null}
        </div>

        {demoConversation ? <DemoDataNotice /> : null}

        <div className="h-[calc(100dvh-16rem)] min-h-[28rem]">
          <Chat
            conversationId={id}
            initialMessages={demoConversation ? getDemoMessages(id) : []}
            demo={Boolean(demoConversation)}
          />
        </div>
      </div>
    </PermissionGate>
  );
}
