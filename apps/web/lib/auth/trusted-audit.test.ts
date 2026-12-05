import assert from "node:assert/strict";
import test from "node:test";

import {
  trustedAuditFingerprint,
  trustedAuditIdempotencyKey,
  trustedAuditOperationID,
  trustedRecordID,
} from "./trusted-audit.ts";

process.env.BETTER_AUTH_SECRET = "trusted-audit-test-secret-0123456789";

test("trusted audit identifiers are stable, separated, and UUID-formatted", () => {
  const first = trustedAuditIdempotencyKey("bootstrap", "same-operation");
  const second = trustedAuditIdempotencyKey("bootstrap", "same-operation");
  const different = trustedAuditIdempotencyKey("recovery", "same-operation");
  assert.equal(first, second);
  assert.notEqual(first, different);

  const operationID = trustedAuditOperationID(
    "system.bootstrap_super_admin",
    first,
  );
  assert.match(
    operationID,
    /^[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/u,
  );
  assert.equal(
    operationID,
    trustedAuditOperationID("system.bootstrap_super_admin", first),
  );
});

test("trusted record and fingerprint helpers do not expose their inputs", () => {
  const secret = "raw-sensitive-value";
  const recordID = trustedRecordID("recovery-action", secret);
  const fingerprint = trustedAuditFingerprint("credential", secret);
  assert.doesNotMatch(recordID, /raw-sensitive-value/iu);
  assert.doesNotMatch(fingerprint, /raw-sensitive-value/iu);
  assert.equal(fingerprint.length, 64);
});
