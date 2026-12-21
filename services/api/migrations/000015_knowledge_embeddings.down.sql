DROP TRIGGER IF EXISTS embedding_configs_identity_immutable ON embedding_configs;
DROP FUNCTION IF EXISTS prevent_embedding_config_identity_mutation();

DROP TABLE IF EXISTS knowledge_embedding_jobs;
DROP TABLE IF EXISTS knowledge_chunk_embeddings;

DELETE FROM embedding_configs
WHERE id IN (
    '11111111-1111-4111-8111-111111111111',
    '22222222-2222-4222-8222-222222222222',
    '33333333-3333-4333-8333-333333333333'
);

DROP INDEX IF EXISTS embedding_configs_active_fallback_uidx;
DROP INDEX IF EXISTS embedding_configs_active_primary_uidx;

ALTER TABLE embedding_configs
    DROP COLUMN IF EXISTS settings,
    DROP COLUMN IF EXISTS adapter_version,
    DROP COLUMN IF EXISTS role,
    DROP CONSTRAINT IF EXISTS embedding_configs_dimension_1024,
    ALTER COLUMN dimension DROP NOT NULL;
