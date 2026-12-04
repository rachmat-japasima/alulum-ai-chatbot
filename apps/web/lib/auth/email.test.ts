import assert from "node:assert/strict";
import { test } from "node:test";
import { validateEmailConfiguration } from "./email.ts";

test("production email delivery fails closed without a secure provider", () => {
  assert.throws(
    () => validateEmailConfiguration({ NODE_ENV: "production" }),
    /absolute HTTPS URL/u,
  );
  assert.throws(
    () =>
      validateEmailConfiguration({
        NODE_ENV: "production",
        AUTH_EMAIL_WEBHOOK_URL: "https://mail.example.test/send",
        AUTH_EMAIL_WEBHOOK_SECRET: "short",
        AUTH_EMAIL_FROM: "security@alulum.test",
      }),
    /at least 32 characters/u,
  );
});

test("production email delivery accepts an exact secure provider configuration", () => {
  assert.doesNotThrow(() =>
    validateEmailConfiguration({
      NODE_ENV: "production",
      AUTH_EMAIL_WEBHOOK_URL: "https://mail.example.test/send",
      AUTH_EMAIL_WEBHOOK_SECRET: "a-secure-provider-secret-with-32-characters",
      AUTH_EMAIL_FROM: "security@alulum.test",
    }),
  );
});

test("test email capture is unavailable unless the E2E profile is explicit", () => {
  assert.throws(
    () =>
      validateEmailConfiguration({
        NODE_ENV: "production",
        AUTH_EMAIL_TEST_CAPTURE_PATH: "/tmp/capture.ndjson",
      }),
    /absolute HTTPS URL/u,
  );
  assert.doesNotThrow(() =>
    validateEmailConfiguration({
      NODE_ENV: "production",
      AUTH_E2E_TEST_MODE: "true",
      AUTH_EMAIL_TEST_CAPTURE_PATH: "/tmp/capture.ndjson",
    }),
  );
});
