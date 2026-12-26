//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/mlai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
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
	finishCh := make(chan map[string]any, 1)
	client := mlai.NewClient(mlaiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, err
		}
		finishCh <- payload
		return mlaiJSONResponse(http.StatusOK, `{"ok":true,"finished":true,"tokens":59,"calls":1}`), nil
	}))
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
	streamBody := "data: {\"choices\":[{\"delta\":{\"content\":\"PONG\"}}]}\n\ndata: {\"usage\":{\"prompt_tokens\":44,\"completion_tokens\":15,\"total_tokens\":59}}\n\ndata: [DONE]\n\n"
	seenCh := make(chan mlai.FinishUsage, 1)
	wrapped := newMLAIRunResponseBody(io.NopCloser(strings.NewReader(streamBody)), func(state string, usage mlai.FinishUsage) {
		seenCh <- usage
		svc.finishMLAIRunWithClient(account, client, run, state, usage)
	})
	_, err := io.ReadAll(wrapped)
	require.NoError(t, err)
	require.NoError(t, wrapped.Close())
	seenUsage := <-seenCh
	require.Equal(t, 89, seenUsage.Tokens)
	require.Equal(t, 1, seenUsage.Calls)
	payload := <-finishCh
	require.Contains(t, payload, "action")
	require.Equal(t, "finish", payload["action"])
	require.Equal(t, "completed", payload["state"])
	usage, ok := payload["usage"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, float64(89), usage["tokens"])
	require.Equal(t, float64(1), usage["calls"])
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

type mlaiRecordingUpstream struct {
	mu        sync.Mutex
	requests  []*http.Request
	bodies    [][]byte
	responses []*http.Response
}

func (u *mlaiRecordingUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	var body []byte
	if req != nil && req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		_ = req.Body.Close()
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.requests = append(u.requests, req)
	u.bodies = append(u.bodies, body)
	if len(u.responses) > 0 {
		resp := u.responses[0]
		u.responses = u.responses[1:]
		return resp, nil
	}
	return mlaiJSONResponse(http.StatusNotFound, `{}`), nil
}

func (u *mlaiRecordingUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

func (u *mlaiRecordingUpstream) snapshot() ([]*http.Request, [][]byte) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]*http.Request(nil), u.requests...), append([][]byte(nil), u.bodies...)
}

func (u *mlaiRecordingUpstream) requestCount() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.requests)
}

