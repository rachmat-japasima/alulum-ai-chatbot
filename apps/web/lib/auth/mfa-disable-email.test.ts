import assert from "node:assert/strict";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { sendSecurityEmail } from "./email.ts";

test("mfa_disabled security email uses fake capture only and carries no secrets", async () => {
  const dir = await mkdtemp(join(tmpdir(), "alulum-mfa-email-"));
  const capture = join(dir, "capture.ndjson");
  const previous = process.env.AUTH_EMAIL_TEST_CAPTURE_PATH;
  const previousMode = process.env.AUTH_E2E_TEST_MODE;
  process.env.AUTH_EMAIL_TEST_CAPTURE_PATH = capture;
  process.env.AUTH_E2E_TEST_MODE = "true";
  try {
    await sendSecurityEmail({
      to: "staff@example.test",
      subject: "MFA akun Al-Ulum dinonaktifkan",
      text: "MFA untuk akun Anda telah dinonaktifkan menggunakan kode authenticator. Semua sesi lain telah dikeluarkan.",
      category: "mfa_disabled",
    });
    const lines = (await readFile(capture, "utf8")).trim().split("\n");
    assert.equal(lines.length, 1);
    const message = JSON.parse(lines[0]) as Record<string, unknown>;
    assert.equal(message.category, "mfa_disabled");
    assert.equal(message.to, "staff@example.test");
    assert.equal(JSON.stringify(message).includes("123456"), false);
  } finally {
    if (previous === undefined) delete process.env.AUTH_EMAIL_TEST_CAPTURE_PATH;
    else process.env.AUTH_EMAIL_TEST_CAPTURE_PATH = previous;
    if (previousMode === undefined) delete process.env.AUTH_E2E_TEST_MODE;
    else process.env.AUTH_E2E_TEST_MODE = previousMode;
    await rm(dir, { recursive: true, force: true });
  }
});
