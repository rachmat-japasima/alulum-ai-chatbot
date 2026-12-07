import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { randomUUID } from "node:crypto";
import { promisify } from "node:util";

import pg from "../../apps/web/node_modules/pg/lib/index.js";

const { Pool } = pg;

const execFileAsync = promisify(execFile);
const databaseURL = process.env.DATABASE_URL;
assert.ok(databaseURL, "DATABASE_URL is required");

const webRoot = new URL("../../apps/web/", import.meta.url);
const reconciler = new URL("../../apps/web/scripts/auth-audit-reconcile.ts", import.meta.url);
const environment = { ...process.env, AUTH_DATABASE_URL: databaseURL };
const pool = new Pool({ connectionString: databaseURL });
const completedID = randomUUID();
const interruptedID = randomUUID();
const trustedScriptID = randomUUID();

async function cleanupOwnedFixture(required) {
  const result = await pool.query(
    `DELETE FROM security_audit_operations
     WHERE id = $1 AND event_type = 'test.trusted_script_pending'
       AND state = 'intent'`,
    [trustedScriptID],
  );
  if (required) {
    assert.equal(
      result.rowCount,
      1,
      "owning test must remove its trusted-script fixture",
    );
  }
}

try {
  await pool.query(
    `INSERT INTO security_audit_operations (
       id, event_type, state, outcome, metadata, started_at, completed_at
     ) VALUES ($1, 'test.completed_callback', 'completed', 'success',
               '{"safe":true,"password":"never-persist"}'::jsonb,
               now() - interval '10 minutes', now() - interval '9 minutes')`,
    [completedID],
  );
  await pool.query(
    `INSERT INTO security_audit_operations (
       id, event_type, metadata, started_at
     ) VALUES ($1, 'test.interrupted_callback',
               '{"safe":true,"backup_codes":["secret-code"]}'::jsonb,
               now() - interval '20 minutes')`,
    [interruptedID],
  );
  await pool.query(
    `INSERT INTO security_audit_operations (
       id, event_type, metadata, started_at
     ) VALUES ($1, 'test.trusted_script_pending',
               '{"reconciliation_strategy":"trusted_script"}'::jsonb,
               now() - interval '30 minutes')`,
    [trustedScriptID],
  );

  let checkFailed = false;
  try {
    await execFileAsync(
      process.execPath,
      [
        "--experimental-strip-types",
        reconciler.pathname,
        "--stale-minutes=15",
      ],
      { cwd: webRoot.pathname, env: environment },
    );
  } catch {
    checkFailed = true;
  }
  assert.equal(checkFailed, true, "check mode must report unreconciled work");

  const runReconciler = () =>
    execFileAsync(
      process.execPath,
      ["--experimental-strip-types", reconciler.pathname, "--apply", "--stale-minutes=15"],
      { cwd: webRoot.pathname, env: environment },
    );
  const concurrentApply = await Promise.allSettled([
    runReconciler(),
    runReconciler(),
  ]);
  for (const result of concurrentApply) {
    assert.equal(result.status, "rejected");
    assert.equal(result.reason.code, 1, "apply mode must report stale trusted work");
  }
  await runReconciler().catch((error) => {
    assert.equal(error.code, 1, "repeated apply mode must remain nonzero");
  });

  const rows = await pool.query(
    `SELECT operation.id, operation.state, operation.outcome, event.metadata,
            count(event.id)::int AS event_count
     FROM security_audit_operations operation
     LEFT JOIN security_audit_events event ON event.operation_id = operation.id
     WHERE operation.id = ANY($1::uuid[])
     GROUP BY operation.id, operation.state, operation.outcome, event.metadata
     ORDER BY operation.id`,
    [[completedID, interruptedID, trustedScriptID]],
  );
  assert.equal(rows.rowCount, 3);
  const byID = new Map(rows.rows.map((row) => [row.id, row]));
  assert.deepEqual(
    { state: byID.get(completedID)?.state, outcome: byID.get(completedID)?.outcome, count: byID.get(completedID)?.event_count },
    { state: "finalized", outcome: "success", count: 1 },
  );
  assert.deepEqual(
    { state: byID.get(interruptedID)?.state, outcome: byID.get(interruptedID)?.outcome, count: byID.get(interruptedID)?.event_count },
    { state: "finalized", outcome: "indeterminate", count: 1 },
  );
  assert.deepEqual(
    { state: byID.get(trustedScriptID)?.state, outcome: byID.get(trustedScriptID)?.outcome, count: byID.get(trustedScriptID)?.event_count },
    { state: "intent", outcome: null, count: 0 },
  );
  const serialized = JSON.stringify(rows.rows);
  assert.doesNotMatch(serialized, /never-persist|secret-code|password|backup_codes/iu);
  assert.match(serialized, /reconciliation_required/u);
  await cleanupOwnedFixture(true);
} finally {
  await cleanupOwnedFixture(false);
  await pool.end();
}

process.stdout.write("PASS: concurrent audit reconciliation was idempotent and redacted\n");
