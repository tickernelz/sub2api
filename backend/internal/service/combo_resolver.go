package service

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
)

const (
	ComboSkipReasonComboInactive      = "combo_inactive"
	ComboSkipReasonGroupNotAllowed    = "group_not_allowed"
	ComboSkipReasonModelNotAllowed    = "model_not_allowed"
	ComboSkipReasonEndpoint           = "endpoint_not_supported"
	ComboSkipReasonToolsNeedResponses = "tools_need_responses"
	ComboSkipReasonNoReadyAccounts    = "no_ready_accounts"
	ComboSkipReasonVisionUnsupported  = "vision_unsupported"
	ComboSkipReasonVideoUnsupported   = "video_unsupported"
	ComboSkipReasonVideoEndpoint      = "video_endpoint_unsupported"
	ComboSkipReasonReasoningRequired  = "reasoning_level_required"
	ComboSkipReasonResting            = "resting"
	ComboSkipReasonComboMediaDenied   = "combo_media_denied"
)

const (
	ComboMediaText  = "text"
	ComboMediaImage = "image"
	ComboMediaVideo = "video"
)

type ComboRequest struct {
	Endpoint        string
	AccessGroupID   int64
	HasImage        bool
	HasVideo        bool
	HasTools        bool
	RequestedEffort string
	AllowedGroups   map[int64]bool
}

func (r ComboRequest) RequiredMedia() []string {
	media := make([]string, 0, 2)
	if r.HasImage {
		media = append(media, ComboMediaImage)
	}
	if r.HasVideo {
		media = append(media, ComboMediaVideo)
	}
	if len(media) == 0 {
		return []string{ComboMediaText}
	}
	return media
}

type ComboTargetCandidate struct {
	Target                 ComboTarget
	Group                  *Group
	GroupPlatform          string
	GroupAllowlist         GroupModelAllowlist
	ReadyAccounts          int
	ReadyAccountIDs        []int64
	TotalAccounts          int
	ExcludedAccounts       int
	Endpoints              []string
	SupportsVision         bool
	VisionKnown            bool
	VideoEndpoints         []string
	VideoPaths             []string
	EffortLevels           []string
	EffortLevelsByEndpoint map[string][]string
	EffortKnown            bool
	RegistryModels         []string
	UnmatchedModels        []string
	UpstreamModels         []string
	ToolLimits             map[string]map[int64]ComboToolLimit
	ReasoningRequired      bool
	RestingUntil           time.Time
}

func (c ComboTargetCandidate) effortLevelsFor(endpoint string) []string {
	if len(c.EffortLevelsByEndpoint) > 0 {
		if levels, ok := c.EffortLevelsByEndpoint[endpoint]; ok {
			return levels
		}
	}
	return c.EffortLevels
}

func (c ComboTargetCandidate) supportsEndpoint(endpoint string) bool {
	if len(c.Endpoints) == 0 {
		return true
	}
	for _, item := range c.Endpoints {
		if item == endpoint || item == CompositeRouteEndpointAny {
			return true
		}
	}
	return false
}

func (c ComboTargetCandidate) restingAt(now time.Time) bool {
	return !c.RestingUntil.IsZero() && now.Before(c.RestingUntil)
}

type ComboEffortDecision struct {
	Target    string
	Effective string
	Forced    bool
	Omitted   bool
	Skip      bool
	Reason    string
}

func ResolveComboEffort(target string, supported []string, reasoningRequired bool) ComboEffortDecision {
	decision := ComboEffortDecision{Target: target}
	normalizedTarget := NormalizeComboEffort(target)
	if normalizedTarget == "" {
		return decision
	}
	decision.Target = normalizedTarget
	targetRank := ComboEffortRank(normalizedTarget)
	bestRank := 0
	bestLevel := ""
	for _, level := range supported {
		normalized := NormalizeComboEffort(level)
		if normalized == "" {
			continue
		}
		rank := ComboEffortRank(normalized)
		if rank > targetRank || rank <= bestRank {
			continue
		}
		bestRank = rank
		bestLevel = normalized
	}
	if bestLevel != "" {
		decision.Effective = bestLevel
		if bestLevel != normalizedTarget {
			decision.Reason = fmt.Sprintf("target %s adapted to %s", normalizedTarget, bestLevel)
		}
		return decision
	}
	decision.Omitted = true
	decision.Reason = fmt.Sprintf("no supported level at or below %s", normalizedTarget)
	if reasoningRequired {
		decision.Skip = true
	}
	return decision
}

