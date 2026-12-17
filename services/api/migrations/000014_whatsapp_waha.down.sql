DROP INDEX IF EXISTS message_outbox_processing_lease_idx;

ALTER TABLE message_outbox
    DROP COLUMN IF EXISTS fencing_generation,
    DROP COLUMN IF EXISTS lease_expires_at,
    DROP COLUMN IF EXISTS lease_owner;

DROP TABLE IF EXISTS whatsapp_inbound_jobs;

DELETE FROM channels AS channel
WHERE channel.key = 'whatsapp'
  AND NOT EXISTS (SELECT 1 FROM contacts WHERE contacts.channel_id = channel.id)
  AND NOT EXISTS (SELECT 1 FROM conversations WHERE conversations.channel_id = channel.id);
