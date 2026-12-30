import assert from "node:assert/strict";
import { test } from "node:test";
import {
  parseThemeChoice,
  readStoredTheme,
  resolveTheme,
  storeThemeChoice,
  THEME_INIT_SCRIPT,
  THEME_STORAGE_KEY,
} from "./theme.ts";

test("theme defaults to system until an explicit choice is stored", () => {
  assert.equal(parseThemeChoice(null), "system");
  assert.equal(parseThemeChoice("system"), "system");
  assert.equal(parseThemeChoice("dark"), "dark");
  assert.equal(parseThemeChoice("light"), "light");
  assert.equal(parseThemeChoice("sepia"), "system");
  assert.equal(resolveTheme("system", true), "dark");
  assert.equal(resolveTheme("system", false), "light");
  assert.equal(resolveTheme("light", true), "light");
  assert.equal(resolveTheme("dark", false), "dark");
});

test("theme storage only persists explicit light/dark and clears for system", () => {
  const values = new Map<string, string>();
  const storage = {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => void values.set(key, value),
    removeItem: (key: string) => void values.delete(key),
  };
  storeThemeChoice(storage, "dark");
  assert.equal(values.get(THEME_STORAGE_KEY), "dark");
  assert.equal(readStoredTheme(storage), "dark");
  storeThemeChoice(storage, "light");
  assert.equal(readStoredTheme(storage), "light");
  storeThemeChoice(storage, "system");
  assert.equal(values.has(THEME_STORAGE_KEY), false);
  assert.equal(readStoredTheme(storage), "system");
});

test("theme init script resolves system preference before paint", () => {
  assert.match(THEME_INIT_SCRIPT, /prefers-color-scheme: dark/u);
  assert.match(THEME_INIT_SCRIPT, /document\.documentElement\.dataset\.theme/u);
  assert.match(THEME_INIT_SCRIPT, /localStorage\.getItem/u);
  assert.equal(THEME_INIT_SCRIPT.includes("</script"), false);
});
