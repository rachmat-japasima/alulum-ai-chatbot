import type { Metadata } from "next";
import Link from "next/link";
import {
  ArrowRight,
  Bot,
  Database,
  MessageSquare,
  Radio,
  TriangleAlert,
} from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { MonitoringBadge } from "@/components/admin-status";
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
  formatDateTime,
  type Conversation,
} from "@/lib/api/conversations";
import {
  documentNeedsAttention,
  workflowAttentionLabel,
  type KnowledgeDocumentSummary,
} from "@/lib/api/knowledge";
import {
  getMonitoringSnapshot,
  listAdminConversations,
  listAttentionKnowledgeDocuments,
  listConversations,
} from "@/lib/api/server";
import type { MonitoringSnapshot } from "@/lib/api/admin";
import { loadDashboardSections } from "@/lib/api/dashboard";
import { can } from "@/lib/auth/permissions";
import { requireApplicationSession } from "@/lib/auth/application-session";

export const metadata: Metadata = { title: "Ringkasan" };
export const dynamic = "force-dynamic";

const RECENT_LIMIT = 5;

type RecentItem = {
  id: string;
  title: string;
  at: string;
  href: string;
};

type LoadError = { message: string };

function statusCode(error: unknown): number | null {
  return typeof error === "object" &&
    error !== null &&
    "status" in error &&
    typeof (error as { status?: unknown }).status === "number"
    ? (error as { status: number }).status
    : null;
}

function sectionErrorMessage(error: unknown, unavailable: string, fallback: string): string {
  const status = statusCode(error);
  if (status === 401) return "Sesi Anda tidak valid. Masuk kembali lalu coba lagi.";
  if (status === 403) return "Anda tidak memiliki izin untuk melihat data ini.";
  if (status === 503) return unavailable;
  return fallback;
}

function statusDetail(snapshot: MonitoringSnapshot): string {
  const { components } = snapshot;
  return `PostgreSQL ${components.postgres.latency_ms} ms · Redis ${
    components.redis.status === "unavailable"
      ? "tidak tersedia"
      : `${components.redis.latency_ms} ms`
  } · Agent ${components.agent_runs.running} berjalan`;
}

