//go:build unit

package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/mlai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type mlaiPoolFinish struct {
	token  string
	state  string
	tokens float64
	calls  float64
}

type mlaiPoolUpstream struct {
	mu         sync.Mutex
	starts     int
	chats      int
	finishes   []mlaiPoolFinish
	chatTokens []string
	expiresAt  int64
	chatFunc   func(call int) *http.Response
	startGate  chan struct{}
}

func newMLAIPoolUpstream() *mlaiPoolUpstream {
	return &mlaiPoolUpstream{}
}

func (u *mlaiPoolUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	var raw []byte
	if req != nil && req.Body != nil {
		raw, _ = io.ReadAll(req.Body)
		_ = req.Body.Close()
		req.Body = io.NopCloser(bytes.NewReader(raw))
	}
	parsed := gjson.ParseBytes(raw)
	u.mu.Lock()
	defer u.mu.Unlock()
	switch parsed.Get("action").String() {
	case "start":
		if u.startGate != nil {
			gate := u.startGate
			u.mu.Unlock()
			<-gate
			u.mu.Lock()
		}
		u.starts++
		token := fmt.Sprintf("mlrun_%d", u.starts)
		expires := u.expiresAt
		if expires == 0 {
			expires = time.Now().Add(12 * time.Hour).UnixMilli()
		}
		payload := fmt.Sprintf(`{"runId":"r%d","token":%q,"expires":%d,"budget":40000000,"accountTokensLeft":1000,"gateway":"https://code.ml.ai/api/model/v1","model":{"id":"mlai-code"},"caps":{"efforts":["low","high","max"],"stream":true,"reasoningField":true,"maxTokensField":"max_completion_tokens","headers":{}},"harness":"mlai"}`, u.starts, token, expires)
		return mlaiJSONResponse(http.StatusOK, payload), nil
	case "finish":
		u.finishes = append(u.finishes, mlaiPoolFinish{
			token:  strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer "),
			state:  parsed.Get("state").String(),
			tokens: parsed.Get("usage.tokens").Float(),
			calls:  parsed.Get("usage.calls").Float(),
		})
		return mlaiJSONResponse(http.StatusOK, `{"ok":true,"finished":true}`), nil
	default:
		u.chats++
		u.chatTokens = append(u.chatTokens, strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer "))
		call := u.chats
		if u.chatFunc != nil {
			if resp := u.chatFunc(call); resp != nil {
				return resp, nil
			}
		}
		return mlaiPoolSSEStream(59), nil
	}
}

func (u *mlaiPoolUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

func (u *mlaiPoolUpstream) counts() (int, int, []mlaiPoolFinish) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.starts, u.chats, append([]mlaiPoolFinish(nil), u.finishes...)
}

func (u *mlaiPoolUpstream) chatsSnapshot() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.chatTokens...)
}

func mlaiPoolSSEStream(total int) *http.Response {
	prompt := total - 1
	if prompt < 0 {
		prompt = 0
	}
	body := fmt.Sprintf("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"PONG\"},\"finish_reason\":\"stop\"}],\"model\":\"pixis\"}\n\ndata: {\"choices\":[],\"model\":\"pixis\",\"usage\":{\"prompt_tokens\":%d,\"completion_tokens\":1,\"total_tokens\":%d}}\n\ndata: [DONE]\n\n", prompt, total)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func mlaiPoolAccount(id int64, name string) *Account {
	return &Account{
		ID:          id,
		Name:        name,
		Platform:    PlatformMLAI,
		Type:        AccountTypeOAuth,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 4,
		Credentials: map[string]any{"access_token": "mlaid_device"},
	}
}

func mlaiPoolContext(t *testing.T, sessionID, model, userText string) (*gin.Context, *httptest.ResponseRecorder, []byte) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	body := []byte(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":%q}],"stream":true}`, model, userText))
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if sessionID != "" {
		c.Request.Header.Set("session_id", sessionID)
	}
	return c, rec, body
}

func mlaiPoolForward(t *testing.T, svc *OpenAIGatewayService, account *Account, sessionID, model, userText string) {
	t.Helper()
	c, _, body := mlaiPoolContext(t, sessionID, model, userText)
	result, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body, "", "")
	require.NoError(t, err)
	require.NotNil(t, result)
}

