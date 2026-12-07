import assert from "node:assert/strict";
import test from "node:test";

import { redactAuditMetadata } from "./audit-metadata.ts";

test("audit metadata omits credentials, assertions, and session secrets", () => {
  const sanitized = redactAuditMetadata({
    operation: "mfa_recovery",
    password: "never-log-this",
    nested: {
      backupCodes: ["one", "two"],
      identityAssertion: "signed-jwt",
      safe: "retained",
    },
    headers: { cookie: "alulum.session_token=secret", authorization: "Bearer" },
  });

  assert.deepEqual(sanitized, {
    operation: "mfa_recovery",
    nested: { safe: "retained" },
    headers: {},
  });
  assert.doesNotMatch(
    JSON.stringify(sanitized),
    /never-log-this|signed-jwt|session_token|backupCodes/iu,
  );
});

test("audit metadata depth and collection bounds are deterministic", () => {
  const nested = { value: true };
  let current: Record<string, unknown> = nested;
  for (let index = 0; index < 12; index += 1) {
    current = { [`level_${index}`]: current };
  }
  const sanitized = redactAuditMetadata({ nested: current, items: Array(101).fill("x") });
  const serialized = JSON.stringify(sanitized);
  assert.match(serialized, /\[TRUNCATED\]/u);
  assert.equal((sanitized as { items: unknown[] }).items.length, 100);
});
