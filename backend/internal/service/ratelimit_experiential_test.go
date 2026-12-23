//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type experientialModelRateLimitCall struct {
	accountID int64
	scope     string
	resetAt   time.Time
	reason    string
}

type experientialRateLimitRepoStub struct {
	mockAccountRepoForGemini
	setErrorCalls  int
	lastErrorMsg   string
	tempCalls      int
	lastTempUntil  time.Time
	lastTempReason string
	tempErr        error
	modelCalls     []experientialModelRateLimitCall
	modelErr       error
}

func (r *experientialRateLimitRepoStub) SetError(_ context.Context, _ int64, errorMsg string) error {
	r.setErrorCalls++
	r.lastErrorMsg = errorMsg
	return nil
}

func (r *experientialRateLimitRepoStub) SetTempUnschedulable(_ context.Context, _ int64, until time.Time, reason string) error {
	r.tempCalls++
	r.lastTempUntil = until
	r.lastTempReason = reason
	return r.tempErr
}

func (r *experientialRateLimitRepoStub) SetModelRateLimit(_ context.Context, id int64, scope string, resetAt time.Time, reason ...string) error {
	call := experientialModelRateLimitCall{
		accountID: id,
		scope:     scope,
		resetAt:   resetAt,
	}
	if len(reason) > 0 {
		call.reason = reason[0]
	}
	r.modelCalls = append(r.modelCalls, call)
	return r.modelErr
}

func experientialRateLimitTestAccount() *Account {
	return &Account{
		ID:          236,
		Name:        "xpl-1",
		Platform:    PlatformExperiential,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{
			"api_key":  "xpl_test",
			"base_url": "https://api.experientiallabs.ai/v1",
			"model_mapping": map[string]any{
				"deepseek-flash": "deepseek-v4.1-flash-1214",
			},
		},
		Extra: map[string]any{},
	}
}

func TestExperientialPaymentRequiredCoolsDownOnlyTheRequestedModel(t *testing.T) {
	repo := &experientialRateLimitRepoStub{}
	svc := &RateLimitService{accountRepo: repo}
	account := experientialRateLimitTestAccount()

	handled := svc.HandleUpstreamError(
		context.Background(),
		account,
		http.StatusPaymentRequired,
		http.Header{},
		[]byte(`{"error":{"code":"insufficient_credits","message":"insufficient_credits: Your organization has no available platform credits"}}`),
		"deepseek-flash",
	)

	require.True(t, handled)
	require.Zero(t, repo.setErrorCalls)
	require.Zero(t, repo.tempCalls)
	require.Len(t, repo.modelCalls, 1)
	call := repo.modelCalls[0]
	require.Equal(t, account.ID, call.accountID)
	require.Equal(t, "deepseek-v4.1-flash-1214", call.scope)
	require.Equal(t, experientialPaymentModelReason+": insufficient_credits", call.reason)
	require.WithinDuration(t, time.Now().Add(experientialModelCooldown), call.resetAt, 5*time.Second)

	require.Equal(t, StatusActive, account.Status)
	require.True(t, account.Schedulable)
	require.True(t, account.IsSchedulable())
	require.False(t, account.IsSchedulableForModel("deepseek-flash"))
	require.True(t, account.IsSchedulableForModel("gpt-6-luna"))
}

func TestExperientialPaymentRequiredAccountActionUsesTempUnschedulable(t *testing.T) {
	for _, code := range []string{"card_required", "email_unverified", "org_under_review"} {
		t.Run(code, func(t *testing.T) {
			repo := &experientialRateLimitRepoStub{}
			svc := &RateLimitService{accountRepo: repo}
			account := experientialRateLimitTestAccount()

			handled := svc.HandleUpstreamError(
				context.Background(),
				account,
				http.StatusPaymentRequired,
				http.Header{},
				[]byte(`{"error":{"code":"`+code+`","message":"`+code+`: action required"}}`),
				"deepseek-flash",
			)

			require.True(t, handled)
			require.Zero(t, repo.setErrorCalls)
			require.Zero(t, len(repo.modelCalls))
			require.Equal(t, 1, repo.tempCalls)
			require.Equal(t, experientialAccountActionReason+": "+code, repo.lastTempReason)
			require.WithinDuration(t, time.Now().Add(experientialAccountActionCooldown), repo.lastTempUntil, 5*time.Second)
			require.Equal(t, StatusActive, account.Status)
			require.True(t, account.Schedulable)
			require.True(t, account.IsSchedulableForModel("gpt-6-luna"))
		})
	}
}

