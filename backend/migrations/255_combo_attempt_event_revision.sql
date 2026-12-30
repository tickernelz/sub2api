ALTER TABLE combo_attempt_events
    ADD COLUMN IF NOT EXISTS combo_revision BIGINT NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_combo_attempt_events_combo_revision
    ON combo_attempt_events (combo_id, combo_revision);

CREATE INDEX IF NOT EXISTS idx_combo_attempt_events_created
    ON combo_attempt_events (created_at);
