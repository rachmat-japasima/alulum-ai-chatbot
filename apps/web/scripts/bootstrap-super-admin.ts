import { timingSafeEqual } from "node:crypto";
import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";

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

try {
  await client.query("SELECT pg_advisory_lock($1)", [LOCK_KEY]);
  await client.query("BEGIN");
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

  const existingAuth = await client.query<{ id: string }>(
    `SELECT id FROM auth."user" WHERE lower(email) = lower($1)`,
    [email],
  );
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

  const organization = await client.query<{ id: string }>(
    `SELECT id FROM organizations WHERE key = 'yayasan-al-ulum' AND status = 'active'`,
  );
  const organizationId = organization.rows[0]?.id;
  if (!organizationId) throw new Error("BOOTSTRAP_ORGANIZATION_MISSING");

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
    await client.query(
      `INSERT INTO user_role_assignments (
         user_id, role_id, scope_type, status, organization_id
       )
       SELECT $1::uuid, $2::uuid, $3::varchar, 'active', $4::uuid
       WHERE NOT EXISTS (
         SELECT 1 FROM user_role_assignments
         WHERE user_id = $1
           AND role_id = $2
           AND scope_type = $3
           AND organization_id = $4
       )`,
      [applicationUserId, roleId, scopeType, organizationId],
    );
  }

  await client.query(
    `INSERT INTO security_audit_events (
	       event_type, outcome, actor_user_id, actor_auth_subject, organization_id, metadata
	     ) VALUES ('system.bootstrap_super_admin', 'success', $1, $2, $3, $4::jsonb)`,
    [
      applicationUserId,
      authUserId,
      organizationId,
      JSON.stringify({ bootstrap: true }),
    ],
  );

  await client.query("COMMIT");
  process.stdout.write(
    `bootstrap_completed=true application_user_id=${applicationUserId} auth_user_id=${authUserId}\n`,
  );
} catch (error) {
  await client.query("ROLLBACK").catch(() => undefined);
  throw error;
} finally {
  await client
    .query("SELECT pg_advisory_unlock($1)", [LOCK_KEY])
    .catch(() => undefined);
  client.release();
  await pool.end();
}
