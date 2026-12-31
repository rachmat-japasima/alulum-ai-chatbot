import assert from "node:assert/strict";
import { test } from "node:test";
import {
  createAppAuth,
  SESSION_ABSOLUTE_SECONDS,
  SESSION_IDLE_SECONDS,
  readAppAuthConfig,
} from "./better-auth.ts";

const validEnvironment = {
  BETTER_AUTH_URL: "https://auth.alulum.test",
  BETTER_AUTH_SECRET: "a-secure-local-secret-with-32-characters",
  AUTH_DATABASE_URL:
    "postgres://alulum:alulum@postgres.test:5432/alulum?sslmode=disable",
  AUTH_JWT_ISSUER: "https://auth.alulum.test",
  AUTH_JWT_AUDIENCE: "alulum-go-api",
  AUTH_INGRESS_SECRET: "a-secure-ingress-secret-with-32-characters",
};

test("auth configuration requires exact origins and a strong secret", () => {
  const config = readAppAuthConfig(validEnvironment);
  assert.deepEqual(config.trustedOrigins, ["https://auth.alulum.test"]);

  assert.throws(
    () =>
      readAppAuthConfig({ ...validEnvironment, BETTER_AUTH_SECRET: "short" }),
    /at least 32 characters/u,
  );
  assert.throws(
    () =>
      readAppAuthConfig({
        ...validEnvironment,
        AUTH_TRUSTED_ORIGINS: "https://auth.alulum.test/path",
      }),
    /exact origins/u,
  );
  assert.throws(
    () =>
      readAppAuthConfig({
        ...validEnvironment,
        BETTER_AUTH_URL: "https://auth.alulum.test/path",
      }),
    /must not contain a path/u,
  );
});

test("production auth configuration requires HTTPS", () => {
  assert.throws(
    () =>
      readAppAuthConfig({
        ...validEnvironment,
        NODE_ENV: "production",
        AUTH_E2E_TEST_MODE: "true",
        AUTH_EMAIL_TEST_CAPTURE_PATH: "/tmp/alulum-auth-email-test.ndjson",
        CI: "true",
        BETTER_AUTH_URL: "http://auth.alulum.test",
        AUTH_JWT_ISSUER: "http://auth.alulum.test",
      }),
    /must use HTTPS in production/u,
  );
  assert.throws(
    () =>
      readAppAuthConfig({
        ...validEnvironment,
        NODE_ENV: "production",
        AUTH_E2E_TEST_MODE: "true",
        AUTH_EMAIL_TEST_CAPTURE_PATH: "/tmp/alulum-auth-email-test.ndjson",
        CI: "true",
        AUTH_TRUSTED_ORIGINS:
          "https://auth.alulum.test,http://insecure.example.test",
      }),
    /AUTH_TRUSTED_ORIGINS entries must use HTTPS in production/u,
  );
});

test("auth proxy allowlist is parsed explicitly", () => {
  const config = readAppAuthConfig({
    ...validEnvironment,
    AUTH_TRUSTED_PROXIES: "127.0.0.1, 10.0.0.0/8",
  });
  assert.deepEqual(config.trustedProxies, ["127.0.0.1", "10.0.0.0/8"]);
});

test("versioned Better Auth secrets preserve the current first key for rotation", () => {
  const config = readAppAuthConfig({
    ...validEnvironment,
    BETTER_AUTH_SECRETS:
      "2:new-secret-with-more-than-thirty-two-characters,1:old-secret-with-more-than-thirty-two-characters",
  });
  assert.deepEqual(
    config.secrets?.map(({ version }) => version),
    [2, 1],
  );
  assert.throws(
    () =>
      readAppAuthConfig({
        ...validEnvironment,
        BETTER_AUTH_SECRETS: "2:short",
      }),
    /valid versioned secrets/u,
  );
});

test("Better Auth session uses an 8-hour absolute lifetime with no refresh, 60-minute idle, and native disable disabled", async () => {
  assert.equal(SESSION_IDLE_SECONDS, 60 * 60);
  assert.equal(SESSION_ABSOLUTE_SECONDS, 8 * 60 * 60);
  const config = readAppAuthConfig(validEnvironment);
  const { auth, pool } = createAppAuth(config);
  try {
    const session = auth.options.session as {
      expiresIn?: number;
      disableSessionRefresh?: boolean;
    };
    assert.equal(session.expiresIn, 8 * 60 * 60);
    assert.equal(session.disableSessionRefresh, true);
  } finally {
    await pool.end();
  }
  const source = await import("node:fs/promises").then((fs) =>
    fs.readFile(new URL("./better-auth.ts", import.meta.url), "utf8"),
  );
  assert.match(source, /"\/two-factor\/disable"/u);
});
