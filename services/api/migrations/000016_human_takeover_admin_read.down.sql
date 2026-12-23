DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM whatsapp_inbound_jobs WHERE status IN ('skipped', 'cancelled')) THEN
        RAISE EXCEPTION 'cannot roll back migration 000016: whatsapp_inbound_jobs contains skipped/cancelled rows';
    END IF;
    IF EXISTS (SELECT 1 FROM message_outbox WHERE status = 'cancelled') THEN
        RAISE EXCEPTION 'cannot roll back migration 000016: message_outbox contains cancelled rows';
    END IF;
END
$$;

DELETE FROM role_permissions
WHERE (permission_id IN (
    SELECT id FROM permissions WHERE key IN (
        'conversations.admin_read',
        'conversations.takeover',
        'conversations.reassign',
        'conversations.return_to_ai',
        'conversations.admin_reply',
        'conversations.assign_unit'
    )
) OR (role_id IN (SELECT id FROM roles WHERE key = 'administrator')
      AND permission_id IN (SELECT id FROM permissions WHERE key = 'audit.read')));

DELETE FROM permissions WHERE key IN (
    'conversations.admin_read',
    'conversations.takeover',
    'conversations.reassign',
    'conversations.return_to_ai',
    'conversations.admin_reply',
    'conversations.assign_unit'
);

DROP INDEX IF EXISTS security_audit_events_resource_created_idx;
DROP INDEX IF EXISTS security_audit_events_unit_created_idx;
DROP INDEX IF EXISTS security_audit_events_created_idx;
DROP INDEX IF EXISTS message_outbox_created_idx;
DROP INDEX IF EXISTS whatsapp_inbound_jobs_created_idx;
DROP INDEX IF EXISTS agent_runs_status_created_idx;
DROP INDEX IF EXISTS conversations_assignee_idx;
DROP INDEX IF EXISTS conversations_unresolved_idx;
DROP INDEX IF EXISTS conversations_admin_scope_idx;
DROP TABLE IF EXISTS admin_idempotency_records;

ALTER TABLE user_role_assignments DROP COLUMN IF EXISTS revision;

ALTER TABLE security_audit_events
    DROP COLUMN IF EXISTS failure_code,
    DROP COLUMN IF EXISTS education_unit_id,
    DROP COLUMN IF EXISTS resource_id,
    DROP COLUMN IF EXISTS resource_type;

DROP INDEX IF EXISTS conversation_events_idempotency_uidx;
ALTER TABLE conversation_events
    DROP CONSTRAINT IF EXISTS conversation_events_request_fingerprint_format,
    DROP CONSTRAINT IF EXISTS conversation_events_idempotency_key_format,
    DROP CONSTRAINT IF EXISTS conversation_events_idempotency_pair,
    DROP COLUMN IF EXISTS request_fingerprint,
    DROP COLUMN IF EXISTS idempotency_key,
    DROP COLUMN IF EXISTS actor_user_id;

ALTER TABLE message_outbox
    DROP CONSTRAINT message_outbox_status_check;
ALTER TABLE message_outbox
    ADD CONSTRAINT message_outbox_status_check
        CHECK (status IN ('pending', 'processing', 'sent', 'failed', 'dead_lettered'));

ALTER TABLE whatsapp_inbound_jobs
    DROP CONSTRAINT whatsapp_inbound_jobs_status_check;
ALTER TABLE whatsapp_inbound_jobs
    ADD CONSTRAINT whatsapp_inbound_jobs_status_check
        CHECK (status IN ('queued', 'leased', 'succeeded', 'failed', 'dead_lettered')),
    DROP COLUMN IF EXISTS skip_reason;

ALTER TABLE agent_runs DROP COLUMN IF EXISTS handling_revision;

ALTER TABLE messages
    DROP CONSTRAINT IF EXISTS messages_admin_sender_user_check;
ALTER TABLE messages DROP COLUMN IF EXISTS sender_user_id;

ALTER TABLE conversations
    DROP CONSTRAINT IF EXISTS conversations_human_assignment_check;
ALTER TABLE conversations
    DROP COLUMN IF EXISTS handling_revision,
    DROP COLUMN IF EXISTS assigned_user_id,
    DROP COLUMN IF EXISTS handling_mode;
