import { ApiError, apiRequest } from "./client.ts";
import { endpoints } from "./endpoints.ts";

export type AdminUnitState = "resolved" | "unresolved";
export type HandlingMode = "ai" | "human";
export type AdminConversationStatus = "active" | "closed" | "archived";
export type AssignmentScopeType = "system" | "all_units" | "selected_units" | "unit";

export type UserRef = { id: string; display_name: string };

export type AdminChannel = {
  key: string;
  type: "whatsapp" | "web";
  provider: string;
};

export type AdminContact = {
  display_name: string | null;
  address_masked: string;
};

export type AdminContactDetail = AdminContact & {
  id: string;
};

export type AdminActiveRun = { id: string; status: "queued" | "running" };

export type AdminConversationSummary = {
  id: string;
  title: string;
  status: AdminConversationStatus;
  handling_mode: HandlingMode;
  assigned_user_id: string | null;
  assignee: UserRef | null;
  handling_revision: number;
  education_unit_id: string | null;
  unit_state: AdminUnitState;
  channel: AdminChannel;
  contact: AdminContact | null;
  owner_user_id: string | null;
  last_message_at: string | null;
  active_run: AdminActiveRun | null;
  created_at: string;
  updated_at: string;
};

export type AdminConversationDetail = Omit<AdminConversationSummary, "contact"> & {
  contact: AdminContactDetail | null;
  owner: { id: string; email: string; display_name: string } | null;
  latest_run: {
    id: string;
    status: string;
    error_code: string | null;
    created_at: string;
    completed_at: string | null;
  } | null;
};

export type AdminMessageDelivery = {
  status: "queued" | "processing" | "sent" | "delivered" | "read" | "failed" | "cancelled";
  attempts: number;
  last_attempt_at: string | null;
  error_code: string | null;
};

export type AdminMessage = {
  id: string;
  conversation_id: string;
  direction: "inbound" | "outbound" | "internal";
  sender_type: "contact" | "agent" | "admin" | "system";
  content_type: string;
  content: string;
  status: string;
  metadata: Record<string, unknown>;
  created_at: string;
  sender_user: UserRef | null;
  delivery: AdminMessageDelivery | null;
};

export type ConversationHandling = {
  conversation_id: string;
  handling_mode: HandlingMode;
  assigned_user_id: string | null;
  assignee: UserRef | null;
  handling_revision: number;
  changed: boolean;
  fenced_run_id: string | null;
  updated_at: string;
};

export type ConversationUnitAssignment = {
  conversation_id: string;
  education_unit_id: string;
  unit_state: "resolved";
  handling_revision: number;
  updated_at: string;
};

export type AdminAssignment = {
  id: string;
  role_key: string;
  scope_type: AssignmentScopeType;
  education_unit_ids: string[];
  status: "active" | "inactive";
  revision: number;
  created_at: string;
  updated_at: string;
};

export type AdminUserSummary = {
  id: string;
  email: string;
  display_name: string;
  status: "active" | "inactive";
  auth_user_id: string | null;
  created_at: string;
  updated_at: string;
  assignments: AdminAssignment[];
};

export type AdminUserDetail = AdminUserSummary & {
  effective_permissions: string[];
};

export type AccessCatalog = {
  roles: Array<{
    key: string;
    name: string;
    description: string;
    is_system: boolean;
    permissions: string[];
  }>;
  permissions: Array<{
    key: string;
    resource: string;
    action: string;
    description: string;
  }>;
};

export type AuditOutcome = "success" | "failure" | "denied" | "indeterminate";

export type AuditEvent = {
  id: string;
  action: string;
  outcome: AuditOutcome;
  actor: {
    user_id: string | null;
    email: string | null;
    display_name: string | null;
  };
  resource: { type: string; id: string } | null;
  education_unit_id: string | null;
  metadata: Record<string, unknown>;
  failure_code: string | null;
  request_id: string | null;
  trace_id: string | null;
  created_at: string;
};

export type MonitoringComponentStatus =
  | "ok"
  | "degraded"
  | "stale"
  | "unavailable"
  | "not_configured"
  | "disabled";

