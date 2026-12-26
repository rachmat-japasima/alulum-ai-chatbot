"use client";

import { useEffect, useState, type ReactNode } from "react";
import {
  Activity,
  Bot,
  Database,
  Globe,
  HardDrive,
  Inbox,
  Layers,
  MessageSquare,
  Upload,
  Search,
} from "lucide-react";
import {
  Callout,
  MonitoringBadge,
  SkeletonRows,
} from "@/components/admin-status";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  adminErrorMessage,
  getMonitoringSnapshot,
  type MonitoringSnapshot,
} from "@/lib/api/admin.ts";
import { formatDateTime } from "@/lib/api/conversations.ts";
import { formatCurrentDeadLetter } from "@/lib/ui/dead-letter.ts";

export function MonitoringView() {
  const [snapshot, setSnapshot] = useState<MonitoringSnapshot | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [reload, setReload] = useState(0);

  useEffect(() => {
    let active = true;
    (async () => {
      setLoading(true);
      setError(null);
      try {
        const next = await getMonitoringSnapshot();
        if (active) setSnapshot(next);
      } catch (caught) {
        if (active) setError(adminErrorMessage(caught));
      } finally {
        if (active) setLoading(false);
      }
    })();
    return () => {
      active = false;
    };
  }, [reload]);

  if (loading) {
    return (
      <div className="space-y-4">
        <MonitoringHeader onReload={() => setReload((value) => value + 1)} />
        <SkeletonRows rows={6} />
      </div>
    );
  }

  if (error || !snapshot) {
    return (
      <div className="space-y-4">
        <MonitoringHeader onReload={() => setReload((value) => value + 1)} />
        <Callout
          tone="danger"
          action={
            <Button variant="outline" className="h-11" onClick={() => setReload((value) => value + 1)}>
              Coba lagi
            </Button>
          }
        >
          {error ?? "Snapshot monitoring tidak dapat dimuat."}
        </Callout>
      </div>
    );
  }

  const { components } = snapshot;
  const partialCount = Object.values(components).filter(
    (component) => "status" in component && component.status === "unavailable",
  ).length;
  const staleWaha = components.waha.status === "stale";

  const summaryTone =
    snapshot.status === "ok" ? "success" : "warning";
  const summaryText =
    snapshot.status === "ok"
      ? "Semua dependensi utama sehat"
      : snapshot.status === "degraded"
        ? "Status terdegradasi — periksa komponen berlabel kuning"
        : `Status sebagian — ${partialCount} dependensi tidak tersedia${staleWaha ? " · 1 snapshot kedaluwarsa" : ""}`;

  return (
    <div className="space-y-5">
      <MonitoringHeader onReload={() => setReload((value) => value + 1)} snapshot={snapshot} />

      <Callout tone={summaryTone}>
        <strong className="block">{summaryText}</strong>
        <span>
          Snapshot konsisten pada {formatDateTime(snapshot.generated_at)} WIB.
          Embedding tetap OFF/FTS-only; tidak ada panggilan LLM untuk health check.
        </span>
      </Callout>

      <div className="grid min-w-0 grid-cols-1 gap-4 lg:grid-cols-2 xl:grid-cols-3">
        <MonitoringCard
          icon={<Database className="size-4" aria-hidden />}
          title="PostgreSQL"
          hint="Database utama"
          badge={<MonitoringBadge status={components.postgres.status} />}
          metric={`${components.postgres.latency_ms} ms`}
          checkedAt={components.postgres.checked_at}
          errorCode={components.postgres.error_code}
        />

        <MonitoringCard
          icon={<Layers className="size-4" aria-hidden />}
          title="Redis"
          hint="Antrean & cache"
          badge={<MonitoringBadge status={components.redis.status} />}
          metric={
            components.redis.status === "unavailable"
              ? "PING gagal · periksa koneksi"
              : `PING ${components.redis.latency_ms} ms`
          }
          checkedAt={components.redis.checked_at}
          errorCode={components.redis.error_code}
          note={
            components.redis.status === "unavailable"
              ? "Penyebab tidak ditampilkan agar kredensial aman."
              : undefined
          }
        />

        <MonitoringCard
          icon={<MessageSquare className="size-4" aria-hidden />}
          title="WAHA (WhatsApp)"
          hint="Kanal WhatsApp"
          badge={<MonitoringBadge status={components.waha.status} />}
          metric={
            components.waha.status === "stale"
              ? `Data terakhir: sesi ${components.waha.session_status} · ${ageText(components.waha.observed_at)}`
              : `Sesi ${components.waha.session_status === "connected" ? "aktif" : components.waha.session_status}`
          }
          checkedAt={components.waha.checked_at}
          observedAt={components.waha.observed_at}
          errorCode={components.waha.error_code}
          note={
            components.waha.status === "stale"
              ? "Snapshot tidak diperbarui; jangan anggap sehat."
              : "Webhook dapat menerima pesan tanpa transmisi baru."
          }
        />

        <MonitoringCard
          icon={<Inbox className="size-4" aria-hidden />}
          title="Antrean inbound"
          hint="Redis queue"
          badge={<MonitoringBadge status={components.queues.inbound.status} />}
          metric={`${components.queues.inbound.counts.queued} antre · ${components.queues.inbound.counts.leased} diproses`}
          checkedAt={components.queues.inbound.checked_at}
          errorCode={components.queues.inbound.error_code}
          note={`24 jam: ${components.queues.inbound.last_24h.succeeded} selesai · ${components.queues.inbound.last_24h.failed} gagal · ${components.queues.inbound.last_24h.dead_lettered} dead-letter`}
          deadLetter={formatCurrentDeadLetter({
            count: components.queues.inbound.counts.dead_lettered,
            oldestAgeSeconds: components.queues.inbound.oldest_dead_letter_age_seconds,
          })}
        />

        <MonitoringCard
          icon={<Upload className="size-4" aria-hidden />}
          title="Antrean outbound"
          hint="Redis queue"
          badge={<MonitoringBadge status={components.queues.outbox.status} />}
          metric={`${components.queues.outbox.counts.pending} tertunda · ${components.queues.outbox.counts.processing} diproses`}
          checkedAt={components.queues.outbox.checked_at}
          errorCode={components.queues.outbox.error_code}
          note={`24 jam: ${components.queues.outbox.last_24h.sent} terkirim · ${components.queues.outbox.last_24h.failed} gagal · ${components.queues.outbox.last_24h.dead_lettered} dead-letter`}
          deadLetter={formatCurrentDeadLetter({
            count: components.queues.outbox.counts.dead_lettered,
            oldestAgeSeconds: components.queues.outbox.oldest_dead_letter_age_seconds,
          })}
        />

        <MonitoringCard
          icon={<Bot className="size-4" aria-hidden />}
          title="Agent run"
          hint="Python ADK"
          badge={<MonitoringBadge status={components.agent_runs.status} />}
          metric={`${components.agent_runs.queued} antre · ${components.agent_runs.running} berjalan`}
          checkedAt={components.agent_runs.checked_at}
          errorCode={components.agent_runs.error_code}
          note={`24 jam: ${components.agent_runs.last_24h.completed} selesai · ${components.agent_runs.last_24h.failed} gagal · ${components.agent_runs.last_24h.cancelled} dibatalkan`}
        />

        <MonitoringCard
          icon={<Search className="size-4" aria-hidden />}
          title="Knowledge perlu perhatian"
          hint="Perhatian · jobs"
          badge={<MonitoringBadge status={components.knowledge_attention.status} />}
          metric={`${components.knowledge_attention.attention_count} dokumen perlu tindakan`}
          checkedAt={components.knowledge_attention.checked_at}
          errorCode={components.knowledge_attention.error_code}
          note="Tautkan ke antrean knowledge terfilter attention."
        />

        <MonitoringCard
          icon={<Globe className="size-4" aria-hidden />}
          title="Provider & kanal"
          hint="LLM & kanal web"
          badge={<MonitoringBadge status={components.provider.status} />}
          metric={
            components.provider.status === "unavailable"
              ? "Provider tidak dapat diverifikasi"
              : `Provider ${components.provider.chat.provider ?? "tidak diketahui"} · ${components.provider.agent_runtime.status}`
          }
          checkedAt={components.provider.checked_at}
          errorCode={components.provider.error_code}
          note="Webhook web tetap sehat secara terpisah."
        />

        <MonitoringCard
          icon={<HardDrive className="size-4" aria-hidden />}
          title="Embedding"
          hint="Retrieval"
          badge={<MonitoringBadge status="disabled" />}
          metric="OFF · FTS-only · Gate 3A diparkir"
          checkedAt={components.embedding.checked_at}
          note="KNOWLEDGE_EMBEDDING_ENABLED=false. Tidak ada aktivasi dari UI."
        />
      </div>

      <p className="text-xs leading-relaxed text-muted-foreground">
        Kegagalan satu dependensi tidak pernah menandai dependensi lain sebagai sehat.
        Status healthy, degraded, unavailable, dan stale dibedakan lewat label + ikon,
        bukan warna saja. Waktu pemeriksaan ditampilkan per kartu.
      </p>
    </div>
  );
}

