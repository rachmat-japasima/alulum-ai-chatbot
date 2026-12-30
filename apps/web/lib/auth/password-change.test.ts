import assert from "node:assert/strict";
import { test } from "node:test";
import {
  PASSWORD_MAX_LENGTH,
  PASSWORD_MIN_LENGTH,
  passwordChangeSuccessMessage,
  validatePasswordChange,
} from "./password-change.ts";

const valid = {
  currentPassword: "Old-password-2026!",
  newPassword: "New-password-2026!",
  confirmation: "New-password-2026!",
};

test("validatePasswordChange accepts a valid password change", () => {
  assert.equal(validatePasswordChange(valid), null);
});

test("validatePasswordChange enforces required, length, difference, and confirmation", () => {
  assert.match(
    validatePasswordChange({ ...valid, currentPassword: "" }) ?? "",
    /saat ini/u,
  );
  assert.match(
    validatePasswordChange({
      ...valid,
      newPassword: "short",
      confirmation: "short",
    }) ?? "",
    new RegExp(String(PASSWORD_MIN_LENGTH), "u"),
  );
  assert.match(
    validatePasswordChange({
      ...valid,
      newPassword: "x".repeat(PASSWORD_MAX_LENGTH + 1),
      confirmation: "x".repeat(PASSWORD_MAX_LENGTH + 1),
    }) ?? "",
    new RegExp(String(PASSWORD_MAX_LENGTH), "u"),
  );
  assert.match(
    validatePasswordChange({
      ...valid,
      newPassword: valid.currentPassword,
      confirmation: valid.currentPassword,
    }) ?? "",
    /berbeda/u,
  );
  assert.match(
    validatePasswordChange({ ...valid, confirmation: "Another-pass-2026!" }) ?? "",
    /tidak cocok/u,
  );
});

test("passwordChangeSuccessMessage only claims other sessions were revoked when requested", () => {
  const revoked = passwordChangeSuccessMessage(true);
  assert.match(revoked, /Sesi ini tetap aktif/u);
  assert.match(revoked, /sesi lain telah dikeluarkan/u);
  const kept = passwordChangeSuccessMessage(false);
  assert.match(kept, /Sesi ini dan sesi lain tetap aktif/u);
  assert.doesNotMatch(kept, /telah dikeluarkan/u);
});
