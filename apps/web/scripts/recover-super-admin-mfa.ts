import { randomBytes, timingSafeEqual } from "node:crypto";
import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";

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

const supplied = required("AUTH_RECOVERY_TOKEN_SUPPLIED");
const expected = required("AUTH_RECOVERY_TOKEN_EXPECTED");
if (expected.length < 32 || !tokensMatch(supplied, expected))
  throw new Error("RECOVERY_FORBIDDEN");
if (process.env.AUTH_RECOVERY_CONFIRM !== "RESET_SUPER_ADMIN_MFA") {
  throw new Error("RECOVERY_CONFIRMATION_REQUIRED");
}
const email = required("AUTH_RECOVERY_EMAIL").toLowerCase();
const reason =
  process.env.AUTH_RECOVERY_REASON?.trim() ||
  "Offline Super Admin MFA break-glass recovery";
if (reason.length < 10 || reason.length > 500)
  throw new Error("AUTH_RECOVERY_REASON is invalid");

const { auth, pool } = createAppAuth(readAppAuthConfig());
const client = await pool.connect();
try {
  await client.query("BEGIN");
  const target = await client.query<{
    application_user_id: string;
    auth_user_id: string;
  }>(
    `SELECT users.id AS application_user_id, users.auth_user_id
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

  const context = await auth.$context;
  const temporaryPassword = `Tmp-${randomBytes(48).toString("base64url")}`;
  const passwordHash = await context.password.hash(temporaryPassword);
  const account = await context.internalAdapter.findCredentialAccount(
    targetRow.auth_user_id,
  );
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
  const recovery = await client.query<{ id: string }>(
    `INSERT INTO auth_recovery_actions (
       target_user_id, target_auth_user_id, requested_by, organization_id,
       action, state, reason, completed_at
     )
     SELECT $1::uuid, $2::uuid, $1::uuid, users.organization_id,
            'break_glass_mfa_reset', 'completed', $3::text, now()
     FROM users WHERE id = $1
     RETURNING id`,
    [targetRow.application_user_id, targetRow.auth_user_id, reason],
  );
  const recoveryID = recovery.rows[0]?.id;
  if (!recoveryID) throw new Error("RECOVERY_AUDIT_FAILED");
  await client.query(
    `INSERT INTO security_audit_events (
       event_type, outcome, actor_user_id, actor_auth_subject,
       organization_id, metadata
     )
     SELECT 'system.break_glass_mfa_reset', 'success', users.id, users.auth_user_id,
            users.organization_id, $2::jsonb
     FROM users WHERE id = $1`,
    [
      targetRow.application_user_id,
      JSON.stringify({ recovery_action_id: recoveryID }),
    ],
  );
  await client.query("COMMIT");
  await auth.api.requestPasswordReset({
    body: { email, redirectTo: "/reset-password" },
  });
  process.stdout.write(
    `super_admin_recovery_completed=true recovery_action_id=${recoveryID}\n`,
  );
} catch (error) {
  await client.query("ROLLBACK").catch(() => undefined);
  throw error;
} finally {
  client.release();
  await pool.end();
}
