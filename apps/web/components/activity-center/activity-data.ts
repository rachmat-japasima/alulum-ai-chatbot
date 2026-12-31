import {
  getMonitoringSnapshot,
  listAdminConversations,
  type AdminConversationSummary,
  type MonitoringSnapshot,
  type PageMeta,
} from "../../lib/api/admin.ts";
import {
  documentNeedsAttention,
  listDocuments,
  workflowAttentionLabel,
  type KnowledgeDocumentPage,
  type KnowledgeDocumentSummary,
} from "../../lib/api/knowledge.ts";

/** Browser-safe data loading for the Pusat Aktivitas navbar panel. */

export const ACTIVITY_PERMISSIONS = {
  monitoring: "monitoring.read",
  knowledge: "knowledge.read",
  adminConversations: "conversations.admin_read",
  review: "knowledge.review",
} as const;

export type ActivityAccess = {
  monitoring: boolean;
  knowledge: boolean;
  adminConversations: boolean;
  review: boolean;
  any: boolean;
};

export function activityAccess(permissions: readonly string[]): ActivityAccess {
  const granted = new Set(permissions);
  const monitoring = granted.has(ACTIVITY_PERMISSIONS.monitoring);
  const knowledge = granted.has(ACTIVITY_PERMISSIONS.knowledge);
  const adminConversations = granted.has(ACTIVITY_PERMISSIONS.adminConversations);
  return {
    monitoring,
    knowledge,
    adminConversations,
    review: granted.has(ACTIVITY_PERMISSIONS.review),
    any: monitoring || knowledge || adminConversations,
  };
}

export type SourceOutcome<T> =
  | { status: "ok"; value: T }
  | { status: "error"; error: unknown }
  | { status: "forbidden" }
  | { status: "unauthorized" }
  | { status: "skipped" };

export type AdminConversationPage = {
  items: AdminConversationSummary[];
  pagination: PageMeta;
};

export type BadgeOutcomes = {
  monitoring: SourceOutcome<MonitoringSnapshot>;
  knowledge: SourceOutcome<KnowledgeDocumentPage>;
  humanConversations: SourceOutcome<AdminConversationPage>;
};

export type ActivityOutcomes = BadgeOutcomes & {
  activeConversations: SourceOutcome<AdminConversationPage>;
};

export function errorStatus(error: unknown): number | null {
  if (typeof error === "object" && error !== null && "status" in error) {
    const status = (error as { status?: unknown }).status;
    return typeof status === "number" ? status : null;
  }
  return null;
}

export function classifySourceError(error: unknown): SourceOutcome<never> {
  const status = errorStatus(error);
  if (status === 401) return { status: "unauthorized" };
  if (status === 403) return { status: "forbidden" };
  return { status: "error", error };
}

const SKIPPED = Symbol("skipped");

async function settleJobs<T>(
  jobs: Array<Promise<T> | typeof SKIPPED>,
): Promise<SourceOutcome<T>[]> {
  const settled = await Promise.allSettled(
    jobs.map((job) => (job === SKIPPED ? Promise.resolve(SKIPPED) : job)),
  );
  return settled.map((result) => {
    if (result.status === "fulfilled") {
      return result.value === SKIPPED
        ? { status: "skipped" }
        : { status: "ok", value: result.value as T };
    }
    return classifySourceError(result.reason);
  });
}

export async function fetchBadgeOutcomes(
  permissions: readonly string[],
): Promise<BadgeOutcomes> {
  const access = activityAccess(permissions);
  const [monitoring, knowledge, humanConversations] = await settleJobs<unknown>([
    access.monitoring ? getMonitoringSnapshot() : SKIPPED,
    access.knowledge
      ? listDocuments({ limit: 1, offset: 0, jobAttention: true })
      : SKIPPED,
    access.adminConversations
      ? listAdminConversations({
          limit: 1,
          offset: 0,
          mode: "human",
          status: "active",
        })
      : SKIPPED,
  ]);
  return {
    monitoring: monitoring as SourceOutcome<MonitoringSnapshot>,
    knowledge: knowledge as SourceOutcome<KnowledgeDocumentPage>,
    humanConversations: humanConversations as SourceOutcome<AdminConversationPage>,
  };
}

