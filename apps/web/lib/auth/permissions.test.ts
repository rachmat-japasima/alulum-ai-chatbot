import { test } from "node:test";
import assert from "node:assert/strict";
import { can, canAdministerUsers, hasSystemScopedPermission } from "./permissions.ts";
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

test("visibleNavigation() fails closed for system-scoped items without roles", () => {
  const items = visibleNavigation(PERMISSIONS);
  assert.equal(items.some((item) => item.href === "/users"), false);
});

test("visibleNavigation() uses the admin Percakapan entry for privileged sessions", () => {
  const items = visibleNavigation(PERMISSIONS, [
    { scope_type: "system", permissions: ["users.read"] },
  ]);

  assert.equal(items.length, navigation.length - 1);
  assert.equal(items.filter((item) => item.permission === null).length, 1);
  assert.equal(
    items.find((item) => item.href === "/admin/conversations")?.label,
    "Percakapan",
  );
  assert.equal(
    items.some((item) => item.href === "/conversations"),
    false,
  );
});

test("owner-only readers keep Percakapan pointing to /conversations", () => {
  const items = visibleNavigation(["conversations.read"]);
  assert.equal(items.find((item) => item.label === "Percakapan")?.href, "/conversations");
});


test("system-scoped users gating hides Pengguna & Peran from unit-scoped administrators", () => {
  const unitAdmin = {
    permissions: ["users.read" as const],
    roles: [
      {
        role_key: "administrator",
        scope_type: "unit",
        education_unit_ids: ["21000000-0000-4000-8000-000000000001"],
        permissions: ["users.read" as const],
      },
    ],
  };
  assert.equal(hasSystemScopedPermission(unitAdmin, "users.read"), false);
  assert.equal(canAdministerUsers(unitAdmin), false);
  assert.equal(
    visibleNavigation(unitAdmin.permissions, unitAdmin.roles).some(
      (item) => item.href === "/users",
    ),
    false,
  );

  const systemSuperAdmin = {
    permissions: ["users.read" as const],
    roles: [
      {
        role_key: "super_admin",
        scope_type: "system",
        permissions: ["users.read" as const],
      },
    ],
  };
  assert.equal(canAdministerUsers(systemSuperAdmin), true);
  assert.equal(
    visibleNavigation(systemSuperAdmin.permissions, systemSuperAdmin.roles).some(
      (item) => item.href === "/users",
    ),
    true,
  );
});
