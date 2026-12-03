-- Removing ownership makes application-owned web conversations unusable and
-- removes their messages and executions, so they are deleted before rollback.
DELETE FROM conversations WHERE owner_user_id IS NOT NULL;

DROP INDEX IF EXISTS agent_runs_one_active_per_conversation_uidx;
ALTER TABLE agent_runs DROP COLUMN IF EXISTS failure_code;

DROP INDEX IF EXISTS messages_agent_run_output_uidx;
ALTER TABLE messages DROP COLUMN IF EXISTS agent_run_id;

DELETE FROM channels
WHERE key = 'web'
  AND NOT EXISTS (SELECT 1 FROM conversations WHERE channel_id = channels.id);

ALTER TABLE conversations DROP CONSTRAINT IF EXISTS conversations_actor_required;
ALTER TABLE conversations
    ALTER COLUMN contact_id SET NOT NULL,
    DROP COLUMN IF EXISTS title,
    DROP COLUMN IF EXISTS owner_user_id;

DROP INDEX IF EXISTS conversations_owner_unit_last_message_idx;
