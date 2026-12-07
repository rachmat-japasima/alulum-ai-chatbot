import type { PoolClient } from "pg";

import { trustedRecordID } from "./trusted-audit.ts";

export type RecoveryBinding = {
  id: string;
  operation_id: string | null;
  target_user_id: string;
  target_auth_user_id: string;
  organization_id: string;
  state: "preparing" | "credential_cleared" | "completed" | "failed";
};

export type RecoveryNotification = {
  id: string;
  operation_id: string;
  recovery_action_id: string;
  target_auth_user_id: string;
  state: "pending" | "delivered" | "failed";
  attempt_count: number;
  last_error_code: string | null;
};

export function recoveryActionID(operationID: string): string {
  return trustedRecordID("break-glass-recovery-action", operationID);
}

export function recoveryNotificationID(operationID: string): string {
  return trustedRecordID("break-glass-notification", operationID);
}

export async function getRecoveryBinding(
  client: PoolClient,
  operationID: string,
): Promise<RecoveryBinding | null> {
  const result = await client.query<RecoveryBinding>(
    `SELECT id, operation_id, target_user_id, target_auth_user_id,
            organization_id, state
     FROM auth_recovery_actions
     WHERE action = 'break_glass_mfa_reset'
       AND (operation_id = $1 OR (operation_id IS NULL AND id = $2))
     ORDER BY (operation_id = $1) DESC`,
    [operationID, recoveryActionID(operationID)],
  );
  if (result.rows.length > 1) {
    throw new Error("RECOVERY_OPERATION_BINDING_AMBIGUOUS");
  }
  return result.rows[0] ?? null;
}

export async function hasUnresolvedLegacyRecoveryBinding(
  client: PoolClient,
  operationID: string,
  targetUserID: string,
): Promise<boolean> {
  const result = await client.query(
    `SELECT 1
     FROM auth_recovery_actions
     WHERE action = 'break_glass_mfa_reset'
       AND target_user_id = $1
       AND operation_id IS NULL
       AND id <> $2
     LIMIT 1`,
    [targetUserID, recoveryActionID(operationID)],
  );
  return result.rowCount !== 0;
}

export async function createRecoveryBinding(
  client: PoolClient,
  input: {
    operationID: string;
    targetUserID: string;
    targetAuthUserID: string;
    organizationID: string;
    reason: string;
  },
): Promise<RecoveryBinding> {
  const id = recoveryActionID(input.operationID);
  await client.query(
    `INSERT INTO auth_recovery_actions (
       id, operation_id, target_user_id, target_auth_user_id, requested_by,
       organization_id, action, state, reason
     ) VALUES ($1, $2, $3, $4, $3, $5, 'break_glass_mfa_reset',
               'preparing', $6)
     ON CONFLICT DO NOTHING`,
    [
      id,
      input.operationID,
      input.targetUserID,
      input.targetAuthUserID,
      input.organizationID,
      input.reason,
    ],
  );
  const binding = await getRecoveryBinding(client, input.operationID);
  if (
    !binding ||
    binding.id !== id ||
    binding.target_user_id !== input.targetUserID ||
    binding.target_auth_user_id !== input.targetAuthUserID ||
    binding.organization_id !== input.organizationID
  ) {
    throw new Error("RECOVERY_OPERATION_ACCOUNT_BINDING_CONFLICT");
  }
  return binding;
}

export async function advanceRecoveryBinding(
  client: PoolClient,
  bindingID: string,
  from: RecoveryBinding["state"],
  to: RecoveryBinding["state"],
): Promise<void> {
  const result = await client.query(
    `UPDATE auth_recovery_actions
     SET state = $3::varchar,
         completed_at = CASE WHEN $3::varchar = 'completed' THEN now() ELSE completed_at END
     WHERE id = $1 AND state = $2`,
    [bindingID, from, to],
  );
  if (result.rowCount !== 1) {
    throw new Error("RECOVERY_OPERATION_STATE_CONFLICT");
  }
}

export async function getRecoveryNotification(
  client: PoolClient,
  operationID: string,
): Promise<RecoveryNotification | null> {
  const result = await client.query<RecoveryNotification>(
    `SELECT id, operation_id, recovery_action_id, target_auth_user_id,
            state, attempt_count, last_error_code
     FROM recovery_notification_outbox
     WHERE operation_id = $1`,
    [operationID],
  );
  return result.rows[0] ?? null;
}

export async function ensureRecoveryNotification(
  client: PoolClient,
  operationID: string,
  recoveryAction: string,
  targetAuthUserID: string,
): Promise<RecoveryNotification> {
  await client.query(
    `INSERT INTO recovery_notification_outbox (
       id, operation_id, recovery_action_id, target_auth_user_id,
       notification_type, state
     ) VALUES ($1, $2, $3, $4, 'password_reset', 'pending')
     ON CONFLICT DO NOTHING`,
    [
      recoveryNotificationID(operationID),
      operationID,
      recoveryAction,
      targetAuthUserID,
    ],
  );
  const notification = await getRecoveryNotification(client, operationID);
  if (!notification) throw new Error("RECOVERY_NOTIFICATION_INTENT_MISSING");
  return notification;
}

export async function beginNotificationAttempt(
  client: PoolClient,
  operationID: string,
): Promise<void> {
  const result = await client.query(
    `UPDATE recovery_notification_outbox
     SET state = 'pending', attempt_count = attempt_count + 1,
         last_error_code = NULL, next_attempt_at = NULL
     WHERE operation_id = $1 AND state IN ('pending', 'failed')`,
    [operationID],
  );
  if (result.rowCount !== 1) {
    throw new Error("RECOVERY_NOTIFICATION_STATE_CONFLICT");
  }
}

export async function completeNotificationAttempt(
  client: PoolClient,
  operationID: string,
  errorCode?: string,
): Promise<void> {
  await client.query(
    `UPDATE recovery_notification_outbox
     SET state = CASE WHEN $2::text IS NULL THEN 'delivered' ELSE 'failed' END,
         last_error_code = $2,
         delivered_at = CASE WHEN $2::text IS NULL THEN now() ELSE delivered_at END,
         next_attempt_at = CASE WHEN $2::text IS NULL THEN NULL ELSE now() + interval '5 minutes' END
     WHERE operation_id = $1`,
    [operationID, errorCode?.slice(0, 80) ?? null],
  );
}
