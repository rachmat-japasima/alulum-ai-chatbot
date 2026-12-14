"use client";

import type * as React from "react";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import {
  AlertCircle,
  AlertTriangle,
  Archive,
  BadgeCheck,
  CheckCircle2,
  Clock,
  FileText,
  History,
  Info,
  LoaderCircle,
  X,
  XCircle,
  type LucideIcon,
} from "lucide-react";
import { Button, buttonVariants } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { EmptyState } from "@/components/ui/empty-state";
import { cn } from "@/lib/utils";
import type {
  KnowledgeDocumentStatus,
  KnowledgeReviewDecision,
  KnowledgeVersionStatus,
} from "@/lib/api/knowledge.ts";
import { versionStatusLabel } from "./format.ts";

type BadgeVariant =
  | "default"
  | "secondary"
  | "outline"
  | "success"
  | "warning"
  | "destructive";

const INFO_BADGE =
  "border-[#1F5F8B]/30 bg-[#1F5F8B]/10 text-[#1F5F8B] dark:text-[#8CB8D6]";
const NEUTRAL_BADGE = "text-muted-foreground";

type StatusTone = {
  variant: BadgeVariant;
  className?: string;
  icon: LucideIcon;
  spin?: boolean;
};

const STATUS_TONES: Record<
  KnowledgeDocumentStatus | KnowledgeVersionStatus,
  StatusTone
> = {
  draft: { variant: "outline", className: NEUTRAL_BADGE, icon: FileText },
  processing: {
    variant: "outline",
    className: INFO_BADGE,
    icon: LoaderCircle,
    spin: true,
  },
  pending_review: { variant: "warning", icon: Clock },
  approved: { variant: "outline", className: INFO_BADGE, icon: BadgeCheck },
  published: { variant: "success", icon: CheckCircle2 },
  rejected: { variant: "destructive", icon: XCircle },
  failed: { variant: "destructive", icon: AlertCircle },
  archived: { variant: "outline", className: NEUTRAL_BADGE, icon: Archive },
  superseded: { variant: "outline", className: NEUTRAL_BADGE, icon: History },
};

export function StatusBadge({
  status,
  decision,
  label,
}: {
  status: KnowledgeDocumentStatus | KnowledgeVersionStatus;
  decision?: KnowledgeReviewDecision | null;
  label?: string;
}) {
  const tone = STATUS_TONES[status] ?? STATUS_TONES.draft;
  const needsCorrection =
    status === "pending_review" && decision === "changes_requested";
  const Icon = needsCorrection ? AlertTriangle : tone.icon;
  return (
    <Badge
      variant={needsCorrection ? "warning" : tone.variant}
      className={cn("gap-1 px-2 py-1", tone.className)}
    >
      <Icon
        className={cn(
          "size-3.5",
          tone.spin && "animate-spin motion-reduce:animate-none",
        )}
        aria-hidden
      />
      <span>
        {label ??
          (status === "draft" ? "Draf" : versionStatusLabel(status, decision))}
      </span>
    </Badge>
  );
}

export function AlertBox({
  tone = "info",
  title,
  children,
  action,
  live = false,
}: {
  tone?: "info" | "warning" | "success" | "danger";
  title?: string;
  children?: React.ReactNode;
  action?: React.ReactNode;
  live?: boolean;
}) {
  const className =
    tone === "warning"
      ? "border-amber-600/30 bg-amber-500/10 text-amber-900 dark:text-amber-200"
      : tone === "success"
        ? "border-emerald-600/30 bg-emerald-600/10 text-emerald-900 dark:text-emerald-200"
        : tone === "danger"
          ? "border-destructive/30 bg-destructive/5 text-destructive"
          : "border-[#1F5F8B]/30 bg-[#1F5F8B]/10 text-[#1F5F8B] dark:text-[#8CB8D6]";
  const Icon =
    tone === "warning"
      ? AlertTriangle
      : tone === "success"
        ? CheckCircle2
        : tone === "danger"
          ? AlertCircle
          : Info;
  return (
    <div
      role={tone === "danger" ? "alert" : live ? "status" : undefined}
      className={cn(
        "flex flex-wrap items-start gap-3 rounded-lg border p-4 text-sm",
        className,
      )}
    >
      <Icon className="mt-0.5 size-4 shrink-0" aria-hidden />
      <div className="min-w-0 flex-1 space-y-1">
        {title ? <p className="font-semibold">{title}</p> : null}
        {children ? <div className="text-sm">{children}</div> : null}
      </div>
      {action ? <div className="shrink-0">{action}</div> : null}
    </div>
  );
}

