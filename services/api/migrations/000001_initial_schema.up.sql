CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS vector;

CREATE FUNCTION set_updated_at() RETURNS trigger AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email varchar(320) NOT NULL,
    display_name varchar(160) NOT NULL,
    status varchar(20) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);
CREATE UNIQUE INDEX users_email_lower_uidx ON users (lower(email)) WHERE deleted_at IS NULL;
CREATE TRIGGER users_set_updated_at BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE roles (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    key varchar(100) NOT NULL UNIQUE,
    name varchar(160) NOT NULL,
    description text NOT NULL DEFAULT '',
    is_system boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER roles_set_updated_at BEFORE UPDATE ON roles FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE permissions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    key varchar(120) NOT NULL UNIQUE,
    resource varchar(80) NOT NULL,
    action varchar(60) NOT NULL,
    description text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX permissions_resource_action_uidx ON permissions (resource, action);

CREATE TABLE role_permissions (
    role_id uuid NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    permission_id uuid NOT NULL REFERENCES permissions(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (role_id, permission_id)
);

CREATE TABLE education_units (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code varchar(50) NOT NULL UNIQUE,
    name varchar(160) NOT NULL,
    slug varchar(160) NOT NULL UNIQUE,
    status varchar(20) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    settings jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);
CREATE TRIGGER education_units_set_updated_at BEFORE UPDATE ON education_units FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE departments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code varchar(50) NOT NULL UNIQUE,
    name varchar(160) NOT NULL,
    description text NOT NULL DEFAULT '',
    status varchar(20) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);
CREATE TRIGGER departments_set_updated_at BEFORE UPDATE ON departments FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE education_unit_departments (
    education_unit_id uuid NOT NULL REFERENCES education_units(id) ON DELETE CASCADE,
    department_id uuid NOT NULL REFERENCES departments(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (education_unit_id, department_id)
);

CREATE TABLE user_role_assignments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role_id uuid NOT NULL REFERENCES roles(id) ON DELETE RESTRICT,
    scope_type varchar(30) NOT NULL CHECK (scope_type IN ('system', 'all_units', 'selected_units', 'unit')),
    status varchar(20) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX user_role_assignments_user_status_idx ON user_role_assignments (user_id, status);
CREATE TRIGGER user_role_assignments_set_updated_at BEFORE UPDATE ON user_role_assignments FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE user_role_assignment_scopes (
    assignment_id uuid NOT NULL REFERENCES user_role_assignments(id) ON DELETE CASCADE,
    education_unit_id uuid NOT NULL REFERENCES education_units(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (assignment_id, education_unit_id)
);

CREATE TABLE agents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    key varchar(100) NOT NULL UNIQUE,
    name varchar(160) NOT NULL,
    status varchar(20) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER agents_set_updated_at BEFORE UPDATE ON agents FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE channels (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    key varchar(80) NOT NULL UNIQUE,
    type varchar(40) NOT NULL CHECK (type IN ('whatsapp', 'web')),
    provider varchar(80) NOT NULL,
    status varchar(20) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive', 'disconnected')),
    config_ref varchar(160),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER channels_set_updated_at BEFORE UPDATE ON channels FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE contacts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    channel_id uuid NOT NULL REFERENCES channels(id) ON DELETE RESTRICT,
    provider_address varchar(320) NOT NULL,
    display_name varchar(160),
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);
CREATE UNIQUE INDEX contacts_channel_address_uidx ON contacts (channel_id, provider_address) WHERE deleted_at IS NULL;
CREATE TRIGGER contacts_set_updated_at BEFORE UPDATE ON contacts FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE conversations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    channel_id uuid NOT NULL REFERENCES channels(id) ON DELETE RESTRICT,
    contact_id uuid NOT NULL REFERENCES contacts(id) ON DELETE RESTRICT,
    status varchar(30) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'closed', 'archived')),
    education_unit_id uuid REFERENCES education_units(id) ON DELETE SET NULL,
    department_id uuid REFERENCES departments(id) ON DELETE SET NULL,
    active_agent_id uuid REFERENCES agents(id) ON DELETE SET NULL,
    last_message_at timestamptz,
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX conversations_last_message_idx ON conversations (last_message_at DESC NULLS LAST);
CREATE INDEX conversations_unit_status_idx ON conversations (education_unit_id, status);
CREATE TRIGGER conversations_set_updated_at BEFORE UPDATE ON conversations FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE messages (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    channel_id uuid NOT NULL REFERENCES channels(id) ON DELETE RESTRICT,
    direction varchar(10) NOT NULL CHECK (direction IN ('inbound', 'outbound', 'internal')),
    sender_type varchar(20) NOT NULL CHECK (sender_type IN ('contact', 'agent', 'admin', 'system')),
    content_type varchar(30) NOT NULL DEFAULT 'text' CHECK (content_type IN ('text', 'image', 'document', 'audio', 'video', 'system')),
    content text NOT NULL DEFAULT '',
    provider_message_id varchar(255),
    status varchar(30) NOT NULL DEFAULT 'received' CHECK (status IN ('received', 'queued', 'processing', 'completed', 'failed', 'sent', 'delivered', 'read')),
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX messages_conversation_created_idx ON messages (conversation_id, created_at, id);
CREATE UNIQUE INDEX messages_channel_provider_uidx ON messages (channel_id, provider_message_id) WHERE provider_message_id IS NOT NULL;
CREATE TRIGGER messages_set_updated_at BEFORE UPDATE ON messages FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE conversation_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    event_type varchar(80) NOT NULL,
    payload jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX conversation_events_conversation_created_idx ON conversation_events (conversation_id, created_at);

CREATE TABLE webhook_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider varchar(80) NOT NULL,
    provider_event_id varchar(255) NOT NULL,
    signature_valid boolean NOT NULL DEFAULT false,
    payload jsonb,
    status varchar(30) NOT NULL DEFAULT 'received' CHECK (status IN ('received', 'processing', 'processed', 'failed', 'ignored')),
    received_at timestamptz NOT NULL DEFAULT now(),
    processed_at timestamptz,
    error_code varchar(80)
);
CREATE UNIQUE INDEX webhook_events_provider_event_uidx ON webhook_events (provider, provider_event_id);

CREATE TABLE message_outbox (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    message_id uuid NOT NULL UNIQUE REFERENCES messages(id) ON DELETE CASCADE,
    idempotency_key varchar(255) NOT NULL UNIQUE,
    payload jsonb NOT NULL,
    status varchar(30) NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'processing', 'sent', 'failed', 'dead_lettered')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    available_at timestamptz NOT NULL DEFAULT now(),
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX message_outbox_dispatch_idx ON message_outbox (status, available_at);
CREATE TRIGGER message_outbox_set_updated_at BEFORE UPDATE ON message_outbox FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE message_deliveries (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    outbox_id uuid NOT NULL REFERENCES message_outbox(id) ON DELETE CASCADE,
    provider_message_id varchar(255),
    status varchar(30) NOT NULL CHECK (status IN ('accepted', 'sent', 'delivered', 'read', 'failed')),
    provider_response jsonb NOT NULL DEFAULT '{}'::jsonb,
    error_code varchar(80),
    attempted_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX message_deliveries_outbox_idx ON message_deliveries (outbox_id, attempted_at DESC);
CREATE TRIGGER message_deliveries_set_updated_at BEFORE UPDATE ON message_deliveries FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE agent_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    external_run_id varchar(255) UNIQUE,
    conversation_id uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    trigger_message_id uuid REFERENCES messages(id) ON DELETE SET NULL,
    agent_key varchar(100) NOT NULL DEFAULT 'customer-service',
    status varchar(30) NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'completed', 'failed', 'cancelled', 'timed_out')),
    request_id varchar(128) NOT NULL UNIQUE,
    trace_id varchar(64) NOT NULL,
    session_id varchar(255),
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    started_at timestamptz,
    completed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX agent_runs_conversation_created_idx ON agent_runs (conversation_id, created_at DESC);
