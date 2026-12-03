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
}: {
  items: NavItem[];
  activeHref: string;
  onNavigate?: () => void;
  id?: string;
}) {
  return (
    <div
      id={id}
      className="flex h-full w-full flex-col bg-sidebar text-sidebar-foreground"
    >
      <div className="flex items-center gap-3 px-5 py-5">
        <div className="flex size-9 items-center justify-center rounded-lg bg-white/10 text-sm font-bold">
          AU
        </div>
        <div>
          <p className="text-sm font-semibold leading-tight">Al-Ulum</p>
          <p className="text-xs text-sidebar-muted">Layanan Pendidikan</p>
        </div>
      </div>

      <nav aria-label="Navigasi utama" className="flex-1 px-3 py-2">
        <p className="px-2 pb-2 text-[11px] font-medium uppercase tracking-wider text-sidebar-muted">
          Menu
        </p>
        <ul className="space-y-1">
          {items.map((item) => {
            const Icon = icons[item.icon];
            const active = item.href === activeHref;
            return (
              <li key={item.href}>
                <Link
                  href={item.href}
                  onClick={onNavigate}
                  aria-current={active ? "page" : undefined}
                  className={cn(
                    "flex items-center gap-3 rounded-md px-3 py-2 text-sm transition-colors hover:bg-sidebar-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/50",
                    active
                      ? "bg-sidebar-accent font-medium text-sidebar-foreground"
                      : "text-sidebar-foreground/80",
                  )}
                >
                  <Icon className="size-4 shrink-0" aria-hidden />
                  <span className="truncate">{item.label}</span>
                </Link>
              </li>
            );
          })}
        </ul>
      </nav>

      <div className="border-t border-white/10 px-5 py-4">
        <p className="text-xs text-sidebar-muted">MVP · Customer Service</p>
      </div>
    </div>
  );
}
