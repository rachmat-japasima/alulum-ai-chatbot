import { test } from "node:test";
import assert from "node:assert/strict";
import {
  SESSION_TTL_MS,
  devAuthEnabled,
  devSession,
  parseSessionCookie,
} from "./session-cookie.ts";
import { PERMISSIONS } from "./types.ts";

const NOW = Date.UTC(2026, 11, 3, 4, 0, 0);

function options(developmentEnabled: boolean, now = NOW) {
  return {
    devAuthEnabled: developmentEnabled,
    allowedPermissions: PERMISSIONS,
    now,
  };
}

function encode(value: unknown): string {
  return encodeURIComponent(JSON.stringify(value));
}

function forgedCookie(overrides: Record<string, unknown> = {}) {
  return {
    user: { id: "forged-user", name: "Forged Admin", email: "forged@example.test" },
    permissions: [...PERMISSIONS],
    dev: true,
    expiresAt: NOW + SESSION_TTL_MS,
    ...overrides,
  };
}

test("development session is accepted when dev auth is enabled", () => {
  const session = devSession("dev@alulum.local", PERMISSIONS, NOW);

  const parsed = parseSessionCookie(encode(session), options(true));

  assert.ok(parsed);
  assert.equal(parsed.user.email, "dev@alulum.local");
  assert.equal(parsed.dev, true);
  assert.equal(parsed.expiresAt, NOW + SESSION_TTL_MS);
});

test("development session is rejected when dev auth is disabled", () => {
  const session = devSession("dev@alulum.local", PERMISSIONS, NOW);

  assert.equal(parseSessionCookie(encode(session), options(false)), null);
});

test("production disables dev auth regardless of ALULUM_DEV_AUTH", () => {
  assert.equal(
    devAuthEnabled({ NODE_ENV: "production", ALULUM_DEV_AUTH: "true" }),
    false,
  );
  assert.equal(devAuthEnabled({ NODE_ENV: "development" }), false);
  assert.equal(
    devAuthEnabled({ NODE_ENV: "development", ALULUM_DEV_AUTH: "true" }),
    true,
  );
  assert.equal(
    devAuthEnabled({ NODE_ENV: "development", ALULUM_DEV_AUTH: "false" }),
    false,
  );
});

test("forged unsigned cookie is rejected in production", () => {
  const productionEnabled = devAuthEnabled({
    NODE_ENV: "production",
    ALULUM_DEV_AUTH: "true",
  });

  const resolved = parseSessionCookie(encode(forgedCookie()), {
    ...options(productionEnabled),
  });

  assert.equal(resolved, null);
});

test("production guard cannot render a forged identity", () => {
  const productionEnabled = devAuthEnabled({ NODE_ENV: "production" });
  const resolved = parseSessionCookie(encode(forgedCookie()), {
    ...options(productionEnabled),
  });

  // requireSession() redirects to /login whenever this resolves to null.
  assert.equal(resolved, null);
});

test("invalid, expired, and malformed sessions fail safely", () => {
  assert.equal(parseSessionCookie(undefined, options(true)), null);
  assert.equal(parseSessionCookie("not-json", options(true)), null);
  assert.equal(
    parseSessionCookie(encode(forgedCookie({ expiresAt: NOW - 1 })), options(true)),
    null,
  );
  assert.equal(
    parseSessionCookie(encode(forgedCookie({ expiresAt: undefined })), options(true)),
    null,
  );
  assert.equal(
    parseSessionCookie(encode(forgedCookie({ dev: false })), options(true)),
    null,
  );
  assert.equal(
    parseSessionCookie(encode(forgedCookie({ permissions: "all" })), options(true)),
    null,
  );
  assert.equal(
    parseSessionCookie(
      encode(forgedCookie({ user: { id: "", name: "x", email: "x@y.z" } })),
      options(true),
    ),
    null,
  );
});

test("unknown permission claims are dropped from an unsigned cookie", () => {
  const parsed = parseSessionCookie(
    encode(
      forgedCookie({
        permissions: ["conversations.read", "system.superuser", "users.manage"],
      }),
    ),
    options(true),
  );

  assert.ok(parsed);
  assert.deepEqual(parsed.permissions, ["conversations.read", "users.manage"]);
});
