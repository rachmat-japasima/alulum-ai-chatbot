import type { PoolClient } from "pg";

import { trustedRecordID } from "./trusted-audit.ts";

export type TrustedIdentityOperation = "bootstrap" | "staff_invitation";

export type IdentityOwnership = {
  id: string;
  operation_type: TrustedIdentityOperation;
  operation_id: string;
  auth_user_id: string;
  invitation_id: string | null;
  application_user_id: string | null;
  state: "claimed" | "provisioned" | "failed";
};

export type AuthIdentity = {
  id: string;
  email: string;
  trustedProvisioningOwner: string | null;
};

export function identityOwnerToken(
  operation: TrustedIdentityOperation,
  operationID: string,
): string {
  return `${operation}:${operationID}`;
}

export async function findAuthIdentityByOwner(
  client: PoolClient,
  ownerToken: string,
): Promise<AuthIdentity | null> {
  const result = await client.query<AuthIdentity>(
    `SELECT id, email, "trustedProvisioningOwner"
     FROM auth."user"
     WHERE "trustedProvisioningOwner" = $1`,
    [ownerToken],
  );
  if (result.rowCount && result.rowCount > 1) {
    throw new Error("IDENTITY_OWNERSHIP_DUPLICATE_AUTH_SUBJECT");
  }
  return result.rows[0] ?? null;
}

export async function findAuthIdentityByEmail(
  client: PoolClient,
  email: string,
): Promise<AuthIdentity | null> {
  const result = await client.query<AuthIdentity>(
    `SELECT id, email, "trustedProvisioningOwner"
     FROM auth."user"
     WHERE lower(email) = lower($1)`,
    [email],
  );
  if (result.rowCount && result.rowCount > 1) {
    throw new Error("IDENTITY_OWNERSHIP_DUPLICATE_EMAIL");
  }
  return result.rows[0] ?? null;
}

export async function getIdentityOwnership(
  client: PoolClient,
  operation: TrustedIdentityOperation,
  operationID: string,
): Promise<IdentityOwnership | null> {
  const result = await client.query<IdentityOwnership>(
    `SELECT id, operation_type, operation_id, auth_user_id, invitation_id,
            application_user_id, state
     FROM trusted_identity_ownership
     WHERE operation_type = $1 AND operation_id = $2`,
    [operation, operationID],
  );
  return result.rows[0] ?? null;
}

export async function claimIdentityOwnership(
  client: PoolClient,
  input: {
    operation: TrustedIdentityOperation;
    operationID: string;
    authUserID: string;
    invitationID?: string | null;
  },
): Promise<IdentityOwnership> {
  const ownerToken = identityOwnerToken(input.operation, input.operationID);
  const authIdentity = await client.query<AuthIdentity>(
    `SELECT id, email, "trustedProvisioningOwner"
     FROM auth."user"
     WHERE id = $1`,
    [input.authUserID],
  );
  const authUser = authIdentity.rows[0];
  if (!authUser || authUser.trustedProvisioningOwner !== ownerToken) {
    throw new Error("IDENTITY_OWNERSHIP_CONFLICT");
  }

  const id = trustedRecordID(
    "trusted-identity-ownership",
    `${input.operation}:${input.operationID}`,
  );
  await client.query(
    `INSERT INTO trusted_identity_ownership (
       id, operation_type, operation_id, auth_user_id, invitation_id, state
     ) VALUES ($1, $2, $3, $4, $5, 'claimed')
     ON CONFLICT DO NOTHING`,
    [
      id,
      input.operation,
      input.operationID,
      input.authUserID,
      input.invitationID ?? null,
    ],
  );
  const ownership = await getIdentityOwnership(
    client,
    input.operation,
    input.operationID,
  );
  if (
    !ownership ||
    ownership.auth_user_id !== input.authUserID ||
    ownership.invitation_id !== (input.invitationID ?? null)
  ) {
    throw new Error("IDENTITY_OWNERSHIP_CONFLICT");
  }
  return ownership;
}

export async function markIdentityOwnershipProvisioned(
  client: PoolClient,
  operation: TrustedIdentityOperation,
  operationID: string,
  applicationUserID: string,
): Promise<void> {
  const result = await client.query(
    `UPDATE trusted_identity_ownership
     SET state = 'provisioned', application_user_id = $3, completed_at = now()
     WHERE operation_type = $1 AND operation_id = $2
       AND state = 'claimed'
       AND (application_user_id IS NULL OR application_user_id = $3)`,
    [operation, operationID, applicationUserID],
  );
  if (result.rowCount !== 1) {
    throw new Error("IDENTITY_OWNERSHIP_COMPLETION_CONFLICT");
  }
}

export async function markIdentityOwnershipFailed(
  client: PoolClient,
  operation: TrustedIdentityOperation,
  operationID: string,
): Promise<void> {
  await client.query(
    `UPDATE trusted_identity_ownership
     SET state = 'failed', completed_at = now()
     WHERE operation_type = $1 AND operation_id = $2 AND state = 'claimed'`,
    [operation, operationID],
  );
}
