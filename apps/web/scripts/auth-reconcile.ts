import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";

const repair = process.argv.includes("--repair");
const { pool } = createAppAuth(readAppAuthConfig());
const client = await pool.connect();

try {
  await client.query("BEGIN");
  const stale = await client.query<{ id: string }>(
    `UPDATE staff_invitations
     SET state = 'failed', failure_code = 'PROVISIONING_INTERRUPTED'
     WHERE state = 'preparing' AND updated_at < now() - interval '15 minutes'
     RETURNING id`,
  );
  const expired = await client.query<{ id: string }>(
    `UPDATE staff_invitations
     SET state = 'expired', failure_code = 'INVITATION_EXPIRED'
     WHERE state IN ('ready', 'sent', 'claimed') AND expires_at <= now()
     RETURNING id`,
  );

  const resumable = await client.query<{
    id: string;
    email: string;
    display_name: string;
    organization_id: string;
    role_id: string;
    scope_type: string;
    created_by: string;
    auth_user_id: string;
  }>(
    `SELECT i.id, i.email, i.display_name, i.organization_id, i.role_id,
            i.scope_type, i.created_by, au.id AS auth_user_id
     FROM staff_invitations i
     JOIN auth."user" au ON lower(au.email) = i.email_normalized
     WHERE i.state = 'failed'
       AND i.application_user_id IS NULL
       AND NOT EXISTS (SELECT 1 FROM users u WHERE lower(u.email) = i.email_normalized AND u.deleted_at IS NULL)
     ORDER BY i.created_at
     FOR UPDATE OF i`,
  );

  const repaired: string[] = [];
  if (repair) {
    for (const invitation of resumable.rows) {
      const applicationUser = await client.query<{ id: string }>(
        `INSERT INTO users (email, display_name, organization_id, auth_user_id)
         VALUES ($1, $2, $3, $4)
         RETURNING id`,
        [
          invitation.email,
          invitation.display_name,
          invitation.organization_id,
          invitation.auth_user_id,
        ],
      );
      const applicationUserID = applicationUser.rows[0]?.id;
      if (!applicationUserID) throw new Error("RECONCILIATION_USER_FAILED");
      const assignment = await client.query<{ id: string }>(
        `INSERT INTO user_role_assignments (
           user_id, role_id, scope_type, status, created_by, organization_id
         ) VALUES ($1, $2, $3, 'active', $4, $5)
         RETURNING id`,
        [
          applicationUserID,
          invitation.role_id,
          invitation.scope_type,
          invitation.created_by,
          invitation.organization_id,
        ],
      );
      const assignmentID = assignment.rows[0]?.id;
      if (!assignmentID) throw new Error("RECONCILIATION_ASSIGNMENT_FAILED");
      if (invitation.scope_type !== "all_units") {
        await client.query(
          `INSERT INTO user_role_assignment_scopes (assignment_id, education_unit_id)
           SELECT $1, education_unit_id FROM staff_invitation_scopes WHERE invitation_id = $2`,
          [assignmentID, invitation.id],
        );
      }
      await client.query(
        `UPDATE staff_invitations
         SET auth_user_id = $1, application_user_id = $2, state = 'ready',
             failure_code = NULL, expires_at = now() + interval '1 hour'
         WHERE id = $3`,
        [invitation.auth_user_id, applicationUserID, invitation.id],
      );
      repaired.push(invitation.id);
    }
  }
  await client.query(repair ? "COMMIT" : "ROLLBACK");
  process.stdout.write(
    `${JSON.stringify({
      mode: repair ? "repair" : "check",
      stale_preparing: stale.rows.map((row) => row.id),
      expired: expired.rows.map((row) => row.id),
      resumable: resumable.rows.map((row) => row.id),
      repaired,
    })}\n`,
  );
  if (
    !repair &&
    (stale.rowCount !== 0 || expired.rowCount !== 0 || resumable.rowCount !== 0)
  ) {
    process.exitCode = 1;
  }
} catch (error) {
  await client.query("ROLLBACK").catch(() => undefined);
  throw error;
} finally {
  client.release();
  await pool.end();
}