export async function fetchActivityOutcomes(
  permissions: readonly string[],
): Promise<ActivityOutcomes> {
  const access = activityAccess(permissions);
  const [monitoring, knowledge, humanConversations, activeConversations] =
    await settleJobs<unknown>([
      access.monitoring ? getMonitoringSnapshot() : SKIPPED,
      access.knowledge
        ? listDocuments({ limit: 5, offset: 0, jobAttention: true })
        : SKIPPED,
      access.adminConversations
        ? listAdminConversations({
            limit: 5,
            offset: 0,
            mode: "human",
            status: "active",
          })
        : SKIPPED,
      access.adminConversations
        ? listAdminConversations({ limit: 5, offset: 0, status: "active" })
        : SKIPPED,
    ]);
  return {
    monitoring: monitoring as SourceOutcome<MonitoringSnapshot>,
    knowledge: knowledge as SourceOutcome<KnowledgeDocumentPage>,
    humanConversations: humanConversations as SourceOutcome<AdminConversationPage>,
    activeConversations: activeConversations as SourceOutcome<AdminConversationPage>,
  };
}

function snapshotAttentionCount(outcomes: BadgeOutcomes): number {
  return outcomes.monitoring.status === "ok"
    ? Math.max(0, outcomes.monitoring.value.components.knowledge_attention.attention_count)
    : 0;
}

/**
 * Attention count = one knowledge source + human-mode active conversations.
 * Knowledge comes from job_attention when `knowledge.read` is held, otherwise
 * from the monitoring snapshot; the two are never added together.
 */
export function deriveAttentionCount(
  permissions: readonly string[],
  outcomes: BadgeOutcomes,
): number {
  const access = activityAccess(permissions);
  let knowledge = 0;
  if (access.knowledge) {
    if (outcomes.knowledge.status === "ok") {
      knowledge = outcomes.knowledge.value.pagination.total;
    } else if (
      outcomes.monitoring.status === "ok" &&
      outcomes.knowledge.status !== "unauthorized"
    ) {
      knowledge = outcomes.monitoring.value.components.knowledge_attention.attention_count;
    }
  } else if (access.monitoring) {
    knowledge = snapshotAttentionCount(outcomes);
  }

  let human = 0;
  if (access.adminConversations && outcomes.humanConversations.status === "ok") {
    human = outcomes.humanConversations.value.pagination.total;
  }
  return Math.max(0, knowledge) + Math.max(0, human);
}

export function badgeText(count: number): string | null {
  if (count <= 0) return null;
  return count > 9 ? "9+" : String(count);
}

export function triggerLabel(count: number): string {
  return count > 0 ? `Pusat Aktivitas, ${count} perlu tindakan` : "Pusat Aktivitas";
}

const clockFormatter = new Intl.DateTimeFormat("id-ID", {
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
  timeZone: "Asia/Jakarta",
});

export function formatClock(date: Date): string {
  return clockFormatter.format(date).replace(":", ".");
}

export function relativeTime(iso: string, now: number = Date.now()): string {
  const time = new Date(iso).getTime();
  if (Number.isNaN(time)) return "";
  const seconds = Math.max(0, Math.floor((now - time) / 1000));
  if (seconds < 60) return `${seconds} detik lalu`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} menit lalu`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} jam lalu`;
  return `${Math.floor(hours / 24)} hari lalu`;
}

export type RunningTile = {
  key: "agent" | "inbound" | "outbox" | "dead";
  label: string;
  value: string;
};

