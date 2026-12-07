DO $$
BEGIN
    IF to_regclass('security_audit_operations') IS NOT NULL
       AND EXISTS (SELECT 1 FROM security_audit_operations) THEN
        RAISE NOTICE 'migration 10 retained because audit operation evidence exists';
        RETURN;
    END IF;

    IF to_regclass('security_audit_events') IS NOT NULL THEN
        ALTER TABLE security_audit_events
            DROP CONSTRAINT IF EXISTS security_audit_events_operation_id_key;
        ALTER TABLE security_audit_events
            DROP COLUMN IF EXISTS operation_id;
        ALTER TABLE security_audit_events
            DROP CONSTRAINT IF EXISTS security_audit_events_outcome_check;
        ALTER TABLE security_audit_events
            ADD CONSTRAINT security_audit_events_outcome_check
            CHECK (outcome IN ('success', 'failure', 'denied', 'indeterminate'));
    END IF;
    DROP TABLE IF EXISTS security_audit_operations;
END;
$$;
