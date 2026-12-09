//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func experientialFamilyTestAccount(platform string, id int64) *Account {
	return &Account{ID: id, Platform: platform, Status: StatusActive, Schedulable: true}
}

func TestOpenAISchedulingPlatformMatchesAccountFollowsFamily(t *testing.T) {
	ctx := context.Background()
	experiential := experientialFamilyTestAccount(PlatformExperiential, 1)
	openai := experientialFamilyTestAccount(PlatformOpenAI, 2)

	require.True(t, openAISchedulingPlatformMatchesAccount(ctx, experiential, PlatformOpenAI),
		"an OpenAI request must admit an Experiential account")
	require.True(t, openAISchedulingPlatformMatchesAccount(ctx, openai, PlatformOpenAI))
	require.False(t, openAISchedulingPlatformMatchesAccount(ctx, openai, PlatformExperiential),
		"an Experiential request must not borrow an OpenAI account")
	require.False(t, openAISchedulingPlatformMatchesAccount(ctx, experiential, PlatformGrok))
	require.False(t, openAISchedulingPlatformMatchesAccount(ctx, nil, PlatformOpenAI))
}

func TestOpenAICompositePoolAllowsAccountFollowsFamily(t *testing.T) {
	experiential := experientialFamilyTestAccount(PlatformExperiential, 3)
	openai := experientialFamilyTestAccount(PlatformOpenAI, 4)

	ctx := WithCompositeCandidatePlatforms(context.Background(), []string{PlatformOpenAI})
	require.True(t, openAICompositePoolAllowsAccount(ctx, experiential),
		"a pool built from an OpenAI candidate must admit the Experiential accounts its query loads")
	require.True(t, openAICompositePoolAllowsAccount(ctx, openai))

	expCtx := WithCompositeCandidatePlatforms(context.Background(), []string{PlatformExperiential})
	require.False(t, openAICompositePoolAllowsAccount(expCtx, openai))
	require.True(t, openAICompositePoolAllowsAccount(expCtx, experiential))
}

func TestSelectBestAccountAdmitsExperientialForOpenAIRequest(t *testing.T) {
	svc := &OpenAIGatewayService{cfg: &config.Config{}}

	acc, compactBlocked, stats := svc.selectBestAccount(
		context.Background(), nil, PlatformOpenAI,
		[]Account{*experientialFamilyTestAccount(PlatformExperiential, 7)},
		"gpt-6.1", nil, false, OpenAIEndpointCapability(""), false)
	require.NotNil(t, acc, stats.summary(""))
	require.False(t, compactBlocked)
	require.Equal(t, int64(7), acc.ID)

	acc2, _, stats2 := svc.selectBestAccount(
		context.Background(), nil, PlatformExperiential,
		[]Account{*experientialFamilyTestAccount(PlatformOpenAI, 8)},
		"gpt-6.1", nil, false, OpenAIEndpointCapability(""), false)
	require.Nil(t, acc2, stats2.summary(""))
}

func TestRebuildByAccountExperientialAlsoInvalidatesOpenAIBuckets(t *testing.T) {
	const groupID int64 = 901

	cache := newBatchSnapshotCache()
	repo := newBatchAccountQueryRepo()
	svc := newBatchQueryTestService(cache, repo, "")
	experiential := &Account{ID: 7, Platform: PlatformExperiential, Status: StatusActive, Schedulable: true, GroupIDs: []int64{groupID}}
	require.NoError(t, svc.rebuildByAccount(context.Background(), experiential, []int64{groupID}, "test", map[batchSeenKey]struct{}{}))
	require.Positive(t, repo.callCount(batchAccountQueryKey{groupID: groupID, platform: PlatformOpenAI}),
		"an Experiential account change must invalidate the OpenAI buckets whose query loads it")
	require.Positive(t, repo.callCount(batchAccountQueryKey{groupID: groupID, platform: PlatformExperiential}))

	openaiRepo := newBatchAccountQueryRepo()
	openaiSvc := newBatchQueryTestService(cache, openaiRepo, "")
	openai := &Account{ID: 8, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, GroupIDs: []int64{groupID}}
	require.NoError(t, openaiSvc.rebuildByAccount(context.Background(), openai, []int64{groupID}, "test", map[batchSeenKey]struct{}{}))
	require.Zero(t, openaiRepo.callCount(batchAccountQueryKey{groupID: groupID, platform: PlatformExperiential}),
		"an OpenAI account change must not rebuild Experiential buckets")
}
