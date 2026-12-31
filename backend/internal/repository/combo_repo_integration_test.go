//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func newComboIntegrationModel(t *testing.T, repo service.ComboRepository, key string) *service.ComboModel {
	t.Helper()
	combo, err := repo.Create(context.Background(), &service.ComboModel{
		ComboKey: key, Status: service.ComboStatusActive, AllowVision: true, AccessGroupIDs: []int64{71},
		Targets: []service.ComboTarget{{GroupID: 71, ModelID: "model-a"}, {GroupID: 72, ModelID: "model-b"}},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.Exec(`DELETE FROM combo_attempt_events WHERE combo_id = $1`, combo.ID)
		_, _ = integrationDB.Exec(`DELETE FROM combo_models WHERE id = $1`, combo.ID)
	})
	return combo
}

func TestComboRepositoryKeepsOneWinnerForConcurrentEdits(t *testing.T) {
	ctx := context.Background()
	repo := NewComboRepository(integrationDB)
	combo := newComboIntegrationModel(t, repo, "integration-edit")

	first := *combo
	first.Targets = []service.ComboTarget{{GroupID: 72, ModelID: "model-b", VisionMode: "yes", VideoMode: "no", ExcludedAccountIDs: []int64{3, 8}}, {GroupID: 71, ModelID: "model-a"}}
	_, err := repo.Update(ctx, &first, combo.Revision)
	require.NoError(t, err)
	second := *combo
	_, err = repo.Update(ctx, &second, combo.Revision)
	require.ErrorIs(t, err, service.ErrComboConflict)

	saved, err := repo.LookupByKey(ctx, combo.ComboKey)
	require.NoError(t, err)
	require.Equal(t, "model-b", saved.Targets[0].ModelID)
	require.Equal(t, []string{"yes", "no"}, []string{saved.Targets[0].VisionMode, saved.Targets[0].VideoMode})
	require.Equal(t, []string{"auto", "auto"}, []string{saved.Targets[1].VisionMode, saved.Targets[1].VideoMode})
	require.Equal(t, [][]int64{{3, 8}, {}}, [][]int64{saved.Targets[0].ExcludedAccountIDs, saved.Targets[1].ExcludedAccountIDs})
	reopened, err := repo.Get(ctx, combo.ID)
	require.NoError(t, err)
	require.Equal(t, []int64{3, 8}, reopened.Targets[0].ExcludedAccountIDs)
	require.Greater(t, saved.Revision, combo.Revision)
}

func TestComboRepositoryStoresForcedTargetAndFixedEffort(t *testing.T) {
	ctx := context.Background()
	repo := NewComboRepository(integrationDB)
	combo := newComboIntegrationModel(t, repo, "integration-force")
	combo.Targets[1].EffortOverride = service.ComboEffortHigh
	saved, err := repo.Update(ctx, combo, combo.Revision)
	require.NoError(t, err)

	forced := service.ComboTargetKey{GroupID: 72, ModelID: "model-b"}
	_, err = repo.UpdateForcedTarget(ctx, combo.ID, forced, saved.Revision-1)
	require.ErrorIs(t, err, service.ErrComboConflict)
	_, err = repo.UpdateForcedTarget(ctx, combo.ID, forced, saved.Revision)
	require.NoError(t, err)
	routed, err := repo.LookupByKey(ctx, combo.ComboKey)
	require.NoError(t, err)
	target, ok := routed.ForcedTarget()
	require.True(t, ok)
	require.Equal(t, service.ComboEffortHigh, target.EffortOverride)
	require.Equal(t, saved.Revision+1, routed.Revision)

	disabled, err := repo.UpdateStatus(ctx, combo.ID, service.ComboStatusDisabled, routed.Revision)
	require.NoError(t, err)
	require.Equal(t, []any{service.ComboStatusDisabled, "model-b"}, []any{disabled.Status, disabled.ForcedModelID})
	_, err = repo.UpdateForcedTarget(ctx, 0, forced, 1)
	require.ErrorIs(t, err, service.ErrComboNotFound)
}

