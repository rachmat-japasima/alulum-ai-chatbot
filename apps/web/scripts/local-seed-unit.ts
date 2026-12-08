import { Pool } from "pg";

const UNIT_ID = "21000000-0000-4000-8000-000000000001";

const databaseURL = process.env.AUTH_DATABASE_URL?.trim();
if (!databaseURL) throw new Error("AUTH_DATABASE_URL is required");

const pool = new Pool({ connectionString: databaseURL, max: 1 });
try {
  const organization = await pool.query<{ id: string }>(
    "SELECT id FROM organizations WHERE key = 'yayasan-al-ulum' AND status = 'active'",
  );
  const organizationID = organization.rows[0]?.id;
  if (!organizationID) throw new Error("seed organization is missing");

  await pool.query(
    `INSERT INTO education_units (
       id, code, name, slug, organization_id, status
     ) VALUES ($1, 'LOCAL-CORE', 'Local Core Test Unit', 'local-core-test-unit', $2, 'active')
     ON CONFLICT (id) DO UPDATE SET
       code = EXCLUDED.code,
       name = EXCLUDED.name,
       slug = EXCLUDED.slug,
       organization_id = EXCLUDED.organization_id,
       status = 'active',
       deleted_at = NULL,
       updated_at = now()`,
    [UNIT_ID, organizationID],
  );
  process.stdout.write(`local_seed_unit=ready id=${UNIT_ID}\n`);
} finally {
  await pool.end();
}
