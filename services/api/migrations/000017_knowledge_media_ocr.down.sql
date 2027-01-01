-- Roll back only when no OCR jobs remain; never delete audit or job history.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM knowledge_ingestion_jobs WHERE job_kind = 'ocr') THEN
        RAISE EXCEPTION 'cannot roll back 000017: ocr jobs exist';
    END IF;
END $$;

ALTER TABLE knowledge_ingestion_jobs
    DROP CONSTRAINT knowledge_ingestion_jobs_job_kind_check,
    ADD CONSTRAINT knowledge_ingestion_jobs_job_kind_check
        CHECK (job_kind IN ('extract'));
