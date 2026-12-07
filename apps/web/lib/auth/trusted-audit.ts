import { createHash, createHmac } from "node:crypto";

import type { PoolClient } from "pg";

import { redactAuditMetadata } from "./audit-metadata.ts";

export type TrustedAuditState = "intent" | "completed" | "finalized";
export type TrustedAuditOutcome =
  | "success"
  | "failure"
  | "denied"
  | "indeterminate";

export type TrustedAuditOperation = {
  id: string;
  event_type: string;
  state: TrustedAuditState;
  outcome: TrustedAuditOutcome | null;
  actor_user_id: string | null;
  actor_auth_subject: string | null;
  organization_id: string | null;
  subject_hash: string | null;
  target_type: string | null;
  target_id: string | null;
  failure_code: string | null;
  metadata: Record<string, unknown>;
};

export type TrustedAuditIdentityVersion =
  | "sha256-v1"
  | "legacy-hmac"
  | "unsupported";

export type TrustedAuditIntent = {
  eventType: string;
  idempotencyKey: string;
  script: string;
  actorUserID?: string | null;
  actorAuthSubject?: string | null;
  organizationID?: string | null;
  actorResolution?: "system" | "authenticated";
  sessionID?: string | null;
  subject?: string | null;
  targetType?: string | null;
  targetID?: string | null;
  metadata?: Record<string, unknown>;
};

export type TrustedAuditCompletion = {
  outcome: TrustedAuditOutcome;
  phase: string;
  actorUserID?: string | null;
  actorAuthSubject?: string | null;
  organizationID?: string | null;
  targetType?: string | null;
  targetID?: string | null;
  failureCode?: string | null;
  metadata?: Record<string, unknown>;
};

function requiredSecret(): string {
  const secret = process.env.BETTER_AUTH_SECRET?.trim();
  if (!secret) throw new Error("BETTER_AUTH_SECRET is required");
  return secret;
}

function bounded(value: string | null | undefined, maximum: number) {
  return value?.slice(0, maximum) ?? null;
}

function metadataJSON(value: Record<string, unknown> | undefined) {
  return JSON.stringify(redactAuditMetadata(value ?? {}));
}

function auditSubject(value: string): string {
  return createHmac("sha256", requiredSecret()).update(value).digest("hex");
}

export function classifyTrustedAuditIdentity(
  operation: TrustedAuditOperation,
  currentOperationID: string,
): TrustedAuditIdentityVersion {
  const version = operation.metadata.operation_identity_version;
  if (version === "sha256-v1") {
    return operation.id === currentOperationID ? "sha256-v1" : "unsupported";
  }
  if (version === undefined || version === null) {
    return operation.id === currentOperationID ? "unsupported" : "legacy-hmac";
  }
  return "unsupported";
}

export function trustedAuditIdempotencyKey(
  namespace: string,
  value: string,
): string {
  // Retry continuity must survive application-secret rotation.
  return createHash("sha256")
    .update(`${namespace}\0${value}`)
    .digest("hex");
}

export function trustedAuditFingerprint(namespace: string, value: string): string {
  return trustedAuditIdempotencyKey(`fingerprint:${namespace}`, value);
}

export function legacyTrustedAuditFingerprint(
  secret: string,
  namespace: string,
  value: string,
): string {
  return createHmac("sha256", secret)
    .update(`fingerprint:${namespace}\0${value}`)
    .digest("hex");
}

