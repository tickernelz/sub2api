package service

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func comboTestModel() *ComboModel {
	return &ComboModel{
		ID:             7,
		ComboKey:       "asisten-kerja",
		Status:         ComboStatusActive,
		DefaultEffort:  ComboEffortMax,
		AllowVision:    true,
		AllowVideoRead: true,
		AccessGroupIDs: []int64{11},
		Targets: []ComboTarget{
			{ID: 1, Position: 1, GroupID: 101, ModelID: "text-only-model"},
			{ID: 2, Position: 2, GroupID: 102, ModelID: "vision-model"},
			{ID: 3, Position: 3, GroupID: 103, ModelID: "video-model"},
		},
	}
}

func comboTestCandidates() map[ComboTargetKey]ComboTargetCandidate {
	return map[ComboTargetKey]ComboTargetCandidate{
		{GroupID: 101, ModelID: "text-only-model"}: {
			Target:        ComboTarget{ID: 1, Position: 1, GroupID: 101, ModelID: "text-only-model"},
			GroupPlatform: PlatformAnthropic,
			ReadyAccounts: 10,
			EffortLevels:  []string{"low", "medium", "high", "max"},
		},
		{GroupID: 102, ModelID: "vision-model"}: {
			Target:         ComboTarget{ID: 2, Position: 2, GroupID: 102, ModelID: "vision-model"},
			GroupPlatform:  PlatformOpenAI,
			ReadyAccounts:  4,
			SupportsVision: true,
			EffortLevels:   []string{"low", "medium", "high", "xhigh", "max"},
		},
		{GroupID: 103, ModelID: "video-model"}: {
			Target:         ComboTarget{ID: 3, Position: 3, GroupID: 103, ModelID: "video-model"},
			GroupPlatform:  PlatformOpenAI,
			ReadyAccounts:  2,
			SupportsVision: true,
			VideoEndpoints: []string{CompositeRouteEndpointMessages},
			EffortLevels:   []string{"minimal", "low", "medium", "high", "xhigh", "max"},
		},
	}
}

func TestResolveComboPlanTextUsesFirstTarget(t *testing.T) {
	now := time.Now()
	plan := ResolveComboPlan(comboTestModel(), ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointMessages}, comboTestCandidates(), now)
	target, ok := plan.FirstTarget()
	require.True(t, ok)
	require.Equal(t, int64(101), target.GroupID)
	require.Equal(t, "text-only-model", target.ModelID)
	require.Equal(t, int64(101), plan.Entries[0].Target.GroupID)
	require.Len(t, plan.Entries, 3)
	require.Equal(t, ComboEffortMax, plan.Entries[0].Effort.Effective)
}

func TestResolveComboPlanImageSkipsTextOnlyTarget(t *testing.T) {
	plan := ResolveComboPlan(comboTestModel(), ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointMessages, HasImage: true}, comboTestCandidates(), time.Now())
	target, ok := plan.FirstTarget()
	require.True(t, ok)
	require.Equal(t, "vision-model", target.ModelID)
	reasons := make(map[string]bool, len(plan.Skipped))
	for _, skip := range plan.Skipped {
		reasons[skip.Reason] = true
	}
	require.True(t, reasons[ComboSkipReasonVisionUnsupported])
}

func TestResolveComboPlanImageAndVideoNeedsVideoTarget(t *testing.T) {
	plan := ResolveComboPlan(comboTestModel(), ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointMessages, HasImage: true, HasVideo: true}, comboTestCandidates(), time.Now())
	target, ok := plan.FirstTarget()
	require.True(t, ok)
	require.Equal(t, "video-model", target.ModelID)
	require.Len(t, plan.Entries, 1)
}

