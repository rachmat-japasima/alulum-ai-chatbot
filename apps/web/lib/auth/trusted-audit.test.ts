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

test("trusted operation continuity survives Better Auth secret rotation", () => {
  const originalSecret = process.env.BETTER_AUTH_SECRET;
  try {
    process.env.BETTER_AUTH_SECRET =
      "trusted-audit-first-secret-0123456789abcdef";
    const firstKey = trustedAuditIdempotencyKey(
      "break-glass-super-admin-mfa-operation",
      "operation-a",
    );
    const firstFingerprint = trustedAuditFingerprint(
      "recovery-credential",
      "operation-a:auth-a:password-hash",
    );
    const firstOperation = trustedAuditOperationID(
      "system.break_glass_mfa_reset",
      firstKey,
    );

    process.env.BETTER_AUTH_SECRET =
      "trusted-audit-second-secret-9876543210fedcba";
    assert.equal(
      trustedAuditIdempotencyKey(
        "break-glass-super-admin-mfa-operation",
        "operation-a",
      ),
      firstKey,
    );
    assert.equal(
      trustedAuditFingerprint(
        "recovery-credential",
        "operation-a:auth-a:password-hash",
      ),
      firstFingerprint,
    );
    assert.equal(
      trustedAuditOperationID("system.break_glass_mfa_reset", firstKey),
      firstOperation,
    );
    assert.notEqual(
      trustedAuditIdempotencyKey(
        "break-glass-super-admin-mfa-operation",
        "operation-b",
      ),
      firstKey,
    );
    assert.notEqual(
      trustedAuditIdempotencyKey(
        "different-operation-namespace",
        "operation-a",
      ),
      firstKey,
    );
  } finally {
    if (originalSecret === undefined) {
      delete process.env.BETTER_AUTH_SECRET;
    } else {
      process.env.BETTER_AUTH_SECRET = originalSecret;
    }
  }
});