export function monitoringRunningTiles(
  snapshot: MonitoringSnapshot,
): RunningTile[] {
  const { agent_runs, queues } = snapshot.components;
  const tiles: RunningTile[] = [
    {
      key: "agent",
      label: "Agen AI",
      value: `Antrean ${agent_runs.queued} · Berjalan ${agent_runs.running}`,
    },
    {
      key: "inbound",
      label: "Pesan masuk",
      value: `Antrean ${queues.inbound.counts.queued} · Dikerjakan ${queues.inbound.counts.leased}`,
    },
    {
      key: "outbox",
      label: "Pesan keluar",
      value: `Menunggu ${queues.outbox.counts.pending} · Diproses ${queues.outbox.counts.processing}`,
    },
  ];
  const deadLetter =
    queues.inbound.counts.dead_lettered + queues.outbox.counts.dead_lettered;
  if (deadLetter > 0) {
    tiles.push({ key: "dead", label: "Dead letter", value: String(deadLetter) });
  }
  return tiles;
}

export function monitoringRunningTotal(snapshot: MonitoringSnapshot): number {
  const { agent_runs, queues } = snapshot.components;
  return (
    agent_runs.queued +
    agent_runs.running +
    queues.inbound.counts.queued +
    queues.inbound.counts.leased +
    queues.inbound.counts.dead_lettered +
    queues.outbox.counts.pending +
    queues.outbox.counts.processing +
    queues.outbox.counts.dead_lettered
  );
}

export type KnowledgeAttentionRow = {
  kind: "knowledge";
  id: string;
  title: string;
  label: string;
  time: string;
  href: string;
};

export type ConversationAttentionRow = {
  kind: "conversation";
  id: string;
  title: string;
  assignee: string;
  href: string;
};

export type AttentionRow = KnowledgeAttentionRow | ConversationAttentionRow;

export function knowledgeAttentionRows(
  documents: KnowledgeDocumentSummary[],
  access: ActivityAccess,
  now: number,
): KnowledgeAttentionRow[] {
  return documents.filter(documentNeedsAttention).map((document) => ({
    kind: "knowledge",
    id: document.id,
    title: document.title,
    label: workflowAttentionLabel(document),
    time: relativeTime(document.updated_at, now),
    href:
      access.review && document.latest_version_status === "pending_review"
        ? "/knowledge/review"
        : `/knowledge/${document.id}`,
  }));
}

export function conversationAttentionRows(
  items: AdminConversationSummary[],
): ConversationAttentionRow[] {
  return items.map((conversation) => ({
    kind: "conversation",
    id: conversation.id,
    title: conversation.title,
    assignee: conversation.assignee?.display_name ?? "Belum ditugaskan",
    href: `/admin/conversations/${conversation.id}`,
  }));
}

export type ActiveRunRow = {
  id: string;
  title: string;
  status: "queued" | "running";
  badge: string;
  assignee: string;
  href: string;
};

export function activeRunRows(
  items: AdminConversationSummary[],
): ActiveRunRow[] {
  return items.flatMap((conversation) => {
    const run = conversation.active_run;
    if (!run) return [];
    return [
      {
        id: conversation.id,
        title: conversation.title,
        status: run.status,
        badge: run.status === "running" ? "Agen berjalan" : "Agen menunggu",
        assignee: conversation.assignee?.display_name ?? "Belum ditugaskan",
        href: `/admin/conversations/${conversation.id}`,
      },
    ];
  });
}

export type AttentionLinks = {
  knowledge: number | null;
  conversations: number | null;
  monitoring: number | null;
};

export type ActivityView = {
  unauthorized: boolean;
  attentionCount: number;
  showAttention: boolean;
  attentionRows: AttentionRow[];
  attentionLinks: AttentionLinks;
  knowledgeError: boolean;
  conversationError: boolean;
  showRunning: boolean;
  monitoringAvailable: boolean;
  monitoringError: boolean;
  monitoringRunning: boolean;
  monitoringTiles: RunningTile[];
  activeError: boolean;
  activeRows: ActiveRunRow[];
  activeUsed: boolean;
  runningEmpty: boolean;
  panelEmpty: boolean;
};

export const ATTENTION_ROW_LIMIT = 5;

