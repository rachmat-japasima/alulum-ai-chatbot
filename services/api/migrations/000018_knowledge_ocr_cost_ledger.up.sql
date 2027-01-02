-- NeuralWatt OCR cost ledger: additive metadata-only accounting. No document
-- content, filenames, prompts, or provider response bodies are stored.
--
-- Monthly cost-cap accounting is scoped to the UTC calendar month of
-- created_at using the half-open range [month_start_utc, next_month_start_utc):
-- finalized rows count estimated_cost_usd, while reserved/uncertain rows count
-- reserved_cost_usd in their original created_at month even if finalized later.
-- The UTC calendar-month assumption remains subject to owner/Rig confirmation
-- before Gate 6 activation.
CREATE TABLE knowledge_ocr_cost_ledger (
    id bigserial PRIMARY KEY,
    attempt_id uuid NOT NULL UNIQUE,
    -- job_id/version_id are intentionally unlinked nullable metadata because
    -- retention and orphan handling after job/version deletion are pending
    -- owner confirmation before Gate 6 and must be covered in the operator
    -- runbook. No foreign keys are intentionally declared here.
    job_id uuid,
    version_id uuid,
    page_index integer NOT NULL DEFAULT 0 CHECK (page_index >= 0),
    provider text NOT NULL CHECK (provider IN ('deepseek', 'neuralwatt')),
    model text NOT NULL DEFAULT '',
    service_tier text NOT NULL DEFAULT '',
    state text NOT NULL CHECK (state IN ('reserved', 'finalized', 'uncertain')),
    outcome text NOT NULL DEFAULT '',
    input_tokens bigint NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
    output_tokens bigint NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    cached_input_tokens bigint NOT NULL DEFAULT 0 CHECK (cached_input_tokens >= 0),
    energy_joules numeric,
    reserved_cost_usd numeric(18,10) NOT NULL DEFAULT 0 CHECK (reserved_cost_usd >= 0),
    estimated_cost_usd numeric(18,10) NOT NULL DEFAULT 0 CHECK (estimated_cost_usd >= 0),
    cost_basis text NOT NULL DEFAULT '',
    tier_mismatch boolean NOT NULL DEFAULT false,
    resolved_model text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    finalized_at timestamptz
);

CREATE INDEX knowledge_ocr_cost_ledger_created_state_idx
    ON knowledge_ocr_cost_ledger (created_at, state);