type ComboPlanEntry struct {
	Target            ComboTarget
	Group             *Group
	AccountIDs        []int64
	AvoidedAccountIDs []int64
	UpstreamModels    []string
	Effort            ComboEffortDecision
	Forced            bool
	Resting           bool
	RestingUntil      time.Time
}

type ComboPlanSkip struct {
	Target ComboTarget
	Reason string
}

type ComboPlan struct {
	ComboKey  string
	Endpoint  string
	Entries   []ComboPlanEntry
	Skipped   []ComboPlanSkip
	Rejected  bool
	Reason    string
	MediaUsed []string
}

func (p ComboPlan) FirstTarget() (ComboTarget, bool) {
	if len(p.Entries) == 0 {
		return ComboTarget{}, false
	}
	return p.Entries[0].Target, true
}

func (p ComboPlan) TargetIDs() []int64 {
	ids := make([]int64, 0, len(p.Entries))
	for _, entry := range p.Entries {
		ids = append(ids, entry.Target.ID)
	}
	return ids
}

func ResolveComboPlan(
	combo *ComboModel,
	req ComboRequest,
	candidates map[ComboTargetKey]ComboTargetCandidate,
	now time.Time,
) ComboPlan {
	plan := ComboPlan{Endpoint: req.Endpoint, MediaUsed: req.RequiredMedia()}
	if combo == nil {
		plan.Rejected = true
		plan.Reason = ComboSkipReasonComboInactive
		return plan
	}
	plan.ComboKey = combo.ComboKey
	if !combo.Active() {
		plan.Rejected = true
		plan.Reason = ComboSkipReasonComboInactive
		return plan
	}
	if req.AccessGroupID > 0 && !combo.AllowsGroup(req.AccessGroupID) {
		plan.Rejected = true
		plan.Reason = ComboSkipReasonGroupNotAllowed
		return plan
	}
	if req.HasImage && !combo.AllowVision {
		plan.Rejected = true
		plan.Reason = ComboSkipReasonComboMediaDenied
		return plan
	}
	if req.HasVideo && !combo.AllowVideoRead {
		plan.Rejected = true
		plan.Reason = ComboSkipReasonComboMediaDenied
		return plan
	}

	targetEffort := strings.TrimSpace(req.RequestedEffort)
	if targetEffort == "" {
		targetEffort = combo.DefaultEffort
	}

	forced, hasForced := combo.ForcedTarget()
	var lastResort, restingEntries []ComboPlanEntry
	for _, target := range combo.Targets {
		candidate, ok := candidates[ComboTargetKey{GroupID: target.GroupID, ModelID: strings.ToLower(strings.TrimSpace(target.ModelID))}]
		if !ok {
			plan.Skipped = append(plan.Skipped, ComboPlanSkip{Target: target, Reason: ComboSkipReasonNoReadyAccounts})
			continue
		}
		if !candidate.groupAllowedFor(req) {
			plan.Skipped = append(plan.Skipped, ComboPlanSkip{Target: target, Reason: ComboSkipReasonGroupNotAllowed})
			continue
		}
		if !candidate.GroupAllowlist.Allows(target.ModelID) {
			plan.Skipped = append(plan.Skipped, ComboPlanSkip{Target: target, Reason: ComboSkipReasonModelNotAllowed})
			continue
		}
		if !candidate.supportsEndpoint(req.Endpoint) {
			plan.Skipped = append(plan.Skipped, ComboPlanSkip{Target: target, Reason: ComboSkipReasonEndpoint})
			continue
		}
		if req.HasVideo && !slices.Contains(candidate.VideoEndpoints, req.Endpoint) {
			reason := ComboSkipReasonVideoUnsupported
			if len(candidate.VideoEndpoints) > 0 {
				reason = ComboSkipReasonVideoEndpoint
			}
			plan.Skipped = append(plan.Skipped, ComboPlanSkip{Target: target, Reason: reason})
			continue
		}
		if req.HasImage && !candidate.SupportsVision {
			plan.Skipped = append(plan.Skipped, ComboPlanSkip{Target: target, Reason: ComboSkipReasonVisionUnsupported})
			continue
		}
		if candidate.ReadyAccounts <= 0 {
			plan.Skipped = append(plan.Skipped, ComboPlanSkip{Target: target, Reason: ComboSkipReasonNoReadyAccounts})
			continue
		}
		effort := ResolveComboEffort(targetEffort, candidate.effortLevelsFor(req.Endpoint), candidate.ReasoningRequired)
		if override := NormalizeComboEffort(target.EffortOverride); override != "" {
			effort = ComboEffortDecision{Target: effort.Target, Effective: override, Forced: true}
		}
		if effort.Skip {
			plan.Skipped = append(plan.Skipped, ComboPlanSkip{Target: target, Reason: ComboSkipReasonReasoningRequired})
			continue
		}
		entry := ComboPlanEntry{
			Target: target, Group: candidate.Group, AccountIDs: candidate.ReadyAccountIDs, UpstreamModels: candidate.UpstreamModels,
			Effort: effort, Forced: hasForced && ComboKeyForTarget(forced) == ComboKeyForTarget(target),
		}
		losesReasoning := false
		if limits := candidate.ToolLimits[req.Endpoint]; req.HasTools && len(limits) > 0 {
			entry.AccountIDs, entry.AvoidedAccountIDs, losesReasoning = splitComboToolAccounts(candidate.ReadyAccountIDs, limits)
			if len(entry.AccountIDs) == 0 {
				plan.Skipped = append(plan.Skipped, ComboPlanSkip{Target: target, Reason: ComboSkipReasonToolsNeedResponses})
				continue
			}
		}
		if losesReasoning {
			entry.Effort = ComboEffortDecision{Target: effort.Target, Effective: ComboEffortNone}
		}
		if candidate.restingAt(now) {
			entry.Resting = true
			entry.RestingUntil = candidate.RestingUntil
			restingEntries = append(restingEntries, entry)
			plan.Skipped = append(plan.Skipped, ComboPlanSkip{Target: target, Reason: ComboSkipReasonResting})
			continue
		}
		if losesReasoning && effort.Forced {
			lastResort = append(lastResort, entry)
			continue
		}
		if entry.Forced {
			plan.Entries = slices.Insert(plan.Entries, 0, entry)
			continue
		}
		plan.Entries = append(plan.Entries, entry)
	}
	plan.Entries = append(plan.Entries, lastResort...)
	if len(plan.Entries) == 0 && len(restingEntries) > 0 {
		plan.Entries = append(plan.Entries, restingEntries...)
		kept := plan.Skipped[:0]
		for _, skip := range plan.Skipped {
			if skip.Reason != ComboSkipReasonResting {
				kept = append(kept, skip)
			}
		}
		plan.Skipped = kept
	}
	return plan
}

