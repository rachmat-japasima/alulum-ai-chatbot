import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import {
  parseAccessCatalogBody,
  parseAdminAssignmentBody,
  parseAdminAssigneesBody,
  parseAdminConversationDetailBody,
  parseAdminConversationPageBody,
  parseAdminMessagePageBody,
  parseAdminUserDetailBody,
  parseAdminUserPageBody,
  parseAuditEventPageBody,
  parseMonitoringSnapshotBody,
  messageLoadWindow,
  resolveInitialUnitId,
  resolveReplyKey,
  safeMetadataEntries,
} from "./admin.ts";
import { parseConversationDetail } from "./conversations.ts";

function fixture(name: string): unknown {
  const url = new URL(`../../../../packages/contracts/mocks/admin-mvp/${name}`, import.meta.url);
  return JSON.parse(readFileSync(url, "utf8")) as unknown;
}

test("admin conversation list/detail parsers preserve mode, assignee, and unresolved state", () => {
  const page = parseAdminConversationPageBody(fixture("admin-conversations-list.json"));
  assert.equal(page.items.length, 3);
  assert.equal(page.items[1]?.handling_mode, "human");
  assert.equal(page.items[1]?.assigned_user_id, "20000000-0000-4000-8000-000000000001");
  assert.equal(page.items[2]?.unit_state, "unresolved");
  assert.equal(page.items[2]?.education_unit_id, null);

  const detail = parseAdminConversationDetailBody(fixture("admin-conversation-detail.json"));
  assert.equal(detail.contact?.id, "26000000-0000-4000-8000-000000000001");
  assert.equal(detail.owner?.email, "owner@example.test");
  assert.equal(detail.latest_run?.status, "completed");
});

test("admin message parser keeps sender identity and nullable delivery", () => {
  const page = parseAdminMessagePageBody(fixture("admin-conversation-messages.json"));
  assert.equal(page.items.length, 3);
  const admin = page.items[2];
  assert.equal(admin?.sender_type, "admin");
  assert.equal(admin?.sender_user?.display_name, "Staff Unit A");
  assert.equal(admin?.delivery?.status, "queued");
  assert.equal(page.items[0]?.delivery, null);
});

test("admin users, catalog, and audit parsers map real assignments and safe metadata", () => {
  const users = parseAdminUserPageBody(fixture("admin-users.json"));
  assert.equal(users.items.length, 2);
  assert.equal(users.items[0]?.assignments[0]?.role_key, "authorized_staff");
  assert.equal(users.items[0]?.assignments[0]?.scope_type, "unit");

  const catalog = parseAccessCatalogBody(fixture("access-catalog.json"));
  assert.equal(catalog.roles.some((role) => role.key === "super_admin"), true);
  assert.equal(catalog.permissions.some((permission) => permission.key === "conversations.admin_read"), true);

  const audit = parseAuditEventPageBody(fixture("audit-events.json"));
  assert.equal(audit.items[0]?.id, "101");
  assert.equal(typeof audit.items[0]?.id, "string");
  const entries = safeMetadataEntries(audit.items[0]?.metadata);
  assert.equal(entries.some(([key]) => key === "secret_token"), false);
  assert.equal(entries.some(([key]) => key === "conversation_id"), true);
});

test("admin user detail parser includes effective permissions", () => {
  const body = fixture("admin-users.json") as { data: Array<Record<string, unknown>> };
  const detail = parseAdminUserDetailBody({
    data: { ...(body.data[0] ?? {}), effective_permissions: ["users.read"] },
  });
  assert.deepEqual(detail.effective_permissions, ["users.read"]);
});

test("monitoring parser accepts healthy and partial snapshots and keeps embedding OFF", () => {
  const healthy = parseMonitoringSnapshotBody(fixture("monitoring-snapshot.json"));
  assert.equal(healthy.status, "ok");
  assert.equal(healthy.components.embedding.mode, "fts_only");
  assert.equal(healthy.components.queues.inbound.counts.dead_lettered, 0);
  assert.equal(healthy.components.queues.inbound.oldest_dead_letter_age_seconds, null);
  assert.equal(healthy.components.queues.outbox.counts.dead_lettered, 0);
  assert.equal(healthy.components.queues.outbox.oldest_dead_letter_age_seconds, null);
  const partial = parseMonitoringSnapshotBody(fixture("monitoring-partial.json"));
  assert.equal(partial.status, "partial");
  assert.equal(partial.components.redis.status, "unavailable");
  assert.equal(partial.components.queues.inbound.error_code, "QUEUE_AGGREGATE_FAILED");
  assert.equal(partial.components.queues.inbound.counts.dead_lettered, 0);
  assert.equal(partial.components.queues.inbound.oldest_dead_letter_age_seconds, null);
  assert.equal(partial.components.queues.outbox.counts.dead_lettered, 0);
  assert.equal(partial.components.queues.outbox.oldest_dead_letter_age_seconds, null);
  assert.equal(partial.components.provider.error_code, "PROVIDER_STATUS_UNAVAILABLE");
});

