import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { createHash, createHmac, randomBytes, randomUUID } from "node:crypto";
import { once } from "node:events";
import { existsSync, readdirSync, readFileSync } from "node:fs";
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
const auditReconcileScript = `${webRoot}/scripts/auth-audit-reconcile.ts`;
const migrationVersions = readdirSync(`${apiRoot}/migrations`)
  .map((name) => /^(\d+)_.*\.up\.sql$/u.exec(name))
  .filter(Boolean)
  .map((match) => Number.parseInt(match[1], 10));
assert.ok(migrationVersions.length > 0, "expected SQL migration files");
const latestMigrationVersion = Math.max(...migrationVersions);
const rollbackTargetVersion = 9;
const rollbackMigrationSteps = migrationVersions.filter(
  (version) => version > rollbackTargetVersion,
).length;
assert.ok(
  rollbackMigrationSteps > 0,
  `expected migrations above version ${rollbackTargetVersion}`,
);
const pool = new Pool({ connectionString: databaseURL });
const baseEnvironment = process.env;
let scenarios = 0;
const trustedAuditSecret = "p84e1r4-local-auth-secret-0123456789";

function pass() {
  scenarios += 1;
}

function webEnvironment(values = {}) {
  return {
    ...baseEnvironment,
    AUTH_DATABASE_URL: databaseURL,
    BETTER_AUTH_URL: "http://localhost:3000",
    BETTER_AUTH_SECRET: trustedAuditSecret,
    AUTH_JWT_ISSUER: "http://localhost:3000",
    AUTH_JWT_AUDIENCE: "alulum-go-api",
    NODE_ENV: "test",
    AUTH_E2E_TEST_MODE: "true",
    AUTH_EMAIL_TEST_CAPTURE_PATH:
      process.env.AUTH_EMAIL_TEST_CAPTURE_PATH ??
      "/tmp/p84e1r4-email-capture.ndjson",
    ...values,
  };
}

async function runScript(path, args = [], environment = {}) {
  try {
    const result = await execFileAsync(
      process.execPath,
      ["--experimental-strip-types", path, ...args],
      { cwd: webRoot, env: webEnvironment(environment) },
    );
    return { status: 0, stdout: result.stdout, stderr: result.stderr };
  } catch (error) {
    return {
      status: typeof error.code === "number" ? error.code : 1,
      stdout: error.stdout ?? "",
      stderr: error.stderr ?? String(error),
    };
  }
}

function recoveryTracePath(operationID) {
  const capturePath =
    process.env.AUTH_EMAIL_TEST_CAPTURE_PATH ??
    "/tmp/p84e1r4-email-capture.ndjson";
  return `${capturePath}.recovery-${operationID}.trace`;
}

function assertNoCredentialPhase(operationID) {
  const tracePath = recoveryTracePath(operationID);
  if (!existsSync(tracePath)) return;
  assert.doesNotMatch(
    readFileSync(tracePath, "utf8"),
    /credential_(?:preparation|mutation)_started/u,
  );
}

function assertCredentialPhases(operationID) {
  const trace = readFileSync(recoveryTracePath(operationID), "utf8");
  assert.match(trace, /credential_preparation_started/u);
  assert.match(trace, /credential_mutation_started/u);
}

async function queryOne(sql, values = []) {
  const result = await pool.query(sql, values);
  return result.rows[0] ?? null;
}

async function createAuthUser(email, name, options = {}) {
  const password = options.password ?? randomBytes(24).toString("base64url");
  const owner = options.owner ?? null;
  const source = `
import { createAppAuth, readAppAuthConfig } from "./lib/auth/better-auth.ts";
const { auth, pool } = createAppAuth(readAppAuthConfig());
try {
  const created = await auth.api.createUser({ body: {
    email: ${JSON.stringify(email)},
    password: ${JSON.stringify(password)},
    name: ${JSON.stringify(name)},
    role: "user",
    data: {
      emailVerified: true,
      trustedProvisioningOwner: ${JSON.stringify(owner)}
    }
  }});
  process.stdout.write(created.user.id);
} finally { await pool.end(); }`;
  const child = spawn(
    process.execPath,
    ["--experimental-strip-types", "--input-type=module", "-"],
    {
      cwd: webRoot,
      env: webEnvironment(
        options.databaseURL ? { AUTH_DATABASE_URL: options.databaseURL } : {},
      ),
      stdio: ["pipe", "pipe", "pipe"],
    },
  );
  child.stdin.end(source);
  let stdout = "";
  let stderr = "";
  child.stdout.on("data", (chunk) => (stdout += chunk));
  child.stderr.on("data", (chunk) => (stderr += chunk));
  const [code] = await once(child, "close");
  if (code !== 0) throw new Error(`create auth user failed: ${stderr}`);
  if (options.mfaEnabled) {
    await pool.query(
      'UPDATE auth."user" SET "twoFactorEnabled" = true WHERE id = $1',
      [stdout.trim()],
    );
  }
  return { id: stdout.trim(), password };
}

async function credentialHash(authUserID) {
  const row = await queryOne(
    'SELECT password FROM auth.account WHERE "userId" = $1 AND "providerId" = \'credential\'',
    [authUserID],
  );
  return row?.password ?? null;
}

