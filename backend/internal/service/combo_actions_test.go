package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestComboDuplicateKeepsEverySettingUnderAFreeKey(t *testing.T) {
	combo := comboRuntimeTestModel()
	combo.DisplayName, combo.SystemInstruction, combo.DefaultEffort = "Work", "Be brief.", ComboEffortHigh
	combo.Targets[0].EffortOverride, combo.Targets[1].ExcludedAccountIDs = ComboEffortMax, []int64{10201}
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 1, 102: 2})
	ctx := context.Background()

	first, err := svc.Duplicate(ctx, combo.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"asisten-kerja-copy", "Work copy", ComboStatusDraft}, []string{first.ComboKey, first.DisplayName, first.Status})
	require.Equal(t, []string{"Be brief.", ComboEffortHigh}, []string{first.SystemInstruction, first.DefaultEffort})
	require.Equal(t, ComboEffortMax, first.Targets[0].EffortOverride)
	require.Equal(t, []int64{10201}, first.Targets[1].ExcludedAccountIDs)

	second, err := svc.Duplicate(ctx, combo.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"asisten-kerja-copy-2", "Work copy 2"}, []string{second.ComboKey, second.DisplayName})
	original, err := svc.GetByKey(ctx, combo.ComboKey)
	require.NoError(t, err)
	require.Equal(t, []any{ComboStatusActive, int64(3)}, []any{original.Status, original.Revision})
}

func TestComboForceTargetAcceptsOnlyModelsOfTheCombo(t *testing.T) {
	combo := comboRuntimeTestModel()
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 1, 102: 1})
	ctx := context.Background()

	_, err := svc.ForceTarget(ctx, combo.ID, ComboTargetKey{GroupID: 101, ModelID: "model-b"}, 3)
	require.ErrorIs(t, err, ErrComboInvalid)
	forced, err := svc.ForceTarget(ctx, combo.ID, ComboTargetKey{GroupID: 102, ModelID: "MODEL-B"}, 3)
	require.NoError(t, err)
	require.Equal(t, "model-b", forced.ForcedModelID)
	_, err = svc.ForceTarget(ctx, combo.ID, ComboTargetKey{}, 3)
	require.ErrorIs(t, err, ErrComboConflict)
	released, err := svc.ForceTarget(ctx, combo.ID, ComboTargetKey{}, 4)
	require.NoError(t, err)
	require.Zero(t, released.ForcedGroupID)
}

func TestComboPreviewShowsForcedModelAndFixedEffort(t *testing.T) {
	combo := comboTestModel()
	combo.ForcedGroupID, combo.ForcedModelID = 102, "vision-model"
	combo.Targets[1].EffortOverride = ComboEffortHigh
	now := time.Now()
	request := ComboRequest{AccessGroupID: 11, Endpoint: CompositeRouteEndpointMessages, RequestedEffort: ComboEffortMax}
	candidates := comboTestCandidates()

	row := buildComboPreview(combo, request, candidates, ResolveComboPlan(combo, request, candidates, now)).Rows[1]
	require.Equal(t, ComboPreviewStateSelected, row.State)
	require.True(t, row.Forced)
	require.True(t, row.EffortForced)
	require.Equal(t, []string{ComboEffortMax, ComboEffortHigh}, []string{row.TargetEffort, row.EffectiveEffort})

	key := ComboTargetKey{GroupID: 102, ModelID: "vision-model"}
	resting := candidates[key]
	resting.RestingUntil = now.Add(time.Minute)
	candidates[key] = resting
	preview := buildComboPreview(combo, request, candidates, ResolveComboPlan(combo, request, candidates, now))
	require.Equal(t, ComboPreviewStateSelected, preview.Rows[0].State)
	require.Equal(t, ComboSkipReasonResting, preview.Rows[1].SkipReason)
	require.True(t, preview.Rows[1].Forced)
}

func TestComboPreviewListsEveryEffortLevelOnEveryAPI(t *testing.T) {
	combo := comboRuntimeTestModel()
	combo.Targets[0].EffortLevels = []string{ComboEffortMinimal, ComboEffortHigh}
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 1, 102: 1})
	for _, endpoint := range []string{CompositeRouteEndpointMessages, CompositeRouteEndpointChatCompletions, CompositeRouteEndpointResponses} {
		preview, err := svc.PreviewPlan(context.Background(), combo, ComboRequest{Endpoint: endpoint, RequestedEffort: ComboEffortMinimal})
		require.NoError(t, err)
		require.Equal(t, []string{ComboEffortMinimal, ComboEffortHigh}, preview.Rows[0].EffortLevels, endpoint)
		require.Equal(t, endpoint == CompositeRouteEndpointMessages, preview.Rows[0].EffortOmitted, endpoint)
	}
}