export function LoadingPanel({ label }: { label: string }) {
  return (
    <div
      role="status"
      className="flex items-center gap-3 rounded-xl border bg-card px-4 py-6 text-sm text-muted-foreground"
    >
      <LoaderCircle
        className="size-4 animate-spin motion-reduce:animate-none"
        aria-hidden
      />
      {label}
    </div>
  );
}

export function ErrorPanel({
  title = "Data tidak dapat dimuat",
  message,
  onRetry,
  backHref,
}: {
  title?: string;
  message: string;
  onRetry?: () => void;
  backHref?: string;
}) {
  return (
    <div
      role="alert"
      className="rounded-xl border border-destructive/30 bg-destructive/5 p-5 text-sm text-destructive"
    >
      <h2 className="font-semibold">{title}</h2>
      <p className="mt-1">{message}</p>
      <div className="mt-4 flex flex-wrap gap-2">
        {onRetry ? (
          <Button variant="outline" className="h-11 min-w-11" onClick={onRetry}>
            Coba lagi
          </Button>
        ) : null}
        {backHref ? (
          <a
            href={backHref}
            className={cn(
              buttonVariants({ variant: "outline" }),
              "h-11 min-w-11",
            )}
          >
            Kembali ke daftar
          </a>
        ) : null}
      </div>
    </div>
  );
}

export function EmptyPanel({
  title,
  description,
  action,
}: {
  title: string;
  description?: string;
  action?: React.ReactNode;
}) {
  return (
    <EmptyState
      icon={<FileText className="size-8" />}
      title={title}
      description={description}
      action={action}
    />
  );
}

export function ProgressBar({ value, label }: { value: number; label: string }) {
  const clamped = Math.max(0, Math.min(100, Math.round(value)));
  return (
    <div className="space-y-2">
      <div
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={clamped}
        aria-label={label}
        className="h-2.5 w-full overflow-hidden rounded-full bg-muted"
      >
        <div
          className="h-full rounded-full bg-primary transition-[width] motion-reduce:transition-none"
          style={{ width: `${clamped}%` }}
        />
      </div>
      <p className="text-right text-xs font-medium text-muted-foreground">
        {clamped}%
      </p>
    </div>
  );
}

function focusableElements(root: HTMLElement | null): HTMLElement[] {
  if (!root) return [];
  return Array.from(
    root.querySelectorAll<HTMLElement>(
      'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
    ),
  ).filter((element) => element.offsetParent !== null || element === root);
}

export function Dialog({
  open,
  onClose,
  title,
  description,
  children,
  footer,
  destructive = false,
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  description?: string;
  children?: React.ReactNode;
  footer?: React.ReactNode;
  destructive?: boolean;
}) {
  const titleId = useId();
  const descriptionId = useId();
  const panelRef = useRef<HTMLDivElement>(null);
  const restoreRef = useRef<HTMLElement | null>(null);
  const onCloseRef = useRef(onClose);

  useEffect(() => {
    onCloseRef.current = onClose;
  });

  useEffect(() => {
    if (!open) return;
    restoreRef.current = document.activeElement as HTMLElement | null;
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    const timer = window.setTimeout(() => {
      const root = panelRef.current;
      const preferred = root?.querySelector<HTMLElement>("[data-autofocus]");
      (preferred ?? focusableElements(root)[0] ?? root)?.focus();
    }, 0);

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        onCloseRef.current();
        return;
      }
      if (event.key !== "Tab") return;
      const nodes = focusableElements(panelRef.current);
      if (nodes.length === 0) {
        event.preventDefault();
        panelRef.current?.focus();
        return;
      }
      const first = nodes[0];
      const last = nodes[nodes.length - 1];
      if (event.shiftKey && document.activeElement === first) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
      }
    };

    document.addEventListener("keydown", onKeyDown);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener("keydown", onKeyDown);
      document.body.style.overflow = previousOverflow;
      restoreRef.current?.focus();
    };
  }, [open]);

  if (!open) return null;

  return (
    <div className="fixed inset-0 z-50 flex items-end justify-center p-0 sm:items-center sm:p-4">
      <div
        className="absolute inset-0 bg-black/40"
        aria-hidden
        onClick={destructive ? undefined : onClose}
      />
      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={description ? descriptionId : undefined}
        tabIndex={-1}
        className="relative flex max-h-[calc(100dvh-1rem)] w-full flex-col overflow-hidden rounded-t-2xl border bg-card text-card-foreground shadow-xl sm:max-w-lg sm:rounded-xl"
      >
        <div className="flex items-start gap-3 border-b px-5 py-4">
          <div className="min-w-0 flex-1">
            <h2 id={titleId} className="text-lg font-semibold">
              {title}
            </h2>
            {description ? (
              <p id={descriptionId} className="mt-1 text-sm text-muted-foreground">
                {description}
              </p>
            ) : null}
          </div>
          <Button
            variant="ghost"
            size="icon"
            className="size-11"
            aria-label="Tutup dialog"
            onClick={onClose}
          >
            <X aria-hidden />
          </Button>
        </div>
        <div className="overflow-y-auto px-5 py-4">{children}</div>
        {footer ? (
          <div className="flex flex-wrap justify-end gap-2 border-t px-5 py-4">
            {footer}
          </div>
        ) : null}
      </div>
    </div>
  );
}

