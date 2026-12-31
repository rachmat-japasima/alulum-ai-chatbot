import "server-only";

import { createHmac, randomUUID, timingSafeEqual } from "node:crypto";
import { getServerPool } from "./server-db";
import { redactAuditMetadata } from "./audit-metadata";

export type SecurityEvent = {
  type: string;
  outcome: "success" | "failure" | "denied";
  actorUserID?: string | null;
  actorAuthSubject?: string | null;
  organizationID?: string | null;
  sessionID?: string | null;
  actorResolution?: SecurityAuditActorResolution;
  subject?: string | null;
  ipAddress?: string | null;
  requestID?: string | null;
  traceID?: string | null;
  metadata?: Record<string, unknown>;
};

export type SecurityAuditOutcome =
  | "success"
  | "failure"
  | "denied"
  | "indeterminate";

export type SecurityAuditOperation = { id: string };

export type SecurityAuditActorResolution =
  | "authenticated"
  | "anonymous"
  | "system";

export type SecurityAuditActorContext = {
  actorUserID: string | null;
  actorAuthSubject: string | null;
  organizationID: string | null;
  sessionID: string | null;
  actorResolution: SecurityAuditActorResolution;
};

export type SecurityAuditIntent = {
  eventType: string;
  actorUserID?: string | null;
  actorAuthSubject?: string | null;
  organizationID?: string | null;
  sessionID?: string | null;
  actorResolution?: SecurityAuditActorResolution;
  subject?: string | null;
  targetType?: string | null;
  targetID?: string | null;
  metadata?: Record<string, unknown>;
};

export type SecurityAuditCompletion = {
  outcome: SecurityAuditOutcome;
  actorUserID?: string | null;
  actorAuthSubject?: string | null;
  organizationID?: string | null;
  sessionID?: string | null;
  actorResolution?: SecurityAuditActorResolution;
  targetType?: string | null;
  targetID?: string | null;
  failureCode?: string | null;
  metadata?: Record<string, unknown>;
};

function auditMetadata(value: Record<string, unknown> | undefined): string {
  return JSON.stringify(redactAuditMetadata(value ?? {}));
}

function actorMetadata(
  value: Pick<
    SecurityAuditIntent | SecurityAuditCompletion | SecurityEvent,
    "actorAuthSubject" | "sessionID" | "actorResolution"
  >,
): Record<string, unknown> {
  return {
    ...(value.sessionID ? { session_id: value.sessionID } : {}),
    ...(value.actorResolution
      ? { actor_resolution: value.actorResolution }
      : value.actorAuthSubject
        ? { actor_resolution: "authenticated" }
        : {}),
  };
}

export function securityAuditResponseOutcome(
  status: number,
): SecurityAuditOutcome {
  if (status === 403) return "denied";
  if (status >= 500) return "indeterminate";
  return status < 400 ? "success" : "failure";
}

export function hashAuditValue(value: string): string {
  const secret = process.env.BETTER_AUTH_SECRET;
  if (!secret) throw new Error("BETTER_AUTH_SECRET is required");
  return createHmac("sha256", secret).update(value).digest("hex");
}

export function trustedClientIP(request: Request): string {
  const expected = process.env.AUTH_INGRESS_SECRET ?? "";
  const supplied = request.headers.get("x-alulum-ingress-secret") ?? "";
  const expectedBytes = Buffer.from(expected);
  const suppliedBytes = Buffer.from(supplied);
  const trusted =
    expectedBytes.length > 0 &&
    expectedBytes.length === suppliedBytes.length &&
    timingSafeEqual(expectedBytes, suppliedBytes);
  const address = request.headers.get("x-alulum-client-ip")?.trim();
  return trusted && address ? address : "untrusted-ingress";
}

export async function recordSecurityEvent(event: SecurityEvent): Promise<void> {
  await getServerPool().query(
    `INSERT INTO security_audit_events (
       event_type, outcome, actor_user_id, actor_auth_subject, organization_id,
       subject_hash, ip_hash, request_id, trace_id, metadata
     ) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb)`,
    [
      event.type,
      event.outcome,
      event.actorUserID ?? null,
      event.actorAuthSubject ?? null,
      event.organizationID ?? null,
      event.subject ? hashAuditValue(event.subject) : null,
      event.ipAddress ? hashAuditValue(event.ipAddress) : null,
      event.requestID?.slice(0, 128) ?? null,
      event.traceID?.slice(0, 64) ?? null,
      auditMetadata({ ...event.metadata, ...actorMetadata(event) }),
    ],
  );
}

