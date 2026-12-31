package service

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	ComboStatusDraft    = "draft"
	ComboStatusActive   = "active"
	ComboStatusDisabled = "disabled"

	ComboEffortNone    = "none"
	ComboEffortMinimal = "minimal"
	ComboEffortLow     = "low"
	ComboEffortMedium  = "medium"
	ComboEffortHigh    = "high"
	ComboEffortXHigh   = "xhigh"
	ComboEffortMax     = "max"

	ComboCapabilityAuto = "auto"
	ComboCapabilityYes  = "yes"
	ComboCapabilityNo   = "no"

	comboKeyMaxLen    = 100
	comboTargetsLimit = 50
	comboCopiesLimit  = 100

	comboRegistryModelMaxLen = 200
)

var (
	ErrComboNotFound      = infraerrors.NotFound("COMBO_NOT_FOUND", "combo not found")
	ErrComboExists        = infraerrors.Conflict("COMBO_ALIAS_EXISTS", "combo alias already exists")
	ErrComboConflict      = infraerrors.Conflict("COMBO_REVISION_CONFLICT", "combo was changed by another admin")
	ErrComboInvalid       = infraerrors.BadRequest("COMBO_INVALID", "combo configuration is invalid")
	ErrComboNoAccountLeft = infraerrors.BadRequest("COMBO_ACCOUNTS_ALL_EXCLUDED", "every account of a combo model is excluded")
	ErrComboAliasBusy     = infraerrors.Conflict("COMBO_ALIAS_RESERVED", "combo alias collides with an existing model alias")
)

var comboKeyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,99}$`)

var comboCopySuffix = regexp.MustCompile(`[- ]copy([- ][0-9]+)?$`)

var comboEffortLadder = []string{
	ComboEffortMinimal,
	ComboEffortLow,
	ComboEffortMedium,
	ComboEffortHigh,
	ComboEffortXHigh,
	ComboEffortMax,
}

type ComboTarget struct {
	ID         int64  `json:"id"`
	ComboID    int64  `json:"combo_id"`
	Position   int    `json:"position"`
	GroupID    int64  `json:"group_id"`
	ModelID    string `json:"model_id"`
	VisionMode string `json:"vision_mode"`
	VideoMode  string `json:"video_mode"`
	// RegistryModel is the registry model picked by hand; empty matches automatically.
	RegistryModel string `json:"registry_model"`
	// EffortLevels lists the levels set by hand; nil detects them.
	EffortLevels []string `json:"effort_levels"`
	// EffortOverride fixes the effort sent for this target; empty follows the request.
	EffortOverride     string    `json:"effort_override"`
	ExcludedAccountIDs []int64   `json:"excluded_account_ids"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type ComboModel struct {
	ID                int64         `json:"id"`
	ComboKey          string        `json:"combo_key"`
	DisplayName       string        `json:"display_name"`
	Description       string        `json:"description"`
	Status            string        `json:"status"`
	Revision          int64         `json:"revision"`
	DefaultEffort     string        `json:"default_effort"`
	AllowVision       bool          `json:"allow_vision"`
	AllowVideoRead    bool          `json:"allow_video_read"`
	SystemInstruction string        `json:"system_instruction"`
	ScopeAllGroups    bool          `json:"scope_all_groups"`
	ForcedGroupID     int64         `json:"forced_group_id"`
	ForcedModelID     string        `json:"forced_model_id"`
	AccessGroupIDs    []int64       `json:"access_group_ids"`
	Targets           []ComboTarget `json:"targets"`
	CreatedBy         *int64        `json:"created_by,omitempty"`
	CreatedAt         time.Time     `json:"created_at"`
	UpdatedAt         time.Time     `json:"updated_at"`
}

type ComboSummary struct {
	ID             int64        `json:"id"`
	ComboKey       string       `json:"combo_key"`
	DisplayName    string       `json:"display_name"`
	Status         string       `json:"status"`
	Revision       int64        `json:"revision"`
	DefaultEffort  string       `json:"default_effort"`
	AllowVision    bool         `json:"allow_vision"`
	AllowVideoRead bool         `json:"allow_video_read"`
	ScopeAllGroups bool         `json:"scope_all_groups"`
	ForcedGroupID  int64        `json:"forced_group_id"`
	ForcedModelID  string       `json:"forced_model_id"`
	TargetCount    int          `json:"target_count"`
	FirstTarget    *ComboTarget `json:"first_target,omitempty"`
	UpdatedAt      time.Time    `json:"updated_at"`
}

