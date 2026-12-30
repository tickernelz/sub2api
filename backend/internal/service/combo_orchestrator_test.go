package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type orchestratorGroupRepo struct {
	GroupRepository
	groups map[int64]*Group
}

func (r *orchestratorGroupRepo) GetByIDLite(_ context.Context, id int64) (*Group, error) {
	group, ok := r.groups[id]
	if !ok {
		return nil, ErrGroupNotFound
	}
	return group, nil
}

type orchestratorAccountRepo struct {
	AccountRepository
	byGroup map[int64][]Account
}

func (r *orchestratorAccountRepo) ListSchedulableByGroupID(_ context.Context, groupID int64) ([]Account, error) {
	return append([]Account(nil), r.byGroup[groupID]...), nil
}

func orchestratorFixture(combo *ComboModel, accounts map[int64]int) (*ComboService, *orchestratorGroupRepo, *orchestratorAccountRepo) {
	groups := &orchestratorGroupRepo{groups: make(map[int64]*Group)}
	accountRepo := &orchestratorAccountRepo{byGroup: make(map[int64][]Account)}
	for _, target := range combo.Targets {
		if _, ok := groups.groups[target.GroupID]; !ok {
			groups.groups[target.GroupID] = &Group{ID: target.GroupID, Platform: PlatformAnthropic, Status: StatusActive}
		}
		count := accounts[target.GroupID]
		for i := 0; i < count; i++ {
			accountRepo.byGroup[target.GroupID] = append(accountRepo.byGroup[target.GroupID], Account{
				ID:          target.GroupID*100 + int64(i+1),
				Platform:    PlatformAnthropic,
				Type:        AccountTypeAPIKey,
				Status:      StatusActive,
				Schedulable: true,
			})
		}
	}
	svc := NewComboService(newFakeComboRepo(combo), groups, accountRepo, nil)
	return svc, groups, accountRepo
}

type scriptedComboRunner struct {
	outcomes []ComboAttemptOutcome
	calls    []ComboAttemptCall
	onCall   func(call ComboAttemptCall)
}

func (r *scriptedComboRunner) RunComboAttempt(_ context.Context, call ComboAttemptCall) ComboAttemptOutcome {
	r.calls = append(r.calls, call)
	if r.onCall != nil {
		r.onCall(call)
	}
	index := len(r.calls) - 1
	if index >= len(r.outcomes) {
		return ComboAttemptOutcome{AccountID: call.Entry.Target.GroupID*100 + 1}
	}
	outcome := r.outcomes[index]
	if outcome.AccountID == 0 {
		outcome.AccountID = call.Entry.Target.GroupID*100 + 1
	}
	return outcome
}

func TestComboOrchestratorFallsBackToNextModelAfterRejectedModel(t *testing.T) {
	combo := comboRuntimeTestModel()
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 2, 102: 2})
	orchestrator := NewComboOrchestrator(svc)
	runner := &scriptedComboRunner{outcomes: []ComboAttemptOutcome{
		{StatusCode: http.StatusBadRequest, Error: ErrComboInvalid},
		{FirstTokenMs: 120},
	}}

	result := orchestrator.Execute(context.Background(), ComboExecutionRequest{
		ComboKey: combo.ComboKey,
		Endpoint: CompositeRouteEndpointMessages,
		Runner:   runner,
	})

	require.True(t, result.Success)
	require.Equal(t, 2, result.Attempts)
	require.Len(t, runner.calls, 2)
	require.Equal(t, int64(101), runner.calls[0].Entry.Target.GroupID)
	require.Equal(t, int64(102), runner.calls[1].Entry.Target.GroupID)
	require.Equal(t, int64(3), result.Revision)
	events, _ := svc.List(context.Background(), true)
	require.Empty(t, events)
}

func TestComboOrchestratorQuickRetryTransientWithinBudget(t *testing.T) {
	combo := comboRuntimeTestModel()
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 2, 102: 2})
	orchestrator := NewComboOrchestrator(svc)
	runner := &scriptedComboRunner{outcomes: []ComboAttemptOutcome{
		{StatusCode: http.StatusServiceUnavailable, Error: ErrComboInvalid, Duration: 900 * time.Millisecond},
		{StatusCode: http.StatusBadGateway, Error: ErrComboInvalid, Duration: 700 * time.Millisecond},
		{FirstTokenMs: 90},
	}}

	result := orchestrator.Execute(context.Background(), ComboExecutionRequest{
		ComboKey: combo.ComboKey,
		Endpoint: CompositeRouteEndpointMessages,
		Runner:   runner,
	})

	require.True(t, result.Success)
	require.Equal(t, 3, result.Attempts)
	require.Equal(t, int64(101), runner.calls[0].Entry.Target.GroupID)
	require.Equal(t, int64(101), runner.calls[1].Entry.Target.GroupID)
	require.Equal(t, int64(101), runner.calls[2].Entry.Target.GroupID)
	require.Len(t, runner.calls[1].FailedAccountIDs, 1)
	require.Len(t, runner.calls[2].FailedAccountIDs, 1)
}

