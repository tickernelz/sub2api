package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeComboRepo struct {
	byKey     map[string]*ComboModel
	events    []*ComboAttemptEvent
	lookupErr error
}

func newFakeComboRepo(combos ...*ComboModel) *fakeComboRepo {
	repo := &fakeComboRepo{byKey: make(map[string]*ComboModel)}
	for _, combo := range combos {
		repo.put(combo)
	}
	return repo
}

func (r *fakeComboRepo) put(combo *ComboModel) {
	clone := *combo
	clone.Targets = append([]ComboTarget(nil), combo.Targets...)
	clone.AccessGroupIDs = append([]int64(nil), combo.AccessGroupIDs...)
	if clone.Revision == 0 {
		clone.Revision = 1
	}
	r.byKey[clone.ComboKey] = &clone
}

func (r *fakeComboRepo) List(context.Context, bool) ([]ComboSummary, error) { return nil, nil }

func (r *fakeComboRepo) Get(_ context.Context, id int64) (*ComboModel, error) {
	for _, combo := range r.byKey {
		if combo.ID == id {
			clone := *combo
			return &clone, nil
		}
	}
	return nil, ErrComboNotFound
}

func (r *fakeComboRepo) GetByKey(_ context.Context, comboKey string) (*ComboModel, error) {
	combo, ok := r.byKey[comboKey]
	if !ok {
		return nil, ErrComboNotFound
	}
	clone := *combo
	return &clone, nil
}

func (r *fakeComboRepo) LookupByKey(_ context.Context, comboKey string) (*ComboModel, error) {
	if r.lookupErr != nil {
		return nil, r.lookupErr
	}
	combo, ok := r.byKey[comboKey]
	if !ok {
		return nil, nil
	}
	clone := *combo
	clone.Targets = append([]ComboTarget(nil), combo.Targets...)
	clone.AccessGroupIDs = append([]int64(nil), combo.AccessGroupIDs...)
	return &clone, nil
}

func (r *fakeComboRepo) Create(_ context.Context, combo *ComboModel) (*ComboModel, error) {
	if _, taken := r.byKey[combo.ComboKey]; taken {
		return nil, ErrComboExists
	}
	r.put(combo)
	return combo, nil
}

func (r *fakeComboRepo) Update(_ context.Context, combo *ComboModel, expectedRevision int64) (*ComboModel, error) {
	current, ok := r.byKey[combo.ComboKey]
	if !ok {
		return nil, ErrComboNotFound
	}
	if current.Revision != expectedRevision {
		return nil, ErrComboConflict
	}
	updated := *combo
	updated.Revision = current.Revision + 1
	r.byKey[combo.ComboKey] = &updated
	return &updated, nil
}

func (r *fakeComboRepo) SoftDelete(_ context.Context, id int64) error {
	for key, combo := range r.byKey {
		if combo.ID == id {
			delete(r.byKey, key)
			return nil
		}
	}
	return ErrComboNotFound
}

func (r *fakeComboRepo) UpdateStatus(_ context.Context, id int64, status string, expectedRevision int64) (*ComboModel, error) {
	for _, combo := range r.byKey {
		if combo.ID != id {
			continue
		}
		if combo.Revision != expectedRevision {
			return nil, ErrComboConflict
		}
		combo.Status = status
		combo.Revision++
		return combo, nil
	}
	return nil, ErrComboNotFound
}

func (r *fakeComboRepo) UpdateForcedTarget(_ context.Context, id int64, forced ComboTargetKey, expectedRevision int64) (*ComboModel, error) {
	for _, combo := range r.byKey {
		if combo.ID != id {
			continue
		}
		if combo.Revision != expectedRevision {
			return nil, ErrComboConflict
		}
		combo.ForcedGroupID, combo.ForcedModelID = forced.GroupID, forced.ModelID
		combo.Revision++
		return combo, nil
	}
	return nil, ErrComboNotFound
}

func (r *fakeComboRepo) InsertAttemptEvent(_ context.Context, event *ComboAttemptEvent) error {
	clone := *event
	r.events = append(r.events, &clone)
	return nil
}

func (r *fakeComboRepo) AggregateAttempts(context.Context, ComboDiagnosticsQuery) (*ComboDiagnostics, error) {
	return &ComboDiagnostics{}, nil
}

func (r *fakeComboRepo) DeleteAttemptEventsBefore(context.Context, time.Time) error { return nil }

func (r *fakeComboRepo) ListReservedAliases(context.Context) ([]string, error) {
	aliases := make([]string, 0, len(r.byKey))
	for alias := range r.byKey {
		aliases = append(aliases, alias)
	}
	return aliases, nil
}

func (r *fakeComboRepo) AliasUsedByModel(context.Context, string) (bool, error) { return false, nil }

