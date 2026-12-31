export type ToastTone = "success" | "error" | "info" | "warning";

export type ToastInput = {
  tone: ToastTone;
  message: string;
  key?: string;
  duration?: number | null;
};

export type ToastItem = ToastInput & {
  id: number;
  duration: number | null;
};

export const TOAST_LIMIT = 4;
export const TOAST_DURATIONS: Record<ToastTone, number | null> = {
  success: 4500,
  info: 5000,
  warning: 6500,
  error: null,
};

function dedupeKey(toast: Pick<ToastItem, "tone" | "message" | "key">): string {
  return toast.key ?? `${toast.tone}:${toast.message}`;
}

/** Pure helper: dedupes, puts newest at the end, and caps the visible stack. */
export function enqueueToast(
  current: readonly ToastItem[],
  input: ToastInput,
  id: number,
): ToastItem[] {
  const next: ToastItem = {
    ...input,
    id,
    duration:
      input.duration !== undefined ? input.duration : TOAST_DURATIONS[input.tone],
  };
  const key = dedupeKey(next);
  return [...current.filter((item) => dedupeKey(item) !== key), next].slice(
    -TOAST_LIMIT,
  );
}

let nextId = 1;
let toasts: ToastItem[] = [];
const listeners = new Set<() => void>();

function emit() {
  for (const listener of listeners) listener();
}

export function subscribeToasts(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function getToasts(): readonly ToastItem[] {
  return toasts;
}

export function pushToast(input: ToastInput): number {
  const id = nextId++;
  toasts = enqueueToast(toasts, input, id);
  emit();
  return id;
}

export function dismissToast(id: number): void {
  const next = toasts.filter((toast) => toast.id !== id);
  if (next.length === toasts.length) return;
  toasts = next;
  emit();
}

export function clearToasts(): void {
  if (toasts.length === 0) return;
  toasts = [];
  emit();
}

type ToastOptions = Omit<ToastInput, "tone" | "message">;

export const toast = {
  success(message: string, options?: ToastOptions) {
    return pushToast({ ...options, tone: "success", message });
  },
  error(message: string, options?: ToastOptions) {
    return pushToast({ ...options, tone: "error", message });
  },
  info(message: string, options?: ToastOptions) {
    return pushToast({ ...options, tone: "info", message });
  },
  warning(message: string, options?: ToastOptions) {
    return pushToast({ ...options, tone: "warning", message });
  },
  dismiss: dismissToast,
  clear: clearToasts,
};
