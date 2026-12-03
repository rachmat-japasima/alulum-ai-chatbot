ALTER TABLE agent_runs
    ADD COLUMN idempotency_key varchar(128),
    ADD COLUMN request_fingerprint char(64),
    ADD COLUMN retry_of_run_id uuid REFERENCES agent_runs(id) ON DELETE SET NULL;

ALTER TABLE agent_runs
    ADD CONSTRAINT agent_runs_idempotency_pair CHECK (
        (idempotency_key IS NULL AND request_fingerprint IS NULL)
        OR (idempotency_key IS NOT NULL AND request_fingerprint IS NOT NULL)
    ),
    ADD CONSTRAINT agent_runs_idempotency_key_format CHECK (
        idempotency_key IS NULL OR idempotency_key ~ '^[A-Za-z0-9._:-]{1,128}$'
    ),
    ADD CONSTRAINT agent_runs_request_fingerprint_format CHECK (
        request_fingerprint IS NULL OR request_fingerprint ~ '^[0-9a-f]{64}$'
    ),
    ADD CONSTRAINT agent_runs_retry_not_self CHECK (
        retry_of_run_id IS NULL OR retry_of_run_id <> id
    );

CREATE UNIQUE INDEX agent_runs_conversation_idempotency_uidx
    ON agent_runs (conversation_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;
