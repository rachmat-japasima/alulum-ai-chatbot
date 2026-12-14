ALTER TABLE knowledge_document_versions
    ADD COLUMN version_notes text,
    ADD CONSTRAINT knowledge_document_versions_version_notes_check CHECK (
        version_notes IS NULL OR char_length(version_notes) BETWEEN 1 AND 2000
    );
