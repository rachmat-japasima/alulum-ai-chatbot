import assert from "node:assert/strict";
import { test } from "node:test";
import {
  MfaDisableError,
  parseMfaDisableInput,
} from "./mfa-disable-input.ts";

test("parseMfaDisableInput accepts strict TOTP and backup-code bodies", () => {
  assert.deepEqual(
    parseMfaDisableInput({ current_password: "secret", method: "totp", code: " 123456 " }),
    { current_password: "secret", method: "totp", code: "123456" },
  );
  assert.deepEqual(
    parseMfaDisableInput({ current_password: "secret", method: "backup_code", code: "ABCD" }),
    { current_password: "secret", method: "backup_code", code: "ABCD" },
  );
});

test("parseMfaDisableInput rejects missing/empty/unsupported shapes", () => {
  for (const body of [
    null,
    [],
    {},
    { current_password: "", method: "totp", code: "123456" },
    { current_password: "x", method: "sms", code: "123456" },
    { current_password: "x", method: "totp", code: "" },
    { current_password: "x", method: "totp", code: "   " },
    { current_password: 5, method: "totp", code: "123456" },
  ]) {
    assert.throws(
      () => parseMfaDisableInput(body),
      (error: unknown) =>
        error instanceof MfaDisableError &&
        error.code === "INVALID_REQUEST" &&
        error.status === 400,
    );
  }
});
