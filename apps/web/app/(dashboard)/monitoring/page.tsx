import type { Metadata } from "next";
import { PermissionGate } from "@/components/permission-gate";
import { MonitoringView } from "@/features/admin/monitoring-view";

export const metadata: Metadata = { title: "Pemantauan Sistem" };

export default function MonitoringPage() {
  return (
    <PermissionGate permission="monitoring.read">
      <MonitoringView />
    </PermissionGate>
  );
}