func TestResolveComboPlanRejectsVideoWhenComboDisallows(t *testing.T) {
	combo := comboTestModel()
	combo.AllowVideoRead = false
	plan := ResolveComboPlan(combo, ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointMessages, HasVideo: true}, comboTestCandidates(), time.Now())
	require.True(t, plan.Rejected)
	require.Equal(t, ComboSkipReasonComboMediaDenied, plan.Reason)
	require.Empty(t, plan.Entries)
}

func TestResolveComboPlanRejectsGroupOutOfScope(t *testing.T) {
	plan := ResolveComboPlan(comboTestModel(), ComboRequest{AccessGroupID: 999, Endpoint: CompositeRouteEndpointMessages}, comboTestCandidates(), time.Now())
	require.True(t, plan.Rejected)
	require.Equal(t, ComboSkipReasonGroupNotAllowed, plan.Reason)
}

func TestResolveComboPlanSkipsGroupModelAllowlistDenied(t *testing.T) {
	candidates := comboTestCandidates()
	candidate := candidates[ComboTargetKey{GroupID: 101, ModelID: "text-only-model"}]
	candidate.GroupAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"other-model"}}
	candidates[ComboTargetKey{GroupID: 101, ModelID: "text-only-model"}] = candidate
	plan := ResolveComboPlan(comboTestModel(), ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointMessages}, candidates, time.Now())
	target, ok := plan.FirstTarget()
	require.True(t, ok)
	require.Equal(t, "vision-model", target.ModelID)
}

func TestResolveComboPlanSkipsEndpointIncompatibleRow(t *testing.T) {
	candidates := comboTestCandidates()
	candidate := candidates[ComboTargetKey{GroupID: 101, ModelID: "text-only-model"}]
	candidate.Endpoints = []string{CompositeRouteEndpointResponses}
	candidates[ComboTargetKey{GroupID: 101, ModelID: "text-only-model"}] = candidate
	plan := ResolveComboPlan(comboTestModel(), ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointMessages}, candidates, time.Now())
	target, ok := plan.FirstTarget()
	require.True(t, ok)
	require.Equal(t, "vision-model", target.ModelID)
}

func TestResolveComboPlanNoReadyAccountsSkipsRow(t *testing.T) {
	candidates := comboTestCandidates()
	candidate := candidates[ComboTargetKey{GroupID: 101, ModelID: "text-only-model"}]
	candidate.ReadyAccounts = 0
	candidates[ComboTargetKey{GroupID: 101, ModelID: "text-only-model"}] = candidate
	plan := ResolveComboPlan(comboTestModel(), ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointMessages}, candidates, time.Now())
	target, ok := plan.FirstTarget()
	require.True(t, ok)
	require.Equal(t, "vision-model", target.ModelID)
	require.Equal(t, ComboSkipReasonNoReadyAccounts, plan.Skipped[0].Reason)
}

func TestResolveComboPlanRestingRowFallsThrough(t *testing.T) {
	now := time.Now()
	candidates := comboTestCandidates()
	candidate := candidates[ComboTargetKey{GroupID: 101, ModelID: "text-only-model"}]
	candidate.RestingUntil = now.Add(45 * time.Second)
	candidates[ComboTargetKey{GroupID: 101, ModelID: "text-only-model"}] = candidate
	plan := ResolveComboPlan(comboTestModel(), ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointMessages}, candidates, now)
	target, ok := plan.FirstTarget()
	require.True(t, ok)
	require.Equal(t, "vision-model", target.ModelID)
}

func TestResolveComboPlanAllRestingStillTriesInOrder(t *testing.T) {
	now := time.Now()
	candidates := comboTestCandidates()
	for key, candidate := range candidates {
		candidate.RestingUntil = now.Add(30 * time.Second)
		candidates[key] = candidate
	}
	plan := ResolveComboPlan(comboTestModel(), ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointMessages}, candidates, now)
	require.Len(t, plan.Entries, 3)
	target, ok := plan.FirstTarget()
	require.True(t, ok)
	require.Equal(t, int64(101), target.GroupID)
}

