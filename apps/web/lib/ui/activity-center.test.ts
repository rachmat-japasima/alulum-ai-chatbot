import assert from "node:assert/strict";
import { test } from "node:test";
import {
  activeRunRows,
  activityAccess,
  badgeText,
  deriveActivityView,
  deriveAttentionCount,
  formatClock,
  monitoringRunningTiles,
  monitoringRunningTotal,
  relativeTime,
  triggerLabel,
  type ActivityOutcomes,
  type AdminConversationPage,
  type SourceOutcome,
} from "../../components/activity-center/activity-data.ts";
import type {
  AdminConversationSummary,
  MonitoringSnapshot,
} from "../../lib/api/admin.ts";
import type { KnowledgeDocumentPage } from "../../lib/api/knowledge.ts";

const NOW = Date.parse("2026-12-31T07:05:00.000Z");

function snapshot(overrides: {
  queued?: number;
  running?: number;
  inboundQueued?: number;
  inboundLeased?: number;
  inboundDead?: number;
  outboxPending?: number;
  outboxProcessing?: number;
  outboxDead?: number;
  attention?: number;
} = {}): MonitoringSnapshot {
  return {
    components: {
      agent_runs: {
        queued: overrides.queued ?? 0,
        running: overrides.running ?? 0,
      },
      queues: {
        inbound: {
          counts: {
            queued: overrides.inboundQueued ?? 0,
            leased: overrides.inboundLeased ?? 0,
            dead_lettered: overrides.inboundDead ?? 0,
          },
        },
        outbox: {
          counts: {
            pending: overrides.outboxPending ?? 0,
            processing: overrides.outboxProcessing ?? 0,
            dead_lettered: overrides.outboxDead ?? 0,
          },
        },
      },
      knowledge_attention: {
        attention_count: overrides.attention ?? 0,
      },
    },
  } as unknown as MonitoringSnapshot;
}

function document(id: string, overrides: Record<string, unknown> = {}) {
  return {
    id,
    title: `Dokumen ${id}`,
    status: "published",
    has_published_version: true,
    updated_at: "2026-12-31T05:05:00.000Z",
    latest_version_status: "failed",
    latest_review_decision: null,
    ...overrides,
  };
}

function knowledgePage(
  documents: ReturnType<typeof document>[],
  total = documents.length,
): KnowledgeDocumentPage {
  return {
    documents,
    pagination: { limit: 5, offset: 0, total },
  } as unknown as KnowledgeDocumentPage;
}

function conversation(
  id: string,
  overrides: Record<string, unknown> = {},
): AdminConversationSummary {
  return {
    id,
    title: `Percakapan ${id}`,
    handling_mode: "human",
    assignee: null,
    active_run: null,
    ...overrides,
  } as unknown as AdminConversationSummary;
}

function conversationPage(
  items: AdminConversationSummary[],
  total = items.length,
): AdminConversationPage {
  return { items, pagination: { limit: 5, offset: 0, total } };
}

const ok = <T,>(value: T): SourceOutcome<T> => ({ status: "ok", value });
const skipped: SourceOutcome<never> = { status: "skipped" };

function outcomes(input: Partial<ActivityOutcomes> = {}): ActivityOutcomes {
  return {
    monitoring: input.monitoring ?? skipped,
    knowledge: input.knowledge ?? skipped,
    humanConversations: input.humanConversations ?? skipped,
    activeConversations: input.activeConversations ?? skipped,
  };
}

test("activityAccess maps the three trigger permissions and hides basic staff", () => {
  assert.equal(activityAccess([]).any, false);
  assert.equal(activityAccess(["conversations.read"]).any, false);
  assert.equal(activityAccess(["knowledge.review"]).any, false);

  const monitoring = activityAccess(["monitoring.read"]);
  assert.deepEqual(monitoring, {
    monitoring: true,
    knowledge: false,
    adminConversations: false,
    review: false,
    any: true,
  });
  const knowledge = activityAccess(["knowledge.read", "knowledge.review"]);
  assert.equal(knowledge.knowledge, true);
  assert.equal(knowledge.review, true);
  assert.equal(knowledge.any, true);
  const admin = activityAccess(["conversations.admin_read"]);
  assert.equal(admin.adminConversations, true);
  assert.equal(admin.any, true);
  const combo = activityAccess([
    "monitoring.read",
    "knowledge.read",
    "conversations.admin_read",
  ]);
  assert.equal(combo.any, true);
  assert.equal(combo.monitoring && combo.knowledge && combo.adminConversations, true);
});

