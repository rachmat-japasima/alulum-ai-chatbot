import { createAppAuth, readAppAuthConfig } from "../lib/auth/better-auth.ts";
import {
  claimIdentityOwnership,
  findAuthIdentityByEmail,
  findAuthIdentityByOwner,
  getIdentityOwnership,
  identityOwnerToken,
  markIdentityOwnershipProvisioned,
} from "../lib/auth/identity-ownership.ts";
import {
  beginTrustedAudit,
  finalizeTrustedAudit,
  trustedAuditIdempotencyKey,
  trustedRecordID,
} from "../lib/auth/trusted-audit.ts";

class SafeOwnershipConflict extends Error {}

const repair = process.argv.includes("--repair");
const { auth, pool } = createAppAuth(readAppAuthConfig());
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
    auth_user_id: string | null;
  }>(
    `SELECT i.id, i.email, i.display_name, i.organization_id, i.role_id,
            i.scope_type, i.created_by, i.auth_user_id
     FROM staff_invitations i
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
  const unsafeOwnership: string[] = [];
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
      const existingUser = existing.rows[0];
      let applicationUserID: string | null = null;
      let authUserID = invitation.auth_user_id;
      try {
        if (existingUser) {
          throw new SafeOwnershipConflict(
            "RECONCILIATION_APPLICATION_IDENTITY_CONFLICT",
          );
        }

        const ownerToken = identityOwnerToken(
          "staff_invitation",
          invitation.id,
        );
        let ownership = await getIdentityOwnership(
          client,
          "staff_invitation",
          invitation.id,
        );
        if (ownership) {
          if (
            ownership.invitation_id !== invitation.id ||
            ownership.state === "failed" ||
            (authUserID && authUserID !== ownership.auth_user_id)
          ) {
            throw new SafeOwnershipConflict(
              "RECONCILIATION_OWNERSHIP_CONFLICT",
            );
          }
          const authIdentity = await client.query<{
            id: string;
            email: string;
            trustedProvisioningOwner: string | null;
          }>(
            `SELECT id, email, "trustedProvisioningOwner"
             FROM auth."user" WHERE id = $1`,
            [ownership.auth_user_id],
          );
          const row = authIdentity.rows[0];
          if (
            !row ||
            row.email.toLowerCase() !== invitation.email.toLowerCase() ||
            row.trustedProvisioningOwner !== ownerToken
          ) {
            throw new SafeOwnershipConflict(
              "RECONCILIATION_OWNERSHIP_CONFLICT",
            );
          }
          authUserID = ownership.auth_user_id;
        } else {
          let ownedIdentity = await findAuthIdentityByOwner(client, ownerToken);
          if (ownedIdentity) {
            if (ownedIdentity.email.toLowerCase() !== invitation.email.toLowerCase()) {
              throw new SafeOwnershipConflict(
                "RECONCILIATION_OWNER_EMAIL_CONFLICT",
              );
            }
          } else {
            const emailIdentity = await findAuthIdentityByEmail(
              client,
              invitation.email,
            );
            if (emailIdentity) {
              throw new SafeOwnershipConflict(
                "RECONCILIATION_IDENTITY_OWNERSHIP_MISSING",
              );
            }
            try {
              const created = await auth.api.createUser({
                body: {
                  email: invitation.email,
                  name: invitation.display_name,
                  role: "user",
                  data: {
                    emailVerified: false,
                    trustedProvisioningOwner: ownerToken,
                  },
                },
              });
              ownedIdentity = {
                id: created.user.id,
                email: invitation.email,
                trustedProvisioningOwner: ownerToken,
              };
            } catch (error) {
              ownedIdentity = await findAuthIdentityByOwner(client, ownerToken);
              if (!ownedIdentity) {
                throw new SafeOwnershipConflict(
                  error instanceof Error
                    ? error.message.slice(0, 80)
                    : "RECONCILIATION_IDENTITY_CREATE_FAILED",
                );
              }
            }
          }
          if (authUserID && authUserID !== ownedIdentity.id) {
            throw new SafeOwnershipConflict(
              "RECONCILIATION_IDENTITY_LINK_CONFLICT",
            );
          }
          authUserID = ownedIdentity.id;
          ownership = await claimIdentityOwnership(client, {
            operation: "staff_invitation",
            operationID: invitation.id,
            authUserID,
            invitationID: invitation.id,
          });
        }
        if (!authUserID || !ownership || ownership.state === "failed") {
          throw new SafeOwnershipConflict(
            "RECONCILIATION_OWNERSHIP_INCOMPLETE",
          );
        }

        const applicationUser = await client.query<{ id: string }>(
          `INSERT INTO users (email, display_name, organization_id, auth_user_id)
           VALUES ($1, $2, $3, $4)
           RETURNING id`,
          [
            invitation.email,
            invitation.display_name,
            invitation.organization_id,
            authUserID,
          ],
        );
        applicationUserID = applicationUser.rows[0]?.id ?? null;
        if (!applicationUserID) throw new Error("RECONCILIATION_USER_FAILED");
      } catch (error) {
        if (!(error instanceof SafeOwnershipConflict)) throw error;
        await finalizeTrustedAudit(client, audit, {
          outcome: "failure",
          phase: "ownership_rejected",
          failureCode: error.message.slice(0, 80),
          organizationID: invitation.organization_id,
          targetType: "staff_invitation",
          targetID: invitation.id,
          metadata: { invitation_id: invitation.id },
        });
        unsafeOwnership.push(invitation.id);
        continue;
      }
      if (!applicationUserID || !authUserID) {
        throw new Error("RECONCILIATION_USER_FAILED");
      }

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
      await markIdentityOwnershipProvisioned(
        client,
        "staff_invitation",
        invitation.id,
        applicationUserID,
      );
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
      unsafe_ownership: unsafeOwnership,
    })}\n`,
  );
  if (
    !repair &&
    (stale.rowCount !== 0 || expired.rowCount !== 0 || resumable.rowCount !== 0)
  ) {
    process.exitCode = 1;
  }
  if (repair && unsafeOwnership.length > 0) process.exitCode = 1;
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
