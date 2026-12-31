import type { Pool } from "pg";
import { MfaDisableError } from "./mfa-disable-input.ts";

/**
 * Deletes the MFA record, clears the user flag, and revokes every session
 * except the current one in a single PostgreSQL transaction.
 */
export async function disableTwoFactorRecordsWithPool(
  pool: Pool,
  authUserID: string,
  currentSessionID: string,
): Promise<number> {
  const client = await pool.connect();
  try {
    await client.query("BEGIN");
    const deleted = await client.query(
      'DELETE FROM auth."twoFactor" WHERE "userId" = $1',
      [authUserID],
    );
    if (deleted.rowCount !== 1) {
      throw new MfaDisableError("MFA_NOT_ENABLED", 409, "MFA is not enabled.");
    }
    await client.query(
      'UPDATE auth."user" SET "twoFactorEnabled" = false, "updatedAt" = now() WHERE id = $1',
      [authUserID],
    );
    const sessions = await client.query(
      'DELETE FROM auth.session WHERE "userId" = $1 AND id <> $2',
      [authUserID, currentSessionID],
    );
    await client.query("COMMIT");
    return sessions.rowCount ?? 0;
  } catch (error) {
    await client.query("ROLLBACK").catch(() => undefined);
    throw error;
  } finally {
    client.release();
  }
}
