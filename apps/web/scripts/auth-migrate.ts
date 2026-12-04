import { getMigrations } from "better-auth/db/migration";
import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";

const { auth, pool } = createAppAuth(readAppAuthConfig());

try {
  const migrations = await getMigrations(auth.options);
  if (migrations.unsafeChanges.length > 0 || migrations.schemaProblems.length > 0) {
    throw new Error("Better Auth migration plan contains unsafe or incompatible changes");
  }
  await migrations.runMigrations();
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
