import type { Metadata } from "next";
import Link from "next/link";
import {
  ArrowRight,
  Bot,
  Database,
  MessageSquare,
  Radio,
} from "lucide-react";
import { DemoDataNotice } from "@/components/demo-data-notice";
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
import {
  demoConversations,
  formatDemoTime,
} from "@/lib/mock/data";
import { can } from "@/lib/auth/permissions";
import { requireApplicationSession } from "@/lib/auth/application-session";

export const metadata: Metadata = { title: "Ringkasan" };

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
                Percakapan yang terakhir diperbarui pada kanal WhatsApp.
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
            {canReadConversations ? (
              <ul className="divide-y rounded-lg border">
                {demoConversations.map((conversation) => (
                  <li key={conversation.id}>
                    <Link
                      href={`/conversations/${conversation.id}`}
                      className="flex items-start justify-between gap-3 px-4 py-3 transition-colors hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
                    >
                      <div className="min-w-0">
                        <p className="truncate text-sm font-medium">
                          {conversation.contactName}
                        </p>
                        <p className="mt-0.5 truncate text-xs text-muted-foreground">
                          {conversation.lastMessage}
                        </p>
                      </div>
                      <span className="shrink-0 text-xs text-muted-foreground">
                        {formatDemoTime(conversation.updatedAt)}
                      </span>
                    </Link>
                  </li>
                ))}
              </ul>
            ) : (
              <p className="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">
                Percakapan tidak tersedia untuk peran Anda.
              </p>
            )}
            <DemoDataNotice />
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