export type MonitoringSnapshot = {
  generated_at: string;
  duration_ms: number;
  status: "ok" | "degraded" | "partial";
  components: {
    postgres: { status: MonitoringComponentStatus; checked_at: string; latency_ms: number; error_code: string | null };
    redis: { status: MonitoringComponentStatus; checked_at: string; latency_ms: number; error_code: string | null };
    waha: {
      status: MonitoringComponentStatus;
      checked_at: string;
      observed_at: string | null;
      stale_after_seconds: number;
      session_status: "connected" | "disconnected" | "unknown";
      error_code: string | null;
    };
    queues: {
      inbound: {
        status: MonitoringComponentStatus;
        checked_at: string;
        counts: { queued: number; leased: number; dead_lettered: number };
        last_24h: { succeeded: number; failed: number; dead_lettered: number; skipped: number; cancelled: number };
        oldest_queued_age_seconds: number | null;
        oldest_dead_letter_age_seconds: number | null;
        expired_leases: number;
        error_code: string | null;
      };
      outbox: {
        status: MonitoringComponentStatus;
        checked_at: string;
        counts: { pending: number; processing: number; dead_lettered: number };
        last_24h: { sent: number; failed: number; dead_lettered: number; cancelled: number };
        oldest_pending_age_seconds: number | null;
        oldest_dead_letter_age_seconds: number | null;
        expired_leases: number;
        error_code: string | null;
      };
    };
    agent_runs: {
      status: MonitoringComponentStatus;
      checked_at: string;
      queued: number;
      running: number;
      oldest_active_age_seconds: number | null;
      last_24h: { completed: number; failed: number; cancelled: number; timed_out: number };
      error_code: string | null;
    };
    knowledge_attention: {
      status: MonitoringComponentStatus;
      checked_at: string;
      attention_count: number;
      oldest_attention_age_seconds: number | null;
      error_code: string | null;
    };
    provider: {
      status: MonitoringComponentStatus;
      checked_at: string;
      agent_runtime: {
        configured: boolean;
        status: "ok" | "degraded" | "unavailable" | "unknown";
        last_success_at: string | null;
        last_failure_at: string | null;
        last_error_code: string | null;
      };
      chat: {
        provider: string | null;
        model: string | null;
        last_success_at: string | null;
        last_failure_at: string | null;
        last_error_code: string | null;
      };
      error_code: string | null;
    };
    channel: {
      status: MonitoringComponentStatus;
      checked_at: string;
      items: Array<{ key: string; type: "whatsapp" | "web"; provider: string; status: string; updated_at: string }>;
      error_code: string | null;
    };
    embedding: {
      status: "disabled";
      enabled: false;
      mode: "fts_only";
      checked_at: string;
    };
  };
};

export type PageMeta = { limit: number; offset: number; total: number };

