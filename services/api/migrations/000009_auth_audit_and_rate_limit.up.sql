CREATE TABLE security_audit_events (
    id bigserial PRIMARY KEY,
    event_type varchar(120) NOT NULL,
    outcome varchar(20) NOT NULL CHECK (outcome IN ('success', 'failure', 'denied')),
    actor_user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    actor_auth_subject uuid,
    organization_id uuid REFERENCES organizations(id) ON DELETE SET NULL,
    subject_hash char(64),
    ip_hash char(64),
    request_id varchar(128),
    trace_id varchar(64),
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX security_audit_events_type_created_idx
    ON security_audit_events (event_type, created_at DESC);
CREATE INDEX security_audit_events_actor_created_idx
    ON security_audit_events (actor_user_id, created_at DESC);

CREATE FUNCTION reject_security_audit_mutation() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'security audit events are append-only';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER security_audit_events_append_only
BEFORE UPDATE OR DELETE ON security_audit_events
FOR EACH ROW EXECUTE FUNCTION reject_security_audit_mutation();

CREATE TABLE auth_rate_limit_buckets (
    key_hash bytea PRIMARY KEY,
    window_started_at timestamptz NOT NULL,
    request_count integer NOT NULL CHECK (request_count > 0),
    expires_at timestamptz NOT NULL
);
CREATE INDEX auth_rate_limit_buckets_expiry_idx ON auth_rate_limit_buckets (expires_at);
