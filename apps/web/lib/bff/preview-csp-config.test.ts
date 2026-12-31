import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { test } from "node:test";

import nextConfig from "../../next.config.ts";

const require = createRequire(import.meta.url);
const { getPathMatch } = require(
  "next/dist/shared/lib/router/utils/path-match",
) as {
  getPathMatch: (
    source: string,
    options?: { sensitive?: boolean; strict?: boolean },
  ) => (pathname: string) => boolean;
};

async function matchedHeaderKeys(pathname: string): Promise<string[]> {
  const keys: string[] = [];
  for (const entry of (await nextConfig.headers?.()) ?? []) {
    if (getPathMatch(entry.source)(pathname)) {
      for (const header of entry.headers) keys.push(header.key.toLowerCase());
    }
  }
  return keys;
}

test("preview route is excluded from the global CSP header", async () => {
  const preview =
    "/api/v1/knowledge/documents/22222222-2222-4222-8222-222222222222/versions/33333333-3333-4333-8333-333333333333/preview";
  const previewKeys = await matchedHeaderKeys(preview);
  assert.equal(previewKeys.includes("content-security-policy"), false);
  assert.equal(previewKeys.includes("x-content-type-options"), true);
  assert.equal(previewKeys.includes("x-frame-options"), true);

  for (const pathname of [
    "/dashboard",
    "/api/v1/knowledge/documents/22222222-2222-4222-8222-222222222222/versions/33333333-3333-4333-8333-333333333333/source",
  ]) {
    const keys = await matchedHeaderKeys(pathname);
    assert.equal(keys.includes("content-security-policy"), true, pathname);
  }
});