type ComboTargetKey struct {
	GroupID int64
	ModelID string
}

func ComboKeyForTarget(target ComboTarget) ComboTargetKey {
	return ComboTargetKey{GroupID: target.GroupID, ModelID: strings.ToLower(strings.TrimSpace(target.ModelID))}
}

func (c ComboTargetCandidate) groupAllowedFor(req ComboRequest) bool {
	if req.AllowedGroups == nil {
		return true
	}
	allowed, ok := req.AllowedGroups[c.Target.GroupID]
	return ok && allowed
}

func ComboEndpointSupportsTargetPlatform(platform, endpoint string) bool {
	switch endpoint {
	case CompositeRouteEndpointMessages, CompositeRouteEndpointCountTokens:
		return comboPlatformSupportsAnthropicSurface(platform)
	case CompositeRouteEndpointChatCompletions:
		return domain.UsesOpenAIGateway(platform) || platform == PlatformAnthropic || platform == PlatformGemini || platform == PlatformAntigravity || platform == PlatformComposite
	case CompositeRouteEndpointResponses:
		return domain.UsesOpenAIGateway(platform) || platform == PlatformAnthropic || platform == PlatformGemini || platform == PlatformAntigravity || platform == PlatformComposite
	default:
		return true
	}
}

func comboPlatformSupportsAnthropicSurface(platform string) bool {
	switch platform {
	case PlatformAnthropic, PlatformGemini, PlatformAntigravity, PlatformComposite, PlatformOpenAI, PlatformGrok:
		return true
	default:
		return domain.UsesOpenAIGateway(platform)
	}
}
