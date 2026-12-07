DO $$
BEGIN
    IF (to_regclass('trusted_identity_ownership') IS NOT NULL
        AND EXISTS (SELECT 1 FROM trusted_identity_ownership))
       OR (to_regclass('recovery_notification_outbox') IS NOT NULL
           AND EXISTS (SELECT 1 FROM recovery_notification_outbox))
       OR EXISTS (
           SELECT 1 FROM auth_recovery_actions WHERE operation_id IS NOT NULL
       ) THEN
        RAISE NOTICE 'migration 11 retained because identity or recovery evidence exists';
        RETURN;
    END IF;

    DROP TABLE IF EXISTS recovery_notification_outbox;
    DROP INDEX IF EXISTS auth_recovery_actions_operation_uidx;
    ALTER TABLE auth_recovery_actions DROP COLUMN IF EXISTS operation_id;
    DROP TRIGGER IF EXISTS trusted_identity_ownership_immutable
        ON trusted_identity_ownership;
    DROP FUNCTION IF EXISTS protect_trusted_identity_ownership();
    DROP TABLE IF EXISTS trusted_identity_ownership;
    IF to_regclass('auth."user"') IS NOT NULL THEN
        DROP TRIGGER IF EXISTS auth_user_trusted_owner_immutable ON auth."user";
    END IF;
    DROP FUNCTION IF EXISTS protect_trusted_provisioning_owner();
END;
$$;
