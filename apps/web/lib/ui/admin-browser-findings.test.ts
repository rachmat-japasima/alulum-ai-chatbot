import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const webRoot = fileURLToPath(new URL("../..", import.meta.url));
const monitoringView = join(webRoot, "features", "admin", "monitoring-view.tsx");
const userAccessDetail = join(webRoot, "features", "admin", "user-access-detail.tsx");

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