test("attention count uses one knowledge source and adds human conversations", () => {
  const knowledgeOnly = deriveAttentionCount(
    ["knowledge.read"],
    outcomes({
      knowledge: ok(knowledgePage([], 4)),
      monitoring: ok(snapshot({ attention: 9 })),
    }),
  );
  assert.equal(knowledgeOnly, 4);

  const monitoringOnly = deriveAttentionCount(
    ["monitoring.read"],
    outcomes({
      monitoring: ok(snapshot({ attention: 5 })),
      knowledge: ok(knowledgePage([], 8)),
    }),
  );
  assert.equal(monitoringOnly, 5);

  const adminOnly = deriveAttentionCount(
    ["conversations.admin_read"],
    outcomes({
      monitoring: ok(snapshot({ attention: 9 })),
      knowledge: ok(knowledgePage([], 8)),
      humanConversations: ok(conversationPage([], 3)),
    }),
  );
  assert.equal(adminOnly, 3);

  const bothKnowledgeSources = deriveAttentionCount(
    ["monitoring.read", "knowledge.read"],
    outcomes({
      monitoring: ok(snapshot({ attention: 5 })),
      knowledge: ok(knowledgePage([], 4)),
    }),
  );
  assert.equal(bothKnowledgeSources, 4, "never add snapshot and job totals");

  const allThree = deriveAttentionCount(
    ["monitoring.read", "knowledge.read", "conversations.admin_read"],
    outcomes({
      monitoring: ok(snapshot({ attention: 5 })),
      knowledge: ok(knowledgePage([], 4)),
      humanConversations: ok(conversationPage([], 3)),
    }),
  );
  assert.equal(allThree, 7);

  const fallback = deriveAttentionCount(
    ["monitoring.read", "knowledge.read"],
    outcomes({
      monitoring: ok(snapshot({ attention: 5 })),
      knowledge: { status: "error", error: new Error("down") },
    }),
  );
  assert.equal(fallback, 5);

  const unauthorizedFallback = deriveAttentionCount(
    ["monitoring.read", "knowledge.read"],
    outcomes({
      monitoring: ok(snapshot({ attention: 5 })),
      knowledge: { status: "unauthorized" },
    }),
  );
  assert.equal(unauthorizedFallback, 0);

  const humanFailure = deriveAttentionCount(
    ["conversations.admin_read"],
    outcomes({
      humanConversations: { status: "error", error: new Error("down") },
    }),
  );
  assert.equal(humanFailure, 0);
});

test("badge caps at 9+ and hides at zero", () => {
  assert.equal(badgeText(0), null);
  assert.equal(badgeText(-2), null);
  assert.equal(badgeText(1), "1");
  assert.equal(badgeText(9), "9");
  assert.equal(badgeText(10), "9+");
  assert.equal(badgeText(42), "9+");
  assert.equal(triggerLabel(0), "Pusat Aktivitas");
  assert.equal(triggerLabel(3), "Pusat Aktivitas, 3 perlu tindakan");
  assert.equal(triggerLabel(12), "Pusat Aktivitas, 12 perlu tindakan");
});

test("running tiles keep zero values and show dead letter only above zero", () => {
  const zero = snapshot();
  const zeroTiles = monitoringRunningTiles(zero);
  assert.deepEqual(
    zeroTiles.map((tile) => [tile.label, tile.value]),
    [
      ["Agen AI", "Antrean 0 · Berjalan 0"],
      ["Pesan masuk", "Antrean 0 · Dikerjakan 0"],
      ["Pesan keluar", "Menunggu 0 · Diproses 0"],
    ],
  );
  assert.equal(monitoringRunningTotal(zero), 0);

  const active = snapshot({
    queued: 1,
    running: 2,
    inboundQueued: 0,
    inboundLeased: 1,
    outboxPending: 3,
    outboxProcessing: 1,
    inboundDead: 1,
    outboxDead: 1,
    attention: 6,
  });
  const tiles = monitoringRunningTiles(active);
  assert.deepEqual(
    tiles.map((tile) => [tile.label, tile.value]),
    [
      ["Agen AI", "Antrean 1 · Berjalan 2"],
      ["Pesan masuk", "Antrean 0 · Dikerjakan 1"],
      ["Pesan keluar", "Menunggu 3 · Diproses 1"],
      ["Dead letter", "2"],
    ],
  );
  assert.equal(monitoringRunningTotal(active), 10);
});