func TestMLAIGatewayRoundTripStartChatFinish(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, clientStream := range []bool{false, true} {
		upstream := &mlaiRecordingUpstream{responses: []*http.Response{
			mlaiJSONResponse(http.StatusOK, `{"runId":"r1","token":"mlrun_abc","expires":4102444800000,"budget":40000000,"accountTokensLeft":999,"gateway":"https://code.ml.ai/api/model/v1","model":{"id":"mlai-code","contextWindow":1048576,"responseReserve":32768,"vision":true},"caps":{"efforts":["low","high","max"],"nativeTools":true,"stream":true,"reasoningField":true,"maxTokensField":"max_completion_tokens","review":true,"notes":false,"headers":{}},"harness":"mlai"}`),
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
		waitMLAIRunReleases(t, svc)
		svc.CloseMLAIRuns()
		require.Eventually(t, func() bool { return upstream.requestCount() >= 3 }, 2*time.Second, 10*time.Millisecond)
		upstreamRequests, upstreamBodies := upstream.snapshot()

		startReq := upstreamRequests[0]
		require.Equal(t, "https://code.ml.ai/api/laptop", startReq.URL.String())
		require.Equal(t, "Bearer mlaid_device", startReq.Header.Get("Authorization"))
		require.Equal(t, mlai.ClientSurface, startReq.Header.Get("X-MLAI-Client"))
		require.Equal(t, mlai.ClientVersion, startReq.Header.Get("X-MLAI-Version"))
		require.Equal(t, mlai.ProtocolVersion, startReq.Header.Get("X-MLAI-Protocol"))
		startBody := gjson.ParseBytes(upstreamBodies[0])
		require.Equal(t, "start", startBody.Get("action").String())
		require.Equal(t, "pixis-opus", startBody.Get("run.model").String())
		require.Equal(t, "medium", startBody.Get("run.effort").String())
		require.Equal(t, "engineer", startBody.Get("run.role").String())
		require.Equal(t, "approve", startBody.Get("run.mode").String())
		require.Equal(t, float64(490), startBody.Get("run.steps").Float())
		require.Equal(t, float64(1), startBody.Get("run.engineCaps").Float())
		require.Equal(t, "Reply with the single word PONG.", startBody.Get("run.task").String())

		chatReq := upstreamRequests[1]
		require.Equal(t, "https://code.ml.ai/api/model/v1/chat/completions", chatReq.URL.String())
		require.Equal(t, "Bearer mlrun_abc", chatReq.Header.Get("Authorization"))
		require.Equal(t, "mlai-engine/1 (+https://ml.ai)", chatReq.Header.Get("User-Agent"))
		require.Empty(t, chatReq.Header.Get("Accept-Language"))
		chatBody := gjson.ParseBytes(upstreamBodies[1])
		require.Equal(t, "main", chatBody.Get("model").String())
		require.Equal(t, "low", chatBody.Get("reasoning_effort").String())
		require.True(t, chatBody.Get("stream").Bool())
		require.True(t, chatBody.Get("stream_options.include_usage").Bool())
		require.Equal(t, float64(64), chatBody.Get("max_completion_tokens").Float())
		require.False(t, chatBody.Get("max_tokens").Exists())
		require.NotContains(t, string(upstreamBodies[1]), "gpt-6.3-astra")

		finishReq := upstreamRequests[2]
		require.Equal(t, "https://code.ml.ai/api/laptop", finishReq.URL.String())
		require.Equal(t, "Bearer mlrun_abc", finishReq.Header.Get("Authorization"))
		finishBody := gjson.ParseBytes(upstreamBodies[2])
		require.Equal(t, "finish", finishBody.Get("action").String())
		require.Equal(t, "completed", finishBody.Get("state").String())
		require.Equal(t, float64(89), finishBody.Get("usage.tokens").Float())
		require.Equal(t, float64(1), finishBody.Get("usage.calls").Float())

		require.Equal(t, 59, result.Usage.InputTokens+result.Usage.OutputTokens)
	}
}

type mlaiSequenceUpstream struct {
	mu        sync.Mutex
	requests  []*http.Request
	bodies    [][]byte
	responses []*http.Response
	finishCh  chan *http.Request
}

func (u *mlaiSequenceUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	var body []byte
	if req != nil && req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		_ = req.Body.Close()
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.requests = append(u.requests, req)
	u.bodies = append(u.bodies, body)
	if strings.Contains(string(body), `"action":"finish"`) {
		if u.finishCh != nil {
			select {
			case u.finishCh <- req:
			default:
			}
		}
		return mlaiJSONResponse(http.StatusOK, `{"ok":true,"finished":true}`), nil
	}
	if len(u.responses) > 0 {
		resp := u.responses[0]
		u.responses = u.responses[1:]
		return resp, nil
	}
	return nil, errors.New("upstream transport down")
}

func (u *mlaiSequenceUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

func (u *mlaiSequenceUpstream) finishRequests() []*http.Request {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]*http.Request, 0, 1)
	for index, req := range u.requests {
		if strings.Contains(string(u.bodies[index]), `"action":"finish"`) {
			out = append(out, req)
		}
	}
	return out
}

func TestMLAIRunFinishesWhenChatTransportFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	finishCh := make(chan *http.Request, 1)
	upstream := &mlaiSequenceUpstream{
		finishCh: finishCh,
		responses: []*http.Response{
			mlaiJSONResponse(http.StatusOK, `{"runId":"r1","token":"mlrun_abc","expires":4102444800000,"budget":10,"accountTokensLeft":9,"gateway":"https://code.ml.ai/api/model/v1","model":{"id":"mlai-code"},"caps":{"efforts":["low"],"stream":true,"reasoningField":true,"headers":{}},"harness":"mlai"}`),
		},
	}
	account := &Account{
		ID:          201,
		Name:        "mlai-transport",
		Platform:    PlatformMLAI,
		Type:        AccountTypeOAuth,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 1,
		Credentials: map[string]any{"access_token": "mlaid_device"},
	}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	body := []byte(`{"model":"pixis-opus","messages":[{"role":"user","content":"hi"}],"stream":true}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	_, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body, "", "")
	require.Error(t, err)
	require.Empty(t, upstream.finishRequests())
	waitMLAIRunReleases(t, svc)
	svc.CloseMLAIRuns()
	require.Eventually(t, func() bool { return len(upstream.finishRequests()) == 1 }, 2*time.Second, 5*time.Millisecond)
	finishReq := upstream.finishRequests()[0]
	require.Equal(t, "Bearer mlrun_abc", finishReq.Header.Get("Authorization"))
}

func TestMLAIRunStopsRunWhenGatewayURLInvalid(t *testing.T) {
	finishCh := make(chan *http.Request, 1)
	upstream := &mlaiSequenceUpstream{
		finishCh: finishCh,
		responses: []*http.Response{
			mlaiJSONResponse(http.StatusOK, `{"runId":"r1","token":"mlrun_abc","gateway":"http://insecure.example/v1","caps":{"efforts":["low"],"headers":{}}}`),
		},
	}
	account := &Account{ID: 202, Name: "mlai-badgw", Platform: PlatformMLAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"access_token": "mlaid_device"}}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	defer svc.CloseMLAIRuns()
	body := []byte(`{"model":"pixis-opus","messages":[{"role":"user","content":"hi"}],"stream":true}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	_, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body, "", "")
	require.Error(t, err)
	require.Eventually(t, func() bool { return len(upstream.finishRequests()) == 1 }, 2*time.Second, 10*time.Millisecond)
}

