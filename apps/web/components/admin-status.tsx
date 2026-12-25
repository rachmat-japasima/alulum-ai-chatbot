import type * as React from "react";
import {
  AlertCircle,
  AlertTriangle,
  Bot,
  CheckCircle2,
  Info,
  UserCheck,
  XCircle,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";

export function ModeBadge({ mode }: { mode: "ai" | "human" }) {
  return mode === "human" ? (
    <Badge variant="warning" className="gap-1.5">
      <UserCheck className="size-3.5" aria-hidden />
      Manusia · AI dijeda
    </Badge>
  ) : (
    <Badge variant="outline" className="gap-1.5 border-info/30 bg-info/10 text-info">
      <Bot className="size-3.5" aria-hidden />
      AI aktif
    </Badge>
  );
}

export function ConversationStatusBadge({
  status,
}: {
  status: "active" | "closed" | "archived";
}) {
  const label = status === "active" ? "Aktif" : status === "closed" ? "Selesai" : "Diarsipkan";
  const variant = status === "active" ? "success" : status === "closed" ? "secondary" : "outline";
  return <Badge variant={variant}>{label}</Badge>;
}

export function UserStatusBadge({ status }: { status: "active" | "inactive" }) {
  return status === "active" ? (
    <Badge variant="success" className="gap-1">
      <CheckCircle2 className="size-3" aria-hidden />
      Aktif
    </Badge>
  ) : (
    <Badge variant="outline" className="gap-1">
      <XCircle className="size-3" aria-hidden />
      Nonaktif
    </Badge>
  );
}

export function OutcomeBadge({
  outcome,
}: {
  outcome: "success" | "failure" | "denied" | "indeterminate";
}) {
  if (outcome === "success") {
    return (
      <Badge variant="success" className="gap-1">
        <CheckCircle2 className="size-3" aria-hidden />
        Berhasil
      </Badge>
    );
  }
  if (outcome === "denied") {
    return (
      <Badge variant="destructive" className="gap-1">
        <AlertTriangle className="size-3" aria-hidden />
        Ditolak
      </Badge>
    );
  }
  if (outcome === "indeterminate") {
    return (
      <Badge variant="warning" className="gap-1">
        <AlertTriangle className="size-3" aria-hidden />
        Tidak pasti
      </Badge>
    );
  }
  return (
    <Badge variant="destructive" className="gap-1">
      <XCircle className="size-3" aria-hidden />
      Gagal
    </Badge>
  );
}

export function MonitoringBadge({
  status,
}: {
  status: "ok" | "degraded" | "stale" | "unavailable" | "not_configured" | "disabled" | "partial";
}) {
  const config = {
    ok: { label: "Sehat", variant: "success" as const, icon: CheckCircle2 },
    degraded: { label: "Terdegradasi", variant: "warning" as const, icon: AlertTriangle },
    stale: { label: "Kedaluwarsa", variant: "warning" as const, icon: AlertTriangle },
    unavailable: { label: "Tidak tersedia", variant: "destructive" as const, icon: AlertCircle },
    not_configured: { label: "Belum dikonfigurasi", variant: "outline" as const, icon: Info },
    disabled: { label: "OFF / FTS-only", variant: "outline" as const, icon: Info },
    partial: { label: "Status sebagian", variant: "warning" as const, icon: AlertTriangle },
  }[status];
  const Icon = config.icon;
  return (
    <Badge variant={config.variant} className="gap-1">
      <Icon className="size-3" aria-hidden />
      {config.label}
    </Badge>
  );
}

export function Callout({
  tone = "info",
  children,
  action,
  className,
}: {
  tone?: "info" | "warning" | "success" | "danger";
  children: React.ReactNode;
  action?: React.ReactNode;
  className?: string;
}) {
  const styles = {
    info: "border-info/30 bg-info/10 text-info",
    warning: "border-warning/40 bg-warning/10 text-warning-strong",
    success: "border-success/30 bg-success/10 text-success",
    danger: "border-destructive/30 bg-destructive/10 text-destructive-strong",
  }[tone];
  return (
    <div
      role={tone === "danger" || tone === "warning" ? "alert" : "status"}
      className={cn(
        "flex flex-wrap items-start justify-between gap-3 rounded-xl border px-4 py-3 text-sm",
        styles,
        className,
      )}
    >
      <div className="min-w-0 flex-1 leading-relaxed">{children}</div>
      {action ? <div className="shrink-0">{action}</div> : null}
    </div>
  );
}

export function SkeletonRows({ rows = 4 }: { rows?: number }) {
  return (
    <div className="space-y-3" aria-label="Memuat data" role="status">
      {Array.from({ length: rows }).map((_, index) => (
        <div
          key={index}
          className="h-20 animate-pulse rounded-xl border bg-muted/60"
        />
      ))}
    </div>
  );
}
