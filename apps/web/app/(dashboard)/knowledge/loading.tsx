import {
  LoadingRegion,
  SkeletonForm,
  SkeletonPageHeader,
  SkeletonRows,
} from "@/components/ui/skeleton";

export default function Loading() {
  return (
    <LoadingRegion label="Memuat basis pengetahuan…" className="space-y-6">
      <SkeletonPageHeader />
      <SkeletonForm fields={2} />
      <SkeletonRows rows={5} />
    </LoadingRegion>
  );
}
