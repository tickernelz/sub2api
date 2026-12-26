package service

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMLAIUsageDailyRunsFromBaseline(t *testing.T) {
	account := &Account{
		Platform: PlatformMLAI,
		Extra: map[string]any{
			mlaiUsageSampledAtKey: "2026-12-26T06:48:05Z",
			mlaiUsageBillingKey:   `{"plan":"infinite","status":"trialing","runs":805,"dailyLimits":{"run_start":300}}`,
			mlaiUsageBaselineKey:  `{"reset_at":"2026-12-26T00:00:00Z","runs":613,"sampled_at":"2026-12-26T00:00:41Z"}`,
		},
	}
	plan := mlaiPlanUsageFromExtra(account)
	require.NotNil(t, plan)
	require.NotNil(t, plan.DailyRuns)
	require.Equal(t, 192, *plan.DailyRuns)
	require.Equal(t, 300, plan.DailyRunLimit)
	require.Equal(t, 805, plan.Runs)
}

func TestMLAIUsageDailyRunsHiddenForSnapshotBeforeReset(t *testing.T) {
	account := &Account{
		Platform: PlatformMLAI,
		Extra: map[string]any{
			mlaiUsageSampledAtKey: "2026-12-25T18:00:00Z",
			mlaiUsageBillingKey:   `{"runs":805,"dailyLimits":{"run_start":300}}`,
			mlaiUsageBaselineKey:  `{"reset_at":"2026-12-26T00:00:00Z","runs":613,"sampled_at":"2026-12-26T00:00:41Z"}`,
		},
	}
	plan := mlaiPlanUsageFromExtra(account)
	require.NotNil(t, plan)
	require.Nil(t, plan.DailyRuns)
}

func TestMLAIUsageDailyRunsHiddenForYesterdayBaseline(t *testing.T) {
	account := &Account{
		Platform: PlatformMLAI,
		Extra: map[string]any{
			mlaiUsageSampledAtKey: "2026-12-26T06:48:05Z",
			mlaiUsageBillingKey:   `{"runs":805,"dailyLimits":{"run_start":300}}`,
			mlaiUsageBaselineKey:  `{"reset_at":"2026-12-25T00:00:00Z","runs":390,"sampled_at":"2026-12-25T00:00:20Z"}`,
		},
	}
	plan := mlaiPlanUsageFromExtra(account)
	require.NotNil(t, plan)
	require.Nil(t, plan.DailyRuns)
}

func TestMLAIUsageDailyRunsHiddenWithoutBaseline(t *testing.T) {
	account := &Account{
		Platform: PlatformMLAI,
		Extra: map[string]any{
			mlaiUsageSampledAtKey: "2026-12-26T06:48:05Z",
			mlaiUsageBillingKey:   `{"runs":805,"dailyLimits":{"run_start":300}}`,
		},
	}
	plan := mlaiPlanUsageFromExtra(account)
	require.NotNil(t, plan)
	require.Nil(t, plan.DailyRuns)
}

func TestMLAIBaselineDueWindow(t *testing.T) {
	account := &Account{Platform: PlatformMLAI}
	require.True(t, mlaiBaselineDue(account, time.Date(2026, 12, 26, 0, 4, 0, 0, time.UTC)))
	require.False(t, mlaiBaselineDue(account, time.Date(2026, 12, 26, 0, 11, 0, 0, time.UTC)))

	captured := &Account{
		Platform: PlatformMLAI,
		Extra: map[string]any{
			mlaiUsageBaselineKey: `{"reset_at":"2026-12-26T00:00:00Z","runs":613,"sampled_at":"2026-12-26T00:01:00Z"}`,
		},
	}
	require.False(t, mlaiBaselineDue(captured, time.Date(2026, 12, 26, 0, 4, 0, 0, time.UTC)))
	require.True(t, mlaiBaselineDue(captured, time.Date(2026, 12, 27, 0, 2, 0, 0, time.UTC)))
}

func TestMLAIBaselineUpdatesRoundTrip(t *testing.T) {
	now := time.Date(2026, 12, 26, 0, 2, 30, 0, time.UTC)
	account := &Account{Extra: mlaiBaselineUpdates(now, 613)}
	baseline := mlaiBaselineFromAccount(account)
	require.NotNil(t, baseline)
	require.Equal(t, "2026-12-26T00:00:00Z", baseline.ResetAt)
	require.Equal(t, 613, baseline.Runs)
	require.Equal(t, "2026-12-26T00:02:30Z", baseline.SampledAt)
}

func TestMLAICaptureDailyBaselinePersistsResetRuns(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/billing" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"plan":"infinite","status":"trialing","runs":613,"dailyLimits":{"run_start":300}}`))
	}))
	defer server.Close()
	account := &Account{
		ID:       240,
		Platform: PlatformMLAI,
		Type:     AccountTypeOAuth,
		Credentials: map[string]any{
			"access_token": "mlaid_device",
			"base_url":     server.URL,
		},
		Extra: map[string]any{},
	}
	repo := &snapshotUpdateAccountRepo{updateExtraCalls: make(chan map[string]any, 1)}
	svc := &OpenAIGatewayService{accountRepo: repo}
	svc.captureMLAIDailyBaseline(account, time.Date(2026, 12, 26, 0, 2, 0, 0, time.UTC))

	updates := <-repo.updateExtraCalls
	baseline := mlaiBaselineFromAccount(&Account{Extra: updates})
	require.NotNil(t, baseline)
	require.Equal(t, "2026-12-26T00:00:00Z", baseline.ResetAt)
	require.Equal(t, 613, baseline.Runs)
	require.NotNil(t, mlaiBaselineFromAccount(account))
}

func TestMLAICaptureDailyBaselineSkipsOutsideResetWindow(t *testing.T) {
	repo := &snapshotUpdateAccountRepo{updateExtraCalls: make(chan map[string]any, 1)}
	svc := &OpenAIGatewayService{accountRepo: repo}
	account := &Account{ID: 240, Platform: PlatformMLAI, Extra: map[string]any{}}
	svc.captureMLAIDailyBaseline(account, time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC))

	select {
	case updates := <-repo.updateExtraCalls:
		t.Fatalf("unexpected baseline write: %v", updates)
	default:
	}
	require.Nil(t, mlaiBaselineFromAccount(account))
}