func (r *fakeComboRepo) ListActiveAliasesForGroup(_ context.Context, groupID int64) ([]ComboAliasInfo, error) {
	out := make([]ComboAliasInfo, 0)
	for _, combo := range r.byKey {
		if combo.Status != ComboStatusActive || !combo.AllowsGroup(groupID) {
			continue
		}
		out = append(out, ComboAliasInfo{ComboKey: combo.ComboKey, DisplayName: combo.DisplayName, Status: combo.Status})
	}
	return out, nil
}

func comboRuntimeTestModel() *ComboModel {
	return &ComboModel{
		ID:             9,
		ComboKey:       "asisten-kerja",
		Status:         ComboStatusActive,
		Revision:       3,
		ScopeAllGroups: true,
		Targets:        []ComboTarget{{ID: 1, Position: 1, GroupID: 101, ModelID: "model-a"}, {ID: 2, Position: 2, GroupID: 102, ModelID: "model-b"}},
		UpdatedAt:      time.Now(),
	}
}

func TestComboRetryPolicyTransientAllowsQuickRetryThenNextModel(t *testing.T) {
	failure := ComboAttemptFailure{StatusCode: 503, Duration: 900 * time.Millisecond}
	decision := DecideComboRetry(failure, 1, 3, 5*time.Second)
	require.Equal(t, ComboActionRetryModel, decision.Action)
	require.Equal(t, ComboErrorClassTransient, decision.ErrorClass)

	exhausted := DecideComboRetry(failure, 3, 3, 5*time.Second)
	require.Equal(t, ComboActionNextModel, exhausted.Action)
}

func TestComboRetryPolicySlowFailureSkipsSameModelRetry(t *testing.T) {
	failure := ComboAttemptFailure{StatusCode: 500, Duration: 6 * time.Second}
	decision := DecideComboRetry(failure, 1, 3, 5*time.Second)
	require.Equal(t, ComboActionNextModel, decision.Action)
	require.Contains(t, decision.Reason, "retry window")
}

func TestComboRetryPolicyRejectedAndTimeoutGoNextModel(t *testing.T) {
	require.Equal(t, ComboActionNextModel, DecideComboRetry(ComboAttemptFailure{StatusCode: 400, Duration: time.Second}, 1, 3, 5*time.Second).Action)
	require.Equal(t, ComboActionNextModel, DecideComboRetry(ComboAttemptFailure{StatusCode: 404, Duration: time.Second}, 1, 3, 5*time.Second).Action)
	require.Equal(t, ComboActionRetryModel, DecideComboRetry(ComboAttemptFailure{StatusCode: 504, Duration: time.Second}, 1, 3, 5*time.Second).Action)
}

func TestComboRetryPolicyAccountErrorsUseBudget(t *testing.T) {
	require.Equal(t, ComboActionRetryModel, DecideComboRetry(ComboAttemptFailure{StatusCode: 429, Duration: time.Second}, 1, 3, 5*time.Second).Action)
	require.Equal(t, ComboActionNextModel, DecideComboRetry(ComboAttemptFailure{StatusCode: 429, Duration: time.Second}, 3, 3, 5*time.Second).Action)
}

func TestComboRetryPolicyPartialOutputAndCancelStop(t *testing.T) {
	partial := DecideComboRetry(ComboAttemptFailure{StatusCode: 502, StreamStarted: true, Duration: time.Second}, 1, 3, 5*time.Second)
	require.Equal(t, ComboActionStopPartial, partial.Action)

	canceled := DecideComboRetry(ComboAttemptFailure{ClientCanceled: true}, 1, 3, 5*time.Second)
	require.Equal(t, ComboActionStopCanceled, canceled.Action)
}

func TestComboRetryPolicyRestAfterThreeConsecutiveFailures(t *testing.T) {
	svc := NewComboService(newFakeComboRepo(comboRuntimeTestModel()), nil, nil, nil)
	now := time.Date(2026, 12, 29, 13, 0, 0, 0, time.UTC)
	svc.nowFn = func() time.Time { return now }
	ctx := context.Background()

	until, rested := svc.ApplyComboTargetFailure(ctx, ComboTarget{GroupID: 101, ModelID: "model-a"})
	require.False(t, rested)
	require.True(t, until.IsZero())

	until, rested = svc.ApplyComboTargetFailure(ctx, ComboTarget{GroupID: 101, ModelID: "model-a"})
	require.False(t, rested)
	require.True(t, until.IsZero())

	until, rested = svc.ApplyComboTargetFailure(ctx, ComboTarget{GroupID: 101, ModelID: "model-a"})
	require.True(t, rested)
	require.Equal(t, now.Add(60*time.Second), until)

	restUntil, resting := svc.ComboRestUntil(ctx, ComboTarget{GroupID: 101, ModelID: "model-a"})
	require.True(t, resting)
	require.Equal(t, until, restUntil)

	svc.RecordComboTargetSuccess(ctx, ComboTarget{GroupID: 101, ModelID: "model-a"})
	_, resting = svc.ComboRestUntil(ctx, ComboTarget{GroupID: 101, ModelID: "model-a"})
	require.True(t, resting)
}

