import assert from "node:assert/strict";
import { createHmac } from "node:crypto";
import test from "node:test";

import {
  classifyTrustedAuditIdentity,
  legacyTrustedAuditFingerprint,
  trustedAuditFingerprint,
  trustedAuditIdempotencyKey,
  trustedAuditOperationID,
  trustedRecordID,
  type TrustedAuditOperation,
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

test("trusted audit identity classification fails closed for invalid versions", () => {
  const currentID = "11111111-1111-5111-8111-111111111111";
  const legacyID = "22222222-2222-5222-8222-222222222222";
  const operation = (
    id: string,
    operation_identity_version?: unknown,
  ): TrustedAuditOperation => ({
    id,
    event_type: "system.break_glass_mfa_reset",
    state: "intent",
    outcome: null,
    actor_user_id: null,
    actor_auth_subject: null,
    organization_id: null,
    subject_hash: null,
    target_type: null,
    target_id: null,
    failure_code: null,
    metadata:
      operation_identity_version === undefined
        ? {}
        : { operation_identity_version },
  });

  assert.equal(
    classifyTrustedAuditIdentity(operation(currentID, "sha256-v1"), currentID),
    "sha256-v1",
  );
  assert.equal(
    classifyTrustedAuditIdentity(operation(legacyID), currentID),
    "legacy-hmac",
  );
  assert.equal(
    classifyTrustedAuditIdentity(operation(currentID), currentID),
    "unsupported",
  );
  assert.equal(
    classifyTrustedAuditIdentity(operation(legacyID, "future-v2"), currentID),
    "unsupported",
  );
  assert.equal(
    classifyTrustedAuditIdentity(operation(legacyID, "sha256-v1"), currentID),
    "unsupported",
  );
});

test("legacy credential fingerprints use the historical HMAC construction", () => {
  const secret = "legacy-fingerprint-test-secret-0123456789";
  const value = "recovery-operation:auth-user:credential-hash";
  const expected = createHmac("sha256", secret)
    .update(`fingerprint:recovery-credential\0${value}`)
    .digest("hex");
  assert.equal(
    legacyTrustedAuditFingerprint(secret, "recovery-credential", value),
    expected,
  );
  assert.equal(expected.length, 64);
});
