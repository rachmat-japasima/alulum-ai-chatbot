import { timingSafeEqual } from "node:crypto";
import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";
import {
  advanceTrustedAudit,
  beginTrustedAudit,
  finalizeTrustedAudit,
  getTrustedAudit,
  trustedAuditIdempotencyKey,
  trustedAuditOperationID,
  trustedRecordID,
} from "../lib/auth/trusted-audit.ts";

const LOCK_KEY = 0x5038344231;

function required(name: string): string {
  const value = process.env[name]?.trim();
  if (!value) throw new Error(`${name} is required`);
  return value;
}

function tokenMatches(supplied: string, expected: string): boolean {
  const suppliedBytes = Buffer.from(supplied);
  const expectedBytes = Buffer.from(expected);
  return (
    suppliedBytes.length === expectedBytes.length &&
    timingSafeEqual(suppliedBytes, expectedBytes)
  );
}

const email = required("AUTH_BOOTSTRAP_EMAIL").toLowerCase();
const password = required("AUTH_BOOTSTRAP_PASSWORD");
const suppliedToken = required("AUTH_BOOTSTRAP_TOKEN_SUPPLIED");
const expectedToken = required("AUTH_BOOTSTRAP_TOKEN_EXPECTED");
const displayName = process.env.AUTH_BOOTSTRAP_NAME?.trim() || "Super Admin";

if (!tokenMatches(suppliedToken, expectedToken)) {
  throw new Error("BOOTSTRAP_FORBIDDEN");
}

const { auth, pool } = createAppAuth(readAppAuthConfig());
const client = await pool.connect();
let inTransaction = false;

