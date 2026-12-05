import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";
import {
  beginTrustedAudit,
  finalizeTrustedAudit,
  trustedAuditIdempotencyKey,
  trustedRecordID,
} from "../lib/auth/trusted-audit.ts";

const repair = process.argv.includes("--repair");
const { pool } = createAppAuth(readAppAuthConfig());
const client = await pool.connect();
let inTransaction = false;

try {
  await client.query(
    "SELECT pg_advisory_lock(hashtextextended('p84e1r2:invitation-reconcile', 0))",
  );
  await client.query("BEGIN");
  inTransaction = true;

  const stale = await client.query<{ id: string }>(
    `SELECT id
     FROM staff_invitations
     WHERE state = 'preparing'
       AND updated_at < now() - interval '15 minutes'
       AND expires_at > now()
     ORDER BY created_at
     FOR UPDATE`,
  );
  const expired = await client.query<{ id: string }>(
    `SELECT id
     FROM staff_invitations
     WHERE state IN ('preparing', 'ready', 'sent', 'claimed', 'failed')
       AND expires_at <= now()
     ORDER BY created_at
     FOR UPDATE`,
  );

  if (repair) {
    for (const invitation of stale.rows) {
      const audit = await beginTrustedAudit(client, {
        eventType: "system.invitation_reconciliation_interrupted",
        idempotencyKey: trustedAuditIdempotencyKey(
          "invitation-reconciliation-interrupted",
          invitation.id,
        ),
        script: "auth-reconcile",
        targetType: "staff_invitation",
        targetID: invitation.id,
        metadata: { invitation_id: invitation.id },
      });
      if (audit.state === "finalized") continue;
      const updated = await client.query(
        `UPDATE staff_invitations
         SET state = 'failed', failure_code = 'PROVISIONING_INTERRUPTED'
         WHERE id = $1 AND state = 'preparing' AND expires_at > now()`,
        [invitation.id],
      );
      if (updated.rowCount !== 1) {
        throw new Error("RECONCILIATION_INVITATION_STATE_CHANGED");
      }
      await finalizeTrustedAudit(client, audit, {
        outcome: "success",
        phase: "invitation_marked_interrupted",
        targetType: "staff_invitation",
        targetID: invitation.id,
        metadata: { invitation_id: invitation.id },
      });
    }

    for (const invitation of expired.rows) {
      const audit = await beginTrustedAudit(client, {
        eventType: "system.invitation_reconciliation_expired",
        idempotencyKey: trustedAuditIdempotencyKey(
          "invitation-reconciliation-expired",
          invitation.id,
        ),
        script: "auth-reconcile",
        targetType: "staff_invitation",
        targetID: invitation.id,
        metadata: { invitation_id: invitation.id },
      });
      if (audit.state === "finalized") continue;
      const updated = await client.query(
        `UPDATE staff_invitations
         SET state = 'expired', failure_code = 'INVITATION_EXPIRED'
         WHERE id = $1
           AND state IN ('preparing', 'ready', 'sent', 'claimed', 'failed')
           AND expires_at <= now()`,
        [invitation.id],
      );
      if (updated.rowCount !== 1) {
        throw new Error("RECONCILIATION_INVITATION_STATE_CHANGED");
      }
      await finalizeTrustedAudit(client, audit, {
        outcome: "success",
        phase: "invitation_expired",
        targetType: "staff_invitation",
        targetID: invitation.id,
        metadata: { invitation_id: invitation.id },
      });
    }
  }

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
       AND i.expires_at > now()
       AND NOT EXISTS (
         SELECT 1 FROM users u
         WHERE lower(u.email) = i.email_normalized AND u.deleted_at IS NULL
       )
     ORDER BY i.created_at
     FOR UPDATE OF i`,
  );

  const repaired: string[] = [];
  if (repair) {
    for (const invitation of resumable.rows) {
      const audit = await beginTrustedAudit(client, {
        eventType: "system.invitation_reconciliation_repaired",
        idempotencyKey: trustedAuditIdempotencyKey(
          "invitation-reconciliation-repaired",
          invitation.id,
        ),
        script: "auth-reconcile",
        actorAuthSubject: invitation.auth_user_id,
        organizationID: invitation.organization_id,
        targetType: "staff_invitation",
        targetID: invitation.id,
        metadata: { invitation_id: invitation.id },
      });
      if (audit.state === "finalized") continue;

      const existing = await client.query<{
        id: string;
        auth_user_id: string | null;
        organization_id: string;
      }>(
        `SELECT id, auth_user_id, organization_id
         FROM users
         WHERE lower(email) = $1 AND deleted_at IS NULL
         FOR UPDATE`,
        [invitation.email],
      );
      let applicationUserID = existing.rows[0]?.id;
      const existingUser = existing.rows[0];
      if (
        existingUser &&
        ((existingUser.auth_user_id &&
          existingUser.auth_user_id !== invitation.auth_user_id) ||
          existingUser.organization_id !== invitation.organization_id)
      ) {
        throw new Error("RECONCILIATION_IDENTITY_CONFLICT");
      }
      if (applicationUserID) {
        await client.query(
          `UPDATE users
           SET auth_user_id = $2, status = 'active', deleted_at = NULL, updated_at = now()
           WHERE id = $1`,
          [applicationUserID, invitation.auth_user_id],
        );
      } else {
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
        applicationUserID = applicationUser.rows[0]?.id;
      }
      if (!applicationUserID) throw new Error("RECONCILIATION_USER_FAILED");

      let assignmentID = (
        await client.query<{ id: string }>(
          `SELECT id
           FROM user_role_assignments
           WHERE user_id = $1 AND role_id = $2 AND scope_type = $3
             AND organization_id = $4 AND status = 'active'
           ORDER BY created_at
           LIMIT 1
           FOR UPDATE`,
          [
            applicationUserID,
            invitation.role_id,
            invitation.scope_type,
            invitation.organization_id,
          ],
        )
      ).rows[0]?.id;
      if (!assignmentID) {
        assignmentID = trustedRecordID(
          "invitation-reconciliation-assignment",
          `${invitation.id}:${applicationUserID}`,
        );
        await client.query(
          `INSERT INTO user_role_assignments (
             id, user_id, role_id, scope_type, status, created_by, organization_id
           ) VALUES ($1, $2, $3, $4, 'active', $5, $6)
           ON CONFLICT (id) DO UPDATE SET
             status = 'active',
             created_by = EXCLUDED.created_by,
             organization_id = EXCLUDED.organization_id,
             updated_at = now()`,
          [
            assignmentID,
            applicationUserID,
            invitation.role_id,
            invitation.scope_type,
            invitation.created_by,
            invitation.organization_id,
          ],
        );
      }
      if (invitation.scope_type !== "all_units") {
        await client.query(
          `INSERT INTO user_role_assignment_scopes (assignment_id, education_unit_id)
           SELECT $1, education_unit_id
           FROM staff_invitation_scopes
           WHERE invitation_id = $2
           ON CONFLICT DO NOTHING`,
          [assignmentID, invitation.id],
        );
      }
      const completed = await client.query(
        `UPDATE staff_invitations
         SET auth_user_id = $1, application_user_id = $2, state = 'ready',
             failure_code = NULL, expires_at = now() + interval '1 hour'
         WHERE id = $3 AND state = 'failed'
           AND application_user_id IS NULL AND expires_at > now()`,
        [invitation.auth_user_id, applicationUserID, invitation.id],
      );
      if (completed.rowCount !== 1) {
        throw new Error("RECONCILIATION_INVITATION_STATE_CHANGED");
      }
      await finalizeTrustedAudit(client, audit, {
        outcome: "success",
        phase: "invitation_provisioned",
        actorAuthSubject: invitation.auth_user_id,
        organizationID: invitation.organization_id,
        targetType: "staff_invitation",
        targetID: invitation.id,
        metadata: {
          invitation_id: invitation.id,
          application_user_id: applicationUserID,
          assignment_id: assignmentID,
        },
      });
      repaired.push(invitation.id);
    }
  }

  await client.query(repair ? "COMMIT" : "ROLLBACK");
  inTransaction = false;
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
  if (inTransaction) {
    await client.query("ROLLBACK").catch(() => undefined);
  }
  throw error;
} finally {
  await client.query("SELECT pg_advisory_unlock_all()").catch(() => undefined);
  client.release();
  await pool.end();
}