func TestResolveComboPlanEffortAdaptsPerTarget(t *testing.T) {
	now := time.Now()
	candidates := comboTestCandidates()
	first := candidates[ComboTargetKey{GroupID: 101, ModelID: "text-only-model"}]
	first.RestingUntil = now.Add(time.Minute)
	candidates[ComboTargetKey{GroupID: 101, ModelID: "text-only-model"}] = first
	second := candidates[ComboTargetKey{GroupID: 102, ModelID: "vision-model"}]
	second.EffortLevels = []string{"low", "medium", "high"}
	candidates[ComboTargetKey{GroupID: 102, ModelID: "vision-model"}] = second

	plan := ResolveComboPlan(comboTestModel(), ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointMessages}, candidates, now)
	require.Len(t, plan.Entries, 2)
	require.Equal(t, "vision-model", plan.Entries[0].Target.ModelID)
	require.Equal(t, ComboEffortMax, plan.Entries[0].Effort.Target)
	require.Equal(t, ComboEffortHigh, plan.Entries[0].Effort.Effective)
	require.Equal(t, "video-model", plan.Entries[1].Target.ModelID)
	require.Equal(t, ComboEffortMax, plan.Entries[1].Effort.Effective)
}

func TestResolveComboPlanEffortRecoversFullLevelOnLaterTarget(t *testing.T) {
	now := time.Now()
	candidates := comboTestCandidates()
	first := candidates[ComboTargetKey{GroupID: 101, ModelID: "text-only-model"}]
	first.EffortLevels = []string{"low", "medium", "high"}
	candidates[ComboTargetKey{GroupID: 101, ModelID: "text-only-model"}] = first

	plan := ResolveComboPlan(comboTestModel(), ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointMessages}, candidates, now)
	require.Len(t, plan.Entries, 3)
	require.Equal(t, ComboEffortHigh, plan.Entries[0].Effort.Effective)
	require.Equal(t, ComboEffortMax, plan.Entries[1].Effort.Effective)
}

func TestResolveComboPlanEffortPicksHighestUnderClientChoice(t *testing.T) {
	deferred := ResolveComboEffort("medium", []string{"low", "high"}, false)
	require.Equal(t, "low", deferred.Effective)
	exact := ResolveComboEffort("medium", []string{"low", "medium", "high"}, false)
	require.Equal(t, "medium", exact.Effective)
	skipped := ResolveComboEffort("minimal", []string{"low", "medium"}, true)
	require.True(t, skipped.Skip)
	omitted := ResolveComboEffort("minimal", []string{"low", "medium"}, false)
	require.True(t, omitted.Omitted)
	require.False(t, omitted.Skip)
	none := ResolveComboEffort("", []string{"high"}, false)
	require.Empty(t, none.Effective)
	require.False(t, none.Omitted)
}

func TestResolveComboPlanClientEffortOverridesDefault(t *testing.T) {
	plan := ResolveComboPlan(comboTestModel(), ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointMessages, RequestedEffort: "low"}, comboTestCandidates(), time.Now())
	require.Equal(t, "low", plan.Entries[0].Effort.Effective)
}

func TestValidateComboModelRejectsBadInput(t *testing.T) {
	base := func() *ComboModel {
		return &ComboModel{
			ComboKey: "asisten-kerja",
			Status:   ComboStatusDraft,
			Targets: []ComboTarget{
				{GroupID: 101, ModelID: "claude-sonnet-4-5"},
			},
			AccessGroupIDs: []int64{11},
		}
	}

	valid := base()
	require.NoError(t, ValidateComboModel(valid))
	require.Equal(t, 1, valid.Targets[0].Position)

	duplicate := base()
	duplicate.Targets = append(duplicate.Targets, ComboTarget{GroupID: 101, ModelID: "CLAUDE-SONNET-4-5"})
	require.True(t, errors.Is(ValidateComboModel(duplicate), ErrComboInvalid))

	selfAlias := base()
	selfAlias.Targets[0].ModelID = "asisten-kerja"
	require.True(t, errors.Is(ValidateComboModel(selfAlias), ErrComboInvalid))

	badAlias := base()
	badAlias.ComboKey = "Bad Alias"
	require.True(t, errors.Is(ValidateComboModel(badAlias), ErrComboInvalid))

	badEffort := base()
	badEffort.DefaultEffort = "turbo"
	require.True(t, errors.Is(ValidateComboModel(badEffort), ErrComboInvalid))

	noScope := base()
	noScope.AccessGroupIDs = nil
	require.True(t, errors.Is(ValidateComboModel(noScope), ErrComboInvalid))

	noTarget := base()
	noTarget.Targets = nil
	require.True(t, errors.Is(ValidateComboModel(noTarget), ErrComboInvalid))
}

