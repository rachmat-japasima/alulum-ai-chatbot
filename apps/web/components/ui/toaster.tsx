"use client";

import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import {
  AlertCircle,
  AlertTriangle,
  CheckCircle2,
  Info,
  X,
} from "lucide-react";
import {
  dismissToast,
  getToasts,
  subscribeToasts,
  type ToastItem,
  type ToastTone,
} from "@/lib/ui/toast";
import { cn } from "@/lib/utils";

const TONE_STYLES: Record<
  ToastTone,
  { icon: typeof Info; container: string; iconClass: string }
> = {
  success: {
    icon: CheckCircle2,
    container: "border-success/40",
    iconClass: "text-success",
  },
  error: {
    icon: AlertCircle,
    container: "border-destructive/50",
    iconClass: "text-destructive-strong",
  },
  warning: {
    icon: AlertTriangle,
    container: "border-warning/50",
    iconClass: "text-warning-strong",
  },
  info: {
    icon: Info,
    container: "border-info/40",
    iconClass: "text-info",
  },
};

function ToastCard({ item }: { item: ToastItem }) {
  useEffect(() => {
    if (item.duration === null) return;
    const timer = window.setTimeout(() => dismissToast(item.id), item.duration);
    return () => window.clearTimeout(timer);
  }, [item.duration, item.id]);

  const tone = TONE_STYLES[item.tone];
  const Icon = tone.icon;
  const urgent = item.tone === "error";
  return (
    <div
      role={urgent ? "alert" : "status"}
      aria-live={urgent ? "assertive" : "polite"}
      data-toast-tone={item.tone}
      className={cn(
        "pointer-events-auto flex w-full max-w-sm items-start gap-3 rounded-xl border-2 bg-card p-3 text-sm text-card-foreground shadow-lg motion-safe:animate-[toast-in_180ms_ease-out]",
        tone.container,
      )}
    >
      <Icon className={cn("mt-0.5 size-5 shrink-0", tone.iconClass)} aria-hidden />
      <p className="min-w-0 flex-1 break-words leading-relaxed">{item.message}</p>
      <button
        type="button"
        aria-label="Tutup notifikasi"
        onClick={() => dismissToast(item.id)}
        className="-m-1.5 flex size-11 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-accent-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <X className="size-4" aria-hidden />
      </button>
    </div>
  );
}

export function Toaster() {
  const [items, setItems] = useState<readonly ToastItem[]>([]);
  const [mounted, setMounted] = useState(false);

  useEffect(() => {
    const sync = () => setItems([...getToasts()]);
    const unsubscribe = subscribeToasts(sync);
    const frame = window.requestAnimationFrame(() => {
      sync();
      setMounted(true);
    });
    return () => {
      window.cancelAnimationFrame(frame);
      unsubscribe();
    };
  }, []);

  if (!mounted) return null;
  return createPortal(
    <div
      role="region"
      aria-label="Notifikasi"
      className="pointer-events-none fixed inset-x-3 bottom-3 z-[120] flex flex-col items-end gap-2 sm:inset-x-auto sm:right-4 sm:bottom-4"
    >
      {items.map((item) => (
        <ToastCard key={item.id} item={item} />
      ))}
    </div>,
    document.body,
  );
}