function bounded(value: string | null | undefined, maximum: number) {
  return value?.slice(0, maximum) ?? null;
}

export async function beginSecurityAudit(
  request: Request,
  intent: SecurityAuditIntent,
): Promise<SecurityAuditOperation> {
  const id = randomUUID();
  const ipAddress = trustedClientIP(request);
  await getServerPool().query(
    `INSERT INTO security_audit_operations (
       id, event_type, actor_user_id, actor_auth_subject, organization_id,
       subject_hash, ip_hash, target_type, target_id, request_id, trace_id, metadata
     ) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb)`,
    [
      id,
      intent.eventType,
      intent.actorUserID ?? null,
      intent.actorAuthSubject ?? null,
      intent.organizationID ?? null,
      intent.subject ? hashAuditValue(intent.subject) : null,
      hashAuditValue(ipAddress),
      bounded(intent.targetType, 60),
      bounded(intent.targetID, 255),
      bounded(request.headers.get("x-request-id"), 128),
      bounded(request.headers.get("x-trace-id"), 64),
      auditMetadata({ ...intent.metadata, ...actorMetadata(intent) }),
    ],
  );
  return { id };
}

export async function completeSecurityAudit(
  operation: SecurityAuditOperation,
  completion: SecurityAuditCompletion,
): Promise<void> {
  const result = await getServerPool().query(
    `UPDATE security_audit_operations
     SET state = 'completed', outcome = $2,
         actor_user_id = COALESCE($3, actor_user_id),
         actor_auth_subject = COALESCE($4, actor_auth_subject),
         organization_id = COALESCE($5, organization_id),
         target_type = COALESCE($6, target_type),
         target_id = COALESCE($7, target_id),
         failure_code = $8,
         completed_at = COALESCE(completed_at, now()),
         metadata = metadata || $9::jsonb
     WHERE id = $1 AND state IN ('intent', 'completed')
       AND (outcome IS NULL OR outcome = $2)`,
    [
      operation.id,
      completion.outcome,
      completion.actorUserID ?? null,
      completion.actorAuthSubject ?? null,
      completion.organizationID ?? null,
      bounded(completion.targetType, 60),
      bounded(completion.targetID, 255),
      bounded(completion.failureCode, 80),
      auditMetadata({ ...completion.metadata, ...actorMetadata(completion) }),
    ],
  );
  if (result.rowCount === 1) return;

  const current = await getServerPool().query<{
    state: string;
    outcome: string | null;
  }>("SELECT state, outcome FROM security_audit_operations WHERE id = $1", [
    operation.id,
  ]);
  const row = current.rows[0];
  if (
    row &&
    (row.state === "completed" || row.state === "finalized") &&
    row.outcome === completion.outcome
  ) {
    return;
  }
  throw new Error("SECURITY_AUDIT_OPERATION_CONFLICT");
}

export async function finalizeSecurityAudit(
  operation: SecurityAuditOperation,
  options: { allowIndeterminate?: boolean } = {},
): Promise<void> {
  const client = await getServerPool().connect();
  try {
    await client.query("BEGIN");
    const result = await client.query<{
      id: string;
      event_type: string;
      state: "intent" | "completed" | "finalized";
      outcome: SecurityAuditOutcome | null;
      actor_user_id: string | null;
      actor_auth_subject: string | null;
      organization_id: string | null;
      subject_hash: string | null;
      ip_hash: string | null;
      target_type: string | null;
      target_id: string | null;
      request_id: string | null;
      trace_id: string | null;
      metadata: Record<string, unknown>;
    }>(
      `SELECT id, event_type, state, outcome, actor_user_id, actor_auth_subject,
              organization_id, subject_hash, ip_hash, target_type, target_id,
              request_id, trace_id, metadata
       FROM security_audit_operations
       WHERE id = $1
       FOR UPDATE`,
      [operation.id],
    );
    const row = result.rows[0];
    if (!row) throw new Error("SECURITY_AUDIT_OPERATION_MISSING");
    if (row.state === "finalized") {
      await client.query("COMMIT");
      return;
    }
    if (row.state === "intent" && options.allowIndeterminate) {
      await client.query(
        `UPDATE security_audit_operations
         SET state = 'completed', outcome = 'indeterminate', completed_at = now(),
             metadata = metadata || '{"reconciliation_required":true}'::jsonb
         WHERE id = $1`,
        [operation.id],
      );
      row.state = "completed";
      row.outcome = "indeterminate";
      row.metadata = { ...row.metadata, reconciliation_required: true };
    }
    if (row.state !== "completed" || row.outcome === null) {
      throw new Error("SECURITY_AUDIT_OPERATION_INCOMPLETE");
    }

    await client.query(
      `INSERT INTO security_audit_events (
         event_type, outcome, actor_user_id, actor_auth_subject, organization_id,
         subject_hash, ip_hash, request_id, trace_id, metadata, operation_id
       ) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, $11)
       ON CONFLICT (operation_id) DO NOTHING`,
      [
        row.event_type,
        row.outcome,
        row.actor_user_id,
        row.actor_auth_subject,
        row.organization_id,
        row.subject_hash,
        row.ip_hash,
        row.request_id,
        row.trace_id,
        JSON.stringify(row.metadata),
        operation.id,
      ],
    );
    await client.query(
      `UPDATE security_audit_operations
       SET state = 'finalized', finalized_at = now()
       WHERE id = $1`,
      [operation.id],
    );
    await client.query("COMMIT");
  } catch (error) {
    await client.query("ROLLBACK").catch(() => undefined);
    throw error;
  } finally {
    client.release();
  }
}

