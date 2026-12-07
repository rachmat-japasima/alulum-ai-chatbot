import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { randomBytes, randomUUID } from "node:crypto";
import { once } from "node:events";
import { promisify } from "node:util";

import pg from "../../apps/web/node_modules/pg/lib/index.js";

const { Pool } = pg;
const execFileAsync = promisify(execFile);
const databaseURL = process.env.AUTH_DATABASE_URL;
assert.ok(databaseURL, "AUTH_DATABASE_URL is required");

const repositoryRoot = new URL("../../", import.meta.url).pathname;
const webRoot = `${repositoryRoot}apps/web`;
const apiRoot = `${repositoryRoot}services/api`;
const bootstrapScript = `${webRoot}/scripts/bootstrap-super-admin.ts`;
const recoveryScript = `${webRoot}/scripts/recover-super-admin-mfa.ts`;
const reconcileScript = `${webRoot}/scripts/auth-reconcile.ts`;
const pool = new Pool({ connectionString: databaseURL });
const baseEnvironment = process.env;

function webEnvironment(values = {}) {
  return {
    ...baseEnvironment,
    AUTH_DATABASE_URL: databaseURL,
    BETTER_AUTH_URL: "http://localhost:3000",
    BETTER_AUTH_SECRET: "p84e1r2-local-auth-secret-0123456789",
    AUTH_JWT_ISSUER: "http://localhost:3000",
    AUTH_JWT_AUDIENCE: "alulum-go-api",
    NODE_ENV: "test",
    AUTH_E2E_TEST_MODE: "true",
    AUTH_EMAIL_TEST_CAPTURE_PATH:
      process.env.AUTH_EMAIL_TEST_CAPTURE_PATH ??
      "/tmp/p84e1r2-email-capture.ndjson",
    ...values,
  };
}

async function runScript(path, args = [], environment = {}, expectFailure = false) {
  try {
    const result = await execFileAsync(
      process.execPath,
      ["--experimental-strip-types", path, ...args],
      { cwd: path.includes("scripts/") ? webRoot : repositoryRoot, env: webEnvironment(environment) },
    );
    if (expectFailure) throw new Error(`${path} unexpectedly succeeded`);
    return result.stdout;
  } catch (error) {
    if (expectFailure) return `${error.stdout ?? ""}\n${error.stderr ?? ""}`;
    throw error;
  }
}

async function queryOne(sql, values = []) {
  const result = await pool.query(sql, values);
  return result.rows[0] ?? null;
}

async function auditCounts(eventType) {
  const row = await queryOne(
    `SELECT
       (SELECT count(*)::int FROM security_audit_operations WHERE event_type = $1) AS operations,
       (SELECT count(*)::int FROM security_audit_events WHERE event_type = $1) AS events`,
    [eventType],
  );
  return row;
}

async function createAuthUser(email, name, ownerToken = null) {
  const source = `
import { createAppAuth, readAppAuthConfig } from "./lib/auth/better-auth.ts";
const { auth, pool } = createAppAuth(readAppAuthConfig());
try {
  const created = await auth.api.createUser({ body: {
    email: ${JSON.stringify(email)},
    password: ${JSON.stringify(randomBytes(24).toString("base64url"))},
    name: ${JSON.stringify(name)},
    role: "user",
    data: { emailVerified: true, trustedProvisioningOwner: ${JSON.stringify(ownerToken)} }
  }});
  process.stdout.write(created.user.id);
} finally { await pool.end(); }`;
  const child = spawn(
    process.execPath,
    ["--experimental-strip-types", "--input-type=module", "-"],
    { cwd: webRoot, env: webEnvironment(), stdio: ["pipe", "pipe", "pipe"] },
  );
  child.stdin.end(source);
  let stdout = "";
  let stderr = "";
  child.stdout.on("data", (chunk) => (stdout += chunk));
  child.stderr.on("data", (chunk) => (stderr += chunk));
  const [code] = await once(child, "close");
  if (code !== 0) {
    throw new Error(`create auth user failed: ${stderr}`);
  }
  return stdout.trim();
}

async function installRejectTrigger(functionName, triggerName) {
  await pool.query(`
    CREATE OR REPLACE FUNCTION ${functionName}() RETURNS trigger AS $$
    BEGIN
      RAISE EXCEPTION 'p84e1r2 injected audit failure';
    END;
    $$ LANGUAGE plpgsql;
    DROP TRIGGER IF EXISTS ${triggerName} ON security_audit_events;
    CREATE TRIGGER ${triggerName}
    BEFORE INSERT ON security_audit_events
    FOR EACH ROW EXECUTE FUNCTION ${functionName}();
  `);
}