function MonitoringHeader({
  onReload,
  snapshot,
}: {
  onReload: () => void;
  snapshot?: MonitoringSnapshot;
}) {
  return (
    <div className="flex flex-wrap items-start justify-between gap-4">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight">Pemantauan Sistem</h1>
        <p className="mt-1 max-w-2xl text-sm text-muted-foreground">
          Status nyata dependensi, antrean, dan kanal. Setiap status membawa
          timestamp dan kode error aman tanpa secret.
        </p>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {snapshot ? (
          <Badge variant="outline" className="h-11 gap-1.5 px-3 text-xs">
            <Activity className="size-3.5" aria-hidden />
            Snapshot {formatDateTime(snapshot.generated_at)}
          </Badge>
        ) : null}
        <Button variant="outline" className="h-11" onClick={onReload}>
          Muat ulang
        </Button>
      </div>
    </div>
  );
}

function MonitoringCard({
  icon,
  title,
  hint,
  badge,
  metric,
  checkedAt,
  observedAt,
  errorCode,
  note,
  deadLetter,
}: {
  icon: ReactNode;
  title: string;
  hint: string;
  badge: ReactNode;
  metric: string;
  checkedAt: string;
  observedAt?: string | null;
  errorCode?: string | null;
  note?: string;
  deadLetter?: string;
}) {
  return (
    <Card className="min-w-0">
      <CardHeader className="flex-row flex-wrap items-start justify-between gap-2 space-y-0">
        <div className="flex min-w-0 flex-1 items-start gap-3">
          <div className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
            {icon}
          </div>
          <div className="min-w-0">
            <CardTitle className="break-words text-sm">{title}</CardTitle>
            <p className="text-xs text-muted-foreground">{hint}</p>
          </div>
        </div>
        <div className="shrink-0">{badge}</div>
      </CardHeader>
      <CardContent className="space-y-2">
        <p className="text-sm font-medium break-words">{metric}</p>
        <p className="flex items-center gap-1 text-[11px] text-muted-foreground">
          <Activity className="size-3" aria-hidden />
          Diperiksa {formatDateTime(checkedAt)} WIB
        </p>
        {observedAt ? (
          <p className="text-[11px] text-muted-foreground">
            Data terakhir {formatDateTime(observedAt)} WIB ({ageText(observedAt)})
          </p>
        ) : null}
        {errorCode ? (
          <p className="inline-flex rounded-full border px-2 py-0.5 font-mono text-[10.5px] text-muted-foreground">
            {errorCode}
          </p>
        ) : null}
        {note ? <p className="text-xs leading-relaxed text-muted-foreground break-words">{note}</p> : null}
        {deadLetter ? (
          <p className="text-xs font-medium leading-relaxed text-muted-foreground break-words">
            {deadLetter}
          </p>
        ) : null}
      </CardContent>
    </Card>
  );
}

function ageText(observedAt: string | null): string {
  if (!observedAt) return "tidak diketahui";
  const delta = Date.now() - new Date(observedAt).getTime();
  if (!Number.isFinite(delta) || delta < 0) return "baru saja";
  const minutes = Math.round(delta / 60_000);
  return minutes < 1 ? "baru saja" : `${minutes} mnt`;
}