test("relative time and clock use Indonesian copy and Jakarta time", () => {
  assert.equal(relativeTime("2026-12-31T05:05:00.000Z", NOW), "2 jam lalu");
  assert.equal(relativeTime("2026-12-31T07:04:30.000Z", NOW), "30 detik lalu");
  assert.equal(relativeTime("2026-12-31T06:55:00.000Z", NOW), "10 menit lalu");
  assert.equal(relativeTime("2026-12-29T07:05:00.000Z", NOW), "2 hari lalu");
  assert.equal(relativeTime("tidak-valid", NOW), "");
  assert.equal(formatClock(new Date("2026-12-31T07:05:00.000Z")), "14.05");
});

test("active run rows keep only conversations with a real active run", () => {
  const rows = activeRunRows([
    conversation("c1", {
      active_run: { id: "r1", status: "queued" },
      assignee: { id: "u1", display_name: "ANDI" },
    }),
    conversation("c2"),
    conversation("c3", { active_run: { id: "r3", status: "running" } }),
  ]);
  assert.deepEqual(
    rows.map((row) => [row.id, row.badge, row.assignee, row.href]),
    [
      ["c1", "Agen menunggu", "ANDI", "/admin/conversations/c1"],
      ["c3", "Agen berjalan", "Belum ditugaskan", "/admin/conversations/c3"],
    ],
  );
});

test("attention rows cap at five and expose real per-source totals", () => {
  const knowledgeDocs = [
    document("k1"),
    document("k2", { latest_version_status: "pending_review" }),
    document("k3", { latest_version_status: "archived" }),
    document("k4", { latest_version_status: "failed" }),
    document("k5"),
  ];
  const humanItems = [
    conversation("h1", { assignee: { id: "u1", display_name: "Siti" } }),
    conversation("h2"),
    conversation("h3"),
  ];
  const view = deriveActivityView(
    ["monitoring.read", "knowledge.read", "conversations.admin_read"],
    outcomes({
      monitoring: ok(
        snapshot({
          queued: 1,
          running: 2,
          inboundLeased: 1,
          outboxPending: 3,
          outboxProcessing: 1,
          inboundDead: 1,
          outboxDead: 1,
          attention: 99,
        }),
      ),
      knowledge: ok(knowledgePage(knowledgeDocs, 7)),
      humanConversations: ok(conversationPage(humanItems, 4)),
      activeConversations: ok(
        conversationPage([
          conversation("a1", { active_run: { id: "r1", status: "running" } }),
          conversation("a2"),
        ]),
      ),
    }),
    NOW,
  );

  assert.equal(view.unauthorized, false);
  assert.equal(view.panelEmpty, false);
  assert.equal(view.showAttention, true);
  assert.equal(view.showRunning, true);
  assert.equal(view.attentionCount, 11, "7 knowledge + 4 human; snapshot 99 ignored");
  assert.equal(view.attentionRows.length, 5, "max five rows total");
  assert.deepEqual(
    view.attentionRows.map((row) => row.id),
    ["k1", "k2", "k4", "k5", "h1"],
  );
  assert.equal(view.attentionRows.some((row) => row.id === "k3"), false, "archived excluded");
  const knowledgeRow = view.attentionRows[0];
  assert.ok(knowledgeRow.kind === "knowledge");
  assert.equal(knowledgeRow.label, "Versi baru Gagal");
  assert.equal(knowledgeRow.time, "2 jam lalu");
  assert.equal(knowledgeRow.href, "/knowledge/k1");
  const conversationRow = view.attentionRows[4];
  assert.ok(conversationRow.kind === "conversation");
  assert.equal(conversationRow.assignee, "Siti");
  assert.equal(conversationRow.href, "/admin/conversations/h1");
  assert.deepEqual(view.attentionLinks, {
    knowledge: 7,
    conversations: 4,
    monitoring: null,
  });
  assert.equal(view.monitoringRunning, true);
  assert.equal(view.monitoringTiles.length, 4);
  assert.equal(view.activeUsed, true);
  assert.deepEqual(
    view.activeRows.map((row) => [row.id, row.badge]),
    [["a1", "Agen berjalan"]],
  );
  assert.equal(view.runningEmpty, false);
});

