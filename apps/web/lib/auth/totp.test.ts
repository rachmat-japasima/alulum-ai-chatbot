import assert from "node:assert/strict";
import { test } from "node:test";
import { formatSetupKey, parseTotpSetup } from "./totp.ts";

test("parseTotpSetup extracts setup key and account from Better Auth TOTP URI", () => {
  const setup = parseTotpSetup(
    "otpauth://totp/Al-Ulum:staff%40alulum.test?secret=JBSWY3DPEHPK3PXP&issuer=Al-Ulum&digits=6&period=30",
  );
  assert.deepEqual(setup, {
    secret: "JBSWY3DPEHPK3PXP",
    issuer: "Al-Ulum",
    account: "staff@alulum.test",
    digits: 6,
    period: 30,
  });
});

test("parseTotpSetup rejects malformed or non-TOTP URIs and keys", () => {
  assert.equal(parseTotpSetup("not a uri"), null);
  assert.equal(parseTotpSetup("https://example.test/totp?secret=ABC"), null);
  assert.equal(parseTotpSetup("otpauth://hotp/Al-Ulum:test?secret=JBSWY3DP"), null);
  assert.equal(parseTotpSetup("otpauth://totp/Al-Ulum:test?secret=lowercase!"), null);
  assert.equal(parseTotpSetup("otpauth://totp/Al-Ulum:test"), null);
});

test("formatSetupKey groups the manual key in fours", () => {
  assert.equal(formatSetupKey("JBSWY3DPEHPK3PXP"), "JBSW Y3DP EHPK 3PXP");
  assert.equal(formatSetupKey("ABCDEFGH"), "ABCD EFGH");
});