test("monitoring parser rejects missing or malformed dead-letter fields", () => {
  const missingCount = fixture("monitoring-snapshot.json") as {
    data: { components: { queues: { inbound: { counts: Record<string, unknown> } } } };
  };
  delete missingCount.data.components.queues.inbound.counts.dead_lettered;
  assert.throws(() => parseMonitoringSnapshotBody(missingCount));

  const missingAge = fixture("monitoring-snapshot.json") as {
    data: { components: { queues: { outbox: Record<string, unknown> } } };
  };
  delete missingAge.data.components.queues.outbox.oldest_dead_letter_age_seconds;
  assert.throws(() => parseMonitoringSnapshotBody(missingAge));

  const malformedAge = fixture("monitoring-partial.json") as {
    data: { components: { queues: { inbound: Record<string, unknown> } } };
  };
  malformedAge.data.components.queues.inbound.oldest_dead_letter_age_seconds = "bad";
  assert.throws(() => parseMonitoringSnapshotBody(malformedAge));
});

test("owner conversation parser retains additive handling fields", () => {
  const fixtureBody = fixture("owner-human-mode.json") as { conversation: unknown };
  const conversation = parseConversationDetail({ data: fixtureBody.conversation });
  assert.equal(conversation.handling_mode, "human");
  assert.equal(conversation.assigned_user_id, "20000000-0000-4000-8000-000000000001");
  assert.equal(conversation.handling_revision, 3);
});

test("monitoring parser rejects missing components", () => {
  assert.throws(() =>
    parseMonitoringSnapshotBody({
      data: { generated_at: "2026-12-23T08:00:00Z", duration_ms: 1, status: "ok", components: {} },
    }),
  );
});


test("admin assignee parser handles staff list, empty list, and rejects error envelope", () => {
  const list = parseAdminAssigneesBody(fixture("admin-assignees.json"));
  assert.equal(list.length, 2);
  assert.deepEqual(list[0], { id: "20000000-0000-4000-8000-000000000001", display_name: "Staff Unit A" });
  assert.deepEqual(parseAdminAssigneesBody(fixture("admin-assignees-empty.json")), []);
  assert.throws(() => parseAdminAssigneesBody(fixture("admin-assignees-error.json")));
});


test("admin assignment parser normalizes Anvil null education_unit_ids on empty scope", () => {
  const assignment = parseAdminAssignmentBody(fixture("admin-assignment-null-units.json"));
  assert.deepEqual(assignment.education_unit_ids, []);
  assert.equal(assignment.scope_type, "system");
});


test("monitoring parser rejects nested component drift", () => {
  const malformed = fixture("monitoring-partial.json") as {
    data: { components: { redis: Record<string, unknown> } };
  };
  delete malformed.data.components.redis.checked_at;
  assert.throws(() => parseMonitoringSnapshotBody(malformed));
});

test("reply key reuses the same key for identical trimmed text and rotates on change", () => {
  const first = resolveReplyKey(null, "  Halo staf  ", () => "key-1");
  assert.deepEqual(first, { key: "key-1", text: "Halo staf" });
  assert.equal(resolveReplyKey(first, "Halo staf", () => "key-2"), first);
  const changed = resolveReplyKey(first, "Halo staf!", () => "key-3");
  assert.deepEqual(changed, { key: "key-3", text: "Halo staf!" });
});

test("message load window keeps newest pages and reports truncation above 1000", () => {
  assert.deepEqual(messageLoadWindow(0), { start: 0, truncated: false });
  assert.deepEqual(messageLoadWindow(1000), { start: 0, truncated: false });
  assert.deepEqual(messageLoadWindow(1200), { start: 200, truncated: true });
});

test("unit dialog selection resolves preloaded units to a valid current selection", () => {
  const units = [{ id: "unit-1" }, { id: "unit-2" }];
  assert.equal(resolveInitialUnitId(units, ""), "unit-1");
  assert.equal(resolveInitialUnitId(units, "unit-2"), "unit-2");
  assert.equal(resolveInitialUnitId(units, "missing"), "unit-1");
  assert.equal(resolveInitialUnitId([], ""), "");
});