test("reviewers link pending review knowledge to the review queue only", () => {
  const docs = [
    document("k1", { latest_version_status: "pending_review" }),
    document("k2", { latest_version_status: "failed" }),
  ];
  const reviewer = deriveActivityView(
    ["knowledge.read", "knowledge.review"],
    outcomes({ knowledge: ok(knowledgePage(docs, 2)) }),
    NOW,
  );
  assert.deepEqual(
    reviewer.attentionRows.map((row) => row.href),
    ["/knowledge/review", "/knowledge/k2"],
  );
  const reader = deriveActivityView(
    ["knowledge.read"],
    outcomes({ knowledge: ok(knowledgePage(docs, 2)) }),
    NOW,
  );
  assert.deepEqual(
    reader.attentionRows.map((row) => row.href),
    ["/knowledge/k1", "/knowledge/k2"],
  );
  assert.equal(reader.attentionLinks.knowledge, null, "no link when all shown");
});

test("monitoring-only attention links to Pemantauan with the snapshot count", () => {
  const view = deriveActivityView(
    ["monitoring.read"],
    outcomes({ monitoring: ok(snapshot({ attention: 3, queued: 0 })) }),
    NOW,
  );
  assert.equal(view.attentionCount, 3);
  assert.equal(view.showAttention, true);
  assert.equal(view.attentionRows.length, 0);
  assert.deepEqual(view.attentionLinks, {
    knowledge: null,
    conversations: null,
    monitoring: 3,
  });
  assert.equal(view.showRunning, true);
  assert.equal(view.runningEmpty, true);
  assert.equal(view.panelEmpty, false);
});

test("empty, unauthorized, section errors, and forbidden sources", () => {
  const empty = deriveActivityView(
    ["monitoring.read", "knowledge.read", "conversations.admin_read"],
    outcomes({
      monitoring: ok(snapshot()),
      knowledge: ok(knowledgePage([])),
      humanConversations: ok(conversationPage([])),
      activeConversations: ok(conversationPage([])),
    }),
    NOW,
  );
  assert.equal(empty.attentionCount, 0);
  assert.equal(empty.showAttention, false);
  assert.equal(empty.panelEmpty, true);
  assert.equal(empty.runningEmpty, true);

  const unauthorized = deriveActivityView(
    ["knowledge.read"],
    outcomes({ knowledge: { status: "unauthorized" } }),
    NOW,
  );
  assert.equal(unauthorized.unauthorized, true);
  assert.equal(unauthorized.showAttention, false);
  assert.equal(unauthorized.showRunning, false);
  assert.equal(unauthorized.panelEmpty, false);

  const partial = deriveActivityView(
    ["monitoring.read", "knowledge.read"],
    outcomes({
      monitoring: { status: "error", error: new Error("down") },
      knowledge: ok(knowledgePage([document("k1")], 1)),
    }),
    NOW,
  );
  assert.equal(partial.knowledgeError, false);
  assert.equal(partial.monitoringError, true);
  assert.equal(partial.showAttention, true);
  assert.equal(partial.showRunning, true);
  assert.equal(partial.runningEmpty, false);
  assert.equal(partial.panelEmpty, false);

  const forbidden = deriveActivityView(
    ["monitoring.read", "knowledge.read"],
    outcomes({
      monitoring: { status: "forbidden" },
      knowledge: ok(knowledgePage([document("k1")], 1)),
    }),
    NOW,
  );
  assert.equal(forbidden.monitoringError, false);
  assert.equal(forbidden.showRunning, false, "403 monitoring section omitted");
  assert.equal(forbidden.showAttention, true);
  assert.equal(forbidden.attentionCount, 1);

  const attentionError = deriveActivityView(
    ["knowledge.read"],
    outcomes({ knowledge: { status: "error", error: new Error("down") } }),
    NOW,
  );
  assert.equal(attentionError.knowledgeError, true);
  assert.equal(attentionError.showAttention, true);
  assert.equal(attentionError.panelEmpty, false);
});
