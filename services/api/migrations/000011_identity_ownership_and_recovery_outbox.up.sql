CREATE TABLE IF NOT EXISTS trusted_identity_ownership (
    id uuid PRIMARY KEY,
    operation_type varchar(40) NOT NULL
        CHECK (operation_type IN ('bootstrap', 'staff_invitation')),
    operation_id uuid NOT NULL,
    auth_user_id uuid NOT NULL,
    invitation_id uuid REFERENCES staff_invitations(id) ON DELETE RESTRICT,
    application_user_id uuid REFERENCES users(id) ON DELETE RESTRICT,
    state varchar(20) NOT NULL DEFAULT 'claimed'
        CHECK (state IN ('claimed', 'provisioned', 'failed')),
    claimed_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT trusted_identity_ownership_reference_check CHECK (
        (operation_type = 'bootstrap' AND invitation_id IS NULL)
        OR (operation_type = 'staff_invitation' AND invitation_id IS NOT NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS trusted_identity_ownership_operation_uidx
    ON trusted_identity_ownership (operation_type, operation_id);
CREATE UNIQUE INDEX IF NOT EXISTS trusted_identity_ownership_auth_user_uidx
    ON trusted_identity_ownership (auth_user_id);
CREATE UNIQUE INDEX IF NOT EXISTS trusted_identity_ownership_application_user_uidx
    ON trusted_identity_ownership (application_user_id)
    WHERE application_user_id IS NOT NULL;

CREATE OR REPLACE FUNCTION protect_trusted_identity_ownership() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'trusted identity ownership history is immutable';
    END IF;
    IF OLD.operation_type IS DISTINCT FROM NEW.operation_type
       OR OLD.operation_id IS DISTINCT FROM NEW.operation_id
       OR OLD.auth_user_id IS DISTINCT FROM NEW.auth_user_id
       OR OLD.invitation_id IS DISTINCT FROM NEW.invitation_id
       OR (OLD.application_user_id IS NOT NULL
           AND OLD.application_user_id IS DISTINCT FROM NEW.application_user_id) THEN
        RAISE EXCEPTION 'trusted identity ownership binding cannot be reassigned';
    END IF;
    NEW.updated_at = now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trusted_identity_ownership_immutable
    ON trusted_identity_ownership;
CREATE TRIGGER trusted_identity_ownership_immutable
BEFORE UPDATE OR DELETE ON trusted_identity_ownership
FOR EACH ROW EXECUTE FUNCTION protect_trusted_identity_ownership();

CREATE OR REPLACE FUNCTION protect_trusted_provisioning_owner() RETURNS trigger AS $$
BEGIN
    IF OLD."trustedProvisioningOwner" IS NOT NULL
       AND OLD."trustedProvisioningOwner" IS DISTINCT FROM NEW."trustedProvisioningOwner" THEN
        RAISE EXCEPTION 'trusted provisioning ownership cannot be reassigned';
    END IF;
    IF OLD."trustedProvisioningOwner" IS NULL
       AND NEW."trustedProvisioningOwner" IS NOT NULL THEN
        RAISE EXCEPTION 'trusted provisioning ownership must be established at identity creation';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DO $$
BEGIN
    IF to_regclass('auth."user"') IS NOT NULL THEN
        DROP TRIGGER IF EXISTS auth_user_trusted_owner_immutable ON auth."user";
        CREATE TRIGGER auth_user_trusted_owner_immutable
        BEFORE UPDATE ON auth."user"
        FOR EACH ROW EXECUTE FUNCTION protect_trusted_provisioning_owner();
    END IF;
END;
$$;

ALTER TABLE auth_recovery_actions
    ADD COLUMN IF NOT EXISTS operation_id uuid;
CREATE UNIQUE INDEX IF NOT EXISTS auth_recovery_actions_operation_uidx
    ON auth_recovery_actions (operation_id)
    WHERE operation_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS recovery_notification_outbox (
    id uuid PRIMARY KEY,
    operation_id uuid NOT NULL UNIQUE,
    recovery_action_id uuid NOT NULL UNIQUE
        REFERENCES auth_recovery_actions(id) ON DELETE RESTRICT,
    target_auth_user_id uuid NOT NULL,
    notification_type varchar(40) NOT NULL
        CHECK (notification_type = 'password_reset'),
    state varchar(20) NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending', 'delivered', 'failed')),
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    last_error_code varchar(80),
    next_attempt_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    delivered_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS recovery_notification_outbox_pending_idx
    ON recovery_notification_outbox (state, next_attempt_at, created_at);
DROP TRIGGER IF EXISTS recovery_notification_outbox_set_updated_at
    ON recovery_notification_outbox;
CREATE TRIGGER recovery_notification_outbox_set_updated_at
BEFORE UPDATE ON recovery_notification_outbox
FOR EACH ROW EXECUTE FUNCTION set_updated_at();
