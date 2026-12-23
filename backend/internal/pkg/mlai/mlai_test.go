//go:build unit

package mlai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func jsonResponse(status int, payload string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(bytes.NewBufferString(payload)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}
}

func TestClientHeadersOnCapabilities(t *testing.T) {
	var seen http.Header
	var seenURL string
	client := NewClient(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		seen = req.Header.Clone()
		seenURL = req.URL.String()
		return jsonResponse(http.StatusOK, `{"protocol":1,"minimumProtocol":1,"defaultModel":"pixis-opus","models":[{"id":"pixis","label":"Pixis","available":true,"vision":true,"efforts":["low","medium","high","max"]}]}`), nil
	}))
	caps, err := client.FetchCapabilities(context.Background())
	require.NoError(t, err)
	require.Equal(t, "https://code.ml.ai/api/clients", seenURL)
	require.Equal(t, "laptop", seen.Get("X-MLAI-Client"))
	require.Equal(t, ClientVersion, seen.Get("X-MLAI-Version"))
	require.Equal(t, "1", seen.Get("X-MLAI-Protocol"))
	require.Empty(t, seen.Get("Authorization"))
	require.Equal(t, "pixis-opus", caps.DefaultModel)
	require.Len(t, caps.Models, 1)
	require.Equal(t, "pixis", caps.Models[0].ID)
	require.Equal(t, []string{"low", "medium", "high", "max"}, caps.Models[0].Efforts)
}

func TestStartRunPayloadMatchesClientContract(t *testing.T) {
	var body map[string]any
	var auth string
	client := NewClient(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		auth = req.Header.Get("Authorization")
		raw, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &body))
		return jsonResponse(http.StatusOK, `{"runId":"r1","token":"mlrun_abc","expires":1798080616358,"budget":40000000,"gateway":"https://code.ml.ai/api/model/v1","model":{"id":"mlai-code","contextWindow":1048576,"responseReserve":32768,"vision":true},"caps":{"efforts":["low","high","max"],"nativeTools":true,"stream":true,"reasoningField":true,"headers":{}},"harness":"mlai"}`), nil
	}))
	result, err := client.StartRun(context.Background(), "mlaid_token", StartRequest{
		Project: "18f3ff40-b926-4b02-bfef-782df9a7e2fc",
		Folder:  "mlai-probe",
		Title:   "ignored",
		Model:   "pixis",
		Effort:  "low",
		Mode:    "guided",
		Steps:   0,
		Task:    "Reply with the single word PONG.",
	})
	require.NoError(t, err)
	require.Equal(t, "Bearer mlaid_token", auth)
	require.Equal(t, "start", body["action"])
	require.Equal(t, float64(2), body["names"])
	require.Equal(t, "18f3ff40-b926-4b02-bfef-782df9a7e2fc", body["folderProject"])
	require.Equal(t, "Reply with the single word PONG.", body["title"])
	run := body["run"].(map[string]any)
	require.Equal(t, "approve", run["mode"])
	require.Equal(t, "pixis", run["model"])
	require.Equal(t, "low", run["effort"])
	require.Equal(t, "engineer", run["role"])
	require.Equal(t, "off", run["planApproval"])
	require.Equal(t, "never", run["askFirst"])
	require.Equal(t, float64(120), run["steps"])
	require.Equal(t, float64(1), run["engineCaps"])
	require.Equal(t, "Reply with the single word PONG.", run["task"])
	require.Len(t, run["requestId"], 36)
	require.Equal(t, "mlrun_abc", result.Token)
	require.Equal(t, "https://code.ml.ai/api/model/v1", result.Gateway)
	require.Equal(t, "mlai-code", result.Model.ID)
	require.Equal(t, []string{"low", "high", "max"}, result.Caps.Efforts)
}

func TestStartRunClampsStepsAndReportsRetryKey(t *testing.T) {
	var seen map[string]any
	attempt := 0
	client := NewClient(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		seen = map[string]any{}
		_ = json.Unmarshal(raw, &seen)
		attempt++
		if attempt == 1 {
			return jsonResponse(http.StatusServiceUnavailable, `{"code":"start_unavailable","message":"busy","step":"queue","retryKey":"rk-1"}`), nil
		}
		return jsonResponse(http.StatusOK, `{"runId":"rx","token":"mlrun_x","gateway":"https://code.ml.ai/api/model/v1"}`), nil
	}))
	_, err := client.StartRun(context.Background(), "mlaid_token", StartRequest{Task: "hi", Steps: 900})
	apiErr, ok := IsStartUnavailable(err)
	require.True(t, ok)
	require.Equal(t, "rk-1", apiErr.RetryKey)
	require.Equal(t, "queue", apiErr.Step)
	run := seen["run"].(map[string]any)
	require.Equal(t, float64(MaxRunSteps), run["steps"])
	require.NotContains(t, seen, "retryKey")

	_, err = client.StartRun(context.Background(), "mlaid_token", StartRequest{Task: "hi", Steps: 900, RetryKey: "rk-1"})
	require.NoError(t, err)
	require.Equal(t, "rk-1", seen["retryKey"])
}

