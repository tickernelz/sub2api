package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
)

const (
	ComboAccountReady         = "ready"
	ComboAccountPaused        = "paused"
	ComboAccountExpired       = "expired"
	ComboAccountRateLimited   = "rate_limited"
	ComboAccountCoolingDown   = "cooling_down"
	ComboAccountQuotaExceeded = "quota_exceeded"
)

type ComboModelAccount struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Platform      string `json:"platform"`
	UpstreamModel string `json:"upstream_model"`
	Status        string `json:"status"`
}

type ComboGroupModel struct {
	ModelID       string              `json:"model_id"`
	ReadyAccounts int                 `json:"ready_accounts"`
	Accounts      []ComboModelAccount `json:"accounts"`
}

// GroupModels lists the models a group can serve with the accounts behind each one; a non-empty model checks only that name.
func (s *ComboService) GroupModels(ctx context.Context, groupID int64, model string) ([]ComboGroupModel, error) {
	if s == nil || s.groupRepo == nil || s.accountRepo == nil {
		return []ComboGroupModel{}, nil
	}
	group, err := s.groupRepo.GetByIDLite(ctx, groupID)
	if err != nil {
		return nil, err
	}
	accounts, err := s.accountRepo.ListByGroup(ctx, groupID)
	if err != nil {
		return nil, err
	}
	accounts = slices.DeleteFunc(accounts, func(account Account) bool { return !comboGroupSchedulesAccount(group, &account) })
	for i := range accounts {
		accounts[i].PrepareSharedSnapshot()
	}
	names := []string{strings.TrimSpace(model)}
	if names[0] == "" {
		names = comboModelNames(accounts)
	}
	return buildComboGroupModels(ctx, group, accounts, names, s.now()), nil
}

func buildComboGroupModels(ctx context.Context, group *Group, accounts []Account, names []string, now time.Time) []ComboGroupModel {
	models := make([]ComboGroupModel, 0, len(names))
	for _, name := range names {
		if !group.ModelAllowlist.Allows(name) {
			continue
		}
		item := ComboGroupModel{ModelID: name}
		for i := range accounts {
			account := &accounts[i]
			if !accountSupportsRequestedModel(account, name) || group.Platform == PlatformComposite && !CompositeAccountClaimsModel(account, name) {
				continue
			}
			status := comboAccountStatus(ctx, account, name, now)
			if status == ComboAccountReady {
				item.ReadyAccounts++
			}
			item.Accounts = append(item.Accounts, ComboModelAccount{
				ID: account.ID, Name: account.Name, Platform: account.Platform,
				UpstreamModel: comboAccountUpstreamModel(account, name), Status: status,
			})
		}
		if len(item.Accounts) == 0 {
			continue
		}
		slices.SortStableFunc(item.Accounts, func(a, b ComboModelAccount) int {
			return comboReadyRank(a.Status == ComboAccountReady) - comboReadyRank(b.Status == ComboAccountReady)
		})
		models = append(models, item)
	}
	slices.SortStableFunc(models, func(a, b ComboGroupModel) int {
		return comboReadyRank(a.ReadyAccounts > 0) - comboReadyRank(b.ReadyAccounts > 0)
	})
	return models
}

func comboReadyRank(ready bool) int {
	if ready {
		return 0
	}
	return 1
}

func comboModelNames(accounts []Account) []string {
	var names []string
	for i := range accounts {
		account := &accounts[i]
		mapping := account.GetModelMapping()
		for name := range mapping {
			names = append(names, strings.TrimSpace(name))
		}
		unrestricted := account.IsOpenAIPassthroughEnabled() && !account.IsOpenAIPassthroughModelFilterEnabled()
		if len(mapping) == 0 || unrestricted {
			names = append(names, comboUnmappedModelNames(account)...)
		}
	}
	names = slices.DeleteFunc(names, func(name string) bool { return name == "" || strings.Contains(name, "*") })
	slices.Sort(names)
	return slices.Compact(names)
}

func comboUnmappedModelNames(account *Account) []string {
	if account.IsSystemOneCapable() {
		if allowed := account.GetConfiguredAllowedModels(); len(allowed) > 0 {
			return allowed
		}
	}
	switch account.Platform {
	case PlatformDeepseek:
		return deepseekServableModels
	case PlatformKimi, PlatformZhipu, PlatformMiniMax, PlatformCommandCode, PlatformCline, PlatformExperiential:
		return nil
	default:
		return defaultModelsListCandidateIDs(account.Platform)
	}
}

func comboGroupSchedulesAccount(group *Group, account *Account) bool {
	switch {
	case group.Platform == PlatformComposite:
		return isConcreteRequestPlatform(account.Platform)
	case domain.UsesOpenAIGateway(group.Platform):
		return slices.Contains(SchedulingPlatforms(group.Platform), account.Platform)
	case account.Platform == group.Platform:
		return true
	default:
		return (group.Platform == PlatformAnthropic || group.Platform == PlatformGemini) &&
			account.Platform == PlatformAntigravity && account.IsMixedSchedulingEnabled()
	}
}

func comboAccountServesModel(group *Group, account *Account, model string) bool {
	return comboGroupSchedulesAccount(group, account) && accountSupportsRequestedModel(account, model)
}

func comboAccountUpstreamModel(account *Account, model string) string {
	switch {
	case account.Platform == PlatformAntigravity:
		return mapAntigravityModel(account, model)
	case account.Platform == PlatformGemini:
		return account.GetMappedModel(model)
	case account.IsOpenAICompatible():
		return resolveOpenAIAccountUpstreamModelForRequest(account, model, false)
	default:
		upstream, _ := resolveAnthropicGatewayModel(account, model)
		return upstream
	}
}

func comboAccountStatus(ctx context.Context, account *Account, model string, now time.Time) string {
	switch {
	case account.IsSchedulableForModelWithContext(ctx, model):
		return ComboAccountReady
	case !account.IsActive() || !account.Schedulable:
		return ComboAccountPaused
	case account.AutoPauseOnExpired && account.ExpiresAt != nil && !now.Before(*account.ExpiresAt):
		return ComboAccountExpired
	case account.SupportsAccountQuota() && account.IsQuotaExceeded():
		return ComboAccountQuotaExceeded
	case account.OverloadUntil != nil && now.Before(*account.OverloadUntil),
		account.TempUnschedulableUntil != nil && now.Before(*account.TempUnschedulableUntil):
		return ComboAccountCoolingDown
	default:
		return ComboAccountRateLimited
	}
}
