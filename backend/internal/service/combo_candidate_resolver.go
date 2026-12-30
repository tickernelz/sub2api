package service

import (
	"context"
	"errors"
	"slices"
	"strings"
)

type ComboPlanResolver struct {
	groupRepo   GroupRepository
	accountRepo AccountRepository
	routeRepo   CompositeModelRouteRepository
	registry    *ModelRegistry
}

func NewComboPlanResolver(
	groupRepo GroupRepository,
	accountRepo AccountRepository,
	routeRepo CompositeModelRouteRepository,
	registry *ModelRegistry,
) *ComboPlanResolver {
	return &ComboPlanResolver{
		groupRepo:   groupRepo,
		accountRepo: accountRepo,
		routeRepo:   routeRepo,
		registry:    registry,
	}
}

func (r *ComboPlanResolver) BuildCandidateMap(ctx context.Context, combo *ComboModel) (map[ComboTargetKey]ComboTargetCandidate, error) {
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
		candidate := buildComboTargetCandidate(r.registry, target, group, accounts)
		out[ComboKeyForTarget(target)] = candidate
	}
	return out, nil
}

func buildComboTargetCandidate(registry *ModelRegistry, target ComboTarget, group *Group, accounts []Account) ComboTargetCandidate {
	candidate := ComboTargetCandidate{
		Target:         target,
		Group:          group,
		GroupPlatform:  group.Platform,
		GroupAllowlist: group.ModelAllowlist,
		Endpoints:      comboGroupEndpoints(group),
		VisionKnown:    true,
	}
	ready := 0
	visionSupported, videoSupported := 0, 0
	bridgesVideo := false
	videoCarriers := make(map[string]int, len(candidate.Endpoints))
	efforts := comboEffortAgreement{known: true}
	for i := range accounts {
		account := &accounts[i]
		if !comboAccountServesModel(group, account, target.ModelID) {
			continue
		}
		if target.excludesAccount(account.ID) || !account.IsSchedulable() {
			continue
		}
		ready++
		candidate.ReadyAccountIDs = append(candidate.ReadyAccountIDs, account.ID)
		model := comboAccountUpstreamModel(account, target.ModelID)
		capabilities := comboModelCapabilities(registry, target, account, model)
		efforts.add(capabilities)
		candidate.recordRegistryMatch(target, model, capabilities)
		if comboAccountSupportsImageInput(account, model, capabilities) {
			visionSupported++
		} else if capabilities.Image == nil {
			candidate.VisionKnown = false
		}
		if capabilities.Video != nil && *capabilities.Video {
			videoSupported++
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
	if ready == 0 {
		capabilities := comboModelCapabilities(registry, target, nil, target.ModelID)
		efforts.add(capabilities)
		candidate.recordRegistryMatch(target, target.ModelID, capabilities)
	}
	if target.EffortLevels != nil {
		efforts = comboEffortAgreement{known: true, levels: target.EffortLevels}
	}
	candidate.EffortKnown = efforts.known
	candidate.EffortLevelsByEndpoint = comboEffortLevelsByEndpoint(efforts.levels)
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
	case ready > 0 && videoSupported == ready:
		candidate.VideoEndpoints = candidate.VideoPaths
	case bridgesVideo:
		candidate.VideoEndpoints = []string{CompositeRouteEndpointResponses}
	}
	return candidate
}

// comboEffortAgreement keeps the levels every account accepts; one unknown account makes the whole answer unknown.
type comboEffortAgreement struct {
	known  bool
	seen   bool
	levels []string
}

func (a *comboEffortAgreement) add(capabilities ModelCapabilities) {
	switch {
	case !a.known:
	case !capabilities.EffortKnown:
		a.known, a.levels = false, nil
	case !a.seen:
		a.levels = slices.Clone(capabilities.EffortLevels)
	default:
		a.levels = slices.DeleteFunc(a.levels, func(level string) bool { return !slices.Contains(capabilities.EffortLevels, level) })
	}
	a.seen = true
}

func (c *ComboTargetCandidate) recordRegistryMatch(target ComboTarget, model string, capabilities ModelCapabilities) {
	c.RegistryModels = appendUnique(c.RegistryModels, capabilities.RegistryID)
	switch {
	case capabilities.EffortKnown:
	case target.RegistryModel != "" && capabilities.RegistryID == "":
		c.UnmatchedModels = appendUnique(c.UnmatchedModels, target.RegistryModel)
	default:
		c.UnmatchedModels = appendUnique(c.UnmatchedModels, model)
	}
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

func comboEffortLevelsByEndpoint(levels []string) map[string][]string {
	withoutMinimal := slices.DeleteFunc(slices.Clone(levels), func(level string) bool { return level == ComboEffortMinimal })
	return map[string][]string{
		CompositeRouteEndpointMessages:        withoutMinimal,
		CompositeRouteEndpointCountTokens:     withoutMinimal,
		CompositeRouteEndpointChatCompletions: levels,
		CompositeRouteEndpointResponses:       levels,
	}
}

// comboModelCapabilities follows the registry model picked by hand, then the matched registry model, then what the account's provider reported.
func comboModelCapabilities(registry *ModelRegistry, target ComboTarget, account *Account, model string) ModelCapabilities {
	if target.RegistryModel != "" {
		capabilities, _ := registry.Lookup(target.RegistryModel)
		return capabilities
	}
	return registry.Resolve(account, model).withDefaults(comboSyncedCapabilities(account, model))
}

func comboSyncedCapabilities(account *Account, model string) ModelCapabilities {
	metadata, ok := account.GetUpstreamModelMetadata(model)
	if !ok {
		return ModelCapabilities{}
	}
	capabilities := ModelCapabilities{EffortLevels: orderedEffortLevels(metadata.SupportedReasoningLevels)}
	capabilities.EffortKnown = len(capabilities.EffortLevels) > 0
	if len(metadata.InputModalities) > 0 {
		image := slices.Contains(metadata.InputModalities, ComboMediaImage)
		capabilities.Image = &image
	}
	return capabilities
}

func comboAccountSupportsImageInput(account *Account, model string, capabilities ModelCapabilities) bool {
	switch {
	case accountDeclaresImageInputModel(account, model),
		isOpenAIGPT6AstraModel(model) && isOfficialOpenAICodexAccount(account):
		return true
	case capabilities.Image != nil:
		return *capabilities.Image
	default:
		return accountCodexModelSupportsImageInput(account, model) || comboPlatformModelAssumesVision(account.Platform, model)
	}
}

func appendUnique(items []string, item string) []string {
	if item == "" || slices.Contains(items, item) {
		return items
	}
	return append(items, item)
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
