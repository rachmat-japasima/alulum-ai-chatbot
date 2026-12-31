import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";

const staff = [
  {
    email: "staff-a@alulum.test",
    name: "Staff Unit A",
    id: "20000000-0000-4000-8000-000000000001",
    unit: "21000000-0000-4000-8000-000000000001",
  },
  {
    email: "staff-b@alulum.test",
    name: "Staff Unit B",
    id: "20000000-0000-4000-8000-000000000002",
    unit: "21000000-0000-4000-8000-000000000002",
  },
] as const;

const password = process.env.E2E_STAFF_PASSWORD;
if (!password) throw new Error("E2E_STAFF_PASSWORD is required");

const { auth, pool } = createAppAuth(readAppAuthConfig());
const client = await pool.connect();

try {
  await client.query("BEGIN");
  const organization = await client.query<{ id: string }>(
    "SELECT id FROM organizations WHERE key = 'yayasan-al-ulum' AND status = 'active'",
  );
  const organizationId = organization.rows[0]?.id;
  if (!organizationId) throw new Error("organization is missing");

  const channel = await client.query<{ id: string }>(
    "SELECT id FROM channels WHERE key = 'web'",
  );
  const channelId = channel.rows[0]?.id;
  if (!channelId) throw new Error("web channel is missing");

  for (const member of staff) {
    const existing = await client.query<{ id: string }>(
      'SELECT id FROM auth."user" WHERE lower(email) = lower($1)',
      [member.email],
    );
    let authUserId = existing.rows[0]?.id;
    if (!authUserId) {
      const created = await auth.api.createUser({
        body: {
          email: member.email,
          password,
          name: member.name,
          role: "user",
          data: { emailVerified: true },
        },
      });
      authUserId = created.user.id;
    }

    await client.query(
      `INSERT INTO users (
         id, email, display_name, organization_id, auth_user_id,
         auth_onboarding_completed_at
       ) VALUES ($1, $2, $3, $4, $5, now())
       ON CONFLICT (id) DO UPDATE SET
         auth_user_id = EXCLUDED.auth_user_id,
         auth_onboarding_completed_at = EXCLUDED.auth_onboarding_completed_at,
         status = 'active',
         deleted_at = NULL,
         updated_at = now()`,
      [member.id, member.email, member.name, organizationId, authUserId],
    );

    await client.query(
      `INSERT INTO education_units (
         id, code, name, slug, organization_id, status
       ) VALUES ($1, $2, $3, $4, $5, 'active')
       ON CONFLICT (id) DO UPDATE SET
         organization_id = EXCLUDED.organization_id,
         status = 'active',
         deleted_at = NULL,
         updated_at = now()`,
      [
        member.unit,
        `E2E-${member.id.slice(-1)}`,
        `E2E Unit ${member.id.slice(-1)}`,
        `e2e-unit-${member.id.slice(-1)}`,
        organizationId,
      ],
    );
  }

  const activityUsers = [
    { key: "none", permissions: ["conversations.read"] },
    { key: "monitoring", permissions: ["monitoring.read"] },
    { key: "knowledge", permissions: ["knowledge.read"] },
    { key: "admin", permissions: ["conversations.admin_read"] },
    {
      key: "monitoring-knowledge",
      permissions: ["monitoring.read", "knowledge.read"],
    },
    {
      key: "knowledge-admin",
      permissions: ["knowledge.read", "conversations.admin_read"],
    },
    {
      key: "monitoring-admin",
      permissions: ["monitoring.read", "conversations.admin_read"],
    },
    {
      key: "all",
      permissions: [
        "monitoring.read",
        "knowledge.read",
        "conversations.admin_read",
      ],
    },
  ] as const;

  const role = await client.query<{ id: string }>(
    `INSERT INTO roles (key, name, description, is_system)
     VALUES ('e2e_staff', 'E2E Staff', 'Isolated browser-test staff role', false)
     ON CONFLICT (key) DO UPDATE SET name = EXCLUDED.name
     RETURNING id`,
  );
  const roleId = role.rows[0]?.id;
  if (!roleId) throw new Error("staff role is missing");

  await client.query(
    `INSERT INTO role_permissions (role_id, permission_id)
     SELECT $1::uuid, id
     FROM permissions
     WHERE key IN (
       'conversations.create',
       'conversations.read',
       'conversations.reply',
       'education_units.read',
       'knowledge.read',
       'knowledge.create',
       'knowledge.review',
       'knowledge.publish'
     )
     ON CONFLICT DO NOTHING`,
    [roleId],
  );

  for (const [index, member] of staff.entries()) {
    const assignmentId = `22000000-0000-4000-8000-00000000000${index + 1}`;
    await client.query(
      `INSERT INTO user_role_assignments (
         id, user_id, role_id, scope_type, status, organization_id
       ) VALUES ($1, $2, $3, 'unit', 'active', $4)
       ON CONFLICT (id) DO UPDATE SET
         user_id = EXCLUDED.user_id,
         role_id = EXCLUDED.role_id,
         status = 'active',
         organization_id = EXCLUDED.organization_id,
         updated_at = now()`,
      [assignmentId, member.id, roleId, organizationId],
    );
    await client.query(
      `INSERT INTO user_role_assignment_scopes (assignment_id, education_unit_id)
       VALUES ($1, $2)
       ON CONFLICT DO NOTHING`,
      [assignmentId, member.unit],
    );
  }

  for (const [index, member] of activityUsers.entries()) {
    const email = `activity-${member.key}@alulum.test`;
    const name = `Activity ${member.key}`;
    const userId = `20000000-0000-4000-8000-${String(101 + index).padStart(12, "0")}`;
    const assignmentId = `22000000-0000-4000-8000-${String(201 + index).padStart(12, "0")}`;
    const roleKey = `e2e_activity_${member.key.replace(/-/gu, "_")}`;

    const existing = await client.query<{ id: string }>(
      'SELECT id FROM auth."user" WHERE lower(email) = lower($1)',
      [email],
    );
    let authUserId = existing.rows[0]?.id;
    if (!authUserId) {
      const created = await auth.api.createUser({
        body: {
          email,
          password,
          name,
          role: "user",
          data: { emailVerified: true },
        },
      });
      authUserId = created.user.id;
    }

    await client.query(
      `INSERT INTO users (
         id, email, display_name, organization_id, auth_user_id,
         auth_onboarding_completed_at
       ) VALUES ($1, $2, $3, $4, $5, now())
       ON CONFLICT (id) DO UPDATE SET
         email = EXCLUDED.email,
         display_name = EXCLUDED.display_name,
         auth_user_id = EXCLUDED.auth_user_id,
         auth_onboarding_completed_at = now(),
         status = 'active',
         deleted_at = NULL,
         updated_at = now()`,
      [userId, email, name, organizationId, authUserId],
    );

    const activityRole = await client.query<{ id: string }>(
      `INSERT INTO roles (key, name, description, is_system)
       VALUES ($1, $2, 'Isolated activity-center browser-test role', false)
       ON CONFLICT (key) DO UPDATE SET name = EXCLUDED.name
       RETURNING id`,
      [roleKey, `E2E Activity ${member.key}`],
    );
    const activityRoleId = activityRole.rows[0]?.id;
    if (!activityRoleId) throw new Error(`${roleKey} role is missing`);

    await client.query("DELETE FROM role_permissions WHERE role_id = $1", [
      activityRoleId,
    ]);
    await client.query(
      `INSERT INTO role_permissions (role_id, permission_id)
       SELECT $1::uuid, id
       FROM permissions
       WHERE key = ANY($2::text[])
       ON CONFLICT DO NOTHING`,
      [activityRoleId, member.permissions],
    );

    await client.query(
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
      [assignmentId, userId, activityRoleId, organizationId],
    );
    await client.query(
      `INSERT INTO user_role_assignment_scopes (assignment_id, education_unit_id)
       VALUES ($1, $2)
       ON CONFLICT DO NOTHING`,
      [assignmentId, staff[0].unit],
    );
  }

  await client.query(
    `INSERT INTO conversations (
       id, channel_id, owner_user_id, education_unit_id, title, status
     ) VALUES
       ('23000000-0000-4000-8000-000000000001', $1,
        '20000000-0000-4000-8000-000000000001',
        '21000000-0000-4000-8000-000000000001', 'E2E staff A unit', 'active'),
       ('23000000-0000-4000-8000-000000000002', $1,
        '20000000-0000-4000-8000-000000000001',
        '21000000-0000-4000-8000-000000000002', 'E2E cross unit', 'active'),
       ('23000000-0000-4000-8000-000000000003', $1,
        '20000000-0000-4000-8000-000000000002',
        '21000000-0000-4000-8000-000000000002', 'E2E cross user', 'active')
     ON CONFLICT (id) DO UPDATE SET
       owner_user_id = EXCLUDED.owner_user_id,
       education_unit_id = EXCLUDED.education_unit_id,
       status = 'active',
       updated_at = now()`,
    [channelId],
  );

  await client.query("COMMIT");
  process.stdout.write("p84b1_e2e_seed=ready\n");
} catch (error) {
  await client.query("ROLLBACK").catch(() => undefined);
  throw error;
} finally {
  client.release();
  await pool.end();
}
