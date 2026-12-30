package service

import (
	"context"
	"strings"
	"time"
)

type ComboRoutePlan struct {
	Combo          *ComboModel
	ComboKey       string
	Revision       int64
	Endpoint       string
	Entries        []ComboPlanEntry
	Skipped        []ComboPlanSkip
	Rejected       bool
	Reason         string
	MediaUsed      []string
	RestingSkipped []ComboPlanEntry
}

func (p ComboRoutePlan) FirstTarget() (ComboTarget, bool) {
	if len(p.Entries) == 0 {
		return ComboTarget{}, false
	}
	return p.Entries[0].Target, true
}

func (p ComboRoutePlan) ContainsTarget(target ComboTarget) bool {
	for _, entry := range p.Entries {
		if entry.Target.GroupID == target.GroupID && strings.EqualFold(entry.Target.ModelID, target.ModelID) {
			return true
		}
	}
	return false
}

type ComboPlanRequest struct {
	ComboKey        string
	Endpoint        string
	AccessGroupID   int64
	HasImage        bool
	HasVideo        bool
	RequestedEffort string
	CanUseGroup     func(ctx context.Context, group *Group) bool
	Now             time.Time
}

type ComboPlanBuilder struct {
	service *ComboService
}

func NewComboPlanBuilder(service *ComboService) *ComboPlanBuilder {
	return &ComboPlanBuilder{service: service}
}

func (b *ComboPlanBuilder) Rebuild(ctx context.Context, req ComboPlanRequest) (ComboRoutePlan, error) {
	plan := ComboRoutePlan{ComboKey: req.ComboKey, Endpoint: req.Endpoint}
	if b == nil || b.service == nil {
		plan.Rejected = true
		plan.Reason = ComboSkipReasonComboInactive
		return plan, nil
	}
	snapshot, err := b.service.LoadConfigSnapshot(ctx, req.ComboKey)
	if err != nil {
		if err == ErrComboNotFound {
			plan.Rejected = true
			plan.Reason = ComboSkipReasonComboInactive
			return plan, nil
		}
		return plan, err
	}
	now := req.Now
	if now.IsZero() {
		now = b.service.nowTime()
	}
	combo := snapshot.Combo
	plan.Combo = combo
	plan.Revision = snapshot.Revision

	candidates, err := b.buildCandidates(ctx, combo, now)
	if err != nil {
		return plan, err
	}
	resolved := ResolveComboPlan(combo, ComboRequest{
		AllowedGroups:   comboAllowedGroups(ctx, candidates, req),
		Endpoint:        req.Endpoint,
		AccessGroupID:   req.AccessGroupID,
		HasImage:        req.HasImage,
		HasVideo:        req.HasVideo,
		RequestedEffort: req.RequestedEffort,
	}, candidates, now)

	plan.MediaUsed = resolved.MediaUsed
	plan.Rejected = resolved.Rejected
	plan.Reason = resolved.Reason
	plan.Entries = resolved.Entries
	plan.Skipped = resolved.Skipped
	for _, skip := range resolved.Skipped {
		if skip.Reason != ComboSkipReasonResting {
			continue
		}
		plan.RestingSkipped = append(plan.RestingSkipped, ComboPlanEntry{
			Target:  skip.Target,
			Resting: true,
		})
	}
	return plan, nil
}

func comboAllowedGroups(ctx context.Context, candidates map[ComboTargetKey]ComboTargetCandidate, req ComboPlanRequest) map[int64]bool {
	if req.CanUseGroup == nil {
		return nil
	}
	allowed := make(map[int64]bool, len(candidates))
	for _, candidate := range candidates {
		if candidate.Group == nil {
			continue
		}
		groupID := candidate.Group.ID
		if _, checked := allowed[groupID]; !checked {
			allowed[groupID] = req.CanUseGroup(ctx, candidate.Group)
		}
	}
	return allowed
}

func (b *ComboPlanBuilder) buildCandidates(ctx context.Context, combo *ComboModel, now time.Time) (map[ComboTargetKey]ComboTargetCandidate, error) {
	resolver := NewComboPlanResolver(b.service.groupRepo, b.service.accountRepo, b.service.routeRepo)
	candidates, err := resolver.BuildCandidateMap(ctx, combo, now)
	if err != nil {
		return nil, err
	}
	for key, candidate := range candidates {
		if until, resting := b.service.ComboRestUntil(ctx, candidate.Target.GroupID, candidate.Target.ModelID); resting {
			candidate.RestingUntil = until
			candidates[key] = candidate
		}
	}
	return candidates, nil
}
