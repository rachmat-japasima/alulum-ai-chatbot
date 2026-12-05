import { randomBytes, timingSafeEqual } from "node:crypto";

import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";
import {
  advanceTrustedAudit,
  beginTrustedAudit,
  finalizeTrustedAudit,
  getTrustedAudit,
  trustedAuditFingerprint,
  trustedAuditIdempotencyKey,
  trustedAuditOperationID,
  trustedRecordID,
} from "../lib/auth/trusted-audit.ts";

function required(name: string): string {
  const value = process.env[name]?.trim();
  if (!value) throw new Error(`${name} is required`);
  return value;
}

function tokensMatch(supplied: string, expected: string): boolean {
  const suppliedBytes = Buffer.from(supplied);
  const expectedBytes = Buffer.from(expected);
  return (
    suppliedBytes.length === expectedBytes.length &&
    timingSafeEqual(suppliedBytes, expectedBytes)
  );
}

function validUUID(value: string): boolean {
  return /^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/iu.test(
    value,
  );
}

const supplied = required("AUTH_RECOVERY_TOKEN_SUPPLIED");
const expected = required("AUTH_RECOVERY_TOKEN_EXPECTED");
if (expected.length < 32 || !tokensMatch(supplied, expected)) {
  throw new Error("RECOVERY_FORBIDDEN");
}
if (process.env.AUTH_RECOVERY_CONFIRM !== "RESET_SUPER_ADMIN_MFA") {
  throw new Error("RECOVERY_CONFIRMATION_REQUIRED");
}
const email = required("AUTH_RECOVERY_EMAIL").toLowerCase();
const recoveryOperationID = required("AUTH_RECOVERY_OPERATION_ID");
if (!validUUID(recoveryOperationID)) {
  throw new Error("AUTH_RECOVERY_OPERATION_ID is invalid");
}
const reason =
  process.env.AUTH_RECOVERY_REASON?.trim() ||
  "Offline Super Admin MFA break-glass recovery";
if (reason.length < 10 || reason.length > 500) {
  throw new Error("AUTH_RECOVERY_REASON is invalid");
}

const { auth, pool } = createAppAuth(readAppAuthConfig());
const client = await pool.connect();
let inTransaction = false;