func TestComboOrchestratorUsesFreshConfigOnFallback(t *testing.T) {
	combo := comboRuntimeTestModel()
	repo := newFakeComboRepo(combo)
	groups := &orchestratorGroupRepo{groups: map[int64]*Group{
		101: {ID: 101, Platform: PlatformAnthropic, Status: StatusActive},
		102: {ID: 102, Platform: PlatformAnthropic, Status: StatusActive},
		103: {ID: 103, Platform: PlatformAnthropic, Status: StatusActive},
	}}
	accounts := &orchestratorAccountRepo{byGroup: map[int64][]Account{
		101: {{ID: 1011, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true}},
		102: {{ID: 1021, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true}},
		103: {{ID: 1031, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true}},
	}}
	svc := NewComboService(repo, groups, accounts, nil)
	orchestrator := NewComboOrchestrator(svc)

	runner := &scriptedComboRunner{
		outcomes: []ComboAttemptOutcome{
			{StatusCode: http.StatusBadRequest, Error: ErrComboInvalid},
			{StatusCode: http.StatusBadRequest, Error: ErrComboInvalid},
			{StatusCode: http.StatusBadRequest, Error: ErrComboInvalid},
		},
		onCall: func(call ComboAttemptCall) {
			if call.AttemptNumber != 1 || call.Entry.Target.GroupID != 101 {
				return
			}
			updated := *combo
			updated.Revision = combo.Revision + 1
			updated.Targets = []ComboTarget{
				{ID: 3, Position: 1, GroupID: 103, ModelID: "model-c"},
				{ID: 2, Position: 2, GroupID: 102, ModelID: "model-b"},
			}
			repo.put(&updated)
		},
	}

	result := orchestrator.Execute(context.Background(), ComboExecutionRequest{
		ComboKey: combo.ComboKey,
		Endpoint: CompositeRouteEndpointMessages,
		Runner:   runner,
	})

	require.False(t, result.Success)
	require.Equal(t, 3, result.Attempts)
	require.Equal(t, int64(101), runner.calls[0].Entry.Target.GroupID)
	require.Equal(t, int64(103), runner.calls[1].Entry.Target.GroupID)
	require.Equal(t, int64(102), runner.calls[2].Entry.Target.GroupID)
	require.Equal(t, int64(4), runner.calls[1].Combo.Revision)
	require.Equal(t, int64(4), runner.calls[2].Combo.Revision)
	require.Equal(t, int64(4), result.Revision)
}

func TestComboOrchestratorStopsNewAttemptsWhenComboDisabledMidRequest(t *testing.T) {
	combo := comboRuntimeTestModel()
	repo := newFakeComboRepo(combo)
	groups := &orchestratorGroupRepo{groups: map[int64]*Group{
		101: {ID: 101, Platform: PlatformAnthropic, Status: StatusActive},
		102: {ID: 102, Platform: PlatformAnthropic, Status: StatusActive},
	}}
	accounts := &orchestratorAccountRepo{byGroup: map[int64][]Account{
		101: {{ID: 1011, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true}},
		102: {{ID: 1021, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true}},
	}}
	svc := NewComboService(repo, groups, accounts, nil)
	orchestrator := NewComboOrchestrator(svc)

	runner := &scriptedComboRunner{
		outcomes: []ComboAttemptOutcome{{StatusCode: http.StatusBadRequest, Error: ErrComboInvalid}},
		onCall: func(call ComboAttemptCall) {
			disabled := *combo
			disabled.Status = ComboStatusDisabled
			disabled.Revision = combo.Revision + 1
			repo.put(&disabled)
		},
	}

	result := orchestrator.Execute(context.Background(), ComboExecutionRequest{
		ComboKey: combo.ComboKey,
		Endpoint: CompositeRouteEndpointMessages,
		Runner:   runner,
	})

	require.False(t, result.Success)
	require.Equal(t, 1, result.Attempts)
	require.Equal(t, ComboSkipReasonComboInactive, result.StopReason)
	require.Len(t, runner.calls, 1)
}