func TestComboRepositoryReservesDeletedAliasesAndHidesThem(t *testing.T) {
	ctx := context.Background()
	repo := NewComboRepository(integrationDB)
	combo := newComboIntegrationModel(t, repo, "integration-deleted")

	visible, err := repo.ListActiveAliasesForGroup(ctx, 71)
	require.NoError(t, err)
	require.Contains(t, visible, service.ComboAliasInfo{ComboKey: combo.ComboKey, Status: service.ComboStatusActive})
	other, err := repo.ListActiveAliasesForGroup(ctx, 99)
	require.NoError(t, err)
	require.Empty(t, other)

	require.NoError(t, repo.SoftDelete(ctx, combo.ID))
	reserved, err := repo.ListReservedAliases(ctx)
	require.NoError(t, err)
	require.Contains(t, reserved, combo.ComboKey)
	used, err := repo.AliasUsedByModel(ctx, combo.ComboKey)
	require.NoError(t, err)
	require.False(t, used)
}

func TestComboRepositoryAggregatesAttempts(t *testing.T) {
	ctx := context.Background()
	repo := NewComboRepository(integrationDB)
	combo := newComboIntegrationModel(t, repo, "integration-metrics")
	for _, event := range []service.ComboAttemptEvent{
		{RequestID: "r1", GroupID: 71, ModelID: "model-a", Outcome: "success", DurationMs: 100, FirstTokenMs: 40},
		{RequestID: "r2", GroupID: 71, ModelID: "model-a", Outcome: "failure", ErrorClass: "account", DurationMs: 5},
		{RequestID: "r2", GroupID: 72, ModelID: "model-b", Outcome: "success", DurationMs: 300},
		{RequestID: "r3", GroupID: 71, ModelID: "model-a", Outcome: "failure", ErrorClass: "transient", DurationMs: 5},
		{RequestID: "r3", GroupID: 72, ModelID: "model-b", Outcome: "failure", ErrorClass: "timeout", DurationMs: 5},
		{RequestID: "r4", GroupID: 71, ModelID: "model-a", Outcome: "failure", ErrorClass: "canceled", DurationMs: 5},
	} {
		event.ComboID, event.ComboKey, event.APIType = combo.ID, combo.ComboKey, "messages"
		require.NoError(t, repo.InsertAttemptEvent(ctx, &event))
	}
	query := service.ComboDiagnosticsQuery{
		ComboID: combo.ID, Since: time.Now().UTC().Add(-time.Hour).Truncate(time.Minute), Bucket: 150 * time.Second,
	}
	report, err := repo.AggregateAttempts(ctx, query)
	require.NoError(t, err)

	require.Equal(t, service.ComboDiagnosticsTotals{Requests: 4, Succeeded: 2, Canceled: 1, Fallbacks: 2}, report.Totals)
	require.Len(t, report.Targets, 2)
	first, second := report.Targets[0], report.Targets[1]
	require.Equal(t, "model-a", first.ModelID)
	require.InDelta(t, 1.0/3, *first.SuccessRate, 0.001)
	require.InDelta(t, 100, *first.LatencyP50Ms, 0.001)
	require.InDelta(t, 40, *first.FirstTokenP50, 0.001)
	require.Equal(t, map[string]int64{"account": 1, "transient": 1, "canceled": 1}, first.Errors)
	require.Equal(t, "transient", first.LastErrorClass)
	require.Equal(t, int64(2), first.FallbackOut)
	require.Zero(t, first.FallbackIn)
	require.Equal(t, int64(2), second.FallbackIn)
	require.Nil(t, second.FirstTokenP50)
	require.Len(t, report.RecentErrors, 3)

	var requests, failed int64
	for _, point := range report.Trend {
		requests += point.Requests
		failed += point.Failed
	}
	require.Equal(t, int64(4), requests)
	require.Equal(t, int64(1), failed)

	query.Endpoint = "responses"
	filtered, err := repo.AggregateAttempts(ctx, query)
	require.NoError(t, err)
	require.Zero(t, filtered.Totals.Requests)

	require.NoError(t, repo.DeleteAttemptEventsBefore(ctx, time.Now().Add(time.Minute)))
	query.Endpoint = ""
	emptied, err := repo.AggregateAttempts(ctx, query)
	require.NoError(t, err)
	require.Zero(t, emptied.Totals.Requests)
}