async function dropRejectTrigger(functionName, triggerName) {
  await pool.query(`
    DROP TRIGGER IF EXISTS ${triggerName} ON security_audit_events;
    DROP FUNCTION IF EXISTS ${functionName}();
  `);
}

async function installSlowUserUpdateTrigger() {
  await pool.query(`
    CREATE OR REPLACE FUNCTION p84e1r2_slow_user_update() RETURNS trigger AS $$
    BEGIN
      PERFORM pg_sleep(5);
      RETURN NEW;
    END;
    $$ LANGUAGE plpgsql;
    DROP TRIGGER IF EXISTS p84e1r2_slow_user_update ON users;
    CREATE TRIGGER p84e1r2_slow_user_update
    BEFORE INSERT OR UPDATE ON users
    FOR EACH ROW EXECUTE FUNCTION p84e1r2_slow_user_update();
  `);
}

async function waitFor(predicate, timeoutMs = 10_000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (await predicate()) return;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw new Error("timed out waiting for process interruption boundary");
}

async function waitForProcessBoundary(script, args, environment, predicate) {
  const child = spawn(
    process.execPath,
    ["--experimental-strip-types", script, ...args],
    {
    cwd: webRoot,
    env: webEnvironment(environment),
    stdio: ["ignore", "pipe", "pipe"],
    },
  );
  let stdout = "";
  let stderr = "";
  child.stdout.on("data", (chunk) => (stdout += chunk));
  child.stderr.on("data", (chunk) => (stderr += chunk));
  await waitFor(predicate);
  child.kill("SIGKILL");
  const [code] = await once(child, "close");
  assert.equal(code, null, `child exited before interruption: ${stdout}${stderr}`);
}

const bootstrapToken = randomBytes(32).toString("base64url");
const bootstrapOperationID = randomUUID();
const bootstrapEmail = `bootstrap-${randomUUID()}@alulum.test`;
const bootstrapPassword = `Boot-${randomBytes(24).toString("base64url")}`;
const bootstrapEnvironment = {
  AUTH_BOOTSTRAP_EMAIL: bootstrapEmail,
  AUTH_BOOTSTRAP_PASSWORD: bootstrapPassword,
  AUTH_BOOTSTRAP_NAME: "Bootstrap Super Admin",
  AUTH_BOOTSTRAP_OPERATION_ID: bootstrapOperationID,
  AUTH_BOOTSTRAP_TOKEN_SUPPLIED: bootstrapToken,
  AUTH_BOOTSTRAP_TOKEN_EXPECTED: bootstrapToken,
};