try {
  const target = await client.query<{
    application_user_id: string;
    auth_user_id: string;
    organization_id: string;
  }>(
    `SELECT users.id AS application_user_id, users.auth_user_id, users.organization_id
     FROM users
     JOIN organizations ON organizations.id = users.organization_id
     JOIN user_role_assignments ON user_role_assignments.user_id = users.id
     JOIN roles ON roles.id = user_role_assignments.role_id
     WHERE lower(users.email) = $1
       AND users.status = 'active' AND users.deleted_at IS NULL
       AND organizations.status = 'active'
       AND user_role_assignments.status = 'active'
       AND user_role_assignments.scope_type = 'system'
       AND roles.key = 'super_admin'
     ORDER BY user_role_assignments.created_at
     LIMIT 1`,
    [email],
  );
  const targetRow = target.rows[0];
  if (!targetRow?.auth_user_id) throw new Error("RECOVERY_TARGET_NOT_FOUND");

  const lockKey = `p84e1r2:break-glass:${targetRow.auth_user_id}`;
  await client.query(
    "SELECT pg_advisory_lock(hashtextextended($1, 0))",
    [lockKey],
  );

  const idempotencyKey = trustedAuditIdempotencyKey(
    "break-glass-super-admin-mfa",
    `${recoveryOperationID}:${targetRow.auth_user_id}`,
  );
  const operationID = trustedAuditOperationID(
    "system.break_glass_mfa_reset",
    idempotencyKey,
  );
  let audit = await getTrustedAudit(client, operationID);
  const recoveryID = trustedRecordID(
    "break-glass-recovery-action",
    recoveryOperationID,
  );

  const context = await auth.$context;
  const account = await context.internalAdapter.findCredentialAccount(
    targetRow.auth_user_id,
  );
  const currentCredentialVersion = account?.password
    ? trustedAuditFingerprint("credential", account.password)
    : "missing";

  if (audit?.state === "finalized" && audit.outcome === "success") {
    if (audit.metadata.after_version !== currentCredentialVersion) {
      throw new Error("RECOVERY_FINALIZED_STATE_MISMATCH");
    }
    const completed = await client.query<{ id: string }>(
      "SELECT id FROM auth_recovery_actions WHERE id = $1 AND state = 'completed'",
      [recoveryID],
    );
    if (!completed.rows[0]) {
      throw new Error("RECOVERY_FINALIZED_STATE_MISMATCH");
    }
    process.stdout.write(
      `super_admin_recovery_completed=true resumed=true recovery_action_id=${recoveryID}\n`,
    );
    client.release();
    await pool.end();
    process.exit(0);
  }

  if (!audit) {
    await client.query("BEGIN");
    inTransaction = true;
    audit = await beginTrustedAudit(client, {
      eventType: "system.break_glass_mfa_reset",
      idempotencyKey,
      script: "recover-super-admin-mfa",
      actorUserID: targetRow.application_user_id,
      actorAuthSubject: targetRow.auth_user_id,
      organizationID: targetRow.organization_id,
      subject: email,
      targetType: "application_user",
      targetID: targetRow.application_user_id,
      metadata: { recovery_action_id: recoveryID, break_glass: true },
    });
    await client.query("COMMIT");
    inTransaction = false;
  }

  let mustMutateCredential = true;
  const beforeCredentialVersion =
    typeof audit.metadata.before_version === "string"
      ? audit.metadata.before_version
      : currentCredentialVersion;
  let afterCredentialVersion =
    typeof audit.metadata.after_version === "string"
      ? audit.metadata.after_version
      : null;
  let passwordHash: string | null = null;

  if (
    audit.metadata.lifecycle_phase === "credential_prepared" &&
    afterCredentialVersion
  ) {
    if (currentCredentialVersion === afterCredentialVersion) {
      mustMutateCredential = false;
    } else if (currentCredentialVersion !== beforeCredentialVersion) {
      throw new Error("RECOVERY_CREDENTIAL_STATE_UNRECOGNIZED");
    }
  }

  if (mustMutateCredential) {
    const temporaryPassword = `Tmp-${randomBytes(48).toString("base64url")}`;
    passwordHash = await context.password.hash(temporaryPassword);
    afterCredentialVersion = trustedAuditFingerprint(
      "credential",
      passwordHash,
    );
    await client.query("BEGIN");
    inTransaction = true;
    await advanceTrustedAudit(client, audit, "credential_prepared", {
      before_version: beforeCredentialVersion,
      after_version: afterCredentialVersion,
    });
    await client.query("COMMIT");
    inTransaction = false;

    if (account) {
      await context.internalAdapter.updateAccount(account.id, {
        password: passwordHash,
      });
    } else {
      await context.internalAdapter.linkAccount({
        userId: targetRow.auth_user_id,
        providerId: "credential",
        accountId: targetRow.auth_user_id,
        password: passwordHash,
      });
    }
  }

  const verifiedAccount = await context.internalAdapter.findCredentialAccount(
    targetRow.auth_user_id,
  );
  const verifiedVersion = verifiedAccount?.password
    ? trustedAuditFingerprint("credential", verifiedAccount.password)
    : "missing";
  if (!afterCredentialVersion || verifiedVersion !== afterCredentialVersion) {
    throw new Error("RECOVERY_CREDENTIAL_MUTATION_UNCONFIRMED");
  }

  await client.query("BEGIN");
  inTransaction = true;
  const lockedTarget = await client.query<{
    application_user_id: string;
    auth_user_id: string;
    organization_id: string;
  }>(
    `SELECT users.id AS application_user_id, users.auth_user_id, users.organization_id
     FROM users
     JOIN organizations ON organizations.id = users.organization_id
     JOIN user_role_assignments ON user_role_assignments.user_id = users.id
     JOIN roles ON roles.id = user_role_assignments.role_id
     WHERE users.id = $1
       AND users.auth_user_id = $2
       AND users.status = 'active' AND users.deleted_at IS NULL
       AND organizations.status = 'active'
       AND user_role_assignments.status = 'active'
       AND user_role_assignments.scope_type = 'system'
       AND roles.key = 'super_admin'
     FOR UPDATE OF users`,
    [targetRow.application_user_id, targetRow.auth_user_id],
  );
  if (!lockedTarget.rows[0]) throw new Error("RECOVERY_TARGET_CHANGED");

  await client.query('DELETE FROM auth.session WHERE "userId" = $1', [
    targetRow.auth_user_id,
  ]);
  await client.query('DELETE FROM auth."twoFactor" WHERE "userId" = $1', [
    targetRow.auth_user_id,
  ]);
  await client.query(
    'UPDATE auth."user" SET "twoFactorEnabled" = false, "updatedAt" = now() WHERE id = $1',
    [targetRow.auth_user_id],
  );
  await client.query(
    `UPDATE users SET auth_onboarding_completed_at = NULL, updated_at = now()
     WHERE id = $1`,
    [targetRow.application_user_id],
  );
  await client.query(
    `INSERT INTO auth_recovery_actions (
       id, target_user_id, target_auth_user_id, requested_by, organization_id,
       action, state, reason, completed_at
     ) VALUES ($1, $2, $3, $2, $4, 'break_glass_mfa_reset', 'completed', $5, now())
     ON CONFLICT (id) DO NOTHING`,
    [
      recoveryID,
      targetRow.application_user_id,
      targetRow.auth_user_id,
      targetRow.organization_id,
      reason,
    ],
  );
  const recovery = await client.query<{ id: string }>(
    `SELECT id FROM auth_recovery_actions
     WHERE id = $1 AND target_user_id = $2 AND target_auth_user_id = $3
       AND action = 'break_glass_mfa_reset' AND state = 'completed'`,
    [recoveryID, targetRow.application_user_id, targetRow.auth_user_id],
  );
  if (!recovery.rows[0]) throw new Error("RECOVERY_AUDIT_FAILED");

  await finalizeTrustedAudit(client, audit, {
    outcome: "success",
    phase: "recovery_completed",
    actorUserID: targetRow.application_user_id,
    actorAuthSubject: targetRow.auth_user_id,
    organizationID: targetRow.organization_id,
    targetType: "application_user",
    targetID: targetRow.application_user_id,
    metadata: { recovery_action_id: recoveryID, break_glass: true },
  });
  await client.query("COMMIT");
  inTransaction = false;

  try {
    await auth.api.requestPasswordReset({
      body: { email, redirectTo: "/reset-password" },
    });
  } catch (error) {
    process.stdout.write(
      `super_admin_recovery_committed=true recovery_action_id=${recoveryID} password_reset_email=failed audit_state=finalized\n`,
    );
    throw error;
  }
  process.stdout.write(
    `super_admin_recovery_completed=true recovery_action_id=${recoveryID}\n`,
  );
} catch (error) {
  if (inTransaction) {
    await client.query("ROLLBACK").catch(() => undefined);
  }
  throw error;
} finally {
  await client.query("SELECT pg_advisory_unlock_all()").catch(() => undefined);
  client.release();
  await pool.end();
}
