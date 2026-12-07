CREATE TABLE IF NOT EXISTS security_audit_operations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    event_type varchar(120) NOT NULL,
    state varchar(20) NOT NULL DEFAULT 'intent'
        CHECK (state IN ('intent', 'completed', 'finalized')),
    outcome varchar(20)
        CHECK (outcome IS NULL OR outcome IN ('success', 'failure', 'denied', 'indeterminate')),
    actor_user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    actor_auth_subject uuid,
    organization_id uuid REFERENCES organizations(id) ON DELETE SET NULL,
    subject_hash char(64),
    ip_hash char(64),
    target_type varchar(60),
    target_id varchar(255),
    request_id varchar(128),
    trace_id varchar(64),
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    failure_code varchar(80),
    started_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    finalized_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT security_audit_operations_lifecycle_check CHECK (
        (state = 'intent' AND outcome IS NULL AND completed_at IS NULL AND finalized_at IS NULL)
        OR (state = 'completed' AND outcome IS NOT NULL AND completed_at IS NOT NULL AND finalized_at IS NULL)
        OR (state = 'finalized' AND outcome IS NOT NULL AND completed_at IS NOT NULL AND finalized_at IS NOT NULL)
    )
);
CREATE INDEX IF NOT EXISTS security_audit_operations_state_started_idx
    ON security_audit_operations (state, started_at);
DROP TRIGGER IF EXISTS security_audit_operations_set_updated_at
    ON security_audit_operations;
CREATE TRIGGER security_audit_operations_set_updated_at
BEFORE UPDATE ON security_audit_operations
FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE security_audit_events
    ADD COLUMN IF NOT EXISTS operation_id uuid REFERENCES security_audit_operations(id) ON DELETE RESTRICT;
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'security_audit_events_operation_id_key'
    ) THEN
        ALTER TABLE security_audit_events
            ADD CONSTRAINT security_audit_events_operation_id_key UNIQUE (operation_id);
    END IF;
END;
$$;

ALTER TABLE security_audit_events
    DROP CONSTRAINT IF EXISTS security_audit_events_outcome_check;
ALTER TABLE security_audit_events
    ADD CONSTRAINT security_audit_events_outcome_check
    CHECK (outcome IN ('success', 'failure', 'denied', 'indeterminate'));
