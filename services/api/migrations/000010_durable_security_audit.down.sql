ALTER TABLE security_audit_events
    DROP CONSTRAINT IF EXISTS security_audit_events_operation_id_key;
ALTER TABLE security_audit_events DROP COLUMN IF EXISTS operation_id;
ALTER TABLE security_audit_events
    DROP CONSTRAINT security_audit_events_outcome_check;
ALTER TABLE security_audit_events
    ADD CONSTRAINT security_audit_events_outcome_check
    CHECK (outcome IN ('success', 'failure', 'denied', 'indeterminate'));
DROP TABLE IF EXISTS security_audit_operations;
