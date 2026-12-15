//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

func experientialTestAccount(baseURL string) *Account {
	return &Account{
		ID: 2411, Platform: PlatformExperiential, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "xpl_test", "base_url": baseURL},
		Extra:       map[string]any{},
	}
}

func TestExperientialProfileServesAllThreeProtocols(t *testing.T) {
	profile := LookupProviderProfile(PlatformExperiential)
	require.NotNil(t, profile)
	require.Equal(t, AccountModePayG, profile.DefaultMode)
	require.Equal(t, APIProtocolAdaptive, profile.DefaultAPIProtocol)
	require.Equal(t, ProviderRoutingByInbound, profile.Routing)
	for _, protocol := range []string{APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic} {
		require.True(t, profile.SupportsProtocol(AccountModePayG, protocol), protocol)
	}
	require.Equal(t, "https://api.experientiallabs.ai/v1", profile.DefaultBaseURL(AccountModePayG, APIProtocolChatCompletions))
	require.Equal(t, "https://api.experientiallabs.ai", profile.DefaultBaseURL(AccountModePayG, APIProtocolAnthropic))
}

func TestExperientialUsageRequiresAPIKeyAccount(t *testing.T) {
	require.True(t, experientialTestAccount("https://api.experientiallabs.ai/v1").experientialUsageSupported())
	require.True(t, experientialTestAccount("https://relay.example.com/v1").experientialUsageSupported(), "a relay reads its own /api surface")

	oauth := experientialTestAccount("https://api.experientiallabs.ai/v1")
	oauth.Type = AccountTypeOAuth
	require.False(t, oauth.experientialUsageSupported())

	other := experientialTestAccount("https://api.experientiallabs.ai/v1")
	other.Platform = PlatformOpenAI
	require.False(t, other.experientialUsageSupported())
}

func TestExperientialAPIOriginStripsV1(t *testing.T) {
	require.Equal(t, "https://api.experientiallabs.ai", experientialAPIOrigin("https://api.experientiallabs.ai/v1"))
	require.Equal(t, "https://api.experientiallabs.ai", experientialAPIOrigin("https://api.experientiallabs.ai"))
	require.Equal(t, "https://api.experientiallabs.ai", experientialAPIOrigin(""))
}

func TestProbeExperientialUsageReadsCreditsKeyAndLimits(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		require.Equal(t, "Bearer xpl_test", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/whoami":
			_, _ = w.Write([]byte(`{"org_id":"org_1","org_slug":"kaitech","key_id":"key_9","key_name":"lab0"}`))
		case "/api/v1/credits":
			_, _ = w.Write([]byte(`{"data":{"total_credits":120.5,"total_usage":37.25,"plan":{"tier":"pro","org_wide":[{"window":"week","used_tokens":2500,"limit_tokens":10000,"remaining_tokens":7500,"resets_at":"2026-12-14T00:00:00Z"}]}}}`))
		case "/api/v1/key":
			_, _ = w.Write([]byte(`{"data":{"label":"lab0","usage":12.5,"limit":50,"limit_remaining":37.5,"limit_reset":"weekly","is_free_tier":false,"usage_daily":1.5,"usage_weekly":6.5,"usage_monthly":12.5}}`))
		case "/api/gateway/keys/key_9/limits":
			_, _ = w.Write([]byte(`{"api_key_id":"key_9","daily_spend_cap_nano_usd":25000000000,"spend_cap_period":"weekly","requests_per_minute":600,"tokens_per_minute":null,"tokens_per_hour":null,"tokens_per_day":1000000,"tier":"tier_2","source":"explicit"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	svc := &OpenAIGatewayService{httpUpstream: experientialTestUpstream{}}
	usage, err := svc.ProbeExperientialUsage(context.Background(), experientialTestAccount(server.URL))
	require.NoError(t, err)
	require.NotNil(t, usage)

	require.Equal(t, "org_1", usage.OrgID)
	require.Equal(t, "key_9", usage.KeyID)
	require.InDelta(t, 120.5, usage.TotalCredits, 1e-9)
	require.InDelta(t, 37.25, usage.TotalUsage, 1e-9)
	require.InDelta(t, 83.25, usage.Balance, 1e-9)
	require.Equal(t, "pro", usage.PlanTier)
	require.Len(t, usage.Windows, 1)
	require.Equal(t, int64(7500), usage.Windows[0].RemainingTokens)

	require.InDelta(t, 12.5, usage.KeyUsage, 1e-9)
	require.NotNil(t, usage.KeyLimit)
	require.InDelta(t, 50, *usage.KeyLimit, 1e-9)
	require.NotNil(t, usage.KeyLimitRemaining)
	require.InDelta(t, 37.5, *usage.KeyLimitRemaining, 1e-9)
	require.InDelta(t, 1.5, usage.UsageDaily, 1e-9)
	require.InDelta(t, 6.5, usage.UsageWeekly, 1e-9)
	require.InDelta(t, 12.5, usage.UsageMonthly, 1e-9)

	require.NotNil(t, usage.RateLimits)
	require.NotNil(t, usage.RateLimits.SpendCapUSD)
	require.InDelta(t, 25, *usage.RateLimits.SpendCapUSD, 1e-9)
	require.Equal(t, "weekly", usage.RateLimits.SpendCapPeriod)
	require.NotNil(t, usage.RateLimits.RequestsPerMinute)
	require.Equal(t, int64(600), *usage.RateLimits.RequestsPerMinute)
	require.Nil(t, usage.RateLimits.TokensPerMinute)
	require.NotEmpty(t, usage.SampledAt)

	require.Equal(t, []string{"/api/whoami", "/api/v1/credits", "/api/v1/key", "/api/gateway/keys/key_9/limits"}, paths)
}

func TestProbeExperientialUsageRejectsNonExperientialAccount(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := experientialTestAccount("https://api.experientiallabs.ai/v1")
	account.Platform = PlatformOpenAI
	_, err := svc.ProbeExperientialUsage(context.Background(), account)
	require.ErrorIs(t, err, ErrExperientialUsageUnsupported)
}

func TestProbeExperientialUsageSurfacesHTTPFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"invalid key"}}`, http.StatusUnauthorized)
	}))
	defer server.Close()

	svc := &OpenAIGatewayService{httpUpstream: experientialTestUpstream{}}
	_, err := svc.ProbeExperientialUsage(context.Background(), experientialTestAccount(server.URL))
	require.Error(t, err)
	require.Contains(t, err.Error(), "401")
}

