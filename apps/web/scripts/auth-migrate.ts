import { getMigrations } from "better-auth/db/migration";
import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";

const { auth, pool } = createAppAuth(readAppAuthConfig());

try {
  const migrations = await getMigrations(auth.options);
  if (migrations.unsafeChanges.length > 0 || migrations.schemaProblems.length > 0) {
    throw new Error("Better Auth migration plan contains unsafe or incompatible changes");
  }
  await migrations.runMigrations();
  await pool.query(`
    CREATE OR REPLACE FUNCTION protect_trusted_provisioning_owner() RETURNS trigger AS $$
    BEGIN
        IF OLD."trustedProvisioningOwner" IS NOT NULL
           AND OLD."trustedProvisioningOwner" IS DISTINCT FROM NEW."trustedProvisioningOwner" THEN
            RAISE EXCEPTION 'trusted provisioning ownership cannot be reassigned';
        END IF;
        IF OLD."trustedProvisioningOwner" IS NULL
           AND NEW."trustedProvisioningOwner" IS NOT NULL THEN
            RAISE EXCEPTION 'trusted provisioning ownership must be established at identity creation';
        END IF;
        RETURN NEW;
    END;
    $$ LANGUAGE plpgsql;
    DROP TRIGGER IF EXISTS auth_user_trusted_owner_immutable ON auth."user";
    CREATE TRIGGER auth_user_trusted_owner_immutable
    BEFORE UPDATE ON auth."user"
    FOR EACH ROW EXECUTE FUNCTION protect_trusted_provisioning_owner();
  `);
  const tables = await pool.query<{ table_name: string }>(
    `SELECT table_name
     FROM information_schema.tables
     WHERE table_schema = 'auth'
     ORDER BY table_name`,
  );
  const required = new Set(["account", "jwks", "session", "twoFactor", "user", "verification"]);
  const actual = new Set(tables.rows.map((row) => row.table_name));
  for (const table of required) {
    if (!actual.has(table)) throw new Error(`Better Auth table is missing: ${table}`);
  }
  process.stdout.write("better_auth_schema=ready\n");
} finally {
  await pool.end();
}