export default async function OverviewPage() {
  const session = await requireApplicationSession();
  const canReadMonitoring = can(session, "monitoring.read");
  const canReadAdminConversations = can(session, "conversations.admin_read");
  const canReadConversations = can(session, "conversations.read");
  const canReadKnowledge = can(session, "knowledge.read");

  const canReadAnyConversations = canReadAdminConversations || canReadConversations;
  const outcomes = await loadDashboardSections({
    monitoring: canReadMonitoring ? () => getMonitoringSnapshot() : undefined,
    conversations: canReadAdminConversations
      ? () => listAdminConversations({ limit: RECENT_LIMIT, offset: 0 })
      : canReadConversations
        ? () => listConversations({ limit: RECENT_LIMIT, offset: 0 })
        : undefined,
    knowledge: canReadKnowledge
      ? () => listAttentionKnowledgeDocuments(RECENT_LIMIT)
      : undefined,
  });

  let snapshot: MonitoringSnapshot | null = null;
  let monitoringError: LoadError | null = null;
  if (canReadMonitoring && outcomes.monitoring) {
    if (outcomes.monitoring.status === "ok") {
      snapshot = outcomes.monitoring.value as MonitoringSnapshot;
    } else {
      monitoringError = {
        message: sectionErrorMessage(
          outcomes.monitoring.error,
          "Layanan pemantauan sedang tidak tersedia. Coba lagi.",
          "Status layanan tidak dapat dimuat. Coba lagi.",
        ),
      };
    }
  }

  let recent: RecentItem[] = [];
  let recentTotal = 0;
  let conversationsError: LoadError | null = null;
  if (canReadAdminConversations && outcomes.conversations) {
    if (outcomes.conversations.status === "ok") {
      const page = outcomes.conversations.value as Awaited<
        ReturnType<typeof listAdminConversations>
      >;
      recent = page.items.map((conversation) => ({
        id: conversation.id,
        title: conversation.title,
        at: conversation.last_message_at ?? conversation.updated_at,
        href: `/admin/conversations/${conversation.id}`,
      }));
      recentTotal = page.pagination.total;
    } else {
      conversationsError = {
        message: sectionErrorMessage(
          outcomes.conversations.error,
          "Layanan percakapan sedang tidak tersedia. Coba lagi.",
          "Percakapan terbaru tidak dapat dimuat. Coba lagi.",
        ),
      };
    }
  } else if (canReadConversations && outcomes.conversations) {
    if (outcomes.conversations.status === "ok") {
      const page = outcomes.conversations.value as Awaited<
        ReturnType<typeof listConversations>
      >;
      recent = page.conversations.map((conversation: Conversation) => ({
        id: conversation.id,
        title: conversation.title,
        at: conversationActivityAt(conversation),
        href: `/conversations/${conversation.id}`,
      }));
      recentTotal = page.pagination.total;
    } else {
      conversationsError = {
        message: sectionErrorMessage(
          outcomes.conversations.error,
          "Layanan percakapan sedang tidak tersedia. Coba lagi.",
          "Percakapan terbaru tidak dapat dimuat. Coba lagi.",
        ),
      };
    }
  }

  let attention: KnowledgeDocumentSummary[] = [];
  let attentionError: LoadError | null = null;
  if (canReadKnowledge && outcomes.knowledge) {
    if (outcomes.knowledge.status === "ok") {
      const page = outcomes.knowledge.value as Awaited<
        ReturnType<typeof listAttentionKnowledgeDocuments>
      >;
      attention = page.documents.filter(documentNeedsAttention).slice(0, RECENT_LIMIT);
    } else {
      attentionError = {
        message: sectionErrorMessage(
          outcomes.knowledge.error,
          "Layanan pengetahuan sedang tidak tersedia. Coba lagi.",
          "Daftar pengetahuan perlu perhatian tidak dapat dimuat. Coba lagi.",
        ),
      };
    }
  }

  const serviceCards = snapshot
    ? [
        {
          label: "WhatsApp (WAHA)",
          hint: "Kanal WhatsApp",
          icon: MessageSquare,
          status: snapshot.components.waha.status,
          detail:
            snapshot.components.waha.session_status === "connected"
              ? "Sesi aktif"
              : `Sesi ${snapshot.components.waha.session_status}`,
        },
        {
          label: "PostgreSQL",
          hint: "Database utama",
          icon: Database,
          status: snapshot.components.postgres.status,
          detail: `${snapshot.components.postgres.latency_ms} ms`,
        },
        {
          label: "Redis & antrean",
          hint: "Antrean inbound/outbound",
          icon: Radio,
          status: snapshot.components.redis.status,
          detail: `Dead-letter ${snapshot.components.queues.inbound.counts.dead_lettered + snapshot.components.queues.outbox.counts.dead_lettered}`,
        },
        {
          label: "Agent runtime",
          hint: "Runtime agen AI",
          icon: Bot,
          status: snapshot.components.agent_runs.status,
          detail: `${snapshot.components.agent_runs.queued} antre · ${snapshot.components.agent_runs.running} berjalan`,
        },
      ]
    : [];

  return (
    <div className="space-y-6">
      <PageHeader
        title="Ringkasan"
        description="Pantauan singkat kanal, layanan, dan pekerjaan pengetahuan yang perlu perhatian."
      />

      <section aria-labelledby="status-heading" className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 id="status-heading" className="text-sm font-semibold">
            Status layanan
          </h2>
          {canReadMonitoring ? (
            <Link
              href="/monitoring"
              className={buttonVariants({ variant: "ghost", size: "sm" })}
            >
              Detail pemantauan
              <ArrowRight aria-hidden />
            </Link>
          ) : null}
        </div>

        {!canReadMonitoring ? (
          <Card>
            <CardContent className="flex items-start gap-3 p-5 text-sm text-muted-foreground">
              <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
              Status layanan membutuhkan izin Pemantauan Sistem.
            </CardContent>
          </Card>
        ) : monitoringError ? (
          <div
            role="alert"
            className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive"
          >
            <span>{monitoringError.message}</span>
            <RefreshButton />
          </div>
        ) : snapshot ? (
          <>
            <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
              <MonitoringBadge status={snapshot.status} />
              <span>
                Snapshot {formatDateTime(snapshot.generated_at)} WIB ·{" "}
                {statusDetail(snapshot)}
              </span>
            </div>
            <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
              {serviceCards.map((service) => {
                const Icon = service.icon;
                return (
                  <Card key={service.label}>
                    <CardContent className="flex items-start justify-between gap-3 p-5">
                      <div className="min-w-0">
                        <p className="text-sm font-medium">{service.label}</p>
                        <p className="mt-0.5 text-xs text-muted-foreground">
                          {service.hint}
                        </p>
                        <div className="mt-3">
                          <MonitoringBadge status={service.status} />
                        </div>
                        <p className="mt-2 text-xs text-muted-foreground">
                          {service.detail}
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
          </>
        ) : null}
      </section>

      <div className="grid gap-6 lg:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
        <Card>
          <CardHeader className="flex-row items-start justify-between gap-3">
            <div>
              <CardTitle>Percakapan terbaru</CardTitle>
              <CardDescription>
                {canReadAdminConversations
                  ? "Percakapan terbaru di kotak masuk petugas."
                  : "Percakapan web yang terakhir Anda buat atau perbarui."}
              </CardDescription>
            </div>
            {canReadAnyConversations ? (
              <Link
                href={
                  canReadAdminConversations
                    ? "/admin/conversations"
                    : "/conversations"
                }
                className={buttonVariants({ variant: "ghost", size: "sm" })}
              >
                Lihat semua
                <ArrowRight aria-hidden />
              </Link>
            ) : null}
          </CardHeader>
          <CardContent className="space-y-4">
            {!canReadAnyConversations ? (
              <p className="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">
                Percakapan tidak tersedia untuk peran Anda.
              </p>
            ) : conversationsError ? (
              <div
                role="alert"
                className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive"
              >
                <span>{conversationsError.message}</span>
                <RefreshButton />
              </div>
            ) : recent.length === 0 ? (
              <EmptyState
                className="border-0 bg-transparent px-2 py-8"
                title="Belum ada percakapan"
                description={
                  canReadAdminConversations
                    ? "Belum ada percakapan di kotak masuk petugas."
                    : "Buat percakapan dari halaman Percakapan untuk mulai bertanya."
                }
              />
            ) : (
              <>
                <ul className="divide-y rounded-lg border">
                  {recent.map((conversation) => (
                    <li key={conversation.id}>
                      <Link
                        href={conversation.href}
                        className="flex items-start justify-between gap-3 px-4 py-3 transition-colors hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
                      >
                        <p className="min-w-0 truncate text-sm font-medium">
                          {conversation.title}
                        </p>
                        <span className="shrink-0 text-xs text-muted-foreground">
                          {formatDateTime(conversation.at)}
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
          <CardHeader className="flex-row items-start justify-between gap-3">
            <div>
              <CardTitle>Pengetahuan perlu perhatian</CardTitle>
              <CardDescription>
                Dokumen gagal diproses atau menunggu tinjauan.
              </CardDescription>
            </div>
            {canReadKnowledge ? (
              <Link
                href="/knowledge/queue?attention=1"
                className={buttonVariants({ variant: "ghost", size: "sm" })}
              >
                Antrean
                <ArrowRight aria-hidden />
              </Link>
            ) : null}
          </CardHeader>
          <CardContent>
            {!canReadKnowledge ? (
              <p className="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">
                Pengetahuan tidak tersedia untuk peran Anda.
              </p>
            ) : attentionError ? (
              <div
                role="alert"
                className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive"
              >
                <span>{attentionError.message}</span>
                <RefreshButton />
              </div>
            ) : attention.length === 0 ? (
              <EmptyState
                className="border-0 bg-transparent px-2 py-8"
                title="Tidak ada pekerjaan tertunda"
                description="Tidak ada dokumen yang gagal diproses atau menunggu tinjauan."
              />
            ) : (
              <ul className="divide-y rounded-lg border">
                {attention.map((document) => (
                  <li key={document.id}>
                    <Link
                      href={`/knowledge/${document.id}`}
                      className="block px-4 py-3 transition-colors hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
                    >
                      <p className="line-clamp-2 text-sm font-medium">
                        {document.title}
                      </p>
                      <p className="mt-1 text-xs text-muted-foreground">
                        {workflowAttentionLabel(document)}
                      </p>
                    </Link>
                  </li>
                ))}
              </ul>
            )}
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
            Endpoint pemakaian AI belum tersedia di Go API, sehingga metrik
            penggunaan belum dapat ditampilkan.
          </p>
        </CardContent>
      </Card>
    </div>
  );
}
