import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";

const EMAIL = process.env.LOCAL_SEED_STAFF_EMAIL?.trim() || "local-staff@example.test";
const PASSWORD = process.env.LOCAL_SEED_STAFF_PASSWORD?.trim();
const APP_USER_ID = "31000000-0000-4000-8000-000000000001";
const ASSIGNMENT_ID = "32000000-0000-4000-8000-000000000001";
const UNIT_ID = "21000000-0000-4000-8000-000000000001";

if (!PASSWORD || PASSWORD.length < 12) {
  throw new Error("LOCAL_SEED_STAFF_PASSWORD must be at least 12 characters");
}

const { auth, pool } = createAppAuth(readAppAuthConfig());
try {
  const organization = await pool.query<{ id: string }>(
    "SELECT id FROM organizations WHERE key = 'yayasan-al-ulum' AND status = 'active'",
  );
  const organizationID = organization.rows[0]?.id;
  if (!organizationID) throw new Error("seed organization is missing");

  const unit = await pool.query<{ id: string }>(
    "SELECT id FROM education_units WHERE id = $1 AND status = 'active'",
    [UNIT_ID],
  );
  if (!unit.rows[0]) throw new Error("seed education unit is missing");

  const existing = await pool.query<{ id: string }>(
    'SELECT id FROM auth."user" WHERE lower(email) = lower($1)',
    [EMAIL],
  );
  let authUserID = existing.rows[0]?.id;
  if (!authUserID) {
    const created = await auth.api.createUser({
      body: {
        email: EMAIL,
        password: PASSWORD,
        name: "Local Core Staff",
        role: "user",
        data: { emailVerified: true },
      },
    });
    authUserID = created.user.id;
  }

  await pool.query(
    `INSERT INTO users (
       id, email, display_name, organization_id, auth_user_id,
       auth_onboarding_completed_at
     ) VALUES ($1, $2, 'Local Core Staff', $3, $4, now())
     ON CONFLICT (id) DO UPDATE SET
       email = EXCLUDED.email,
       display_name = EXCLUDED.display_name,
       organization_id = EXCLUDED.organization_id,
       auth_user_id = EXCLUDED.auth_user_id,
       auth_onboarding_completed_at = now(),
       status = 'active',
       deleted_at = NULL,
       updated_at = now()`,
    [APP_USER_ID, EMAIL, organizationID, authUserID],
  );

  const role = await pool.query<{ id: string }>(
    "SELECT id FROM roles WHERE key = 'authorized_staff'",
  );
  const roleID = role.rows[0]?.id;
  if (!roleID) throw new Error("authorized_staff role is missing");

  await pool.query(
    `INSERT INTO user_role_assignments (
       id, user_id, role_id, scope_type, status, organization_id
     ) VALUES ($1, $2, $3, 'unit', 'active', $4)
     ON CONFLICT (id) DO UPDATE SET
       user_id = EXCLUDED.user_id,
       role_id = EXCLUDED.role_id,
       scope_type = EXCLUDED.scope_type,
       status = 'active',
       organization_id = EXCLUDED.organization_id,
       updated_at = now()`,
    [ASSIGNMENT_ID, APP_USER_ID, roleID, organizationID],
  );
  await pool.query(
    `INSERT INTO user_role_assignment_scopes (assignment_id, education_unit_id)
     VALUES ($1, $2)
     ON CONFLICT DO NOTHING`,
    [ASSIGNMENT_ID, UNIT_ID],
  );

  process.stdout.write(
    `local_seed_staff=ready email=${EMAIL} application_user_id=${APP_USER_ID}\n`,
  );
} finally {
  await pool.end();
}