func TestExperientialPaymentRequiredAnthropicEnvelopeWithoutCode(t *testing.T) {
	tests := []struct {
		name       string
		message    string
		wantTemp   int
		wantModel  int
		wantReason string
	}{
		{
			name:       "model scoped credits",
			message:    "insufficient_credits: Your organization has no available platform credits",
			wantModel:  1,
			wantReason: experientialPaymentModelReason + ": insufficient_credits",
		},
		{
			name:       "account action",
			message:    "email_unverified: verify your email",
			wantTemp:   1,
			wantReason: experientialAccountActionReason + ": email_unverified",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &experientialRateLimitRepoStub{}
			svc := &RateLimitService{accountRepo: repo}
			account := experientialRateLimitTestAccount()
			body := []byte(`{"type":"error","error":{"type":"invalid_request_error","message":"` + tt.message + `"}}`)

			handled := svc.HandleUpstreamError(context.Background(), account, http.StatusPaymentRequired, http.Header{}, body, "deepseek-flash")

			require.True(t, handled)
			require.Zero(t, repo.setErrorCalls)
			require.Equal(t, tt.wantTemp, repo.tempCalls)
			require.Len(t, repo.modelCalls, tt.wantModel)
			if tt.wantTemp > 0 {
				require.Equal(t, tt.wantReason, repo.lastTempReason)
			}
			if tt.wantModel > 0 {
				require.Equal(t, "deepseek-v4.1-flash-1214", repo.modelCalls[0].scope)
				require.Equal(t, tt.wantReason, repo.modelCalls[0].reason)
				require.False(t, account.IsSchedulableForModel("deepseek-flash"))
				require.True(t, account.IsSchedulableForModel("gpt-6-luna"))
			}
		})
	}
}

func TestExperientialPaymentRequiredWithoutModelUsesTempUnschedulable(t *testing.T) {
	repo := &experientialRateLimitRepoStub{}
	svc := &RateLimitService{accountRepo: repo}
	account := experientialRateLimitTestAccount()

	handled := svc.HandleUpstreamError(
		context.Background(),
		account,
		http.StatusPaymentRequired,
		http.Header{},
		[]byte(`{"error":{"code":"insufficient_credits","message":"insufficient_credits: no credits"}}`),
	)

	require.True(t, handled)
	require.Zero(t, repo.setErrorCalls)
	require.Zero(t, len(repo.modelCalls))
	require.Equal(t, 1, repo.tempCalls)
	require.Equal(t, experientialAccountActionReason+": insufficient_credits", repo.lastTempReason)
	require.Equal(t, StatusActive, account.Status)
	require.True(t, account.Schedulable)
}

func TestExperientialModelCooldownWriteFailureDoesNotSetError(t *testing.T) {
	repo := &experientialRateLimitRepoStub{modelErr: errors.New("write failed")}
	svc := &RateLimitService{accountRepo: repo}
	account := experientialRateLimitTestAccount()

	handled := svc.HandleUpstreamError(
		context.Background(),
		account,
		http.StatusPaymentRequired,
		http.Header{},
		[]byte(`{"error":{"code":"insufficient_credits","message":"insufficient_credits: no credits"}}`),
		"deepseek-flash",
	)

	require.True(t, handled)
	require.Zero(t, repo.setErrorCalls)
	require.Zero(t, repo.tempCalls)
	require.Len(t, repo.modelCalls, 1)
	require.Equal(t, StatusActive, account.Status)
	require.True(t, account.Schedulable)
}