func waitMLAIRunReleases(t *testing.T, svc *OpenAIGatewayService) {
	t.Helper()
	pool := svc.mlaiRunPoolInstance()
	require.Eventually(t, func() bool {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		for _, list := range pool.entries {
			for _, entry := range list {
				if entry.inflight > 0 {
					return false
				}
			}
		}
		return true
	}, 2*time.Second, 5*time.Millisecond)
}

func waitMLAIRunFinishes(t *testing.T, upstream *mlaiPoolUpstream, want int) []mlaiPoolFinish {
	t.Helper()
	require.Eventually(t, func() bool {
		_, _, finishes := upstream.counts()
		return len(finishes) >= want
	}, 2*time.Second, 5*time.Millisecond)
	_, _, finishes := upstream.counts()
	return finishes
}

func TestMLAIRunPoolReusesOneRunAcrossRequests(t *testing.T) {
	upstream := newMLAIPoolUpstream()
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	account := mlaiPoolAccount(301, "mlai-pool")
	for i := 0; i < 5; i++ {
		mlaiPoolForward(t, svc, account, "sess-reuse", "pixis-opus", "Reply with the single word PONG.")
	}
	waitMLAIRunReleases(t, svc)
	starts, chats, finishes := upstream.counts()
	require.Equal(t, 1, starts)
	require.Equal(t, 5, chats)
	require.Empty(t, finishes)
	svc.CloseMLAIRuns()
	finishes = waitMLAIRunFinishes(t, upstream, 1)
	require.Len(t, finishes, 1)
	require.Equal(t, "mlrun_1", finishes[0].token)
	require.Equal(t, "completed", finishes[0].state)
	require.Equal(t, 5, int(finishes[0].calls))
	require.Equal(t, 5*61, int(finishes[0].tokens))
}

func TestMLAIRunPoolSharesRunAcrossSessionsAndIsolatesAccountAndModel(t *testing.T) {
	upstream := newMLAIPoolUpstream()
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	acctA := mlaiPoolAccount(302, "mlai-a")
	acctB := mlaiPoolAccount(303, "mlai-b")
	mlaiPoolForward(t, svc, acctA, "sess-a", "pixis-opus", "hello")
	mlaiPoolForward(t, svc, acctA, "sess-a", "pixis-opus", "hello")
	mlaiPoolForward(t, svc, acctA, "sess-b", "pixis-opus", "hello")
	mlaiPoolForward(t, svc, acctA, "sess-a", "pixis", "hello")
	mlaiPoolForward(t, svc, acctB, "sess-a", "pixis-opus", "hello")
	mlaiPoolForward(t, svc, acctA, "sess-b", "pixis-opus", "hello")
	waitMLAIRunReleases(t, svc)
	starts, chats, _ := upstream.counts()
	require.Equal(t, 3, starts)
	require.Equal(t, 6, chats)
	svc.CloseMLAIRuns()
	finishes := waitMLAIRunFinishes(t, upstream, 3)
	require.Len(t, finishes, 3)
	byToken := map[string]mlaiPoolFinish{}
	for _, finish := range finishes {
		byToken[finish.token] = finish
	}
	require.Equal(t, 4, int(byToken["mlrun_1"].calls))
	require.Equal(t, 1, int(byToken["mlrun_2"].calls))
	require.Equal(t, 1, int(byToken["mlrun_3"].calls))
}