function recordID(namespace, value) {
  const bytes = createHash("sha256")
    .update(`${namespace}\0${value}`)
    .digest()
    .subarray(0, 16);
  bytes[6] = (bytes[6] & 0x0f) | 0x50;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = bytes.toString("hex");
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

function legacyCredentialFingerprint(shape, secret, operationID, authUserID, hash) {
  const namespace = shape === "immediate" ? "fingerprint:recovery-credential" : "fingerprint:credential";
  const value =
    shape === "immediate" ? `${operationID}:${authUserID}:${hash}` : hash;
  return createHmac("sha256", secret).update(`${namespace}\0${value}`).digest("hex");
}

function legacyAuditID(shape, secret, operationID, authUserID) {
  const namespace =
    shape === "immediate"
      ? "break-glass-super-admin-mfa-operation"
      : "break-glass-super-admin-mfa";
  const value =
    shape === "immediate" ? operationID : `${operationID}:${authUserID}`;
  const idempotencyKey = createHmac("sha256", secret)
    .update(`${namespace}\0${value}`)
    .digest("hex");
  return recordID(
    "security-audit-operation",
    `system.break_glass_mfa_reset\0${idempotencyKey}`,
  );
}

function currentAuditID(operationID) {
  const idempotencyKey = createHash("sha256")
    .update(`break-glass-super-admin-mfa-operation\0${operationID}`)
    .digest("hex");
  return recordID(
    "security-audit-operation",
    `system.break_glass_mfa_reset\0${idempotencyKey}`,
  );
}

async function insertRecoveryAudit({
  id,
  target,
  metadata,
  state = "intent",
  outcome = null,
  actorUserID = target.user.id,
  targetType = "application_user",
}) {
  await pool.query(
    `INSERT INTO security_audit_operations (
       id, event_type, state, outcome, actor_user_id, actor_auth_subject,
       organization_id, target_type, target_id, completed_at, finalized_at,
       metadata
     ) VALUES ($1, 'system.break_glass_mfa_reset', $2::varchar, $3, $4, $5, $6,
               $9::varchar, $7,
               CASE WHEN $2::varchar IN ('completed', 'finalized') THEN now() ELSE NULL END,
               CASE WHEN $2::varchar = 'finalized' THEN now() ELSE NULL END,
               $8::jsonb)`,
    [
      id,
      state,
      outcome,
      actorUserID,
      target.authUser.id,
      target.user.organization_id,
      target.user.id,
      JSON.stringify(metadata),
      targetType,
    ],
  );
  if (state === "finalized") {
    await pool.query(
      `INSERT INTO security_audit_events (
         event_type, outcome, actor_user_id, actor_auth_subject,
         organization_id, metadata, operation_id
       ) VALUES ('system.break_glass_mfa_reset', $1, $2, $3, $4, $5::jsonb, $6)`,
      [
        outcome,
        target.user.id,
        target.authUser.id,
        target.user.organization_id,
        JSON.stringify(metadata),
        id,
      ],
    );
  }
}

async function insertRecoveryBinding({
  operationID,
  target,
  state,
  persistOperationID = true,
}) {
  const id = recordID("break-glass-recovery-action", operationID);
  await pool.query(
    `INSERT INTO auth_recovery_actions (
       id, operation_id, target_user_id, target_auth_user_id, requested_by,
       organization_id, action, state, reason, completed_at
     ) VALUES ($1, $2, $3, $4, $3, $5, 'break_glass_mfa_reset', $6::varchar,
               'Legacy recovery compatibility fixture',
               CASE WHEN $6::varchar = 'completed' THEN now() ELSE NULL END)`,
    [
      id,
      persistOperationID ? operationID : null,
      target.user.id,
      target.authUser.id,
      target.user.organization_id,
      state,
    ],
  );
  return id;
}

async function insertRecoveryOutbox({
  operationID,
  recoveryActionID,
  targetAuthUserID,
  state = "delivered",
}) {
  await pool.query(
    `INSERT INTO recovery_notification_outbox (
       id, operation_id, recovery_action_id, target_auth_user_id,
       notification_type, state, attempt_count, delivered_at
     ) VALUES ($1, $2, $3, $4, 'password_reset', $5::varchar, 1,
               CASE WHEN $5::varchar = 'delivered' THEN now() ELSE NULL END)`,
    [
      recordID("break-glass-notification", operationID),
      operationID,
      recoveryActionID,
      targetAuthUserID,
      state,
    ],
  );
}

async function countRecoveryAudits(operationID) {
  return (
    await queryOne(
      `SELECT count(*)::int AS count
       FROM security_audit_operations
       WHERE event_type = 'system.break_glass_mfa_reset'
         AND (
           metadata->>'recovery_operation_id' = $1
           OR metadata->>'recovery_action_id' = $2
         )`,
      [operationID, recordID("break-glass-recovery-action", operationID)],
    )
  ).count;
}

async function installSlowUserUpdateTrigger() {
  await pool.query(`
    CREATE OR REPLACE FUNCTION p84e1r4_slow_user_update() RETURNS trigger AS $$
    BEGIN
      PERFORM pg_sleep(5);
      RETURN NEW;
    END;
    $$ LANGUAGE plpgsql;
    DROP TRIGGER IF EXISTS p84e1r4_slow_user_update ON users;
    CREATE TRIGGER p84e1r4_slow_user_update
    BEFORE INSERT OR UPDATE ON users
    FOR EACH ROW EXECUTE FUNCTION p84e1r4_slow_user_update();
  `);
}

async function installFailingCredentialUpdateTrigger() {
  await pool.query(`
    CREATE OR REPLACE FUNCTION p84e1r4_failing_credential_update() RETURNS trigger AS $$
    BEGIN
      RAISE EXCEPTION 'injected credential mutation failure';
      RETURN NEW;
    END;
    $$ LANGUAGE plpgsql;
    DROP TRIGGER IF EXISTS p84e1r4_failing_credential_update ON auth.account;
    CREATE TRIGGER p84e1r4_failing_credential_update
    BEFORE UPDATE ON auth.account
    FOR EACH ROW EXECUTE FUNCTION p84e1r4_failing_credential_update();
  `);
}

async function removeFailingCredentialUpdateTrigger() {
  await pool.query("DROP TRIGGER IF EXISTS p84e1r4_failing_credential_update ON auth.account");
  await pool.query("DROP FUNCTION IF EXISTS p84e1r4_failing_credential_update()");
}

async function createSuperAdmin(email, name, password) {
  const organization = await queryOne(
    "SELECT id FROM organizations WHERE key = 'yayasan-al-ulum'",
  );
  assert.ok(organization);
  const authUser = await createAuthUser(email, name, { password });
  const user = await queryOne(
    `INSERT INTO users (
       email, display_name, organization_id, auth_user_id, auth_onboarding_completed_at
     ) VALUES ($1, $2, $3, $4, now()) RETURNING id`,
    [email, name, organization.id, authUser.id],
  );
  await pool.query(
    `INSERT INTO user_role_assignments (
       user_id, role_id, scope_type, status, organization_id
     ) SELECT $1, roles.id, 'system', 'active', $2
       FROM roles WHERE roles.key = 'super_admin'`,
    [user.id, organization.id],
  );
  return { authUser, user: { ...user, organization_id: organization.id } };
}

async function createRecoveryFixtureAdmin(label) {
  const email = `legacy-${label}-${randomUUID()}@alulum.test`;
  const password = `Legacy-${label}-password-2026!`;
  const target = await createSuperAdmin(
    email,
    `Legacy ${label} Super Admin`,
    password,
  );
  return { email, password, ...target };
}

async function waitFor(predicate, timeoutMs = 10_000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (await predicate()) return;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw new Error("timed out waiting for process interruption boundary");
}

async function waitForProcessBoundary(script, environment, predicate) {
  const child = spawn(
    process.execPath,
    ["--experimental-strip-types", script],
    {
      cwd: webRoot,
      env: webEnvironment(environment),
      stdio: ["ignore", "pipe", "pipe"],
    },
  );
  let output = "";
  child.stdout.on("data", (chunk) => (output += chunk));
  child.stderr.on("data", (chunk) => (output += chunk));
  await waitFor(predicate);
  child.kill("SIGKILL");
  const [code] = await once(child, "close");
  assert.equal(code, null, `child exited before interruption: ${output}`);
}

async function runMigration(url, direction, steps = 0) {
  const args = ["run", "./cmd/migrate", "-direction", direction];
  if (steps > 0) args.push("-steps", String(steps));
  return execFileAsync("go", args, {
    cwd: apiRoot,
    env: { ...process.env, DATABASE_URL: url },
  });
}

const bootstrapToken = randomBytes(32).toString("base64url");
const preexistingEmail = `preexisting-${randomUUID()}@alulum.test`;
const bootstrapEmail = `bootstrap-${randomUUID()}@alulum.test`;
const bootstrapOperationID = randomUUID();
const rejectedBootstrapOperationID = randomUUID();
const bootstrapPassword = `Boot-${randomBytes(24).toString("base64url")}`;

function bootstrapEnvironment(operationID, email = bootstrapEmail, values = {}) {
  return {
    AUTH_BOOTSTRAP_OPERATION_ID: operationID,
    AUTH_BOOTSTRAP_EMAIL: email,
    AUTH_BOOTSTRAP_PASSWORD: bootstrapPassword,
    AUTH_BOOTSTRAP_NAME: "Bootstrap Super Admin",
    AUTH_BOOTSTRAP_TOKEN_SUPPLIED: bootstrapToken,
    AUTH_BOOTSTRAP_TOKEN_EXPECTED: bootstrapToken,
    ...values,
  };
}

const recoveryToken = "p84e1r4-recovery-token-0123456789abcdef";
const rotatedTrustedAuditSecret =
  "p84e1r4-rotated-auth-secret-fedcba9876543210";
function recoveryEnvironment(operationID, email) {
  return {
    AUTH_RECOVERY_TOKEN_SUPPLIED: recoveryToken,
    AUTH_RECOVERY_TOKEN_EXPECTED: recoveryToken,
    AUTH_RECOVERY_CONFIRM: "RESET_SUPER_ADMIN_MFA",
    AUTH_RECOVERY_OPERATION_ID: operationID,
    AUTH_RECOVERY_EMAIL: email,
    AUTH_RECOVERY_REASON: "P84 E1-R4 isolated verification",
    AUTH_RECOVERY_TEST_TRACE_PATH: recoveryTracePath(operationID),
  };
}

try {
  const preexisting = await createAuthUser(
    preexistingEmail,
    "Preexisting Identity",
    { mfaEnabled: true, password: "Preexisting-password-2026!" },
  );
  const preexistingHash = await credentialHash(preexisting.id);
  const rejected = await runScript(
    bootstrapScript,
    [],
    bootstrapEnvironment(rejectedBootstrapOperationID, preexistingEmail),
  );
  assert.notEqual(rejected.status, 0);
  assert.match(rejected.stderr, /BOOTSTRAP_IDENTITY_OWNERSHIP_MISSING/);
  assert.equal(await credentialHash(preexisting.id), preexistingHash);
  const preservedPreexisting = await queryOne(
    `SELECT au."twoFactorEnabled", ownership_required_forbidden
     FROM auth."user" au
     CROSS JOIN LATERAL (
       SELECT count(*)::int AS ownership_required_forbidden
       FROM trusted_identity_ownership WHERE auth_user_id = au.id
     ) ownership_required_forbidden
     WHERE au.id = $1`,
    [preexisting.id],
  );
  assert.deepEqual(preservedPreexisting, {
    twoFactorEnabled: true,
    ownership_required_forbidden: 0,
  });
  await assert.rejects(
    pool.query(
      'UPDATE auth."user" SET "trustedProvisioningOwner" = $1 WHERE id = $2',
      [`bootstrap:${rejectedBootstrapOperationID}`, preexisting.id],
    ),
    /trusted provisioning ownership must be established at identity creation/u,
  );
  pass();

  const conflictingOwnerEmail = `conflicting-owner-${randomUUID()}@alulum.test`;
  const conflictingOwnerOperationID = randomUUID();
  const conflictingOwner = await createAuthUser(
    conflictingOwnerEmail,
    "Conflicting Bootstrap Owner",
    {
      owner: `bootstrap:${randomUUID()}`,
      password: "Conflicting-owner-password-2026!",
    },
  );
  const conflictingOwnerHash = await credentialHash(conflictingOwner.id);
  const conflictingBootstrap = await runScript(
    bootstrapScript,
    [],
    bootstrapEnvironment(conflictingOwnerOperationID, conflictingOwnerEmail),
  );
  assert.notEqual(conflictingBootstrap.status, 0);
  assert.match(conflictingBootstrap.stderr, /BOOTSTRAP_IDENTITY_OWNERSHIP_MISSING/);
  assert.equal(await credentialHash(conflictingOwner.id), conflictingOwnerHash);
  pass();

  const differentEmail = `operation-reuse-${randomUUID()}@alulum.test`;
  const operationReuse = await runScript(
    bootstrapScript,
    [],
    bootstrapEnvironment(rejectedBootstrapOperationID, differentEmail),
  );
  assert.notEqual(operationReuse.status, 0);
  assert.match(operationReuse.stderr, /BOOTSTRAP_OPERATION_BINDING_CONFLICT/);
  assert.equal(
    (await queryOne(
      'SELECT count(*)::int AS count FROM auth."user" WHERE lower(email) = lower($1)',
      [differentEmail],
    )).count,
    0,
  );
  pass();

  const bootstrapOwner = `bootstrap:${bootstrapOperationID}`;
  const bootstrapAuth = await createAuthUser(
    bootstrapEmail,
    "Bootstrap Super Admin",
    { owner: bootstrapOwner, password: bootstrapPassword },
  );
  const bootstrapResult = await runScript(
    bootstrapScript,
    [],
    bootstrapEnvironment(bootstrapOperationID),
  );
  assert.equal(bootstrapResult.status, 0, bootstrapResult.stderr);
  const bootstrapOwnership = await queryOne(
    `SELECT operation_type, operation_id, auth_user_id, application_user_id, state
     FROM trusted_identity_ownership WHERE operation_id = $1`,
    [bootstrapOperationID],
  );
  assert.equal(bootstrapOwnership.auth_user_id, bootstrapAuth.id);
  assert.equal(bootstrapOwnership.operation_type, "bootstrap");
  assert.equal(bootstrapOwnership.state, "provisioned");
  const superAdmin = await queryOne(
    `SELECT id, auth_user_id, organization_id FROM users
     WHERE lower(email) = lower($1)`,
    [bootstrapEmail],
  );
  assert.equal(superAdmin.auth_user_id, bootstrapAuth.id);
  const bootstrapRetries = await Promise.all([
    runScript(bootstrapScript, [], bootstrapEnvironment(bootstrapOperationID)),
    runScript(
      bootstrapScript,
      [],
      bootstrapEnvironment(bootstrapOperationID, bootstrapEmail, {
        BETTER_AUTH_SECRET: rotatedTrustedAuditSecret,
      }),
    ),
  ]);
  assert.deepEqual(
    bootstrapRetries.map((result) => result.status),
    [0, 0],
    bootstrapRetries.map((result) => result.stderr).join("\n"),
  );
  assert.equal(
    (await queryOne(
      "SELECT count(*)::int AS count FROM trusted_identity_ownership",
    )).count,
    1,
  );
  pass();

  const secondEmail = `second-super-${randomUUID()}@alulum.test`;
  const secondPassword = "Second-super-password-2026!";
  const secondAuth = await createAuthUser(secondEmail, "Second Super Admin", {
    password: secondPassword,
  });
  const secondUser = await queryOne(
    `INSERT INTO users (
       email, display_name, organization_id, auth_user_id, auth_onboarding_completed_at
     ) VALUES ($1, 'Second Super Admin', $2, $3, now()) RETURNING id`,
    [secondEmail, superAdmin.organization_id, secondAuth.id],
  );
  await pool.query(
    `INSERT INTO user_role_assignments (
       user_id, role_id, scope_type, status, organization_id
     ) SELECT $1, roles.id, 'system', 'active', $2
       FROM roles WHERE roles.key = 'super_admin'`,
    [secondUser.id, superAdmin.organization_id],
  );
  pass();

  const recoveryID = randomUUID();
  const firstRecovery = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(recoveryID, bootstrapEmail),
  );
  assert.equal(firstRecovery.status, 0, firstRecovery.stderr);
  const secondHash = await credentialHash(secondAuth.id);
  const crossAccount = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(recoveryID, secondEmail),
  );
  assert.notEqual(crossAccount.status, 0);
  assert.match(crossAccount.stderr, /RECOVERY_OPERATION_BOUND_TO_DIFFERENT_IDENTITY/);
  assert.equal(await credentialHash(secondAuth.id), secondHash);
  assert.equal(
    (await queryOne(
      "SELECT count(*)::int AS count FROM auth_recovery_actions WHERE operation_id = $1",
      [recoveryID],
    )).count,
    1,
  );
  pass();

  for (let iteration = 0; iteration < 5; iteration += 1) {
    const crossAccountConcurrentID = randomUUID();
    const accounts = [
      { email: bootstrapEmail, authUser: bootstrapAuth },
      { email: secondEmail, authUser: secondAuth },
    ];
    const hashesBefore = await Promise.all(
      accounts.map(({ authUser }) => credentialHash(authUser.id)),
    );
    const crossAccountConcurrent = await Promise.all(
      accounts.map(({ email }) =>
        runScript(
          recoveryScript,
          [],
          recoveryEnvironment(crossAccountConcurrentID, email),
        ),
      ),
    );
    assert.deepEqual(
      crossAccountConcurrent.map((result) => result.status).sort(),
      [0, 1],
    );
    const winnerIndex = crossAccountConcurrent.findIndex(
      (result) => result.status === 0,
    );
    const loserIndex = winnerIndex === 0 ? 1 : 0;
    assert.notEqual(
      await credentialHash(accounts[winnerIndex].authUser.id),
      hashesBefore[winnerIndex],
    );
    assert.equal(
      await credentialHash(accounts[loserIndex].authUser.id),
      hashesBefore[loserIndex],
    );
    const binding = await queryOne(
      `SELECT target_user_id, target_auth_user_id
       FROM auth_recovery_actions WHERE operation_id = $1`,
      [crossAccountConcurrentID],
    );
    assert.deepEqual(
      binding,
      accounts[winnerIndex].authUser.id === bootstrapAuth.id
        ? {
            target_user_id: superAdmin.id,
            target_auth_user_id: bootstrapAuth.id,
          }
        : {
            target_user_id: secondUser.id,
            target_auth_user_id: secondAuth.id,
          },
    );
    pass();
  }

  const differentIdentityEmail = `different-identity-${randomUUID()}@alulum.test`;
  const differentIdentity = await createAuthUser(
    differentIdentityEmail,
    "Different Identity",
  );
  const differentIdentityHash = await credentialHash(differentIdentity.id);
  await pool.query("UPDATE users SET auth_user_id = $1 WHERE id = $2", [
    differentIdentity.id,
    secondUser.id,
  ]);
  const crossIdentity = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(recoveryID, secondEmail),
  );
  assert.notEqual(crossIdentity.status, 0);
  assert.match(crossIdentity.stderr, /RECOVERY_OPERATION_BOUND_TO_DIFFERENT_IDENTITY/);
  assert.equal(await credentialHash(differentIdentity.id), differentIdentityHash);
  await pool.query("UPDATE users SET auth_user_id = $1 WHERE id = $2", [
    secondAuth.id,
    secondUser.id,
  ]);
  pass();

  const serializedAccountOperationIDs = [randomUUID(), randomUUID()];
  const serializedAccount = await Promise.all(
    serializedAccountOperationIDs.map((operationID) =>
      runScript(
        recoveryScript,
        [],
        recoveryEnvironment(operationID, bootstrapEmail),
      ),
    ),
  );
  assert.deepEqual(serializedAccount.map((result) => result.status), [0, 0]);
  assert.equal(
    (await queryOne(
      `SELECT count(*)::int AS count
       FROM auth_recovery_actions
       WHERE operation_id = ANY($1::uuid[]) AND state = 'completed'`,
      [serializedAccountOperationIDs],
    )).count,
    2,
  );
  pass();

  const crashOperationID = randomUUID();
  const beforeCrash = await credentialHash(secondAuth.id);
  await installSlowUserUpdateTrigger();
  await waitForProcessBoundary(
    recoveryScript,
    recoveryEnvironment(crashOperationID, secondEmail),
    async () => {
      if ((await credentialHash(secondAuth.id)) === beforeCrash) return false;
      const binding = await queryOne(
        "SELECT state FROM auth_recovery_actions WHERE operation_id = $1",
        [crashOperationID],
      );
      return binding?.state === "credential_cleared";
    },
  );
  await pool.query("DROP TRIGGER IF EXISTS p84e1r4_slow_user_update ON users");
  await pool.query("DROP FUNCTION IF EXISTS p84e1r4_slow_user_update()");
  const interruptedBinding = await queryOne(
    "SELECT state FROM auth_recovery_actions WHERE operation_id = $1",
    [crashOperationID],
  );
  assert.equal(interruptedBinding.state, "credential_cleared");
  const hashAfterInterruptedMutation = await credentialHash(secondAuth.id);
  assert.notEqual(hashAfterInterruptedMutation, beforeCrash);
  const crashRetry = await runScript(
    recoveryScript,
    [],
    {
      ...recoveryEnvironment(crashOperationID, secondEmail),
      BETTER_AUTH_SECRET: rotatedTrustedAuditSecret,
    },
  );
  assert.equal(crashRetry.status, 0, crashRetry.stderr);
  assert.equal(await credentialHash(secondAuth.id), hashAfterInterruptedMutation);
  assert.equal(
    (await queryOne(
      `SELECT count(*)::int AS count FROM security_audit_operations
       WHERE metadata->>'recovery_operation_id' = $1`,
      [crashOperationID],
    )).count,
    1,
  );
  pass();

  const beforeCredentialOperationID = randomUUID();
  const beforeCredentialEmail = `before-credential-${randomUUID()}@alulum.test`;
  const beforeCredentialAdmin = await createSuperAdmin(
    beforeCredentialEmail,
    "Before Credential Super Admin",
    "Before-credential-password-2026!",
  );
  const beforeCredentialHash = await credentialHash(beforeCredentialAdmin.authUser.id);
  await installFailingCredentialUpdateTrigger();
  const beforeCredentialFailure = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(beforeCredentialOperationID, beforeCredentialEmail),
  );
  assert.notEqual(beforeCredentialFailure.status, 0);
  await removeFailingCredentialUpdateTrigger();
  assert.equal(
    await credentialHash(beforeCredentialAdmin.authUser.id),
    beforeCredentialHash,
  );
  assert.equal(
    (await queryOne(
      "SELECT state FROM auth_recovery_actions WHERE operation_id = $1",
      [beforeCredentialOperationID],
    )).state,
    "preparing",
  );
  const beforeCredentialRetry = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(beforeCredentialOperationID, beforeCredentialEmail),
  );
  assert.equal(beforeCredentialRetry.status, 0, beforeCredentialRetry.stderr);
  assert.notEqual(
    await credentialHash(beforeCredentialAdmin.authUser.id),
    beforeCredentialHash,
  );
  pass();

  const completedInterruption = await queryOne(
    `SELECT id FROM security_audit_operations
     WHERE metadata->>'recovery_operation_id' = $1`,
    [beforeCredentialOperationID],
  );
  assert.ok(completedInterruption);
  await pool.query(
    `UPDATE security_audit_operations
     SET state = 'completed', finalized_at = NULL
     WHERE id = $1`,
    [completedInterruption.id],
  );
  const completedHash = await credentialHash(beforeCredentialAdmin.authUser.id);
  const completedRetry = await runScript(
    recoveryScript,
    [],
    {
      ...recoveryEnvironment(
        beforeCredentialOperationID,
        beforeCredentialEmail,
      ),
      BETTER_AUTH_SECRET: rotatedTrustedAuditSecret,
    },
  );
  assert.equal(completedRetry.status, 0, completedRetry.stderr);
  assert.equal(
    await credentialHash(beforeCredentialAdmin.authUser.id),
    completedHash,
  );
  assert.equal(
    (await queryOne(
      "SELECT state FROM security_audit_operations WHERE id = $1",
      [completedInterruption.id],
    )).state,
    "finalized",
  );
  pass();

  const legacyImmediateTarget = await createRecoveryFixtureAdmin("immediate");
  const legacyImmediateOperationID = randomUUID();
  const legacyImmediateHash = await credentialHash(legacyImmediateTarget.authUser.id);
  const legacyImmediateAuditID = legacyAuditID(
    "immediate",
    trustedAuditSecret,
    legacyImmediateOperationID,
    legacyImmediateTarget.authUser.id,
  );
  await insertRecoveryAudit({
    id: legacyImmediateAuditID,
    target: legacyImmediateTarget,
    state: "completed",
    outcome: "success",
    metadata: {
      recovery_operation_id: legacyImmediateOperationID,
      lifecycle_phase: "recovery_completed",
      reconciliation_strategy: "trusted_script",
      script: "recover-super-admin-mfa",
      break_glass: true,
      after_version: legacyCredentialFingerprint(
        "immediate",
        trustedAuditSecret,
        legacyImmediateOperationID,
        legacyImmediateTarget.authUser.id,
        legacyImmediateHash,
      ),
    },
  });
  const legacyImmediateBindingID = await insertRecoveryBinding({
    operationID: legacyImmediateOperationID,
    target: legacyImmediateTarget,
    state: "completed",
  });
  await insertRecoveryOutbox({
    operationID: legacyImmediateOperationID,
    recoveryActionID: legacyImmediateBindingID,
    targetAuthUserID: legacyImmediateTarget.authUser.id,
  });
  const legacyImmediateRetry = await runScript(
    recoveryScript,
    [],
    {
      ...recoveryEnvironment(
        legacyImmediateOperationID,
        legacyImmediateTarget.email,
      ),
      BETTER_AUTH_SECRET: rotatedTrustedAuditSecret,
      BETTER_AUTH_SECRETS: `2:${rotatedTrustedAuditSecret},1:${trustedAuditSecret}`,
    },
  );
  assert.equal(
    legacyImmediateRetry.status,
    0,
    legacyImmediateRetry.stderr,
  );
  assert.equal(
    await credentialHash(legacyImmediateTarget.authUser.id),
    legacyImmediateHash,
  );
  assert.equal(await countRecoveryAudits(legacyImmediateOperationID), 1);
  assert.equal(
    (await queryOne("SELECT state FROM security_audit_operations WHERE id = $1", [
      legacyImmediateAuditID,
    ])).state,
    "finalized",
  );
  assert.equal(
    (await queryOne(
      "SELECT state FROM auth_recovery_actions WHERE id = $1",
      [legacyImmediateBindingID],
    )).state,
    "completed",
  );
  assert.match(legacyImmediateRetry.stdout, /resumed=true/u);
  assertNoCredentialPhase(legacyImmediateOperationID);
  pass();

  const legacyOldTarget = await createRecoveryFixtureAdmin("old");
  const legacyOldOperationID = randomUUID();
  const legacyOldHash = await credentialHash(legacyOldTarget.authUser.id);
  const legacyOldBindingID = recordID(
    "break-glass-recovery-action",
    legacyOldOperationID,
  );
  const legacyOldAuditID = legacyAuditID(
    "old",
    trustedAuditSecret,
    legacyOldOperationID,
    legacyOldTarget.authUser.id,
  );
  await insertRecoveryAudit({
    id: legacyOldAuditID,
    target: legacyOldTarget,
    state: "completed",
    outcome: "success",
    metadata: {
      recovery_action_id: legacyOldBindingID,
      lifecycle_phase: "recovery_completed",
      reconciliation_strategy: "trusted_script",
      script: "recover-super-admin-mfa",
      break_glass: true,
      after_version: legacyCredentialFingerprint(
        "old",
        trustedAuditSecret,
        legacyOldOperationID,
        legacyOldTarget.authUser.id,
        legacyOldHash,
      ),
    },
  });
  await insertRecoveryBinding({
    operationID: legacyOldOperationID,
    target: legacyOldTarget,
    state: "completed",
    persistOperationID: false,
  });
  await insertRecoveryOutbox({
    operationID: legacyOldOperationID,
    recoveryActionID: legacyOldBindingID,
    targetAuthUserID: legacyOldTarget.authUser.id,
  });
  const legacyOldRetry = await runScript(
    recoveryScript,
    [],
    {
      ...recoveryEnvironment(legacyOldOperationID, legacyOldTarget.email),
      BETTER_AUTH_SECRET: rotatedTrustedAuditSecret,
      BETTER_AUTH_SECRETS: `2:${rotatedTrustedAuditSecret},1:${trustedAuditSecret}`,
    },
  );
  assert.equal(legacyOldRetry.status, 0, legacyOldRetry.stderr);
  assert.equal(await credentialHash(legacyOldTarget.authUser.id), legacyOldHash);
  assert.equal(await countRecoveryAudits(legacyOldOperationID), 1);
  assert.equal(
    (await queryOne("SELECT state FROM auth_recovery_actions WHERE id = $1", [
      legacyOldBindingID,
    ])).state,
    "completed",
  );
  assertNoCredentialPhase(legacyOldOperationID);
  pass();

  const legacyBeforeTarget = await createRecoveryFixtureAdmin("before");
  const legacyBeforeOperationID = randomUUID();
  const legacyBeforeHash = await credentialHash(legacyBeforeTarget.authUser.id);
  await insertRecoveryAudit({
    id: legacyAuditID(
      "immediate",
      trustedAuditSecret,
      legacyBeforeOperationID,
      legacyBeforeTarget.authUser.id,
    ),
    target: legacyBeforeTarget,
    metadata: {
      recovery_operation_id: legacyBeforeOperationID,
      lifecycle_phase: "intent_recorded",
      reconciliation_strategy: "trusted_script",
      script: "recover-super-admin-mfa",
    },
  });
  await insertRecoveryBinding({
    operationID: legacyBeforeOperationID,
    target: legacyBeforeTarget,
    state: "preparing",
  });
  const legacyBeforeRetry = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(legacyBeforeOperationID, legacyBeforeTarget.email),
  );
  assert.notEqual(legacyBeforeRetry.status, 0);
  assert.match(
    legacyBeforeRetry.stderr,
    /LEGACY_RECOVERY_OPERATION_REQUIRES_RECONCILIATION/u,
  );
  assert.equal(await credentialHash(legacyBeforeTarget.authUser.id), legacyBeforeHash);
  assert.equal(await countRecoveryAudits(legacyBeforeOperationID), 1);
  assert.deepEqual(
    await queryOne(
      `SELECT audit.state AS audit_state, binding.state AS binding_state
       FROM security_audit_operations AS audit
       JOIN auth_recovery_actions AS binding ON binding.operation_id::text = $1
       WHERE audit.metadata->>'recovery_operation_id' = $1`,
      [legacyBeforeOperationID],
    ),
    { audit_state: "intent", binding_state: "preparing" },
  );
  assertNoCredentialPhase(legacyBeforeOperationID);
  pass();

  const legacyAfterTarget = await createRecoveryFixtureAdmin("after");
  const legacyAfterOperationID = randomUUID();
  const legacyAfterHash = await credentialHash(legacyAfterTarget.authUser.id);
  const legacyAfterBindingID = await insertRecoveryBinding({
    operationID: legacyAfterOperationID,
    target: legacyAfterTarget,
    state: "credential_cleared",
  });
  await insertRecoveryAudit({
    id: legacyAuditID(
      "immediate",
      trustedAuditSecret,
      legacyAfterOperationID,
      legacyAfterTarget.authUser.id,
    ),
    target: legacyAfterTarget,
    metadata: {
      recovery_operation_id: legacyAfterOperationID,
      recovery_action_id: legacyAfterBindingID,
      lifecycle_phase: "credential_prepared",
      reconciliation_strategy: "trusted_script",
      script: "recover-super-admin-mfa",
      after_version: legacyCredentialFingerprint(
        "immediate",
        trustedAuditSecret,
        legacyAfterOperationID,
        legacyAfterTarget.authUser.id,
        legacyAfterHash,
      ),
    },
  });
  const legacyAfterRetry = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(legacyAfterOperationID, legacyAfterTarget.email),
  );
  assert.notEqual(legacyAfterRetry.status, 0);
  assert.equal(await credentialHash(legacyAfterTarget.authUser.id), legacyAfterHash);
  assert.equal(await countRecoveryAudits(legacyAfterOperationID), 1);
  assert.equal(
    (await queryOne("SELECT state FROM auth_recovery_actions WHERE id = $1", [
      legacyAfterBindingID,
    ])).state,
    "credential_cleared",
  );
  assertNoCredentialPhase(legacyAfterOperationID);
  pass();

  const missingAuditTarget = await createRecoveryFixtureAdmin("missing-audit");
  const missingAuditOperationID = randomUUID();
  const missingAuditHash = await credentialHash(missingAuditTarget.authUser.id);
  await insertRecoveryBinding({
    operationID: missingAuditOperationID,
    target: missingAuditTarget,
    state: "preparing",
  });
  const missingAuditRetry = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(missingAuditOperationID, missingAuditTarget.email),
  );
  assert.notEqual(missingAuditRetry.status, 0);
  assert.match(
    missingAuditRetry.stderr,
    /LEGACY_RECOVERY_AUDIT_EVIDENCE_MISSING/u,
  );
  assert.equal(await credentialHash(missingAuditTarget.authUser.id), missingAuditHash);
  assert.equal(await countRecoveryAudits(missingAuditOperationID), 0);
  assert.equal(
    (await queryOne(
      "SELECT state FROM auth_recovery_actions WHERE operation_id = $1",
      [missingAuditOperationID],
    )).state,
    "preparing",
  );
  assertNoCredentialPhase(missingAuditOperationID);
  pass();

  const ambiguousTarget = await createRecoveryFixtureAdmin("ambiguous");
  const ambiguousOperationID = randomUUID();
  const ambiguousHash = await credentialHash(ambiguousTarget.authUser.id);
  const ambiguousBindingID = await insertRecoveryBinding({
    operationID: ambiguousOperationID,
    target: ambiguousTarget,
    state: "completed",
  });
  await insertRecoveryAudit({
    id: randomUUID(),
    target: ambiguousTarget,
    state: "completed",
    outcome: "success",
    metadata: {
      recovery_operation_id: ambiguousOperationID,
      lifecycle_phase: "recovery_completed",
      reconciliation_strategy: "trusted_script",
      script: "recover-super-admin-mfa",
    },
  });
  await insertRecoveryAudit({
    id: randomUUID(),
    target: ambiguousTarget,
    state: "completed",
    outcome: "success",
    metadata: {
      recovery_action_id: ambiguousBindingID,
      lifecycle_phase: "recovery_completed",
      reconciliation_strategy: "trusted_script",
      script: "recover-super-admin-mfa",
    },
  });
  const ambiguousRetry = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(ambiguousOperationID, ambiguousTarget.email),
  );
  assert.notEqual(ambiguousRetry.status, 0);
  assert.match(ambiguousRetry.stderr, /LEGACY_RECOVERY_OPERATION_AMBIGUOUS/u);
  assert.equal(await credentialHash(ambiguousTarget.authUser.id), ambiguousHash);
  assert.equal(await countRecoveryAudits(ambiguousOperationID), 2);
  assert.deepEqual(
    await queryOne(
      `SELECT array_agg(state ORDER BY id) AS states
       FROM security_audit_operations
       WHERE event_type = 'system.break_glass_mfa_reset'
         AND (
           metadata->>'recovery_operation_id' = $1
           OR metadata->>'recovery_action_id' = $2
         )`,
      [ambiguousOperationID, ambiguousBindingID],
    ),
    { states: ["completed", "completed"] },
  );
  assertNoCredentialPhase(ambiguousOperationID);
  pass();

  const outboxMismatchTarget = await createRecoveryFixtureAdmin("outbox");
  const outboxMismatchOperationID = randomUUID();
  const outboxMismatchHash = await credentialHash(outboxMismatchTarget.authUser.id);
  const outboxMismatchBindingID = await insertRecoveryBinding({
    operationID: outboxMismatchOperationID,
    target: outboxMismatchTarget,
    state: "preparing",
  });
  await insertRecoveryAudit({
    id: legacyAuditID(
      "immediate",
      trustedAuditSecret,
      outboxMismatchOperationID,
      outboxMismatchTarget.authUser.id,
    ),
    target: outboxMismatchTarget,
    metadata: {
      recovery_operation_id: outboxMismatchOperationID,
      lifecycle_phase: "intent_recorded",
      reconciliation_strategy: "trusted_script",
      script: "recover-super-admin-mfa",
    },
  });
  await insertRecoveryOutbox({
    operationID: outboxMismatchOperationID,
    recoveryActionID: outboxMismatchBindingID,
    targetAuthUserID: secondAuth.id,
    state: "failed",
  });
  const outboxMismatchRetry = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(outboxMismatchOperationID, outboxMismatchTarget.email),
  );
  assert.notEqual(outboxMismatchRetry.status, 0);
  assert.match(outboxMismatchRetry.stderr, /LEGACY_RECOVERY_OUTBOX_MISMATCH/u);
  assert.equal(await credentialHash(outboxMismatchTarget.authUser.id), outboxMismatchHash);
  assert.equal(await countRecoveryAudits(outboxMismatchOperationID), 1);
  assert.equal(
    (await queryOne(
      "SELECT state FROM recovery_notification_outbox WHERE operation_id = $1",
      [outboxMismatchOperationID],
    )).state,
    "failed",
  );
  assertNoCredentialPhase(outboxMismatchOperationID);
  pass();

  const orphanOutboxTarget = await createRecoveryFixtureAdmin("orphan-outbox");
  const orphanOutboxOperationID = randomUUID();
  const orphanOutboxHash = await credentialHash(orphanOutboxTarget.authUser.id);
  await insertRecoveryOutbox({
    operationID: orphanOutboxOperationID,
    recoveryActionID: recordID(
      "break-glass-recovery-action",
      legacyBeforeOperationID,
    ),
    targetAuthUserID: legacyBeforeTarget.authUser.id,
  });
  const orphanOutboxRetry = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(orphanOutboxOperationID, orphanOutboxTarget.email),
  );
  assert.notEqual(orphanOutboxRetry.status, 0);
  assert.match(orphanOutboxRetry.stderr, /LEGACY_RECOVERY_OUTBOX_MISMATCH/u);
  assert.equal(await credentialHash(orphanOutboxTarget.authUser.id), orphanOutboxHash);
  assert.equal(await countRecoveryAudits(orphanOutboxOperationID), 0);
  assertNoCredentialPhase(orphanOutboxOperationID);
  pass();

  const unresolvedLegacyTarget = await createRecoveryFixtureAdmin("unresolved");
  const unresolvedLegacyOperationID = randomUUID();
  const unresolvedLegacyHash = await credentialHash(unresolvedLegacyTarget.authUser.id);
  await pool.query(
    `INSERT INTO auth_recovery_actions (
       id, operation_id, target_user_id, target_auth_user_id, requested_by,
       organization_id, action, state, reason, completed_at
     ) VALUES ($1, NULL, $2, $3, $2, $4, 'break_glass_mfa_reset', 'completed',
               'Unresolved legacy recovery fixture', now())`,
    [
      randomUUID(),
      unresolvedLegacyTarget.user.id,
      unresolvedLegacyTarget.authUser.id,
      unresolvedLegacyTarget.user.organization_id,
    ],
  );
  const unresolvedLegacyRetry = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(unresolvedLegacyOperationID, unresolvedLegacyTarget.email),
  );
  assert.notEqual(unresolvedLegacyRetry.status, 0);
  assert.match(
    unresolvedLegacyRetry.stderr,
    /LEGACY_RECOVERY_BINDING_AMBIGUOUS/u,
  );
  assert.equal(
    await credentialHash(unresolvedLegacyTarget.authUser.id),
    unresolvedLegacyHash,
  );
  assert.equal(await countRecoveryAudits(unresolvedLegacyOperationID), 0);
  assertNoCredentialPhase(unresolvedLegacyOperationID);
  pass();

  const legacyCrossTarget = await createRecoveryFixtureAdmin("cross-owner");
  const legacyCrossOther = await createRecoveryFixtureAdmin("cross-other");
  const legacyCrossOperationID = randomUUID();
  const legacyCrossHash = await credentialHash(legacyCrossTarget.authUser.id);
  await insertRecoveryAudit({
    id: legacyAuditID(
      "immediate",
      trustedAuditSecret,
      legacyCrossOperationID,
      legacyCrossOther.authUser.id,
    ),
    target: legacyCrossOther,
    metadata: {
      recovery_operation_id: legacyCrossOperationID,
      lifecycle_phase: "intent_recorded",
      reconciliation_strategy: "trusted_script",
      script: "recover-super-admin-mfa",
    },
  });
  await insertRecoveryBinding({
    operationID: legacyCrossOperationID,
    target: legacyCrossTarget,
    state: "preparing",
  });
  const legacyCrossRetry = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(legacyCrossOperationID, legacyCrossTarget.email),
  );
  assert.notEqual(legacyCrossRetry.status, 0);
  assert.match(
    legacyCrossRetry.stderr,
    /RECOVERY_OPERATION_BOUND_TO_DIFFERENT_IDENTITY/u,
  );
  assert.equal(await credentialHash(legacyCrossTarget.authUser.id), legacyCrossHash);
  assert.equal(await countRecoveryAudits(legacyCrossOperationID), 1);
  assert.equal(
    (await queryOne("SELECT state FROM security_audit_operations WHERE target_id = $1", [
      legacyCrossOther.user.id,
    ])).state,
    "intent",
  );
  assertNoCredentialPhase(legacyCrossOperationID);
  pass();

  const legacyActorTarget = await createRecoveryFixtureAdmin("cross-actor");
  const legacyActorOther = await createRecoveryFixtureAdmin("cross-actor-other");
  const legacyActorOperationID = randomUUID();
  const legacyActorHash = await credentialHash(legacyActorTarget.authUser.id);
  await insertRecoveryAudit({
    id: legacyAuditID(
      "immediate",
      trustedAuditSecret,
      legacyActorOperationID,
      legacyActorTarget.authUser.id,
    ),
    target: legacyActorTarget,
    actorUserID: legacyActorOther.user.id,
    metadata: {
      recovery_operation_id: legacyActorOperationID,
      lifecycle_phase: "intent_recorded",
      reconciliation_strategy: "trusted_script",
      script: "recover-super-admin-mfa",
    },
  });
  await insertRecoveryBinding({
    operationID: legacyActorOperationID,
    target: legacyActorTarget,
    state: "preparing",
  });
  const legacyActorRetry = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(legacyActorOperationID, legacyActorTarget.email),
  );
  assert.notEqual(legacyActorRetry.status, 0);
  assert.match(
    legacyActorRetry.stderr,
    /RECOVERY_OPERATION_BOUND_TO_DIFFERENT_IDENTITY/u,
  );
  assert.equal(
    await credentialHash(legacyActorTarget.authUser.id),
    legacyActorHash,
  );
  assert.equal(await countRecoveryAudits(legacyActorOperationID), 1);
  assertNoCredentialPhase(legacyActorOperationID);
  pass();

  const mixedTarget = await createRecoveryFixtureAdmin("mixed");
  const mixedOperationID = randomUUID();
  const mixedHash = await credentialHash(mixedTarget.authUser.id);
  await insertRecoveryAudit({
    id: randomUUID(),
    target: mixedTarget,
    metadata: {
      recovery_operation_id: mixedOperationID,
      lifecycle_phase: "intent_recorded",
      reconciliation_strategy: "trusted_script",
      script: "recover-super-admin-mfa",
    },
  });
  await insertRecoveryAudit({
    id: currentAuditID(mixedOperationID),
    target: mixedTarget,
    metadata: {
      recovery_operation_id: mixedOperationID,
      operation_identity_version: "sha256-v1",
      lifecycle_phase: "intent_recorded",
      reconciliation_strategy: "trusted_script",
      script: "recover-super-admin-mfa",
    },
  });
  await insertRecoveryBinding({
    operationID: mixedOperationID,
    target: mixedTarget,
    state: "preparing",
  });
  const mixedRetry = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(mixedOperationID, mixedTarget.email),
  );
  assert.notEqual(mixedRetry.status, 0);
  assert.match(mixedRetry.stderr, /LEGACY_RECOVERY_OPERATION_AMBIGUOUS/u);
  assert.equal(await credentialHash(mixedTarget.authUser.id), mixedHash);
  assert.equal(await countRecoveryAudits(mixedOperationID), 2);
  assert.equal(
    (await queryOne(
      "SELECT state FROM auth_recovery_actions WHERE operation_id = $1",
      [mixedOperationID],
    )).state,
    "preparing",
  );
  assertNoCredentialPhase(mixedOperationID);
  pass();

  const invalidVersionTarget = await createRecoveryFixtureAdmin("version");
  for (const version of [undefined, "future-v2", "legacy-hmac"]) {
    const versionOperationID = randomUUID();
    const versionAuditID = currentAuditID(versionOperationID);
    const versionHash = await credentialHash(invalidVersionTarget.authUser.id);
    await insertRecoveryAudit({
      id: versionAuditID,
      target: invalidVersionTarget,
      metadata: {
        recovery_operation_id: versionOperationID,
        lifecycle_phase: "intent_recorded",
        reconciliation_strategy: "trusted_script",
        script: "recover-super-admin-mfa",
        ...(version === undefined
          ? {}
          : { operation_identity_version: version }),
      },
    });
    await insertRecoveryBinding({
      operationID: versionOperationID,
      target: invalidVersionTarget,
      state: "completed",
    });
    const versionRetry = await runScript(
      recoveryScript,
      [],
      recoveryEnvironment(versionOperationID, invalidVersionTarget.email),
    );
    assert.notEqual(versionRetry.status, 0);
    assert.match(
      versionRetry.stderr,
      /TRUSTED_AUDIT_OPERATION_VERSION_UNSUPPORTED/u,
    );
    assert.equal(
      await credentialHash(invalidVersionTarget.authUser.id),
      versionHash,
    );
    assert.equal(await countRecoveryAudits(versionOperationID), 1);
    assert.equal(
      (await queryOne(
        "SELECT state FROM security_audit_operations WHERE id = $1",
        [versionAuditID],
      )).state,
      "intent",
    );
    assertNoCredentialPhase(versionOperationID);
    pass();
  }

  const corruptLegacyTarget = await createRecoveryFixtureAdmin("corrupt");
  const corruptLegacyOperationID = randomUUID();
  const corruptLegacyHash = await credentialHash(corruptLegacyTarget.authUser.id);
  const corruptLegacyBindingID = await insertRecoveryBinding({
    operationID: corruptLegacyOperationID,
    target: corruptLegacyTarget,
    state: "completed",
  });
  const corruptLegacyAuditID = legacyAuditID(
    "immediate",
    trustedAuditSecret,
    corruptLegacyOperationID,
    corruptLegacyTarget.authUser.id,
  );
  await insertRecoveryAudit({
    id: corruptLegacyAuditID,
    target: corruptLegacyTarget,
    state: "completed",
    outcome: "success",
    metadata: {
      recovery_operation_id: corruptLegacyOperationID,
      lifecycle_phase: "recovery_completed",
      reconciliation_strategy: "trusted_script",
      script: "recover-super-admin-mfa",
    },
  });
  await insertRecoveryOutbox({
    operationID: corruptLegacyOperationID,
    recoveryActionID: corruptLegacyBindingID,
    targetAuthUserID: corruptLegacyTarget.authUser.id,
  });
  const corruptLegacyRetry = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(corruptLegacyOperationID, corruptLegacyTarget.email),
  );
  assert.notEqual(corruptLegacyRetry.status, 0);
  assert.match(
    corruptLegacyRetry.stderr,
    /LEGACY_RECOVERY_CREDENTIAL_VERSION_MISSING/u,
  );
  assert.equal(await credentialHash(corruptLegacyTarget.authUser.id), corruptLegacyHash);
  assert.equal(await countRecoveryAudits(corruptLegacyOperationID), 1);
  assert.equal(
    (await queryOne("SELECT state FROM security_audit_operations WHERE id = $1", [
      corruptLegacyAuditID,
    ])).state,
    "completed",
  );
  assertNoCredentialPhase(corruptLegacyOperationID);
  pass();

  const newOperationTarget = await createRecoveryFixtureAdmin("new");
  const newOperationID = randomUUID();
  const newOperationHash = await credentialHash(newOperationTarget.authUser.id);
  const newOperationResult = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(newOperationID, newOperationTarget.email),
  );
  assert.equal(newOperationResult.status, 0, newOperationResult.stderr);
  assert.notEqual(
    await credentialHash(newOperationTarget.authUser.id),
    newOperationHash,
  );
  assert.equal(await countRecoveryAudits(newOperationID), 1);
  assertCredentialPhases(newOperationID);
  pass();

  const notificationOperationID = randomUUID();
  const notificationFailure = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(notificationOperationID, bootstrapEmail),
  );
  pass();

  const failedNotificationOperationID = randomUUID();
  const failedNotification = await runScript(
    recoveryScript,
    [],
    {
      ...recoveryEnvironment(failedNotificationOperationID, bootstrapEmail),
      AUTH_EMAIL_TEST_CAPTURE_PATH: "/dev/full",
    },
  );
  assert.notEqual(failedNotification.status, 0);
  assert.match(failedNotification.stdout, /super_admin_recovery_committed=true/);
  const failedOutbox = await queryOne(
    "SELECT state, attempt_count FROM recovery_notification_outbox WHERE operation_id = $1",
    [failedNotificationOperationID],
  );
  assert.equal(failedOutbox.state, "failed");
  const hashBeforeNotificationRetry = await credentialHash(bootstrapAuth.id);
  const notificationRetry = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(failedNotificationOperationID, bootstrapEmail),
  );
  assert.equal(notificationRetry.status, 0, notificationRetry.stderr);
  assert.equal(await credentialHash(bootstrapAuth.id), hashBeforeNotificationRetry);
  assert.deepEqual(
    await queryOne(
      "SELECT state, attempt_count FROM recovery_notification_outbox WHERE operation_id = $1",
      [failedNotificationOperationID],
    ),
    { state: "delivered", attempt_count: 2 },
  );
  pass();

  const concurrentOperationID = randomUUID();
  const concurrentResults = await Promise.all([
    runScript(
      recoveryScript,
      [],
      recoveryEnvironment(concurrentOperationID, bootstrapEmail),
    ),
    runScript(
      recoveryScript,
      [],
      recoveryEnvironment(concurrentOperationID, bootstrapEmail),
    ),
  ]);
  assert.deepEqual(concurrentResults.map((result) => result.status), [0, 0]);
  assert.equal(
    (await queryOne(
      "SELECT count(*)::int AS count FROM recovery_notification_outbox WHERE operation_id = $1",
      [concurrentOperationID],
    )).count,
    1,
  );
  pass();

  const activeBindingID = randomUUID();
  await pool.query(
    `INSERT INTO auth_recovery_actions (
       id, operation_id, target_user_id, target_auth_user_id, requested_by,
       organization_id, action, state, reason
     ) VALUES ($1, $2, $3, $4, $3, $5, 'break_glass_mfa_reset',
               'preparing', 'Existing active recovery test binding')`,
    [
      `00000000-0000-4000-8000-${activeBindingID.slice(-12)}`,
      activeBindingID,
      secondUser.id,
      secondAuth.id,
      superAdmin.organization_id,
    ],
  );
  const beforeActiveConflict = await credentialHash(secondAuth.id);
  const activeConflict = await runScript(
    recoveryScript,
    [],
    recoveryEnvironment(randomUUID(), secondEmail),
  );
  assert.notEqual(activeConflict.status, 0);
  assert.equal(await credentialHash(secondAuth.id), beforeActiveConflict);
  pass();

  const conflictEmail = `invite-conflict-${randomUUID()}@alulum.test`;
  const conflictIdentity = await createAuthUser(
    conflictEmail,
    "Invitation Conflict Identity",
    { mfaEnabled: true, password: "Invitation-conflict-password-2026!" },
  );
  const conflictHash = await credentialHash(conflictIdentity.id);
  const conflictInvitation = await queryOne(
    `INSERT INTO staff_invitations (
       email, email_normalized, display_name, organization_id, role_id,
       scope_type, created_by, state, failure_code, expires_at
     ) SELECT $1::text, lower($1::text), 'Invitation Conflict', $2, roles.id, 'all_units',
              $3, 'failed', 'INVITATION_IDENTITY_CONFLICT', now() + interval '1 hour'
       FROM roles WHERE roles.key = 'administrator'
     RETURNING id`,
    [conflictEmail, superAdmin.organization_id, superAdmin.id],
  );
  const invitationConflict = await runScript(reconcileScript, ["--repair"]);
  assert.notEqual(invitationConflict.status, 0);
  assert.equal(await credentialHash(conflictIdentity.id), conflictHash);
  assert.equal(
    (await queryOne(
      "SELECT count(*)::int AS count FROM users WHERE lower(email) = lower($1)",
      [conflictEmail],
    )).count,
    0,
  );
  assert.equal(
    (await queryOne(
      "SELECT state FROM staff_invitations WHERE id = $1",
      [conflictInvitation.id],
    )).state,
    "failed",
  );
  pass();

  const invitationEmail = `invite-owned-${randomUUID()}@alulum.test`;
  const ownedInvitation = await queryOne(
    `INSERT INTO staff_invitations (
       email, email_normalized, display_name, organization_id, role_id,
       scope_type, created_by, state, failure_code, expires_at
     ) SELECT $1::text, lower($1::text), 'Owned Invitation', $2, roles.id, 'all_units',
              $3, 'failed', 'PROVISIONING_INTERRUPTED', now() + interval '1 hour'
       FROM roles WHERE roles.key = 'administrator'
     RETURNING id`,
    [invitationEmail, superAdmin.organization_id, superAdmin.id],
  );
  const [invitationA, invitationB] = await Promise.all([
    runScript(reconcileScript, ["--repair"]),
    runScript(reconcileScript, ["--repair"]),
  ]);
  assert.equal(invitationA.status, 0, invitationA.stderr);
  assert.equal(invitationB.status, 0, invitationB.stderr);
  const ownedInvitationState = await queryOne(
    `SELECT i.state, i.auth_user_id AS invitation_auth_user_id,
            i.application_user_id, u.auth_user_id,
            o.state AS ownership_state, count(a.id)::int AS assignments
     FROM staff_invitations i
     JOIN users u ON u.id = i.application_user_id
     JOIN auth."user" au ON au.id = u.auth_user_id
     JOIN trusted_identity_ownership o ON o.auth_user_id = au.id
     LEFT JOIN user_role_assignments a ON a.user_id = u.id AND a.status = 'active'
     WHERE i.id = $1
     GROUP BY i.state, i.auth_user_id, i.application_user_id, u.auth_user_id,
              o.state`,
    [ownedInvitation.id],
  );
  assert.equal(ownedInvitationState.state, "ready");
  assert.equal(
    ownedInvitationState.invitation_auth_user_id,
    ownedInvitationState.auth_user_id,
  );
  assert.equal(ownedInvitationState.ownership_state, "provisioned");
  assert.equal(ownedInvitationState.assignments, 1);
  const ownedInvitationRetry = await runScript(reconcileScript, ["--repair"]);
  assert.equal(ownedInvitationRetry.status, 0, ownedInvitationRetry.stderr);
  assert.deepEqual(
    await queryOne(
      `SELECT i.state, i.auth_user_id, u.auth_user_id,
              o.state AS ownership_state, count(a.id)::int AS assignments
       FROM staff_invitations i
       JOIN users u ON u.id = i.application_user_id
       JOIN trusted_identity_ownership o ON o.operation_id = i.id
       LEFT JOIN user_role_assignments a
         ON a.user_id = u.id AND a.status = 'active'
       WHERE i.id = $1
       GROUP BY i.state, i.auth_user_id, u.auth_user_id, o.state`,
      [ownedInvitation.id],
    ),
    {
      state: "ready",
      auth_user_id: ownedInvitationState.auth_user_id,
      ownership_state: "provisioned",
      assignments: 1,
    },
  );
  pass();

  const claimedInvitationEmail = `invite-claimed-${randomUUID()}@alulum.test`;
  const claimedInvitation = await queryOne(
    `INSERT INTO staff_invitations (
       email, email_normalized, display_name, organization_id, role_id,
       scope_type, created_by, state, failure_code, expires_at
     ) SELECT $1::text, lower($1::text), 'Claimed Invitation', $2, roles.id, 'all_units',
              $3, 'failed', 'PROVISIONING_INTERRUPTED', now() + interval '1 hour'
       FROM roles WHERE roles.key = 'administrator'
     RETURNING id`,
    [claimedInvitationEmail, superAdmin.organization_id, superAdmin.id],
  );
  const claimedAuth = await createAuthUser(
    claimedInvitationEmail,
    "Claimed Invitation",
    { owner: `staff_invitation:${claimedInvitation.id}` },
  );
  await pool.query(
    `INSERT INTO trusted_identity_ownership (
       id, operation_type, operation_id, auth_user_id, invitation_id, state
     ) VALUES ($1, 'staff_invitation', $2, $3, $2, 'claimed')`,
    [randomUUID(), claimedInvitation.id, claimedAuth.id],
  );
  const claimedReconcile = await runScript(reconcileScript, ["--repair"]);
  assert.equal(claimedReconcile.status, 0, claimedReconcile.stderr);
  assert.deepEqual(
    await queryOne(
      `SELECT i.state, i.auth_user_id, u.auth_user_id AS application_auth_user_id,
              o.auth_user_id AS ownership_auth_user_id, o.state AS ownership_state,
              o.application_user_id = i.application_user_id AS application_bound
       FROM staff_invitations i
       JOIN users u ON u.id = i.application_user_id
       JOIN trusted_identity_ownership o ON o.operation_id = i.id
       WHERE i.id = $1`,
      [claimedInvitation.id],
    ),
    {
      state: "ready",
      auth_user_id: claimedAuth.id,
      application_auth_user_id: claimedAuth.id,
      ownership_auth_user_id: claimedAuth.id,
      ownership_state: "provisioned",
      application_bound: true,
    },
  );
  pass();

  const expiredEmail = `invite-expired-${randomUUID()}@alulum.test`;
  const expiredInvitation = await queryOne(
    `INSERT INTO staff_invitations (
       email, email_normalized, display_name, organization_id, role_id,
       scope_type, created_by, state, failure_code, expires_at
     ) SELECT $1::text, lower($1::text), 'Expired Invitation', $2, roles.id, 'all_units',
              $3, 'failed', 'PROVISIONING_INTERRUPTED', now() - interval '1 minute'
       FROM roles WHERE roles.key = 'administrator'
     RETURNING id`,
    [expiredEmail, superAdmin.organization_id, superAdmin.id],
  );
  await runScript(reconcileScript, ["--repair"]);
  assert.equal(
    (await queryOne("SELECT state FROM staff_invitations WHERE id = $1", [
      expiredInvitation.id,
    ])).state,
    "expired",
  );
  pass();

  const staleID = randomUUID();
  await pool.query(
    `INSERT INTO security_audit_operations (
       id, event_type, state, metadata, started_at
     ) VALUES ($1, 'test.trusted.stale', 'intent',
               '{"script":"test-owner","reconciliation_strategy":"trusted_script"}'::jsonb,
               now() - interval '1 hour')`,
    [staleID],
  );
  const staleCheck = await runScript(auditReconcileScript, ["--stale-minutes=15"]);
  const staleApply = await runScript(auditReconcileScript, [
    "--apply",
    "--stale-minutes=15",
  ]);
  assert.equal(staleCheck.status, 1);
  assert.equal(staleApply.status, 1);
  assert.match(staleApply.stdout, /stale_trusted/);
  assert.equal(
    (await queryOne(
      "SELECT state FROM security_audit_operations WHERE id = $1",
      [staleID],
    )).state,
    "intent",
  );
  pass();

  const migrationEvidence = {
    pending: randomUUID(),
    completed: randomUUID(),
    failed: randomUUID(),
    indeterminate: randomUUID(),
  };
  await pool.query(
    `INSERT INTO security_audit_operations (
       id, event_type, state, outcome, completed_at, finalized_at, metadata
     ) VALUES
       ($1, 'test.migration.pending', 'intent', NULL, NULL, NULL, '{}'),
       ($2, 'test.migration.completed', 'completed', 'success', now(), NULL, '{}'),
       ($3, 'test.migration.failed', 'completed', 'failure', now(), NULL, '{}'),
       ($4, 'test.migration.indeterminate', 'finalized', 'indeterminate', now(), now(), '{}')`,
    [
      migrationEvidence.pending,
      migrationEvidence.completed,
      migrationEvidence.failed,
      migrationEvidence.indeterminate,
    ],
  );
  const opsBefore = (await queryOne(
    "SELECT count(*)::int AS count FROM security_audit_operations",
  )).count;
  const eventsBefore = (await queryOne(
    "SELECT count(*)::int AS count FROM security_audit_events",
  )).count;
  await runMigration(databaseURL, "down", rollbackMigrationSteps);
  assert.deepEqual(
    await queryOne("SELECT version, dirty FROM schema_migrations"),
    { version: "9", dirty: false },
  );
  assert.equal(
    (await queryOne(
      "SELECT count(*)::int AS count FROM security_audit_operations",
    )).count,
    opsBefore,
  );
  assert.equal(
    (await queryOne("SELECT count(*)::int AS count FROM security_audit_events"))
      .count,
    eventsBefore,
  );
  assert.deepEqual(
    await queryOne(
      `SELECT array_agg(state ORDER BY event_type) AS states,
              array_agg(COALESCE(outcome, 'pending') ORDER BY event_type) AS outcomes
       FROM security_audit_operations
       WHERE id = ANY($1::uuid[])`,
      [Object.values(migrationEvidence)],
    ),
    {
      states: ["completed", "completed", "finalized", "intent"],
      outcomes: ["success", "failure", "indeterminate", "pending"],
    },
  );
  assert.equal(
    (await queryOne(
      "SELECT to_regclass('trusted_identity_ownership') AS table_name",
    )).table_name,
    "trusted_identity_ownership",
  );
  await runMigration(databaseURL, "up");
  assert.deepEqual(
    await queryOne("SELECT version, dirty FROM schema_migrations"),
    { version: String(latestMigrationVersion), dirty: false },
  );
  pass();

  const adminURL = new URL(databaseURL);
  const emptyDatabase = `p84e1r4_empty_${Date.now()}`;
  adminURL.pathname = "/postgres";
  const adminPool = new Pool({ connectionString: adminURL.toString() });
  try {
    await adminPool.query(`CREATE DATABASE ${emptyDatabase}`);
  } finally {
    await adminPool.end();
  }
  const emptyURL = new URL(databaseURL);
  emptyURL.pathname = `/${emptyDatabase}`;
  await runMigration(emptyURL.toString(), "up");
  await runMigration(emptyURL.toString(), "down", rollbackMigrationSteps);
  const emptyPool = new Pool({ connectionString: emptyURL.toString() });
  try {
    assert.equal(
      (await emptyPool.query(
        "SELECT to_regclass('security_audit_operations') AS table_name",
      )).rows[0].table_name,
      null,
    );
    assert.equal(
      (await emptyPool.query(
        "SELECT to_regclass('trusted_identity_ownership') AS table_name",
      )).rows[0].table_name,
      null,
    );
  } finally {
    await emptyPool.end();
  }
  await runMigration(emptyURL.toString(), "up");
  pass();

  await execFileAsync("npm", ["run", "auth:migrate"], {
    cwd: webRoot,
    env: webEnvironment({ AUTH_DATABASE_URL: emptyURL.toString() }),
  });
  const concurrentBootstrapEmail = `concurrent-bootstrap-${randomUUID()}@alulum.test`;
  const [ownedBootstrapOperation, competingBootstrapOperation] = [
    randomUUID(),
    randomUUID(),
  ];
  const ownedBootstrapIdentity = await createAuthUser(
    concurrentBootstrapEmail,
    "Concurrent Bootstrap Super Admin",
    {
      databaseURL: emptyURL.toString(),
      owner: `bootstrap:${ownedBootstrapOperation}`,
      password: bootstrapPassword,
    },
  );
  const concurrentBootstrap = await Promise.all([
    runScript(
      bootstrapScript,
      [],
      bootstrapEnvironment(ownedBootstrapOperation, concurrentBootstrapEmail, {
        AUTH_DATABASE_URL: emptyURL.toString(),
      }),
    ),
    runScript(
      bootstrapScript,
      [],
      bootstrapEnvironment(
        competingBootstrapOperation,
        concurrentBootstrapEmail,
        { AUTH_DATABASE_URL: emptyURL.toString() },
      ),
    ),
  ]);
  assert.deepEqual(
    concurrentBootstrap.map((result) => result.status).sort(),
    [0, 1],
  );
  const concurrentPool = new Pool({ connectionString: emptyURL.toString() });
  try {
    assert.deepEqual(
      (await concurrentPool.query(`
        SELECT
          (SELECT count(*)::int FROM auth."user") AS auth_users,
          (SELECT count(*)::int FROM users WHERE lower(email) = lower($1)) AS application_users,
          (SELECT count(*)::int FROM trusted_identity_ownership) AS ownership_rows`,
      [concurrentBootstrapEmail])).rows[0],
      { auth_users: 1, application_users: 1, ownership_rows: 1 },
    );
    assert.equal(
      (await concurrentPool.query(
        'SELECT id FROM auth."user" WHERE lower(email) = lower($1)',
        [concurrentBootstrapEmail],
      )).rows[0]?.id,
      ownedBootstrapIdentity.id,
    );
  } finally {
    await concurrentPool.end();
  }
  pass();

  process.stdout.write(
    `${JSON.stringify({ status: "PASS", scenarios, failed: 0, skipped: 0 })}\n`,
  );
} finally {
  await pool.end();
}