export async function settleSecurityAudit(
  operation: SecurityAuditOperation,
  completion: SecurityAuditCompletion,
): Promise<"finalized" | "pending"> {
  try {
    await completeSecurityAudit(operation, completion);
    await finalizeSecurityAudit(operation);
    return "finalized";
  } catch (error) {
    console.error(
      JSON.stringify({
        event: "security_audit_pending",
        operation_id: operation.id,
        error_code:
          error instanceof Error
            ? error.message.slice(0, 80)
            : "AUDIT_FINALIZATION_FAILED",
      }),
    );
    return "pending";
  }
}

export function withAuditStatus(
  response: Response,
  operation: SecurityAuditOperation,
  status: "finalized" | "pending",
): Response {
  const headers = new Headers(response.headers);
  headers.set("x-security-audit-id", operation.id);
  headers.set("x-security-audit-status", status);
  return new Response(response.body, {
    status: response.status,
    statusText: response.statusText,
    headers,
  });
}

export async function runWithSecurityAudit(
  request: Request,
  intent: SecurityAuditIntent,
  operation: () => Promise<Response>,
  options?: {
    completionMetadata?: (response: {
      status: number;
      body: unknown;
    }) => Record<string, unknown>;
  },
): Promise<Response> {
  let audit: SecurityAuditOperation;
  try {
    audit = await beginSecurityAudit(request, intent);
  } catch {
    return Response.json(
      {
        error: {
          code: "AUDIT_UNAVAILABLE",
          message: "Security auditing is unavailable.",
        },
      },
      { status: 503, headers: { "cache-control": "no-store" } },
    );
  }

  let response: Response;
  try {
    response = await operation();
  } catch {
    return withAuditStatus(
      Response.json(
        {
          error: {
            code: "AUTH_OUTCOME_UNKNOWN",
            message: "The authentication operation could not be confirmed.",
          },
        },
        { status: 503, headers: { "cache-control": "no-store" } },
      ),
      audit,
      "pending",
    );
  }

  const inspected = response.clone();
  const rawBody: unknown = await inspected.json().catch(() => null);
  const body = (rawBody ?? null) as {
    user?: { id?: string };
    session?: { id?: string };
    error?: { code?: string };
  } | null;
  const outcome = securityAuditResponseOutcome(response.status);
  const actorAuthSubject =
    intent.actorAuthSubject ?? body?.user?.id ?? null;
  const sessionID = intent.sessionID ?? body?.session?.id ?? null;
  const actorResolution =
    intent.actorResolution === "system"
      ? "system"
      : actorAuthSubject
        ? "authenticated"
        : intent.actorResolution ?? "anonymous";
  const auditStatus = await settleSecurityAudit(audit, {
    outcome,
    actorUserID: intent.actorUserID ?? null,
    actorAuthSubject,
    organizationID: intent.organizationID ?? null,
    sessionID,
    actorResolution,
    failureCode: body?.error?.code?.slice(0, 80) ?? null,
    metadata: {
      http_status: response.status,
      ...(options?.completionMetadata?.({
        status: response.status,
        body: rawBody,
      }) ?? {}),
    },
  });
  return withAuditStatus(response, audit, auditStatus);
}
