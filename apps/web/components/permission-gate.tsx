import type * as React from "react";
import { can, canAdministerUsers } from "@/lib/auth/permissions";
import { requireApplicationSession } from "@/lib/auth/application-session";
import type { Permission } from "@/lib/auth/types";
import { PermissionDenied } from "@/components/permission-denied";

/**
 * UX-only guard. Go remains the authorization boundary; this keeps a
 * direct URL from showing a page the signed-in user cannot use.
 */
export async function PermissionGate({
  permission,
  systemAdmin = false,
  children,
}: {
  permission: Permission;
  systemAdmin?: boolean;
  children: React.ReactNode;
}) {
  const session = await requireApplicationSession();
  const allowed = systemAdmin
    ? canAdministerUsers(session)
    : can(session, permission);
  return allowed ? <>{children}</> : <PermissionDenied />;
}