func TestComboEffortLadderOrder(t *testing.T) {
	ladder := ComboEffortLadder()
	require.Equal(t, []string{"minimal", "low", "medium", "high", "xhigh", "max"}, ladder)
	for i := 0; i < len(ladder); i++ {
		for j := i + 1; j < len(ladder); j++ {
			require.Less(t, ComboEffortRank(ladder[i]), ComboEffortRank(ladder[j]), fmt.Sprintf("%s < %s", ladder[i], ladder[j]))
		}
	}
	require.Equal(t, 0, ComboEffortRank("auto"))
	require.Equal(t, 0, ComboEffortRank("off"))
}

func TestComboEndpointSupportsTargetPlatform(t *testing.T) {
	require.True(t, ComboEndpointSupportsTargetPlatform(PlatformAnthropic, CompositeRouteEndpointMessages))
	require.True(t, ComboEndpointSupportsTargetPlatform(PlatformOpenAI, CompositeRouteEndpointMessages))
	require.True(t, ComboEndpointSupportsTargetPlatform(PlatformAnthropic, CompositeRouteEndpointResponses))
	require.True(t, ComboEndpointSupportsTargetPlatform(PlatformOpenAI, CompositeRouteEndpointChatCompletions))
	require.False(t, ComboEndpointSupportsTargetPlatform("unknown-platform", CompositeRouteEndpointMessages))
}

func TestComboEffortLevelsForTarget(t *testing.T) {
	anthropicLevels := ComboEffortLevelsForTarget(PlatformAnthropic, "claude-opus-4-7", CompositeRouteEndpointMessages)
	require.Contains(t, anthropicLevels, "max")
	require.NotContains(t, anthropicLevels, "minimal")

	openAILevels := ComboEffortLevelsForTarget(PlatformOpenAI, "gpt-5.4", CompositeRouteEndpointResponses)
	require.NotEmpty(t, openAILevels)
	require.NotContains(t, openAILevels, "max")

	unknown := ComboEffortLevelsForTarget(PlatformOpenAI, "some-unknown-model", CompositeRouteEndpointResponses)
	require.Nil(t, unknown)
}

func TestResolveComboPlanExplainsVideoOnAnotherAPI(t *testing.T) {
	plan := ResolveComboPlan(comboTestModel(), ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointChatCompletions, HasVideo: true}, comboTestCandidates(), time.Now())
	require.Empty(t, plan.Entries)
	require.Equal(t, ComboSkipReasonVideoEndpoint, plan.Skipped[len(plan.Skipped)-1].Reason)
}

func TestValidateComboModelNormalizesCapabilityModes(t *testing.T) {
	combo := comboTestModel()
	combo.Targets[1].VisionMode = " YES "
	require.NoError(t, ValidateComboModel(combo))
	require.Equal(t, ComboCapabilityYes, combo.Targets[1].VisionMode)
	require.Equal(t, ComboCapabilityAuto, combo.Targets[0].VideoMode)
	combo.Targets[0].VideoMode = "sometimes"
	require.ErrorIs(t, ValidateComboModel(combo), ErrComboInvalid)
}
