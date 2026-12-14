import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";

const STAFF_EMAIL = process.env.LOCAL_SEED_STAFF_EMAIL?.trim() || "local-staff@example.test";
const STAFF_PASSWORD = process.env.LOCAL_SEED_STAFF_PASSWORD?.trim();
const STAFF_APP_USER_ID = "31000000-0000-4000-8000-000000000001";
const STAFF_ASSIGNMENT_ID = "32000000-0000-4000-8000-000000000001";

const ADMIN_EMAIL = process.env.LOCAL_SEED_ADMIN_EMAIL?.trim() || "local-admin@example.test";
const ADMIN_PASSWORD =
  process.env.LOCAL_SEED_ADMIN_PASSWORD?.trim() || "local-test-only-admin-password-12345";
const ADMIN_APP_USER_ID = "31000000-0000-4000-8000-000000000002";
const ADMIN_ASSIGNMENT_ID = "32000000-0000-4000-8000-000000000002";

const UNIT_ID = "21000000-0000-4000-8000-000000000001";

if (!STAFF_PASSWORD || STAFF_PASSWORD.length < 12) {
  throw new Error("LOCAL_SEED_STAFF_PASSWORD must be at least 12 characters");
}
if (ADMIN_PASSWORD.length < 12) {
  throw new Error("LOCAL_SEED_ADMIN_PASSWORD must be at least 12 characters");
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

  async function seedIdentity(input: {
    email: string;
    password: string;
    displayName: string;
    appUserID: string;
    assignmentID: string;
    roleKey: string;
  }): Promise<void> {
    const existing = await pool.query<{ id: string }>(
      'SELECT id FROM auth."user" WHERE lower(email) = lower($1)',
      [input.email],
    );
    let authUserID = existing.rows[0]?.id;
    if (!authUserID) {
      const created = await auth.api.createUser({
        body: {
          email: input.email,
          password: input.password,
          name: input.displayName,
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
       ) VALUES ($1, $2, $3, $4, $5, now())
       ON CONFLICT (id) DO UPDATE SET
         email = EXCLUDED.email,
         display_name = EXCLUDED.display_name,
         organization_id = EXCLUDED.organization_id,
         auth_user_id = EXCLUDED.auth_user_id,
         auth_onboarding_completed_at = now(),
         status = 'active',
         deleted_at = NULL,
         updated_at = now()`,
      [input.appUserID, input.email, input.displayName, organizationID, authUserID],
    );

    const role = await pool.query<{ id: string }>(
      "SELECT id FROM roles WHERE key = $1",
      [input.roleKey],
    );
    const roleID = role.rows[0]?.id;
    if (!roleID) throw new Error(`${input.roleKey} role is missing`);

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
      [input.assignmentID, input.appUserID, roleID, organizationID],
    );
    await pool.query(
      `INSERT INTO user_role_assignment_scopes (assignment_id, education_unit_id)
       VALUES ($1, $2)
       ON CONFLICT DO NOTHING`,
      [input.assignmentID, UNIT_ID],
    );
  }

  await seedIdentity({
    email: STAFF_EMAIL,
    password: STAFF_PASSWORD,
    displayName: "Local Core Staff",
    appUserID: STAFF_APP_USER_ID,
    assignmentID: STAFF_ASSIGNMENT_ID,
    roleKey: "authorized_staff",
  });
  await seedIdentity({
    email: ADMIN_EMAIL,
    password: ADMIN_PASSWORD,
    displayName: "Local Core Admin",
    appUserID: ADMIN_APP_USER_ID,
    assignmentID: ADMIN_ASSIGNMENT_ID,
    roleKey: "administrator",
  });

  process.stdout.write(
    `local_seed_staff=ready email=${STAFF_EMAIL} application_user_id=${STAFF_APP_USER_ID}\n` +
      `local_seed_admin=ready email=${ADMIN_EMAIL} application_user_id=${ADMIN_APP_USER_ID}\n`,
  );
} finally {
  await pool.end();
}