func TestStartRunRequiresTokenAndGateway(t *testing.T) {
	client := NewClient(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"runId":"r1","gateway":"https://code.ml.ai/api/model/v1"}`), nil
	}))
	_, err := client.StartRun(context.Background(), "mlaid_token", StartRequest{Task: "hi"})
	require.Error(t, err)
	require.Equal(t, "start_missing_token", ErrorCode(err))
}

func TestFinishRunSendsStateAndUsage(t *testing.T) {
	var body map[string]any
	var auth string
	client := NewClient(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		auth = req.Header.Get("Authorization")
		raw, _ := io.ReadAll(req.Body)
		require.NoError(t, json.Unmarshal(raw, &body))
		return jsonResponse(http.StatusOK, `{"ok":true,"finished":true,"tokens":89,"calls":1}`), nil
	}))
	err := client.FinishRun(context.Background(), "mlrun_abc", "completed", FinishUsage{Tokens: 89, Calls: 1})
	require.NoError(t, err)
	require.Equal(t, "Bearer mlrun_abc", auth)
	require.Equal(t, "finish", body["action"])
	require.Equal(t, "completed", body["state"])
	usage := body["usage"].(map[string]any)
	require.Equal(t, float64(89), usage["tokens"])
	require.Equal(t, float64(1), usage["calls"])
}

func TestParseCallbackCodeAndState(t *testing.T) {
	code, state := ParseCallbackCode("http://127.0.0.1:1234/callback?state=abc&code=xyz123")
	require.Equal(t, "xyz123", code)
	require.Equal(t, "abc", state)
	code, state = ParseCallbackCode("plaincode")
	require.Equal(t, "plaincode", code)
	require.Empty(t, state)
	require.True(t, ValidateState("abc", "abc"))
	require.False(t, ValidateState("abc", "other"))
}

func TestPendingLoginPKCE(t *testing.T) {
	pending, err := NewPendingLogin("fedora", 0)
	require.NoError(t, err)
	require.NotEmpty(t, pending.Verifier)
	require.NotEmpty(t, pending.State)
	require.Equal(t, pkceChallenge(pending.Verifier), pending.Challenge)
	client := NewClient(nil)
	url := client.AuthorizeURL(pending.State, pending.Challenge, pending.Label, "")
	require.Contains(t, url, "https://code.ml.ai/clients/auth?")
	require.Contains(t, url, "surface=laptop")
	require.Contains(t, url, "label=fedora")
}

func TestExchangeCodeRequiresDeviceToken(t *testing.T) {
	client := NewClient(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"token":"not-a-device-token"}`), nil
	}))
	_, err := client.ExchangeCode(context.Background(), "code", "verifier")
	require.Error(t, err)
	require.Equal(t, "exchange_missing_token", ErrorCode(err))
}

func TestChatCompletionsURLAndHeaders(t *testing.T) {
	url, err := ChatCompletionsURL("https://code.ml.ai/api/model/v1")
	require.NoError(t, err)
	require.Equal(t, "https://code.ml.ai/api/model/v1/chat/completions", url)
	_, err = ChatCompletionsURL("http://code.ml.ai/api/model/v1")
	require.Error(t, err)
	require.Equal(t, "gateway_invalid", ErrorCode(err))

	client := NewClient(nil)
	header := http.Header{}
	client.ApplyGatewayHeaders(header, "mlrun_abc", StartCaps{Headers: map[string]string{"X-Extra": "1"}}, true)
	require.Equal(t, EngineUserAgent, header.Get("User-Agent"))
	require.Equal(t, "Bearer mlrun_abc", header.Get("Authorization"))
	require.Equal(t, "text/event-stream", header.Get("Accept"))
	require.Equal(t, "1", header.Get("X-Extra"))
}

