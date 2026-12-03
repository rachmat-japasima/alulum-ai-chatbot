DROP INDEX IF EXISTS agent_runs_conversation_idempotency_uidx;

ALTER TABLE agent_runs
    DROP CONSTRAINT IF EXISTS agent_runs_retry_not_self,
    DROP CONSTRAINT IF EXISTS agent_runs_request_fingerprint_format,
    DROP CONSTRAINT IF EXISTS agent_runs_idempotency_key_format,
    DROP CONSTRAINT IF EXISTS agent_runs_idempotency_pair,
    DROP COLUMN IF EXISTS retry_of_run_id,
    DROP COLUMN IF EXISTS request_fingerprint,
    DROP COLUMN IF EXISTS idempotency_key;
