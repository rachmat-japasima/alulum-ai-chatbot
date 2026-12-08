import assert from "node:assert/strict";
import { test } from "node:test";
import {
  isTestEmailCaptureAllowed,
  validateEmailConfiguration,
} from "./email.ts";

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
});

test("test email capture requires a local origin or CI test runtime", () => {
  const capture = {
    NODE_ENV: "production",
    AUTH_E2E_TEST_MODE: "true",
    AUTH_EMAIL_TEST_CAPTURE_PATH: "/tmp/capture.ndjson",
  };
  assert.equal(
    isTestEmailCaptureAllowed({
      ...capture,
      BETTER_AUTH_URL: "http://localhost:13000",
    }),
    true,
  );
  assert.equal(
    isTestEmailCaptureAllowed({
      ...capture,
      BETTER_AUTH_URL: "http://127.0.0.1:13000",
    }),
    true,
  );
  assert.equal(
    isTestEmailCaptureAllowed({
      ...capture,
      BETTER_AUTH_URL: "https://host.docker.internal:8443",
      CI: "true",
    }),
    true,
  );
  assert.equal(
    isTestEmailCaptureAllowed({
      ...capture,
      BETTER_AUTH_URL: "https://app.example.test",
    }),
    false,
  );
  assert.equal(isTestEmailCaptureAllowed(capture), false);
  assert.doesNotThrow(() =>
    validateEmailConfiguration({
      ...capture,
      BETTER_AUTH_URL: "http://localhost:13000",
    }),
  );
  assert.throws(
    () =>
      validateEmailConfiguration({
        ...capture,
        BETTER_AUTH_URL: "https://app.example.test",
      }),
    /absolute HTTPS URL/u,
  );
});