func TestMLAIRunResponseBodyReportsStoppedWhenStreamBreaks(t *testing.T) {
	stream := "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"PO\"}}],\"model\":\"pixis\"}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"NG\"}}],\"model\":\"pixis\"}\n"
	stateCh := make(chan string, 1)
	usageCh := make(chan mlai.FinishUsage, 1)
	body := newMLAIRunResponseBody(io.NopCloser(strings.NewReader(stream)), func(s string, u mlai.FinishUsage) {
		stateCh <- s
		usageCh <- u
	})
	_, err := io.ReadAll(body)
	require.NoError(t, err)
	require.NoError(t, body.Close())
	require.Equal(t, "stopped", <-stateCh)
	require.Equal(t, 0, (<-usageCh).Tokens)
}

func TestMLAIRunResponseBodyReportsErrorOnErrorChunk(t *testing.T) {
	stream := "data: {\"error\":{\"message\":\"model unavailable\"}}\n\n"
	stateCh := make(chan string, 1)
	body := newMLAIRunResponseBody(io.NopCloser(strings.NewReader(stream)), func(s string, _ mlai.FinishUsage) {
		stateCh <- s
	})
	_, err := io.ReadAll(body)
	require.NoError(t, err)
	require.NoError(t, body.Close())
	require.Equal(t, "error", <-stateCh)
}

func TestMLAIRunResponseBodyCompletesOnFinishReason(t *testing.T) {
	stream := "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"PONG\"},\"finish_reason\":\"stop\"}],\"model\":\"pixis\"}\n\ndata: {\"choices\":[],\"usage\":{\"total_tokens\":59}}\n\ndata: [DONE]\n\n"
	stateCh := make(chan string, 1)
	body := newMLAIRunResponseBody(io.NopCloser(strings.NewReader(stream)), func(s string, _ mlai.FinishUsage) {
		stateCh <- s
	})
	_, err := io.ReadAll(body)
	require.NoError(t, err)
	require.NoError(t, body.Close())
	require.Equal(t, "completed", <-stateCh)
}

type mlaiCredentialRepo struct {
	AccountRepository
	updated map[string]any
}

func (r *mlaiCredentialRepo) UpdateCredentials(_ context.Context, _ int64, credentials map[string]any) error {
	r.updated = credentials
	return nil
}

