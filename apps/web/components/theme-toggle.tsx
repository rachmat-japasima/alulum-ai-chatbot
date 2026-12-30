"use client";

import { useEffect, useState } from "react";
import { Moon, Sun } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  parseThemeChoice,
  readStoredTheme,
  resolveTheme,
  storeThemeChoice,
  THEME_STORAGE_KEY,
  type ResolvedTheme,
} from "@/lib/ui/theme";
import { cn } from "@/lib/utils";

function currentResolved(): ResolvedTheme {
  const explicit = document.documentElement.dataset.theme;
  if (explicit === "light" || explicit === "dark") return explicit;
  return resolveTheme(
    "system",
    window.matchMedia("(prefers-color-scheme: dark)").matches,
  );
}

function applyResolved(theme: ResolvedTheme) {
  document.documentElement.dataset.theme = theme;
  document.documentElement.style.colorScheme = theme;
}

export function ThemeToggle({ className }: { className?: string }) {
  const [theme, setTheme] = useState<ResolvedTheme | null>(null);

  useEffect(() => {
    const choice = readStoredTheme(window.localStorage);
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const sync = () => setTheme(resolveTheme(choice, media.matches));
    sync();
    const onChange = () => {
      if (parseThemeChoice(window.localStorage.getItem(THEME_STORAGE_KEY)) === "system") {
        const next = resolveTheme("system", media.matches);
        applyResolved(next);
        setTheme(next);
      }
    };
    media.addEventListener("change", onChange);
    return () => media.removeEventListener("change", onChange);
  }, []);

  function toggle() {
    const next: ResolvedTheme = (theme ?? currentResolved()) === "dark" ? "light" : "dark";
    storeThemeChoice(window.localStorage, next);
    applyResolved(next);
    setTheme(next);
  }

  const isDark = theme === "dark";
  return (
    <Button
      variant="ghost"
      size="icon"
      className={cn("h-11 w-11", className)}
      aria-label={isDark ? "Ganti ke tema terang" : "Ganti ke tema gelap"}
      title={isDark ? "Ganti ke tema terang" : "Ganti ke tema gelap"}
      onClick={toggle}
    >
      {isDark ? <Sun aria-hidden /> : <Moon aria-hidden />}
    </Button>
  );
}
