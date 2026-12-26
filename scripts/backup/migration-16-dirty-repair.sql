-- Guarded dirty-state repair for migration 000016 (WS3 rehearsal / operator use).
--
-- Run only on:
--   * a disposable rehearsal/clone database, or
--   * an owner-approved maintenance window after a verified pre-migration backup.
-- Never run on a live/owner database without that approval. This script only
-- changes schema_migrations after proving one of two exact states:
--   1. pre-DDL failure: zero 000016 schema markers -> reset to v15 clean,
--      then re-run migration 000016 only after the failure cause is fixed;
--   2. complete post-DDL dirty state: every 000016 marker/grant is present ->
--      clear dirty while keeping v16;
--   3. failed down-guard state (migration metadata rolled to version=15,
--      dirty=true, while all 000016 markers remain) -> restore version=16 clean.
-- Partial markers or any other metadata state raise and roll back. It never
-- drops or rewrites application data.
--
-- Required psql variable: -v repair_confirm=1

BEGIN;

SET LOCAL ws3.migration_16_repair_confirm = :'repair_confirm';

DO $repair$
DECLARE
    migration_rows integer;
    row_version bigint;
    row_dirty boolean;
    markers_present integer;
    markers_expected integer;
    grants_present integer;
    grants_expected constant integer := 18;
    present_total integer;
    expected_total integer;