func TestMLAIRunPoolCapsInflightPerRun(t *testing.T) {
	upstream := newMLAIPoolUpstream()
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	account := mlaiPoolAccount(304, "mlai-inflight")
	c, _, body := mlaiPoolContext(t, "sess-inflight", "pixis-opus", "hello")
	leases := make([]*mlaiRunLease, 0, 5)
	for i := 0; i < 4; i++ {
		lease, err := svc.acquireMLAIRun(context.Background(), c, account, body)
		require.NoError(t, err)
		require.Equal(t, "mlrun_1", lease.entry.run.Token)
		leases = append(leases, lease)
	}
	extra, err := svc.acquireMLAIRun(context.Background(), c, account, body)
	require.NoError(t, err)
	require.Equal(t, "mlrun_2", extra.entry.run.Token)
	starts, _, _ := upstream.counts()
	require.Equal(t, 2, starts)
	for _, lease := range leases {
		svc.releaseMLAIRun(lease, "completed", mlai.FinishUsage{Tokens: 10, Calls: 1})
	}
	svc.releaseMLAIRun(extra, "completed", mlai.FinishUsage{Tokens: 5, Calls: 1})
	svc.CloseMLAIRuns()
	finishes := waitMLAIRunFinishes(t, upstream, 2)
	byToken := map[string]mlaiPoolFinish{}
	for _, finish := range finishes {
		byToken[finish.token] = finish
	}
	require.Equal(t, 4, int(byToken["mlrun_1"].calls))
	require.Equal(t, 40, int(byToken["mlrun_1"].tokens))
	require.Equal(t, 1, int(byToken["mlrun_2"].calls))
	require.Equal(t, 5, int(byToken["mlrun_2"].tokens))
}

func TestMLAIRunPoolRetiresRunInsideExpiryMargin(t *testing.T) {
	base := time.Now()
	upstream := newMLAIPoolUpstream()
	upstream.expiresAt = base.Add(12 * time.Hour).UnixMilli()
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	pool := svc.mlaiRunPoolInstance()
	current := base
	pool.now = func() time.Time { return current }
	account := mlaiPoolAccount(305, "mlai-expiry")
	c, _, body := mlaiPoolContext(t, "sess-expiry", "pixis-opus", "hello")
	first, err := svc.acquireMLAIRun(context.Background(), c, account, body)
	require.NoError(t, err)
	svc.releaseMLAIRun(first, "completed", mlai.FinishUsage{Tokens: 1, Calls: 1})
	current = base.Add(11*time.Hour + 50*time.Minute)
	second, err := svc.acquireMLAIRun(context.Background(), c, account, body)
	require.NoError(t, err)
	require.NotEqual(t, first.entry.run.Token, second.entry.run.Token)
	starts, _, _ := upstream.counts()
	require.Equal(t, 2, starts)
	svc.releaseMLAIRun(second, "completed", mlai.FinishUsage{Tokens: 1, Calls: 1})
	svc.CloseMLAIRuns()
	finishes := waitMLAIRunFinishes(t, upstream, 2)
	require.Len(t, finishes, 2)
}

func TestMLAIRunPoolRetiresIdleRunBeforeReuse(t *testing.T) {
	base := time.Now()
	upstream := newMLAIPoolUpstream()
	upstream.expiresAt = base.Add(12 * time.Hour).UnixMilli()
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	pool := svc.mlaiRunPoolInstance()
	current := base
	pool.now = func() time.Time { return current }
	account := mlaiPoolAccount(306, "mlai-idle")
	c, _, body := mlaiPoolContext(t, "sess-idle", "pixis-opus", "hello")
	first, err := svc.acquireMLAIRun(context.Background(), c, account, body)
	require.NoError(t, err)
	svc.releaseMLAIRun(first, "completed", mlai.FinishUsage{Tokens: 1, Calls: 1})
	current = base.Add(31 * time.Minute)
	second, err := svc.acquireMLAIRun(context.Background(), c, account, body)
	require.NoError(t, err)
	require.NotEqual(t, first.entry.run.Token, second.entry.run.Token)
	starts, _, _ := upstream.counts()
	require.Equal(t, 2, starts)
	svc.releaseMLAIRun(second, "completed", mlai.FinishUsage{Tokens: 1, Calls: 1})
	svc.CloseMLAIRuns()
	finishes := waitMLAIRunFinishes(t, upstream, 2)
	require.Len(t, finishes, 2)
}