func TestMLAIRunRenewsExpiringSessionBeforeStart(t *testing.T) {
	expiring := time.Now().Add(2 * time.Hour).UnixMilli()
	account := &Account{
		ID:          203,
		Name:        "mlai-renew",
		Platform:    PlatformMLAI,
		Type:        AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "mlaid_old", "expires_at": expiring},
	}
	var renewCalls int
	var startAuth string
	var renewAuth string
	client := mlai.NewClient(mlaiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		switch req.URL.Path {
		case "/api/clients":
			renewCalls++
			renewAuth = req.Header.Get("Authorization")
			return mlaiJSONResponse(http.StatusOK, `{"renewed":true,"token":"mlaid_fresh","expires":1799000000000}`), nil
		case "/api/laptop":
			startAuth = req.Header.Get("Authorization")
			require.Contains(t, string(raw), `"action":"start"`)
			return mlaiJSONResponse(http.StatusOK, `{"runId":"r1","token":"mlrun_abc","gateway":"https://code.ml.ai/api/model/v1","caps":{"efforts":["low"],"headers":{}}}`), nil
		default:
			return mlaiJSONResponse(http.StatusNotFound, `{}`), nil
		}
	}))
	repo := &mlaiCredentialRepo{}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), accountRepo: repo}
	run, err := svc.startMLAIRunWithClient(context.Background(), client, account, "pixis", "low", "Reply PONG")
	require.NoError(t, err)
	require.Equal(t, "mlrun_abc", run.Token)
	require.Equal(t, 1, renewCalls)
	require.Equal(t, "Bearer mlaid_old", renewAuth)
	require.Equal(t, "Bearer mlaid_fresh", startAuth)
	require.Equal(t, "mlaid_fresh", repo.updated["access_token"])
	require.Equal(t, int64(1799000000000), repo.updated["expires_at"])
	require.NotEmpty(t, repo.updated["last_refresh"])
	require.Equal(t, "mlaid_fresh", account.GetMLAIDeviceToken())
}

func TestMLAIRunSkipsRenewForFreshSession(t *testing.T) {
	account := &Account{
		ID:          204,
		Name:        "mlai-fresh",
		Platform:    PlatformMLAI,
		Type:        AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "mlaid_old", "expires_at": time.Now().Add(90 * 24 * time.Hour).UnixMilli()},
	}
	renewCalls := 0
	client := mlai.NewClient(mlaiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/clients" {
			renewCalls++
			return mlaiJSONResponse(http.StatusOK, `{"renewed":true,"token":"mlaid_fresh"}`), nil
		}
		return mlaiJSONResponse(http.StatusOK, `{"runId":"r1","token":"mlrun_abc","gateway":"https://code.ml.ai/api/model/v1","caps":{"efforts":["low"],"headers":{}}}`), nil
	}))
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
	_, err := svc.startMLAIRunWithClient(context.Background(), client, account, "pixis", "low", "Reply PONG")
	require.NoError(t, err)
	require.Equal(t, 0, renewCalls)
}

func TestMLAIRunUsesAccountFolderAndClientTitle(t *testing.T) {
	account := &Account{
		ID:          205,
		Name:        "mlai prod/eu #1",
		Platform:    PlatformMLAI,
		Type:        AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "mlaid_device"},
	}
	var startBody map[string]any
	client := mlai.NewClient(mlaiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		require.NoError(t, json.Unmarshal(raw, &startBody))
		return mlaiJSONResponse(http.StatusOK, `{"runId":"r1","token":"mlrun_abc","gateway":"https://code.ml.ai/api/model/v1","caps":{"efforts":["low"],"headers":{}}}`), nil
	}))
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
	_, err := svc.startMLAIRunWithClient(context.Background(), client, account, "pixis", "low", "fix the login bug in sub2api")
	require.NoError(t, err)
	require.Equal(t, "mlai-prod-eu--1", startBody["folder"])
	require.Equal(t, "Fix Login Bug Sub2api", startBody["title"])
	require.Equal(t, startBody["project"], startBody["folderProject"])
	require.NotEqual(t, "sub2api", startBody["folder"])
}

