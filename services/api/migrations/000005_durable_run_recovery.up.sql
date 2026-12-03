ALTER TABLE agent_runs
    ADD COLUMN dispatch_state varchar(20) NOT NULL DEFAULT 'prepared'
        CHECK (dispatch_state IN ('prepared', 'dispatched', 'accepted', 'closing', 'closed')),
    ADD COLUMN lease_owner varchar(128),
    ADD COLUMN lease_expires_at timestamptz,
    ADD COLUMN heartbeat_at timestamptz,
    ADD COLUMN fencing_generation bigint NOT NULL DEFAULT 1
        CHECK (fencing_generation > 0),
    ADD COLUMN runtime_deadline_at timestamptz,
    ADD COLUMN recovery_state varchar(30) NOT NULL DEFAULT 'normal'
        CHECK (recovery_state IN ('normal', 'lease_expired', 'reclaiming', 'awaiting_runtime', 'manual')),
    ADD COLUMN recovery_attempts integer NOT NULL DEFAULT 0
        CHECK (recovery_attempts >= 0);

UPDATE agent_runs
SET dispatch_state = 'closed'
WHERE status IN ('completed', 'failed', 'cancelled', 'timed_out');

UPDATE agent_runs
SET recovery_state = 'manual'
WHERE status IN ('queued', 'running');

ALTER TABLE agent_runs
    ADD CONSTRAINT agent_runs_terminal_lease_clear CHECK (
        status IN ('queued', 'running')
        OR (lease_owner IS NULL AND lease_expires_at IS NULL AND heartbeat_at IS NULL)
    );

CREATE INDEX agent_runs_active_lease_idx
    ON agent_runs (lease_expires_at, id)
    WHERE status IN ('queued', 'running');

CREATE FUNCTION prevent_agent_run_terminal_transition() RETURNS trigger AS $$
BEGIN
    IF OLD.status IN ('completed', 'failed', 'cancelled', 'timed_out')
       AND NEW.status IS DISTINCT FROM OLD.status THEN
        RAISE EXCEPTION 'terminal agent run cannot transition';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER agent_runs_terminal_immutable
BEFORE UPDATE ON agent_runs
FOR EACH ROW EXECUTE FUNCTION prevent_agent_run_terminal_transition();

ALTER TABLE agent_run_events
    ADD COLUMN fencing_generation bigint NOT NULL DEFAULT 1
        CHECK (fencing_generation > 0);

CREATE TABLE agent_run_recovery_log (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id uuid NOT NULL REFERENCES agent_runs(id) ON DELETE CASCADE,
    fencing_generation bigint NOT NULL CHECK (fencing_generation > 0),
    worker_id varchar(128) NOT NULL,
    action varchar(40) NOT NULL CHECK (action IN (
        'claim', 'status_query', 'cancel_requested', 'terminal_import',
        'manual_review', 'lease_lost'
    )),
    observed_state varchar(40),
    outcome varchar(80) NOT NULL,
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (run_id, fencing_generation, action, outcome)
);

CREATE INDEX agent_run_recovery_log_created_idx
    ON agent_run_recovery_log (created_at DESC, id DESC);