try {
  await client.query("SELECT pg_advisory_lock($1)", [LOCK_KEY]);

  const organization = await client.query<{ id: string }>(
    `SELECT id FROM organizations WHERE key = 'yayasan-al-ulum' AND status = 'active'`,
  );
  const organizationId = organization.rows[0]?.id;
  if (!organizationId) throw new Error("BOOTSTRAP_ORGANIZATION_MISSING");

  const idempotencyKey = trustedAuditIdempotencyKey(
    "bootstrap-super-admin",
    `${organizationId}:${email}`,
  );
  const operationID = trustedAuditOperationID(
    "system.bootstrap_super_admin",
    idempotencyKey,
  );
  let audit = await getTrustedAudit(client, operationID);
  if (audit?.state === "finalized" && audit.outcome === "success") {
    const completed = await client.query<{
      application_user_id: string;
      auth_user_id: string;
    }>(
      `SELECT users.id AS application_user_id, users.auth_user_id
       FROM users
       JOIN auth."user" ON auth."user".id = users.auth_user_id
       WHERE lower(users.email) = lower($1)
         AND users.status = 'active' AND users.deleted_at IS NULL
         AND users.auth_onboarding_completed_at IS NOT NULL
         AND EXISTS (
           SELECT 1
           FROM user_role_assignments AS assignment
           JOIN roles ON roles.id = assignment.role_id
           WHERE assignment.user_id = users.id
             AND assignment.status = 'active'
             AND assignment.organization_id = $2
             AND assignment.scope_type = 'system'
             AND roles.key = 'super_admin'
         )`,
      [email, organizationId],
    );
    const row = completed.rows[0];
    if (!row) throw new Error("BOOTSTRAP_FINALIZED_STATE_MISMATCH");
    process.stdout.write(
      `bootstrap_completed=true resumed=true application_user_id=${row.application_user_id} auth_user_id=${row.auth_user_id}\n`,
    );
    client.release();
    await pool.end();
    process.exit(0);
  }

  if (!audit) {
    await client.query("BEGIN");
    inTransaction = true;
    const existing = await client.query<{ count: number }>(
      `SELECT count(*)::int AS count
       FROM user_role_assignments AS assignment
       JOIN roles ON roles.id = assignment.role_id
       JOIN users ON users.id = assignment.user_id
       WHERE roles.key = 'super_admin'
         AND assignment.status = 'active'
         AND users.status = 'active'
         AND users.deleted_at IS NULL`,
    );
    if (existing.rows[0]?.count !== 0) {
      throw new Error("BOOTSTRAP_ALREADY_COMPLETED");
    }
    audit = await beginTrustedAudit(client, {
      eventType: "system.bootstrap_super_admin",
      idempotencyKey,
      script: "bootstrap-super-admin",
      organizationID: organizationId,
      subject: email,
      targetType: "bootstrap_identity",
      metadata: { bootstrap: true },
    });
    await client.query("COMMIT");
    inTransaction = false;
  }

  await client.query("BEGIN");
  inTransaction = true;
  const existingAuth = await client.query<{ id: string }>(
    `SELECT id FROM auth."user" WHERE lower(email) = lower($1)`,
    [email],
  );
  await client.query("COMMIT");
  inTransaction = false;
  let authUserId = existingAuth.rows[0]?.id;
  if (!authUserId) {
    const created = await auth.api.createUser({
      body: {
        email,
        password,
        name: displayName,
        role: "admin",
        data: { emailVerified: true },
      },
    });
    authUserId = created.user.id;
  }

  await client.query("BEGIN");
  inTransaction = true;
  await advanceTrustedAudit(client, audit, "identity_created", {
    existing_auth_identity: existingAuth.rows.length > 0,
  });
  await client.query("COMMIT");
  inTransaction = false;

  await client.query("BEGIN");
  inTransaction = true;
  const user = await client.query<{ id: string }>(
    `INSERT INTO users (
       email, display_name, organization_id, auth_user_id, auth_onboarding_completed_at
     )
     VALUES ($1, $2, $3, $4, now())
     ON CONFLICT (lower(email)) WHERE deleted_at IS NULL
     DO UPDATE SET
       auth_user_id = EXCLUDED.auth_user_id,
       auth_onboarding_completed_at = EXCLUDED.auth_onboarding_completed_at,
       updated_at = now()
     RETURNING id`,
    [email, displayName, organizationId, authUserId],
  );
  const applicationUserId = user.rows[0]?.id;
  if (!applicationUserId) throw new Error("BOOTSTRAP_USER_FAILED");

  const role = await client.query<{ id: string }>(
    `SELECT id FROM roles WHERE key = 'super_admin'`,
  );
  const roleId = role.rows[0]?.id;
  if (!roleId) throw new Error("BOOTSTRAP_ROLE_MISSING");

  for (const scopeType of ["system", "all_units"] as const) {
    const assignmentID = trustedRecordID(
      "bootstrap-role-assignment",
      `${applicationUserId}:${roleId}:${scopeType}:${organizationId}`,
    );
    await client.query(
      `INSERT INTO user_role_assignments (
         id, user_id, role_id, scope_type, status, organization_id
       )
       SELECT $1::uuid, $2::uuid, $3::uuid, $4::varchar, 'active', $5::uuid
       WHERE NOT EXISTS (
         SELECT 1 FROM user_role_assignments
         WHERE user_id = $2
           AND role_id = $3
           AND scope_type = $4
           AND status = 'active'
           AND organization_id = $5
       )
       ON CONFLICT (id) DO UPDATE SET
         status = 'active',
         organization_id = EXCLUDED.organization_id,
         updated_at = now()`,
      [assignmentID, applicationUserId, roleId, scopeType, organizationId],
    );
  }

  await finalizeTrustedAudit(client, audit, {
    outcome: "success",
    phase: "application_user_provisioned",
    actorUserID: applicationUserId,
    actorAuthSubject: authUserId,
    organizationID: organizationId,
    targetType: "application_user",
    targetID: applicationUserId,
    metadata: { bootstrap: true },
  });
  await client.query("COMMIT");
  inTransaction = false;
  process.stdout.write(
    `bootstrap_completed=true application_user_id=${applicationUserId} auth_user_id=${authUserId}\n`,
  );
} catch (error) {
  if (inTransaction) {
    await client.query("ROLLBACK").catch(() => undefined);
  }
  throw error;
} finally {
  await client
    .query("SELECT pg_advisory_unlock($1)", [LOCK_KEY])
    .catch(() => undefined);
  client.release();
  await pool.end();
}