func TestExperientialForbiddenModelCodesUseModelCooldown(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		request string
		want    string
	}{
		{
			name:    "openai model_not_granted",
			body:    `{"error":{"code":"model_not_granted","message":"model_not_granted: not available for this key"}}`,
			request: "deepseek-flash",
			want:    experientialForbiddenModelReason + ": model_not_granted",
		},
		{
			name:    "anthropic permission not granted",
			body:    `{"type":"error","error":{"type":"permission_error","message":"Your API key is not granted access to this model"}}`,
			request: "deepseek-flash",
			want:    experientialForbiddenModelReason + ": model_not_granted",
		},
		{
			name:    "model location unsupported",
			body:    `{"error":{"code":"model_location_not_supported","message":"model_location_not_supported: region blocked"}}`,
			request: "deepseek-flash",
			want:    experientialForbiddenModelReason + ": model_location_not_supported",
		},
		{
			name:    "organization kyc required",
			body:    `{"error":{"code":"org_kyc_required","message":"org_kyc_required: verify organization"}}`,
			request: "deepseek-flash",
			want:    experientialForbiddenModelReason + ": org_kyc_required",
		},
		{
			name:    "uncensored access suspended",
			body:    `{"error":{"code":"uncensored_access_suspended","message":"uncensored_access_suspended: suspended"}}`,
			request: "deepseek-flash",
			want:    experientialForbiddenModelReason + ": uncensored_access_suspended",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &experientialRateLimitRepoStub{}
			svc := &RateLimitService{accountRepo: repo}
			account := experientialRateLimitTestAccount()

			handled := svc.HandleUpstreamError(context.Background(), account, http.StatusForbidden, http.Header{}, []byte(tt.body), tt.request)

			require.True(t, handled)
			require.Zero(t, repo.setErrorCalls)
			require.Zero(t, repo.tempCalls)
			require.Len(t, repo.modelCalls, 1)
			require.Equal(t, "deepseek-v4.1-flash-1214", repo.modelCalls[0].scope)
			require.Equal(t, tt.want, repo.modelCalls[0].reason)
			require.WithinDuration(t, time.Now().Add(experientialModelCooldown), repo.modelCalls[0].resetAt, 5*time.Second)
			require.Equal(t, StatusActive, account.Status)
			require.True(t, account.Schedulable)
			require.True(t, account.IsSchedulableForModel("gpt-6-luna"))
		})
	}
}

func TestExperientialForbiddenEndUserSuspensionHasNoPenalty(t *testing.T) {
	repo := &experientialRateLimitRepoStub{}
	svc := &RateLimitService{accountRepo: repo}
	account := experientialRateLimitTestAccount()

	handled := svc.HandleUpstreamError(
		context.Background(),
		account,
		http.StatusForbidden,
		http.Header{},
		[]byte(`{"error":{"code":"uncensored_end_user_suspended","message":"uncensored_end_user_suspended: end user suspended"}}`),
		"deepseek-flash",
	)

	require.True(t, handled)
	require.Zero(t, repo.setErrorCalls)
	require.Zero(t, repo.tempCalls)
	require.Zero(t, len(repo.modelCalls))
	require.True(t, account.IsSchedulableForModel("deepseek-flash"))
}

func TestExperientialForbiddenUnknownCodeHasNoPermanentPenalty(t *testing.T) {
	repo := &experientialRateLimitRepoStub{}
	svc := &RateLimitService{accountRepo: repo}
	account := experientialRateLimitTestAccount()

	handled := svc.HandleUpstreamError(
		context.Background(),
		account,
		http.StatusForbidden,
		http.Header{},
		[]byte(`{"error":{"code":"unexpected_policy_denial","message":"unexpected_policy_denial: denied"}}`),
		"deepseek-flash",
	)

	require.True(t, handled)
	require.Zero(t, repo.setErrorCalls)
	require.Zero(t, repo.tempCalls)
	require.Zero(t, len(repo.modelCalls))
	require.True(t, account.IsSchedulableForModel("deepseek-flash"))
}

func TestExperientialUnauthorizedRemainsCredentialLevel(t *testing.T) {
	repo := &experientialRateLimitRepoStub{}
	svc := &RateLimitService{accountRepo: repo}
	account := experientialRateLimitTestAccount()

	handled := svc.HandleUpstreamError(
		context.Background(),
		account,
		http.StatusUnauthorized,
		http.Header{},
		[]byte(`{"error":{"code":"invalid_key","message":"invalid api key"}}`),
		"deepseek-flash",
	)

	require.True(t, handled)
	require.Equal(t, 1, repo.setErrorCalls)
	require.Zero(t, repo.tempCalls)
	require.Zero(t, len(repo.modelCalls))
}

func TestNonExperientialPaymentRequiredStillSetsError(t *testing.T) {
	repo := &experientialRateLimitRepoStub{}
	svc := &RateLimitService{accountRepo: repo}
	account := &Account{
		ID:          991,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{"api_key": "sk-test"},
		Extra:       map[string]any{},
	}

	handled := svc.HandleUpstreamError(
		context.Background(),
		account,
		http.StatusPaymentRequired,
		http.Header{},
		[]byte(`{"error":{"message":"Payment required"}}`),
		"gpt-5.4",
	)

	require.True(t, handled)
	require.Equal(t, 1, repo.setErrorCalls)
	require.Zero(t, repo.tempCalls)
	require.Zero(t, len(repo.modelCalls))
}
