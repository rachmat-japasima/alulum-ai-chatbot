"use client";

import type * as React from "react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import Link from "next/link";
import {
  Activity,
  AlertCircle,
  BookOpen,
  ChevronRight,
  MessagesSquare,
  RefreshCw,
  X,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import type { Permission } from "@/lib/auth/types";
import { focusableInDrawer, nextDrawerFocus } from "@/lib/ui/nav-focus";
import { cn } from "@/lib/utils";
import {
  activityAccess,
  badgeText,
  deriveActivityView,
  deriveAttentionCount,
  fetchActivityOutcomes,
  fetchBadgeOutcomes,
  formatClock,
  triggerLabel,
  type ActivityAccess,
  type ActivityOutcomes,
  type ActivityView,
  type AttentionRow,
  type RunningTile,
} from "./activity-data";

const PANEL_ID = "activity-center-panel";
const TITLE_ID = "activity-center-title";

function useIsMobile(): boolean {
  const [isMobile, setIsMobile] = useState(false);
  useEffect(() => {
    const media = window.matchMedia("(max-width: 767px)");
    const update = () => setIsMobile(media.matches);
    update();
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, []);
  return isMobile;
}

export function ActivityCenter({
  permissions,
}: {
  permissions: readonly Permission[];
}) {
  const permissionsKey = permissions.join(",");
  const permissionList = useMemo(
    () => (permissionsKey ? permissionsKey.split(",") : []),
    [permissionsKey],
  );
  const access = useMemo(() => activityAccess(permissionList), [permissionList]);
  const isMobile = useIsMobile();
  const [open, setOpen] = useState(false);
  const [loading, setLoading] = useState(false);
  const [outcomes, setOutcomes] = useState<ActivityOutcomes | null>(null);
  const [updatedAt, setUpdatedAt] = useState<Date | null>(null);
  const [liveMessage, setLiveMessage] = useState("");
  const [badgeCount, setBadgeCount] = useState(0);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const refreshRef = useRef<HTMLButtonElement>(null);
  const requestSeq = useRef(0);
  const panelLoaded = useRef(false);

  useEffect(() => {
    if (!access.any) return;
    let active = true;
    fetchBadgeOutcomes(permissionList)
      .then((result) => {
        if (!active || panelLoaded.current) return;
        const unauthorized = [
          result.monitoring,
          result.knowledge,
          result.humanConversations,
        ].some((outcome) => outcome.status === "unauthorized");
        setBadgeCount(
          unauthorized ? 0 : deriveAttentionCount(permissionList, result),
        );
      })
      .catch(() => {
        // Badge is optional; the panel still reports load errors on open.
      });
    return () => {
      active = false;
    };
  }, [access.any, permissionList]);

  async function load(manual: boolean) {
    const seq = ++requestSeq.current;
    setLoading(true);
    setLiveMessage("");
    const result = await fetchActivityOutcomes(permissionList);
    if (seq !== requestSeq.current) return;
    panelLoaded.current = true;
    setOutcomes(result);
    setUpdatedAt(new Date());
    setLoading(false);
    const all = [
      result.monitoring,
      result.knowledge,
      result.humanConversations,
      result.activeConversations,
    ];
    const unauthorized = all.some((outcome) => outcome.status === "unauthorized");
    const hasError = all.some((outcome) => outcome.status === "error");
    setBadgeCount(
      unauthorized ? 0 : deriveAttentionCount(permissionList, result),
    );
    setLiveMessage(manual && !unauthorized && !hasError ? "Aktivitas diperbarui." : "");
  }

  const closePanel = useCallback((returnFocus: boolean) => {
    setOpen(false);
    setLiveMessage("");
    if (returnFocus) triggerRef.current?.focus();
  }, []);

  function openPanel() {
    setOpen(true);
    void load(false);
  }

  function togglePanel() {
    if (open) closePanel(false);
    else openPanel();
  }

  useEffect(() => {
    if (!open) return;
    const frame = window.requestAnimationFrame(() => {
      refreshRef.current?.focus();
    });
    return () => window.cancelAnimationFrame(frame);
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        closePanel(true);
        return;
      }
      if (event.key !== "Tab") return;
      const panel = panelRef.current;
      if (!panel) return;
      const focusables = focusableInDrawer(panel);
      const activeIndex = focusables.indexOf(
        document.activeElement as HTMLElement,
      );
      if (isMobile) {
        const target = nextDrawerFocus(
          focusables.length,
          activeIndex,
          event.shiftKey,
        );
        if (target !== null) {
          event.preventDefault();
          focusables[target]?.focus();
        }
        return;
      }
      const atEdge = event.shiftKey
        ? activeIndex <= 0
        : activeIndex === focusables.length - 1;
      if (atEdge) {
        event.preventDefault();
        closePanel(true);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [open, isMobile, closePanel]);

  useEffect(() => {
    if (!open || isMobile) return;
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as Node;
      if (panelRef.current?.contains(target)) return;
      if (triggerRef.current?.contains(target)) return;
      setOpen(false);
      setLiveMessage("");
    };
    document.addEventListener("pointerdown", onPointerDown);
    return () => document.removeEventListener("pointerdown", onPointerDown);
  }, [open, isMobile]);

  if (!access.any) return null;

  const view = outcomes
    ? deriveActivityView(
        permissionList,
        outcomes,
        updatedAt ? updatedAt.getTime() : 0,
      )
    : null;

  return (
    <>
      <ActivityCenterTrigger
        triggerRef={triggerRef}
        open={open}
        badgeCount={badgeCount}
        onClick={togglePanel}
      />

      {open ? (
        <ActivityCenterPanel
          panelRef={panelRef}
          refreshRef={refreshRef}
          isMobile={isMobile}
          loading={loading}
          view={view}
          updatedAt={updatedAt}
          liveMessage={liveMessage}
          access={access}
          onClose={() => closePanel(true)}
          onNavigate={() => closePanel(false)}
          onRefresh={() => {
            if (!loading) void load(true);
          }}
        />
      ) : null}
    </>
  );
}

export function ActivityCenterTrigger({
  triggerRef,
  open,
  badgeCount,
  onClick,
}: {
  triggerRef: React.RefObject<HTMLButtonElement | null>;
  open: boolean;
  badgeCount: number;
  onClick: () => void;
}) {
  const badge = badgeText(badgeCount);
  return (
    <Button
      ref={triggerRef}
      variant="ghost"
      size="icon"
      className={cn("relative h-11 w-11 [&_svg]:size-5", open && "bg-accent")}
      aria-label={triggerLabel(badgeCount)}
      aria-haspopup="dialog"
      aria-expanded={open}
      aria-controls={PANEL_ID}
      onClick={onClick}
    >
      <Activity aria-hidden />
      {badge ? (
        <span
          aria-hidden
          data-testid="activity-center-badge"
          className="absolute -right-0.5 -top-0.5 flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-destructive-strong px-1 text-[11px] font-bold leading-none text-destructive-foreground"
        >
          {badge}
        </span>
      ) : null}
    </Button>
  );
}

export function ActivityCenterPanel({
  panelRef,
  refreshRef,
  isMobile,
  loading,
  view,
  updatedAt,
  liveMessage,
  access,
  onClose,
  onNavigate,
  onRefresh,
}: {
  panelRef: React.RefObject<HTMLDivElement | null>;
  refreshRef: React.RefObject<HTMLButtonElement | null>;
  isMobile: boolean;
  loading: boolean;
  view: ActivityView | null;
  updatedAt: Date | null;
  liveMessage: string;
  access: ActivityAccess;
  onClose: () => void;
  onNavigate: () => void;
  onRefresh: () => void;
}) {
  const subtitle = loading
    ? "Memuat aktivitas…"
    : updatedAt
      ? `Diperbarui ${formatClock(updatedAt)}`
      : "Memuat aktivitas…";
  if (typeof document === "undefined") return null;

  return createPortal(
    <>
      {isMobile ? (
        <button
          type="button"
          tabIndex={-1}
          aria-hidden="true"
          data-testid="activity-center-scrim"
          className="fixed inset-x-0 bottom-0 top-16 z-40 bg-black/40"
          onClick={onClose}
        />
      ) : null}
      <div
        ref={panelRef}
        id={PANEL_ID}
        role="dialog"
        aria-modal={isMobile ? "true" : "false"}
        aria-labelledby={TITLE_ID}
        aria-busy={loading || undefined}
        tabIndex={-1}
        className={cn(
          "z-50 flex flex-col bg-popover text-popover-foreground shadow-xl focus-visible:outline-none",
          isMobile
            ? "fixed inset-x-0 bottom-0 top-16 border-t"
            : "fixed right-3 top-[4.5rem] max-h-[560px] w-[380px] max-w-[calc(100vw-1.5rem)] overflow-hidden rounded-xl border sm:right-6",
        )}
      >
        <div className="flex items-start justify-between gap-2 border-b px-4 py-2.5">
          <div className="min-w-0">
            <h2 id={TITLE_ID} className="text-base font-semibold leading-6">
              Pusat Aktivitas
            </h2>
            <p className="text-xs text-muted-foreground">{subtitle}</p>
          </div>
          <div className="flex shrink-0 items-center gap-1">
            <Button
              ref={refreshRef}
              variant="ghost"
              size="icon"
              className="h-11 w-11 md:h-9 md:w-9"
              aria-label="Muat ulang aktivitas"
              onClick={onRefresh}
            >
              <RefreshCw aria-hidden />
            </Button>
            {isMobile ? (
              <Button
                variant="ghost"
                size="icon"
                className="h-11 w-11"
                aria-label="Tutup Pusat Aktivitas"
                onClick={onClose}
              >
                <X aria-hidden />
              </Button>
            ) : null}
          </div>
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto">
          <span role="status" aria-live="polite" className="sr-only">
            {loading ? "Memuat aktivitas…" : liveMessage}
          </span>
          {loading ? (
            <div className="space-y-2 p-4">
              {[0, 1, 2].map((index) => (
                <div
                  key={index}
                  className="h-14 rounded-md bg-muted motion-safe:animate-pulse"
                  aria-hidden
                />
              ))}
            </div>
          ) : view ? (
            <PanelBody
              view={view}
              onRetry={onRefresh}
              onNavigate={onNavigate}
            />
          ) : null}
        </div>

        {!loading && view && !view.unauthorized ? (
          <PanelFooter access={access} onNavigate={onNavigate} />
        ) : null}
      </div>
    </>,
    document.body,
  );
}

function PanelBody({
  view,
  onRetry,
  onNavigate,
}: {
  view: ActivityView;
  onRetry: () => void;
  onNavigate: () => void;
}) {
  if (view.unauthorized) {
    return (
      <p role="alert" className="px-4 py-6 text-sm text-destructive-strong">
        Sesi Anda tidak valid. Masuk kembali lalu coba lagi.
      </p>
    );
  }
  if (view.panelEmpty) {
    return (
      <div className="px-4 py-8 text-center">
        <p className="text-sm font-medium">Tidak ada aktivitas</p>
        <p className="mt-1 text-xs text-muted-foreground">
          Semua pekerjaan berjalan normal.
        </p>
      </div>
    );
  }
  return (
    <>
      {view.showAttention ? (
        <AttentionSection
          view={view}
          onRetry={onRetry}
          onNavigate={onNavigate}
        />
      ) : null}
      {view.showRunning ? (
        <RunningSection
          view={view}
          onRetry={onRetry}
          onNavigate={onNavigate}
        />
      ) : null}
    </>
  );
}

function AttentionSection({
  view,
  onRetry,
  onNavigate,
}: {
  view: ActivityView;
  onRetry: () => void;
  onNavigate: () => void;
}) {
  return (
    <section aria-label="Perlu tindakan" className="pb-1">
      <SectionHeading>Perlu tindakan</SectionHeading>
      {view.knowledgeError ? (
        <SectionError message="Pengetahuan tidak dapat dimuat." onRetry={onRetry} />
      ) : null}
      {view.conversationError ? (
        <SectionError message="Percakapan tidak dapat dimuat." onRetry={onRetry} />
      ) : null}
      {view.attentionRows.map((row) => (
        <AttentionRowLink key={`${row.kind}-${row.id}`} row={row} onNavigate={onNavigate} />
      ))}
      {view.attentionLinks.knowledge !== null ? (
        <SeeAllLink
          href="/knowledge/queue?attention=1"
          total={view.attentionLinks.knowledge}
          onNavigate={onNavigate}
        />
      ) : null}
      {view.attentionLinks.conversations !== null ? (
        <SeeAllLink
          href="/admin/conversations"
          total={view.attentionLinks.conversations}
          onNavigate={onNavigate}
        />
      ) : null}
      {view.attentionLinks.monitoring !== null ? (
        <SeeAllLink
          href="/monitoring"
          total={view.attentionLinks.monitoring}
          onNavigate={onNavigate}
        />
      ) : null}
    </section>
  );
}

function RunningSection({
  view,
  onRetry,
  onNavigate,
}: {
  view: ActivityView;
  onRetry: () => void;
  onNavigate: () => void;
}) {
  return (
    <section aria-label="Sedang berjalan" className="pb-2">
      <SectionHeading>Sedang berjalan</SectionHeading>
      {view.monitoringError ? (
        <SectionError message="Pemantauan tidak dapat dimuat." onRetry={onRetry} />
      ) : null}
      {view.activeError ? (
        <SectionError message="Percakapan tidak dapat dimuat." onRetry={onRetry} />
      ) : null}
      {view.runningEmpty ? (
        <p className="px-4 py-4 text-sm text-muted-foreground">
          Tidak ada aktivitas berjalan.
        </p>
      ) : (
        <>
          {view.monitoringRunning ? (
            <RunningTiles tiles={view.monitoringTiles} />
          ) : null}
          {view.activeUsed ? (
            <>
              <p className="px-4 pb-1 pt-2 text-[11px] text-muted-foreground">
                Terbaru dari halaman pertama
              </p>
              {view.activeRows.map((row) => (
                <Link
                  key={row.id}
                  href={row.href}
                  onClick={onNavigate}
                  className="flex min-h-14 items-center gap-3 px-4 py-2 text-sm transition-colors hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
                >
                  <MessagesSquare
                    className="size-[18px] shrink-0 text-muted-foreground"
                    aria-hidden
                  />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-medium leading-5">
                      {row.title}
                    </span>
                    <span className="mt-0.5 flex flex-wrap items-center gap-1 text-xs text-muted-foreground">
                      <span
                        className={cn(
                          "inline-flex items-center rounded-full border px-1.5 py-0.5 text-[11px] font-medium",
                          row.status === "running"
                            ? "border-info/30 bg-info/10 text-info"
                            : "border-warning/40 bg-warning/10 text-warning-strong",
                        )}
                      >
                        {row.badge}
                      </span>
                      <span aria-hidden>·</span>
                      <span>{row.assignee}</span>
                    </span>
                  </span>
                  <ChevronRight
                    className="size-4 shrink-0 text-muted-foreground"
                    aria-hidden
                  />
                </Link>
              ))}
            </>
          ) : null}
        </>
      )}
    </section>
  );
}

function AttentionRowLink({
  row,
  onNavigate,
}: {
  row: AttentionRow;
  onNavigate: () => void;
}) {
  const Icon = row.kind === "knowledge" ? BookOpen : MessagesSquare;
  return (
    <Link
      href={row.href}
      onClick={onNavigate}
      className="flex min-h-14 items-center gap-3 px-4 py-2 text-sm transition-colors hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
    >
      <Icon className="size-[18px] shrink-0 text-muted-foreground" aria-hidden />
      <span className="min-w-0 flex-1">
        <span className="block truncate font-medium leading-5">{row.title}</span>
        <span className="mt-0.5 flex flex-wrap items-center gap-1 text-xs text-muted-foreground">
          <span className="inline-flex items-center rounded-full border border-warning/40 bg-warning/10 px-1.5 py-0.5 text-[11px] font-medium text-warning-strong">
            {row.kind === "knowledge" ? row.label : "Manusia · AI dijeda"}
          </span>
          <span aria-hidden>·</span>
          <span>{row.kind === "knowledge" ? row.time : row.assignee}</span>
        </span>
      </span>
      <ChevronRight
        className="size-4 shrink-0 text-muted-foreground"
        aria-hidden
      />
    </Link>
  );
}

function RunningTiles({ tiles }: { tiles: RunningTile[] }) {
  return (
    <div className="grid grid-cols-2 gap-2 px-4 py-2">
      {tiles.map((tile) => (
        <div key={tile.key} className="rounded-lg border p-3">
          <p className="text-xs font-medium uppercase tracking-wide text-muted-foreground">
            {tile.label}
          </p>
          <p className="mt-1 text-sm leading-5">{tile.value}</p>
        </div>
      ))}
    </div>
  );
}

function SectionHeading({ children }: { children: React.ReactNode }) {
  return (
    <h3 className="px-4 pb-1 pt-4 text-xs font-medium uppercase tracking-wide text-muted-foreground">
      {children}
    </h3>
  );
}

function SectionError({
  message,
  onRetry,
}: {
  message: string;
  onRetry: () => void;
}) {
  return (
    <div
      role="alert"
      className="mx-4 my-2 flex flex-wrap items-center gap-2 rounded-md border border-destructive/30 bg-destructive/5 px-3 py-1 text-xs text-destructive-strong"
    >
      <AlertCircle className="size-4 shrink-0" aria-hidden />
      <span className="flex-1 py-1">{message}</span>
      <button
        type="button"
        onClick={onRetry}
        className="inline-flex min-h-11 items-center px-2 font-medium text-primary underline-offset-4 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        Coba lagi
      </button>
    </div>
  );
}

function SeeAllLink({
  href,
  total,
  onNavigate,
}: {
  href: string;
  total: number;
  onNavigate: () => void;
}) {
  return (
    <Link
      href={href}
      onClick={onNavigate}
      className="inline-flex min-h-11 items-center px-4 text-[13px] font-medium text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      Lihat semua ({total}) →
    </Link>
  );
}

function PanelFooter({
  access,
  onNavigate,
}: {
  access: ActivityAccess;
  onNavigate: () => void;
}) {
  return (
    <div className="flex flex-col border-t px-4 py-1 sm:flex-row sm:flex-wrap sm:gap-4">
      {access.monitoring ? (
        <Link
          href="/monitoring"
          onClick={onNavigate}
          className="inline-flex min-h-11 items-center text-[13px] font-medium text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          Buka Pemantauan →
        </Link>
      ) : null}
      {access.knowledge ? (
        <Link
          href="/knowledge/queue?attention=1"
          onClick={onNavigate}
          className="inline-flex min-h-11 items-center text-[13px] font-medium text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          Antrean Pengetahuan →
        </Link>
      ) : null}
    </div>
  );
}
