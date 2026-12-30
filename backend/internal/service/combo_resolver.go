package service

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
)

const (
	ComboSkipReasonComboInactive     = "combo_inactive"
	ComboSkipReasonGroupNotAllowed   = "group_not_allowed"
	ComboSkipReasonModelNotAllowed   = "model_not_allowed"
	ComboSkipReasonEndpoint          = "endpoint_not_supported"
	ComboSkipReasonMessagesDispatch  = "messages_dispatch_disabled"
	ComboSkipReasonNoReadyAccounts   = "no_ready_accounts"
	ComboSkipReasonVisionUnsupported = "vision_unsupported"
	ComboSkipReasonVideoUnsupported  = "video_unsupported"
	ComboSkipReasonVideoEndpoint     = "video_endpoint_unsupported"
	ComboSkipReasonReasoningRequired = "reasoning_level_required"
	ComboSkipReasonResting           = "resting"
	ComboSkipReasonComboMediaDenied  = "combo_media_denied"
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
	Endpoints              []string
	SupportsVision         bool
	VideoEndpoints         []string
	VideoPaths             []string
	EffortLevels           []string
	EffortLevelsByEndpoint map[string][]string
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
	Target       ComboTarget
	Group        *Group
	AccountIDs   []int64
	Effort       ComboEffortDecision
	Resting      bool
	RestingUntil time.Time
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

	var restingEntries []ComboPlanEntry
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
			reason := ComboSkipReasonEndpoint
			if comboMessagesDispatchDisabled(candidate.Group, req.Endpoint) {
				reason = ComboSkipReasonMessagesDispatch
			}
			plan.Skipped = append(plan.Skipped, ComboPlanSkip{Target: target, Reason: reason})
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
		if effort.Skip {
			plan.Skipped = append(plan.Skipped, ComboPlanSkip{Target: target, Reason: ComboSkipReasonReasoningRequired})
			continue
		}
		entry := ComboPlanEntry{Target: target, Group: candidate.Group, AccountIDs: candidate.ReadyAccountIDs, Effort: effort}
		if candidate.restingAt(now) {
			entry.Resting = true
			entry.RestingUntil = candidate.RestingUntil
			restingEntries = append(restingEntries, entry)
			plan.Skipped = append(plan.Skipped, ComboPlanSkip{Target: target, Reason: ComboSkipReasonResting})
			continue
		}
		plan.Entries = append(plan.Entries, entry)
	}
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

func ComboEffortLevelsForTarget(platform, model, endpoint string) []string {
	switch endpoint {
	case CompositeRouteEndpointMessages, CompositeRouteEndpointCountTokens:
		if levels := openAIComboEffortLevels(model); len(levels) > 0 {
			return slices.DeleteFunc(levels, func(level string) bool { return level == ComboEffortMinimal })
		}
		return claude.EffortLevelsForModel(model)
	case CompositeRouteEndpointResponses, CompositeRouteEndpointChatCompletions:
		if levels := openAIComboEffortLevels(model); len(levels) > 0 {
			return levels
		}
		return claude.EffortLevelsForModel(model)
	default:
		return nil
	}
}

func openAIComboEffortLevels(model string) []string {
	trimmed := strings.TrimSpace(model)
	if trimmed == "" {
		return nil
	}
	if !isOpenAICodexReasoningGPTModel(trimmed) {
		return nil
	}
	levels := []string{ComboEffortMinimal, ComboEffortLow, ComboEffortMedium, ComboEffortHigh, ComboEffortXHigh, ComboEffortMax}
	if !openAIComboSupportsMinimal(trimmed) {
		levels = levels[1:]
	}
	if usesLegacyOpenAIMaxEffort(trimmed) {
		levels = levels[:len(levels)-1]
	}
	return levels
}

func openAIComboSupportsMinimal(model string) bool {
	if openai.GPT62ModelID(model) != "" || openai.GPT63ModelID(model) != "" {
		return false
	}
	return !openai.IsGPT61SolModelSpelling(model) && !openai.IsGPT61TerraModelSpelling(model)
}