func TestMLAIRunPoolRetiresBudgetFullRun(t *testing.T) {
	upstream := newMLAIPoolUpstream()
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	account := mlaiPoolAccount(307, "mlai-budget")
	c, _, body := mlaiPoolContext(t, "sess-budget", "pixis-opus", "hello")
	first, err := svc.acquireMLAIRun(context.Background(), c, account, body)
	require.NoError(t, err)
	svc.releaseMLAIRun(first, "completed", mlai.FinishUsage{Tokens: mlaiRunTokenBudgetCap, Calls: 1})
	second, err := svc.acquireMLAIRun(context.Background(), c, account, body)
	require.NoError(t, err)
	require.NotEqual(t, first.entry.run.Token, second.entry.run.Token)
	starts, _, _ := upstream.counts()
	require.Equal(t, 2, starts)
	svc.releaseMLAIRun(second, "completed", mlai.FinishUsage{Tokens: 1, Calls: 1})
	svc.CloseMLAIRuns()
	finishes := waitMLAIRunFinishes(t, upstream, 2)
	byToken := map[string]mlaiPoolFinish{}
	for _, finish := range finishes {
		byToken[finish.token] = finish
	}
	require.Equal(t, int(mlaiRunTokenBudgetCap), int(byToken["mlrun_1"].tokens))
	require.Equal(t, 1, int(byToken["mlrun_1"].calls))
	require.Equal(t, "limited", byToken["mlrun_1"].state)
}

func TestMLAIRunPoolRetriesRejectedRunOnce(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{name: "conflict", status: http.StatusConflict, body: `{"error":"run finished","code":"run_finished"}`},
		{name: "unauthorized token invalid", status: http.StatusUnauthorized, body: `{"error":{"code":"run_token_invalid","message":"run token expired"}}`},
		{name: "forbidden token invalid", status: http.StatusForbidden, body: `{"code":"run_token_invalid"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newMLAIPoolUpstream()
			upstream.chatFunc = func(call int) *http.Response {
				if call == 1 {
					return mlaiJSONResponse(tc.status, tc.body)
				}
				return mlaiPoolSSEStream(59)
			}
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
			account := mlaiPoolAccount(308, "mlai-retry")
			c, rec, body := mlaiPoolContext(t, "sess-retry", "pixis-opus", "hello")
			result, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body, "", "")
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Contains(t, rec.Body.String(), "PONG")
			require.NotContains(t, rec.Body.String(), "run_finished")
			require.NotContains(t, rec.Body.String(), "run_token_invalid")
			waitMLAIRunReleases(t, svc)
			starts, chats, _ := upstream.counts()
			require.Equal(t, 2, starts)
			require.Equal(t, 2, chats)
			require.Equal(t, []string{"mlrun_1", "mlrun_2"}, upstream.chatsSnapshot())
			oldFinishes := waitMLAIRunFinishes(t, upstream, 1)
			require.Equal(t, "mlrun_1", oldFinishes[0].token)
			require.Equal(t, "error", oldFinishes[0].state)
			svc.CloseMLAIRuns()
			finishes := waitMLAIRunFinishes(t, upstream, 2)
			byToken := map[string]mlaiPoolFinish{}
			for _, finish := range finishes {
				byToken[finish.token] = finish
			}
			require.Equal(t, "completed", byToken["mlrun_2"].state)
			require.Equal(t, 1, int(byToken["mlrun_2"].calls))
			require.Equal(t, 61, int(byToken["mlrun_2"].tokens))
		})
	}
}

func TestMLAIRunPoolRetriesRunLimitOnce(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{name: "budget exhausted", status: http.StatusBadRequest, body: `{"error":{"type":"budget_exceeded","message":"run budget exhausted"}}`},
		{name: "step limit", status: http.StatusBadRequest, body: `{"error":{"code":"step_limit","message":"step limit reached"}}`},
		{name: "limit reached", status: http.StatusBadRequest, body: `{"code":"limit_reached"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newMLAIPoolUpstream()
			upstream.chatFunc = func(call int) *http.Response {
				if call == 1 {
					return mlaiJSONResponse(tc.status, tc.body)
				}
				return mlaiPoolSSEStream(59)
			}
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
			account := mlaiPoolAccount(316, "mlai-limit-retry")
			c, rec, body := mlaiPoolContext(t, "sess-limit-retry", "pixis-opus", "hello")
			result, err := svc.ForwardAsChatCompletions(context.Background(), c, account, body, "", "")
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Contains(t, rec.Body.String(), "PONG")
			waitMLAIRunReleases(t, svc)
			starts, chats, _ := upstream.counts()
			require.Equal(t, 2, starts)
			require.Equal(t, 2, chats)
			require.Equal(t, []string{"mlrun_1", "mlrun_2"}, upstream.chatsSnapshot())
			oldFinishes := waitMLAIRunFinishes(t, upstream, 1)
			require.Equal(t, "mlrun_1", oldFinishes[0].token)
			require.Equal(t, "limited", oldFinishes[0].state)
			svc.CloseMLAIRuns()
			finishes := waitMLAIRunFinishes(t, upstream, 2)
			byToken := map[string]mlaiPoolFinish{}
			for _, finish := range finishes {
				byToken[finish.token] = finish
			}
			require.Equal(t, "completed", byToken["mlrun_2"].state)
			require.Equal(t, 1, int(byToken["mlrun_2"].calls))
			require.Equal(t, 61, int(byToken["mlrun_2"].tokens))
		})
	}
}

