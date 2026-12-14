export default function Loading() {
  return (
    <div className="space-y-6" role="status">
      <span className="sr-only">Memuat basis pengetahuan…</span>
      <div className="space-y-2">
        <div className="h-8 w-56 animate-pulse rounded-md bg-muted" />
        <div className="h-4 w-96 max-w-full animate-pulse rounded-md bg-muted" />
      </div>
      <div className="h-40 animate-pulse rounded-xl border bg-card" />
      <div className="h-80 animate-pulse rounded-xl border bg-card" />
    </div>
  );
}
