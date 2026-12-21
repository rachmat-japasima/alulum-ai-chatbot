-- Gate 3A: embedding profiles, vectors, and the PostgreSQL embedding job queue.
-- This migration only prepares dark storage. No profile becomes active.

DO $$
DECLARE
    vector_version text;
    major integer;
    minor integer;
BEGIN
    SELECT extversion INTO vector_version
    FROM pg_extension
    WHERE extname = 'vector';
    IF vector_version IS NULL THEN
        RAISE EXCEPTION 'Gate 3A requires the pgvector extension';
    END IF;
    major := split_part(vector_version, '.', 1)::integer;
    minor := split_part(vector_version, '.', 2)::integer;
    IF major = 0 AND minor < 5 THEN
        RAISE EXCEPTION 'Gate 3A requires pgvector 0.5 or newer for HNSW (found %)', vector_version;
    END IF;

    IF EXISTS (
        SELECT 1
        FROM embedding_configs
        WHERE dimension IS NULL OR dimension <> 1024
    ) THEN
        RAISE EXCEPTION 'Gate 3A requires every existing embedding_configs row to use dimension 1024';
    END IF;

    IF EXISTS (
        SELECT 1
        FROM embedding_configs
        WHERE (id = '11111111-1111-4111-8111-111111111111' AND (provider <> 'voyage' OR model <> 'voyage-4-lite' OR dimension <> 1024))
           OR (id = '22222222-2222-4222-8222-222222222222' AND (provider <> 'neuralwatt' OR model <> 'qwen3-embedding-8b' OR dimension <> 1024))
           OR (id = '33333333-3333-4333-8333-333333333333' AND (provider <> 'voyage' OR model <> 'voyage-4' OR dimension <> 1024))
    ) THEN
        RAISE EXCEPTION 'Gate 3A profile UUID conflicts with an existing embedding_configs row';
    END IF;

    IF EXISTS (
        SELECT 1
        FROM embedding_configs
        WHERE id IN (
                '11111111-1111-4111-8111-111111111111',
                '22222222-2222-4222-8222-222222222222',
                '33333333-3333-4333-8333-333333333333'
            )
           OR (provider = 'voyage' AND model = 'voyage-4-lite')
           OR (provider = 'neuralwatt' AND model = 'qwen3-embedding-8b')
           OR (provider = 'voyage' AND model = 'voyage-4')
    ) THEN
        RAISE EXCEPTION 'Gate 3A embedding profile already exists; remove or migrate the existing seeded profile before applying this migration';
    END IF;
END;
$$;

ALTER TABLE embedding_configs
    ALTER COLUMN dimension SET NOT NULL,
    ADD CONSTRAINT embedding_configs_dimension_1024 CHECK (dimension = 1024),
    ADD COLUMN role varchar(20) NOT NULL DEFAULT 'evaluation'
        CHECK (role IN ('primary', 'fallback', 'evaluation')),
    ADD COLUMN adapter_version varchar(40) NOT NULL DEFAULT '1',
    ADD COLUMN settings jsonb NOT NULL DEFAULT '{}'::jsonb;

CREATE UNIQUE INDEX embedding_configs_active_primary_uidx
    ON embedding_configs (role)
    WHERE status = 'active' AND role = 'primary';
CREATE UNIQUE INDEX embedding_configs_active_fallback_uidx
    ON embedding_configs (role)
    WHERE status = 'active' AND role = 'fallback';

INSERT INTO embedding_configs
    (id, provider, model, dimension, status, role, adapter_version, settings)
VALUES
    ('11111111-1111-4111-8111-111111111111', 'voyage', 'voyage-4-lite', 1024, 'candidate', 'primary', '1', '{}'::jsonb),
    ('22222222-2222-4222-8222-222222222222', 'neuralwatt', 'qwen3-embedding-8b', 1024, 'candidate', 'fallback', '1', '{}'::jsonb),
    ('33333333-3333-4333-8333-333333333333', 'voyage', 'voyage-4', 1024, 'candidate', 'evaluation', '1', '{}'::jsonb);

