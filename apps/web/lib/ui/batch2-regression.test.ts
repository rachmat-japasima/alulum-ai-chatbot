import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const webRoot = fileURLToPath(new URL("../..", import.meta.url));
const read = (path: string) => readFile(join(webRoot, path), "utf8");

test("theme control renders exactly Terang and Gelap while default stays system", async () => {
  const theme = await read("lib/ui/theme.ts");
  const toggle = await read("components/theme-toggle.tsx");
  assert.match(theme, /THEME_CHOICES[\s\S]*value: "light"[\s\S]*value: "dark"/u);
  assert.doesNotMatch(theme, /\{ value: "system"/u);
  assert.match(toggle, /THEME_CHOICES\.map/u);
  assert.match(toggle, /const active = mounted && resolved === item\.value/u);
  assert.match(theme, /prefers-color-scheme: dark/u);
  assert.match(theme, /parseThemeChoice[\s\S]*return "system"/u);
});

test("account and logout live in sidebar; header keeps brand/theme/controls only", async () => {
  const shell = await read("components/app-shell.tsx");
  const sidebar = await read("components/app-sidebar.tsx");
  assert.match(sidebar, /function initials/u);
  assert.match(sidebar, /user\.name/u);
  assert.match(sidebar, /user\.email/u);
  assert.match(sidebar, /href="\/profile"/u);
  assert.match(sidebar, /action=\{logout\}/u);
  assert.match(sidebar, /aria-label="Keluar"/u);
  assert.match(sidebar, /role="tooltip"/u);
  assert.match(sidebar, /size-11/u);
  assert.match(shell, /<AppSidebar[\s\S]*user=\{session\.user\}/u);
  assert.doesNotMatch(shell, /href="\/profile"/u);
  assert.doesNotMatch(shell, /action=\{logout\}/u);
  assert.match(shell, /Right slot reserved/u);
});

test("loading button has spinner/tick, live status, and blocks double submit", async () => {
  const button = await read("components/ui/button.tsx");
  assert.match(button, /loading\?: boolean/u);
  assert.match(button, /success\?: boolean/u);
  assert.match(button, /disabled=\{disabled \|\| loading \|\| success\}/u);
  assert.match(button, /aria-busy=\{loading \|\| undefined\}/u);
  assert.match(button, /Loader2 className="animate-spin motion-reduce:animate-none"/u);
  assert.match(button, /Check className="action-tick"/u);
  assert.match(button, /role="status" aria-live="polite"/u);
  assert.match(button, /loading \? "Memproses\.\.\." : "Berhasil"/u);
  const phase = await read("lib/ui/use-action-phase.ts");
  assert.match(phase, /const value = await task\(\);/u);
  assert.match(phase, /nextActionPhase\(current, "success"\)/u);
  assert.match(phase, /ACTION_SUCCESS_HOLD_MS/u);
  const css = await read("app/globals.css");
  assert.match(css, /@keyframes action-tick/u);
  assert.match(css, /prefers-reduced-motion: reduce/u);
  assert.match(css, /@keyframes toast-in/u);
});

test("grey shape skeleton components expose status semantics and reduced motion", async () => {
  const skeleton = await read("components/ui/skeleton.tsx");
  assert.match(skeleton, /animate-pulse rounded-md bg-muted motion-reduce:animate-none/u);
  assert.match(skeleton, /role="status" aria-busy="true"/u);
  assert.match(skeleton, /className="sr-only"/u);
  assert.match(skeleton, /export function SkeletonRows/u);
  assert.match(skeleton, /export function SkeletonTable/u);
  assert.match(skeleton, /export function SkeletonBubble/u);
  for (const file of [
    "app/loading.tsx",
    "app/(dashboard)/conversations/loading.tsx",
    "app/(dashboard)/knowledge/loading.tsx",
    "app/(dashboard)/knowledge/page.tsx",
    "components/admin-status.tsx",
    "features/knowledge/ui.tsx",
  ]) {
    const source = await read(file);
    assert.match(source, /Skeleton/u, `${file} must use skeleton shapes`);
    assert.doesNotMatch(source, /h-96 animate-pulse|h-40 animate-pulse|h-72 animate-pulse/u, `${file} still has generic pulse box`);
  }
});

test("toast stack is accessible, portals above dialogs, and wired to action flows", async () => {
  const toaster = await read("components/ui/toaster.tsx");
  assert.match(toaster, /createPortal/u);
  assert.match(toaster, /role=\{urgent \? "alert" : "status"\}/u);
  assert.match(toaster, /aria-live=\{urgent \? "assertive" : "polite"\}/u);
  assert.match(toaster, /Tutup notifikasi/u);
  assert.match(toaster, /item\.duration === null/u);
  assert.match(toaster, /z-\[120\]/u);
  const layout = await read("app/layout.tsx");
  assert.match(layout, /<Toaster \/>/u);
  const toastLib = await read("lib/ui/toast.ts");
  assert.match(toastLib, /TOAST_LIMIT = 4/u);
  assert.match(toastLib, /error: null/u);
  assert.match(toastLib, /enqueueToast/u);
  for (const file of [
    "features/auth/login-form.tsx",
    "features/auth/change-password-form.tsx",
    "features/auth/staff-invite-form.tsx",
    "features/conversations/create-conversation-form.tsx",
    "features/knowledge/ui.tsx",
    "features/knowledge/upload-flow.tsx",
    "features/admin/admin-conversation-detail.tsx",
    "features/admin/user-access-detail.tsx",
    "features/chat/chat.tsx",
  ]) {
    const source = await read(file);
    assert.match(source, /toast/u, `${file} must report action outcomes via shared toast`);
  }
});


test("failed action submissions reject before success tick and show immediate failure copy", async () => {
  const staffStatus = await read("features/auth/staff-status-form.tsx");
  const recovery = await read("features/auth/mfa-recovery-form.tsx");
  const invite = await read("features/auth/staff-invite-form.tsx");
  assert.match(staffStatus, /await requireOkResponse\(/u);
  assert.match(recovery, /await requireOkResponse\(/u);
  assert.match(invite, /throw new ActionFailure\(/u);
  for (const source of [staffStatus, recovery, invite]) {
    assert.match(source, /actionFailureMessage\(/u);
    assert.match(source, /toast\.error\(/u);
    assert.equal(source.includes("return response.ok"), false);
    assert.equal(source.includes("ok: false as const"), false);
    const catchBlock = source.slice(source.indexOf("} catch ("));
    assert.match(catchBlock, /setMessage\(text\)/u);
    assert.match(catchBlock, /toast\.error\(text\)/u);
  }
  const helper = await read("lib/ui/action-failure.ts");
  assert.match(helper, /export class ActionFailure/u);
  assert.match(helper, /export function actionFailureMessage/u);
  assert.match(helper, /if \(!response\.ok\) throw new ActionFailure/u);
});

test("knowledge success ticks are tracked per completed action, not one shared flag", async () => {
  const version = await read("features/knowledge/version-workspace.tsx");
  const detail = await read("features/knowledge/document-detail.tsx");
  for (const source of [version, detail]) {
    assert.doesNotMatch(source, /const \[busy, setBusy\] = useState\(false\)/u);
    assert.doesNotMatch(source, /const \[done, setDone\] = useState\(false\)/u);
    assert.doesNotMatch(source, /setDone\(/u);
    assert.doesNotMatch(source, /loading=\{busy\}/u);
    assert.doesNotMatch(source, /success=\{done\}/u);
  }
  assert.match(detail, /const \[doneAction, setDoneAction\]/u);
  assert.match(detail, /success=\{doneAction === "reprocess"\}/u);
  assert.match(detail, /success=\{doneAction === "archive"\}/u);
  assert.match(version, /type WorkspaceAction/u);
  assert.match(version, /busyAction === "edit"/u);
  assert.match(version, /success=\{doneAction === "save"\}/u);
  assert.match(version, /success=\{doneAction === "approve"\}/u);
  assert.match(version, /success=\{doneAction === "changes"\}/u);
  assert.match(version, /success=\{doneAction === "publish"\}/u);
  assert.match(version, /success=\{doneAction === "reprocess"\}/u);
});

test("auth forms do not expose raw non-application Error messages", async () => {
  const login = await read("features/auth/login-form.tsx");
  const reset = await read("features/auth/password-reset-form.tsx");
  for (const source of [login, reset]) {
    assert.match(source, /ActionFailure/u);
    assert.match(source, /actionFailureMessage\(/u);
    assert.doesNotMatch(source, /error instanceof Error\s*\?\s*error\.message/u);
  }
});
