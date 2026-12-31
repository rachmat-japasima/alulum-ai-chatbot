import {
  LoadingRegion,
  Skeleton,
  SkeletonCard,
  SkeletonRows,
} from "@/components/ui/skeleton";

export default function Loading() {
  return (
    <LoadingRegion label="Memuat halaman…" className="flex min-h-dvh">
      <div className="hidden w-64 shrink-0 bg-sidebar p-5 md:block" aria-hidden>
        <Skeleton className="h-9 w-32 bg-white/15" />
        <div className="mt-10 space-y-3">
          {Array.from({ length: 6 }).map((_, index) => (
            <Skeleton key={index} className="h-10 w-full bg-white/10" />
          ))}
        </div>
        <div className="mt-16 space-y-3">
          <Skeleton className="h-10 w-full bg-white/10" />
          <Skeleton className="h-10 w-full bg-white/10" />
        </div>
      </div>
      <div className="flex-1 space-y-6 p-6 lg:p-8">
        <div className="space-y-2">
          <Skeleton className="h-8 w-56 max-w-full" />
          <Skeleton className="h-4 w-96 max-w-full" />
        </div>
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          {Array.from({ length: 4 }).map((_, index) => (
            <SkeletonCard key={index} lines={1} />
          ))}
        </div>
        <SkeletonRows rows={4} />
      </div>
    </LoadingRegion>
  );
}