export class AdminContractError extends Error {
  constructor() {
    super("Respons admin tidak valid.");
    this.name = "AdminContractError";
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function reqRecord(value: unknown): Record<string, unknown> {
  if (!isRecord(value)) throw new AdminContractError();
  return value;
}

function reqString(value: unknown): string {
  if (typeof value !== "string") throw new AdminContractError();
  return value;
}

function nullableString(value: unknown): string | null {
  if (value === null) return null;
  return reqString(value);
}

function reqNumber(value: unknown): number {
  if (typeof value !== "number" || !Number.isFinite(value)) throw new AdminContractError();
  return value;
}

function reqDate(value: unknown): string {
  const text = reqString(value);
  if (Number.isNaN(new Date(text).getTime())) throw new AdminContractError();
  return text;
}

function nullableDate(value: unknown): string | null {
  return value === null ? null : reqDate(value);
}

function reqBoolean(value: unknown): boolean {
  if (typeof value !== "boolean") throw new AdminContractError();
  return value;
}

function reqEnum<T extends string>(value: unknown, allowed: readonly T[]): T {
  if (typeof value !== "string" || !allowed.includes(value as T)) {
    throw new AdminContractError();
  }
  return value as T;
}

function reqArray(value: unknown): unknown[] {
  if (!Array.isArray(value)) throw new AdminContractError();
  return value;
}

function reqStringArray(value: unknown): string[] {
  return reqArray(value).map(reqString);
}

function nullableNumber(value: unknown): number | null {
  return value === null ? null : reqNumber(value);
}

function parseData(body: unknown): unknown {
  return reqRecord(body).data;
}

function parseUserRef(value: unknown): UserRef | null {
  if (value === null) return null;
  const item = reqRecord(value);
  return { id: reqString(item.id), display_name: reqString(item.display_name) };
}

function parseChannel(value: unknown): AdminChannel {
  const item = reqRecord(value);
  return {
    key: reqString(item.key),
    type: reqEnum(item.type, ["whatsapp", "web"] as const),
    provider: reqString(item.provider),
  };
}

function parseContact(value: unknown): AdminContact | null {
  if (value === null) return null;
  const item = reqRecord(value);
  return {
    display_name: nullableString(item.display_name),
    address_masked: reqString(item.address_masked),
  };
}

function parseContactDetail(value: unknown): AdminContactDetail | null {
  if (value === null) return null;
  const summary = parseContact(value);
  if (!summary) return null;
  const item = reqRecord(value);
  return { ...summary, id: reqString(item.id) };
}

function parseActiveRun(value: unknown): AdminActiveRun | null {
  if (value === null) return null;
  const item = reqRecord(value);
  return {
    id: reqString(item.id),
    status: reqEnum(item.status, ["queued", "running"] as const),
  };
}

function parseConversationSummary(value: unknown): AdminConversationSummary {
  const item = reqRecord(value);
  return {
    id: reqString(item.id),
    title: reqString(item.title),
    status: reqEnum(item.status, ["active", "closed", "archived"] as const),
    handling_mode: reqEnum(item.handling_mode, ["ai", "human"] as const),
    assigned_user_id: nullableString(item.assigned_user_id),
    assignee: parseUserRef(item.assignee),
    handling_revision: reqNumber(item.handling_revision),
    education_unit_id: nullableString(item.education_unit_id),
    unit_state: reqEnum(item.unit_state, ["resolved", "unresolved"] as const),
    channel: parseChannel(item.channel),
    contact: parseContact(item.contact),
    owner_user_id: nullableString(item.owner_user_id),
    last_message_at: nullableDate(item.last_message_at),
    active_run: parseActiveRun(item.active_run),
    created_at: reqDate(item.created_at),
    updated_at: reqDate(item.updated_at),
  };
}

function parseConversationDetail(value: unknown): AdminConversationDetail {
  const item = reqRecord(value);
  const summary = parseConversationSummary(item);
  const ownerRaw = item.owner;
  const owner = ownerRaw === null
    ? null
    : (() => {
        const o = reqRecord(ownerRaw);
        return { id: reqString(o.id), email: reqString(o.email), display_name: reqString(o.display_name) };
      })();
  const latestRaw = item.latest_run;
  const latest_run = latestRaw === null
    ? null
    : (() => {
        const r = reqRecord(latestRaw);
        return {
          id: reqString(r.id),
          status: reqString(r.status),
          error_code: nullableString(r.error_code),
          created_at: reqDate(r.created_at),
          completed_at: nullableDate(r.completed_at),
        };
      })();
  return {
    ...summary,
    contact: parseContactDetail(item.contact),
    owner,
    latest_run,
  };
}

function parseDelivery(value: unknown): AdminMessageDelivery | null {
  if (value === null) return null;
  const item = reqRecord(value);
  return {
    status: reqEnum(item.status, [
      "queued",
      "processing",
      "sent",
      "delivered",
      "read",
      "failed",
      "cancelled",
    ] as const),
    attempts: reqNumber(item.attempts),
    last_attempt_at: nullableDate(item.last_attempt_at),
    error_code: nullableString(item.error_code),
  };
}

function parseAdminMessage(value: unknown): AdminMessage {
  const item = reqRecord(value);
  return {
    id: reqString(item.id),
    conversation_id: reqString(item.conversation_id),
    direction: reqEnum(item.direction, ["inbound", "outbound", "internal"] as const),
    sender_type: reqEnum(item.sender_type, ["contact", "agent", "admin", "system"] as const),
    content_type: reqString(item.content_type),
    content: reqString(item.content),
    status: reqString(item.status),
    metadata: reqRecord(item.metadata),
    created_at: reqDate(item.created_at),
    sender_user: parseUserRef(item.sender_user),
    delivery: parseDelivery(item.delivery),
  };
}

function parseHandling(value: unknown): ConversationHandling {
  const item = reqRecord(value);
  return {
    conversation_id: reqString(item.conversation_id),
    handling_mode: reqEnum(item.handling_mode, ["ai", "human"] as const),
    assigned_user_id: nullableString(item.assigned_user_id),
    assignee: parseUserRef(item.assignee),
    handling_revision: reqNumber(item.handling_revision),
    changed: reqBoolean(item.changed),
    fenced_run_id: nullableString(item.fenced_run_id),
    updated_at: reqDate(item.updated_at),
  };
}

function parseUnitAssignment(value: unknown): ConversationUnitAssignment {
  const item = reqRecord(value);
  if (item.unit_state !== "resolved") throw new AdminContractError();
  return {
    conversation_id: reqString(item.conversation_id),
    education_unit_id: reqString(item.education_unit_id),
    unit_state: "resolved",
    handling_revision: reqNumber(item.handling_revision),
    updated_at: reqDate(item.updated_at),
  };
}

function parseAssignment(value: unknown): AdminAssignment {
  const item = reqRecord(value);
  return {
    id: reqString(item.id),
    role_key: reqString(item.role_key),
    scope_type: reqEnum(item.scope_type, ["system", "all_units", "selected_units", "unit"] as const),
    // Anvil currently marshals an empty Go slice as null on create/update;
    // normalize to the contract's empty array while preserving non-empty arrays.
    education_unit_ids: item.education_unit_ids === null ? [] : reqStringArray(item.education_unit_ids),
    status: reqEnum(item.status, ["active", "inactive"] as const),
    revision: reqNumber(item.revision),
    created_at: reqDate(item.created_at),
    updated_at: reqDate(item.updated_at),
  };
}

function parseUserSummary(value: unknown): AdminUserSummary {
  const item = reqRecord(value);
  return {
    id: reqString(item.id),
    email: reqString(item.email),
    display_name: reqString(item.display_name),
    status: reqEnum(item.status, ["active", "inactive"] as const),
    auth_user_id: nullableString(item.auth_user_id),
    created_at: reqDate(item.created_at),
    updated_at: reqDate(item.updated_at),
    assignments: reqArray(item.assignments).map(parseAssignment),
  };
}

function parseUserDetail(value: unknown): AdminUserDetail {
  const item = reqRecord(value);
  return {
    ...parseUserSummary(item),
    effective_permissions: reqStringArray(item.effective_permissions),
  };
}

function parseCatalog(value: unknown): AccessCatalog {
  const item = reqRecord(value);
  return {
    roles: reqArray(item.roles).map((raw) => {
      const role = reqRecord(raw);
      return {
        key: reqString(role.key),
        name: reqString(role.name),
        description: reqString(role.description),
        is_system: reqBoolean(role.is_system),
        permissions: reqStringArray(role.permissions),
      };
    }),
    permissions: reqArray(item.permissions).map((raw) => {
      const permission = reqRecord(raw);
      return {
        key: reqString(permission.key),
        resource: reqString(permission.resource),
        action: reqString(permission.action),
        description: reqString(permission.description),
      };
    }),
  };
}

function parseAuditEvent(value: unknown): AuditEvent {
  const item = reqRecord(value);
  const actor = reqRecord(item.actor);
  const resourceRaw = item.resource;
  const resource = resourceRaw === null
    ? null
    : (() => {
        const r = reqRecord(resourceRaw);
        return { type: reqString(r.type), id: reqString(r.id) };
      })();
  return {
    id: reqString(item.id),
    action: reqString(item.action),
    outcome: reqEnum(item.outcome, ["success", "failure", "denied", "indeterminate"] as const),
    actor: {
      user_id: nullableString(actor.user_id),
      email: nullableString(actor.email),
      display_name: nullableString(actor.display_name),
    },
    resource,
    education_unit_id: nullableString(item.education_unit_id),
    metadata: reqRecord(item.metadata),
    failure_code: nullableString(item.failure_code),
    request_id: nullableString(item.request_id),
    trace_id: nullableString(item.trace_id),
    created_at: reqDate(item.created_at),
  };
}

const MONITORING_COMPONENT_STATUSES = [
  "ok",
  "degraded",
  "stale",
  "unavailable",
  "not_configured",
  "disabled",
] as const;

function parseMonitoringBase(value: unknown): {
  status: MonitoringComponentStatus;
  checked_at: string;
  error_code: string | null;
} {
  const item = reqRecord(value);
  return {
    status: reqEnum(item.status, MONITORING_COMPONENT_STATUSES),
    checked_at: reqDate(item.checked_at),
    error_code: nullableString(item.error_code),
  };
}

function parseInboundQueue(value: unknown): MonitoringSnapshot["components"]["queues"]["inbound"] {
  const item = reqRecord(value);
  const counts = reqRecord(item.counts);
  const last = reqRecord(item.last_24h);
  return {
    ...parseMonitoringBase(item),
    counts: {
      queued: reqNumber(counts.queued),
      leased: reqNumber(counts.leased),
      dead_lettered: reqNumber(counts.dead_lettered),
    },
    last_24h: {
      succeeded: reqNumber(last.succeeded),
      failed: reqNumber(last.failed),
      dead_lettered: reqNumber(last.dead_lettered),
      skipped: reqNumber(last.skipped),
      cancelled: reqNumber(last.cancelled),
    },
    oldest_queued_age_seconds: nullableNumber(item.oldest_queued_age_seconds),
    oldest_dead_letter_age_seconds: nullableNumber(item.oldest_dead_letter_age_seconds),
    expired_leases: reqNumber(item.expired_leases),
  };
}

function parseOutboxQueue(value: unknown): MonitoringSnapshot["components"]["queues"]["outbox"] {
  const item = reqRecord(value);
  const counts = reqRecord(item.counts);
  const last = reqRecord(item.last_24h);
  return {
    ...parseMonitoringBase(item),
    counts: {
      pending: reqNumber(counts.pending),
      processing: reqNumber(counts.processing),
      dead_lettered: reqNumber(counts.dead_lettered),
    },
    last_24h: {
      sent: reqNumber(last.sent),
      failed: reqNumber(last.failed),
      dead_lettered: reqNumber(last.dead_lettered),
      cancelled: reqNumber(last.cancelled),
    },
    oldest_pending_age_seconds: nullableNumber(item.oldest_pending_age_seconds),
    oldest_dead_letter_age_seconds: nullableNumber(item.oldest_dead_letter_age_seconds),
    expired_leases: reqNumber(item.expired_leases),
  };
}

function parseMonitoring(value: unknown): MonitoringSnapshot {
  const item = reqRecord(value);
  const generated_at = reqDate(item.generated_at);
  const duration_ms = reqNumber(item.duration_ms);
  const status = reqEnum(item.status, ["ok", "degraded", "partial"] as const);
  const components = reqRecord(item.components);

  const postgresRaw = reqRecord(components.postgres);
  const redisRaw = reqRecord(components.redis);
  const wahaRaw = reqRecord(components.waha);
  const queuesRaw = reqRecord(components.queues);
  const agentRunsRaw = reqRecord(components.agent_runs);
  const knowledgeRaw = reqRecord(components.knowledge_attention);
  const providerRaw = reqRecord(components.provider);
  const channelRaw = reqRecord(components.channel);

  const providerRuntimeRaw = reqRecord(providerRaw.agent_runtime);
  const providerChatRaw = reqRecord(providerRaw.chat);
  const embeddingRaw = reqRecord(components.embedding);
  if (
    embeddingRaw.status !== "disabled" ||
    embeddingRaw.enabled !== false ||
    embeddingRaw.mode !== "fts_only"
  ) {
    throw new AdminContractError();
  }

  return {
    generated_at,
    duration_ms,
    status,
    components: {
      postgres: { ...parseMonitoringBase(postgresRaw), latency_ms: reqNumber(postgresRaw.latency_ms) },
      redis: { ...parseMonitoringBase(redisRaw), latency_ms: reqNumber(redisRaw.latency_ms) },
      waha: {
        ...parseMonitoringBase(wahaRaw),
        observed_at: nullableDate(wahaRaw.observed_at),
        stale_after_seconds: reqNumber(wahaRaw.stale_after_seconds),
        session_status: reqEnum(wahaRaw.session_status, ["connected", "disconnected", "unknown"] as const),
      },
      queues: {
        inbound: parseInboundQueue(queuesRaw.inbound),
        outbox: parseOutboxQueue(queuesRaw.outbox),
      },
      agent_runs: {
        ...parseMonitoringBase(agentRunsRaw),
        queued: reqNumber(agentRunsRaw.queued),
        running: reqNumber(agentRunsRaw.running),
        oldest_active_age_seconds: nullableNumber(agentRunsRaw.oldest_active_age_seconds),
        last_24h: (() => {
          const last = reqRecord(agentRunsRaw.last_24h);
          return {
            completed: reqNumber(last.completed),
            failed: reqNumber(last.failed),
            cancelled: reqNumber(last.cancelled),
            timed_out: reqNumber(last.timed_out),
          };
        })(),
      },
      knowledge_attention: {
        ...parseMonitoringBase(knowledgeRaw),
        attention_count: reqNumber(knowledgeRaw.attention_count),
        oldest_attention_age_seconds: nullableNumber(knowledgeRaw.oldest_attention_age_seconds),
      },
      provider: {
        ...parseMonitoringBase(providerRaw),
        agent_runtime: {
          configured: reqBoolean(providerRuntimeRaw.configured),
          status: reqEnum(providerRuntimeRaw.status, ["ok", "degraded", "unavailable", "unknown"] as const),
          last_success_at: nullableDate(providerRuntimeRaw.last_success_at),
          last_failure_at: nullableDate(providerRuntimeRaw.last_failure_at),
          last_error_code: nullableString(providerRuntimeRaw.last_error_code),
        },
        chat: {
          provider: nullableString(providerChatRaw.provider),
          model: nullableString(providerChatRaw.model),
          last_success_at: nullableDate(providerChatRaw.last_success_at),
          last_failure_at: nullableDate(providerChatRaw.last_failure_at),
          last_error_code: nullableString(providerChatRaw.last_error_code),
        },
      },
      channel: {
        ...parseMonitoringBase(channelRaw),
        items: reqArray(channelRaw.items).map((raw) => {
          const entry = reqRecord(raw);
          return {
            key: reqString(entry.key),
            type: reqEnum(entry.type, ["whatsapp", "web"] as const),
            provider: reqString(entry.provider),
            status: reqString(entry.status),
            updated_at: reqDate(entry.updated_at),
          };
        }),
      },
      embedding: {
        status: "disabled",
        enabled: false,
        mode: "fts_only",
        checked_at: reqDate(embeddingRaw.checked_at),
      },
    },
  };
}

function parsePagination(meta: unknown, fallback: PageMeta): PageMeta {
  if (!isRecord(meta) || !isRecord(meta.pagination)) return fallback;
  const raw = meta.pagination;
  return {
    limit: typeof raw.limit === "number" ? raw.limit : fallback.limit,
    offset: typeof raw.offset === "number" ? raw.offset : fallback.offset,
    total: typeof raw.total === "number" ? raw.total : fallback.total,
  };
}

async function requestEnvelope(
  path: string,
  init?: RequestInit,
): Promise<{ body: unknown; response: Response }> {
  const result = await apiRequest<unknown>(path, init);
  return { body: result.data, response: result.response };
}

function mutationHeaders(key: string): HeadersInit {
  return { "Idempotency-Key": key };
}

export function newIdempotencyKey(): string {
  const value = typeof crypto !== "undefined" && "randomUUID" in crypto
    ? crypto.randomUUID()
    : `${Date.now()}-${Math.random().toString(36).slice(2)}`;
  return `web-${value}`;
}

export function isIdempotencyReplay(response: Response): boolean {
  return response.headers.get("X-Idempotency-Replay") === "true";
}

export type ReplyKeyState = { key: string; text: string };

/**
 * Same normalized reply text always keeps the same idempotency key, regardless
 * of whether the user pressed Enter, clicked Kirim balasan, or clicked retry.
 * A changed text is a new logical reply and gets a fresh key.
 */
export function resolveReplyKey(
  previous: ReplyKeyState | null,
  text: string,
  createKey: () => string = newIdempotencyKey,
): ReplyKeyState {
  const normalized = text.trim();
  if (previous && previous.text === normalized) return previous;
  return { key: createKey(), text: normalized };
}

export function resolveInitialUnitId(
  units: ReadonlyArray<{ id: string }>,
  current: string,
): string {
  if (units.some((unit) => unit.id === current)) return current;
  return units[0]?.id ?? "";
}

export const ADMIN_MESSAGE_PAGE_SIZE = 100;
export const ADMIN_MESSAGE_MAX_PAGES = 10;

export function messageLoadWindow(
  total: number,
  pageSize = ADMIN_MESSAGE_PAGE_SIZE,
  maxPages = ADMIN_MESSAGE_MAX_PAGES,
): { start: number; truncated: boolean } {
  const safeTotal = Math.max(0, total);
  const start = Math.max(0, safeTotal - pageSize * maxPages);
  return { start, truncated: start > 0 };
}

export function parseAdminConversationPageBody(body: unknown): { items: AdminConversationSummary[]; pagination: PageMeta } {
  const envelope = reqRecord(body);
  const items = reqArray(envelope.data).map(parseConversationSummary);
  return {
    items,
    pagination: parsePagination(envelope.meta, { limit: items.length, offset: 0, total: items.length }),
  };
}

export function parseAdminConversationDetailBody(body: unknown): AdminConversationDetail {
  return parseConversationDetail(parseData(body));
}

export function parseAdminMessagePageBody(body: unknown): { items: AdminMessage[]; pagination: PageMeta } {
  const envelope = reqRecord(body);
  const items = reqArray(envelope.data).map(parseAdminMessage);
  return {
    items,
    pagination: parsePagination(envelope.meta, { limit: items.length, offset: 0, total: items.length }),
  };
}

export function parseAdminUserPageBody(body: unknown): { items: AdminUserSummary[]; pagination: PageMeta } {
  const envelope = reqRecord(body);
  const items = reqArray(envelope.data).map(parseUserSummary);
  return {
    items,
    pagination: parsePagination(envelope.meta, { limit: items.length, offset: 0, total: items.length }),
  };
}

export function parseAdminUserDetailBody(body: unknown): AdminUserDetail {
  return parseUserDetail(parseData(body));
}

export function parseAccessCatalogBody(body: unknown): AccessCatalog {
  return parseCatalog(parseData(body));
}

export function parseAuditEventPageBody(body: unknown): { items: AuditEvent[]; pagination: PageMeta } {
  const envelope = reqRecord(body);
  const items = reqArray(envelope.data).map(parseAuditEvent);
  return {
    items,
    pagination: parsePagination(envelope.meta, { limit: items.length, offset: 0, total: items.length }),
  };
}

export function parseMonitoringSnapshotBody(body: unknown): MonitoringSnapshot {
  return parseMonitoring(parseData(body));
}

export async function listAdminConversations(params: {
  limit: number;
  offset: number;
  mode?: string;
  assignee?: string;
  status?: string;
  unit?: string;
}): Promise<{ items: AdminConversationSummary[]; pagination: PageMeta }> {
  const search = new URLSearchParams({
    limit: String(params.limit),
    offset: String(params.offset),
  });
  for (const key of ["mode", "assignee", "status", "unit"] as const) {
    if (params[key]) search.set(key, params[key] as string);
  }
  const { body } = await requestEnvelope(`${endpoints.admin.conversations}?${search.toString()}`);
  const envelope = reqRecord(body);
  const items = reqArray(envelope.data).map(parseConversationSummary);
  return {
    items,
    pagination: parsePagination(envelope.meta, {
      limit: params.limit,
      offset: params.offset,
      total: items.length,
    }),
  };
}

export function parseAdminAssignmentBody(body: unknown): AdminAssignment {
  return parseAssignment(parseData(body));
}

export function parseAdminAssigneesBody(body: unknown): UserRef[] {
  return reqArray(parseData(body)).map((item) => {
    const ref = parseUserRef(item);
    if (!ref) throw new AdminContractError();
    return ref;
  });
}

export async function listAdminAssignees(conversationId?: string): Promise<UserRef[]> {
  const query = conversationId
    ? `?conversation=${encodeURIComponent(conversationId)}`
    : "";
  const { body } = await requestEnvelope(`${endpoints.admin.assignees}${query}`);
  return parseAdminAssigneesBody(body);
}

export async function getAdminConversation(id: string): Promise<AdminConversationDetail> {
  const { body } = await requestEnvelope(endpoints.admin.conversation(id));
  return parseConversationDetail(parseData(body));
}

export async function listAdminMessages(
  id: string,
  params: { limit: number; offset: number },
): Promise<{ items: AdminMessage[]; pagination: PageMeta }> {
  const search = new URLSearchParams({
    limit: String(params.limit),
    offset: String(params.offset),
  });
  const { body } = await requestEnvelope(
    `${endpoints.admin.conversationMessages(id)}?${search.toString()}`,
  );
  const envelope = reqRecord(body);
  const items = reqArray(envelope.data).map(parseAdminMessage);
  return {
    items,
    pagination: parsePagination(envelope.meta, {
      limit: params.limit,
      offset: params.offset,
      total: items.length,
    }),
  };
}

async function mutate<T>(
  path: string,
  method: "POST" | "PATCH",
  body: unknown,
  idempotencyKey: string,
  parser: (value: unknown) => T,
): Promise<{ data: T; replayed: boolean }> {
  const { body: responseBody, response } = await requestEnvelope(path, {
    method,
    body: JSON.stringify(body),
    headers: mutationHeaders(idempotencyKey),
  });
  return { data: parser(parseData(responseBody)), replayed: isIdempotencyReplay(response) };
}

export function takeoverConversation(
  id: string,
  body: { expected_handling_revision: number; assignee_user_id?: string },
  key: string,
) {
  return mutate(endpoints.admin.takeover(id), "POST", body, key, parseHandling);
}

export function reassignConversation(
  id: string,
  body: { expected_handling_revision: number; assignee_user_id: string },
  key: string,
) {
  return mutate(endpoints.admin.reassign(id), "POST", body, key, parseHandling);
}

export function returnConversationToAi(
  id: string,
  body: { expected_handling_revision: number },
  key: string,
) {
  return mutate(endpoints.admin.returnToAi(id), "POST", body, key, parseHandling);
}

export function assignConversationUnit(
  id: string,
  body: { expected_handling_revision: number; education_unit_id: string },
  key: string,
) {
  return mutate(endpoints.admin.assignUnit(id), "POST", body, key, parseUnitAssignment);
}

export function sendStaffReply(id: string, body: { message: string }, key: string) {
  return mutate(endpoints.admin.conversationMessages(id), "POST", body, key, parseAdminMessage);
}

export async function listAdminUsers(params: {
  limit: number;
  offset: number;
  status?: string;
  role?: string;
  unit?: string;
}): Promise<{ items: AdminUserSummary[]; pagination: PageMeta }> {
  const search = new URLSearchParams({
    limit: String(params.limit),
    offset: String(params.offset),
  });
  for (const key of ["status", "role", "unit"] as const) {
    if (params[key]) search.set(key, params[key] as string);
  }
  const { body } = await requestEnvelope(`${endpoints.admin.users}?${search.toString()}`);
  const envelope = reqRecord(body);
  const items = reqArray(envelope.data).map(parseUserSummary);
  return {
    items,
    pagination: parsePagination(envelope.meta, {
      limit: params.limit,
      offset: params.offset,
      total: items.length,
    }),
  };
}

export async function getAdminUser(id: string): Promise<AdminUserDetail> {
  const { body } = await requestEnvelope(endpoints.admin.user(id));
  return parseUserDetail(parseData(body));
}

export async function getAccessCatalog(): Promise<AccessCatalog> {
  const { body } = await requestEnvelope(endpoints.admin.accessCatalog);
  return parseCatalog(parseData(body));
}

export function createAssignment(
  userId: string,
  body: { role_key: string; scope_type: AssignmentScopeType; education_unit_ids?: string[] },
  key: string,
) {
  return mutate(endpoints.admin.assignments(userId), "POST", body, key, parseAssignment);
}

export function updateAssignment(
  userId: string,
  assignmentId: string,
  body: {
    expected_revision: number;
    scope_type?: AssignmentScopeType;
    education_unit_ids?: string[];
    status?: "active" | "inactive";
  },
  key: string,
) {
  return mutate(endpoints.admin.assignment(userId, assignmentId), "PATCH", body, key, parseAssignment);
}

export async function listAuditEvents(params: {
  limit: number;
  offset: number;
  unit?: string;
  actor_user_id?: string;
  action?: string;
  resource_type?: string;
  resource_id?: string;
  from?: string;
  to?: string;
  outcome?: string;
}): Promise<{ items: AuditEvent[]; pagination: PageMeta }> {
  const search = new URLSearchParams({
    limit: String(params.limit),
    offset: String(params.offset),
  });
  for (const key of [
    "unit",
    "actor_user_id",
    "action",
    "resource_type",
    "resource_id",
    "from",
    "to",
    "outcome",
  ] as const) {
    if (params[key]) search.set(key, params[key] as string);
  }
  const { body } = await requestEnvelope(`${endpoints.admin.auditEvents}?${search.toString()}`);
  const envelope = reqRecord(body);
  const items = reqArray(envelope.data).map(parseAuditEvent);
  return {
    items,
    pagination: parsePagination(envelope.meta, {
      limit: params.limit,
      offset: params.offset,
      total: items.length,
    }),
  };
}

export async function getMonitoringSnapshot(): Promise<MonitoringSnapshot> {
  const { body } = await requestEnvelope(endpoints.admin.monitoringSnapshot);
  return parseMonitoring(parseData(body));
}

/** Maps safe Go error codes to Indonesian UI copy; never renders raw server text. */
export function adminErrorMessage(error: unknown): string {
  if (error instanceof AdminContractError) {
    return "Respons layanan tidak valid. Coba muat ulang.";
  }
  if (error instanceof ApiError) {
    switch (error.code) {
      case "FORBIDDEN":
      case "SCOPE_FORBIDDEN":
        return "Anda tidak memiliki izin atau cakupan unit untuk tindakan ini.";
      case "UNAUTHENTICATED":
        return "Sesi Anda tidak valid. Masuk kembali lalu coba lagi.";
      case "CONVERSATION_NOT_FOUND":
      case "USER_NOT_FOUND":
      case "ASSIGNMENT_NOT_FOUND":
        return "Data tidak ditemukan atau di luar cakupan unit Anda.";
      case "HANDLING_CONFLICT":
      case "ACCESS_REVISION_CONFLICT":
        return "Data sudah berubah. Muat ulang lalu coba lagi.";
      case "HANDLING_MODE_CONFLICT":
        return "Mode penanganan sudah berubah. Muat ulang percakapan.";
      case "CONVERSATION_ALREADY_ASSIGNED":
        return "Percakapan sudah ditangani staf lain. Gunakan Reassign.";
      case "CONVERSATION_UNIT_ALREADY_ASSIGNED":
        return "Unit percakapan sudah ditetapkan.";
      case "IDEMPOTENCY_KEY_REUSED":
        return "Kunci permintaan sudah dipakai untuk isi berbeda. Muat ulang lalu coba lagi.";
      case "ASSIGNEE_NOT_ELIGIBLE":
        return "Staf tujuan tidak aktif atau tidak memiliki cakupan unit.";
      case "CHANNEL_NOT_REPLYABLE":
        return "Kanal ini tidak mendukung balasan staf.";
      case "EDUCATION_UNIT_UNAVAILABLE":
        return "Unit pendidikan tidak aktif atau tidak tersedia.";
      case "INVALID_EDUCATION_UNIT":
      case "INVALID_SCOPE":
      case "INVALID_ROLE":
      case "INVALID_TIME_RANGE":
      case "INVALID_ID":
      case "INVALID_PAGINATION":
      case "INVALID_REQUEST":
      case "INVALID_IDEMPOTENCY_KEY":
        return "Permintaan tidak valid. Periksa kembali isian.";
      case "ASSIGNMENT_EXISTS":
        return "Assignment dengan peran dan cakupan yang sama sudah ada.";
      case "LAST_SUPER_ADMIN":
        return "Super Admin aktif terakhir tidak dapat dinonaktifkan atau dipersempit.";
      case "SELF_ASSIGNMENT_FORBIDDEN":
        return "Anda tidak dapat mengubah assignment sendiri.";
      case "WAHA_UNAVAILABLE":
      case "WAHA_TIMEOUT":
      case "DELIVERY_REJECTED":
      case "DELIVERY_AMBIGUOUS":
      case "DELIVERY_RETRYABLE":
      case "DELIVERY_RETRY_EXHAUSTED":
        return "Pengiriman WhatsApp gagal atau tertunda. Periksa status lalu kirim ulang dengan aman.";
      case "AUDIT_UNAVAILABLE":
      case "CONVERSATIONS_UNAVAILABLE":
      case "STAFF_ADMIN_UNAVAILABLE":
      case "MONITORING_UNAVAILABLE":
      case "API_UNAVAILABLE":
        return "Layanan pendukung sedang tidak tersedia. Coba lagi.";
    }
    if (error.status === 401) return "Sesi Anda tidak valid. Masuk kembali lalu coba lagi.";
    if (error.status === 403) return "Anda tidak memiliki izin untuk tindakan ini.";
    if (error.status === 404) return "Data tidak ditemukan.";
    if (error.status === 503) return "Layanan sedang tidak tersedia. Coba lagi.";
  }
  return "Permintaan tidak dapat diproses. Coba lagi.";
}

const SENSITIVE_METADATA_KEY =
  /password|passcode|token|secret|backup.?code|totp|cookie|authorization|credential|identity.?assertion|subject_hash|ip_hash/iu;

/**
 * Defense-in-depth safe metadata projection for audit detail panels. The API
 * already redacts before responding; this keeps the browser from rendering
 * unexpected secret-like fields or deep payloads if a response drifts.
 */
export function safeMetadataEntries(
  metadata: unknown,
  depth = 0,
): Array<[string, string]> {
  if (!isRecord(metadata) || depth > 4) return [];
  const entries: Array<[string, string]> = [];
  for (const [key, value] of Object.entries(metadata)) {
    if (SENSITIVE_METADATA_KEY.test(key)) continue;
    if (value === null || typeof value === "string" || typeof value === "number" || typeof value === "boolean") {
      entries.push([key, String(value)]);
    } else if (Array.isArray(value) && depth < 4) {
      const safe = value
        .filter((item) => item === null || typeof item !== "object" || item === undefined)
        .slice(0, 20)
        .map((item) => String(item));
      if (safe.length > 0) entries.push([key, safe.join(", ")]);
    } else if (isRecord(value) && depth < 4) {
      const nested = safeMetadataEntries(value, depth + 1);
      if (nested.length > 0) {
        entries.push([key, nested.map(([nestedKey, nestedValue]) => `${nestedKey}=${nestedValue}`).join(", ")]);
      }
    }
  }
  return entries;
}