func TestComboRestExpiresAfterWindow(t *testing.T) {
	svc := NewComboService(newFakeComboRepo(comboRuntimeTestModel()), nil, nil, nil)
	now := time.Date(2026, 12, 29, 13, 0, 0, 0, time.UTC)
	svc.nowFn = func() time.Time { return now }
	ctx := context.Background()

	svc.MarkComboTargetResting(ctx, ComboTarget{GroupID: 101, ModelID: "model-a"}, now.Add(60*time.Second))
	_, resting := svc.ComboRestUntil(ctx, ComboTarget{GroupID: 101, ModelID: "model-a"})
	require.True(t, resting)

	now = now.Add(61 * time.Second)
	_, resting = svc.ComboRestUntil(ctx, ComboTarget{GroupID: 101, ModelID: "model-a"})
	require.False(t, resting)
}

func TestComboConfigSnapshotReadsLatestAfterAdminUpdate(t *testing.T) {
	combo := comboRuntimeTestModel()
	repo := newFakeComboRepo(combo)
	svc := NewComboService(repo, nil, nil, nil)
	ctx := context.Background()

	first, err := svc.LoadConfigSnapshot(ctx, "asisten-kerja")
	require.NoError(t, err)
	require.Equal(t, int64(3), first.Revision)
	require.Len(t, first.Combo.Targets, 2)

	updated := *combo
	updated.Revision = 4
	updated.Status = ComboStatusDraft
	updated.Targets = []ComboTarget{{ID: 2, Position: 1, GroupID: 102, ModelID: "model-b"}, {ID: 1, Position: 2, GroupID: 101, ModelID: "model-a"}}
	repo.put(&updated)

	second, err := svc.LoadConfigSnapshot(ctx, "asisten-kerja")
	require.NoError(t, err)
	require.Equal(t, int64(4), second.Revision)
	require.Equal(t, int64(102), second.Combo.Targets[0].GroupID)

	reordered, err := svc.Update(ctx, &updated, 4)
	require.NoError(t, err)
	require.Equal(t, int64(5), reordered.Revision)

	third, err := svc.LoadConfigSnapshot(ctx, "asisten-kerja")
	require.NoError(t, err)
	require.Equal(t, int64(5), third.Revision)
}

func TestComboConfigSnapshotMissingComboIsNotFound(t *testing.T) {
	svc := NewComboService(newFakeComboRepo(), nil, nil, nil)
	_, err := svc.LoadConfigSnapshot(context.Background(), "unknown")
	require.ErrorIs(t, err, ErrComboNotFound)
}

func TestComboAttemptEventCarriesComboRevision(t *testing.T) {
	repo := newFakeComboRepo(comboRuntimeTestModel())
	svc := NewComboService(repo, nil, nil, nil)
	combo := comboRuntimeTestModel()
	ctx := WithComboRequestID(context.Background(), "req-1")

	svc.RecordComboAttempt(ctx, combo, ComboAttemptRecord{
		APIType:         CompositeRouteEndpointMessages,
		GroupID:         101,
		ModelID:         "model-a",
		Outcome:         "failure",
		ErrorClass:      ComboErrorClassTransient,
		DurationMs:      420,
		TargetEffort:    ComboEffortMax,
		EffectiveEffort: ComboEffortHigh,
		ComboRevision:   3,
	}, 2)

	require.Len(t, repo.events, 1)
	event := repo.events[0]
	require.Equal(t, "req-1", event.RequestID)
	require.Equal(t, int64(3), event.ComboRevision)
	require.Equal(t, 2, event.AttemptNumber)
	require.Equal(t, ComboEffortHigh, event.EffectiveEffort)
}

func TestComboFirstOutputTimeoutMovesToNextModel(t *testing.T) {
	err := &UpstreamFailoverError{StatusCode: 504, SafeToFailoverAfterWrite: true}
	failure := ClassifyComboFailoverError(err, 30*time.Second)
	require.False(t, failure.StreamStarted)
	require.Equal(t, ComboActionNextModel, DecideComboRetry(failure, 1, 3, 5*time.Second).Action)
}

func TestComboGatewayTimeoutStatusIsRetriedQuickly(t *testing.T) {
	failure := ClassifyComboFailoverError(&UpstreamFailoverError{StatusCode: 504}, time.Second)
	require.Equal(t, ComboActionRetryModel, DecideComboRetry(failure, 1, 3, 5*time.Second).Action)
}
