package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type comboRepository struct {
	db *sql.DB
}

func NewComboRepository(db *sql.DB) service.ComboRepository {
	return &comboRepository{db: db}
}

const comboModelColumns = `
	id, combo_key, display_name, description, status, revision,
	default_effort, allow_vision, allow_video_read, system_instruction,
	scope_all_groups, forced_group_id, forced_model_id, created_by, created_at, updated_at`

func scanComboModel(scanner interface{ Scan(...any) error }) (*service.ComboModel, error) {
	var (
		combo     service.ComboModel
		createdBy sql.NullInt64
	)
	if err := scanner.Scan(
		&combo.ID,
		&combo.ComboKey,
		&combo.DisplayName,
		&combo.Description,
		&combo.Status,
		&combo.Revision,
		&combo.DefaultEffort,
		&combo.AllowVision,
		&combo.AllowVideoRead,
		&combo.SystemInstruction,
		&combo.ScopeAllGroups,
		&combo.ForcedGroupID,
		&combo.ForcedModelID,
		&createdBy,
		&combo.CreatedAt,
		&combo.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if createdBy.Valid {
		value := createdBy.Int64
		combo.CreatedBy = &value
	}
	return &combo, nil
}

func (r *comboRepository) List(ctx context.Context, includeInactive bool) ([]service.ComboSummary, error) {
	query := `
SELECT` + comboModelColumns + `
FROM combo_models
WHERE deleted_at IS NULL`
	if !includeInactive {
		query += ` AND status = 'active'`
	}
	query += ` ORDER BY updated_at DESC, id DESC`

	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	summaries := make([]service.ComboSummary, 0)
	for rows.Next() {
		combo, err := scanComboModel(rows)
		if err != nil {
			return nil, err
		}
		summary := service.ComboSummary{
			ID:             combo.ID,
			ComboKey:       combo.ComboKey,
			DisplayName:    combo.DisplayName,
			Status:         combo.Status,
			Revision:       combo.Revision,
			DefaultEffort:  combo.DefaultEffort,
			AllowVision:    combo.AllowVision,
			AllowVideoRead: combo.AllowVideoRead,
			ScopeAllGroups: combo.ScopeAllGroups,
			ForcedGroupID:  combo.ForcedGroupID,
			ForcedModelID:  combo.ForcedModelID,
			UpdatedAt:      combo.UpdatedAt,
		}
		summaries = append(summaries, summary)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	targets, err := r.targetsByComboID(ctx, nil)
	if err != nil {
		return nil, err
	}
	for i := range summaries {
		items := targets[summaries[i].ID]
		summaries[i].TargetCount = len(items)
		if len(items) > 0 {
			first := items[0]
			summaries[i].FirstTarget = &first
		}
	}
	return summaries, nil
}

func (r *comboRepository) Get(ctx context.Context, id int64) (*service.ComboModel, error) {
	combo, err := scanComboModel(r.db.QueryRowContext(ctx, `
SELECT`+comboModelColumns+`
FROM combo_models
WHERE id = $1 AND deleted_at IS NULL`, id))
	if err != nil {
		return nil, translatePersistenceError(err, service.ErrComboNotFound, nil)
	}
	if err := r.hydrate(ctx, combo); err != nil {
		return nil, err
	}
	return combo, nil
}

func (r *comboRepository) GetByKey(ctx context.Context, comboKey string) (*service.ComboModel, error) {
	combo, err := scanComboModel(r.db.QueryRowContext(ctx, `
SELECT`+comboModelColumns+`
FROM combo_models
WHERE combo_key = $1 AND deleted_at IS NULL`, comboKey))
	if err != nil {
		return nil, translatePersistenceError(err, service.ErrComboNotFound, nil)
	}
	if err := r.hydrate(ctx, combo); err != nil {
		return nil, err
	}
	return combo, nil
}

func (r *comboRepository) LookupByKey(ctx context.Context, comboKey string) (*service.ComboModel, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	combo, err := scanComboModel(tx.QueryRowContext(ctx, `
SELECT`+comboModelColumns+`
FROM combo_models
WHERE combo_key = $1 AND deleted_at IS NULL`, comboKey))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	targetRows, err := tx.QueryContext(ctx, `
SELECT id, combo_id, position, group_id, model_id, vision_mode, video_mode, registry_model, effort_levels, effort_override, excluded_account_ids, created_at, updated_at
FROM combo_model_targets WHERE combo_id = $1 ORDER BY position`, combo.ID)
	if err != nil {
		return nil, err
	}
	for targetRows.Next() {
		var target service.ComboTarget
		if err := targetRows.Scan(&target.ID, &target.ComboID, &target.Position, &target.GroupID, &target.ModelID, &target.VisionMode, &target.VideoMode, &target.RegistryModel, pq.Array(&target.EffortLevels), &target.EffortOverride, pq.Array(&target.ExcludedAccountIDs), &target.CreatedAt, &target.UpdatedAt); err != nil {
			_ = targetRows.Close()
			return nil, err
		}
		combo.Targets = append(combo.Targets, target)
	}
	if err := targetRows.Err(); err != nil {
		_ = targetRows.Close()
		return nil, err
	}
	_ = targetRows.Close()

	groupRows, err := tx.QueryContext(ctx, `
SELECT group_id FROM combo_access_groups WHERE combo_id = $1 ORDER BY group_id`, combo.ID)
	if err != nil {
		return nil, err
	}
	combo.AccessGroupIDs = make([]int64, 0)
	for groupRows.Next() {
		var groupID int64
		if err := groupRows.Scan(&groupID); err != nil {
			_ = groupRows.Close()
			return nil, err
		}
		combo.AccessGroupIDs = append(combo.AccessGroupIDs, groupID)
	}
	if err := groupRows.Err(); err != nil {
		_ = groupRows.Close()
		return nil, err
	}
	_ = groupRows.Close()
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return combo, nil
}

func (r *comboRepository) hydrate(ctx context.Context, combo *service.ComboModel) error {
	if combo == nil {
		return nil
	}
	targets, err := r.targetsByComboID(ctx, &combo.ID)
	if err != nil {
		return err
	}
	combo.Targets = append([]service.ComboTarget(nil), targets[combo.ID]...)
	groupIDs, err := r.accessGroupIDs(ctx, combo.ID)
	if err != nil {
		return err
	}
	combo.AccessGroupIDs = groupIDs
	return nil
}

func (r *comboRepository) targetsByComboID(ctx context.Context, comboID *int64) (map[int64][]service.ComboTarget, error) {
	query := `
SELECT id, combo_id, position, group_id, model_id, vision_mode, video_mode, registry_model, effort_levels, effort_override, excluded_account_ids, created_at, updated_at
FROM combo_model_targets`
	var (
		rows *sql.Rows
		err  error
	)
	if comboID != nil {
		rows, err = r.db.QueryContext(ctx, query+` WHERE combo_id = $1 ORDER BY position`, *comboID)
	} else {
		rows, err = r.db.QueryContext(ctx, query+` ORDER BY combo_id, position`)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make(map[int64][]service.ComboTarget)
	for rows.Next() {
		var target service.ComboTarget
		if err := rows.Scan(&target.ID, &target.ComboID, &target.Position, &target.GroupID, &target.ModelID, &target.VisionMode, &target.VideoMode, &target.RegistryModel, pq.Array(&target.EffortLevels), &target.EffortOverride, pq.Array(&target.ExcludedAccountIDs), &target.CreatedAt, &target.UpdatedAt); err != nil {
			return nil, err
		}
		out[target.ComboID] = append(out[target.ComboID], target)
	}
	return out, rows.Err()
}

func (r *comboRepository) accessGroupIDs(ctx context.Context, comboID int64) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT group_id FROM combo_access_groups WHERE combo_id = $1 ORDER BY group_id`, comboID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	ids := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *comboRepository) Create(ctx context.Context, combo *service.ComboModel) (*service.ComboModel, error) {
	if combo == nil {
		return nil, service.ErrComboInvalid
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var createdBy sql.NullInt64
	if combo.CreatedBy != nil {
		createdBy = sql.NullInt64{Int64: *combo.CreatedBy, Valid: true}
	}
	created, err := scanComboModel(tx.QueryRowContext(ctx, `
INSERT INTO combo_models (
	combo_key, display_name, description, status, default_effort,
	allow_vision, allow_video_read, system_instruction, scope_all_groups, forced_group_id, forced_model_id, created_by
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
RETURNING`+comboModelColumns,
		combo.ComboKey, combo.DisplayName, combo.Description, combo.Status, combo.DefaultEffort,
		combo.AllowVision, combo.AllowVideoRead, combo.SystemInstruction, combo.ScopeAllGroups, combo.ForcedGroupID, combo.ForcedModelID, createdBy,
	))
	if err != nil {
		return nil, translatePersistenceError(err, nil, service.ErrComboExists)
	}
	if err := insertComboChildren(ctx, tx, created.ID, combo); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.Get(ctx, created.ID)
}

func insertComboChildren(ctx context.Context, tx *sql.Tx, comboID int64, combo *service.ComboModel) error {
	for i, target := range combo.Targets {
		position := target.Position
		if position <= 0 {
			position = i + 1
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO combo_model_targets (combo_id, position, group_id, model_id, vision_mode, video_mode, registry_model, effort_levels, effort_override, excluded_account_ids)
VALUES ($1,$2,$3,$4,COALESCE(NULLIF($5,''),'auto'),COALESCE(NULLIF($6,''),'auto'),$7,$8,$9,COALESCE($10::bigint[],'{}'))`, comboID, position, target.GroupID, target.ModelID, target.VisionMode, target.VideoMode, target.RegistryModel, pq.Array(target.EffortLevels), target.EffortOverride, pq.Array(target.ExcludedAccountIDs)); err != nil {
			return translatePersistenceError(err, nil, service.ErrComboInvalid)
		}
	}
	for _, groupID := range combo.AccessGroupIDs {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO combo_access_groups (combo_id, group_id) VALUES ($1,$2)
ON CONFLICT (combo_id, group_id) DO NOTHING`, comboID, groupID); err != nil {
			return err
		}
	}
	return nil
}

func (r *comboRepository) Update(ctx context.Context, combo *service.ComboModel, expectedRevision int64) (*service.ComboModel, error) {
	if combo == nil {
		return nil, service.ErrComboInvalid
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, `
UPDATE combo_models SET
	combo_key = $2,
	display_name = $3,
	description = $4,
	status = $5,
	default_effort = $6,
	allow_vision = $7,
	allow_video_read = $8,
	system_instruction = $9,
	scope_all_groups = $10,
	forced_group_id = $11,
	forced_model_id = $12,
	revision = revision + 1,
	updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL AND revision = $13`,
		combo.ID, combo.ComboKey, combo.DisplayName, combo.Description, combo.Status, combo.DefaultEffort,
		combo.AllowVision, combo.AllowVideoRead, combo.SystemInstruction, combo.ScopeAllGroups,
		combo.ForcedGroupID, combo.ForcedModelID, expectedRevision,
	)
	if err != nil {
		return nil, translatePersistenceError(err, nil, service.ErrComboExists)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		var current int64
		err := tx.QueryRowContext(ctx, `SELECT revision FROM combo_models WHERE id = $1 AND deleted_at IS NULL`, combo.ID).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrComboNotFound
		}
		if err != nil {
			return nil, err
		}
		return nil, service.ErrComboConflict
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM combo_model_targets WHERE combo_id = $1`, combo.ID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM combo_access_groups WHERE combo_id = $1`, combo.ID); err != nil {
		return nil, err
	}
	if err := insertComboChildren(ctx, tx, combo.ID, combo); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.Get(ctx, combo.ID)
}

func (r *comboRepository) SoftDelete(ctx context.Context, id int64) error {
	result, err := r.db.ExecContext(ctx, `
UPDATE combo_models SET deleted_at = NOW(), updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return service.ErrComboNotFound
	}
	return nil
}

func (r *comboRepository) UpdateStatus(ctx context.Context, id int64, status string, expectedRevision int64) (*service.ComboModel, error) {
	return r.updateRevision(ctx, id, expectedRevision, `status = $3`, status)
}

func (r *comboRepository) UpdateForcedTarget(ctx context.Context, id int64, forced service.ComboTargetKey, expectedRevision int64) (*service.ComboModel, error) {
	return r.updateRevision(ctx, id, expectedRevision, `forced_group_id = $3, forced_model_id = $4`, forced.GroupID, forced.ModelID)
}

func (r *comboRepository) updateRevision(ctx context.Context, id, expectedRevision int64, assignments string, values ...any) (*service.ComboModel, error) {
	result, err := r.db.ExecContext(ctx, `
UPDATE combo_models SET `+assignments+`, revision = revision + 1, updated_at = NOW()
WHERE id = $1 AND deleted_at IS NULL AND revision = $2`, append([]any{id, expectedRevision}, values...)...)
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	combo, err := r.Get(ctx, id)
	if err == nil && affected == 0 {
		return nil, service.ErrComboConflict
	}
	return combo, err
}

func (r *comboRepository) InsertAttemptEvent(ctx context.Context, event *service.ComboAttemptEvent) error {
	if event == nil {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `
WITH relaxed_commit AS (SELECT set_config('synchronous_commit', 'off', true))
INSERT INTO combo_attempt_events (
	combo_id, combo_key, combo_target_id, request_id, api_type, group_id, model_id,
	account_id, outcome, reason, error_class, attempt_number, duration_ms,
	first_token_ms, target_effort, effective_effort, combo_revision
)
SELECT $1::bigint, $2::text, $3::bigint, $4::text, $5::text, $6::bigint, $7::text,
       $8::bigint, $9::text, $10::text, $11::text, $12::int, $13::int,
       $14::int, $15::text, $16::text, $17::bigint
FROM relaxed_commit`,
		event.ComboID, event.ComboKey, event.ComboTargetID, event.RequestID, event.APIType, event.GroupID, event.ModelID,
		event.AccountID, event.Outcome, event.Reason, event.ErrorClass, event.AttemptNumber, event.DurationMs,
		event.FirstTokenMs, event.TargetEffort, event.EffectiveEffort, event.ComboRevision,
	)
	return err
}

func (r *comboRepository) DeleteAttemptEventsBefore(ctx context.Context, before time.Time) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM combo_attempt_events WHERE created_at < $1`, before)
	return err
}

func (r *comboRepository) ListActiveAliasesForGroup(ctx context.Context, groupID int64) ([]service.ComboAliasInfo, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT c.combo_key, c.display_name, c.status
FROM combo_models c
WHERE c.deleted_at IS NULL
  AND c.status = 'active'
  AND (
    c.scope_all_groups
    OR EXISTS (
      SELECT 1 FROM combo_access_groups g
      WHERE g.combo_id = c.id AND g.group_id = $1
    )
  )
ORDER BY c.combo_key`, groupID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]service.ComboAliasInfo, 0)
	for rows.Next() {
		var alias service.ComboAliasInfo
		if err := rows.Scan(&alias.ComboKey, &alias.DisplayName, &alias.Status); err != nil {
			return nil, err
		}
		out = append(out, alias)
	}
	return out, rows.Err()
}

func (r *comboRepository) ListReservedAliases(ctx context.Context) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT DISTINCT c.combo_key
FROM combo_models c
WHERE c.deleted_at IS NULL
   OR NOT EXISTS (
     SELECT 1 FROM accounts a
     WHERE a.deleted_at IS NULL
       AND jsonb_exists(a.credentials->'model_mapping', c.combo_key)
   )`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	aliases := make([]string, 0)
	for rows.Next() {
		var alias string
		if err := rows.Scan(&alias); err != nil {
			return nil, err
		}
		aliases = append(aliases, alias)
	}
	return aliases, rows.Err()
}

func (r *comboRepository) AliasUsedByModel(ctx context.Context, comboKey string) (bool, error) {
	var used bool
	err := r.db.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM accounts
    WHERE deleted_at IS NULL AND jsonb_exists(credentials->'model_mapping', $1)
  )
  OR EXISTS (
    SELECT 1 FROM composite_model_routes
    WHERE deleted_at IS NULL AND match_type = 'exact' AND LOWER(public_model) = $1
  )`, comboKey).Scan(&used)
	return used, err
}
