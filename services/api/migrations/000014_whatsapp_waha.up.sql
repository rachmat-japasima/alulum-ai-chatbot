INSERT INTO channels (key, type, provider, status)
VALUES ('whatsapp', 'whatsapp', 'waha', 'active')
ON CONFLICT (key) DO NOTHING;

CREATE TABLE whatsapp_inbound_jobs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    webhook_event_id uuid NOT NULL UNIQUE REFERENCES webhook_events(id) ON DELETE CASCADE,
    message_id uuid NOT NULL UNIQUE REFERENCES messages(id) ON DELETE CASCADE,
    conversation_id uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    agent_run_id uuid REFERENCES agent_runs(id) ON DELETE SET NULL,
    status varchar(30) NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued', 'leased', 'succeeded', 'failed', 'dead_lettered')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts integer NOT NULL DEFAULT 5 CHECK (max_attempts > 0),
    available_at timestamptz NOT NULL DEFAULT now(),
    lease_owner varchar(128),
    lease_expires_at timestamptz,
    fencing_generation bigint NOT NULL DEFAULT 1 CHECK (fencing_generation > 0),
    last_error_code varchar(80),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX whatsapp_inbound_jobs_claim_idx
    ON whatsapp_inbound_jobs (status, available_at, conversation_id, created_at, id);
CREATE INDEX whatsapp_inbound_jobs_conversation_idx
    ON whatsapp_inbound_jobs (conversation_id, status, created_at, id);
CREATE INDEX whatsapp_inbound_jobs_lease_idx
    ON whatsapp_inbound_jobs (lease_expires_at, id)
    WHERE status = 'leased';
CREATE TRIGGER whatsapp_inbound_jobs_set_updated_at
    BEFORE UPDATE ON whatsapp_inbound_jobs
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

ALTER TABLE message_outbox
    ADD COLUMN lease_owner varchar(128),
    ADD COLUMN lease_expires_at timestamptz,
    ADD COLUMN fencing_generation bigint NOT NULL DEFAULT 1
        CHECK (fencing_generation > 0);
CREATE INDEX message_outbox_processing_lease_idx
    ON message_outbox (lease_expires_at, id)
    WHERE status = 'processing';
