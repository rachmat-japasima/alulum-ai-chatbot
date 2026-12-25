ALTER TABLE conversations
    ADD COLUMN handling_mode varchar(20) NOT NULL DEFAULT 'ai'
        CHECK (handling_mode IN ('ai', 'human')),
    ADD COLUMN assigned_user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN handling_revision bigint NOT NULL DEFAULT 1 CHECK (handling_revision > 0);

ALTER TABLE conversations
    ADD CONSTRAINT conversations_human_assignment_check
        CHECK (handling_mode = 'human' OR assigned_user_id IS NULL);

ALTER TABLE messages
    ADD COLUMN sender_user_id uuid REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE messages
    ADD CONSTRAINT messages_admin_sender_user_check
        CHECK (sender_type <> 'admin' OR sender_user_id IS NOT NULL) NOT VALID;

ALTER TABLE agent_runs
    ADD COLUMN handling_revision bigint NOT NULL DEFAULT 1 CHECK (handling_revision > 0);

ALTER TABLE whatsapp_inbound_jobs
    DROP CONSTRAINT whatsapp_inbound_jobs_status_check;
ALTER TABLE whatsapp_inbound_jobs
    ADD CONSTRAINT whatsapp_inbound_jobs_status_check
        CHECK (status IN ('queued', 'leased', 'succeeded', 'failed', 'dead_lettered', 'skipped', 'cancelled')),
    ADD COLUMN skip_reason varchar(80);

ALTER TABLE message_outbox
    DROP CONSTRAINT message_outbox_status_check;
ALTER TABLE message_outbox
    ADD CONSTRAINT message_outbox_status_check
        CHECK (status IN ('pending', 'processing', 'sent', 'failed', 'dead_lettered', 'cancelled'));

ALTER TABLE conversation_events
    ADD COLUMN actor_user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN idempotency_key varchar(128),
    ADD COLUMN request_fingerprint char(64);

ALTER TABLE conversation_events
    ADD CONSTRAINT conversation_events_idempotency_pair CHECK (
        (idempotency_key IS NULL AND request_fingerprint IS NULL)
        OR (idempotency_key IS NOT NULL AND request_fingerprint IS NOT NULL)
    ),
    ADD CONSTRAINT conversation_events_idempotency_key_format CHECK (
        idempotency_key IS NULL OR idempotency_key ~ '^[A-Za-z0-9._:-]{1,128}$'
    ),
    ADD CONSTRAINT conversation_events_request_fingerprint_format CHECK (
        request_fingerprint IS NULL OR request_fingerprint ~ '^[0-9a-f]{64}$'
    );

CREATE UNIQUE INDEX conversation_events_idempotency_uidx
    ON conversation_events (conversation_id, event_type, actor_user_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

ALTER TABLE security_audit_events
    ADD COLUMN resource_type varchar(80),
    ADD COLUMN resource_id varchar(255),
    ADD COLUMN education_unit_id uuid REFERENCES education_units(id) ON DELETE SET NULL,
    ADD COLUMN failure_code varchar(80);

ALTER TABLE user_role_assignments
    ADD COLUMN revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0);

CREATE TABLE admin_idempotency_records (
    actor_user_id uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    operation varchar(80) NOT NULL,
    scope_key varchar(255) NOT NULL,
    idempotency_key varchar(128) NOT NULL
        CHECK (idempotency_key ~ '^[A-Za-z0-9._-]{1,128}$'),
    request_fingerprint char(64) NOT NULL
        CHECK (request_fingerprint ~ '^[0-9a-f]{64}$'),
    response_status smallint NOT NULL,
    response_body jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (actor_user_id, operation, scope_key, idempotency_key)
);

CREATE INDEX conversations_admin_scope_idx
    ON conversations (education_unit_id, last_message_at DESC NULLS LAST, id);
CREATE INDEX conversations_unresolved_idx
    ON conversations (last_message_at DESC NULLS LAST, id)
    WHERE education_unit_id IS NULL;
CREATE INDEX conversations_assignee_idx
    ON conversations (assigned_user_id, handling_mode, last_message_at DESC NULLS LAST)
    WHERE assigned_user_id IS NOT NULL;
CREATE INDEX agent_runs_status_created_idx ON agent_runs (status, created_at);
CREATE INDEX whatsapp_inbound_jobs_created_idx ON whatsapp_inbound_jobs (created_at DESC, id);
CREATE INDEX message_outbox_created_idx ON message_outbox (created_at DESC, id);
CREATE INDEX security_audit_events_created_idx ON security_audit_events (created_at DESC, id DESC);
CREATE INDEX security_audit_events_unit_created_idx ON security_audit_events (education_unit_id, created_at DESC, id DESC);
CREATE INDEX security_audit_events_resource_created_idx ON security_audit_events (resource_type, resource_id, created_at DESC);

INSERT INTO permissions (key, resource, action, description)
VALUES
    ('conversations.admin_read', 'conversations', 'admin_read', 'Read conversations across authorized units'),
    ('conversations.takeover', 'conversations', 'takeover', 'Take over a conversation for human handling'),
    ('conversations.reassign', 'conversations', 'reassign', 'Reassign a human-handled conversation'),
    ('conversations.return_to_ai', 'conversations', 'return_to_ai', 'Return a conversation to AI handling'),
    ('conversations.admin_reply', 'conversations', 'admin_reply', 'Reply to a conversation as staff'),
    ('conversations.assign_unit', 'conversations', 'assign_unit', 'Assign an unresolved conversation to an education unit')
ON CONFLICT (key) DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT roles.id, permissions.id
FROM roles
JOIN permissions ON permissions.key IN (
    'conversations.admin_read',
    'conversations.takeover',
    'conversations.reassign',
    'conversations.return_to_ai',
    'conversations.admin_reply',
    'conversations.assign_unit'
)
WHERE roles.key IN ('super_admin', 'administrator')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT roles.id, permissions.id
FROM roles
JOIN permissions ON permissions.key IN (
    'conversations.admin_read',
    'conversations.takeover',
    'conversations.reassign',
    'conversations.return_to_ai',
    'conversations.admin_reply'
)
WHERE roles.key = 'authorized_staff'
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT roles.id, permissions.id
FROM roles
JOIN permissions ON permissions.key = 'audit.read'
WHERE roles.key = 'administrator'
ON CONFLICT DO NOTHING;
