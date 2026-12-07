import { timingSafeEqual } from "node:crypto";

import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";
import {
  claimIdentityOwnership,
  findAuthIdentityByEmail,
  findAuthIdentityByOwner,
  getIdentityOwnership,
  identityOwnerToken,
  markIdentityOwnershipProvisioned,
} from "../lib/auth/identity-ownership.ts";
import {
  advanceTrustedAudit,
  beginTrustedAudit,
  classifyTrustedAuditIdentity,
  finalizeTrustedAudit,
  getTrustedAudit,
  trustedAuditFingerprint,
  trustedAuditIdempotencyKey,
  trustedAuditOperationID,
  trustedRecordID,
  type TrustedAuditOperation,
} from "../lib/auth/trusted-audit.ts";

const LOCK_KEY = 0x5038344231;

function required(name: string): string {
  const value = process.env[name]?.trim();
  if (!value) throw new Error(`${name} is required`);
  return value;
}

function validUUID(value: string): boolean {
  return /^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/iu.test(
    value,
  );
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
const bootstrapOperationID = required("AUTH_BOOTSTRAP_OPERATION_ID");
if (!validUUID(bootstrapOperationID)) {
  throw new Error("AUTH_BOOTSTRAP_OPERATION_ID is invalid");
}
const displayName = process.env.AUTH_BOOTSTRAP_NAME?.trim() || "Super Admin";

if (!tokenMatches(suppliedToken, expectedToken)) {
  throw new Error("BOOTSTRAP_FORBIDDEN");
}

const { auth, pool } = createAppAuth(readAppAuthConfig());
const client = await pool.connect();
let inTransaction = false;

async function rejectBootstrap(
  audit: TrustedAuditOperation | null,
  code: string,
  organizationID: string,
  attemptEmailHash: string,
): Promise<never> {
  await client.query("BEGIN");
  inTransaction = true;
  if (audit && audit.state !== "finalized") {
    await finalizeTrustedAudit(client, audit, {
      outcome: "failure",
      phase: "ownership_rejected",
      failureCode: code,
      organizationID,
      targetType: "bootstrap_identity",
        metadata: { attempt_email_hash: attemptEmailHash },
    });
  } else {
    const rejection = await beginTrustedAudit(client, {
      eventType: "system.bootstrap_super_admin.rejected",
      idempotencyKey: trustedAuditIdempotencyKey(
        "bootstrap-rejected",
        `${bootstrapOperationID}:${attemptEmailHash}:${code}`,
      ),
      script: "bootstrap-super-admin",
      organizationID,
      subject: email,
      targetType: "bootstrap_identity",
      metadata: { bootstrap: true, failure_code: code },
    });
    await finalizeTrustedAudit(client, rejection, {
      outcome: "failure",
      phase: "ownership_rejected",
      failureCode: code,
      organizationID,
      targetType: "bootstrap_identity",
      metadata: { attempt_email_hash: attemptEmailHash },
    });
  }
  await client.query("COMMIT");
  inTransaction = false;
  throw new Error(code);
}

try {
  await client.query("SELECT pg_advisory_lock($1)", [LOCK_KEY]);

  const organization = await client.query<{ id: string }>(
    `SELECT id FROM organizations
     WHERE key = 'yayasan-al-ulum' AND status = 'active'`,
  );
  const organizationID = organization.rows[0]?.id;
  if (!organizationID) throw new Error("BOOTSTRAP_ORGANIZATION_MISSING");

  const attemptEmailHash = trustedAuditFingerprint(
    "bootstrap-email",
    `${organizationID}:${email}`,
  );
  const idempotencyKey = trustedAuditIdempotencyKey(
    "bootstrap-super-admin-operation",
    `${bootstrapOperationID}:${organizationID}`,
  );
  const auditOperationID = trustedAuditOperationID(
    "system.bootstrap_super_admin",
    idempotencyKey,
  );
  let audit = await getTrustedAudit(client, auditOperationID);
  if (audit && classifyTrustedAuditIdentity(audit, auditOperationID) !== "sha256-v1") {
    throw new Error("SECURITY_AUDIT_OPERATION_VERSION_UNSUPPORTED");
  }

  if (audit) {
    if (
      audit.metadata.bootstrap_operation_id !== bootstrapOperationID ||
      audit.metadata.attempt_email_hash !== attemptEmailHash
    ) {
      await rejectBootstrap(
        audit,
        "BOOTSTRAP_OPERATION_BINDING_CONFLICT",
        organizationID,
        attemptEmailHash,
      );
    }
    if (audit.state === "finalized" && audit.outcome === "failure") {
      throw new Error(String(audit.failure_code ?? "BOOTSTRAP_PREVIOUSLY_REJECTED"));
    }
  } else {
    await client.query("BEGIN");
    inTransaction = true;
    const existingSuperAdmins = await client.query<{ count: number }>(
      `SELECT count(*)::int AS count
       FROM user_role_assignments AS assignment
       JOIN roles ON roles.id = assignment.role_id
       JOIN users ON users.id = assignment.user_id
       WHERE roles.key = 'super_admin'
         AND assignment.status = 'active'
         AND users.status = 'active'
         AND users.deleted_at IS NULL`,
    );
    if (existingSuperAdmins.rows[0]?.count !== 0) {
      throw new Error("BOOTSTRAP_ALREADY_COMPLETED");
    }
    audit = await beginTrustedAudit(client, {
      eventType: "system.bootstrap_super_admin",
      idempotencyKey,
      script: "bootstrap-super-admin",
      organizationID,
      subject: email,
      targetType: "bootstrap_identity",
      metadata: {
        bootstrap: true,
        bootstrap_operation_id: bootstrapOperationID,
        attempt_email_hash: attemptEmailHash,
      },
    });
    await client.query("COMMIT");
    inTransaction = false;
  }

  if (audit.state === "finalized" && audit.outcome === "success") {
    const ownership = await getIdentityOwnership(
      client,
      "bootstrap",
      bootstrapOperationID,
    );
    if (!ownership || ownership.state !== "provisioned" || !ownership.application_user_id) {
      throw new Error("BOOTSTRAP_FINALIZED_STATE_MISMATCH");
    }
    const completed = await client.query<{
      application_user_id: string;
      auth_user_id: string;
    }>(
      `SELECT users.id AS application_user_id, users.auth_user_id
       FROM users
       JOIN auth."user" ON auth."user".id = users.auth_user_id
       WHERE users.id = $1 AND users.auth_user_id = $2
         AND auth."user"."trustedProvisioningOwner" = $3
         AND users.status = 'active' AND users.deleted_at IS NULL
         AND EXISTS (
           SELECT 1
           FROM user_role_assignments AS assignment
           JOIN roles ON roles.id = assignment.role_id
           WHERE assignment.user_id = users.id
             AND assignment.status = 'active'
             AND assignment.organization_id = $4
             AND assignment.scope_type = 'system'
             AND roles.key = 'super_admin'
         )`,
      [
        ownership.application_user_id,
        ownership.auth_user_id,
        identityOwnerToken("bootstrap", bootstrapOperationID),
        organizationID,
      ],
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

  const ownerToken = identityOwnerToken("bootstrap", bootstrapOperationID);
  let ownership = await getIdentityOwnership(
    client,
    "bootstrap",
    bootstrapOperationID,
  );
  if (ownership) {
    const authIdentity = await client.query<{
      id: string;
      email: string;
      trustedProvisioningOwner: string | null;
    }>(
      `SELECT id, email, "trustedProvisioningOwner"
       FROM auth."user" WHERE id = $1`,
      [ownership.auth_user_id],
    );
    const row = authIdentity.rows[0];
    if (
      !row ||
      row.email.toLowerCase() !== email ||
      row.trustedProvisioningOwner !== ownerToken
    ) {
      await rejectBootstrap(
        audit,
        "BOOTSTRAP_OWNERSHIP_CONFLICT",
        organizationID,
        attemptEmailHash,
      );
    }
  } else {
    const ownedIdentity = await findAuthIdentityByOwner(client, ownerToken);
    if (ownedIdentity) {
      if (ownedIdentity.email.toLowerCase() !== email) {
        await rejectBootstrap(
          audit,
          "BOOTSTRAP_OWNER_EMAIL_CONFLICT",
          organizationID,
          attemptEmailHash,
        );
      }
      ownership = await claimIdentityOwnership(client, {
        operation: "bootstrap",
        operationID: bootstrapOperationID,
        authUserID: ownedIdentity.id,
      });
    } else {
      const emailIdentity = await findAuthIdentityByEmail(client, email);
      if (emailIdentity) {
        await rejectBootstrap(
          audit,
          "BOOTSTRAP_IDENTITY_OWNERSHIP_MISSING",
          organizationID,
          attemptEmailHash,
        );
      }
      const created = await auth.api.createUser({
        body: {
          email,
          password,
          name: displayName,
          role: "admin",
          data: {
            emailVerified: true,
            trustedProvisioningOwner: ownerToken,
          },
        },
      });
      ownership = await claimIdentityOwnership(client, {
        operation: "bootstrap",
        operationID: bootstrapOperationID,
        authUserID: created.user.id,
      });
    }
  }

  await client.query("BEGIN");
  inTransaction = true;
  await advanceTrustedAudit(client, audit, "identity_owned", {
    bootstrap_operation_id: bootstrapOperationID,
    auth_user_id: ownership.auth_user_id,
  });
  await client.query("COMMIT");
  inTransaction = false;

  await client.query("BEGIN");
  inTransaction = true;
  const existingApplicationUser = await client.query<{ id: string }>(
    `SELECT id FROM users
     WHERE lower(email) = lower($1) AND deleted_at IS NULL
     FOR UPDATE`,
    [email],
  );
  if (
    existingApplicationUser.rows[0] &&
    existingApplicationUser.rows[0].id !== ownership.application_user_id
  ) {
    throw new Error("BOOTSTRAP_APPLICATION_IDENTITY_CONFLICT");
  }
  const user = await client.query<{ id: string }>(
    `INSERT INTO users (
       email, display_name, organization_id, auth_user_id, auth_onboarding_completed_at
     )
     VALUES ($1, $2, $3, $4, now())
     ON CONFLICT (lower(email)) WHERE deleted_at IS NULL
     DO UPDATE SET updated_at = now()
     RETURNING id`,
    [email, displayName, organizationID, ownership.auth_user_id],
  );
  const applicationUserID = user.rows[0]?.id;
  if (!applicationUserID) throw new Error("BOOTSTRAP_USER_FAILED");

  const role = await client.query<{ id: string }>(
    `SELECT id FROM roles WHERE key = 'super_admin'`,
  );
  const roleID = role.rows[0]?.id;
  if (!roleID) throw new Error("BOOTSTRAP_ROLE_MISSING");

  for (const scopeType of ["system", "all_units"] as const) {
    const assignmentID = trustedRecordID(
      "bootstrap-role-assignment",
      `${applicationUserID}:${roleID}:${scopeType}:${organizationID}`,
    );
    await client.query(
      `INSERT INTO user_role_assignments (
         id, user_id, role_id, scope_type, status, organization_id
       )
       SELECT $1::uuid, $2::uuid, $3::uuid, $4::varchar, 'active', $5::uuid
       WHERE NOT EXISTS (
         SELECT 1 FROM user_role_assignments
         WHERE user_id = $2 AND role_id = $3 AND scope_type = $4
           AND status = 'active' AND organization_id = $5
       )
       ON CONFLICT (id) DO UPDATE SET
         status = 'active',
         organization_id = EXCLUDED.organization_id,
         updated_at = now()`,
      [assignmentID, applicationUserID, roleID, scopeType, organizationID],
    );
  }

  await markIdentityOwnershipProvisioned(
    client,
    "bootstrap",
    bootstrapOperationID,
    applicationUserID,
  );
  await finalizeTrustedAudit(client, audit, {
    outcome: "success",
    phase: "application_user_provisioned",
    actorUserID: applicationUserID,
    actorAuthSubject: ownership.auth_user_id,
    organizationID,
    targetType: "application_user",
    targetID: applicationUserID,
    metadata: { bootstrap: true },
  });
  await client.query("COMMIT");
  inTransaction = false;
  process.stdout.write(
    `bootstrap_completed=true application_user_id=${applicationUserID} auth_user_id=${ownership.auth_user_id}\n`,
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
