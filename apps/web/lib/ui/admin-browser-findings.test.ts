import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const webRoot = fileURLToPath(new URL("../..", import.meta.url));
const monitoringView = join(webRoot, "features", "admin", "monitoring-view.tsx");
const userAccessDetail = join(webRoot, "features", "admin", "user-access-detail.tsx");
const usersAccess = join(webRoot, "features", "admin", "users-access.tsx");
const ownerChat = join(webRoot, "features", "chat", "chat.tsx");

test("monitoring card grid is single column below lg, two at 1024, three at xl", async () => {
  const source = await readFile(monitoringView, "utf8");
  assert.match(source, /grid min-w-0 grid-cols-1 gap-4 lg:grid-cols-2 xl:grid-cols-3/u);
  assert.doesNotMatch(source, /sm:grid-cols-2|lg:grid-cols-3/u);
  assert.match(source, /<Card className="min-w-0">/u);
});

test("assignment success notice lives in the parent so reload keeps it visible", async () => {
  const source = await readFile(userAccessDetail, "utf8");
  assert.match(source, /const \[notice, setNotice\] = useState<string \| null>\(null\)/u);
  assert.match(source, /setNoticeParent\("Assignment diperbarui dan dicatat di audit\."\)/u);
  assert.match(source, /onNotice=\{setNotice\}/u);
  assert.match(source, /role="status"|tone="success"[\s\S]*?\{notice\}/u);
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
