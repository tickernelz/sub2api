package service

import "time"

const (
	ComboPreviewStateSelected = "selected"
	ComboPreviewStateFallback = "fallback"
	ComboPreviewStateSkipped  = "skipped"
)

type ComboPreviewRow struct {
	Position          int        `json:"position"`
	GroupID           int64      `json:"group_id"`
	ModelID           string     `json:"model_id"`
	Platform          string     `json:"platform"`
	State             string     `json:"state"`
	Order             int        `json:"order"`
	SkipReason        string     `json:"skip_reason,omitempty"`
	ReadyAccounts     int        `json:"ready_accounts"`
	TotalAccounts     int        `json:"total_accounts"`
	ExcludedAccounts  int        `json:"excluded_accounts"`
	SupportsVision    bool       `json:"supports_vision"`
	VisionKnown       bool       `json:"vision_known"`
	SupportsVideoRead bool       `json:"supports_video_read"`
	VideoEndpoints    []string   `json:"video_endpoints"`
	VideoPaths        []string   `json:"video_paths"`
	EffortLevels      []string   `json:"effort_levels"`
	EffortKnown       bool       `json:"effort_known"`
	RegistryModels    []string   `json:"registry_models"`
	UnmatchedModels   []string   `json:"unmatched_models"`
	TargetEffort      string     `json:"target_effort"`
	EffectiveEffort   string     `json:"effective_effort"`
	EffortForced      bool       `json:"effort_forced"`
	EffortOmitted     bool       `json:"effort_omitted"`
	Forced            bool       `json:"forced"`
	RestingUntil      *time.Time `json:"resting_until,omitempty"`
}

type ComboPreview struct {
	Endpoint string            `json:"endpoint"`
	Rejected bool              `json:"rejected"`
	Reason   string            `json:"reason,omitempty"`
	Media    []string          `json:"media"`
	Rows     []ComboPreviewRow `json:"rows"`
}

func buildComboPreview(combo *ComboModel, req ComboRequest, candidates map[ComboTargetKey]ComboTargetCandidate, plan ComboPlan) ComboPreview {
	preview := ComboPreview{
		Endpoint: plan.Endpoint,
		Rejected: plan.Rejected,
		Reason:   plan.Reason,
		Media:    plan.MediaUsed,
		Rows:     make([]ComboPreviewRow, 0, len(combo.Targets)),
	}
	order := make(map[ComboTargetKey]int, len(plan.Entries))
	entries := make(map[ComboTargetKey]ComboPlanEntry, len(plan.Entries))
	for index, entry := range plan.Entries {
		key := ComboKeyForTarget(entry.Target)
		order[key] = index + 1
		entries[key] = entry
	}
	skipped := make(map[ComboTargetKey]string, len(plan.Skipped))
	for _, skip := range plan.Skipped {
		skipped[ComboKeyForTarget(skip.Target)] = skip.Reason
	}
	forced, hasForced := combo.ForcedTarget()
	for index, target := range combo.Targets {
		key := ComboKeyForTarget(target)
		candidate := candidates[key]
		row := ComboPreviewRow{
			Position:          index + 1,
			GroupID:           target.GroupID,
			ModelID:           target.ModelID,
			Platform:          candidate.GroupPlatform,
			State:             ComboPreviewStateSkipped,
			ReadyAccounts:     candidate.ReadyAccounts,
			TotalAccounts:     candidate.TotalAccounts,
			ExcludedAccounts:  candidate.ExcludedAccounts,
			SupportsVision:    candidate.SupportsVision,
			VisionKnown:       candidate.VisionKnown,
			SupportsVideoRead: len(candidate.VideoEndpoints) > 0,
			VideoEndpoints:    append([]string{}, candidate.VideoEndpoints...),
			VideoPaths:        append([]string{}, candidate.VideoPaths...),
			EffortLevels:      append([]string{}, candidate.effortLevelsFor(req.Endpoint)...),
			EffortKnown:       candidate.EffortKnown,
			RegistryModels:    append([]string{}, candidate.RegistryModels...),
			UnmatchedModels:   append([]string{}, candidate.UnmatchedModels...),
			Forced:            hasForced && ComboKeyForTarget(forced) == key,
		}
		if !candidate.RestingUntil.IsZero() {
			until := candidate.RestingUntil
			row.RestingUntil = &until
		}
		if entry, ok := entries[key]; ok {
			row.Order = order[key]
			row.State = ComboPreviewStateFallback
			if row.Order == 1 {
				row.State = ComboPreviewStateSelected
			}
			row.TargetEffort = entry.Effort.Target
			row.EffectiveEffort = entry.Effort.Effective
			row.EffortForced = entry.Effort.Forced
			row.EffortOmitted = entry.Effort.Omitted
		} else {
			row.SkipReason = skipped[key]
			if row.SkipReason == "" {
				row.SkipReason = plan.Reason
			}
		}
		preview.Rows = append(preview.Rows, row)
	}
	return preview
}
