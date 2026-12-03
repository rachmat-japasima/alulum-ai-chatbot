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
  return { title: getDemoConversation(id)?.contactName ?? "Percakapan" };
}

export default async function ConversationDetailPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  // ponytail: mock lookup until the conversation detail contract exists.
  const conversation = getDemoConversation(id);
  if (!conversation) notFound();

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
              {conversation.contactName}
            </h1>
            <p className="truncate text-xs text-muted-foreground">
              {conversation.phoneMasked} · {conversation.unit} ·{" "}
              {conversation.channel}
            </p>
          </div>
          <Badge variant="secondary" className="ml-auto">
            {conversation.status}
          </Badge>
        </div>

        <DemoDataNotice />

        <div className="h-[calc(100dvh-16rem)] min-h-[28rem]">
          <Chat conversationId={id} initialMessages={getDemoMessages(id)} />
        </div>
      </div>
    </PermissionGate>
  );
}