try {
  await pool.query(
    "ALTER TABLE security_audit_operations RENAME TO p84e1r2_audit_unavailable",
  );
  const beforeIntentFailure = await runScript(
    bootstrapScript,
    [],
    bootstrapEnvironment,
    true,
  );
  assert.match(beforeIntentFailure, /p84e1r2_audit_unavailable|does not exist/iu);
  assert.equal(
    (await queryOne('SELECT count(*)::int AS count FROM auth."user"')).count,
    0,
  );
  await pool.query(
    "ALTER TABLE p84e1r2_audit_unavailable RENAME TO security_audit_operations",
  );

  await installRejectTrigger("p84e1r2_reject_bootstrap_audit", "p84e1r2_reject_bootstrap_audit");
  const afterIdentityFailure = await runScript(
    bootstrapScript,
    [],
    bootstrapEnvironment,
    true,
  );
  assert.match(afterIdentityFailure, /injected audit failure/iu);
  assert.equal(
    (await queryOne('SELECT count(*)::int AS count FROM auth."user"')).count,
    1,
  );
  assert.equal((await queryOne("SELECT count(*)::int AS count FROM users")).count, 0);
  const interruptedBootstrap = await queryOne(
    `SELECT state, metadata
     FROM security_audit_operations
     WHERE event_type = 'system.bootstrap_super_admin'`,
  );
  assert.equal(interruptedBootstrap.state, "intent");
  assert.equal(interruptedBootstrap.metadata.lifecycle_phase, "identity_owned");
  assert.deepEqual(await auditCounts("system.bootstrap_super_admin"), {
    operations: 1,
    events: 0,
  });
  await dropRejectTrigger("p84e1r2_reject_bootstrap_audit", "p84e1r2_reject_bootstrap_audit");

  await installSlowUserUpdateTrigger();
  await waitForProcessBoundary(
    bootstrapScript,
    [],
    bootstrapEnvironment,
    async () =>
      (
        await queryOne(
          `SELECT count(*)::int AS count
           FROM pg_stat_activity
           WHERE query LIKE 'INSERT INTO users%'
             AND wait_event = 'PgSleep'`,
        )
      ).count > 0,
  );
  await pool.query("DROP TRIGGER IF EXISTS p84e1r2_slow_user_update ON users");
  await pool.query("DROP FUNCTION IF EXISTS p84e1r2_slow_user_update()");
  assert.equal((await queryOne("SELECT count(*)::int AS count FROM users")).count, 0);
  assert.equal(
    (
      await queryOne(
        "SELECT metadata->>'lifecycle_phase' AS phase FROM security_audit_operations WHERE event_type = 'system.bootstrap_super_admin'",
      )
    ).phase,
    "identity_owned",
  );

  await Promise.all([
    runScript(bootstrapScript, [], bootstrapEnvironment),
    runScript(bootstrapScript, [], bootstrapEnvironment),
  ]);
  assert.deepEqual(await auditCounts("system.bootstrap_super_admin"), {
    operations: 1,
    events: 1,
  });
  assert.equal(
    (await queryOne('SELECT count(*)::int AS count FROM auth."user"')).count,
    1,
  );
  assert.equal((await queryOne("SELECT count(*)::int AS count FROM users")).count, 1);
  assert.equal(
    (await queryOne(
      `SELECT count(*)::int AS count
       FROM user_role_assignments assignment
       JOIN roles ON roles.id = assignment.role_id
       WHERE roles.key = 'super_admin' AND assignment.status = 'active'`,
    )).count,
    2,
  );

  await Promise.all([
    runScript(bootstrapScript, [], bootstrapEnvironment),
    runScript(bootstrapScript, [], bootstrapEnvironment),
  ]);
  assert.deepEqual(await auditCounts("system.bootstrap_super_admin"), {
    operations: 1,
    events: 1,
  });

  const superAdmin = await queryOne(
    `SELECT users.id, users.auth_user_id, users.organization_id
     FROM users WHERE lower(users.email) = lower($1)`,
    [bootstrapEmail],
  );
  assert.ok(superAdmin);

  const recover = (operationID) => ({
    AUTH_RECOVERY_TOKEN_SUPPLIED: "recovery-token-0123456789abcdef0123456789",
    AUTH_RECOVERY_TOKEN_EXPECTED: "recovery-token-0123456789abcdef0123456789",
    AUTH_RECOVERY_CONFIRM: "RESET_SUPER_ADMIN_MFA",
    AUTH_RECOVERY_OPERATION_ID: operationID,
    AUTH_RECOVERY_EMAIL: bootstrapEmail,
    AUTH_RECOVERY_REASON: "P84 E1-R2 isolated break-glass verification",
  });

  const initialCredential = await queryOne(
    'SELECT password FROM auth.account WHERE "userId" = $1 AND "providerId" = \'credential\'',
    [superAdmin.auth_user_id],
  );
  assert.ok(initialCredential?.password);
  const unavailableRecoveryID = randomUUID();
  await pool.query(
    "ALTER TABLE security_audit_operations RENAME TO p84e1r2_audit_unavailable",
  );
  const beforeRecoveryIntent = await runScript(
    recoveryScript,
    [],
    recover(unavailableRecoveryID),
    true,
  );
  assert.match(beforeRecoveryIntent, /p84e1r2_audit_unavailable|does not exist/iu);
  assert.equal(
    (await queryOne(
      'SELECT password FROM auth.account WHERE "userId" = $1 AND "providerId" = \'credential\'',
      [superAdmin.auth_user_id],
    )).password,
    initialCredential.password,
  );
  await pool.query(
    "ALTER TABLE p84e1r2_audit_unavailable RENAME TO security_audit_operations",
  );

  const interruptedRecoveryID = randomUUID();
  await installSlowUserUpdateTrigger();
  await waitForProcessBoundary(
    recoveryScript,
    [],
    recover(interruptedRecoveryID),
    async () =>
      (
        await queryOne(
          'SELECT password FROM auth.account WHERE "userId" = $1 AND "providerId" = \'credential\'',
          [superAdmin.auth_user_id],
        )
      ).password !== initialCredential.password,
  );
  await pool.query("DROP TRIGGER IF EXISTS p84e1r2_slow_user_update ON users");
  await pool.query("DROP FUNCTION IF EXISTS p84e1r2_slow_user_update()");
  const interruptedRecovery = await queryOne(
    `SELECT state, metadata FROM security_audit_operations
     WHERE event_type = 'system.break_glass_mfa_reset'`,
  );
  assert.equal(interruptedRecovery.state, "intent");
  assert.equal(interruptedRecovery.metadata.lifecycle_phase, "credential_prepared");
  assert.deepEqual(await auditCounts("system.break_glass_mfa_reset"), {
    operations: 1,
    events: 0,
  });
  assert.equal(
    (await queryOne(
      "SELECT count(*)::int AS count FROM auth_recovery_actions WHERE state = 'completed'",
    )).count,
    0,
  );

  await runScript(recoveryScript, [], recover(interruptedRecoveryID));
  await runScript(recoveryScript, [], recover(interruptedRecoveryID));
  assert.deepEqual(await auditCounts("system.break_glass_mfa_reset"), {
    operations: 1,
    events: 1,
  });
  assert.equal(
    (await queryOne(
      "SELECT count(*)::int AS count FROM auth_recovery_actions WHERE state = 'completed'",
    )).count,
    1,
  );

  const finalizationRecoveryID = randomUUID();
  await installRejectTrigger("p84e1r2_reject_recovery_audit", "p84e1r2_reject_recovery_audit");
  await runScript(recoveryScript, [], recover(finalizationRecoveryID), true);
  await dropRejectTrigger("p84e1r2_reject_recovery_audit", "p84e1r2_reject_recovery_audit");
  const finalizationPending = await queryOne(
    `SELECT id, state, metadata FROM security_audit_operations
     WHERE event_type = 'system.break_glass_mfa_reset'
       AND metadata->>'lifecycle_phase' = 'credential_prepared'`,
  );
  assert.equal(finalizationPending.state, "intent");
  await runScript(recoveryScript, [], recover(finalizationRecoveryID));

  const concurrentRecoveryID = randomUUID();
  await Promise.all([
    runScript(recoveryScript, [], recover(concurrentRecoveryID)),
    runScript(recoveryScript, [], recover(concurrentRecoveryID)),
  ]);
  assert.equal(
    (await queryOne(
      "SELECT count(*)::int AS count FROM auth_recovery_actions WHERE state = 'completed'",
    )).count,
    3,
  );
  assert.equal(
    (await queryOne(
      "SELECT count(*)::int AS count FROM security_audit_events WHERE event_type = 'system.break_glass_mfa_reset'",
    )).count,
    3,
  );

  const organizationID = superAdmin.organization_id;
  const authorizedRole = await queryOne(
    "SELECT id FROM roles WHERE key = 'authorized_staff'",
  );
  assert.ok(authorizedRole?.id);

  async function createFailedInvitation(expiresAt = "now() + interval '1 hour'") {
    const email = `reconcile-${randomUUID()}@alulum.test`;
    const invitationID = randomUUID();
    const authUserID = await createAuthUser(
      email,
      "Reconciliation Staff",
      `staff_invitation:${invitationID}`,
    );
    const invitation = await queryOne(
      `INSERT INTO staff_invitations (
         id, email, email_normalized, display_name, organization_id, role_id,
         scope_type, created_by, state, auth_user_id, failure_code, expires_at
       ) VALUES ($5, $1::text, lower($1::text), 'Reconciliation Staff', $2, $3, 'all_units', $4,
                 'failed', NULL, 'PROVISIONING_INTERRUPTED', ${expiresAt})
       RETURNING id`,
      [email, organizationID, authorizedRole.id, superAdmin.id, invitationID],
    );
    return { id: invitation.id, email, authUserID };
  }

  const firstInvitation = await createFailedInvitation();
  await pool.query(
    "ALTER TABLE security_audit_operations RENAME TO p84e1r2_audit_unavailable",
  );
  const beforeInvitationIntent = await runScript(
    reconcileScript,
    ["--repair"],
    {},
    true,
  );
  assert.match(beforeInvitationIntent, /p84e1r2_audit_unavailable|does not exist/iu);
  assert.equal(
    (await queryOne("SELECT state FROM staff_invitations WHERE id = $1", [firstInvitation.id])).state,
    "failed",
  );
  await pool.query(
    "ALTER TABLE p84e1r2_audit_unavailable RENAME TO security_audit_operations",
  );

  await installRejectTrigger("p84e1r2_reject_invitation_audit", "p84e1r2_reject_invitation_audit");
  await runScript(reconcileScript, ["--repair"], {}, true);
  assert.equal(
    (await queryOne("SELECT state FROM staff_invitations WHERE id = $1", [firstInvitation.id])).state,
    "failed",
  );
  assert.equal(
    (await queryOne("SELECT count(*)::int AS count FROM users WHERE lower(email) = $1", [firstInvitation.email])).count,
    0,
  );
  await dropRejectTrigger("p84e1r2_reject_invitation_audit", "p84e1r2_reject_invitation_audit");

  await Promise.all([
    runScript(reconcileScript, ["--repair"]),
    runScript(reconcileScript, ["--repair"]),
  ]);
  await Promise.all([
    runScript(reconcileScript, ["--repair"]),
    runScript(reconcileScript, ["--repair"]),
  ]);
  assert.deepEqual(
    await queryOne(
      `SELECT state, application_user_id IS NOT NULL AS provisioned
       FROM staff_invitations WHERE id = $1`,
      [firstInvitation.id],
    ),
    { state: "ready", provisioned: true },
  );
  assert.equal(
    (await queryOne("SELECT count(*)::int AS count FROM users WHERE lower(email) = $1", [firstInvitation.email])).count,
    1,
  );
  assert.equal(
    (await queryOne(
      `SELECT count(*)::int AS count
       FROM user_role_assignments assignment
       JOIN users ON users.id = assignment.user_id
       WHERE lower(users.email) = $1 AND assignment.status = 'active'`,
      [firstInvitation.email],
    )).count,
    1,
  );

  const expiredInvitation = await createFailedInvitation("now() - interval '1 minute'");
  await runScript(reconcileScript, ["--repair"]);
  assert.equal(
    (await queryOne("SELECT state FROM staff_invitations WHERE id = $1", [expiredInvitation.id])).state,
    "expired",
  );
  assert.equal(
    (await queryOne("SELECT count(*)::int AS count FROM users WHERE lower(email) = $1", [expiredInvitation.email])).count,
    0,
  );

  const auditPayloads = await pool.query(
    `SELECT metadata::text AS metadata FROM security_audit_operations
     UNION ALL
     SELECT metadata::text AS metadata FROM security_audit_events`,
  );
  const serializedAudit = auditPayloads.rows.map((row) => row.metadata).join("\n");
  assert.doesNotMatch(serializedAudit, /bootstrap-.*@alulum\.test|reconcile-.*@alulum\.test/iu);
  assert.doesNotMatch(
    serializedAudit,
    /recovery-token-|password|backup.?code|totp|session_token/iu,
  );

  const migrationMarker = `p84e1r2-migration-${randomUUID()}`;
  await pool.query(
    `INSERT INTO security_audit_events (event_type, outcome)
     VALUES ($1, 'indeterminate')`,
    [migrationMarker],
  );
  await execFileAsync(
    "go",
    ["run", "./cmd/migrate", "-direction", "down", "-steps", "1"],
    { cwd: apiRoot, env: { ...process.env, DATABASE_URL: databaseURL } },
  );
  assert.equal(
    (await queryOne(
      "SELECT count(*)::int AS count FROM security_audit_events WHERE event_type = $1 AND outcome = 'indeterminate'",
      [migrationMarker],
    )).count,
    1,
  );
  assert.equal(
    (await queryOne(
      "SELECT count(*)::int AS count FROM information_schema.tables WHERE table_schema = 'public' AND table_name = 'security_audit_operations'",
    )).count,
    1,
  );
  assert.equal(
    (await queryOne(
      "SELECT count(*)::int AS count FROM security_audit_operations",
    )).count > 0,
    true,
  );
  await execFileAsync(
    "go",
    ["run", "./cmd/migrate", "-direction", "up"],
    { cwd: apiRoot, env: { ...process.env, DATABASE_URL: databaseURL } },
  );

  process.stdout.write(
    "PASS: bootstrap, break-glass recovery, invitation reconciliation, and migration lifecycle are durable and idempotent\n",
  );
} finally {
  await pool.end();
}
