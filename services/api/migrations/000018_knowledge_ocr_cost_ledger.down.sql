-- Never destroy cost-ledger history while reconciliation or audit may depend
-- on it. Roll back only when the additive table has no rows.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM knowledge_ocr_cost_ledger) THEN
        RAISE EXCEPTION 'cannot roll back 000018: knowledge_ocr_cost_ledger rows exist';
    END IF;
END $$;

DROP TABLE knowledge_ocr_cost_ledger;
