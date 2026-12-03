import type { Metadata } from "next";
import Link from "next/link";
import { MessagesSquare } from "lucide-react";
import { DemoDataNotice } from "@/components/demo-data-notice";
import { PageHeader } from "@/components/page-header";
import { PermissionGate } from "@/components/permission-gate";
import { Badge } from "@/components/ui/badge";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { EmptyState } from "@/components/ui/empty-state";
import {
  demoConversations,
  formatDemoTime,
  type MockConversation,
} from "@/lib/mock/data";

export const metadata: Metadata = { title: "Percakapan" };

function statusVariant(status: MockConversation["status"]) {
  if (status === "Aktif") return "success" as const;
  if (status === "Menunggu klarifikasi") return "warning" as const;
  return "secondary" as const;
}

function initials(name: string): string {
  return name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((part) => part[0]?.toUpperCase() ?? "")
    .join("");
}

export default function ConversationsPage() {
  return (
    <PermissionGate permission="conversations.read">
      <div className="space-y-6">
        <PageHeader
          title="Percakapan"
          description="Riwayat percakapan WhatsApp beserta status, unit, dan kanal."
        />

        <Card>
          <CardHeader>
            <CardTitle>Daftar percakapan</CardTitle>
            <CardDescription>
              Urut berdasarkan pembaruan terakhir. Nomor ditampilkan dalam
              bentuk tersamarkan.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            {demoConversations.length === 0 ? (
              <EmptyState
                icon={<MessagesSquare className="size-8" />}
                title="Belum ada percakapan"
                description="Percakapan akan muncul setelah pesan WhatsApp pertama diterima."
              />
            ) : (
              <ul className="divide-y rounded-lg border">
                {demoConversations.map((conversation) => (
                  <li key={conversation.id}>
                    <Link
                      href={`/conversations/${conversation.id}`}
                      className="flex items-start gap-3 px-4 py-4 transition-colors hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
                    >
                      <div
                        className="flex size-9 shrink-0 items-center justify-center rounded-full bg-primary/10 text-xs font-semibold text-primary"
                        aria-hidden
                      >
                        {initials(conversation.contactName)}
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <p className="truncate text-sm font-medium">
                            {conversation.contactName}
                          </p>
                          <Badge variant={statusVariant(conversation.status)}>
                            {conversation.status}
                          </Badge>
                          <span className="ml-auto shrink-0 text-xs text-muted-foreground">
                            {formatDemoTime(conversation.updatedAt)}
                          </span>
                        </div>
                        <p className="mt-0.5 truncate text-sm text-muted-foreground">
                          {conversation.lastMessage}
                        </p>
                        <p className="mt-1 text-xs text-muted-foreground">
                          {conversation.phoneMasked} · {conversation.unit} ·{" "}
                          {conversation.channel}
                        </p>
                      </div>
                    </Link>
                  </li>
                ))}
              </ul>
            )}
            <DemoDataNotice />
          </CardContent>
        </Card>
      </div>
    </PermissionGate>
  );
}
