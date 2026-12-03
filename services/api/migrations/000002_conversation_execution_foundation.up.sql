ALTER TABLE conversations
    ADD COLUMN owner_user_id uuid REFERENCES users(id) ON DELETE RESTRICT,
    ADD COLUMN title varchar(200) NOT NULL DEFAULT '',
    ALTER COLUMN contact_id DROP NOT NULL;

ALTER TABLE conversations
    ADD CONSTRAINT conversations_actor_required
    CHECK (owner_user_id IS NOT NULL OR contact_id IS NOT NULL);

CREATE INDEX conversations_owner_unit_last_message_idx
    ON conversations (owner_user_id, education_unit_id, last_message_at DESC NULLS LAST);

INSERT INTO channels (key, type, provider, status)
VALUES ('web', 'web', 'alulum', 'active')
ON CONFLICT (key) DO NOTHING;

ALTER TABLE messages
    ADD COLUMN agent_run_id uuid REFERENCES agent_runs(id) ON DELETE SET NULL;

CREATE UNIQUE INDEX messages_agent_run_output_uidx
    ON messages (agent_run_id)
    WHERE agent_run_id IS NOT NULL AND direction = 'outbound';

ALTER TABLE agent_runs
    ADD COLUMN failure_code varchar(80);

CREATE UNIQUE INDEX agent_runs_one_active_per_conversation_uidx
    ON agent_runs (conversation_id)
    WHERE status IN ('queued', 'running');