CREATE TRIGGER agent_runs_set_updated_at BEFORE UPDATE ON agent_runs FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE agent_run_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id uuid NOT NULL REFERENCES agent_runs(id) ON DELETE CASCADE,
    sequence integer NOT NULL,
    event_type varchar(80) NOT NULL,
    payload jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (run_id, sequence)
);

CREATE TABLE agent_tool_calls (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id uuid NOT NULL REFERENCES agent_runs(id) ON DELETE CASCADE,
    tool_name varchar(120) NOT NULL,
    status varchar(30) NOT NULL CHECK (status IN ('started', 'completed', 'failed')),
    input_summary jsonb NOT NULL DEFAULT '{}'::jsonb,
    output_summary jsonb NOT NULL DEFAULT '{}'::jsonb,
    error_code varchar(80),
    started_at timestamptz NOT NULL,
    completed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE agent_provider_usage (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id uuid NOT NULL REFERENCES agent_runs(id) ON DELETE CASCADE,
    provider varchar(80) NOT NULL,
    model varchar(120) NOT NULL,
    input_tokens integer CHECK (input_tokens >= 0),
    output_tokens integer CHECK (output_tokens >= 0),
    estimated_cost_usd numeric(14, 8) CHECK (estimated_cost_usd >= 0),
    pricing_version varchar(80),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE knowledge_documents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    title varchar(300) NOT NULL,
    education_unit_id uuid REFERENCES education_units(id) ON DELETE RESTRICT,
    category varchar(100) NOT NULL,
    status varchar(30) NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'processing', 'pending_review', 'approved', 'published', 'rejected', 'archived')),
    created_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    archived_at timestamptz
);
CREATE INDEX knowledge_documents_unit_status_idx ON knowledge_documents (education_unit_id, status);
CREATE TRIGGER knowledge_documents_set_updated_at BEFORE UPDATE ON knowledge_documents FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE knowledge_document_versions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    document_id uuid NOT NULL REFERENCES knowledge_documents(id) ON DELETE CASCADE,
    version_number integer NOT NULL CHECK (version_number > 0),
    status varchar(30) NOT NULL DEFAULT 'uploaded' CHECK (status IN ('uploaded', 'processing', 'pending_review', 'approved', 'published', 'rejected', 'superseded', 'archived', 'failed')),
    source_object_key varchar(500) NOT NULL,
    original_filename varchar(255) NOT NULL,
    mime_type varchar(160) NOT NULL,
    extraction text,
    extraction_metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    embedding_provider varchar(80),
    embedding_model varchar(120),
    embedding_dimension integer CHECK (embedding_dimension > 0),
    reviewed_by uuid REFERENCES users(id) ON DELETE SET NULL,
    approved_at timestamptz,
    published_by uuid REFERENCES users(id) ON DELETE SET NULL,
    published_at timestamptz,
    valid_from date,
    valid_until date,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (document_id, version_number),
    CHECK (valid_until IS NULL OR valid_from IS NULL OR valid_until >= valid_from)
);
CREATE INDEX knowledge_versions_published_idx ON knowledge_document_versions (document_id, status, valid_from, valid_until);
CREATE TRIGGER knowledge_document_versions_set_updated_at BEFORE UPDATE ON knowledge_document_versions FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE knowledge_chunks (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    version_id uuid NOT NULL REFERENCES knowledge_document_versions(id) ON DELETE CASCADE,
    sequence integer NOT NULL CHECK (sequence >= 0),
    content text NOT NULL,
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    embedding vector,
    search_vector tsvector GENERATED ALWAYS AS (to_tsvector('simple', coalesce(content, ''))) STORED,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (version_id, sequence)
);
CREATE INDEX knowledge_chunks_search_idx ON knowledge_chunks USING gin (search_vector);
COMMENT ON COLUMN knowledge_chunks.embedding IS 'Dimension intentionally unset until ADR-009 selects an embedding model. Add a dimension-specific index with the model re-index strategy.';

