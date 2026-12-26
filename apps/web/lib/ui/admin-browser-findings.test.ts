import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const webRoot = fileURLToPath(new URL("../..", import.meta.url));
const monitoringView = join(webRoot, "features", "admin", "monitoring-view.tsx");
const deadLetterHelper = join(webRoot, "lib", "ui", "dead-letter.ts");
const userAccessDetail = join(webRoot, "features", "admin", "user-access-detail.tsx");
const usersAccess = join(webRoot, "features", "admin", "users-access.tsx");
const ownerChat = join(webRoot, "features", "chat", "chat.tsx");
const adminStatus = join(webRoot, "components", "admin-status.tsx");
const userDetailPage = join(webRoot, "app", "(dashboard)", "users", "[id]", "page.tsx");

function section(source: string, start: string, end: string): string {
  const startIndex = source.indexOf(start);
  const endIndex = source.indexOf(end, startIndex + start.length);
  assert.ok(startIndex >= 0, `missing ${start}`);
  assert.ok(endIndex > startIndex, `missing ${end}`);
  return source.slice(startIndex, endIndex);
}

test("monitoring card grid is single column below lg, two at 1024, three at xl", async () => {
  const source = await readFile(monitoringView, "utf8");
  assert.match(source, /grid min-w-0 grid-cols-1 gap-4 lg:grid-cols-2 xl:grid-cols-3/u);
  assert.doesNotMatch(source, /sm:grid-cols-2|lg:grid-cols-3/u);
  assert.match(source, /<Card className="min-w-0">/u);
});

test("assignment success notice lives in the parent so reload keeps it visible", async () => {
  const source = await readFile(userAccessDetail, "utf8");
  assert.match(source, /const \[notice, setNotice\] = useState<AccessNotice \| null>\(null\)/u);
  assert.match(source, /setNoticeParent\("Assignment diperbarui dan dicatat di audit\."\)/u);
  assert.match(source, /setNoticeParent\("Assignment dibuat dan dicatat di audit\."\)/u);

  const noticeCallout = section(source, "{noticeMessage ? (", "{!canManage ? (");
  assert.match(noticeCallout, /<Callout tone="success"/u);
  assert.match(noticeCallout, /\{noticeMessage\}/u);
  assert.equal(noticeCallout.match(/tone=/gu)?.length, 1);
});

test("success Callout provides the status role separately from the notice markup", async () => {
  const source = await readFile(adminStatus, "utf8");
  const callout = section(source, "export function Callout(", "export function SkeletonRows");
  assert.match(callout, /success: "border-success\/30 bg-success\/10 text-success"/u);
  assert.match(callout, /role=\{tone === "danger" \|\| tone === "warning" \? "alert" : "status"\}/u);
  assert.match(callout, /<div className="min-w-0 flex-1 leading-relaxed">\{children\}<\/div>/u);
});

test("M2 parent notice is tied to the active userId and resets when the active user changes", async () => {
  const source = await readFile(userAccessDetail, "utf8");
  const page = await readFile(userDetailPage, "utf8");
  assert.match(source, /const noticeMessage = accessNoticeFor\(notice, userId\);/u);
  assert.match(page, /<UserAccessDetailView key=\{id\} userId=\{id\} canManage=\{canManage\} \/>/u);
  assert.match(
    source,
    /function scopedNotice\(source: string\)[\s\S]*?updateAccessNotice\(current, \{ userId, source, message \}\)/u,
  );
});

