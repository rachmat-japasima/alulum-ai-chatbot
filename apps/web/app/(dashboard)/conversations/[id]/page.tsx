import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { ArrowLeft } from "lucide-react";
import { PermissionGate } from "@/components/permission-gate";
import { Badge } from "@/components/ui/badge";
import { buttonVariants } from "@/components/ui/button";
import { Chat } from "@/features/chat/chat";
import { RefreshButton } from "@/features/conversations/refresh-button";
import { Callout, ModeBadge } from "@/components/admin-status";
import {
  ConversationApiError,
  conversationActivityAt,
  conversationLoadErrorMessage,
  conversationStatusLabel,
  conversationStatusVariant,
  formatDateTime,
  type Conversation,
} from "@/lib/api/conversations";
import { getConversation, listEducationUnits } from "@/lib/api/server";
import { requireApplicationSession } from "@/lib/auth/application-session";
import { can } from "@/lib/auth/permissions";
import { cn } from "@/lib/utils";

export const metadata: Metadata = { title: "Percakapan" };

const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export default async function ConversationDetailPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  if (!UUID_PATTERN.test(id)) notFound();

  return (
    <PermissionGate permission="conversations.read">
      <ConversationDetail id={id} />
    </PermissionGate>
  );
}

async function ConversationDetail({ id }: { id: string }) {
  const session = await requireApplicationSession();

  let conversation: Conversation;
  try {
    conversation = await getConversation(id);
  } catch (error) {
    if (error instanceof ConversationApiError && error.status === 404) {
      notFound();
    }
    return (
      <div className="space-y-4">
        <BackLink />
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive"
        >
          <span>{conversationLoadErrorMessage(error)}</span>
          <RefreshButton />
        </div>
      </div>
    );
  }

  let unitName = "Unit tidak tersedia";
  if (can(session, "education_units.read")) {
    try {
      const units = await listEducationUnits();
      unitName =
        units.units.find((unit) => unit.id === conversation.education_unit_id)
          ?.name ?? unitName;
    } catch {
      // The conversation is still usable without the unit label.
    }
  }

  return (
    <div className="flex min-h-0 flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        <BackLink />
        <div className="min-w-0">
          <h1 className="truncate text-lg font-semibold">
            {conversation.title}
          </h1>
          <p className="truncate text-xs text-muted-foreground">
            {unitName} · Dibuat {formatDateTime(conversation.created_at)} ·
            Aktivitas terakhir{" "}
            {formatDateTime(conversationActivityAt(conversation))}
          </p>
        </div>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {conversation.handling_mode ? (
            <ModeBadge mode={conversation.handling_mode} />
          ) : null}
          <Badge variant={conversationStatusVariant(conversation.status)}>
            {conversationStatusLabel(conversation.status)}
          </Badge>
        </div>
      </div>

      {conversation.handling_mode === "human" ? (
        <Callout tone="warning">
          AI dijeda — mode manusia aktif. Pesan Anda tetap disimpan, tetapi tidak
          memicu balasan AI selama staf menangani percakapan ini.
        </Callout>
      ) : null}

      <div className="h-[calc(100dvh-16rem)] min-h-[28rem]">
        <Chat conversationId={conversation.id} initialMessages={[]} />
      </div>
    </div>
  );
}

function BackLink() {
  return (
    <Link
      href="/conversations"
      className={cn(
        buttonVariants({ variant: "ghost", size: "sm" }),
        "h-11 min-w-11",
      )}
    >
      <ArrowLeft aria-hidden />
      Kembali
    </Link>
  );
}
