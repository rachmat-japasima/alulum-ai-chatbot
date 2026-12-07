import type * as React from "react";
import { can } from "@/lib/auth/permissions";
import { requireApplicationSession } from "@/lib/auth/application-session";
import type { Permission } from "@/lib/auth/types";
import { PermissionDenied } from "@/components/permission-denied";

/**
 * UX-only guard. Go remains the authorization boundary; this keeps a
 * direct URL from showing a page the signed-in user cannot use.
 */
export async function PermissionGate({
  permission,
  children,
}: {
  permission: Permission;
  children: React.ReactNode;
}) {
  const session = await requireApplicationSession();
  return can(session, permission) ? <>{children}</> : <PermissionDenied />;
}
