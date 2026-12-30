"use client";

import type * as React from "react";
import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { LogOut, Menu, PanelLeftClose, PanelLeftOpen } from "lucide-react";
import { logout } from "@/app/login/actions";
import { AppSidebar } from "@/components/app-sidebar";
import { BrandLogo } from "@/components/brand-logo";
import { ThemeToggle } from "@/components/theme-toggle";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type { Session } from "@/lib/auth/types";
import { visibleNavigation, type NavItem } from "@/lib/navigation";
import { focusableInDrawer, nextDrawerFocus } from "@/lib/ui/nav-focus";
import { cn } from "@/lib/utils";

const SIDEBAR_STORAGE_KEY = "alulum-sidebar-collapsed";

function activeHrefFor(pathname: string, items: NavItem[]): string {
  return items.reduce<string>(
    (best, item) =>
      (pathname === item.href || pathname.startsWith(`${item.href}/`)) &&
      item.href.length > best.length
        ? item.href
        : best,
    "",
  );
}

function initials(name: string): string {
  return name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((part) => part[0]?.toUpperCase() ?? "")
    .join("");
}

export function AppShell({
  session,
  children,
}: {
  session: Session;
  children: React.ReactNode;
}) {
  const pathname = usePathname();
  const items = visibleNavigation(session.permissions, session.roles);
  const activeHref = activeHrefFor(pathname, items);
  const [menuOpen, setMenuOpen] = useState(false);
  const [collapsed, setCollapsed] = useState(false);
  const menuButtonRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    const frame = window.requestAnimationFrame(() => {
      try {
        setCollapsed(window.localStorage.getItem(SIDEBAR_STORAGE_KEY) === "1");
      } catch {
        // Storage unavailable: keep the expanded sidebar for this visit.
      }
    });
    return () => window.cancelAnimationFrame(frame);
  }, []);

  function toggleSidebar() {
    setCollapsed((current) => {
      const next = !current;
      try {
        window.localStorage.setItem(SIDEBAR_STORAGE_KEY, next ? "1" : "0");
      } catch {
        // Storage unavailable: collapse still applies for this visit.
      }
      return next;
    });
  }

  useEffect(() => {
    if (!menuOpen) return;
    const previous = document.activeElement as HTMLElement | null;
    const drawer = document.getElementById("mobile-navigation");
    const focusables = drawer ? focusableInDrawer(drawer) : [];
    focusables[0]?.focus();
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        setMenuOpen(false);
        menuButtonRef.current?.focus();
        return;
      }
      if (event.key !== "Tab") return;
      const root = document.getElementById("mobile-navigation");
      const currentFocusables = root ? focusableInDrawer(root) : [];
      const activeIndex = currentFocusables.indexOf(
        document.activeElement as HTMLElement,
      );
      const target = nextDrawerFocus(
        currentFocusables.length,
        activeIndex,
        event.shiftKey,
      );
      if (target !== null) {
        event.preventDefault();
        currentFocusables[target]?.focus();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => {
      window.removeEventListener("keydown", onKeyDown);
      if (previous?.isConnected) previous.focus();
    };
  }, [menuOpen]);

  return (
    <div className="flex min-h-dvh">
      <a
        href="#main-content"
        className="sr-only focus:not-sr-only focus:absolute focus:left-3 focus:top-3 focus:z-50 focus:rounded-md focus:bg-primary focus:px-4 focus:py-2 focus:text-sm focus:text-primary-foreground"
      >
        Lewati ke konten
      </a>

      <aside
        aria-hidden={menuOpen ? true : undefined}
        inert={menuOpen ? true : undefined}
        className={cn(
          "hidden shrink-0 transition-[width] duration-200 md:block",
          collapsed ? "md:w-20" : "md:w-64",
        )}
      >
        <div
          className={cn(
            "fixed inset-y-0 left-0 z-40 transition-[width] duration-200",
            collapsed ? "w-20" : "w-64",
          )}
        >
          <AppSidebar
            id="desktop-navigation"
            items={items}
            activeHref={activeHref}
            collapsed={collapsed}
          />
        </div>
      </aside>

      {menuOpen ? (
        <div className="md:hidden">
          <button
            type="button"
            tabIndex={-1}
            aria-label="Tutup menu"
            className="fixed inset-0 z-40 bg-black/50"
            onClick={() => setMenuOpen(false)}
          />
          <div
            role="dialog"
            aria-modal="true"
            aria-label="Navigasi utama"
            className="fixed inset-y-0 left-0 z-50 w-72 max-w-[85vw] shadow-xl"
          >
            <AppSidebar
              id="mobile-navigation"
              items={items}
              activeHref={activeHref}
              onNavigate={() => setMenuOpen(false)}
            />
          </div>
        </div>
      ) : null}

      <div
        aria-hidden={menuOpen ? true : undefined}
        inert={menuOpen ? true : undefined}
        className="flex min-w-0 flex-1 flex-col"
      >
        <header className="sticky top-0 z-30 flex h-16 items-center gap-2 border-b bg-background/95 px-3 backdrop-blur sm:gap-3 sm:px-6">
          <Button
            ref={menuButtonRef}
            variant="ghost"
            size="icon"
            className="h-11 w-11 md:hidden"
            aria-label="Buka menu"
            aria-expanded={menuOpen}
            aria-controls="mobile-navigation"
            onClick={() => setMenuOpen(true)}
          >
            <Menu aria-hidden />
          </Button>

          <Button
            variant="ghost"
            size="icon"
            className="hidden h-11 w-11 md:inline-flex"
            aria-label={collapsed ? "Perluas sidebar" : "Perkecil sidebar"}
            title={collapsed ? "Perluas sidebar" : "Perkecil sidebar"}
            aria-expanded={!collapsed}
            aria-controls="desktop-navigation"
            onClick={toggleSidebar}
          >
            {collapsed ? <PanelLeftOpen aria-hidden /> : <PanelLeftClose aria-hidden />}
          </Button>

          <div className="flex min-w-0 items-center gap-2">
            <Link
              href="/dashboard"
              className="flex items-center rounded-md focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring md:hidden"
              aria-label="Al-Ulum, ke Ringkasan"
            >
              <span className="sm:hidden">
                <BrandLogo
                  variant="emblem"
                  className="size-8"
                  priority
                />
              </span>
              <span className="hidden sm:block">
                <BrandLogo
                  variant="horizontal"
                  className="h-8 w-auto"
                  priority
                />
              </span>
            </Link>
            {session.dev ? (
              <Badge variant="warning">Mode pengembangan</Badge>
            ) : null}
          </div>

          <div className="ml-auto flex items-center gap-1 sm:gap-2">
            <ThemeToggle />
            <Link
              href="/profile"
              className="flex items-center gap-2 rounded-md px-1 py-1 transition-colors hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring sm:gap-3"
            >
              <span className="sr-only">Buka profil</span>
              <span className="hidden text-right lg:block">
                <span className="block text-sm font-medium leading-tight">
                  {session.user.name}
                </span>
                <span className="block text-xs text-muted-foreground">
                  {session.user.email}
                </span>
              </span>
              <span
                className="flex size-11 items-center justify-center rounded-full bg-primary/10 text-xs font-semibold text-primary"
                aria-hidden
              >
                {initials(session.user.name)}
              </span>
            </Link>
            <form action={logout}>
              <Button
                type="submit"
                variant="ghost"
                className="h-11"
                aria-label="Keluar"
              >
                <LogOut aria-hidden />
                <span className="hidden lg:inline">Keluar</span>
              </Button>
            </form>
          </div>
        </header>

        <main
          id="main-content"
          className="flex-1 px-4 py-6 sm:px-6 lg:px-8"
        >
          <div className="mx-auto w-full max-w-6xl">{children}</div>
        </main>
      </div>
    </div>
  );
}
