"use client";

import { useEffect, useState } from "react";
import { Moon, Sun, SunMoon } from "lucide-react";
import {
  parseThemeChoice,
  readStoredTheme,
  resolveTheme,
  storeThemeChoice,
  THEME_CHOICES,
  THEME_STORAGE_KEY,
  themeToggleLabel,
  type ThemeChoice,
  type ResolvedTheme,
} from "@/lib/ui/theme";
import { cn } from "@/lib/utils";

const ICONS: Record<ThemeChoice, typeof Sun> = {
  system: SunMoon,
  light: Sun,
  dark: Moon,
};

function systemPrefersDark(): boolean {
  return window.matchMedia("(prefers-color-scheme: dark)").matches;
}

function applyResolved(theme: ResolvedTheme) {
  document.documentElement.dataset.theme = theme;
  document.documentElement.style.colorScheme = theme;
}

export function ThemeToggle({ className }: { className?: string }) {
  const [choice, setChoice] = useState<ThemeChoice>("system");
  const [resolved, setResolved] = useState<ResolvedTheme>("light");
  const [mounted, setMounted] = useState(false);

  useEffect(() => {
    const frame = window.requestAnimationFrame(() => {
      const stored = readStoredTheme(window.localStorage);
      setChoice(stored);
      setResolved(resolveTheme(stored, systemPrefersDark()));
      setMounted(true);
    });
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = () => {
      const current = parseThemeChoice(window.localStorage.getItem(THEME_STORAGE_KEY));
      if (current === "system") {
        const next: ResolvedTheme = media.matches ? "dark" : "light";
        applyResolved(next);
        setResolved(next);
      }
    };
    media.addEventListener("change", onChange);
    return () => {
      window.cancelAnimationFrame(frame);
      media.removeEventListener("change", onChange);
    };
  }, []);

  function choose(next: ThemeChoice) {
    storeThemeChoice(window.localStorage, next);
    const nextResolved = resolveTheme(next, systemPrefersDark());
    applyResolved(nextResolved);
    setChoice(next);
    setResolved(nextResolved);
  }

  const Icon = mounted ? ICONS[choice] : SunMoon;
  const label = themeToggleLabel(choice, resolved, mounted);

  return (
    <div
      role="group"
      aria-label="Pilihan tema tampilan"
      className={cn(
        "inline-flex h-11 items-center rounded-md border bg-background/60 p-0.5",
        className,
      )}
    >
      <span className="sr-only" aria-live="polite">
        {label}
      </span>
      <span
        aria-hidden
        className="flex size-9 items-center justify-center text-muted-foreground"
      >
        <Icon className="size-4" />
      </span>
      {THEME_CHOICES.map((item) => {
        const CheckIcon = ICONS[item.value];
        const active = mounted && choice === item.value;
        return (
          <button
            key={item.value}
            type="button"
            aria-label={item.label}
            aria-pressed={active}
            title={item.label}
            onClick={() => choose(item.value)}
            className={cn(
              "flex h-10 w-10 items-center justify-center rounded-sm transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
              active
                ? "bg-primary text-primary-foreground"
                : "text-muted-foreground hover:bg-accent hover:text-accent-foreground",
            )}
          >
            <CheckIcon className="size-4" aria-hidden />
          </button>
        );
      })}
    </div>
  );
}