func TestApplyGatewayBodyDropsIncludeReasoningWhenUnsupported(t *testing.T) {
	body := []byte(`{"model":"main","include_reasoning":true,"messages":[]}`)
	updated := ApplyGatewayBody(body, StartCaps{ReasoningField: false})
	require.NotContains(t, string(updated), "include_reasoning")
	require.Contains(t, string(updated), `"model":"main"`)
	kept := ApplyGatewayBody(body, StartCaps{ReasoningField: true})
	require.Equal(t, string(body), string(kept))
}

func TestClampEffort(t *testing.T) {
	efforts := []string{"low", "high", "max"}
	require.Equal(t, "low", ClampEffort(efforts, "low"))
	require.Equal(t, "low", ClampEffort(efforts, "medium"))
	require.Equal(t, "low", ClampEffort(efforts, ""))
	require.Equal(t, "", ClampEffort(nil, "medium"))
	require.Equal(t, "low", ClampEffort([]string{"low", "high"}, "minimal"))
	require.Equal(t, "max", ClampEffort(efforts, "max"))
}

func TestDailyLimitClassification(t *testing.T) {
	require.True(t, IsDailyLimit(&Error{Code: CodeDailyRunLimit}))
	require.True(t, IsDailyLimit(&Error{Code: CodeDailyRunUpgrade}))
	require.False(t, IsDailyLimit(&Error{Code: CodeTrialHours}))
	require.True(t, IsTrialLimit(&Error{Code: CodeTrialHours}))
	require.True(t, IsSignInRequired(&Error{Status: http.StatusUnauthorized}))
}

func TestErrorCodeFromUnauthorizedResponse(t *testing.T) {
	client := NewClient(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusUnauthorized, `{"error":"expired"}`), nil
	}))
	_, err := client.Whoami(context.Background(), "mlaid_token")
	require.Error(t, err)
	require.Equal(t, CodeSignInRequired, ErrorCode(err))
	require.Equal(t, http.StatusUnauthorized, StatusCode(err))
}

func TestFetchBillingSendsDeviceTokenAndParsesPlan(t *testing.T) {
	var seen http.Header
	var seenURL string
	client := NewClient(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		seen = req.Header.Clone()
		seenURL = req.URL.String()
		return jsonResponse(http.StatusOK, `{"configured":true,"signedIn":false,"plan":"infinite","status":"trialing","paid":true,"unlimited":false,"builders":1,"dailyLimits":{"run_start":300,"workspace_create":40},"runs":2,"periodStart":"2026-12-23T14:38:05+00:00","periodEnd":"2026-12-30T14:38:05+00:00","cancelAtPeriodEnd":true,"trial":{"active":true,"endsAt":"2026-12-30T14:38:05.000Z","frontierTokens":0,"frontierUsed":0},"credits":{"plan":"infinite","account":"personal","payer":true,"builders":1,"allowance":null,"used":0,"monthlyLeft":null,"bank":25,"available":null,"running":0,"cpu":{"allowance":24000,"used":0,"pack":0,"left":null},"reviews":{"allowance":600,"used":0,"pack":0,"left":600},"frontier":{"balance":0,"spent":0,"fee":0.08},"periodEnd":"2026-12-30T14:38:05+00:00"}}`), nil
	}))
	billing, err := client.FetchBilling(context.Background(), "mlaid_device")
	require.NoError(t, err)
	require.Equal(t, "https://code.ml.ai/api/billing", seenURL)
	require.Equal(t, "Bearer mlaid_device", seen.Get("Authorization"))
	require.Equal(t, "laptop", seen.Get("X-MLAI-Client"))
	require.Equal(t, "infinite", billing.Plan)
	require.Equal(t, "trialing", billing.Status)
	require.True(t, billing.Trial.Active)
	require.Equal(t, 300, billing.DailyLimits.RunStart)
	require.Equal(t, 2, billing.Runs)
	require.Equal(t, int64(25), billing.Credits.Bank)
	require.Nil(t, billing.Credits.Monthly)
	require.NotNil(t, billing.Credits.Reviews.Left)
	require.Equal(t, int64(600), *billing.Credits.Reviews.Left)
	require.Nil(t, billing.Credits.CPU.Left)
	require.Equal(t, int64(24000), billing.Credits.CPU.Allowance)
	require.True(t, billing.SubscriptionActive)
}

func TestFetchBillingMapsUnauthorized(t *testing.T) {
	client := NewClient(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusUnauthorized, `{"error":"Sign in required","code":"sign_in_required"}`), nil
	}))
	_, err := client.FetchBilling(context.Background(), "mlaid_expired")
	require.Error(t, err)
	require.True(t, IsSignInRequired(err))
	require.Equal(t, http.StatusUnauthorized, StatusCode(err))
}
