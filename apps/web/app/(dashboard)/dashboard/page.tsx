import type { Metadata } from "next";
import Link from "next/link";
import {
  ArrowRight,
  Bot,
  Database,
  MessageSquare,
  Radio,
} from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { EmptyState } from "@/components/ui/empty-state";
import { Badge } from "@/components/ui/badge";
import { buttonVariants } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { RefreshButton } from "@/features/conversations/refresh-button";
import {
  conversationActivityAt,
  conversationLoadErrorMessage,
  formatDateTime,
  type Conversation,
} from "@/lib/api/conversations";
import { listConversations } from "@/lib/api/server";
import { can } from "@/lib/auth/permissions";
import { requireApplicationSession } from "@/lib/auth/application-session";

export const metadata: Metadata = { title: "Ringkasan" };

const RECENT_LIMIT = 5;

const services = [
  {
    label: "WhatsApp",
    hint: "Status koneksi WAHA",
    icon: MessageSquare,
  },
  {
    label: "API utama",
    hint: "Health endpoint Go",
    icon: Database,
  },
  {
    label: "Agent runtime",
    hint: "Health internal ADK",
    icon: Bot,
  },
  {
    label: "Antrean",
    hint: "Redis queue",
    icon: Radio,
  },
];

export default async function OverviewPage() {
  const session = await requireApplicationSession();
  const canReadConversations = can(session, "conversations.read");

  let recent: Conversation[] = [];
  let recentTotal = 0;
  let conversationsError: string | null = null;
  if (canReadConversations) {
    try {
      const page = await listConversations({
        limit: RECENT_LIMIT,
        offset: 0,
      });
      recent = page.conversations;
      recentTotal = page.pagination.total;
    } catch (error) {
      conversationsError = conversationLoadErrorMessage(error);
    }
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title="Ringkasan"
        description="Pantauan singkat kanal, layanan, dan pekerjaan pengetahuan yang perlu perhatian."
      />

      <section aria-labelledby="status-heading">
        <h2 id="status-heading" className="sr-only">
          Status layanan
        </h2>
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          {services.map((service) => {
            const Icon = service.icon;
            return (
              <Card key={service.label}>
                <CardContent className="flex items-start justify-between gap-3 p-5">
                  <div className="min-w-0">
                    <p className="text-sm font-medium">{service.label}</p>
                    <p className="mt-0.5 text-xs text-muted-foreground">
                      {service.hint}
                    </p>
                    <p className="mt-3 text-sm text-muted-foreground">
                      Belum terhubung
                    </p>
                  </div>
                  <div className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
                    <Icon className="size-4" aria-hidden />
                  </div>
                </CardContent>
              </Card>
            );
          })}
        </div>
      </section>

      <div className="grid gap-6 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
        <Card>
          <CardHeader className="flex-row items-start justify-between gap-3">
            <div>
              <CardTitle>Percakapan terbaru</CardTitle>
              <CardDescription>
                Percakapan web yang terakhir Anda buat atau perbarui.
              </CardDescription>
            </div>
            <Link
              href="/conversations"
              className={buttonVariants({ variant: "ghost", size: "sm" })}
            >
              Lihat semua
              <ArrowRight aria-hidden />
            </Link>
          </CardHeader>
          <CardContent className="space-y-4">
            {!canReadConversations ? (
              <p className="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">
                Percakapan tidak tersedia untuk peran Anda.
              </p>
            ) : conversationsError ? (
              <div
                role="alert"
                className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive"
              >
                <span>{conversationsError}</span>
                <RefreshButton />
              </div>
            ) : recent.length === 0 ? (
              <EmptyState
                className="border-0 bg-transparent px-2 py-8"
                title="Belum ada percakapan"
                description="Buat percakapan dari halaman Percakapan untuk mulai bertanya."
              />
            ) : (
              <>
                <ul className="divide-y rounded-lg border">
                  {recent.map((conversation) => (
                    <li key={conversation.id}>
                      <Link
                        href={`/conversations/${conversation.id}`}
                        className="flex items-start justify-between gap-3 px-4 py-3 transition-colors hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
                      >
                        <p className="min-w-0 truncate text-sm font-medium">
                          {conversation.title}
                        </p>
                        <span className="shrink-0 text-xs text-muted-foreground">
                          {formatDateTime(conversationActivityAt(conversation))}
                        </span>
                      </Link>
                    </li>
                  ))}
                </ul>
                <p className="text-xs text-muted-foreground">
                  Menampilkan {recent.length} dari {recentTotal} percakapan.
                </p>
              </>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Pengetahuan perlu perhatian</CardTitle>
            <CardDescription>
              Dokumen gagal diproses atau menunggu tinjauan.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <EmptyState
              className="border-0 bg-transparent px-2 py-8"
              title="Tidak ada pekerjaan tertunda"
              description="Daftar ini terisi setelah layanan pengetahuan terhubung."
            />
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader className="flex-row items-center justify-between">
          <div>
            <CardTitle>Penggunaan AI</CardTitle>
            <CardDescription>
              Token dan perkiraan biaya per penyedia, bila tersedia.
            </CardDescription>
          </div>
          <Badge variant="outline">Belum tersedia</Badge>
        </CardHeader>
        <CardContent>
          <p className="text-sm text-muted-foreground">
            Metrik penggunaan akan tampil setelah endpoint pemakaian AI dari Go
            API tersedia.
          </p>
        </CardContent>
      </Card>
    </div>
  );
}
