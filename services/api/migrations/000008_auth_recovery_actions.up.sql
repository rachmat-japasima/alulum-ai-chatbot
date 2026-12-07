CREATE TABLE auth_recovery_actions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    target_user_id uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    target_auth_user_id uuid NOT NULL,
    requested_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    action varchar(60) NOT NULL CHECK (action IN ('mfa_reset', 'break_glass_mfa_reset')),
    state varchar(30) NOT NULL DEFAULT 'preparing'
        CHECK (state IN ('preparing', 'credential_cleared', 'completed', 'failed')),
    reason varchar(500) NOT NULL,
    failure_code varchar(80),
    created_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT auth_recovery_actions_reason_check
        CHECK (length(btrim(reason)) BETWEEN 10 AND 500)
);

CREATE UNIQUE INDEX auth_recovery_actions_active_target_uidx
    ON auth_recovery_actions (target_user_id, action)
    WHERE state IN ('preparing', 'credential_cleared');
CREATE INDEX auth_recovery_actions_target_created_idx
    ON auth_recovery_actions (target_user_id, created_at DESC);
CREATE INDEX auth_recovery_actions_requested_by_created_idx
    ON auth_recovery_actions (requested_by, created_at DESC);
CREATE TRIGGER auth_recovery_actions_set_updated_at
BEFORE UPDATE ON auth_recovery_actions
FOR EACH ROW EXECUTE FUNCTION set_updated_at();
