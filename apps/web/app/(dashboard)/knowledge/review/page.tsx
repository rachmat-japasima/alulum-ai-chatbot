import type { Metadata } from "next";
import { ShieldCheck } from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { PermissionGate } from "@/components/permission-gate";
import { EmptyState } from "@/components/ui/empty-state";

export const metadata: Metadata = { title: "Tinjauan Pengetahuan" };

export default function KnowledgeReviewPage() {
  return (
    <PermissionGate permission="knowledge.review">
      <div className="space-y-6">
        <PageHeader
          title="Tinjauan Pengetahuan"
          description="Periksa hasil ekstraksi dan OCR sebelum dokumen dipublikasikan."
        />

        <EmptyState
          icon={<ShieldCheck className="size-8" />}
          title="Tidak ada dokumen menunggu tinjauan"
          description="Dokumen yang selesai diproses akan muncul di sini. Publikasi selalu merupakan tindakan eksplisit reviewer."
        />
      </div>
    </PermissionGate>
  );
}