CREATE TABLE knowledge_tables (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    version_id uuid NOT NULL REFERENCES knowledge_document_versions(id) ON DELETE CASCADE,
    name varchar(160) NOT NULL,
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE knowledge_table_columns (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    table_id uuid NOT NULL REFERENCES knowledge_tables(id) ON DELETE CASCADE,
    name varchar(160) NOT NULL,
    data_type varchar(40) NOT NULL CHECK (data_type IN ('string', 'number', 'integer', 'boolean', 'date', 'datetime')),
    ordinal integer NOT NULL CHECK (ordinal >= 0),
    UNIQUE (table_id, name),
    UNIQUE (table_id, ordinal)
);

CREATE TABLE knowledge_table_rows (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    table_id uuid NOT NULL REFERENCES knowledge_tables(id) ON DELETE CASCADE,
    ordinal integer NOT NULL CHECK (ordinal >= 0),
    values jsonb NOT NULL DEFAULT '{}'::jsonb,
    UNIQUE (table_id, ordinal)
);

CREATE TABLE knowledge_reviews (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    version_id uuid NOT NULL REFERENCES knowledge_document_versions(id) ON DELETE CASCADE,
    reviewer_id uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    decision varchar(30) NOT NULL CHECK (decision IN ('approved', 'rejected', 'changes_requested')),
    notes text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE knowledge_sources (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    chunk_id uuid REFERENCES knowledge_chunks(id) ON DELETE CASCADE,
    document_title varchar(300) NOT NULL,
    reference varchar(500) NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ai_provider_configs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider varchar(80) NOT NULL UNIQUE,
    credential_ref varchar(255) NOT NULL,
    status varchar(20) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER ai_provider_configs_set_updated_at BEFORE UPDATE ON ai_provider_configs FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE ai_model_configs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_config_id uuid NOT NULL REFERENCES ai_provider_configs(id) ON DELETE CASCADE,
    model varchar(120) NOT NULL,
    purpose varchar(40) NOT NULL CHECK (purpose IN ('chat', 'embedding', 'ocr', 'vision')),
    status varchar(20) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    settings jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (provider_config_id, model, purpose)
);
CREATE TRIGGER ai_model_configs_set_updated_at BEFORE UPDATE ON ai_model_configs FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE embedding_configs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider varchar(80) NOT NULL,
    model varchar(120) NOT NULL,
    dimension integer CHECK (dimension > 0),
    status varchar(20) NOT NULL DEFAULT 'candidate' CHECK (status IN ('candidate', 'active', 'retired')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (provider, model, dimension)
);
CREATE TRIGGER embedding_configs_set_updated_at BEFORE UPDATE ON embedding_configs FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE bot_settings (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    education_unit_id uuid REFERENCES education_units(id) ON DELETE CASCADE,
    key varchar(120) NOT NULL,
    value jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (education_unit_id, key)
);
CREATE TRIGGER bot_settings_set_updated_at BEFORE UPDATE ON bot_settings FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE unit_fallback_contacts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    education_unit_id uuid NOT NULL REFERENCES education_units(id) ON DELETE CASCADE,
    department_id uuid REFERENCES departments(id) ON DELETE SET NULL,
    label varchar(160) NOT NULL,
    phone varchar(40),
    email varchar(320),
    url varchar(1000),
    priority integer NOT NULL DEFAULT 0,
    status varchar(20) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (phone IS NOT NULL OR email IS NOT NULL OR url IS NOT NULL)
);
CREATE INDEX unit_fallback_contacts_lookup_idx ON unit_fallback_contacts (education_unit_id, department_id, status, priority);
CREATE TRIGGER unit_fallback_contacts_set_updated_at BEFORE UPDATE ON unit_fallback_contacts FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE audit_logs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    actor_user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    action varchar(120) NOT NULL,
    resource_type varchar(100) NOT NULL,
    resource_id varchar(255),
    education_unit_id uuid REFERENCES education_units(id) ON DELETE SET NULL,
    request_id varchar(128),
    trace_id varchar(64),
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_logs_resource_idx ON audit_logs (resource_type, resource_id, created_at DESC);
CREATE INDEX audit_logs_actor_created_idx ON audit_logs (actor_user_id, created_at DESC);
CREATE INDEX audit_logs_unit_created_idx ON audit_logs (education_unit_id, created_at DESC);
