"use client";

import Link from "next/link";
import {
  Activity,
  BookOpen,
  LayoutDashboard,
  MessagesSquare,
  ScrollText,
  Settings2,
  ShieldCheck,
  Users,
} from "lucide-react";
import { BrandLogo } from "@/components/brand-logo";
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

export function AppSidebar({
  items,
  activeHref,
  onNavigate,
  id,
  collapsed = false,
}: {
  items: NavItem[];
  activeHref: string;
  onNavigate?: () => void;
  id?: string;
  collapsed?: boolean;
}) {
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
        className={cn("flex-1 py-2", collapsed ? "px-2" : "px-3")}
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
            const tooltipId = `${id ?? "navigation"}-tooltip-${item.href.replace(/[^a-z0-9]+/giu, "-")}`;
            return (
              <li key={item.href} className="relative">
                <Link
                  href={item.href}
                  onClick={onNavigate}
                  aria-current={active ? "page" : undefined}
                  aria-describedby={collapsed ? tooltipId : undefined}
                  className={cn(
                    "group relative flex items-center rounded-md py-2 text-sm transition-colors hover:bg-sidebar-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/60",
                    collapsed ? "justify-center px-2" : "gap-3 px-3",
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
          "border-t border-white/10 py-4",
          collapsed ? "px-2 text-center" : "px-5",
        )}
      >
        <p className={cn("text-xs text-sidebar-muted", collapsed && "sr-only")}>
          MVP · Customer Service
        </p>
        {collapsed ? (
          <span aria-hidden className="text-xs font-semibold text-sidebar-muted">
            AU
          </span>
        ) : null}
      </div>
    </div>
  );
}
