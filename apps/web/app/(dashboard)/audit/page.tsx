import type { Metadata } from "next";
import { PermissionGate } from "@/components/permission-gate";
import { AuditView } from "@/features/admin/audit-view";

export const metadata: Metadata = { title: "Log Audit" };

export default function AuditPage() {
  return (
    <PermissionGate permission="audit.read">
      <AuditView />
    </PermissionGate>
  );
}
