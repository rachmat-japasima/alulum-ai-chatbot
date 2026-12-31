import assert from "node:assert/strict";
import { test } from "node:test";
import { Pool } from "pg";
import { disableTwoFactorRecordsWithPool } from "./mfa-disable-store.ts";
import { MfaDisableError } from "./mfa-disable-input.ts";

const databaseURL = process.env.AUTH_POLICY_TEST_DATABASE_URL;

test(
  "MFA disable transaction removes secret, clears flag, keeps current session, revokes others",
  { skip: !databaseURL },
  async () => {
    const pool = new Pool({ connectionString: databaseURL, max: 2 });
    try {
      await pool.query("DROP SCHEMA IF EXISTS auth CASCADE");
      await pool.query("CREATE SCHEMA auth");
      await pool.query(
        'CREATE TABLE auth."user" (id uuid PRIMARY KEY, "twoFactorEnabled" boolean NOT NULL, "updatedAt" timestamptz NOT NULL)',
      );
      await pool.query(
        'CREATE TABLE auth."twoFactor" ("userId" uuid PRIMARY KEY)',
      );
      await pool.query(
        'CREATE TABLE auth.session (id uuid PRIMARY KEY, "userId" uuid NOT NULL)',
      );
      const user = "11111111-1111-4111-8111-111111111111";
      const currentSession = "22222222-2222-4222-8222-222222222222";
      const otherA = "33333333-3333-4333-8333-333333333333";
      const otherB = "44444444-4444-4444-8444-444444444444";
      await pool.query(
        'INSERT INTO auth."user" (id, "twoFactorEnabled", "updatedAt") VALUES ($1, true, now())',
        [user],
      );
      await pool.query(
        'INSERT INTO auth."twoFactor" ("userId") VALUES ($1)',
        [user],
      );
      for (const id of [currentSession, otherA, otherB]) {
        await pool.query(
          'INSERT INTO auth.session (id, "userId") VALUES ($1, $2)',
          [id, user],
        );
      }

      const revoked = await disableTwoFactorRecordsWithPool(
        pool,
        user,
        currentSession,
      );
      assert.equal(revoked, 2);
      const mfa = await pool.query(
        'SELECT 1 FROM auth."twoFactor" WHERE "userId" = $1',
        [user],
      );
      assert.equal(mfa.rowCount, 0);
      const userRow = await pool.query(
        'SELECT "twoFactorEnabled" FROM auth."user" WHERE id = $1',
        [user],
      );
      assert.equal(userRow.rows[0].twoFactorEnabled, false);
      const sessions = await pool.query(
        'SELECT id FROM auth.session WHERE "userId" = $1',
        [user],
      );
      assert.deepEqual(
        sessions.rows.map((row) => row.id),
        [currentSession],
      );

      await assert.rejects(
        () => disableTwoFactorRecordsWithPool(pool, user, currentSession),
        (error: unknown) =>
          error instanceof MfaDisableError &&
          error.code === "MFA_NOT_ENABLED" &&
          error.status === 409,
      );
    } finally {
      await pool.query("DROP SCHEMA IF EXISTS auth CASCADE").catch(() => undefined);
      await pool.end();
    }
  },
);
