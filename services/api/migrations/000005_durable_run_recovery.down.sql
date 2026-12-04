DROP TABLE IF EXISTS agent_run_recovery_log;

ALTER TABLE agent_run_events
    DROP COLUMN IF EXISTS fencing_generation;

DROP TRIGGER IF EXISTS agent_runs_terminal_immutable ON agent_runs;
DROP FUNCTION IF EXISTS prevent_agent_run_terminal_transition();
DROP INDEX IF EXISTS agent_runs_active_lease_idx;

ALTER TABLE agent_runs
    DROP CONSTRAINT IF EXISTS agent_runs_terminal_lease_clear,
    DROP COLUMN IF EXISTS recovery_attempts,
    DROP COLUMN IF EXISTS recovery_state,
    DROP COLUMN IF EXISTS runtime_deadline_at,
    DROP COLUMN IF EXISTS fencing_generation,
    DROP COLUMN IF EXISTS heartbeat_at,
    DROP COLUMN IF EXISTS lease_expires_at,
    DROP COLUMN IF EXISTS lease_owner,
    DROP COLUMN IF EXISTS dispatch_state;
