import assert from "node:assert/strict";
import { test } from "node:test";
import { isAllowedBFFRoute, isTrustedBFFMutation } from "./policy.ts";

const unit = "11111111-1111-4111-8111-111111111111";

test("BFF route allowlist rejects internal and malformed paths", () => {
  assert.equal(isAllowedBFFRoute("GET", "/api/v1/auth/me"), true);
  assert.equal(
    isAllowedBFFRoute("GET", `/api/v1/conversations/${unit}/messages`),
    true,
  );
  assert.equal(isAllowedBFFRoute("DELETE", "/api/v1/conversations"), false);
  assert.equal(isAllowedBFFRoute("GET", "/internal/v1/runs/id"), false);
  assert.equal(
    isAllowedBFFRoute("GET", "/api/v1/conversations/not-a-uuid/messages"),
    false,
  );
});

test("BFF mutation requires exact same-origin browser metadata", () => {
  const previous = process.env.BETTER_AUTH_URL;
  process.env.BETTER_AUTH_URL = "https://app.example.test";
  try {
    const trusted = new Request("https://app.example.test/api/v1/conversations", {
      method: "POST",
      headers: {
        origin: "https://app.example.test",
        "sec-fetch-site": "same-origin",
      },
    });
    const crossSite = new Request("https://app.example.test/api/v1/conversations", {
      method: "POST",
      headers: {
        origin: "https://evil.example.test",
        "sec-fetch-site": "cross-site",
      },
    });
    const missingMetadata = new Request(
      "https://app.example.test/api/v1/conversations",
      { method: "POST" },
    );
    assert.equal(isTrustedBFFMutation(trusted), true);
    assert.equal(isTrustedBFFMutation(crossSite), false);
    assert.equal(isTrustedBFFMutation(missingMetadata), false);
  } finally {
    if (previous === undefined) delete process.env.BETTER_AUTH_URL;
    else process.env.BETTER_AUTH_URL = previous;
  }
});