type ComboAttemptEvent struct {
	ID              int64     `json:"id"`
	ComboID         int64     `json:"combo_id"`
	ComboKey        string    `json:"combo_key"`
	ComboTargetID   int64     `json:"combo_target_id"`
	RequestID       string    `json:"request_id"`
	APIType         string    `json:"api_type"`
	GroupID         int64     `json:"group_id"`
	ModelID         string    `json:"model_id"`
	AccountID       int64     `json:"account_id"`
	Outcome         string    `json:"outcome"`
	Reason          string    `json:"reason"`
	ErrorClass      string    `json:"error_class"`
	AttemptNumber   int       `json:"attempt_number"`
	DurationMs      int       `json:"duration_ms"`
	FirstTokenMs    int       `json:"first_token_ms"`
	TargetEffort    string    `json:"target_effort"`
	EffectiveEffort string    `json:"effective_effort"`
	ComboRevision   int64     `json:"combo_revision"`
	CreatedAt       time.Time `json:"created_at"`
}

func NormalizeComboStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ComboStatusActive:
		return ComboStatusActive
	case ComboStatusDisabled:
		return ComboStatusDisabled
	default:
		return ComboStatusDraft
	}
}

func ComboKeyPattern() *regexp.Regexp { return comboKeyPattern }

func ComboEffortLadder() []string {
	return append([]string(nil), comboEffortLadder...)
}

func ComboEffortRank(level string) int {
	normalized := strings.ToLower(strings.TrimSpace(level))
	for i, candidate := range comboEffortLadder {
		if normalized == candidate {
			return i + 1
		}
	}
	return 0
}

func NormalizeComboEffort(raw string) string {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	if ComboEffortRank(normalized) == 0 {
		return ""
	}
	return normalized
}

func normalizeComboCapabilityMode(raw string) (string, bool) {
	switch mode := strings.ToLower(strings.TrimSpace(raw)); mode {
	case "":
		return ComboCapabilityAuto, true
	case ComboCapabilityAuto, ComboCapabilityYes, ComboCapabilityNo:
		return mode, true
	default:
		return "", false
	}
}

