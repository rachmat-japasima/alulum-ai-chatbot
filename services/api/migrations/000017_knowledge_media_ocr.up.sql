-- Gate 3A knowledge media: allow dedicated OCR ingestion jobs.
-- Existing extraction_metadata JSONB and failure_code columns are reused; no
-- new tables or columns are added.
ALTER TABLE knowledge_ingestion_jobs
    DROP CONSTRAINT knowledge_ingestion_jobs_job_kind_check,
    ADD CONSTRAINT knowledge_ingestion_jobs_job_kind_check
        CHECK (job_kind IN ('extract', 'ocr'));
