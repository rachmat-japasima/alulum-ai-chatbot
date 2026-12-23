import type { Metadata } from "next";
import { PermissionGate } from "@/components/permission-gate";
import { AdminInbox } from "@/features/admin/admin-inbox";

export const metadata: Metadata = { title: "Kotak Masuk Percakapan" };

export default function AdminConversationsPage() {
  return (
    <PermissionGate permission="conversations.admin_read">
      <AdminInbox />
    </PermissionGate>
  );
}
