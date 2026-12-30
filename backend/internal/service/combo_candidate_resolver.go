package service

import (
	"context"
	"errors"
	"strings"
	"time"
)

type ComboPlanResolver struct {
	groupRepo   GroupRepository
	accountRepo AccountRepository
	routeRepo   CompositeModelRouteRepository
}

func NewComboPlanResolver(
	groupRepo GroupRepository,
	accountRepo AccountRepository,
	routeRepo CompositeModelRouteRepository,
) *ComboPlanResolver {
	return &ComboPlanResolver{
		groupRepo:   groupRepo,
		accountRepo: accountRepo,
		routeRepo:   routeRepo,
	}
}

func (r *ComboPlanResolver) BuildCandidateMap(ctx context.Context, combo *ComboModel, now time.Time) (map[ComboTargetKey]ComboTargetCandidate, error) {
	out := make(map[ComboTargetKey]ComboTargetCandidate)
	if r == nil || combo == nil {
		return out, nil
	}
	groups := make(map[int64]*Group)
	accountsByGroup := make(map[int64][]Account)

	loadGroup := func(groupID int64) (*Group, error) {
		if group, ok := groups[groupID]; ok {
			return group, nil
		}
		if r.groupRepo == nil {
			return nil, nil
		}
		group, err := r.groupRepo.GetByIDLite(ctx, groupID)
		if err != nil && !errors.Is(err, ErrGroupNotFound) {
			return nil, err
		}
		groups[groupID] = group
		return group, nil
	}
	loadAccounts := func(groupID int64) ([]Account, error) {
		if accounts, ok := accountsByGroup[groupID]; ok {
			return accounts, nil
		}
		if r.accountRepo == nil {
			return nil, nil
		}
		accounts, err := r.accountRepo.ListSchedulableByGroupID(ctx, groupID)
		if err != nil {
			return nil, err
		}
		accountsByGroup[groupID] = accounts
		return accounts, nil
	}

	for _, target := range combo.Targets {
		group, err := loadGroup(target.GroupID)
		if err != nil {
			return nil, err
		}
		if group == nil || !group.IsActive() {
			continue
		}
		accounts, err := loadAccounts(target.GroupID)
		if err != nil {
			return nil, err
		}
		candidate := buildComboTargetCandidate(target, group, accounts, now)
		out[ComboKeyForTarget(target)] = candidate
	}
	return out, nil
}

func buildComboTargetCandidate(target ComboTarget, group *Group, accounts []Account, now time.Time) ComboTargetCandidate {
	candidate := ComboTargetCandidate{
		Target:         target,
		Group:          group,
		GroupPlatform:  group.Platform,
		GroupAllowlist: group.ModelAllowlist,
		Endpoints:      comboGroupEndpoints(group),
	}
	ready := 0
	visionSupported := 0
	videoSupported := 0
	for i := range accounts {
		account := &accounts[i]
		if !account.IsModelSupported(target.ModelID) {
			continue
		}
		if !account.IsSchedulable() {
			continue
		}
		ready++
		candidate.ReadyAccountIDs = append(candidate.ReadyAccountIDs, account.ID)
		if comboAccountSupportsImageInput(account, target.ModelID) {
			visionSupported++
		}
		if account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityCodexVideoRead) {
			videoSupported++
		}
	}
	candidate.ReadyAccounts = ready
	candidate.SupportsVision = ready > 0 && visionSupported == ready
	candidate.SupportsVideoRead = videoSupported > 0
	candidate.EffortLevelsByEndpoint = comboEffortLevelsByEndpoint(group.Platform, target.ModelID)
	return candidate
}

func comboGroupEndpoints(group *Group) []string {
	if group == nil {
		return nil
	}
	endpoints := make([]string, 0, 4)
	for _, endpoint := range []string{
		CompositeRouteEndpointMessages,
		CompositeRouteEndpointCountTokens,
		CompositeRouteEndpointChatCompletions,
		CompositeRouteEndpointResponses,
	} {
		if ComboEndpointSupportsTargetPlatform(group.Platform, endpoint) {
			endpoints = append(endpoints, endpoint)
		}
	}
	return endpoints
}

func comboEffortLevelsByEndpoint(platform, model string) map[string][]string {
	levels := make(map[string][]string, 4)
	for _, endpoint := range []string{
		CompositeRouteEndpointMessages,
		CompositeRouteEndpointCountTokens,
		CompositeRouteEndpointChatCompletions,
		CompositeRouteEndpointResponses,
	} {
		if items := ComboEffortLevelsForTarget(platform, model, endpoint); len(items) > 0 {
			levels[endpoint] = items
		}
	}
	return levels
}

func comboAccountSupportsImageInput(account *Account, model string) bool {
	if account == nil {
		return false
	}
	if !account.IsOpenAICompatible() {
		return comboPlatformModelAssumesVision(account.Platform, model)
	}
	return accountCodexModelSupportsImageInput(account, model)
}

func comboPlatformModelAssumesVision(platform, model string) bool {
	lower := strings.ToLower(strings.TrimSpace(model))
	if lower == "" {
		return false
	}
	switch platform {
	case PlatformAnthropic:
		return strings.HasPrefix(lower, "claude-")
	case PlatformGemini, PlatformAntigravity:
		return strings.HasPrefix(lower, "gemini-") || strings.HasPrefix(lower, "claude-") || strings.HasPrefix(lower, "imagen-")
	default:
		return false
	}
}
