import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { PermissionGate } from "@/components/permission-gate";
import { AdminConversationDetailView } from "@/features/admin/admin-conversation-detail";
import { requireApplicationSession } from "@/lib/auth/application-session";
import { can } from "@/lib/auth/permissions";

export const metadata: Metadata = { title: "Detail Percakapan" };

const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/iu;

export default async function AdminConversationDetailPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  if (!UUID_PATTERN.test(id)) notFound();
  const session = await requireApplicationSession();
  return (
    <PermissionGate permission="conversations.admin_read">
      <AdminConversationDetailView
        id={id}
        currentUserId={session.user.id}
        canTakeover={can(session, "conversations.takeover")}
        canReassign={can(session, "conversations.reassign")}
        canReturn={can(session, "conversations.return_to_ai")}
        canReply={can(session, "conversations.admin_reply")}
        canAssignUnit={can(session, "conversations.assign_unit")}
      />
    </PermissionGate>
  );
}
