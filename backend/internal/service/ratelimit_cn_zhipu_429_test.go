//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

const (
	zaiRateLimitBody       = `{"error":{"code":"1302","message":"Rate limit reached for requests"}}`
	zaiOverloadedBody      = `{"error":{"code":"1305","message":"The service may be temporarily overloaded, please try again later"}}`
	zaiModelNotInPlanBody  = `{"error":{"code":"1311","message":"Your current subscription plan does not yet include access to GLM-5.4"}}`
	zaiInsufficientBalance = `{"error":{"code":"1113","message":"Insufficient balance or no resource package. Please recharge."}}`
	zaiTestTimeLayout      = "2006-01-02 15:04:05"
)

type zhipuModelRateLimitRepoStub struct {
	rateLimitAccountRepoStub
	modelScopes  []string
	modelResetAt time.Time
	modelReason  string
	modelErr     error
}

func (r *zhipuModelRateLimitRepoStub) SetModelRateLimit(_ context.Context, _ int64, scope string, resetAt time.Time, reason ...string) error {
	r.modelScopes = append(r.modelScopes, scope)
	r.modelResetAt = resetAt
	if len(reason) > 0 {
		r.modelReason = reason[0]
	}
	return r.modelErr
}

func runZhipuModel429(repo AccountRepository, account *Account, body, model string) {
	NewRateLimitService(repo, nil, &config.Config{}, nil, nil).HandleUpstreamError(
		context.Background(), account, http.StatusTooManyRequests, http.Header{}, []byte(body), model)
}

func TestHandleUpstreamError_ZaiNonQuota429CoolsOnlyTheModel(t *testing.T) {
	cases := map[string]struct {
		body         string
		weeklyUsed   float64
		dropSnapshot bool
	}{
		"rate limit":                        {body: zaiRateLimitBody, weeklyUsed: 71},
		"rate limit with weekly near limit": {body: zaiRateLimitBody, weeklyUsed: 97},
		"rate limit without usage snapshot": {body: zaiRateLimitBody, dropSnapshot: true},
		"overloaded":                        {body: zaiOverloadedBody, weeklyUsed: 71},
		"model not in plan":                 {body: zaiModelNotInPlanBody, weeklyUsed: 71},
		"mainland rate limit":               {body: zhipuFrequencyLimitedBody, weeklyUsed: 71},
		"unknown wording":                   {body: `{"error":{"code":"1399","message":"Please slow down"}}`, weeklyUsed: 71},
		"empty body":                        {body: ``, weeklyUsed: 71},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			repo := &zhipuModelRateLimitRepoStub{}
			account := newZhipuCodingPlanAccount(10, tc.weeklyUsed, 4*time.Hour)
			if tc.dropSnapshot {
				account.Extra = nil
			}

			runZhipuModel429(repo, account, tc.body, "glm-5.4")

			require.Zero(t, repo.rateLimitedCalls)
			require.Zero(t, repo.tempCalls)
			require.Zero(t, repo.setErrorCalls)
			require.Equal(t, []string{"glm-5.4"}, repo.modelScopes)
			require.Equal(t, zhipuModelRateLimitReason, repo.modelReason)
			require.WithinDuration(t, time.Now().Add(defaultRateLimit429CooldownSeconds*time.Second), repo.modelResetAt, 5*time.Second)
		})
	}
}

func TestHandleUpstreamError_ZaiModelCooldownKeepsOtherModelsSchedulable(t *testing.T) {
	repo := &zhipuModelRateLimitRepoStub{}
	account := newZhipuCodingPlanAccount(10, 71, 4*time.Hour)
	account.Status = StatusActive
	account.Schedulable = true
	account.Credentials["model_mapping"] = map[string]any{"glm-latest": "glm-5.4", "glm-5.4": "glm-5.4", "glm-5.3": "glm-5.3"}

	runZhipuModel429(repo, account, zaiRateLimitBody, "glm-latest")

	require.Equal(t, []string{"glm-5.4"}, repo.modelScopes)
	setAccountModelRateLimitSnapshot(account, repo.modelScopes[0], repo.modelResetAt, repo.modelReason, time.Now())
	require.False(t, account.IsSchedulableForModel("glm-5.4"))
	require.False(t, account.IsSchedulableForModel("glm-latest"))
	require.True(t, account.IsSchedulableForModel("glm-5.3"))
}

