import assert from "node:assert/strict";
import { readFile, stat } from "node:fs/promises";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const webRoot = fileURLToPath(new URL("../..", import.meta.url));

async function source(path: string): Promise<string> {
  return readFile(join(webRoot, path), "utf8");
}

test("theme tokens support explicit light/dark while preserving system default", async () => {
  const css = await source("app/globals.css");
  assert.match(css, /@media \(prefers-color-scheme: dark\)/u);
  assert.match(css, /:root:not\(\[data-theme="light"\]\)/u);
  assert.match(css, /:root\[data-theme="dark"\]/u);
  assert.match(css, /--background: #f9fbf9/u);
  assert.match(css, /--background: #18231d/u);
  const layout = await source("app/layout.tsx");
  assert.match(layout, /THEME_INIT_SCRIPT/u);
  assert.match(layout, /suppressHydrationWarning/u);
});

test("clickable controls expose pointer cursor and disabled controls do not", async () => {
  const css = await source("app/globals.css");
  assert.match(css, /button:not\(:disabled\),\s*a\[href\],\s*summary/u);
  assert.match(css, /cursor: pointer/u);
  assert.match(css, /\[aria-disabled="true"\]\s*\{\s*cursor: not-allowed/u);
  assert.match(css, /prefers-reduced-motion: reduce/u);
});

test("brand assets include supplied and dark logo variants and app icon", async () => {
  const files = [
    "public/brand/logo-horizontal.svg",
    "public/brand/logo-horizontal-dark.svg",
    "public/brand/logo-emblem.svg",
    "public/brand/logo-emblem-dark.svg",
    "app/icon.svg",
  ];
  for (const file of files) {
    const info = await stat(join(webRoot, file));
    assert.ok(info.size > 1000, `${file} should be a real SVG`);
  }
  const dark = await source("public/brand/logo-horizontal-dark.svg");
  assert.match(dark, /viewBox="0 0 859\.67 306\.13"/u);
  assert.match(dark, /fill: #f3efe4/u);
  assert.equal(/#0f615e/iu.test(dark), false);
  const sidebar = await source("components/app-sidebar.tsx");
  const shell = await source("components/app-shell.tsx");
  const login = await source("app/login/page.tsx");
  assert.match(sidebar, /BrandLogo/u);
  assert.match(shell, /BrandLogo/u);
  assert.match(login, /BrandLogo/u);
  assert.equal(/\bAU\b/u.test(sidebar), false, "sidebar must not render the AU monogram");
  assert.equal(/\bAU\b/u.test(login), false, "login must not render the AU monogram");
});

test("sidebar collapses with persisted state, tooltips on hover/focus, and accessible names", async () => {
  const sidebar = await source("components/app-sidebar.tsx");
  const shell = await source("components/app-shell.tsx");
  assert.match(sidebar, /role="tooltip"/u);
  assert.match(sidebar, /group-hover:block group-focus-visible:block/u);
  assert.match(sidebar, /aria-describedby=\{collapsed \? tooltipId : undefined\}/u);
  assert.match(sidebar, /aria-current=\{active \? "page" : undefined\}/u);
  assert.match(shell, /alulum-sidebar-collapsed/u);
  assert.match(shell, /aria-expanded=\{!collapsed\}/u);
  assert.match(shell, /aria-label=\{collapsed \? "Perluas sidebar" : "Perkecil sidebar"\}/u);
  assert.match(shell, /ThemeToggle/u);
  assert.doesNotMatch(shell, /href="\/profile"/u);
  assert.doesNotMatch(shell, /action=\{logout\}/u);
  assert.match(sidebar, /href="\/profile"/u);
  assert.match(sidebar, /action=\{logout\}/u);
  assert.match(sidebar, /aria-label="Keluar"/u);
  assert.match(sidebar, /role="tooltip"/u);
  assert.match(sidebar, /collapsed \? "size-11 justify-center"/u);
  assert.match(shell, /focusableInDrawer/u);
  assert.match(shell, /nextDrawerFocus/u);
  assert.match(shell, /inert=\{menuOpen \? true : undefined\}/u);
  assert.match(shell, /aria-hidden=\{menuOpen \? true : undefined\}/u);
  const themeToggle = await source("components/theme-toggle.tsx");
  assert.match(themeToggle, /THEME_CHOICES/u);
  assert.match(themeToggle, /themeToggleLabel/u);
  assert.match(themeToggle, /inline-flex h-12 shrink-0 items-center/u);
  assert.match(themeToggle, /flex size-11 items-center justify-center rounded-sm/u);
  assert.equal(themeToggle.includes("<Icon"), false, "no duplicate leading theme icon");
  assert.equal(themeToggle.includes("size-9 items-center justify-center"), false);
  // Compact logo below sm and theme-only header; account/logout live in sidebar.
  assert.match(shell, /<span className="sm:hidden">/u);
  assert.match(shell, /<span className="hidden sm:block">/u);
  assert.match(shell, /variant="emblem"/u);
  assert.match(sidebar, /hidden text-right|truncate text-sm font-medium leading-tight/u);
  assert.match(sidebar, /user\.name/u);
  assert.match(sidebar, /user\.email/u);
});

test("2FA enrollment renders a local QR and manual setup key without raw URI", async () => {
  const mfa = await source("features/auth/mfa-form.tsx");
  const qr = await source("features/auth/totp-qr.tsx");
  assert.match(mfa, /<TotpQr/u);
  assert.match(mfa, /parseTotpSetup/u);
  assert.match(mfa, /formatSetupKey\(setup\.secret\)/u);
  assert.match(mfa, /Kode pemulihan/u);
  assert.match(qr, /QRCode\.toDataURL/u);
  assert.match(qr, /margin: 4/u);
  assert.match(qr, /alt=\{alt\}/u);
  assert.match(qr, /qrFailed/u);
  assert.match(qr, /data-testid="totp-qr-error"/u);
  assert.match(qr, /Kode QR tidak dapat dibuat\./u);
  const network = qr.match(/fetch\(|https?:\/\//gu) ?? [];
  assert.deepEqual(network, []);
  assert.equal(mfa.includes("console."), false);
});

test("profile exposes identity, change-password via Better Auth, MFA status, and session logout", async () => {
  const page = await source("app/(dashboard)/profile/page.tsx");
  const form = await source("features/auth/change-password-form.tsx");
  assert.match(page, /requireApplicationSession/u);
  assert.match(page, /getRequestSession/u);
  assert.match(page, /session\.roles/u);
  assert.match(page, /ChangePasswordForm/u);
  assert.match(page, /MfaForm mode="enroll" redirectTo="\/profile"/u);
  assert.match(page, /mfaEnabled/u);
  assert.match(form, /\/api\/auth\/change-password/u);
  assert.match(form, /currentPassword/u);
  assert.match(form, /newPassword/u);
  assert.match(form, /revokeOtherSessions/u);
  assert.match(form, /validatePasswordChange/u);
  assert.match(form, /passwordChangeSuccessMessage\(revokeOtherSessions\)/u);
  assert.match(form, /aria-describedby="new-password-hint"/u);
  assert.match(form, /role="status"/u);
  assert.match(form, /role="alert"/u);
});

test("Ringkasan uses real monitoring, conversations, and knowledge APIs with isolated errors", async () => {
  const page = await source("app/(dashboard)/dashboard/page.tsx");
  assert.match(page, /getMonitoringSnapshot/u);
  assert.match(page, /listAdminConversations/u);
  assert.match(page, /listConversations/u);
  assert.match(page, /listAttentionKnowledgeDocuments/u);
  assert.match(page, /MonitoringBadge/u);
  assert.match(page, /href="\/monitoring"/u);
  assert.match(page, /href="\/knowledge\/queue\?attention=1"/u);
  assert.match(page, /Endpoint pemakaian AI belum tersedia/u);
  assert.doesNotMatch(page, /Belum terhubung/u);
  assert.match(page, /const outcomes = await loadDashboardSections\(/u);
  assert.match(page, /outcomes\.monitoring\.status === "ok"/u);
  assert.match(page, /outcomes\.conversations\.status === "ok"/u);
  assert.match(page, /outcomes\.knowledge\.status === "ok"/u);
  assert.equal((page.match(/getMonitoringSnapshot\(\)/gu) ?? []).length, 1);
  const server = await source("lib/api/server.ts");
  assert.match(server, /job_attention: "true"/u);
  assert.match(server, /parseDocumentPage/u);
});
