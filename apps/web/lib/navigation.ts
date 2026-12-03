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
): NavItem[] {
  return navigation.filter(
    (item) => item.permission === null || permissions.includes(item.permission),
  );
}