func TestMLAIRunCloseDoesNotBlockOnSlowFinish(t *testing.T) {
	release := make(chan struct{})
	var finishCalls atomic.Int32
	client := mlai.NewClient(mlaiRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
		<-release
		finishCalls.Add(1)
		return mlaiJSONResponse(http.StatusOK, `{"ok":true}`), nil
	}))
	stream := "data: {\"choices\":[{\"finish_reason\":\"stop\"}],\"usage\":{\"total_tokens\":59}}\n\ndata: [DONE]\n\n"
	stateCh := make(chan string, 1)
	body := newMLAIRunResponseBody(io.NopCloser(strings.NewReader(stream)), func(state string, usage mlai.FinishUsage) {
		_ = usage
		stateCh <- state
		svc := &OpenAIGatewayService{}
		account := &Account{ID: 1, Platform: PlatformMLAI}
		run := &mlai.StartResult{Token: "mlrun_abc"}
		svc.finishMLAIRunWithClient(account, client, run, state, usage)
	})
	_, err := io.ReadAll(body)
	require.NoError(t, err)
	start := time.Now()
	require.NoError(t, body.Close())
	require.Less(t, time.Since(start), 500*time.Millisecond)
	require.Equal(t, "completed", <-stateCh)
	close(release)
	require.Eventually(t, func() bool { return finishCalls.Load() == 1 }, 2*time.Second, 10*time.Millisecond)
}

type mlaiContextCredentialRepo struct {
	AccountRepository
	updated      map[string]any
	liveAtCall   bool
	callRecorded bool
}

func (r *mlaiContextCredentialRepo) UpdateCredentials(ctx context.Context, _ int64, credentials map[string]any) error {
	r.callRecorded = true
	r.liveAtCall = ctx.Err() == nil
	r.updated = credentials
	return ctx.Err()
}

func TestMLAIRunRenewSurvivesRequestContextCancel(t *testing.T) {
	expiring := time.Now().Add(2 * time.Hour).UnixMilli()
	account := &Account{
		ID:          206,
		Name:        "mlai-cancel",
		Platform:    PlatformMLAI,
		Type:        AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "mlaid_old", "expires_at": expiring},
	}
	ctx, cancel := context.WithCancel(context.Background())
	client := mlai.NewClient(mlaiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/clients":
			cancel()
			if err := req.Context().Err(); err != nil {
				return nil, err
			}
			return mlaiJSONResponse(http.StatusOK, `{"renewed":true,"token":"mlaid_fresh","expires":1799000000000}`), nil
		default:
			if err := req.Context().Err(); err != nil {
				return nil, err
			}
			return mlaiJSONResponse(http.StatusOK, `{"runId":"r1","token":"mlrun_abc","gateway":"https://code.ml.ai/api/model/v1","caps":{"efforts":["low"],"headers":{}}}`), nil
		}
	}))
	repo := &mlaiContextCredentialRepo{}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), accountRepo: repo}
	_, _ = svc.startMLAIRunWithClient(ctx, client, account, "pixis", "low", "Reply PONG")
	require.True(t, repo.callRecorded)
	require.True(t, repo.liveAtCall)
	require.Equal(t, "mlaid_fresh", repo.updated["access_token"])
}

func TestMLAIRunKeepsRequestIDAcrossStartRetries(t *testing.T) {
	account := &Account{ID: 207, Name: "mlai-retry", Platform: PlatformMLAI, Type: AccountTypeOAuth, Credentials: map[string]any{"access_token": "mlaid_device"}}
	attempts := 0
	var requestIDs []string
	client := mlai.NewClient(mlaiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		parsed := gjson.ParseBytes(raw)
		requestIDs = append(requestIDs, parsed.Get("run.requestId").String())
		attempts++
		if attempts == 1 {
			return mlaiJSONResponse(http.StatusServiceUnavailable, `{"error":"upstream busy","code":"start_unavailable","retryKey":"retry-1"}`), nil
		}
		return mlaiJSONResponse(http.StatusOK, `{"runId":"r1","token":"mlrun_abc","gateway":"https://code.ml.ai/api/model/v1","caps":{"efforts":["low"],"headers":{}}}`), nil
	}))
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
	run, err := svc.startMLAIRunWithClient(context.Background(), client, account, "pixis", "low", "Reply PONG")
	require.NoError(t, err)
	require.NotNil(t, run)
	require.Len(t, requestIDs, 2)
	require.NotEmpty(t, requestIDs[0])
	require.Equal(t, requestIDs[0], requestIDs[1])
}

func TestMLAITaskTruncationKeepsRuneBoundary(t *testing.T) {
	multiByte := strings.Repeat("好", 2000)
	task := mlaiTaskFromBody([]byte(`{"messages":[{"role":"user","content":` + jsonQuote(multiByte) + `}]}`))
	require.LessOrEqual(t, len(task), mlaiTaskMaxBytes)
	require.True(t, utf8.ValidString(task))
	_, err := json.Marshal(task)
	require.NoError(t, err)
}