func ValidateComboModel(combo *ComboModel) error {
	if combo == nil {
		return ErrComboInvalid
	}
	combo.ComboKey = strings.ToLower(strings.TrimSpace(combo.ComboKey))
	combo.DisplayName = strings.TrimSpace(combo.DisplayName)
	combo.Description = strings.TrimSpace(combo.Description)
	combo.Status = NormalizeComboStatus(combo.Status)
	if !comboKeyPattern.MatchString(combo.ComboKey) {
		return fmt.Errorf("%w: alias must match %s", ErrComboInvalid, comboKeyPattern.String())
	}
	if raw := strings.TrimSpace(combo.DefaultEffort); raw != "" {
		normalized := NormalizeComboEffort(raw)
		if normalized == "" {
			return fmt.Errorf("%w: default_effort %q is not a combo effort level", ErrComboInvalid, raw)
		}
		combo.DefaultEffort = normalized
	}
	if len(combo.Targets) == 0 {
		return fmt.Errorf("%w: at least one group and model target is required", ErrComboInvalid)
	}
	if len(combo.Targets) > comboTargetsLimit {
		return fmt.Errorf("%w: at most %d targets are allowed", ErrComboInvalid, comboTargetsLimit)
	}
	seenPair := make(map[string]struct{}, len(combo.Targets))
	for i := range combo.Targets {
		target := &combo.Targets[i]
		target.ModelID = strings.TrimSpace(target.ModelID)
		target.Position = i + 1
		if target.GroupID <= 0 {
			return fmt.Errorf("%w: target %d has no group", ErrComboInvalid, i+1)
		}
		if target.ModelID == "" {
			return fmt.Errorf("%w: target %d has no model", ErrComboInvalid, i+1)
		}
		for _, mode := range []*string{&target.VisionMode, &target.VideoMode} {
			normalized, ok := normalizeComboCapabilityMode(*mode)
			if !ok {
				return fmt.Errorf("%w: target %d has an unknown capability mode %q", ErrComboInvalid, i+1, *mode)
			}
			*mode = normalized
		}
		target.RegistryModel = strings.TrimSpace(target.RegistryModel)
		if len(target.RegistryModel) > comboRegistryModelMaxLen {
			return fmt.Errorf("%w: target %d has a registry model longer than %d characters", ErrComboInvalid, i+1, comboRegistryModelMaxLen)
		}
		if target.EffortLevels != nil {
			for _, level := range target.EffortLevels {
				if NormalizeComboEffort(level) == "" {
					return fmt.Errorf("%w: target %d has an unknown effort level %q", ErrComboInvalid, i+1, level)
				}
			}
			target.EffortLevels = orderedEffortLevels(target.EffortLevels)
		}
		if raw := strings.TrimSpace(target.EffortOverride); raw != "" {
			normalized := NormalizeComboEffort(raw)
			if normalized == "" {
				return fmt.Errorf("%w: target %d has an unknown effort override %q", ErrComboInvalid, i+1, raw)
			}
			target.EffortOverride = normalized
		} else {
			target.EffortOverride = ""
		}
		target.ExcludedAccountIDs = uniqueComboIDs(target.ExcludedAccountIDs)
		slices.Sort(target.ExcludedAccountIDs)
		if strings.EqualFold(target.ModelID, combo.ComboKey) {
			return fmt.Errorf("%w: target %d references the combo alias itself", ErrComboInvalid, i+1)
		}
		pair := fmt.Sprintf("%d|%s", target.GroupID, strings.ToLower(target.ModelID))
		if _, duplicate := seenPair[pair]; duplicate {
			return fmt.Errorf("%w: group %d and model %q appear more than once", ErrComboInvalid, target.GroupID, target.ModelID)
		}
		seenPair[pair] = struct{}{}
	}
	combo.ForcedModelID = strings.TrimSpace(combo.ForcedModelID)
	if combo.ForcedGroupID > 0 {
		if _, ok := combo.TargetByGroupModel(combo.ForcedGroupID, combo.ForcedModelID); !ok {
			combo.ForcedGroupID, combo.ForcedModelID = 0, ""
		}
	} else {
		combo.ForcedModelID = ""
	}
	combo.AccessGroupIDs = uniqueComboIDs(combo.AccessGroupIDs)
	if !combo.ScopeAllGroups && len(combo.AccessGroupIDs) == 0 {
		return fmt.Errorf("%w: scope requires at least one access group or all groups", ErrComboInvalid)
	}
	return nil
}

func uniqueComboIDs(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func (combo *ComboModel) AllowsGroup(groupID int64) bool {
	if combo == nil || groupID <= 0 {
		return false
	}
	if combo.ScopeAllGroups {
		return true
	}
	for _, id := range combo.AccessGroupIDs {
		if id == groupID {
			return true
		}
	}
	return false
}

func (combo *ComboModel) TargetByGroupModel(groupID int64, modelID string) (ComboTarget, bool) {
	if combo == nil {
		return ComboTarget{}, false
	}
	trimmed := strings.TrimSpace(modelID)
	for _, target := range combo.Targets {
		if target.GroupID == groupID && strings.EqualFold(strings.TrimSpace(target.ModelID), trimmed) {
			return target, true
		}
	}
	return ComboTarget{}, false
}

func (t ComboTarget) excludesAccount(accountID int64) bool {
	return slices.Contains(t.ExcludedAccountIDs, accountID)
}

// ForcedTarget returns the target new requests try first, if the admin forced one.
func (combo *ComboModel) ForcedTarget() (ComboTarget, bool) {
	if combo == nil || combo.ForcedGroupID <= 0 || strings.TrimSpace(combo.ForcedModelID) == "" {
		return ComboTarget{}, false
	}
	return combo.TargetByGroupModel(combo.ForcedGroupID, combo.ForcedModelID)
}

func (combo *ComboModel) Active() bool {
	return combo != nil && combo.Status == ComboStatusActive
}
