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
	bridgesVideo := false
	videoCarriers := make(map[string]int, len(candidate.Endpoints))
	for i := range accounts {
		account := &accounts[i]
		if !comboAccountServesModel(group, account, target.ModelID) {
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
			bridgesVideo = true
		}
		for _, endpoint := range candidate.Endpoints {
			if comboAccountForwardsVideoUnchanged(account, endpoint) {
				videoCarriers[endpoint]++
			}
		}
	}
	candidate.ReadyAccounts = ready
	switch target.VisionMode {
	case ComboCapabilityYes, ComboCapabilityNo:
		candidate.SupportsVision = target.VisionMode == ComboCapabilityYes
	default:
		candidate.SupportsVision = ready > 0 && visionSupported == ready
	}
	for _, endpoint := range candidate.Endpoints {
		if ready > 0 && videoCarriers[endpoint] == ready || bridgesVideo && endpoint == CompositeRouteEndpointResponses {
			candidate.VideoPaths = append(candidate.VideoPaths, endpoint)
		}
	}
	switch {
	case target.VideoMode == ComboCapabilityNo:
	case target.VideoMode == ComboCapabilityYes && ready == 0:
		candidate.VideoEndpoints = candidate.Endpoints
	case target.VideoMode == ComboCapabilityYes:
		candidate.VideoEndpoints = candidate.VideoPaths
	case bridgesVideo:
		candidate.VideoEndpoints = []string{CompositeRouteEndpointResponses}
	}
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
		if ComboEndpointSupportsTargetPlatform(group.Platform, endpoint) && !comboMessagesDispatchDisabled(group, endpoint) {
			endpoints = append(endpoints, endpoint)
		}
	}
	return endpoints
}

func comboMessagesDispatchDisabled(group *Group, endpoint string) bool {
	if group == nil || group.AllowMessagesDispatch || group.Platform != PlatformOpenAI {
		return false
	}
	return endpoint == CompositeRouteEndpointMessages || endpoint == CompositeRouteEndpointCountTokens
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

func comboAccountSupportsImageInput(account *Account, requestedModel string) bool {
	model := account.GetMappedModel(requestedModel)
	if accountCodexModelSupportsImageInput(account, model) {
		return true
	}
	if account.IsOpenAICompatible() {
		return false
	}
	if metadata, ok := account.GetUpstreamModelMetadata(model); ok && len(metadata.InputModalities) > 0 {
		return false
	}
	return comboPlatformModelAssumesVision(account.Platform, model)
}

func comboPlatformModelAssumesVision(platform, model string) bool {
	if platform != PlatformGemini && platform != PlatformAntigravity {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(model))
	return strings.HasPrefix(lower, "gemini-") || strings.HasPrefix(lower, "claude-") || strings.HasPrefix(lower, "imagen-")
}

func comboAccountForwardsVideoUnchanged(account *Account, endpoint string) bool {
	if account.Type != AccountTypeAPIKey || account.IsGrok() {
		return false
	}
	inbound := APIProtocolAnthropic
	switch endpoint {
	case CompositeRouteEndpointChatCompletions:
		inbound = APIProtocolChatCompletions
	case CompositeRouteEndpointResponses:
		inbound = APIProtocolResponses
	}
	if account.Platform == PlatformAnthropic {
		return inbound == APIProtocolAnthropic
	}
	if !account.IsOpenAICompatible() {
		return false
	}
	if account.routesByModel() {
		return account.GetAPIProtocol() == inbound
	}
	return resolveUpstreamProtocol(account, inbound, "", nil) == inbound
}
