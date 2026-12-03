import type { Permission, Session } from "./types";

export function can(
  session: Pick<Session, "permissions">,
  permission: Permission,
): boolean {
  return session.permissions.includes(permission);
}
