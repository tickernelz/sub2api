//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/mlai"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type mlaiRoundTripFunc func(*http.Request) (*http.Response, error)

func (f mlaiRoundTripFunc) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func mlaiJSONResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}
}

func TestMLAIRunStartUsesModelMappingAndClampsEffort(t *testing.T) {
	account := &Account{
		ID:       77,
		Name:     "mlai-test",
		Platform: PlatformMLAI,
		Type:     AccountTypeOAuth,
		Credentials: map[string]any{
			"access_token": "mlaid_device",
			"model_mapping": map[string]any{
				"gpt-6.3-astra": "gpt-6-astra",
			},
		},
	}
	var startBody map[string]any
	client := mlai.NewClient(mlaiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "https://code.ml.ai/api/laptop", req.URL.String())
		require.Equal(t, "Bearer mlaid_device", req.Header.Get("Authorization"))
		raw, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &startBody))
		return mlaiJSONResponse(http.StatusOK, `{"runId":"r1","token":"mlrun_abc","expires":1798080616358,"budget":40000000,"accountTokensLeft":123456,"gateway":"https://code.ml.ai/api/model/v1","model":{"id":"mlai-code"},"caps":{"efforts":["low","high","max"],"reasoningField":true,"headers":{}},"harness":"mlai"}`), nil
	}))
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
	run, err := svc.startMLAIRunWithClient(context.Background(), client, account, "gpt-6-astra", "medium", "Reply PONG")
	require.NoError(t, err)
	require.Equal(t, "gpt-6-astra", startBody["run"].(map[string]any)["model"])
	require.Equal(t, "Reply PONG", startBody["run"].(map[string]any)["task"])
	require.Equal(t, "mlrun_abc", run.Token)
	require.Equal(t, int64(123456), run.AccountTokensLeft)

	body := []byte(`{"model":"gpt-6-astra","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"medium","stream":true}`)
	rewritten := applyMLAIRunBody(body, run, "medium")
	require.Equal(t, "main", gjson.GetBytes(rewritten, "model").String())
	require.Contains(t, string(rewritten), `"reasoning_effort":"low"`)
	require.NotContains(t, string(rewritten), "gpt-6-astra")
}

func TestMLAIRunFinishRecordsStreamedUsage(t *testing.T) {
	account := &Account{ID: 78, Name: "mlai-finish", Platform: PlatformMLAI, Type: AccountTypeOAuth, Credentials: map[string]any{"access_token": "mlaid_device"}}
	run := &mlai.StartResult{RunID: "r1", Token: "mlrun_abc", Gateway: "https://code.ml.ai/api/model/v1"}
	var finished mlai.FinishUsage
	var finishState string
	client := mlai.NewClient(mlaiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.Contains(t, string(raw), `"action":"finish"`)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(raw, &payload))
		finishState, _ = payload["state"].(string)
		usage, _ := payload["usage"].(map[string]any)
		if tokens, ok := usage["tokens"].(float64); ok {
			finished.Tokens = int(tokens)
		}
		if calls, ok := usage["calls"].(float64); ok {
			finished.Calls = int(calls)
		}
		return mlaiJSONResponse(http.StatusOK, `{"ok":true,"finished":true,"tokens":59,"calls":1}`), nil
	}))
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
	streamBody := "data: {\"choices\":[{\"delta\":{\"content\":\"PONG\"}}]}\n\ndata: {\"usage\":{\"prompt_tokens\":44,\"completion_tokens\":15,\"total_tokens\":59}}\n\ndata: [DONE]\n\n"
	var seenState string
	var seenUsage mlai.FinishUsage
	wrapped := newMLAIRunResponseBody(io.NopCloser(strings.NewReader(streamBody)), func(state string, usage mlai.FinishUsage) {
		seenState = state
		seenUsage = usage
		svc.finishMLAIRunWithClient(account, client, run, state, usage)
	})
	_, err := io.ReadAll(wrapped)
	require.NoError(t, err)
	require.NoError(t, wrapped.Close())
	require.Equal(t, "completed", seenState)
	require.Equal(t, 59, seenUsage.Tokens)
	require.Equal(t, 1, seenUsage.Calls)
	require.Equal(t, "completed", finishState)
	require.Equal(t, 59, finished.Tokens)
}

