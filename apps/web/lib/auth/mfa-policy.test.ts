import assert from "node:assert/strict";
import { test } from "node:test";
import { canManageOptionalMfa, rolesRequireMfa } from "./mfa-policy.ts";

test("mandatory roles require MFA and cannot skip/disable", () => {
  for (const role_key of ["super_admin", "administrator"]) {
    assert.equal(rolesRequireMfa([{ role_key }]), true);
    assert.equal(canManageOptionalMfa([{ role_key }]), false);
  }
});

test("authorized_staff MFA is optional and mixed roles stay mandatory", () => {
  assert.equal(rolesRequireMfa([{ role_key: "authorized_staff" }]), false);
  assert.equal(canManageOptionalMfa([{ role_key: "authorized_staff" }]), true);
  assert.equal(
    rolesRequireMfa([{ role_key: "authorized_staff" }, { role_key: "administrator" }]),
    true,
  );
  assert.equal(rolesRequireMfa([]), false);
});
