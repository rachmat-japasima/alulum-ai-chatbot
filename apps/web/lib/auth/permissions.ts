import type { Permission, Session } from "./types";

export function can(
  session: Pick<Session, "permissions">,
  permission: Permission,
): boolean {
  return session.permissions.includes(permission);
}

export function hasSystemScopedPermission(
  session: Pick<Session, "roles">,
  permission: Permission,
): boolean {
  return session.roles.some(
    (role) =>
      role.scope_type === "system" &&
      role.permissions.includes(permission),
  );
}

export function canAdministerUsers(
  session: Pick<Session, "permissions" | "roles">,
): boolean {
  return (
    can(session, "users.read") &&
    hasSystemScopedPermission(session, "users.read") &&
    session.roles.some(
      (role) => role.role_key === "super_admin" && role.scope_type === "system",
    )
  );
}
