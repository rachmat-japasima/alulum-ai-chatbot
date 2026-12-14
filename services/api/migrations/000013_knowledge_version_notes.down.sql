ALTER TABLE knowledge_document_versions
    DROP CONSTRAINT IF EXISTS knowledge_document_versions_version_notes_check,
    DROP COLUMN IF EXISTS version_notes;