CREATE TABLE knowledge_chunk_embeddings (
    chunk_id uuid NOT NULL REFERENCES knowledge_chunks(id) ON DELETE CASCADE,
    embedding_config_id uuid NOT NULL REFERENCES embedding_configs(id) ON DELETE RESTRICT,
    embedding vector(1024) NOT NULL,
    content_sha256 char(64) NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (chunk_id, embedding_config_id)
);
CREATE INDEX knowledge_chunk_embeddings_config_idx
    ON knowledge_chunk_embeddings (embedding_config_id);

-- One profile-scoped partial HNSW index per seeded profile. Future profiles
-- require their own migration and index; vectors from profiles never share an
-- index space.
CREATE INDEX knowledge_chunk_emb_11111111111141118111111111111111_hnsw
    ON knowledge_chunk_embeddings USING hnsw (embedding vector_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_config_id = '11111111-1111-4111-8111-111111111111';
CREATE INDEX knowledge_chunk_emb_22222222222242228222222222222222_hnsw
    ON knowledge_chunk_embeddings USING hnsw (embedding vector_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_config_id = '22222222-2222-4222-8222-222222222222';
CREATE INDEX knowledge_chunk_emb_33333333333343338333333333333333_hnsw
    ON knowledge_chunk_embeddings USING hnsw (embedding vector_cosine_ops)
    WITH (m = 16, ef_construction = 64)
    WHERE embedding_config_id = '33333333-3333-4333-8333-333333333333';

CREATE TABLE knowledge_embedding_jobs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    chunk_id uuid NOT NULL REFERENCES knowledge_chunks(id) ON DELETE CASCADE,
    embedding_config_id uuid NOT NULL REFERENCES embedding_configs(id) ON DELETE RESTRICT,
    content_sha256 char(64) NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    state varchar(20) NOT NULL DEFAULT 'queued'
        CHECK (state IN ('queued', 'leased', 'succeeded', 'failed', 'cancelled')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 5),
    max_attempts integer NOT NULL DEFAULT 5 CHECK (max_attempts BETWEEN 1 AND 5),
    available_at timestamptz NOT NULL DEFAULT now(),
    lease_owner varchar(128),
    lease_expires_at timestamptz,
    fencing_generation bigint NOT NULL DEFAULT 1 CHECK (fencing_generation > 0),
    last_error_code varchar(80),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    CHECK (attempts <= max_attempts),
    CHECK (
        (state = 'leased' AND lease_owner IS NOT NULL AND lease_expires_at IS NOT NULL)
        OR (state <> 'leased' AND lease_owner IS NULL AND lease_expires_at IS NULL)
    )
);
CREATE UNIQUE INDEX knowledge_embedding_jobs_active_uidx
    ON knowledge_embedding_jobs (chunk_id, embedding_config_id)
    WHERE state IN ('queued', 'leased');
CREATE INDEX knowledge_embedding_jobs_claim_idx
    ON knowledge_embedding_jobs (state, available_at, id);
CREATE INDEX knowledge_embedding_jobs_config_state_idx
    ON knowledge_embedding_jobs (embedding_config_id, state, chunk_id);
CREATE TRIGGER knowledge_embedding_jobs_set_updated_at
    BEFORE UPDATE ON knowledge_embedding_jobs
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE FUNCTION prevent_embedding_config_identity_mutation() RETURNS trigger AS $$
BEGIN
    IF (NEW.provider IS DISTINCT FROM OLD.provider
        OR NEW.model IS DISTINCT FROM OLD.model
        OR NEW.dimension IS DISTINCT FROM OLD.dimension
        OR NEW.adapter_version IS DISTINCT FROM OLD.adapter_version)
       AND (
           EXISTS (SELECT 1 FROM knowledge_chunk_embeddings WHERE embedding_config_id = OLD.id)
           OR EXISTS (SELECT 1 FROM knowledge_embedding_jobs WHERE embedding_config_id = OLD.id)
       ) THEN
        RAISE EXCEPTION 'embedding profile identity is immutable once jobs or vectors exist';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER embedding_configs_identity_immutable
    BEFORE UPDATE ON embedding_configs
    FOR EACH ROW EXECUTE FUNCTION prevent_embedding_config_identity_mutation();
