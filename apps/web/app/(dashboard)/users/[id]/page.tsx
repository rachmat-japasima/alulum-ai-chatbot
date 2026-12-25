import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { PermissionGate } from "@/components/permission-gate";
import { UserAccessDetailView } from "@/features/admin/user-access-detail";
import { requireApplicationSession } from "@/lib/auth/application-session";
import { can, hasSystemScopedPermission } from "@/lib/auth/permissions";

export const metadata: Metadata = { title: "Kelola Akses Pengguna" };

const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/iu;

export default async function UserDetailPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  if (!UUID_PATTERN.test(id)) notFound();
  const session = await requireApplicationSession();
  const canManage =
    can(session, "users.manage") &&
    can(session, "roles.manage") &&
    hasSystemScopedPermission(session, "users.manage") &&
    hasSystemScopedPermission(session, "roles.manage");
  return (
    <PermissionGate permission="users.read" systemAdmin>
      <UserAccessDetailView key={id} userId={id} canManage={canManage} />
    </PermissionGate>
  );
}
