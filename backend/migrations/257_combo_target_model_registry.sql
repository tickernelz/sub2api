ALTER TABLE combo_model_targets
    ADD COLUMN IF NOT EXISTS registry_model VARCHAR(200) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS effort_levels TEXT[];