func TestMLAIRunStartDailyLimitCoolsDownAccount(t *testing.T) {
	account := &Account{ID: 79, Name: "mlai-limit", Platform: PlatformMLAI, Type: AccountTypeOAuth, Credentials: map[string]any{"access_token": "mlaid_device"}}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
	client := mlai.NewClient(mlaiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return mlaiJSONResponse(http.StatusTooManyRequests, `{"error":"Daily run limit reached","code":"daily_run_limit"}`), nil
	}))
	_, err := svc.startMLAIRunWithClient(context.Background(), client, account, "pixis-opus", "", "hi")
	require.Error(t, err)
	failover := svc.mlaiRunFailoverError(account, nil, err)
	require.Error(t, failover)
	var upstream *UpstreamFailoverError
	require.ErrorAs(t, failover, &upstream)
	require.Equal(t, http.StatusTooManyRequests, upstream.StatusCode)
	require.Equal(t, mlai.StatusCode(err), upstream.StatusCode)
	require.True(t, mlai.IsDailyLimit(err))
	require.True(t, mlai.IsSignInRequired(err) == false)
	require.True(t, time.Now().Before(nextUTCMidnight(time.Now())))
}

func TestMLAIPlanUsageReadsBillingSnapshot(t *testing.T) {
	account := &Account{
		ID:       80,
		Platform: PlatformMLAI,
		Type:     AccountTypeOAuth,
		Extra: map[string]any{
			mlaiUsageSampledAtKey: "2026-12-23T16:52:52Z",
			mlaiUsageDefaultKey:   "pixis-opus",
			mlaiUsageModelKey:     []string{"pixis-opus", "pixis"},
			mlaiUsageBillingKey:   `{"plan":"infinite","status":"trialing","paid":true,"unlimited":false,"access":"infinite","builders":1,"dailyLimits":{"run_start":300,"workspace_create":40},"runs":2,"periodStart":"2026-12-23T14:38:05+00:00","periodEnd":"2026-12-30T14:38:05+00:00","cancelAtPeriodEnd":true,"trial":{"active":true,"endsAt":"2026-12-30T14:38:05.000Z","frontierTokens":0,"frontierUsed":0},"credits":{"plan":"infinite","account":"personal","payer":true,"builders":1,"allowance":null,"used":0,"monthlyLeft":null,"bank":25,"available":null,"running":0,"cpu":{"allowance":24000,"used":0,"pack":0,"left":null},"reviews":{"allowance":600,"used":0,"pack":0,"left":600},"frontier":{"balance":0,"spent":0,"fee":0.08},"periodEnd":"2026-12-30T14:38:05+00:00"}}`,
		},
	}
	plan := mlaiPlanUsageFromExtra(account)
	require.NotNil(t, plan)
	require.Equal(t, "infinite", plan.Plan)
	require.Equal(t, "trialing", plan.Status)
	require.True(t, plan.TrialActive)
	require.Equal(t, 300, plan.DailyRunLimit)
	require.Equal(t, 2, plan.Runs)
	require.Equal(t, int64(25), plan.CreditsBank)
	require.Equal(t, "pixis-opus", plan.DefaultModel)
	require.Equal(t, []string{"pixis-opus", "pixis"}, plan.Models)
}

func TestMLAIModelIDsFromCapabilitiesSkipsUnavailable(t *testing.T) {
	caps := &mlai.Capabilities{
		DefaultModel: "pixis-opus",
		Models: []mlai.Model{
			{ID: "pixis-opus", Available: true},
			{ID: "disabled-model", Available: false},
			{ID: "pixis", Available: true},
			{ID: "pixis", Available: true},
		},
	}
	require.Equal(t, []string{"pixis-opus", "pixis"}, MLAIModelIDsFromCapabilities(caps))
	require.Equal(t, DefaultMLAIModelIDs(), MLAIModelIDsFromCapabilities(&mlai.Capabilities{}))
}

