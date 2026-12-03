ALTER TABLE agent_runs
    ADD COLUMN tool_policy jsonb NOT NULL DEFAULT '{}'::jsonb;