func jsonQuote(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return `""`
	}
	return string(encoded)
}

func TestMLAIRunResponseBodyReleasesLeaseBeforeCloseReturns(t *testing.T) {
	blocker := make(chan struct{})
	defer close(blocker)
	released := false
	body := newMLAIRunResponseBody(io.NopCloser(strings.NewReader("data: [DONE]\n\n")), func(string, mlai.FinishUsage) {
		<-blocker
	}).withRelease(func(string, mlai.FinishUsage) {
		released = true
	})
	_, err := io.ReadAll(body)
	require.NoError(t, err)
	require.NoError(t, body.Close())
	require.True(t, released)
}

func TestMLAIRunResponseBodyReportsCompletedForBufferedJSON(t *testing.T) {
	payload := `{"id":"chatcmpl-1","choices":[{"index":0,"message":{"role":"assistant","content":"PONG"},"finish_reason":"stop"}],"usage":{"prompt_tokens":44,"completion_tokens":15,"total_tokens":59}}`
	stateCh := make(chan string, 1)
	usageCh := make(chan mlai.FinishUsage, 1)
	body := newMLAIRunResponseBody(io.NopCloser(strings.NewReader(payload)), func(state string, usage mlai.FinishUsage) {
		stateCh <- state
		usageCh <- usage
	})
	_, err := io.ReadAll(body)
	require.NoError(t, err)
	require.NoError(t, body.Close())
	usage := <-usageCh
	require.Equal(t, "completed", <-stateCh)
	require.Equal(t, 89, usage.Tokens)
	require.Equal(t, 1, usage.Calls)
}

func TestMLAIRunResponseBodySendsFinishOnceAcrossRepeatedClose(t *testing.T) {
	closeCalls := 0
	var mu sync.Mutex
	body := newMLAIRunResponseBody(io.NopCloser(strings.NewReader("data: [DONE]\n\n")), func(string, mlai.FinishUsage) {
		mu.Lock()
		closeCalls++
		mu.Unlock()
	})
	require.NoError(t, body.Close())
	require.NoError(t, body.Close())
	require.NoError(t, body.Close())
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return closeCalls == 1
	}, 2*time.Second, 5*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 1, closeCalls)
}

type mlaiFailingClose struct {
	io.Reader
}

func (r mlaiFailingClose) Close() error {
	return errors.New("close failed")
}

func TestMLAIRunResponseBodyStillFinishesWhenSourceCloseFails(t *testing.T) {
	state := make(chan string, 1)
	body := newMLAIRunResponseBody(mlaiFailingClose{Reader: strings.NewReader("data: {\"error\":{\"message\":\"boom\"}}\n\n")}, func(s string, _ mlai.FinishUsage) {
		state <- s
	})
	_, _ = io.ReadAll(body)
	err := body.Close()
	require.Error(t, err)
	require.Equal(t, "error", <-state)
}

func TestMLAIPassiveUsageReadsBillingSnapshot(t *testing.T) {
	account := &Account{
		ID:       81,
		Platform: PlatformMLAI,
		Type:     AccountTypeOAuth,
		Status:   StatusActive,
		Extra: map[string]any{
			mlaiUsageSampledAtKey: "2026-12-23T16:52:52Z",
			mlaiUsageBillingKey:   `{"plan":"infinite","status":"trialing","trial":{"active":true},"runs":2,"periodStart":"2026-12-23T14:38:05+00:00","periodEnd":"2026-12-30T14:38:05+00:00","dailyLimits":{"run_start":300,"workspace_create":40},"credits":{"used":0,"bank":25}}`,
		},
	}
	svc := &AccountUsageService{
		accountRepo:  &metaAccountRepoStub{account: account},
		usageLogRepo: &usageBatchLogRepoStub{},
		cache:        NewUsageCache(),
	}
	usage, err := svc.getPassiveUsageForAccount(context.Background(), account)
	require.NoError(t, err)
	require.Equal(t, "passive", usage.Source)
	require.NotNil(t, usage.MLAIPlan)
	require.Equal(t, 2, usage.MLAIPlan.Runs)
	require.Equal(t, 300, usage.MLAIPlan.DailyRunLimit)
	require.Equal(t, int64(25), usage.MLAIPlan.CreditsBank)
}