func TestMLAIGatewayRoundTripStartChatFinish(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, clientStream := range []bool{false, true} {
		upstream := &httpUpstreamRecorder{responses: []*http.Response{
			mlaiJSONResponse(http.StatusOK, `{"runId":"r1","token":"mlrun_abc","expires":1798080616358,"budget":40000000,"accountTokensLeft":999,"gateway":"https://code.ml.ai/api/model/v1","model":{"id":"mlai-code","contextWindow":1048576,"responseReserve":32768,"vision":true},"caps":{"efforts":["low","high","max"],"nativeTools":true,"stream":true,"reasoningField":true,"maxTokensField":"max_completion_tokens","review":true,"notes":false,"headers":{}},"harness":"mlai"}`),
			{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"PONG\"}}],\"model\":\"pixis-opus\"}\n\ndata: {\"choices\":[{\"index\":0,\"finish_reason\":\"stop\",\"delta\":{}}],\"model\":\"pixis-opus\"}\n\ndata: {\"choices\":[],\"model\":\"pixis-opus\",\"usage\":{\"prompt_tokens\":44,\"completion_tokens\":15,\"total_tokens\":59}}\n\ndata: [DONE]\n\n"))},
			mlaiJSONResponse(http.StatusOK, `{"ok":true,"finished":true,"tokens":59,"calls":1}`),
		}}
		svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
		account := &Account{
			ID:          91,
			Name:        "mlai-roundtrip",
			Platform:    PlatformMLAI,
			Type:        AccountTypeOAuth,
			Status:      StatusActive,
			Schedulable: true,
			Concurrency: 1,
			Credentials: map[string]any{
				"access_token":  "mlaid_device",
				"model_mapping": map[string]any{"gpt-6.3-astra": "pixis-opus"},
			},
		}
		body := []byte(`{"model":"gpt-6.3-astra","messages":[{"role":"system","content":"You are a concise assistant."},{"role":"user","content":"Reply with the single word PONG."}],"max_tokens":64,"stream":false}`)
		if clientStream {
			body = []byte(`{"model":"gpt-6.3-astra","messages":[{"role":"user","content":"Reply with the single word PONG."}],"max_tokens":64,"stream":true}`)
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Request.Header.Set("Accept-Language", "id-ID,id;q=0.9")

		result, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body, "", "")
		require.NoError(t, err)
		require.NotNil(t, result)
		require.Len(t, upstream.requests, 3)

		startReq := upstream.requests[0]
		require.Equal(t, "https://code.ml.ai/api/laptop", startReq.URL.String())
		require.Equal(t, "Bearer mlaid_device", startReq.Header.Get("Authorization"))
		require.Equal(t, mlai.ClientSurface, startReq.Header.Get("X-MLAI-Client"))
		require.Equal(t, mlai.ClientVersion, startReq.Header.Get("X-MLAI-Version"))
		require.Equal(t, mlai.ProtocolVersion, startReq.Header.Get("X-MLAI-Protocol"))
		startBody := gjson.ParseBytes(upstream.bodies[0])
		require.Equal(t, "start", startBody.Get("action").String())
		require.Equal(t, "pixis-opus", startBody.Get("run.model").String())
		require.Equal(t, "medium", startBody.Get("run.effort").String())
		require.Equal(t, "engineer", startBody.Get("run.role").String())
		require.Equal(t, "approve", startBody.Get("run.mode").String())
		require.Equal(t, float64(120), startBody.Get("run.steps").Float())
		require.Equal(t, float64(1), startBody.Get("run.engineCaps").Float())
		require.Equal(t, "Reply with the single word PONG.", startBody.Get("run.task").String())

		chatReq := upstream.requests[1]
		require.Equal(t, "https://code.ml.ai/api/model/v1/chat/completions", chatReq.URL.String())
		require.Equal(t, "Bearer mlrun_abc", chatReq.Header.Get("Authorization"))
		require.Equal(t, "mlai-engine/1 (+https://ml.ai)", chatReq.Header.Get("User-Agent"))
		require.Empty(t, chatReq.Header.Get("Accept-Language"))
		chatBody := gjson.ParseBytes(upstream.bodies[1])
		require.Equal(t, "main", chatBody.Get("model").String())
		require.Equal(t, "low", chatBody.Get("reasoning_effort").String())
		require.True(t, chatBody.Get("stream").Bool())
		require.True(t, chatBody.Get("stream_options.include_usage").Bool())
		require.Equal(t, float64(64), chatBody.Get("max_completion_tokens").Float())
		require.False(t, chatBody.Get("max_tokens").Exists())
		require.NotContains(t, string(upstream.bodies[1]), "gpt-6.3-astra")

		finishReq := upstream.requests[2]
		require.Equal(t, "https://code.ml.ai/api/laptop", finishReq.URL.String())
		require.Equal(t, "Bearer mlrun_abc", finishReq.Header.Get("Authorization"))
		finishBody := gjson.ParseBytes(upstream.bodies[2])
		require.Equal(t, "finish", finishBody.Get("action").String())
		require.Equal(t, "completed", finishBody.Get("state").String())
		require.Equal(t, float64(59), finishBody.Get("usage.tokens").Float())
		require.Equal(t, float64(1), finishBody.Get("usage.calls").Float())

		require.Equal(t, 59, result.Usage.InputTokens+result.Usage.OutputTokens)
	}
}