func TestGetExperientialUsageUsesPassiveSnapshot(t *testing.T) {
	snapshot := &ExperientialUsage{TotalCredits: 10, TotalUsage: 4, Balance: 6, KeyUsage: 1, SampledAt: "2026-12-09T03:00:00Z"}
	account := experientialTestAccount("https://relay.example.com/v1")
	raw, err := json.Marshal(snapshot)
	require.NoError(t, err)
	account.Extra[experientialUsageSnapshotExtraKey] = json.RawMessage(raw)

	svc := &AccountUsageService{}
	info, err := svc.getExperientialUsage(context.Background(), account, false)
	require.NoError(t, err)
	require.Equal(t, "passive", info.Source)
	require.NotNil(t, info.Experiential)
	require.InDelta(t, 6, info.Experiential.Balance, 1e-9)
	require.NotNil(t, info.UpdatedAt)
}

func TestPassiveUsageServesTheExperientialSnapshotWithoutProbing(t *testing.T) {
	snapshot := &ExperientialUsage{TotalCredits: 60, TotalUsage: 42, Balance: 18, SampledAt: "2026-12-15T01:00:00Z"}
	account := experientialTestAccount("https://api.experientiallabs.ai/v1")
	raw, err := json.Marshal(snapshot)
	require.NoError(t, err)
	account.Extra[experientialUsageSnapshotExtraKey] = json.RawMessage(raw)
	prober := &stubExperientialProber{err: errors.New("passive must not probe")}

	svc := &AccountUsageService{experientialUsageProber: prober}
	info, err := svc.getPassiveUsageForAccount(context.Background(), account)
	require.NoError(t, err)
	require.Equal(t, "passive", info.Source)
	require.Empty(t, info.Error)
	require.NotNil(t, info.Experiential)
	require.InDelta(t, 18, info.Experiential.Balance, 1e-9)
}

func TestGetExperientialUsageReportsProbeFailure(t *testing.T) {
	account := experientialTestAccount("https://api.experientiallabs.ai/v1")
	prober := &stubExperientialProber{err: errors.New("HTTP 401: invalid key")}
	svc := &AccountUsageService{experientialUsageProber: prober}
	info, err := svc.getExperientialUsage(context.Background(), account, true)
	require.NoError(t, err)
	require.Contains(t, info.Error, "HTTP 401")
}

type stubExperientialProber struct{ err error }

func (s *stubExperientialProber) ProbeExperientialUsage(context.Context, *Account) (*ExperientialUsage, error) {
	return nil, s.err
}

type experientialTestUpstream struct{}

func (experientialTestUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return http.DefaultClient.Do(req)
}

func (experientialTestUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return http.DefaultClient.Do(req)
}
