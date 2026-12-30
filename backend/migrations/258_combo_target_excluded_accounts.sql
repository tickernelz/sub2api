ALTER TABLE combo_model_targets
    ADD COLUMN IF NOT EXISTS excluded_account_ids BIGINT[] NOT NULL DEFAULT '{}';
