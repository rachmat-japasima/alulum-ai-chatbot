DO $$
DECLARE
    duplicate_published_count integer;
    published_without_time_count integer;
    legacy_uploaded_count integer;
    null_unit_document_count integer;
BEGIN
    SELECT count(*)
    INTO duplicate_published_count
    FROM (
        SELECT document_id
        FROM knowledge_document_versions
        WHERE status = 'published'
        GROUP BY document_id
        HAVING count(*) > 1
    ) AS duplicates;
    IF duplicate_published_count > 0 THEN
        RAISE EXCEPTION 'knowledge intake migration blocked: % documents have multiple published versions', duplicate_published_count;
    END IF;

    SELECT count(*)
    INTO published_without_time_count
    FROM knowledge_document_versions
    WHERE status = 'published' AND published_at IS NULL;
    IF published_without_time_count > 0 THEN
        RAISE EXCEPTION 'knowledge intake migration blocked: % published versions have no published_at', published_without_time_count;
    END IF;

    SELECT count(*)
    INTO legacy_uploaded_count
    FROM knowledge_document_versions
    WHERE status = 'uploaded';

    SELECT count(*)
    INTO null_unit_document_count
    FROM knowledge_documents
    WHERE education_unit_id IS NULL;

    RAISE NOTICE 'knowledge intake preflight: legacy_uploaded_versions=%', legacy_uploaded_count;
    RAISE NOTICE 'knowledge intake preflight: null_unit_documents_excluded_from_v1_collections=%', null_unit_document_count;
END;
$$;

ALTER TABLE knowledge_documents
    DROP CONSTRAINT knowledge_documents_status_check,
    ADD CONSTRAINT knowledge_documents_status_check CHECK (
        status IN ('draft', 'processing', 'pending_review', 'approved', 'published', 'rejected', 'failed', 'archived')
    ),
    ADD COLUMN revision integer NOT NULL DEFAULT 1 CHECK (revision > 0),
    ADD COLUMN archived_by uuid REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN archive_reason varchar(500);

ALTER TABLE knowledge_document_versions
    ADD COLUMN created_by uuid REFERENCES users(id) ON DELETE RESTRICT,
    ADD COLUMN revision integer NOT NULL DEFAULT 1 CHECK (revision > 0),
    ADD COLUMN size_bytes bigint CHECK (size_bytes >= 0),
    ADD COLUMN language varchar(16) NOT NULL DEFAULT 'id',
    ADD COLUMN academic_year varchar(16),
    ADD COLUMN extraction_char_count integer CHECK (extraction_char_count >= 0),
    ADD COLUMN extraction_byte_count integer CHECK (extraction_byte_count >= 0),
    ADD COLUMN failure_code varchar(80),
    ADD COLUMN extracted_at timestamptz,
    ADD COLUMN superseded_at timestamptz,
    ADD COLUMN archived_at timestamptz,
    ADD COLUMN previous_extraction_sha256 char(64),
    ADD COLUMN latest_extraction_transition_reason varchar(500);

UPDATE knowledge_document_versions AS versions
SET created_by = documents.created_by
FROM knowledge_documents AS documents
WHERE documents.id = versions.document_id
  AND versions.created_by IS NULL;

DO $$
DECLARE
    missing_uploader_count integer;
BEGIN
    SELECT count(*)
    INTO missing_uploader_count
    FROM knowledge_document_versions
    WHERE created_by IS NULL;
    IF missing_uploader_count > 0 THEN
        RAISE EXCEPTION 'knowledge intake migration blocked: % versions could not be backfilled with created_by', missing_uploader_count;
    END IF;
END;
$$;

ALTER TABLE knowledge_document_versions
    ALTER COLUMN created_by SET NOT NULL;

UPDATE knowledge_document_versions
SET approved_at = published_at
WHERE status = 'published' AND approved_at IS NULL;

UPDATE knowledge_document_versions
SET extraction_char_count = char_length(extraction),
    extraction_byte_count = octet_length(extraction)
WHERE extraction IS NOT NULL
  AND (extraction_char_count IS NULL OR extraction_byte_count IS NULL);

UPDATE knowledge_document_versions
SET status = 'processing'
WHERE status = 'uploaded';

ALTER TABLE knowledge_document_versions
    ALTER COLUMN status SET DEFAULT 'processing',
    DROP CONSTRAINT knowledge_document_versions_status_check,
    ADD CONSTRAINT knowledge_document_versions_status_check CHECK (
        status IN ('processing', 'pending_review', 'approved', 'published', 'rejected', 'superseded', 'archived', 'failed')
    ),
    ADD CONSTRAINT knowledge_document_versions_published_approved_check CHECK (
        status <> 'published' OR (published_at IS NOT NULL AND approved_at IS NOT NULL)
    ),
    ADD CONSTRAINT knowledge_document_versions_previous_hash_check CHECK (
        previous_extraction_sha256 IS NULL OR previous_extraction_sha256 ~ '^[0-9a-f]{64}$'
    ),
    ADD CONSTRAINT knowledge_document_versions_transition_reason_check CHECK (
        latest_extraction_transition_reason IS NULL
        OR char_length(latest_extraction_transition_reason) BETWEEN 3 AND 500
    );

UPDATE knowledge_documents AS documents
SET status = CASE
    WHEN documents.archived_at IS NOT NULL THEN 'archived'
    WHEN EXISTS (
        SELECT 1
        FROM knowledge_document_versions AS published
        WHERE published.document_id = documents.id
          AND published.status = 'published'
    ) THEN 'published'
    ELSE COALESCE((
        SELECT CASE latest.status
            WHEN 'processing' THEN 'processing'
            WHEN 'pending_review' THEN 'pending_review'
            WHEN 'approved' THEN 'approved'
            WHEN 'rejected' THEN 'rejected'
            WHEN 'failed' THEN 'failed'
            WHEN 'published' THEN 'published'
            ELSE 'draft'
        END
        FROM knowledge_document_versions AS latest
        WHERE latest.document_id = documents.id
        ORDER BY latest.version_number DESC
        LIMIT 1
    ), 'draft')
