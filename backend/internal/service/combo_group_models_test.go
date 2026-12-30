package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type groupModelsAccountRepo struct {
	AccountRepository
	accounts []Account
}

func (r groupModelsAccountRepo) ListByGroup(context.Context, int64) ([]Account, error) {
	return r.accounts, nil
}

func groupModelsFor(t *testing.T, group *Group, model string, accounts ...Account) map[string]ComboGroupModel {
	t.Helper()
	groups := &orchestratorGroupRepo{groups: map[int64]*Group{group.ID: group}}
	models, err := NewComboService(nil, groups, groupModelsAccountRepo{accounts: accounts}, nil).GroupModels(context.Background(), group.ID, model)
	require.NoError(t, err)
	byID := make(map[string]ComboGroupModel, len(models))
	for _, item := range models {
		byID[item.ModelID] = item
	}
	return byID
}

func groupModelsAccount(id int64, platform string, mapping map[string]any) Account {
	account := comboCapabilityAccount(platform, mapping)
	account.ID, account.Name = id, platform
	return account
}

func TestComboGroupModelsShowsTheUpstreamModelOfEveryAccount(t *testing.T) {
	first := groupModelsAccount(1, PlatformOpenAI, map[string]any{"alias": "vendor/real-model", "vendor-*": "vendor/any"})
	second := groupModelsAccount(2, PlatformExperiential, map[string]any{"alias": "other/real-model", "only-second": "only-second"})
	outsider := groupModelsAccount(3, PlatformAnthropic, map[string]any{"alias": "alias"})
	group := &Group{ID: 5, Platform: PlatformOpenAI, Status: StatusActive}

	models := groupModelsFor(t, group, "", first, second, outsider)
	require.Len(t, models, 2)
	require.Equal(t, []ComboModelAccount{
		{ID: 1, Name: PlatformOpenAI, Platform: PlatformOpenAI, UpstreamModel: "vendor/real-model", Status: ComboAccountReady},
		{ID: 2, Name: PlatformExperiential, Platform: PlatformExperiential, UpstreamModel: "other/real-model", Status: ComboAccountReady},
	}, models["alias"].Accounts)
	require.Len(t, models["only-second"].Accounts, 1)

	require.Equal(t, "vendor/any", groupModelsFor(t, group, "vendor-new", first, second)["vendor-new"].Accounts[0].UpstreamModel)
	require.Empty(t, groupModelsFor(t, group, "nobody-serves-this", first, second))

	group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"only-second"}}
	require.NotContains(t, groupModelsFor(t, group, "", first, second), "alias")
}

func TestComboGroupModelsFollowsTheSchedulerForUnmappedAccounts(t *testing.T) {
	mapped := groupModelsAccount(1, PlatformOpenAI, map[string]any{"alias": "vendor/real-model"})
	openAny := groupModelsAccount(2, PlatformOpenAI, nil)
	codex := groupModelsAccount(3, PlatformOpenAI, nil)
	codex.Type = AccountTypeOAuth
	group := &Group{ID: 5, Platform: PlatformOpenAI, Status: StatusActive}

	accounts := groupModelsFor(t, group, "", mapped, openAny)["alias"].Accounts
	require.Len(t, accounts, 2)
	require.Equal(t, "alias", accounts[1].UpstreamModel)
	require.Len(t, groupModelsFor(t, group, "claude-opus-4-5", mapped, openAny, codex)["claude-opus-4-5"].Accounts, 1)

	deepseek := groupModelsFor(t, &Group{ID: 6, Platform: PlatformDeepseek}, "", groupModelsAccount(4, PlatformDeepseek, nil))
	require.Contains(t, deepseek, "deepseek-flash")
	require.NotContains(t, deepseek, "claude-opus-4-5")
}

func TestComboGroupModelsNamesWhyAnAccountIsNotReady(t *testing.T) {
	later, earlier := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	mapping := map[string]any{"model": "model"}
	for want, change := range map[string]func(*Account){
		ComboAccountPaused:        func(a *Account) { a.Schedulable = false },
		ComboAccountExpired:       func(a *Account) { a.AutoPauseOnExpired, a.ExpiresAt = true, &earlier },
		ComboAccountCoolingDown:   func(a *Account) { a.TempUnschedulableUntil = &later },
		ComboAccountRateLimited:   func(a *Account) { a.RateLimitResetAt = &later },
		ComboAccountQuotaExceeded: func(a *Account) { a.Extra = map[string]any{"quota_limit": 1.0, "quota_used": 2.0} },
	} {
		t.Run(want, func(t *testing.T) {
			blocked, ready := groupModelsAccount(1, PlatformOpenAI, mapping), groupModelsAccount(2, PlatformOpenAI, mapping)
			change(&blocked)
			item := groupModelsFor(t, &Group{ID: 5, Platform: PlatformOpenAI}, "", blocked, ready)["model"]
			require.Equal(t, 1, item.ReadyAccounts)
			require.Equal(t, int64(2), item.Accounts[0].ID)
			require.Equal(t, want, item.Accounts[1].Status)
		})
	}
	limited := groupModelsAccount(1, PlatformOpenAI, map[string]any{"model": "model", "other": "other"})
	limited.Extra = map[string]any{modelRateLimitsKey: map[string]any{"model": map[string]any{"rate_limit_reset_at": later.Format(time.RFC3339)}}}
	models := groupModelsFor(t, &Group{ID: 5, Platform: PlatformOpenAI}, "", limited)
	require.Equal(t, ComboAccountRateLimited, models["model"].Accounts[0].Status)
	require.Equal(t, ComboAccountReady, models["other"].Accounts[0].Status)
}