func TestComboOrchestratorPartialOutputStopsChain(t *testing.T) {
	combo := comboRuntimeTestModel()
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 2, 102: 2})
	orchestrator := NewComboOrchestrator(svc)
	runner := &scriptedComboRunner{outcomes: []ComboAttemptOutcome{
		{StatusCode: http.StatusBadGateway, Error: ErrComboInvalid, Committed: true},
		{FirstTokenMs: 10},
	}}

	result := orchestrator.Execute(context.Background(), ComboExecutionRequest{
		ComboKey: combo.ComboKey,
		Endpoint: CompositeRouteEndpointMessages,
		Runner:   runner,
	})

	require.False(t, result.Success)
	require.True(t, result.Outcome.Committed)
	require.Equal(t, 1, result.Attempts)
	require.Len(t, runner.calls, 1)
}

func TestComboOrchestratorCancelStopsChain(t *testing.T) {
	combo := comboRuntimeTestModel()
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 2, 102: 2})
	orchestrator := NewComboOrchestrator(svc)
	ctx, cancel := context.WithCancel(context.Background())
	runner := &scriptedComboRunner{
		outcomes: []ComboAttemptOutcome{{StatusCode: http.StatusServiceUnavailable, Error: ErrComboInvalid}},
		onCall: func(ComboAttemptCall) {
			cancel()
		},
	}

	result := orchestrator.Execute(ctx, ComboExecutionRequest{
		ComboKey: combo.ComboKey,
		Endpoint: CompositeRouteEndpointMessages,
		Runner:   runner,
	})

	require.False(t, result.Success)
	require.Equal(t, 1, result.Attempts)
	require.True(t, result.Outcome.ClientCanceled)
	require.Len(t, runner.calls, 1)
}

func TestComboOrchestratorRejectsBeforeAnyAttemptWhenNoReadyAccounts(t *testing.T) {
	combo := comboRuntimeTestModel()
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 0, 102: 0})
	orchestrator := NewComboOrchestrator(svc)
	runner := &scriptedComboRunner{}

	result := orchestrator.Execute(context.Background(), ComboExecutionRequest{
		ComboKey: combo.ComboKey,
		Endpoint: CompositeRouteEndpointMessages,
		Runner:   runner,
	})

	require.False(t, result.Success)
	require.True(t, result.Rejected)
	require.Equal(t, 0, result.Attempts)
	require.Empty(t, runner.calls)
}

func TestComboOrchestratorRecordsAttemptEventsWithRevision(t *testing.T) {
	combo := comboRuntimeTestModel()
	repo := newFakeComboRepo(combo)
	groups := &orchestratorGroupRepo{groups: map[int64]*Group{
		101: {ID: 101, Platform: PlatformAnthropic, Status: StatusActive},
		102: {ID: 102, Platform: PlatformAnthropic, Status: StatusActive},
	}}
	accounts := &orchestratorAccountRepo{byGroup: map[int64][]Account{
		101: {{ID: 1011, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true}},
		102: {{ID: 1021, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true}},
	}}
	svc := NewComboService(repo, groups, accounts, nil)
	orchestrator := NewComboOrchestrator(svc)
	runner := &scriptedComboRunner{outcomes: []ComboAttemptOutcome{
		{StatusCode: http.StatusBadRequest, Error: ErrComboInvalid},
		{FirstTokenMs: 55},
	}}

	ctx := WithComboRequestID(context.Background(), "req-combo-1")
	result := orchestrator.Execute(ctx, ComboExecutionRequest{
		ComboKey: combo.ComboKey,
		Endpoint: CompositeRouteEndpointMessages,
		Runner:   runner,
	})
	require.True(t, result.Success)

	require.Len(t, repo.events, 2)
	require.Equal(t, "failure", repo.events[0].Outcome)
	require.Equal(t, "req-combo-1", repo.events[0].RequestID)
	require.Equal(t, int64(3), repo.events[0].ComboRevision)
	require.Equal(t, int64(10101), repo.events[0].AccountID)
	require.Equal(t, CompositeRouteEndpointMessages, repo.events[0].APIType)
	require.Equal(t, "success", repo.events[1].Outcome)
	require.Equal(t, int64(10201), repo.events[1].AccountID)
	require.Equal(t, 55, repo.events[1].FirstTokenMs)
}