export function deriveActivityView(
  permissions: readonly string[],
  outcomes: ActivityOutcomes,
  now: number = Date.now(),
): ActivityView {
  const access = activityAccess(permissions);
  const unauthorized = [
    outcomes.monitoring,
    outcomes.knowledge,
    outcomes.humanConversations,
    outcomes.activeConversations,
  ].some((outcome) => outcome.status === "unauthorized");

  const attentionCount = deriveAttentionCount(permissions, outcomes);
  const knowledgeOk = access.knowledge && outcomes.knowledge.status === "ok";
  const knowledgeValue = knowledgeOk && outcomes.knowledge.status === "ok"
    ? outcomes.knowledge.value
    : null;
  const knowledgeRows = knowledgeValue
    ? knowledgeAttentionRows(knowledgeValue.documents, access, now)
    : [];
  const knowledgeError =
    access.knowledge && outcomes.knowledge.status === "error";

  const humanOk =
    access.adminConversations && outcomes.humanConversations.status === "ok";
  const humanValue = humanOk && outcomes.humanConversations.status === "ok"
    ? outcomes.humanConversations.value
    : null;
  const conversationRows = humanValue
    ? conversationAttentionRows(humanValue.items)
    : [];
  const conversationError =
    access.adminConversations && outcomes.humanConversations.status === "error";

  const attentionRows = [...knowledgeRows, ...conversationRows].slice(
    0,
    ATTENTION_ROW_LIMIT,
  );
  const knowledgeShown = attentionRows.filter(
    (row) => row.kind === "knowledge",
  ).length;
  const conversationShown = attentionRows.length - knowledgeShown;

  const monitoringValue =
    access.monitoring && outcomes.monitoring.status === "ok"
      ? outcomes.monitoring.value
      : null;
  const snapshotAttention = monitoringValue
    ? Math.max(
        0,
        monitoringValue.components.knowledge_attention.attention_count,
      )
    : 0;
  const attentionLinks: AttentionLinks = {
    knowledge:
      knowledgeValue && knowledgeValue.pagination.total > knowledgeShown
        ? knowledgeValue.pagination.total
        : null,
    conversations:
      humanValue && humanValue.pagination.total > conversationShown
        ? humanValue.pagination.total
        : null,
    monitoring:
      access.monitoring &&
      !(access.knowledge && outcomes.knowledge.status === "ok") &&
      snapshotAttention > 0
        ? snapshotAttention
        : null,
  };

  const monitoringAvailable =
    access.monitoring && outcomes.monitoring.status !== "forbidden";
  const monitoringError =
    access.monitoring && outcomes.monitoring.status === "error";
  const monitoringTiles = monitoringValue
    ? monitoringRunningTiles(monitoringValue)
    : [];
  const monitoringRunning = monitoringValue
    ? monitoringRunningTotal(monitoringValue) > 0
    : false;

  const activeOk =
    access.adminConversations && outcomes.activeConversations.status === "ok";
  const activeValue = activeOk && outcomes.activeConversations.status === "ok"
    ? outcomes.activeConversations.value
    : null;
  const activeAvailable =
    access.adminConversations &&
    outcomes.activeConversations.status !== "forbidden";
  const activeError =
    access.adminConversations && outcomes.activeConversations.status === "error";
  const activeRows = activeValue ? activeRunRows(activeValue.items) : [];

  const runningError = monitoringError || activeError;
  const showRunning =
    !unauthorized &&
    (monitoringAvailable || activeAvailable ||
      (access.monitoring && outcomes.monitoring.status === "error") ||
      (access.adminConversations &&
        outcomes.activeConversations.status === "error"));
  const hasRunningActivity = monitoringRunning || activeRows.length > 0;
  const runningEmpty = showRunning && !runningError && !hasRunningActivity;
  const showAttention =
    !unauthorized &&
    (attentionCount > 0 ||
      knowledgeError ||
      conversationError ||
      attentionLinks.monitoring !== null);
  const panelEmpty =
    !unauthorized && !showAttention && !hasRunningActivity && !runningError;

  return {
    unauthorized,
    attentionCount,
    showAttention,
    attentionRows,
    attentionLinks,
    knowledgeError,
    conversationError,
    showRunning,
    monitoringAvailable,
    monitoringError,
    monitoringRunning,
    monitoringTiles,
    activeError,
    activeRows,
    activeUsed: activeRows.length > 0,
    runningEmpty,
    panelEmpty,
  };
}
