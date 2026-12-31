"use client";

import Link from "next/link";
import {
  Activity,
  BookOpen,
  LayoutDashboard,
  LogOut,
  MessagesSquare,
  ScrollText,
  Settings2,
  ShieldCheck,
  Users,
} from "lucide-react";
import { logout } from "@/app/login/actions";
import { BrandLogo } from "@/components/brand-logo";
import { SubmitButton } from "@/components/ui/submit-button";
import { cn } from "@/lib/utils";
import type { NavIcon, NavItem } from "@/lib/navigation";

const icons: Record<NavIcon, typeof LayoutDashboard> = {
  overview: LayoutDashboard,
  conversations: MessagesSquare,
  knowledge: BookOpen,
  review: ShieldCheck,
  users: Users,
  ai: Settings2,
  audit: ScrollText,
  monitoring: Activity,
};

function initials(name: string): string {
  return name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((part) => part[0]?.toUpperCase() ?? "")
    .join("");
}

export function AppSidebar({
  items,
  activeHref,
  user,
  onNavigate,
  id,
  collapsed = false,
}: {
  items: NavItem[];
  activeHref: string;
  user: { name: string; email: string };
  onNavigate?: () => void;
  id?: string;
  collapsed?: boolean;
}) {
  const tooltipBase = id ?? "navigation";
  const profileTooltipId = `${tooltipBase}-account-tooltip`;
  const logoutTooltipId = `${tooltipBase}-logout-tooltip`;

  return (
    <div
      id={id}
      className="flex h-full w-full flex-col bg-sidebar text-sidebar-foreground"
    >
      <div
        className={cn(
          "flex items-center py-5",
          collapsed ? "justify-center px-2" : "gap-3 px-5",
        )}
      >
        <BrandLogo
          variant={collapsed ? "emblem" : "horizontal"}
          theme="dark"
          alt="Al-Ulum Terpadu"
          className={collapsed ? "size-9" : "h-9 w-auto"}
          priority
        />
      </div>

      <nav
        aria-label="Navigasi utama"
        className={cn("flex-1 overflow-y-auto py-2", collapsed ? "px-2" : "px-3")}
      >
        <p
          className={cn(
            "px-2 pb-2 text-[11px] font-medium uppercase tracking-wider text-sidebar-muted",
            collapsed && "sr-only",
          )}
        >
          Menu
        </p>
        <ul className="space-y-1">
          {items.map((item) => {
            const Icon = icons[item.icon];
            const active = item.href === activeHref;
            const tooltipId = `${tooltipBase}-tooltip-${item.href.replace(/[^a-z0-9]+/giu, "-")}`;
            return (
              <li key={item.href} className="relative">
                <Link
                  href={item.href}
                  onClick={onNavigate}
                  aria-current={active ? "page" : undefined}
                  aria-describedby={collapsed ? tooltipId : undefined}
                  className={cn(
                    "group relative flex items-center rounded-md text-sm transition-colors hover:bg-sidebar-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/60",
                    collapsed ? "size-11 justify-center" : "gap-3 px-3 py-2",
                    active
                      ? "bg-sidebar-accent font-medium text-sidebar-foreground ring-1 ring-inset ring-white/20"
                      : "text-sidebar-foreground/80",
                  )}
                >
                  <Icon className="size-4 shrink-0" aria-hidden />
                  <span className={cn("truncate", collapsed && "sr-only")}>
                    {item.label}
                  </span>
                  {collapsed ? (
                    <span
                      id={tooltipId}
                      role="tooltip"
                      className="pointer-events-none absolute left-full top-1/2 z-[70] ml-2 hidden -translate-y-1/2 whitespace-nowrap rounded-md border bg-popover px-2 py-1 text-xs font-normal text-popover-foreground shadow-md group-hover:block group-focus-visible:block"
                    >
                      {item.label}
                    </span>
                  ) : null}
                </Link>
              </li>
            );
          })}
        </ul>
      </nav>

      <div
        className={cn(
          "border-t border-white/10",
          collapsed ? "flex flex-col items-center gap-2 px-2 py-3" : "space-y-2 p-3",
        )}
      >
        {collapsed ? (
          <>
            <Link
              href="/profile"
              onClick={onNavigate}
              aria-label={`Profil ${user.name}`}
              aria-describedby={profileTooltipId}
              className="group relative flex size-11 items-center justify-center rounded-full bg-white/10 text-xs font-semibold text-sidebar-foreground hover:bg-sidebar-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/60"
            >
              <span aria-hidden>{initials(user.name)}</span>
              <span
                id={profileTooltipId}
                role="tooltip"
                className="pointer-events-none absolute left-full top-1/2 z-[70] ml-2 hidden -translate-y-1/2 whitespace-nowrap rounded-md border bg-popover px-2 py-1 text-xs font-normal text-popover-foreground shadow-md group-hover:block group-focus-visible:block"
              >
                Profil
              </span>
            </Link>
            <form action={logout}>
              <SubmitButton
                variant="ghost"
                size="icon"
                aria-label="Keluar"
                aria-describedby={logoutTooltipId}
                className="group relative size-11 text-sidebar-foreground/80 hover:bg-sidebar-accent hover:text-sidebar-foreground"
              >
                <LogOut aria-hidden />
                <span
                  id={logoutTooltipId}
                  role="tooltip"
                  className="pointer-events-none absolute left-full top-1/2 z-[70] ml-2 hidden -translate-y-1/2 whitespace-nowrap rounded-md border bg-popover px-2 py-1 text-xs font-normal text-popover-foreground shadow-md group-hover:block group-focus-visible:block"
                >
                  Keluar
                </span>
              </SubmitButton>
            </form>
          </>
        ) : (
          <>
            <Link
              href="/profile"
              onClick={onNavigate}
              className="flex min-w-0 items-center gap-3 rounded-md p-2 transition-colors hover:bg-sidebar-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/60"
            >
              <span
                className="flex size-10 shrink-0 items-center justify-center rounded-full bg-white/10 text-xs font-semibold text-sidebar-foreground"
                aria-hidden
              >
                {initials(user.name)}
              </span>
              <span className="min-w-0 flex-1">
                <span className="block truncate text-sm font-medium leading-tight">
                  {user.name}
                </span>
                <span className="block truncate text-xs text-sidebar-muted">
                  {user.email}
                </span>
              </span>
              <span className="sr-only">Buka profil</span>
            </Link>
            <form action={logout}>
              <SubmitButton
                variant="ghost"
                className="h-11 w-full justify-start gap-2 px-2 text-sidebar-foreground/80 hover:bg-sidebar-accent hover:text-sidebar-foreground"
                aria-label="Keluar"
              >
                <LogOut aria-hidden />
                <span>Keluar</span>
              </SubmitButton>
            </form>
            <p className="px-2 pt-1 text-xs text-sidebar-muted">
              MVP · Customer Service
            </p>
          </>
        )}
      </div>
    </div>
  );
}
