export const THEME_STORAGE_KEY = "alulum-theme";

export type ThemeChoice = "light" | "dark" | "system";
export type ResolvedTheme = "light" | "dark";

export const THEME_CHOICES: ReadonlyArray<{
  value: ThemeChoice;
  label: string;
}> = [
  { value: "system", label: "Tema sistem" },
  { value: "light", label: "Tema terang" },
  { value: "dark", label: "Tema gelap" },
];

export function themeToggleLabel(
  choice: ThemeChoice,
  resolved: ResolvedTheme,
  mounted = true,
): string {
  if (!mounted) return "Pilih tema tampilan";
  if (choice === "system") {
    return `Tema mengikuti sistem (${resolved === "dark" ? "gelap" : "terang"}). Pilih tema`;
  }
  return `Tema aktif: ${choice === "dark" ? "tema gelap" : "tema terang"}. Pilih tema`;
}

export function parseThemeChoice(value: string | null | undefined): ThemeChoice {
  return value === "light" || value === "dark" ? value : "system";
}

export function resolveTheme(
  choice: ThemeChoice,
  systemPrefersDark: boolean,
): ResolvedTheme {
  if (choice === "light" || choice === "dark") return choice;
  return systemPrefersDark ? "dark" : "light";
}

export function readStoredTheme(storage: Pick<Storage, "getItem">): ThemeChoice {
  try {
    return parseThemeChoice(storage.getItem(THEME_STORAGE_KEY));
  } catch {
    return "system";
  }
}

export function storeThemeChoice(
  storage: Pick<Storage, "setItem" | "removeItem">,
  choice: ThemeChoice,
): void {
  try {
    if (choice === "system") storage.removeItem(THEME_STORAGE_KEY);
    else storage.setItem(THEME_STORAGE_KEY, choice);
  } catch {
    // Storage can be unavailable in private contexts; the session still applies.
  }
}

/**
 * Runs before first paint so system preference or a saved choice never
 * flashes the wrong palette. Static string only, no user input.
 */
export const THEME_INIT_SCRIPT = `(function(){try{var k=${JSON.stringify(THEME_STORAGE_KEY)};var v=localStorage.getItem(k);var p=v==="light"||v==="dark"?v:"system";var d=p==="system"?(window.matchMedia("(prefers-color-scheme: dark)").matches?"dark":"light"):p;document.documentElement.dataset.theme=d;document.documentElement.style.colorScheme=d;}catch(e){}})();`;
