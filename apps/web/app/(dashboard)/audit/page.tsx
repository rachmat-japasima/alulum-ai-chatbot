import type { Metadata } from "next";
import { ScrollText } from "lucide-react";
import { PageHeader } from "@/components/page-header";
import { PermissionGate } from "@/components/permission-gate";
import { EmptyState } from "@/components/ui/empty-state";

export const metadata: Metadata = { title: "Log Audit" };

export default function AuditPage() {
  return (
    <PermissionGate permission="audit.read">
      <div className="space-y-6">
        <PageHeader
          title="Log Audit"
          description="Perubahan akses, siklus hidup pengetahuan, konfigurasi penyedia, dan tindakan sensitif."
        />

        <EmptyState
          icon={<ScrollText className="size-8" />}
          title="Belum ada peristiwa audit"
          description="Log audit akan terisi setelah endpoint audit dari Go API tersedia. Data sensitif diredaksi sebelum ditampilkan."
        />
      </div>
    </PermissionGate>
  );
}
