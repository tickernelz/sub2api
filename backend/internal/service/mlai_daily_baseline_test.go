package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/mlai"
	"github.com/stretchr/testify/require"
)

type mlaiBaselineRepo struct {
	AccountRepository
	mu      sync.Mutex
	load    func() (*Account, error)
	loads   int
	updates []map[string]any
}

func (r *mlaiBaselineRepo) GetByID(_ context.Context, _ int64) (*Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loads++
	return r.load()
}

func (r *mlaiBaselineRepo) UpdateExtra(_ context.Context, _ int64, updates map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := updates[mlaiUsageBaselineKey]; ok {
		r.updates = append(r.updates, updates)
	}
	return nil
}

func newMLAIBaselineServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"plan":"infinite","status":"trialing","runs":613,"dailyLimits":{"run_start":300}}`))
	}))
	t.Cleanup(server.Close)
	return server
}

func newMLAIBaselineAccount(baseURL string) *Account {
	return &Account{
		ID:          240,
		Platform:    PlatformMLAI,
		Type:        AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "mlaid_device", "base_url": baseURL},
		Extra:       map[string]any{},
	}
}

func TestMLAIBaselineSweepLeavesRequestAccountUntouched(t *testing.T) {
	server := newMLAIBaselineServer(t)
	repo := &mlaiBaselineRepo{load: func() (*Account, error) {
		return newMLAIBaselineAccount(server.URL), nil
	}}
	svc := &OpenAIGatewayService{accountRepo: repo}
	request := newMLAIBaselineAccount(server.URL)
	svc.rememberMLAIBaselineAccount(request)
	now := time.Date(2026, 12, 26, 0, 2, 0, 0, time.UTC)

	done := make(chan struct{})
	var writer sync.WaitGroup
	writer.Add(1)
	go func() {
		defer writer.Done()
		for {
			select {
			case <-done:
				return
			default:
				svc.recordMLAIRunBudget(request, &mlai.StartResult{Budget: 100, AccountTokensLeft: 200})
			}
		}
	}()
	for range 20 {
		svc.captureMLAIDailyBaselines(now)
	}
	close(done)
	writer.Wait()

	require.Nil(t, mlaiBaselineFromAccount(request))
	repo.mu.Lock()
	defer repo.mu.Unlock()
	require.NotEmpty(t, repo.updates)
	baseline := mlaiBaselineFromAccount(&Account{Extra: repo.updates[0]})
	require.NotNil(t, baseline)
	require.Equal(t, 613, baseline.Runs)
}

func TestMLAIBaselineSweepLoadsAccountsOnlyInResetWindow(t *testing.T) {
	server := newMLAIBaselineServer(t)
	repo := &mlaiBaselineRepo{load: func() (*Account, error) {
		return newMLAIBaselineAccount(server.URL), nil
	}}
	svc := &OpenAIGatewayService{accountRepo: repo}
	svc.rememberMLAIBaselineAccount(newMLAIBaselineAccount(server.URL))

	svc.captureMLAIDailyBaselines(time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC))
	require.Zero(t, repo.loads)
	svc.captureMLAIDailyBaselines(time.Date(2026, 12, 26, 0, 2, 0, 0, time.UTC))
	require.Equal(t, 1, repo.loads)
	require.Len(t, repo.updates, 1)
}

func TestMLAIBaselineSweepForgetsDeletedAccount(t *testing.T) {
	repo := &mlaiBaselineRepo{load: func() (*Account, error) { return nil, ErrAccountNotFound }}
	svc := &OpenAIGatewayService{accountRepo: repo}
	svc.rememberMLAIBaselineAccount(&Account{ID: 240, Platform: PlatformMLAI})
	now := time.Date(2026, 12, 26, 0, 2, 0, 0, time.UTC)

	svc.captureMLAIDailyBaselines(now)
	svc.captureMLAIDailyBaselines(now)
	require.Equal(t, 1, repo.loads)
	require.Empty(t, repo.updates)
}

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