test("M2 each assignment form owns its notice scope so one form cannot clear another's notice", async () => {
  const source = await readFile(userAccessDetail, "utf8");
  assert.match(source, /onNotice=\{scopedNotice\(assignment\.id\)\}/u);
  assert.match(source, /onNotice=\{scopedNotice\("new-assignment"\)\}/u);
  assert.doesNotMatch(source, /onNotice=\{setNotice\}/u);

  const form = section(source, "function AssignmentForm(", "function AccountStatusForm(");
  const resetKey = section(form, "function resetKey", "function toggleUnit");
  assert.match(resetKey, /setNoticeParent\(null\);/u);
  assert.doesNotMatch(resetKey, /setNotice\(/u);

  const submit = section(form, "async function submit(event: FormEvent)", "return (");
  assert.match(submit, /setNoticeParent\(null\);/u);
  assert.doesNotMatch(submit, /setNotice\(/u);
});

test("M1 chat action error uses the approved destructive-strong token", async () => {
  const source = await readFile(ownerChat, "utf8");
  const actionError = section(source, "{actionError ? (", "<form");
  assert.match(actionError, /role="alert"/u);
  assert.match(
    actionError,
    /bg-destructive\/5 px-4 py-2 text-sm text-destructive-strong"/u,
  );
  assert.doesNotMatch(actionError, /text-destructive(?!-strong)/u);
});


test("monitoring card header wraps without title/badge collision at 1024 and 768", async () => {
  const source = await readFile(monitoringView, "utf8");
  assert.match(source, /flex-row flex-wrap items-start justify-between gap-2/u);
  assert.match(source, /flex min-w-0 flex-1 items-start gap-3/u);
  assert.match(source, /<CardTitle className="break-words text-sm">/u);
  assert.match(source, /<div className="shrink-0">\{badge\}<\/div>/u);
});

test("D3 assignment scope chip uses existing secondary-foreground token", async () => {
  const source = await readFile(usersAccess, "utf8");
  assert.match(source, /<span className="text-secondary-foreground">\{scopeLabel\(assignment\)\}<\/span>/u);
  assert.doesNotMatch(source, /<span className="text-muted-foreground">\{scopeLabel\(assignment\)\}<\/span>/u);
});

test("D4 owner staff label uses existing primary token", async () => {
  const source = await readFile(ownerChat, "utf8");
  assert.match(source, /<p className="mb-1 text-\[11px\] font-medium text-primary">/u);
  assert.doesNotMatch(source, /<p className="mb-1 text-\[11px\] font-medium text-muted-foreground">/u);
});

test("D2 approved warning-strong and destructive-strong tokens are mapped and used", async () => {
  const css = await readFile(join(webRoot, "app", "globals.css"), "utf8");
  assert.match(css, /--color-warning-strong: var\(--warning-strong\)/u);
  assert.match(css, /--color-destructive-strong: var\(--destructive-strong\)/u);
  assert.match(css, /--warning-strong: #8a5700/u);
  assert.match(css, /--warning-strong: #e8b56a/u);
  assert.match(css, /--destructive-strong: #bb0916/u);
  assert.match(css, /--destructive-strong: #f08b88/u);
  assert.doesNotMatch(css, /--muted-strong/u);

  const status = await readFile(join(webRoot, "components", "admin-status.tsx"), "utf8");
  assert.match(status, /warning: "border-warning\/40 bg-warning\/10 text-warning-strong"/u);
  assert.match(status, /danger: "border-destructive\/30 bg-destructive\/10 text-destructive-strong"/u);

  const chat = await readFile(ownerChat, "utf8");
  assert.match(chat, /className="flex items-start gap-1\.5 text-xs text-warning-strong"/u);
  assert.match(chat, /className="border-t bg-warning\/10 px-4 py-2 text-xs text-warning-strong"/u);
  assert.doesNotMatch(chat, /text-xs text-warning"/u);
});


test("F7 monitoring cards render current dead-letter rows and oldest age alongside 24h counters", async () => {
  const source = await readFile(monitoringView, "utf8");
  assert.match(source, /import \{ formatCurrentDeadLetter \} from "@\/lib\/ui\/dead-letter\.ts"/u);
  const inbound = section(source, "title=\"Antrean inbound\"", "title=\"Antrean outbound\"");
  assert.match(inbound, /formatCurrentDeadLetter\(\{[\s\S]*?count: components\.queues\.inbound\.counts\.dead_lettered,[\s\S]*?oldestAgeSeconds: components\.queues\.inbound\.oldest_dead_letter_age_seconds,/u);
  assert.match(inbound, /24 jam: \$\{components\.queues\.inbound\.last_24h\.succeeded\}/u);
  const outbound = section(source, "title=\"Antrean outbound\"", "title=\"Agent run\"");
  assert.match(outbound, /formatCurrentDeadLetter\(\{[\s\S]*?count: components\.queues\.outbox\.counts\.dead_lettered,[\s\S]*?oldestAgeSeconds: components\.queues\.outbox\.oldest_dead_letter_age_seconds,/u);
  assert.match(outbound, /24 jam: \$\{components\.queues\.outbox\.last_24h\.sent\}/u);

  const helper = await readFile(deadLetterHelper, "utf8");
  assert.match(helper, /export function formatCurrentDeadLetter/u);
  assert.match(helper, /Dead-letter saat ini:/u);
  assert.match(helper, /umur tidak tersedia/u);
});
