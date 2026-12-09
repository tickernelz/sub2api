//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// OpenAI 分组要能直接调度 Experiential Labs 账号：开号平台是 experiential，但协议
// 与分组一致，用户已把它挂在 OpenAI 分组下。
func TestOpenAIFamilyPlatforms(t *testing.T) {
	require.Equal(t, []string{PlatformOpenAI, PlatformExperiential}, openAIFamilyPlatforms(PlatformOpenAI))
	require.Equal(t, []string{PlatformExperiential}, openAIFamilyPlatforms(PlatformExperiential), "experiential groups never borrow OpenAI accounts")
	require.Equal(t, []string{PlatformGrok}, openAIFamilyPlatforms(PlatformGrok))
	require.Equal(t, []string{PlatformKimi}, openAIFamilyPlatforms(PlatformKimi))
}

func TestOpenAIGroupListsExperientialAccounts(t *testing.T) {
	groupID := int64(8123)
	repo := &experientialSchedulingRepo{byPlatform: map[string][]Account{
		PlatformOpenAI:       {{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: "active"}},
		PlatformExperiential: {{ID: 2, Platform: PlatformExperiential, Type: AccountTypeAPIKey, Status: "active"}},
	}}
	svc := &OpenAIGatewayService{accountRepo: repo}

	accounts, err := svc.listSchedulableAccounts(context.Background(), &groupID, PlatformOpenAI)
	require.NoError(t, err)
	ids := make([]int64, 0, len(accounts))
	for _, account := range accounts {
		ids = append(ids, account.ID)
	}
	require.ElementsMatch(t, []int64{1, 2}, ids)
	require.ElementsMatch(t, []string{PlatformOpenAI, PlatformExperiential}, repo.queried)
}

func TestExperientialGroupDoesNotBorrowOpenAIAccounts(t *testing.T) {
	groupID := int64(8124)
	repo := &experientialSchedulingRepo{byPlatform: map[string][]Account{
		PlatformOpenAI:       {{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: "active"}},
		PlatformExperiential: {{ID: 2, Platform: PlatformExperiential, Type: AccountTypeAPIKey, Status: "active"}},
	}}
	svc := &OpenAIGatewayService{accountRepo: repo}

	accounts, err := svc.listSchedulableAccounts(context.Background(), &groupID, PlatformExperiential)
	require.NoError(t, err)
	require.Len(t, accounts, 1)
	require.Equal(t, int64(2), accounts[0].ID)
	require.Equal(t, []string{PlatformExperiential}, repo.queried)
}

func TestOpenAIFamilyMergeDeduplicatesByAccountID(t *testing.T) {
	groupID := int64(8125)
	shared := map[string][]Account{
		PlatformOpenAI:       {{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: "active"}},
		PlatformExperiential: {{ID: 7, Platform: PlatformExperiential, Type: AccountTypeAPIKey, Status: "active"}},
	}
	repo := &experientialSchedulingRepo{byPlatform: shared}
	svc := &OpenAIGatewayService{accountRepo: repo}

	accounts, err := svc.listSchedulableAccounts(context.Background(), &groupID, PlatformOpenAI)
	require.NoError(t, err)
	require.Len(t, accounts, 1)
}

// experientialSchedulingRepo 只实现调度列表所需的按平台/分组查询。
type experientialSchedulingRepo struct {
	AccountRepository
	byPlatform map[string][]Account
	queried    []string
}

func (r *experientialSchedulingRepo) ListSchedulableByGroupIDAndPlatform(_ context.Context, _ int64, platform string) ([]Account, error) {
	r.queried = append(r.queried, platform)
	return r.byPlatform[platform], nil
}
