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

test("monitoring card grid stays two columns at 1024 and only expands at xl", async () => {
  const source = await readFile(monitoringView, "utf8");
  assert.match(source, /grid min-w-0 gap-4 sm:grid-cols-2 xl:grid-cols-3/u);
  assert.doesNotMatch(source, /lg:grid-cols-3/u);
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

test("D2 warning-strong/destructive-strong tokens remain absent until owner approval", async () => {
  const source = await readFile(join(webRoot, "app", "globals.css"), "utf8");
  assert.doesNotMatch(source, /--warning-strong|--destructive-strong/u);
});
