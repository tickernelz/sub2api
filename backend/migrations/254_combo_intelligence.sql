CREATE TABLE IF NOT EXISTS combo_models (
    id BIGSERIAL PRIMARY KEY,
    combo_key VARCHAR(100) NOT NULL,
    display_name VARCHAR(200) NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    status VARCHAR(20) NOT NULL DEFAULT 'draft',
    revision BIGINT NOT NULL DEFAULT 1,
    default_effort VARCHAR(20) NOT NULL DEFAULT '',
    allow_vision BOOLEAN NOT NULL DEFAULT TRUE,
    allow_video_read BOOLEAN NOT NULL DEFAULT FALSE,
    system_instruction TEXT NOT NULL DEFAULT '',
    scope_all_groups BOOLEAN NOT NULL DEFAULT FALSE,
    created_by BIGINT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ NULL,
    CONSTRAINT combo_models_status_check CHECK (status IN ('draft', 'active', 'disabled'))
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_combo_models_key_active
    ON combo_models (combo_key)
    WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS combo_model_targets (
    id BIGSERIAL PRIMARY KEY,
    combo_id BIGINT NOT NULL REFERENCES combo_models (id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    group_id BIGINT NOT NULL,
    model_id VARCHAR(200) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT combo_model_targets_position_check CHECK (position >= 1)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_combo_model_targets_pair
    ON combo_model_targets (combo_id, group_id, model_id);

CREATE UNIQUE INDEX IF NOT EXISTS idx_combo_model_targets_position
    ON combo_model_targets (combo_id, position);

CREATE TABLE IF NOT EXISTS combo_access_groups (
    combo_id BIGINT NOT NULL REFERENCES combo_models (id) ON DELETE CASCADE,
    group_id BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (combo_id, group_id)
);

CREATE TABLE IF NOT EXISTS combo_attempt_events (
    id BIGSERIAL PRIMARY KEY,
    combo_id BIGINT NOT NULL,
    combo_key VARCHAR(100) NOT NULL DEFAULT '',
    combo_target_id BIGINT NOT NULL DEFAULT 0,
    request_id VARCHAR(120) NOT NULL DEFAULT '',
    api_type VARCHAR(40) NOT NULL DEFAULT '',
    group_id BIGINT NOT NULL DEFAULT 0,
    model_id VARCHAR(200) NOT NULL DEFAULT '',
    account_id BIGINT NOT NULL DEFAULT 0,
    outcome VARCHAR(20) NOT NULL DEFAULT '',
    reason VARCHAR(120) NOT NULL DEFAULT '',
    error_class VARCHAR(60) NOT NULL DEFAULT '',
    attempt_number INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    first_token_ms INTEGER NOT NULL DEFAULT 0,
    target_effort VARCHAR(20) NOT NULL DEFAULT '',
    effective_effort VARCHAR(20) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_combo_attempt_events_combo_created
    ON combo_attempt_events (combo_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_combo_attempt_events_combo_target_created
    ON combo_attempt_events (combo_id, combo_target_id, created_at DESC);
