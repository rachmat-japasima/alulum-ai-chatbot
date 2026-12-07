import { randomBytes, timingSafeEqual } from "node:crypto";
import { appendFileSync } from "node:fs";

import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";
import { sendSecurityEmail } from "../lib/auth/email.ts";
import {
  advanceRecoveryBinding,
  beginNotificationAttempt,
  completeNotificationAttempt,
  createRecoveryBinding,
  ensureRecoveryNotification,
  getRecoveryBinding,
  getRecoveryNotification,
  hasUnresolvedLegacyRecoveryBinding,
  recoveryActionID,
  type RecoveryBinding,
} from "../lib/auth/recovery-outbox.ts";
import {
  advanceTrustedAudit,
  beginTrustedAudit,
  classifyTrustedAuditIdentity,
  finalizeTrustedAudit,
  getTrustedAudit,
  legacyTrustedAuditFingerprint,
  trustedAuditFingerprint,
  trustedAuditIdempotencyKey,
  trustedAuditOperationID,
  type TrustedAuditOperation,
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

function credentialVersion(
  operationID: string,
  authUserID: string,
  passwordHash: string,
): string {
  return trustedAuditFingerprint(
    "recovery-credential",
    `${operationID}:${authUserID}:${passwordHash}`,
  );
}

type RecoveryTarget = {
  application_user_id: string;
  auth_user_id: string;
  organization_id: string;
};

const RECOVERY_EVENT_TYPE = "system.break_glass_mfa_reset";
const LEGACY_RECOVERY_REQUIRES_RECONCILIATION =
  "LEGACY_RECOVERY_OPERATION_REQUIRES_RECONCILIATION";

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

const authConfig = readAppAuthConfig();
const { auth, pool } = createAppAuth(authConfig);
const client = await pool.connect();
let inTransaction = false;

function traceRecoveryPhase(phase: string) {
  const tracePath = process.env.AUTH_RECOVERY_TEST_TRACE_PATH;
  if (process.env.AUTH_E2E_TEST_MODE !== "true" || !tracePath) return;
  appendFileSync(
    tracePath,
    `${JSON.stringify({ operation_id: recoveryOperationID, phase })}\n`,
    { mode: 0o600 },
  );
}

function assertRecoveryOwnership(
  operation: TrustedAuditOperation,
  target: RecoveryTarget,
) {
  if (
    operation.event_type !== RECOVERY_EVENT_TYPE ||
    operation.target_type !== "application_user" ||
    operation.actor_user_id !== target.application_user_id ||
    operation.target_id !== target.application_user_id ||
    operation.actor_auth_subject !== target.auth_user_id ||
    operation.organization_id !== target.organization_id
  ) {
    throw new Error("RECOVERY_OPERATION_BOUND_TO_DIFFERENT_IDENTITY");
  }
}

function assertRecoveryBinding(
  binding: RecoveryBinding,
  target: RecoveryTarget,
) {
  if (
    binding.target_user_id !== target.application_user_id ||
    binding.target_auth_user_id !== target.auth_user_id ||
    binding.organization_id !== target.organization_id
  ) {
    throw new Error("RECOVERY_OPERATION_BOUND_TO_DIFFERENT_ACCOUNT");
  }
}

function assertRecoveryNotification(
  notification: Awaited<ReturnType<typeof getRecoveryNotification>>,
  binding: RecoveryBinding | null,
  target: RecoveryTarget,
) {
  if (!notification) return;
  if (
    !binding ||
    notification.operation_id !== recoveryOperationID ||
    notification.recovery_action_id !== binding.id ||
    notification.target_auth_user_id !== target.auth_user_id
  ) {
    throw new Error("LEGACY_RECOVERY_OUTBOX_MISMATCH");
  }
}

async function getRecoveryAuditCandidates(
  currentOperationID: string,
): Promise<TrustedAuditOperation[]> {
  const candidates = new Map<string, TrustedAuditOperation>();
  const current = await getTrustedAudit(client, currentOperationID);
  if (current) candidates.set(current.id, current);
  const matched = await client.query<TrustedAuditOperation>(
    `SELECT id, event_type, state, outcome, actor_user_id, actor_auth_subject,
            organization_id, subject_hash, target_type, target_id, failure_code, metadata
     FROM security_audit_operations
     WHERE event_type = $3
       AND (
         metadata->>'recovery_operation_id' = $1
         OR metadata->>'recovery_action_id' = $2
       )
     ORDER BY started_at, id`,
    [
      recoveryOperationID,
      recoveryActionID(recoveryOperationID),
      RECOVERY_EVENT_TYPE,
    ],
  );
  for (const operation of matched.rows) candidates.set(operation.id, operation);
  return [...candidates.values()];
}

function legacyCredentialVersions(
  operation: TrustedAuditOperation,
  targetAuthUserID: string,
  passwordHash: string,
): string[] {
  const secrets = [
    ...new Set([
      authConfig.secret,
      ...(authConfig.secrets?.map(({ value }) => value) ?? []),
    ]),
  ];
  if (operation.metadata.recovery_operation_id === recoveryOperationID) {
    return secrets.map((secret) =>
      legacyTrustedAuditFingerprint(
        secret,
        "recovery-credential",
        `${recoveryOperationID}:${targetAuthUserID}:${passwordHash}`,
      ),
    );
  }
  if (
    operation.metadata.recovery_action_id ===
    recoveryActionID(recoveryOperationID)
  ) {
    return secrets.map((secret) =>
      legacyTrustedAuditFingerprint(secret, "credential", passwordHash),
    );
  }
  return [];
}

async function resumeCompletedLegacyRecovery(
  audit: TrustedAuditOperation,
  binding: RecoveryBinding | null,
  notification: Awaited<ReturnType<typeof getRecoveryNotification>>,
  target: RecoveryTarget,
): Promise<void> {
  if (
    (audit.state !== "completed" && audit.state !== "finalized") ||
    audit.outcome !== "success" ||
    !binding ||
    binding.state !== "completed"
  ) {
    throw new Error(LEGACY_RECOVERY_REQUIRES_RECONCILIATION);
  }
  assertRecoveryBinding(binding, target);
  assertRecoveryNotification(notification, binding, target);
  if (!notification) throw new Error("LEGACY_RECOVERY_OUTBOX_MISSING");
  if (
    audit.metadata.recovery_action_id !== undefined &&
    audit.metadata.recovery_action_id !== binding.id
  ) {
    throw new Error("LEGACY_RECOVERY_ACTION_MISMATCH");
  }
  const expectedCredentialVersion = audit.metadata.after_version;
  if (typeof expectedCredentialVersion !== "string") {
    throw new Error("LEGACY_RECOVERY_CREDENTIAL_VERSION_MISSING");
  }
  const context = await auth.$context;
  const account = await context.internalAdapter.findCredentialAccount(
    target.auth_user_id,
  );
  if (
    !account?.password ||
    !legacyCredentialVersions(
      audit,
      target.auth_user_id,
      account.password,
    ).includes(expectedCredentialVersion)
  ) {
    throw new Error("LEGACY_RECOVERY_CREDENTIAL_STATE_MISMATCH");
  }
  if (audit.state === "finalized") {
    const finalized = await client.query(
      "SELECT 1 FROM security_audit_events WHERE operation_id = $1",
      [audit.id],
    );
    if (!finalized.rows[0]) {
      throw new Error("LEGACY_RECOVERY_AUDIT_EVIDENCE_MISSING");
    }
  } else {
    await client.query("BEGIN");
    inTransaction = true;
    await finalizeTrustedAudit(client, audit, {
      outcome: "success",
      phase: "recovery_completed",
      actorUserID: target.application_user_id,
      actorAuthSubject: target.auth_user_id,
      organizationID: target.organization_id,
      targetType: "application_user",
      targetID: target.application_user_id,
      metadata: {
        recovery_action_id: binding.id,
        notification_id: notification.id,
        break_glass: true,
      },
    });
    await client.query("COMMIT");
    inTransaction = false;
  }
  const notificationState = await deliverNotification(
    recoveryOperationID,
    target.auth_user_id,
  );
  if (notificationState === "failed") {
    process.stdout.write(
      "super_admin_recovery_committed=true resumed=true notification_state=failed\n",
    );
    throw new Error("RECOVERY_NOTIFICATION_DELIVERY_FAILED");
  }
}

async function rejectRecovery(
  audit: TrustedAuditOperation | null,
  targetRow: {
    application_user_id: string;
    auth_user_id: string;
    organization_id: string;
  },
  code: string,
): Promise<never> {
  await client.query("BEGIN");
  inTransaction = true;
  if (
    audit &&
    audit.state === "intent" &&
    audit.target_id === targetRow.application_user_id &&
    audit.actor_auth_subject === targetRow.auth_user_id
  ) {
    await finalizeTrustedAudit(client, audit, {
      outcome: "failure",
      phase: "recovery_rejected",
      failureCode: code,
      organizationID: targetRow.organization_id,
      targetType: "application_user",
      targetID: targetRow.application_user_id,
      metadata: { recovery_operation_id: recoveryOperationID },
    });
  } else {
    const rejection = await beginTrustedAudit(client, {
      eventType: "system.break_glass_mfa_reset.rejected",
      idempotencyKey: trustedAuditIdempotencyKey(
        "break-glass-recovery-rejected",
        `${recoveryOperationID}:${targetRow.auth_user_id}:${code}`,
      ),
      script: "recover-super-admin-mfa",
      actorUserID: targetRow.application_user_id,
      actorAuthSubject: targetRow.auth_user_id,
      organizationID: targetRow.organization_id,
      subject: email,
      targetType: "application_user",
      targetID: targetRow.application_user_id,
      metadata: { recovery_operation_id: recoveryOperationID },
    });
    await finalizeTrustedAudit(client, rejection, {
      outcome: "failure",
      phase: "recovery_rejected",
      failureCode: code,
      organizationID: targetRow.organization_id,
      targetType: "application_user",
      targetID: targetRow.application_user_id,
      metadata: { recovery_operation_id: recoveryOperationID },
    });
  }
  await client.query("COMMIT");
  inTransaction = false;
  throw new Error(code);
}

async function deliverNotification(
  operationID: string,
  targetAuthUserID: string,
): Promise<"delivered" | "failed"> {
  const notification = await getRecoveryNotification(client, operationID);
  if (!notification) {
    throw new Error("RECOVERY_NOTIFICATION_INTENT_MISSING");
  }
  if (notification.state === "delivered") return "delivered";
  if (notification.target_auth_user_id !== targetAuthUserID) {
    throw new Error("RECOVERY_NOTIFICATION_BINDING_CONFLICT");
  }

  await client.query("BEGIN");
  inTransaction = true;
  await beginNotificationAttempt(client, operationID);
  await client.query("COMMIT");
  inTransaction = false;

  try {
    const context = await auth.$context;
    const user = await context.internalAdapter.findUserById(targetAuthUserID);
    if (!user) throw new Error("RECOVERY_NOTIFICATION_USER_MISSING");
    const resetToken = randomBytes(24).toString("base64url");
    const created = await context.internalAdapter.createVerificationValue({
      value: user.id,
      identifier: `reset-password:${resetToken}`,
      expiresAt: new Date(Date.now() + 30 * 60 * 1000),
    });
    if (!created) throw new Error("RECOVERY_RESET_TOKEN_FAILED");
    const resetURL = new URL("/reset-password", authConfig.baseURL);
    resetURL.searchParams.set("token", resetToken);
    await sendSecurityEmail({
      to: email,
      subject: "Reset kata sandi Al-Ulum",
      text: `Gunakan tautan berikut untuk mengatur ulang kata sandi. Tautan kedaluwarsa dalam 30 menit.\n\n${resetURL.toString()}`,
      category: "password_reset",
    });
    await client.query("BEGIN");
    inTransaction = true;
    await completeNotificationAttempt(client, operationID);
    await client.query("COMMIT");
    inTransaction = false;
    return "delivered";
  } catch {
    await client.query("BEGIN");
    inTransaction = true;
    await completeNotificationAttempt(
      client,
      operationID,
      "PASSWORD_RESET_DELIVERY_FAILED",
    );
    await client.query("COMMIT");
    inTransaction = false;
    return "failed";
  }
}

try {
  const target = await client.query<{
    application_user_id: string;
    auth_user_id: string;
    organization_id: string;
  }>(
    `SELECT users.id AS application_user_id, users.auth_user_id,
            users.organization_id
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

  await client.query(
    "SELECT pg_advisory_lock(hashtextextended('p84e1r4:break-glass-recovery', 0))",
  );

  const idempotencyKey = trustedAuditIdempotencyKey(
    "break-glass-super-admin-mfa-operation",
    recoveryOperationID,
  );
  const auditOperationID = trustedAuditOperationID(
    "system.break_glass_mfa_reset",
    idempotencyKey,
  );
  const candidates = await getRecoveryAuditCandidates(auditOperationID);
  if (candidates.length > 1) {
    throw new Error("LEGACY_RECOVERY_OPERATION_AMBIGUOUS");
  }
  let audit = candidates[0] ?? null;
  let binding = await getRecoveryBinding(client, recoveryOperationID);
  const existingNotification = await getRecoveryNotification(
    client,
    recoveryOperationID,
  );
  if (
    await hasUnresolvedLegacyRecoveryBinding(
      client,
      recoveryOperationID,
      targetRow.application_user_id,
    )
  ) {
    throw new Error("LEGACY_RECOVERY_BINDING_AMBIGUOUS");
  }
  let identityVersion: "sha256-v1" | "legacy-hmac" | null = null;

  if (audit) {
    assertRecoveryOwnership(audit, targetRow);
    const classified = classifyTrustedAuditIdentity(
      audit,
      auditOperationID,
    );
    if (classified === "unsupported") {
      throw new Error("TRUSTED_AUDIT_OPERATION_VERSION_UNSUPPORTED");
    }
    identityVersion = classified;
    if (identityVersion === "sha256-v1") {
      if (audit.metadata.recovery_operation_id !== recoveryOperationID) {
        throw new Error("TRUSTED_AUDIT_OPERATION_IDENTITY_MISMATCH");
      }
    }
  }
  if (binding) assertRecoveryBinding(binding, targetRow);
  assertRecoveryNotification(existingNotification, binding, targetRow);

  if (audit && identityVersion === "legacy-hmac") {
    if (!binding) {
      throw new Error("LEGACY_RECOVERY_BINDING_MISSING");
    }
    await resumeCompletedLegacyRecovery(
      audit,
      binding,
      existingNotification,
      targetRow,
    );
    process.stdout.write(
      "super_admin_recovery_completed=true resumed=true notification_state=delivered\n",
    );
    client.release();
    await pool.end();
    process.exit(0);
  }
  if (!audit && (binding || existingNotification)) {
    throw new Error("LEGACY_RECOVERY_AUDIT_EVIDENCE_MISSING");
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
      metadata: {
        recovery_operation_id: recoveryOperationID,
        break_glass: true,
      },
    });
    await client.query("COMMIT");
    inTransaction = false;
  }
  if (!binding) {
    await client.query("BEGIN");
    inTransaction = true;
    try {
      binding = await createRecoveryBinding(client, {
        operationID: recoveryOperationID,
        targetUserID: targetRow.application_user_id,
        targetAuthUserID: targetRow.auth_user_id,
        organizationID: targetRow.organization_id,
        reason,
      });
      await client.query("COMMIT");
      inTransaction = false;
    } catch (error) {
      await client.query("ROLLBACK").catch(() => undefined);
      inTransaction = false;
      await rejectRecovery(
        audit,
        targetRow,
        error instanceof Error
          ? error.message.slice(0, 80)
          : "RECOVERY_BINDING_FAILED",
      );
    }
  }
  if (!binding) throw new Error("RECOVERY_BINDING_MISSING");
  let bound: RecoveryBinding = binding;

  if (audit.outcome === "indeterminate" || bound.state === "failed") {
    throw new Error("RECOVERY_OPERATION_INDETERMINATE");
  }

  const context = await auth.$context;
  const account = await context.internalAdapter.findCredentialAccount(
    targetRow.auth_user_id,
  );
  const currentCredentialVersion = account?.password
    ? credentialVersion(
        recoveryOperationID,
        targetRow.auth_user_id,
        account.password,
      )
    : "missing";

  if (audit.state === "finalized" || audit.state === "completed") {
    if (
      audit.outcome !== "success" ||
      bound.state !== "completed" ||
      audit.metadata.after_version !== currentCredentialVersion
    ) {
      throw new Error("RECOVERY_FINALIZED_STATE_MISMATCH");
    }
    if (audit.state === "completed") {
      await client.query("BEGIN");
      inTransaction = true;
      const notification = await ensureRecoveryNotification(
        client,
        recoveryOperationID,
        bound.id,
        targetRow.auth_user_id,
      );
      await finalizeTrustedAudit(client, audit, {
        outcome: "success",
        phase: "recovery_completed",
        actorUserID: targetRow.application_user_id,
        actorAuthSubject: targetRow.auth_user_id,
        organizationID: targetRow.organization_id,
        targetType: "application_user",
        targetID: targetRow.application_user_id,
        metadata: {
          recovery_action_id: bound.id,
          notification_id: notification.id,
          break_glass: true,
        },
      });
      await client.query("COMMIT");
      inTransaction = false;
    }
    const notificationState = await deliverNotification(
      recoveryOperationID,
      targetRow.auth_user_id,
    );
    if (notificationState === "failed") {
      process.stdout.write(
        `super_admin_recovery_committed=true resumed=true notification_state=failed\n`,
      );
      throw new Error("RECOVERY_NOTIFICATION_DELIVERY_FAILED");
    }
    process.stdout.write(
      `super_admin_recovery_completed=true resumed=true notification_state=delivered\n`,
    );
    client.release();
    await pool.end();
    process.exit(0);
  }

  const beforeVersion =
    typeof audit.metadata.before_version === "string"
      ? audit.metadata.before_version
      : currentCredentialVersion;
  let afterVersion =
    typeof audit.metadata.after_version === "string"
      ? audit.metadata.after_version
      : null;

  if (
    audit.metadata.lifecycle_phase === "credential_prepared" &&
    afterVersion &&
    currentCredentialVersion === afterVersion
  ) {
    await client.query("BEGIN");
    inTransaction = true;
    if (bound.state === "preparing") {
      await advanceRecoveryBinding(
        client,
        bound.id,
        "preparing",
        "credential_cleared",
      );
    }
    await client.query("COMMIT");
    inTransaction = false;
    bound = { ...bound, state: "credential_cleared" };
  } else if (
    audit.metadata.lifecycle_phase === "credential_prepared" &&
    currentCredentialVersion !== beforeVersion
  ) {
    throw new Error("RECOVERY_CREDENTIAL_STATE_INDETERMINATE");
  } else if (bound.state === "credential_cleared") {
    throw new Error("RECOVERY_CREDENTIAL_STATE_INDETERMINATE");
  } else {
    const temporaryPassword = `Tmp-${randomBytes(48).toString("base64url")}`;
    traceRecoveryPhase("credential_preparation_started");
    const passwordHash = await context.password.hash(temporaryPassword);
    afterVersion = credentialVersion(
      recoveryOperationID,
      targetRow.auth_user_id,
      passwordHash,
    );
    await client.query("BEGIN");
    inTransaction = true;
    await advanceTrustedAudit(client, audit, "credential_prepared", {
      before_version: beforeVersion,
      after_version: afterVersion,
    });
    await client.query("COMMIT");
    inTransaction = false;

    traceRecoveryPhase("credential_mutation_started");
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

    const verified = await context.internalAdapter.findCredentialAccount(
      targetRow.auth_user_id,
    );
    if (
      !verified?.password ||
      credentialVersion(
        recoveryOperationID,
        targetRow.auth_user_id,
        verified.password,
      ) !== afterVersion
    ) {
      throw new Error("RECOVERY_CREDENTIAL_MUTATION_UNCONFIRMED");
    }

    await client.query("BEGIN");
    inTransaction = true;
    await advanceRecoveryBinding(
      client,
      bound.id,
      "preparing",
      "credential_cleared",
    );
    await client.query("COMMIT");
    inTransaction = false;
    bound = { ...bound, state: "credential_cleared" };
  }

  const verified = await context.internalAdapter.findCredentialAccount(
    targetRow.auth_user_id,
  );
  const verifiedVersion = verified?.password
    ? credentialVersion(
        recoveryOperationID,
        targetRow.auth_user_id,
        verified.password,
      )
    : "missing";
  if (!afterVersion || verifiedVersion !== afterVersion) {
    throw new Error("RECOVERY_CREDENTIAL_MUTATION_UNCONFIRMED");
  }

  await client.query("BEGIN");
  inTransaction = true;
  const lockedTarget = await client.query<{
    application_user_id: string;
    auth_user_id: string;
    organization_id: string;
  }>(
    `SELECT users.id AS application_user_id, users.auth_user_id,
            users.organization_id
     FROM users
     JOIN organizations ON organizations.id = users.organization_id
     JOIN user_role_assignments ON user_role_assignments.user_id = users.id
     JOIN roles ON roles.id = user_role_assignments.role_id
     WHERE users.id = $1 AND users.auth_user_id = $2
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
  await advanceRecoveryBinding(
    client,
    bound.id,
    "credential_cleared",
    "completed",
  );
  const notification = await ensureRecoveryNotification(
    client,
    recoveryOperationID,
    bound.id,
    targetRow.auth_user_id,
  );
  await finalizeTrustedAudit(client, audit, {
    outcome: "success",
    phase: "recovery_completed",
    actorUserID: targetRow.application_user_id,
    actorAuthSubject: targetRow.auth_user_id,
    organizationID: targetRow.organization_id,
    targetType: "application_user",
    targetID: targetRow.application_user_id,
    metadata: {
      recovery_action_id: bound.id,
      notification_id: notification.id,
      break_glass: true,
    },
  });
  await client.query("COMMIT");
  inTransaction = false;

  const notificationState = await deliverNotification(
    recoveryOperationID,
    targetRow.auth_user_id,
  );
  if (notificationState === "failed") {
    process.stdout.write(
      `super_admin_recovery_committed=true notification_state=failed\n`,
    );
    throw new Error("RECOVERY_NOTIFICATION_DELIVERY_FAILED");
  }
  process.stdout.write(
    `super_admin_recovery_completed=true notification_state=delivered\n`,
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