BEGIN
    IF current_setting('ws3.migration_16_repair_confirm', true) IS DISTINCT FROM '1' THEN
        RAISE EXCEPTION 'refusing dirty repair: pass psql -v repair_confirm=1 only with disposal/owner approval';
    END IF;

    SELECT count(*), max(version), bool_or(dirty)
      INTO migration_rows, row_version, row_dirty
      FROM schema_migrations;
    IF migration_rows <> 1 OR row_version NOT IN (15, 16) OR row_dirty IS DISTINCT FROM true THEN
        RAISE EXCEPTION 'refusing dirty repair: expected one schema_migrations row (version=15 or 16, dirty=true), got rows=%, version=%, dirty=%',
            migration_rows, row_version, row_dirty;
    END IF;

    WITH markers AS (
        SELECT 'conversations.handling_mode' AS marker,
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'conversations'
                          AND column_name = 'handling_mode') AS present
        UNION ALL SELECT 'conversations.assigned_user_id',
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'conversations'
                          AND column_name = 'assigned_user_id')
        UNION ALL SELECT 'conversations.handling_revision',
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'conversations'
                          AND column_name = 'handling_revision')
        UNION ALL SELECT 'conversations_human_assignment_check',
               EXISTS (SELECT 1 FROM pg_constraint
                        WHERE conrelid = 'public.conversations'::regclass
                          AND conname = 'conversations_human_assignment_check')
        UNION ALL SELECT 'messages.sender_user_id',
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'messages'
                          AND column_name = 'sender_user_id')
        UNION ALL SELECT 'messages_admin_sender_user_check',
               EXISTS (SELECT 1 FROM pg_constraint
                        WHERE conrelid = 'public.messages'::regclass
                          AND conname = 'messages_admin_sender_user_check')
        UNION ALL SELECT 'agent_runs.handling_revision',
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'agent_runs'
                          AND column_name = 'handling_revision')
        UNION ALL SELECT 'whatsapp_inbound_jobs.skip_reason',
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'whatsapp_inbound_jobs'
                          AND column_name = 'skip_reason')
        UNION ALL SELECT 'whatsapp_inbound_jobs_status_check_extended',
               EXISTS (SELECT 1 FROM pg_constraint
                        WHERE conrelid = 'public.whatsapp_inbound_jobs'::regclass
                          AND conname = 'whatsapp_inbound_jobs_status_check'
                          AND pg_get_constraintdef(oid) LIKE '%skipped%'
                          AND pg_get_constraintdef(oid) LIKE '%cancelled%')
        UNION ALL SELECT 'message_outbox_status_check_extended',
               EXISTS (SELECT 1 FROM pg_constraint
                        WHERE conrelid = 'public.message_outbox'::regclass
                          AND conname = 'message_outbox_status_check'
                          AND pg_get_constraintdef(oid) LIKE '%cancelled%')
        UNION ALL SELECT 'conversation_events.actor_user_id',
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'conversation_events'
                          AND column_name = 'actor_user_id')
        UNION ALL SELECT 'conversation_events.idempotency_key',
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'conversation_events'
                          AND column_name = 'idempotency_key')
        UNION ALL SELECT 'conversation_events.request_fingerprint',
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'conversation_events'
                          AND column_name = 'request_fingerprint')
        UNION ALL SELECT 'conversation_events_idempotency_pair',
               EXISTS (SELECT 1 FROM pg_constraint
                        WHERE conrelid = 'public.conversation_events'::regclass
                          AND conname = 'conversation_events_idempotency_pair')
        UNION ALL SELECT 'conversation_events_idempotency_key_format',
               EXISTS (SELECT 1 FROM pg_constraint
                        WHERE conrelid = 'public.conversation_events'::regclass
                          AND conname = 'conversation_events_idempotency_key_format')
        UNION ALL SELECT 'conversation_events_request_fingerprint_format',
               EXISTS (SELECT 1 FROM pg_constraint
                        WHERE conrelid = 'public.conversation_events'::regclass
                          AND conname = 'conversation_events_request_fingerprint_format')
        UNION ALL SELECT 'conversation_events_idempotency_uidx',
               to_regclass('public.conversation_events_idempotency_uidx') IS NOT NULL
        UNION ALL SELECT 'security_audit_events.resource_type',
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'security_audit_events'
                          AND column_name = 'resource_type')
        UNION ALL SELECT 'security_audit_events.resource_id',
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'security_audit_events'
                          AND column_name = 'resource_id')
        UNION ALL SELECT 'security_audit_events.education_unit_id',
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'security_audit_events'
                          AND column_name = 'education_unit_id')
        UNION ALL SELECT 'security_audit_events.failure_code',
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'security_audit_events'
                          AND column_name = 'failure_code')
        UNION ALL SELECT 'user_role_assignments.revision',
               EXISTS (SELECT 1 FROM information_schema.columns
                        WHERE table_schema = 'public' AND table_name = 'user_role_assignments'
                          AND column_name = 'revision')
        UNION ALL SELECT 'admin_idempotency_records_table',
               to_regclass('public.admin_idempotency_records') IS NOT NULL
        UNION ALL SELECT 'conversations_admin_scope_idx',
               to_regclass('public.conversations_admin_scope_idx') IS NOT NULL
        UNION ALL SELECT 'conversations_unresolved_idx',
               to_regclass('public.conversations_unresolved_idx') IS NOT NULL
        UNION ALL SELECT 'conversations_assignee_idx',
               to_regclass('public.conversations_assignee_idx') IS NOT NULL
        UNION ALL SELECT 'agent_runs_status_created_idx',
               to_regclass('public.agent_runs_status_created_idx') IS NOT NULL
        UNION ALL SELECT 'whatsapp_inbound_jobs_created_idx',
               to_regclass('public.whatsapp_inbound_jobs_created_idx') IS NOT NULL
        UNION ALL SELECT 'message_outbox_created_idx',
               to_regclass('public.message_outbox_created_idx') IS NOT NULL
        UNION ALL SELECT 'security_audit_events_created_idx',
               to_regclass('public.security_audit_events_created_idx') IS NOT NULL
        UNION ALL SELECT 'security_audit_events_unit_created_idx',
               to_regclass('public.security_audit_events_unit_created_idx') IS NOT NULL
        UNION ALL SELECT 'security_audit_events_resource_created_idx',
               to_regclass('public.security_audit_events_resource_created_idx') IS NOT NULL
        UNION ALL SELECT 'permissions.conversations.admin_read',
               EXISTS (SELECT 1 FROM permissions WHERE key = 'conversations.admin_read')
        UNION ALL SELECT 'permissions.conversations.takeover',
               EXISTS (SELECT 1 FROM permissions WHERE key = 'conversations.takeover')
        UNION ALL SELECT 'permissions.conversations.reassign',
               EXISTS (SELECT 1 FROM permissions WHERE key = 'conversations.reassign')
        UNION ALL SELECT 'permissions.conversations.return_to_ai',
               EXISTS (SELECT 1 FROM permissions WHERE key = 'conversations.return_to_ai')
        UNION ALL SELECT 'permissions.conversations.admin_reply',
               EXISTS (SELECT 1 FROM permissions WHERE key = 'conversations.admin_reply')
        UNION ALL SELECT 'permissions.conversations.assign_unit',
               EXISTS (SELECT 1 FROM permissions WHERE key = 'conversations.assign_unit')
    )
    SELECT count(*) FILTER (WHERE present), count(*)
      INTO markers_present, markers_expected
      FROM markers;

    WITH expected_grants(role_key, permission_key) AS (
        VALUES
            ('super_admin', 'conversations.admin_read'),
            ('super_admin', 'conversations.takeover'),
            ('super_admin', 'conversations.reassign'),
            ('super_admin', 'conversations.return_to_ai'),
            ('super_admin', 'conversations.admin_reply'),
            ('super_admin', 'conversations.assign_unit'),
            ('administrator', 'conversations.admin_read'),
            ('administrator', 'conversations.takeover'),
            ('administrator', 'conversations.reassign'),
            ('administrator', 'conversations.return_to_ai'),
            ('administrator', 'conversations.admin_reply'),
            ('administrator', 'conversations.assign_unit'),
            ('administrator', 'audit.read'),
            ('authorized_staff', 'conversations.admin_read'),
            ('authorized_staff', 'conversations.takeover'),
            ('authorized_staff', 'conversations.reassign'),
            ('authorized_staff', 'conversations.return_to_ai'),
            ('authorized_staff', 'conversations.admin_reply')
    )
    SELECT count(*)
      INTO grants_present
      FROM expected_grants eg
     WHERE EXISTS (
         SELECT 1
           FROM role_permissions rp
           JOIN roles r ON r.id = rp.role_id
           JOIN permissions p ON p.id = rp.permission_id
          WHERE r.key = eg.role_key AND p.key = eg.permission_key
     );

    present_total := markers_present + grants_present;
    expected_total := markers_expected + grants_expected;

    IF row_version = 15 THEN
        IF present_total = expected_total THEN
            UPDATE schema_migrations
               SET version = 16, dirty = false
             WHERE version = 15 AND dirty = true;
            IF NOT FOUND THEN
                RAISE EXCEPTION 'refusing dirty repair: schema_migrations changed concurrently';
            END IF;
            RAISE NOTICE 'repaired_dirty_state=failed_down_complete_16_restored markers=%/%', present_total, expected_total;
        ELSE
            RAISE EXCEPTION 'refusing dirty repair: dirty version=15 with incomplete 000016 markers=%/%; restore verified backup or forward-fix', present_total, expected_total;
        END IF;
    ELSIF present_total = 0 THEN
        UPDATE schema_migrations
           SET version = 15, dirty = false
         WHERE version = 16 AND dirty = true;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'refusing dirty repair: schema_migrations changed concurrently';
        END IF;
        RAISE NOTICE 'repaired_dirty_state=pre_16_reset_to_15 markers=0/%', expected_total;
    ELSIF present_total = expected_total THEN
        UPDATE schema_migrations
           SET dirty = false
         WHERE version = 16 AND dirty = true;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'refusing dirty repair: schema_migrations changed concurrently';
        END IF;
        RAISE NOTICE 'repaired_dirty_state=complete_16_cleared_dirty markers=%/%', present_total, expected_total;
    ELSE
        RAISE EXCEPTION 'refusing dirty repair: partial 000016 schema state markers=%/%', present_total, expected_total;
    END IF;
END
$repair$;

COMMIT;
