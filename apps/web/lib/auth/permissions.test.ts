import { test } from "node:test";
import assert from "node:assert/strict";
import { can } from "./permissions.ts";
import { navigation, visibleNavigation } from "../navigation.ts";
import { PERMISSIONS, type Session } from "./types.ts";

test("can() grants only permissions present in the session", () => {
  const session: Pick<Session, "permissions"> = {
    permissions: ["conversations.read"],
  };

  assert.equal(can(session, "conversations.read"), true);
  assert.equal(can(session, "settings.manage"), false);
});

test("visibleNavigation() hides permission-gated items", () => {
  const items = visibleNavigation(["knowledge.review"]);

  assert.deepEqual(
    items.map((item) => item.href),
    ["/dashboard", "/knowledge/review"],
  );
});

test("visibleNavigation() shows every item for a fully privileged session", () => {
  const items = visibleNavigation(PERMISSIONS);

  assert.equal(items.length, navigation.length);
  assert.equal(items.filter((item) => item.permission === null).length, 1);
});
