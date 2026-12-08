import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const webRoot = fileURLToPath(new URL("../..", import.meta.url));
const detailPage = join(
  webRoot,
  "app",
  "(dashboard)",
  "conversations",
  "[id]",
  "page.tsx",
);

test("conversation detail BackLink keeps a 44px touch target", async () => {
  const source = await readFile(detailPage, "utf8");
  const backLink = source.slice(source.indexOf("function BackLink"));

  assert.ok(backLink.length > 0, "BackLink must exist");
  assert.match(backLink, /h-11/u);
  assert.match(backLink, /min-w-11/u);
});