func TestMLAIRecordRunBudgetKeepsBillingSampleTime(t *testing.T) {
	account := &Account{
		Platform: PlatformMLAI,
		Extra: map[string]any{
			mlaiUsageSampledAtKey: "2026-12-26T02:59:26Z",
		},
	}
	svc := &OpenAIGatewayService{}
	svc.recordMLAIRunBudget(account, &mlai.StartResult{Budget: 40000000, AccountTokensLeft: 9})
	require.Equal(t, "2026-12-26T02:59:26Z", account.Extra[mlaiUsageSampledAtKey])
	require.EqualValues(t, 40000000, account.Extra[mlaiUsageRunBudgetKey])
	require.EqualValues(t, 9, account.Extra[mlaiUsageTokensLeftKey])
}

func TestMLAIProbeBillingFailureDoesNotAdvanceSampleTime(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/clients":
			_, _ = w.Write([]byte(`{"defaultModel":"pixis-opus","models":[{"id":"pixis-opus","available":true,"efforts":["low","high"],"creditLabel":"credits"}]}`))
		case "/api/billing":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"billing down"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	account := &Account{
		Platform: PlatformMLAI,
		Type:     AccountTypeOAuth,
		Credentials: map[string]any{
			"access_token": "mlaid_device",
			"base_url":     server.URL,
		},
		Extra: map[string]any{
			mlaiUsageSampledAtKey: "2026-12-26T02:59:26Z",
			mlaiUsageBillingKey:   `{"plan":"infinite","status":"trialing","runs":638,"dailyLimits":{"run_start":300}}`,
		},
	}
	svc := &AccountUsageService{}
	usage, err := svc.getMLAIUsage(context.Background(), account, true)
	require.NoError(t, err)
	require.NotNil(t, usage)
	require.Equal(t, "passive", usage.Source)
	require.NotEmpty(t, usage.Error)
	require.Equal(t, "2026-12-26T02:59:26Z", account.Extra[mlaiUsageSampledAtKey])
	require.Equal(t, "pixis-opus", account.Extra[mlaiUsageDefaultKey])
	require.NotNil(t, usage.MLAIPlan)
	require.Equal(t, 638, usage.MLAIPlan.Runs)
	require.Equal(t, "2026-12-26T02:59:26Z", usage.MLAIPlan.SampledAt)
}

func TestMLAIProbeBillingSuccessAdvancesSampleTime(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/clients":
			_, _ = w.Write([]byte(`{"defaultModel":"pixis-opus","models":[{"id":"pixis-opus","available":true,"efforts":["low","high"]}]}`))
		case "/api/billing":
			_, _ = w.Write([]byte(`{"plan":"infinite","status":"trialing","runs":692,"periodStart":"2026-12-23T14:38:05+00:00","periodEnd":"2026-12-30T14:38:05+00:00","dailyLimits":{"run_start":300},"credits":{"used":1814,"bank":25}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	account := &Account{
		Platform: PlatformMLAI,
		Type:     AccountTypeOAuth,
		Credentials: map[string]any{
			"access_token": "mlaid_device",
			"base_url":     server.URL,
		},
		Extra: map[string]any{
			mlaiUsageSampledAtKey: "2026-12-26T02:59:26Z",
			mlaiUsageBillingKey:   `{"plan":"infinite","status":"trialing","runs":638,"dailyLimits":{"run_start":300}}`,
		},
	}
	svc := &AccountUsageService{}
	usage, err := svc.getMLAIUsage(context.Background(), account, true)
	require.NoError(t, err)
	require.NotNil(t, usage)
	require.Equal(t, "active", usage.Source)
	require.Empty(t, usage.Error)
	require.NotEqual(t, "2026-12-26T02:59:26Z", account.Extra[mlaiUsageSampledAtKey])
	require.NotNil(t, usage.MLAIPlan)
	require.Equal(t, 692, usage.MLAIPlan.Runs)
	require.Equal(t, 300, usage.MLAIPlan.DailyRunLimit)
}
