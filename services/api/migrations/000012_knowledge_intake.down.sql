DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM knowledge_documents
        WHERE status IN ('failed', 'archived')
    ) THEN
        RAISE EXCEPTION 'knowledge intake down migration blocked: failed or archived documents must be resolved before restoring the legacy status constraint';
    END IF;
END;
$$;

DROP TABLE IF EXISTS knowledge_intake_requests;
DROP TABLE IF EXISTS knowledge_ingestion_jobs;

DROP TRIGGER IF EXISTS knowledge_document_versions_content_immutable ON knowledge_document_versions;
DROP FUNCTION IF EXISTS prevent_knowledge_version_content_mutation();
DROP INDEX IF EXISTS knowledge_versions_single_published_uidx;
DROP INDEX IF EXISTS knowledge_reviews_version_created_idx;

ALTER TABLE knowledge_document_versions
    DROP CONSTRAINT IF EXISTS knowledge_document_versions_transition_reason_check,
    DROP CONSTRAINT IF EXISTS knowledge_document_versions_previous_hash_check,
    DROP CONSTRAINT IF EXISTS knowledge_document_versions_published_approved_check,
    DROP CONSTRAINT IF EXISTS knowledge_document_versions_status_check;

ALTER TABLE knowledge_document_versions
    ALTER COLUMN status SET DEFAULT 'uploaded',
    ADD CONSTRAINT knowledge_document_versions_status_check CHECK (
        status IN ('uploaded', 'processing', 'pending_review', 'approved', 'published', 'rejected', 'superseded', 'archived', 'failed')
    );

ALTER TABLE knowledge_document_versions
    DROP COLUMN IF EXISTS latest_extraction_transition_reason,
    DROP COLUMN IF EXISTS previous_extraction_sha256,
    DROP COLUMN IF EXISTS archived_at,
    DROP COLUMN IF EXISTS superseded_at,
    DROP COLUMN IF EXISTS extracted_at,
    DROP COLUMN IF EXISTS failure_code,
    DROP COLUMN IF EXISTS extraction_byte_count,
    DROP COLUMN IF EXISTS extraction_char_count,
    DROP COLUMN IF EXISTS academic_year,
    DROP COLUMN IF EXISTS language,
    DROP COLUMN IF EXISTS size_bytes,
    DROP COLUMN IF EXISTS revision,
    DROP COLUMN IF EXISTS created_by;

ALTER TABLE knowledge_documents
    DROP CONSTRAINT IF EXISTS knowledge_documents_status_check,
    ADD CONSTRAINT knowledge_documents_status_check CHECK (
        status IN ('draft', 'processing', 'pending_review', 'approved', 'published', 'rejected', 'archived')
    );

ALTER TABLE knowledge_documents
    DROP COLUMN IF EXISTS archive_reason,
    DROP COLUMN IF EXISTS archived_by,
    DROP COLUMN IF EXISTS revision;