func TestHandleUpstreamError_ZaiModelCooldownWriteFailureNeverWidensToAccount(t *testing.T) {
	repo := &zhipuModelRateLimitRepoStub{modelErr: errors.New("db down")}

	runZhipuModel429(repo, newZhipuCodingPlanAccount(10, 71, 4*time.Hour), zaiRateLimitBody, "glm-5.4")

	require.Len(t, repo.modelScopes, 1)
	require.Zero(t, repo.rateLimitedCalls)
	require.Zero(t, repo.tempCalls)
}

func TestHandleUpstreamError_ZaiQuotaExhaustedCoolsAccountToStatedReset(t *testing.T) {
	resetAt := time.Now().Add(50 * time.Hour).Truncate(time.Second)
	stamp := resetAt.In(zhipuQuotaResetLocation).Format(zaiTestTimeLayout)
	bodies := map[string]string{
		"5 hour":             `{"error":{"code":"1308","message":"Usage limit reached for 5 hour. Your limit will reset at ` + stamp + `"}}`,
		"weekly":             `{"error":{"code":"1310","message":"Weekly/Monthly Limit Exhausted. Your limit will reset at ` + stamp + `"}}`,
		"anthropic endpoint": `{"error":{"code":"1308","message":"[1308][Usage limit reached for 5 hour. Your limit will reset at ` + stamp + `][202612091612309e42d864fbca4e1f]","type":"rate_limit_error"},"request_id":"202612091612309e42d864fbca4e1f","type":"error"}`,
		"no extra usage":     `{"error":{"code":"1317","message":"Usage limit reached for the past 7 days. Insufficient balance for extra usage. Resets at ` + stamp + `."}}`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			repo := &zhipuModelRateLimitRepoStub{}

			runZhipuModel429(repo, newZhipuCodingPlanAccount(100, 100, time.Hour), body, "glm-5.4")

			require.Empty(t, repo.modelScopes)
			require.Zero(t, repo.tempCalls)
			require.Equal(t, 1, repo.rateLimitedCalls)
			require.True(t, repo.lastRateLimitedAt.Equal(resetAt), "want %s, got %s", resetAt.UTC(), repo.lastRateLimitedAt.UTC())
		})
	}
}

func TestHandleUpstreamError_ZaiInsufficientBalanceStaysAccountWide(t *testing.T) {
	repo := &zhipuModelRateLimitRepoStub{}

	runZhipuModel429(repo, newZhipuCodingPlanAccount(10, 71, 4*time.Hour), zaiInsufficientBalance, "glm-5.4")

	require.Empty(t, repo.modelScopes)
	require.Zero(t, repo.rateLimitedCalls)
	require.Equal(t, 1, repo.tempCalls)
	require.Contains(t, repo.lastTempReason, cnBalanceLowReasonPrefix)
}

func TestParseZhipuQuotaResetTime_ZaiEnglishUsesBeijingTime(t *testing.T) {
	body := []byte(`{"error":{"code":"1310","message":"Weekly/Monthly Limit Exhausted. Your limit will reset at 2026-12-27 16:03:14"}}`)
	resetAt := time.Date(2026, 12, 27, 8, 3, 14, 0, time.UTC)

	got := parseZhipuQuotaResetTime(body, resetAt.Add(-48*time.Hour))
	require.NotNil(t, got)
	require.True(t, got.Equal(resetAt), "got %s", got.UTC())

	got = parseZhipuQuotaResetTime(body, resetAt)
	require.NotNil(t, got)
	require.True(t, got.Equal(resetAt.Add(zhipuQuotaResetGrace)), "got %s", got.UTC())

	require.Nil(t, parseZhipuQuotaResetTime(body, resetAt.Add(time.Hour)))
}