func TestComboOrchestratorRestingModelSkippedOnNextRequest(t *testing.T) {
	combo := comboRuntimeTestModel()
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 2, 102: 2})
	orchestrator := NewComboOrchestrator(svc)
	failing := &scriptedComboRunner{outcomes: []ComboAttemptOutcome{
		{StatusCode: http.StatusServiceUnavailable, Error: ErrComboInvalid, Duration: 100 * time.Millisecond},
		{StatusCode: http.StatusServiceUnavailable, Error: ErrComboInvalid, Duration: 100 * time.Millisecond},
		{StatusCode: http.StatusServiceUnavailable, Error: ErrComboInvalid, Duration: 100 * time.Millisecond},
		{FirstTokenMs: 20},
	}}

	result := orchestrator.Execute(context.Background(), ComboExecutionRequest{
		ComboKey: combo.ComboKey,
		Endpoint: CompositeRouteEndpointMessages,
		Runner:   failing,
	})
	require.True(t, result.Success)
	require.Equal(t, 4, result.Attempts)

	next := &scriptedComboRunner{outcomes: []ComboAttemptOutcome{{FirstTokenMs: 20}}}
	second := orchestrator.Execute(context.Background(), ComboExecutionRequest{
		ComboKey: combo.ComboKey,
		Endpoint: CompositeRouteEndpointMessages,
		Runner:   next,
	})
	require.True(t, second.Success)
	require.Len(t, next.calls, 1)
	require.Equal(t, int64(102), next.calls[0].Entry.Target.GroupID)
}

func TestComboOrchestratorMovesOnWhenEveryAccountIsLimited(t *testing.T) {
	combo := comboRuntimeTestModel()
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 1, 102: 1})
	runner := &scriptedComboRunner{outcomes: []ComboAttemptOutcome{{StatusCode: http.StatusTooManyRequests, Error: ErrComboInvalid}, {}}}

	result := NewComboOrchestrator(svc).Execute(context.Background(), ComboExecutionRequest{
		ComboKey: combo.ComboKey, Endpoint: CompositeRouteEndpointMessages, Runner: runner,
	})

	require.True(t, result.Success)
	require.Len(t, runner.calls, 2)
	require.Equal(t, int64(102), runner.calls[1].Entry.Target.GroupID)
}

func TestComboOrchestratorStopsWhenTheKeyIsRefused(t *testing.T) {
	combo := comboRuntimeTestModel()
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 1, 102: 1})
	runner := &scriptedComboRunner{outcomes: []ComboAttemptOutcome{{StatusCode: http.StatusForbidden, Error: ErrComboInvalid, ErrorClass: ComboErrorClassBlocked}}}

	result := NewComboOrchestrator(svc).Execute(context.Background(), ComboExecutionRequest{
		ComboKey: combo.ComboKey, Endpoint: CompositeRouteEndpointMessages, Runner: runner,
	})

	require.False(t, result.Success)
	require.Len(t, runner.calls, 1)
}

func TestComboOrchestratorSkipsGroupsTheUserCannotUse(t *testing.T) {
	combo := comboRuntimeTestModel()
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 1, 102: 1})
	runner := &scriptedComboRunner{}

	result := NewComboOrchestrator(svc).Execute(context.Background(), ComboExecutionRequest{
		ComboKey: combo.ComboKey, Endpoint: CompositeRouteEndpointMessages, Runner: runner,
		CanUseGroup: func(_ context.Context, group *Group) bool { return group.ID == 102 },
	})

	require.True(t, result.Success)
	require.Len(t, runner.calls, 1)
	require.Equal(t, int64(102), runner.calls[0].Entry.Target.GroupID)
}

func TestComboOrchestratorDoesNotRestModelsForRefusedRequests(t *testing.T) {
	combo := comboRuntimeTestModel()
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 1, 102: 1})
	for range 3 {
		runner := &scriptedComboRunner{outcomes: []ComboAttemptOutcome{{StatusCode: http.StatusBadRequest, Error: ErrComboInvalid}, {}}}
		result := NewComboOrchestrator(svc).Execute(context.Background(), ComboExecutionRequest{
			ComboKey: combo.ComboKey, Endpoint: CompositeRouteEndpointMessages, Runner: runner,
		})
		require.True(t, result.Success)
		require.Equal(t, int64(101), runner.calls[0].Entry.Target.GroupID)
	}
}