type AsyncState<T> =
  | { status: "loading" }
  | { status: "ready"; data: T }
  | { status: "error"; error: unknown };

/**
 * Small client-side loader. `key` identifies the requested resource; callers
 * refresh by calling `reload` after a mutation.
 */
export function useAsync<T>(key: string, load: () => Promise<T>) {
  const [state, setState] = useState<AsyncState<T>>({ status: "loading" });
  const [resolvedKey, setResolvedKey] = useState<string | null>(null);
  const [nonce, setNonce] = useState(0);
  const loadRef = useRef(load);
  const requestKey = `${key}#${nonce}`;

  useEffect(() => {
    loadRef.current = load;
  });

  useEffect(() => {
    let active = true;
    void loadRef.current().then(
      (data) => {
        if (!active) return;
        setState({ status: "ready", data });
        setResolvedKey(requestKey);
      },
      (error: unknown) => {
        if (!active) return;
        setState({ status: "error", error });
        setResolvedKey(requestKey);
      },
    );
    return () => {
      active = false;
    };
  }, [requestKey]);

  const reload = useCallback(() => setNonce((value) => value + 1), []);
  return {
    state:
      resolvedKey === requestKey ? state : ({ status: "loading" } as AsyncState<T>),
    reload,
  };
}

export function SectionCard({
  title,
  description,
  actions,
  children,
  className,
}: {
  title: string;
  description?: string;
  actions?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
}) {
  return (
    <section className={cn("rounded-xl border bg-card shadow-sm", className)}>
      <div className="flex flex-wrap items-start justify-between gap-3 border-b px-5 py-4">
        <div className="min-w-0">
          <h2 className="text-base font-semibold leading-tight">{title}</h2>
          {description ? (
            <p className="mt-1 text-sm text-muted-foreground">{description}</p>
          ) : null}
        </div>
        {actions ? <div className="flex flex-wrap gap-2">{actions}</div> : null}
      </div>
      <div className="px-5 py-4">{children}</div>
    </section>
  );
}

export function MetaItem({
  label,
  children,
}: {
  label: string;
  children: React.ReactNode;
}) {
  return (
    <div className="min-w-0">
      <dt className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">
        {label}
      </dt>
      <dd className="mt-1 break-words text-sm font-medium">{children}</dd>
    </div>
  );
}

export function Toast({
  message,
  tone = "success",
  onClose,
}: {
  message: string;
  tone?: "success" | "warning" | "danger";
  onClose?: () => void;
}) {
  return (
    <AlertBox
      tone={tone}
      live
      action={
        onClose ? (
          <Button
            variant="ghost"
            size="sm"
            className="h-11 min-w-11"
            onClick={onClose}
            aria-label="Tutup pemberitahuan"
          >
            <X aria-hidden />
          </Button>
        ) : undefined
      }
    >
      {message}
    </AlertBox>
  );
}