func TestMLAIRunPoolOnlyRetriesOnceOnRejection(t *testing.T) {
	upstream := newMLAIPoolUpstream()
	upstream.chatFunc = func(int) *http.Response {
		return mlaiJSONResponse(http.StatusConflict, `{"error":"run finished","code":"run_finished"}`)
	}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	account := mlaiPoolAccount(309, "mlai-retry-once")
	c, _, body := mlaiPoolContext(t, "sess-retry-once", "pixis-opus", "hello")
	resp, err := svc.sendCCUpstreamRequest(context.Background(), c, account, "https://unused.invalid", body, true, "", "", "")
	require.NoError(t, err)
	require.NotNil(t, resp)
	raw, readErr := io.ReadAll(resp.Body)
	require.NoError(t, readErr)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusConflict, resp.StatusCode)
	require.Contains(t, string(raw), "run_finished")
	starts, chats, _ := upstream.counts()
	require.Equal(t, 2, starts)
	require.Equal(t, 2, chats)
	waitMLAIRunReleases(t, svc)
	svc.CloseMLAIRuns()
	waitMLAIRunFinishes(t, upstream, 2)
}

func TestMLAIRunPoolDoesNotRetryOtherUpstreamErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{name: "unauthorized sign in", status: http.StatusUnauthorized, body: `{"error":{"code":"sign_in_required"}}`},
		{name: "bad request", status: http.StatusBadRequest, body: `{"error":"bad request"}`},
		{name: "server error token code", status: http.StatusInternalServerError, body: `{"code":"run_token_invalid"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newMLAIPoolUpstream()
			upstream.chatFunc = func(int) *http.Response {
				return mlaiJSONResponse(tc.status, tc.body)
			}
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
			account := mlaiPoolAccount(310, "mlai-no-retry")
			c, _, body := mlaiPoolContext(t, "sess-no-retry", "pixis-opus", "hello")
			resp, err := svc.sendCCUpstreamRequest(context.Background(), c, account, "https://unused.invalid", body, true, "", "", "")
			require.NoError(t, err)
			require.NotNil(t, resp)
			raw, readErr := io.ReadAll(resp.Body)
			require.NoError(t, readErr)
			_ = resp.Body.Close()
			require.Equal(t, tc.status, resp.StatusCode)
			require.Equal(t, tc.body, string(raw))
			starts, chats, _ := upstream.counts()
			require.Equal(t, 1, starts)
			require.Equal(t, 1, chats)
			waitMLAIRunReleases(t, svc)
			svc.CloseMLAIRuns()
			finishes := waitMLAIRunFinishes(t, upstream, 1)
			require.Equal(t, "error", finishes[0].state)
		})
	}
}

func TestMLAIRunLeaseReleasesOnResponseClose(t *testing.T) {
	upstream := newMLAIPoolUpstream()
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	account := mlaiPoolAccount(314, "mlai-close")
	c, _, body := mlaiPoolContext(t, "sess-close", "pixis-opus", "hello")
	lease, err := svc.acquireMLAIRun(context.Background(), c, account, body)
	require.NoError(t, err)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader("data: {\"choices\":[{\"finish_reason\":\"stop\"}],\"usage\":{\"total_tokens\":59}}\n\ndata: [DONE]\n\n")),
	}
	svc.applyMLAIRunLeaseResponse(lease, resp)
	_, err = io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	pool := svc.mlaiRunPoolInstance()
	pool.mu.Lock()
	inflight := lease.entry.inflight
	pool.mu.Unlock()
	require.Zero(t, inflight)
	svc.CloseMLAIRuns()
}

func TestMLAIRunPoolReusesRunAfterUpstreamError(t *testing.T) {
	upstream := newMLAIPoolUpstream()
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	account := mlaiPoolAccount(313, "mlai-errored")
	c, _, body := mlaiPoolContext(t, "sess-errored", "pixis-opus", "hello")
	first, err := svc.acquireMLAIRun(context.Background(), c, account, body)
	require.NoError(t, err)
	require.Equal(t, "mlrun_1", first.entry.run.Token)
	svc.releaseMLAIRun(first, "error", mlai.FinishUsage{})
	second, err := svc.acquireMLAIRun(context.Background(), c, account, body)
	require.NoError(t, err)
	require.Equal(t, "mlrun_1", second.entry.run.Token)
	starts, _, finishes := upstream.counts()
	require.Equal(t, 1, starts)
	require.Empty(t, finishes)
	svc.releaseMLAIRun(second, "completed", mlai.FinishUsage{Tokens: 13, Calls: 1})
	svc.CloseMLAIRuns()
	all := waitMLAIRunFinishes(t, upstream, 1)
	require.Len(t, all, 1)
	require.Equal(t, "mlrun_1", all[0].token)
}

func TestMLAIRunStartContextSurvivesClientCancel(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	cancelParent()
	startCtx, cancelStart := mlaiRunStartContext(parent)
	defer cancelStart()
	require.NoError(t, startCtx.Err())
	deadline, ok := startCtx.Deadline()
	require.True(t, ok)
	require.WithinDuration(t, time.Now().Add(mlaiRunStartTimeout), deadline, 5*time.Second)
}

func TestMLAIRunPoolWaitingRequesterSurvivesStarterCancel(t *testing.T) {
	upstream := newMLAIPoolUpstream()
	gate := make(chan struct{})
	upstream.startGate = gate
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	account := mlaiPoolAccount(314, "mlai-waiting")
	c, _, body := mlaiPoolContext(t, "sess-waiting", "pixis-opus", "hello")

	firstCtx, cancelFirst := context.WithCancel(context.Background())
	firstResult := make(chan *mlaiRunLease, 1)
	firstErr := make(chan error, 1)
	go func() {
		lease, err := svc.acquireMLAIRun(firstCtx, c, account, body)
		if err != nil {
			firstErr <- err
			return
		}
		firstResult <- lease
	}()
	require.Eventually(t, func() bool {
		pool := svc.mlaiRunPoolInstance()
		pool.mu.Lock()
		defer pool.mu.Unlock()
		return len(pool.starting) == 1
	}, 2*time.Second, 5*time.Millisecond)

	secondResult := make(chan *mlaiRunLease, 1)
	secondErr := make(chan error, 1)
	go func() {
		lease, err := svc.acquireMLAIRun(context.Background(), c, account, body)
		if err != nil {
			secondErr <- err
			return
		}
		secondResult <- lease
	}()
	require.Eventually(t, func() bool {
		pool := svc.mlaiRunPoolInstance()
		pool.mu.Lock()
		defer pool.mu.Unlock()
		return len(pool.entries) == 0
	}, 100*time.Millisecond, 5*time.Millisecond)
	cancelFirst()
	close(gate)

	select {
	case err := <-secondErr:
		t.Fatalf("waiting requester failed: %v", err)
	case lease := <-secondResult:
		require.Equal(t, "mlrun_1", lease.entry.run.Token)
		svc.releaseMLAIRun(lease, "completed", mlai.FinishUsage{Tokens: 5, Calls: 1})
	case <-time.After(3 * time.Second):
		t.Fatal("waiting requester did not get the run")
	}
	select {
	case err := <-firstErr:
		t.Fatalf("starter failed: %v", err)
	case firstLease := <-firstResult:
		require.Equal(t, "mlrun_1", firstLease.entry.run.Token)
		svc.releaseMLAIRun(firstLease, "completed", mlai.FinishUsage{})
	case <-time.After(3 * time.Second):
		t.Fatal("starter did not get the run after client cancel")
	}
	starts, _, _ := upstream.counts()
	require.Equal(t, 1, starts)
	svc.CloseMLAIRuns()
	finishes := waitMLAIRunFinishes(t, upstream, 1)
	require.Equal(t, "completed", finishes[0].state)
	require.Equal(t, 1, int(finishes[0].calls))
}

func TestMLAIRunPoolFinishStateReflectsOutcome(t *testing.T) {
	upstream := newMLAIPoolUpstream()
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	account := mlaiPoolAccount(312, "mlai-state")
	c, _, body := mlaiPoolContext(t, "sess-state", "pixis-opus", "hello")
	lease, err := svc.acquireMLAIRun(context.Background(), c, account, body)
	require.NoError(t, err)
	svc.releaseMLAIRun(lease, "stopped", mlai.FinishUsage{Tokens: 7, Calls: 1})
	svc.CloseMLAIRuns()
	finishes := waitMLAIRunFinishes(t, upstream, 1)
	require.Equal(t, "completed", finishes[0].state)
	require.Equal(t, 7, int(finishes[0].tokens))

	upstreamStopped := newMLAIPoolUpstream()
	svcStopped := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstreamStopped}
	cStopped, _, bodyStopped := mlaiPoolContext(t, "sess-stopped", "pixis-opus", "hello")
	stopped, err := svcStopped.acquireMLAIRun(context.Background(), cStopped, account, bodyStopped)
	require.NoError(t, err)
	svcStopped.releaseMLAIRun(stopped, "stopped", mlai.FinishUsage{})
	svcStopped.CloseMLAIRuns()
	finishesStopped := waitMLAIRunFinishes(t, upstreamStopped, 1)
	require.Equal(t, "stopped", finishesStopped[0].state)

	upstream2 := newMLAIPoolUpstream()
	svc2 := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream2}
	c2, _, body2 := mlaiPoolContext(t, "sess-interrupt", "pixis-opus", "hello")
	live, err := svc2.acquireMLAIRun(context.Background(), c2, account, body2)
	require.NoError(t, err)
	svc2.CloseMLAIRuns()
	finishes2 := waitMLAIRunFinishes(t, upstream2, 1)
	require.Equal(t, "interrupted", finishes2[0].state)
	svc2.releaseMLAIRun(live, "completed", mlai.FinishUsage{Tokens: 99, Calls: 1})
	_, _, after := upstream2.counts()
	require.Len(t, after, 1)
}

func TestMLAIRunWeightedTokens(t *testing.T) {
	cases := []struct {
		name  string
		usage string
		want  int
	}{
		{name: "prompt and completion", usage: `{"prompt_tokens":44,"completion_tokens":15,"total_tokens":59}`, want: 89},
		{name: "cached prompt", usage: `{"prompt_tokens":24,"completion_tokens":10,"prompt_tokens_details":{"cached_tokens":20},"total_tokens":34}`, want: 38},
		{name: "flat cached key", usage: `{"prompt_tokens":10,"completion_tokens":0,"cached_tokens":5}`, want: 6},
		{name: "total only", usage: `{"total_tokens":59}`, want: 59},
		{name: "empty", usage: `{}`, want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, mlaiWeightedTokens(gjson.Parse(tc.usage)))
		})
	}
}

func TestMLAIRunRejectedKeepsErrorBody(t *testing.T) {
	svc := &OpenAIGatewayService{}
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{status: http.StatusConflict, body: `{"error":"run finished"}`, want: mlaiRunRejectedError},
		{status: http.StatusUnauthorized, body: `{"code":"run_token_invalid"}`, want: mlaiRunRejectedError},
		{status: http.StatusForbidden, body: `{"error":{"code":"run_token_invalid"}}`, want: mlaiRunRejectedError},
		{status: http.StatusBadRequest, body: `{"error":{"type":"budget_exceeded"}}`, want: mlaiRunRejectedLimit},
		{status: http.StatusBadRequest, body: `{"error":{"code":"step_limit"}}`, want: mlaiRunRejectedLimit},
		{status: http.StatusBadRequest, body: `{"code":"limit_reached"}`, want: mlaiRunRejectedLimit},
		{status: http.StatusUnauthorized, body: `{"error":{"code":"sign_in_required"}}`, want: mlaiRunRejectedNone},
		{status: http.StatusBadRequest, body: `{"error":"bad"}`, want: mlaiRunRejectedNone},
		{status: http.StatusInternalServerError, body: `{"code":"run_token_invalid"}`, want: mlaiRunRejectedNone},
	}
	for _, tc := range cases {
		resp := mlaiJSONResponse(tc.status, tc.body)
		require.Equal(t, tc.want, svc.mlaiRunRejection(resp))
		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, tc.body, string(raw))
	}
}

func TestMLAIRunPoolRetiresRunAtRequestCap(t *testing.T) {
	upstream := newMLAIPoolUpstream()
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	account := mlaiPoolAccount(317, "mlai-request-cap")
	c, _, body := mlaiPoolContext(t, "sess-cap", "pixis-opus", "hello")
	for i := 0; i < mlaiRunMaxRequests; i++ {
		lease, err := svc.acquireMLAIRun(context.Background(), c, account, body)
		require.NoError(t, err)
		require.Equal(t, "mlrun_1", lease.entry.run.Token)
		svc.releaseMLAIRun(lease, "completed", mlai.FinishUsage{Tokens: 1, Calls: 1})
	}
	next, err := svc.acquireMLAIRun(context.Background(), c, account, body)
	require.NoError(t, err)
	require.Equal(t, "mlrun_2", next.entry.run.Token)
	starts, _, _ := upstream.counts()
	require.Equal(t, 2, starts)
	oldFinishes := waitMLAIRunFinishes(t, upstream, 1)
	require.Equal(t, "mlrun_1", oldFinishes[0].token)
	require.Equal(t, "limited", oldFinishes[0].state)
	require.Equal(t, mlaiRunMaxRequests, int(oldFinishes[0].calls))
	svc.releaseMLAIRun(next, "completed", mlai.FinishUsage{Tokens: 1, Calls: 1})
	svc.CloseMLAIRuns()
	waitMLAIRunFinishes(t, upstream, 2)
}

func TestMLAIRunPoolEvictsLeastRecentlyUsedBeyondOpenLimit(t *testing.T) {
	upstream := newMLAIPoolUpstream()
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
	for i := 0; i < mlaiRunMaxOpen+1; i++ {
		c, _, body := mlaiPoolContext(t, "sess-lru", "pixis-opus", "hello")
		account := mlaiPoolAccount(int64(500+i), fmt.Sprintf("mlai-lru-%02d", i))
		lease, err := svc.acquireMLAIRun(context.Background(), c, account, body)
		require.NoError(t, err)
		svc.releaseMLAIRun(lease, "completed", mlai.FinishUsage{Tokens: 1, Calls: 1})
	}
	starts, _, _ := upstream.counts()
	require.Equal(t, mlaiRunMaxOpen+1, starts)
	pool := svc.mlaiRunPoolInstance()
	pool.mu.Lock()
	open := 0
	for _, list := range pool.entries {
		for _, entry := range list {
			open++
			require.NotEqual(t, "mlrun_1", entry.run.Token)
		}
	}
	pool.mu.Unlock()
	require.Equal(t, mlaiRunMaxOpen, open)
	finishes := waitMLAIRunFinishes(t, upstream, 1)
	require.Equal(t, "mlrun_1", finishes[0].token)
	require.Equal(t, "completed", finishes[0].state)
	svc.CloseMLAIRuns()
	all := waitMLAIRunFinishes(t, upstream, mlaiRunMaxOpen+1)
	require.Len(t, all, mlaiRunMaxOpen+1)
}
