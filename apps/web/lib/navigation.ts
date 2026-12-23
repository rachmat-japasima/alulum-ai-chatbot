import type { Permission } from "./auth/types";

export type NavIcon =
  | "overview"
  | "conversations"
  | "knowledge"
  | "review"
  | "users"
  | "ai"
  | "audit"
  | "monitoring";

export type NavItem = {
  href: string;
  label: string;
  icon: NavIcon;
  /** null = visible to any authenticated user. */
  permission: Permission | null;
  /** Requires a system-scoped role holding the permission. */
  systemScope?: boolean;
  /** Hidden when this permission is present (e.g. dedicated admin inbox). */
  hiddenWhenPermission?: Permission;
};

export const navigation: NavItem[] = [
  {
    href: "/dashboard",
    label: "Ringkasan",
    icon: "overview",
    permission: null,
  },
  {
    href: "/conversations",
    label: "Percakapan",
    icon: "conversations",
    permission: "conversations.read",
    hiddenWhenPermission: "conversations.admin_read",
  },
  {
    href: "/admin/conversations",
    label: "Percakapan",
    icon: "conversations",
    permission: "conversations.admin_read",
  },
  {
    href: "/knowledge",
    label: "Basis Pengetahuan",
    icon: "knowledge",
    permission: "knowledge.read",
  },
  {
    href: "/knowledge/review",
    label: "Tinjauan Pengetahuan",
    icon: "review",
    permission: "knowledge.review",
  },
  {
    href: "/users",
    label: "Pengguna & Peran",
    icon: "users",
    permission: "users.read",
    systemScope: true,
  },
  {
    href: "/ai",
    label: "Konfigurasi AI",
    icon: "ai",
    permission: "settings.manage",
  },
  {
    href: "/audit",
    label: "Log Audit",
    icon: "audit",
    permission: "audit.read",
  },
  {
    href: "/monitoring",
    label: "Pemantauan Sistem",
    icon: "monitoring",
    permission: "monitoring.read",
  },
];

export function visibleNavigation(
  permissions: readonly Permission[],
  roles?: ReadonlyArray<{
    scope_type: string;
    permissions: readonly string[];
  }>,
): NavItem[] {
  return navigation.filter((item) => {
    if (item.permission === null) return true;
    if (!permissions.includes(item.permission)) return false;
    if (
      item.hiddenWhenPermission &&
      permissions.includes(item.hiddenWhenPermission)
    ) {
      return false;
    }
    if (item.systemScope && roles) {
      return roles.some(
        (role) =>
          role.scope_type === "system" &&
          role.permissions.includes(item.permission as string),
      );
    }
    return true;
  });
}
