import { Pool } from "pg";
import { redactAuditMetadata } from "../lib/auth/audit-metadata.ts";

const apply = process.argv.includes("--apply");
const staleArgument = process.argv.find((value) =>
  value.startsWith("--stale-minutes="),
);
const staleMinutes = Number(staleArgument?.split("=")[1] ?? "15");
if (!Number.isSafeInteger(staleMinutes) || staleMinutes < 1) {
  throw new Error("--stale-minutes must be a positive integer");
}

const databaseURL = process.env.AUTH_DATABASE_URL?.trim();
if (!databaseURL) throw new Error("AUTH_DATABASE_URL is required");

type Operation = {
  id: string;
  event_type: string;
  state: "intent" | "completed" | "finalized";
  outcome: "success" | "failure" | "denied" | "indeterminate" | null;
  actor_user_id: string | null;
  actor_auth_subject: string | null;
  organization_id: string | null;
  subject_hash: string | null;
  ip_hash: string | null;
  request_id: string | null;
  trace_id: string | null;
  metadata: Record<string, unknown>;
  stale: boolean;
};

const pool = new Pool({ connectionString: databaseURL });
const client = await pool.connect();
const finalized: string[] = [];
const indeterminate: string[] = [];
const remaining: string[] = [];
const pendingOwned: string[] = [];
const staleTrusted: string[] = [];
const ownedPending: Array<{
  id: string;
  owner: string;
  stale: boolean;
}> = [];

try {
  await client.query(
    "SELECT pg_advisory_lock(hashtextextended('p84e1r4:audit-reconcile', 0))",
  );
  await client.query("BEGIN");
  const pending = await client.query<Operation>(
    `SELECT id, event_type, state, outcome, actor_user_id, actor_auth_subject,
            organization_id, subject_hash, ip_hash, request_id, trace_id, metadata,
            started_at < now() - ($1::int * interval '1 minute') AS stale
     FROM security_audit_operations
     WHERE state IN ('intent', 'completed')
     ORDER BY started_at
     FOR UPDATE SKIP LOCKED`,
    [staleMinutes],
  );

  for (const operation of pending.rows) {
    if (operation.metadata.reconciliation_strategy === "trusted_script") {
      remaining.push(operation.id);
      ownedPending.push({
        id: operation.id,
        owner:
          typeof operation.metadata.script === "string"
            ? operation.metadata.script
            : "unknown-trusted-script",
        stale: operation.stale,
      });
      if (operation.stale) {
        staleTrusted.push(operation.id);
      } else {
        pendingOwned.push(operation.id);
      }
      continue;
    }
    if (operation.state === "intent") {
      if (!operation.stale) {
        remaining.push(operation.id);
        continue;
      }
      indeterminate.push(operation.id);
      if (!apply) continue;
      operation.state = "completed";
      operation.outcome = "indeterminate";
      operation.metadata = {
        ...operation.metadata,
        reconciliation_required: true,
      };
      await client.query(
        `UPDATE security_audit_operations
         SET state = 'completed', outcome = 'indeterminate', completed_at = now(),
             metadata = metadata || '{"reconciliation_required":true}'::jsonb
         WHERE id = $1`,
        [operation.id],
      );
    }
    if (!apply) continue;
    await client.query(
      `INSERT INTO security_audit_events (
         event_type, outcome, actor_user_id, actor_auth_subject, organization_id,
         subject_hash, ip_hash, request_id, trace_id, metadata, operation_id
       ) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, $11)
       ON CONFLICT (operation_id) DO NOTHING`,
      [
        operation.event_type,
        operation.outcome,
        operation.actor_user_id,
        operation.actor_auth_subject,
        operation.organization_id,
        operation.subject_hash,
        operation.ip_hash,
        operation.request_id,
        operation.trace_id,
        JSON.stringify(redactAuditMetadata(operation.metadata)),
        operation.id,
      ],
    );
    await client.query(
      `UPDATE security_audit_operations
       SET state = 'finalized', finalized_at = now()
       WHERE id = $1`,
      [operation.id],
    );
    finalized.push(operation.id);
  }

  await client.query(apply ? "COMMIT" : "ROLLBACK");
  process.stdout.write(
    `${JSON.stringify({
      mode: apply ? "apply" : "check",
      stale_minutes: staleMinutes,
      finalized,
      indeterminate,
      remaining,
      pending_owned: pendingOwned,
      stale_trusted: staleTrusted,
      owned_pending: ownedPending,
    })}\n`,
  );
  if (
    remaining.length > 0 ||
    (!apply && indeterminate.length > 0)
  ) {
    process.exitCode = 1;
  }
} catch (error) {
  await client.query("ROLLBACK").catch(() => undefined);
  throw error;
} finally {
  await client.query("SELECT pg_advisory_unlock_all()").catch(() => undefined);
  client.release();
  await pool.end();
}
