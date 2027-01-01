import assert from "node:assert/strict";
import { test } from "node:test";
import { MfaDisableError } from "./mfa-disable-input.ts";
import { activeRolesFromGoResponse } from "./mfa-disable-roles.ts";

test("Go 403 MFA_REQUIRED on a valid session maps to 403 MFA_REQUIRED_BY_ROLE", () => {
  assert.throws(
    () =>
      activeRolesFromGoResponse(403, {
        error: {
          code: "MFA_REQUIRED",
          message: "MFA enrollment is required for this role.",
          request_id: "req-1",
        },
      }),
    (error: unknown) =>
      error instanceof MfaDisableError &&
      error.code === "MFA_REQUIRED_BY_ROLE" &&
      error.status === 403,
  );
});

test("valid Go roles response returns roles", () => {
  assert.deepEqual(
    activeRolesFromGoResponse(200, {
      data: {
        roles: [
          { role_key: "authorized_staff" },
          { role_key: "administrator" },
        ],
      },
    }),
    [{ role_key: "authorized_staff" }, { role_key: "administrator" }],
  );
});

test("Go outage, other 403s, and malformed responses stay 503 unavailable", () => {
  for (const [status, body] of [
    [500, { error: { code: "INTERNAL" } }],
    [503, null],
    [403, { error: { code: "FORBIDDEN" } }],
    [200, { data: { roles: [{ role_key: 42 }] } }],
  ] as const) {
    assert.throws(
      () => activeRolesFromGoResponse(status, body),
      (error: unknown) =>
        error instanceof MfaDisableError &&
        error.code === "MFA_DISABLE_UNAVAILABLE" &&
        error.status === 503,
    );
  }
});