export function trustedRecordID(namespace: string, value: string): string {
  const bytes = createHash("sha256")
    .update(`${namespace}\0${value}`)
    .digest()
    .subarray(0, 16);
  bytes[6] = (bytes[6] & 0x0f) | 0x50;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = bytes.toString("hex");
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

export function trustedAuditOperationID(
  eventType: string,
  idempotencyKey: string,
): string {
  return trustedRecordID("security-audit-operation", `${eventType}\0${idempotencyKey}`);
}

export async function getTrustedAudit(
  client: PoolClient,
  id: string,
): Promise<TrustedAuditOperation | null> {
  const result = await client.query<TrustedAuditOperation>(
    `SELECT id, event_type, state, outcome, actor_user_id, actor_auth_subject,
            organization_id, subject_hash, target_type, target_id, failure_code, metadata
     FROM security_audit_operations
     WHERE id = $1`,
    [id],
  );
  return result.rows[0] ?? null;
}

export async function beginTrustedAudit(
  client: PoolClient,
  intent: TrustedAuditIntent,
): Promise<TrustedAuditOperation> {
  const id = trustedAuditOperationID(intent.eventType, intent.idempotencyKey);
  const idempotencyKeyHash = trustedAuditFingerprint(
    "idempotency-key",
    intent.idempotencyKey,
  );
  await client.query(
    `INSERT INTO security_audit_operations (
       id, event_type, actor_user_id, actor_auth_subject, organization_id,
       subject_hash, target_type, target_id, metadata
     ) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb)
     ON CONFLICT (id) DO NOTHING`,
    [
      id,
      intent.eventType,
      intent.actorUserID ?? null,
      intent.actorAuthSubject ?? null,
      intent.organizationID ?? null,
      intent.subject ? auditSubject(intent.subject) : null,
      bounded(intent.targetType, 60),
      bounded(intent.targetID, 255),
      metadataJSON({
        ...intent.metadata,
        ...(intent.sessionID ? { session_id: intent.sessionID } : {}),
        actor_resolution: intent.actorResolution ?? "system",
        operation_identity_version: "sha256-v1",
        idempotency_key_hash: idempotencyKeyHash,
        lifecycle_phase: "intent_recorded",
        reconciliation_strategy: "trusted_script",
        script: intent.script,
      }),
    ],
  );
  const operation = await getTrustedAudit(client, id);
  if (
    !operation ||
    operation.event_type !== intent.eventType ||
    operation.metadata.idempotency_key_hash !== idempotencyKeyHash
  ) {
    throw new Error("SECURITY_AUDIT_OPERATION_CONFLICT");
  }
  if (classifyTrustedAuditIdentity(operation, id) !== "sha256-v1") {
    throw new Error("SECURITY_AUDIT_OPERATION_VERSION_UNSUPPORTED");
  }
  return operation;
}

export async function advanceTrustedAudit(
  client: PoolClient,
  operation: TrustedAuditOperation,
  phase: string,
  metadata: Record<string, unknown> = {},
): Promise<void> {
  const result = await client.query(
    `UPDATE security_audit_operations
     SET metadata = metadata || $2::jsonb
     WHERE id = $1 AND state IN ('intent', 'completed')`,
    [operation.id, metadataJSON({ ...metadata, lifecycle_phase: phase })],
  );
  if (result.rowCount === 1) {
    operation.metadata = { ...operation.metadata, ...metadata, lifecycle_phase: phase };
    return;
  }
  const current = await getTrustedAudit(client, operation.id);
  if (current?.state === "finalized") return;
  throw new Error("SECURITY_AUDIT_OPERATION_INCOMPLETE");
}

async function completeTrustedAudit(
  client: PoolClient,
  operation: TrustedAuditOperation,
  completion: TrustedAuditCompletion,
): Promise<void> {
  const result = await client.query(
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
      metadataJSON({
        ...completion.metadata,
        lifecycle_phase: completion.phase,
      }),
    ],
  );
  if (result.rowCount === 1) {
    const current = await getTrustedAudit(client, operation.id);
    if (current) Object.assign(operation, current);
    return;
  }
  const current = await getTrustedAudit(client, operation.id);
  if (
    current &&
    (current.state === "completed" || current.state === "finalized") &&
    current.outcome === completion.outcome
  ) {
    Object.assign(operation, current);
    return;
  }
  throw new Error("SECURITY_AUDIT_OPERATION_CONFLICT");
}

export async function finalizeTrustedAudit(
  client: PoolClient,
  operation: TrustedAuditOperation,
  completion: TrustedAuditCompletion,
): Promise<void> {
  await completeTrustedAudit(client, operation, completion);
  const selected = await client.query<TrustedAuditOperation>(
    `SELECT id, event_type, state, outcome, actor_user_id, actor_auth_subject,
            organization_id, subject_hash, target_type, target_id, failure_code, metadata
     FROM security_audit_operations
     WHERE id = $1
     FOR UPDATE`,
    [operation.id],
  );
  const current = selected.rows[0];
  if (!current) throw new Error("SECURITY_AUDIT_OPERATION_MISSING");
  if (current.state === "finalized") {
    Object.assign(operation, current);
    return;
  }
  if (current.state !== "completed" || current.outcome === null) {
    throw new Error("SECURITY_AUDIT_OPERATION_INCOMPLETE");
  }
  await client.query(
    `INSERT INTO security_audit_events (
       event_type, outcome, actor_user_id, actor_auth_subject, organization_id,
       subject_hash, metadata, operation_id
     ) VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8)
     ON CONFLICT (operation_id) DO NOTHING`,
    [
      current.event_type,
      current.outcome,
      current.actor_user_id,
      current.actor_auth_subject,
      current.organization_id,
      current.subject_hash,
      JSON.stringify(current.metadata),
      operation.id,
    ],
  );
  await client.query(
    `UPDATE security_audit_operations
     SET state = 'finalized', finalized_at = now(),
         metadata = metadata || '{"lifecycle_phase":"finalized"}'::jsonb
     WHERE id = $1`,
    [operation.id],
  );
  const finalized = await getTrustedAudit(client, operation.id);
  if (!finalized) throw new Error("SECURITY_AUDIT_OPERATION_MISSING");
  Object.assign(operation, finalized);
}