END;

CREATE UNIQUE INDEX knowledge_versions_single_published_uidx
    ON knowledge_document_versions (document_id)
    WHERE status = 'published';

CREATE INDEX knowledge_reviews_version_created_idx
    ON knowledge_reviews (version_id, created_at DESC, id DESC);

CREATE FUNCTION prevent_knowledge_version_content_mutation() RETURNS trigger AS $$
BEGIN
    IF NEW.created_by IS DISTINCT FROM OLD.created_by
       OR NEW.source_object_key IS DISTINCT FROM OLD.source_object_key
       OR NEW.original_filename IS DISTINCT FROM OLD.original_filename
       OR NEW.mime_type IS DISTINCT FROM OLD.mime_type
       OR NEW.size_bytes IS DISTINCT FROM OLD.size_bytes THEN
        RAISE EXCEPTION 'knowledge version source identity and uploader are immutable';
    END IF;

    IF OLD.status IN ('rejected', 'published', 'superseded', 'archived')
       AND (
           NEW.extraction IS DISTINCT FROM OLD.extraction
           OR NEW.extraction_metadata IS DISTINCT FROM OLD.extraction_metadata
           OR NEW.valid_from IS DISTINCT FROM OLD.valid_from
           OR NEW.valid_until IS DISTINCT FROM OLD.valid_until
       ) THEN
        RAISE EXCEPTION 'terminal knowledge version content is immutable';
    END IF;

    IF NEW.status IN ('published', 'superseded', 'archived')
       AND (
           NEW.extraction IS DISTINCT FROM OLD.extraction
           OR NEW.extraction_metadata IS DISTINCT FROM OLD.extraction_metadata
           OR NEW.valid_from IS DISTINCT FROM OLD.valid_from
           OR NEW.valid_until IS DISTINCT FROM OLD.valid_until
       ) THEN
        RAISE EXCEPTION 'knowledge version content cannot change in a terminal transition';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER knowledge_document_versions_content_immutable
BEFORE UPDATE ON knowledge_document_versions
FOR EACH ROW EXECUTE FUNCTION prevent_knowledge_version_content_mutation();

CREATE TABLE knowledge_ingestion_jobs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    version_id uuid NOT NULL REFERENCES knowledge_document_versions(id) ON DELETE CASCADE,
    job_kind varchar(20) NOT NULL DEFAULT 'extract' CHECK (job_kind IN ('extract')),
    state varchar(20) NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'leased', 'succeeded', 'failed', 'cancelled')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 3),
    max_attempts integer NOT NULL DEFAULT 3 CHECK (max_attempts BETWEEN 1 AND 3),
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
CREATE UNIQUE INDEX knowledge_ingestion_jobs_active_uidx
    ON knowledge_ingestion_jobs (version_id, job_kind)
    WHERE state IN ('queued', 'leased');
CREATE INDEX knowledge_ingestion_jobs_claim_idx
    ON knowledge_ingestion_jobs (state, available_at, id);
CREATE TRIGGER knowledge_ingestion_jobs_set_updated_at
BEFORE UPDATE ON knowledge_ingestion_jobs
FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE knowledge_intake_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    created_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    operation varchar(30) NOT NULL CHECK (operation IN ('create_document', 'create_version')),
    scope_key varchar(100) NOT NULL,
    idempotency_key varchar(128) NOT NULL CHECK (char_length(idempotency_key) BETWEEN 1 AND 128),
    upload_attempts integer NOT NULL CHECK (upload_attempts BETWEEN 1 AND 3),
    request_fingerprint char(64) NOT NULL CHECK (request_fingerprint ~ '^[0-9a-f]{64}$'),
    file_sha256 char(64) NOT NULL CHECK (file_sha256 ~ '^[0-9a-f]{64}$'),
    planned_document_id uuid NOT NULL,
    planned_version_id uuid NOT NULL,
    planned_object_key varchar(500) NOT NULL,
    document_id uuid REFERENCES knowledge_documents(id) ON DELETE CASCADE,
    version_id uuid REFERENCES knowledge_document_versions(id) ON DELETE CASCADE,
    state varchar(20) NOT NULL DEFAULT 'in_progress' CHECK (state IN ('in_progress', 'completed', 'unmatched')),
    in_progress_until timestamptz,
    response_status integer CHECK (response_status BETWEEN 100 AND 599),
    response_json jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    CHECK (state <> 'in_progress' OR in_progress_until IS NOT NULL),
    CHECK (
        state <> 'completed'
        OR (response_json IS NOT NULL AND completed_at IS NOT NULL AND document_id IS NOT NULL AND version_id IS NOT NULL)
    ),
    CHECK (
        state <> 'completed'
        OR (document_id = planned_document_id AND version_id = planned_version_id)
    ),
    UNIQUE (created_by, operation, scope_key, idempotency_key)
);

INSERT INTO knowledge_ingestion_jobs (version_id, job_kind, state)
SELECT versions.id, 'extract', 'queued'
FROM knowledge_document_versions AS versions
WHERE versions.status = 'processing'
  AND NOT EXISTS (
      SELECT 1
      FROM knowledge_ingestion_jobs AS jobs
      WHERE jobs.version_id = versions.id
        AND jobs.job_kind = 'extract'
        AND jobs.state IN ('queued', 'leased')
  );
