package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func (r *orchestratorGroupRepo) GetByID(ctx context.Context, id int64) (*Group, error) {
	return r.GetByIDLite(ctx, id)
}

func (r *orchestratorAccountRepo) ListByGroup(ctx context.Context, groupID int64) ([]Account, error) {
	return r.ListSchedulableByGroupID(ctx, groupID)
}

func disabledCombo(excluded ...int64) *ComboModel {
	combo := comboRuntimeTestModel()
	combo.ID, combo.Status, combo.Revision = 7, ComboStatusDisabled, 1
	combo.Targets = combo.Targets[:1]
	combo.Targets[0].ExcludedAccountIDs = excluded
	return combo
}

func TestComboStatusSwitchActivatesOnlyWithAReadyAccount(t *testing.T) {
	for _, test := range []struct {
		name     string
		combo    *ComboModel
		accounts int
		platform string
		allowed  bool
	}{
		{name: "ready account", combo: disabledCombo(), accounts: 1, platform: PlatformAnthropic, allowed: true},
		{name: "group without the messages API", combo: disabledCombo(), accounts: 1, platform: PlatformOpenAI, allowed: true},
		{name: "no account", combo: disabledCombo(), platform: PlatformAnthropic},
		{name: "only excluded accounts", combo: disabledCombo(10101), accounts: 1, platform: PlatformAnthropic},
		{name: "one account left", combo: disabledCombo(10101), accounts: 2, platform: PlatformAnthropic, allowed: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc, groups, accounts := orchestratorFixture(test.combo, map[int64]int{101: test.accounts})
			groups.groups[101].Platform = test.platform
			for i := range accounts.byGroup[101] {
				accounts.byGroup[101][i].Platform = test.platform
			}
			saved, err := svc.SetStatus(context.Background(), 7, ComboStatusActive, 1)
			if !test.allowed {
				require.ErrorIs(t, err, ErrComboInvalid)
				return
			}
			require.NoError(t, err)
			require.Equal(t, ComboStatusActive, saved.Status)
		})
	}
}

func TestComboSaveKeepsAtLeastOneAccountPerModel(t *testing.T) {
	combo := disabledCombo()
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 2})
	combo.Targets[0].ExcludedAccountIDs = []int64{10102, 10101, 10102}
	_, err := svc.Update(context.Background(), combo, 1)
	require.ErrorIs(t, err, ErrComboNoAccountLeft)

	combo.Targets[0].ExcludedAccountIDs = []int64{999, 10102, 999}
	saved, err := svc.Update(context.Background(), combo, 1)
	require.NoError(t, err)
	require.Equal(t, []int64{999, 10102}, saved.Targets[0].ExcludedAccountIDs)
}

func TestComboPreviewCountsExcludedAccountsApart(t *testing.T) {
	combo := disabledCombo(10101, 10103)
	combo.Status = ComboStatusActive
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 4})
	preview, err := svc.PreviewPlan(context.Background(), combo, ComboRequest{})
	require.NoError(t, err)
	row := preview.Rows[0]
	require.Equal(t, []int{2, 2, 2}, []int{row.ReadyAccounts, row.TotalAccounts, row.ExcludedAccounts})
}

func TestComboRetriesNeverReachExcludedAccounts(t *testing.T) {
	combo := disabledCombo(10101)
	combo.Status = ComboStatusActive
	svc, _, _ := orchestratorFixture(combo, map[int64]int{101: 2})
	busy := ComboAttemptOutcome{AccountID: 10102, StatusCode: http.StatusServiceUnavailable, Error: ErrComboInvalid, Duration: time.Millisecond}
	runner := &scriptedComboRunner{outcomes: []ComboAttemptOutcome{busy, busy, busy}}
	NewComboOrchestrator(svc).Execute(context.Background(), ComboExecutionRequest{ComboKey: combo.ComboKey, Endpoint: CompositeRouteEndpointMessages, Runner: runner})

	require.Len(t, runner.calls, 3)
	for _, call := range runner.calls {
		require.Equal(t, []int64{10102}, call.Entry.AccountIDs)
		require.Contains(t, call.UnusableAccountIDs(), int64(10101))
	}
	_, resting := svc.ComboRestUntil(context.Background(), combo.Targets[0])
	require.True(t, resting)
	_, resting = svc.ComboRestUntil(context.Background(), ComboTarget{GroupID: 101, ModelID: combo.Targets[0].ModelID})
	require.False(t, resting)
}

func TestTokenCountLeavesAStickyAccountTheComboExcludes(t *testing.T) {
	groupID := int64(1)
	cache := &stubGatewayCache{sessionBindings: map[string]int64{"openai:s": 1}}
	svc := &OpenAIGatewayService{
		accountRepo: stubOpenAIAccountRepo{accounts: []Account{
			stickyTestAccount(1, 1, groupID, stickyModelCreds("big-model")),
			stickyTestAccount(2, 9, groupID, stickyModelCreds("big-model")),
		}},
		cache: cache,
		cfg:   &config.Config{RunMode: config.RunModeStandard},
	}
	direct, err := svc.SelectAccountForTokenCount(context.Background(), &groupID, "s", "big-model", "", PlatformOpenAI)
	require.NoError(t, err)
	require.Equal(t, int64(1), direct.ID)

	ctx := WithComboAttempt(context.Background(), map[int64]struct{}{1: {}})
	account, err := svc.SelectAccountForTokenCount(ctx, &groupID, "s", "big-model", "", PlatformOpenAI)
	require.NoError(t, err)
	require.Equal(t, int64(2), account.ID)
}
