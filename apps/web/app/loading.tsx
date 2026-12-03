export default function Loading() {
  return (
    <div className="flex min-h-dvh">
      <div className="hidden w-64 bg-sidebar md:block" />
      <div className="flex-1 space-y-6 p-6 lg:p-8">
        <div className="h-8 w-56 animate-pulse rounded-md bg-muted" />
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          {Array.from({ length: 4 }).map((_, index) => (
            <div
              key={index}
              className="h-28 animate-pulse rounded-xl border bg-card"
            />
          ))}
        </div>
        <div className="h-72 animate-pulse rounded-xl border bg-card" />
      </div>
    </div>
  );
}
