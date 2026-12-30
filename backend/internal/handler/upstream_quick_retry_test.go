//go:build unit

package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const (
	quickRetryChatStream = `data: {"id":"c","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"quick-ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}` + "\n\ndata: [DONE]\n\n"
	quickRetryChatJSON   = `{"id":"c","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"quick-ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`
	quickRetryResponse   = `{"id":"resp_1","object":"response","model":"gpt-5.4","status":"completed","output":[{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"quick-ok","annotations":[]}]}],"usage":{"input_tokens":3,"output_tokens":1,"total_tokens":4}}`
	quickRetryMessage    = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"quick-ok"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":1}}`
	quickRetryGemini     = `{"candidates":[{"content":{"role":"model","parts":[{"text":"quick-ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":1,"totalTokenCount":4}}`
)

type quickRetryUpstream struct {
	service.HTTPUpstream
	mu      sync.Mutex
	hits    int
	bodies  []string
	served  []int64
	respond func(call int) (*http.Response, error)
}

func (u *quickRetryUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	u.mu.Lock()
	u.hits++
	call := u.hits
	u.bodies = append(u.bodies, string(body))
	u.served = append(u.served, accountID)
	u.mu.Unlock()
	return u.respond(call)
}

func (u *quickRetryUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

func quickRetryHTTPResponse(status int, contentType, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(body))}
}

type quickRetryAccountRepo struct {
	service.AccountRepository
}

func (quickRetryAccountRepo) SetRateLimited(context.Context, int64, time.Time) error { return nil }

func (quickRetryAccountRepo) SetTempUnschedulable(context.Context, int64, time.Time, string) error {
	return nil
}

type quickRetryRoute struct {
	name        string
	contentType string
	success     string
	serve       func(t *testing.T, upstream *quickRetryUpstream) *httptest.ResponseRecorder
}

func quickRetryOpenAIRoute(name, path, request, contentType, success string, accounts ...service.Account) quickRetryRoute {
	return quickRetryRoute{name: name, contentType: contentType, success: success, serve: func(t *testing.T, upstream *quickRetryUpstream) *httptest.ResponseRecorder {
		rec, _ := serveMessagesScenario(t, preContentFailoverScenario{
			accounts: accounts, respond: upstream.respond, path: path, requestBody: request, upstream: upstream,
		})
		return rec
	}}
}

func quickRetryGatewayRoute(name, platform, route, path, request, success string, serve func(*GatewayHandler) gin.HandlerFunc) quickRetryRoute {
	return quickRetryGatewayRouteWithAccounts(1, name, platform, route, path, request, success, serve)
}

func quickRetryGatewayRouteWithAccounts(count int, name, platform, route, path, request, success string, serve func(*GatewayHandler) gin.HandlerFunc) quickRetryRoute {
	return quickRetryRoute{name: name, contentType: "application/json", success: success, serve: func(t *testing.T, upstream *quickRetryUpstream) *httptest.ResponseRecorder {
		t.Helper()
		fixture := newGeminiClientCancelFixture(t)
		cfg := &config.Config{}
		account := fixture.schedulerCache.accounts[0]
		account.Platform, fixture.group.Platform = platform, platform
		account.Extra = map[string]any{"anthropic_passthrough": true}
		for i := 1; i < count; i++ {
			next := *account
			next.ID += int64(i)
			next.Priority += i
			next.AccountGroups = []service.AccountGroup{{AccountID: next.ID, GroupID: fixture.group.ID}}
			fixture.schedulerCache.accounts = append(fixture.schedulerCache.accounts, &next)
		}
		fixture.handler.geminiCompatService = service.NewGeminiMessagesCompatService(quickRetryAccountRepo{}, nil, nil, nil, nil, nil, upstream, nil, cfg)
		fixture.handler.gatewayService = quickRetryGatewayService(fixture, upstream, cfg)
		rec, _ := fixture.serve(t, route, path, request, serve(fixture.handler))
		return rec
	}}
}

func quickRetryGatewayService(fixture *geminiClientCancelFixture, upstream service.HTTPUpstream, cfg *config.Config) *service.GatewayService {
	return service.NewGatewayService(
		nil, &fakeGroupRepo{group: fixture.group}, nil, nil, nil, nil, nil, nil, cfg,
		service.NewSchedulerSnapshotService(fixture.schedulerCache, nil, nil, nil, nil),
		nil, service.NewBillingService(cfg, nil), service.NewRateLimitService(quickRetryAccountRepo{}, nil, cfg, nil, nil), nil, nil, upstream,
		&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
}

func quickRetryRoutes() []quickRetryRoute {
	custom := preContentAccounts(1)[0]
	custom.Extra = map[string]any{"openai_responses_supported": false}
	responses := preContentAccounts(1)[0]
	responses.Extra = map[string]any{"openai_responses_supported": true}
	const chat = `{"model":"gpt-5.4","messages":[{"role":"user","content":"hello"}],"stream":`
	return []quickRetryRoute{
		quickRetryOpenAIRoute("chat raw stream custom base url", "/v1/chat/completions", chat+`true}`, "text/event-stream", quickRetryChatStream, custom),
		quickRetryOpenAIRoute("chat non-stream custom base url", "/v1/chat/completions", chat+`false}`, "application/json", quickRetryChatJSON, custom),
		quickRetryOpenAIRoute("responses", "/v1/responses", `{"model":"gpt-5.4","input":"hello","stream":false}`, "application/json", quickRetryResponse, responses),
		quickRetryOpenAIRoute("messages through chat upstream", "/v1/messages", `{"model":"gpt-5.4","max_tokens":32,"messages":[{"role":"user","content":"hello"}],"stream":true}`, "text/event-stream", quickRetryChatStream, custom),
		quickRetryGatewayRoute("anthropic messages", service.PlatformAnthropic, "/v1/messages", "/v1/messages",
			`{"model":"claude-sonnet-4-5","max_tokens":32,"messages":[{"role":"user","content":"hello"}]}`, quickRetryMessage,
			func(h *GatewayHandler) gin.HandlerFunc { return h.Messages }),
		quickRetryGatewayRoute("gemini native", service.PlatformGemini, "/v1beta/models/*modelAction", "/v1beta/models/gemini-2.5-flash:generateContent",
			`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, quickRetryGemini,
			func(h *GatewayHandler) gin.HandlerFunc { return h.GeminiV1BetaModels }),
	}
}

func TestUpstreamQuickRetryRecoversEveryRoute(t *testing.T) {
	failures := map[string]func() (*http.Response, error){
		"connection lost": func() (*http.Response, error) { return nil, errors.New("http2: client connection lost") },
		"dial timeout":    func() (*http.Response, error) { return nil, errors.New("dial tcp 10.0.0.1:443: i/o timeout") },
		"refused":         func() (*http.Response, error) { return nil, errors.New("dial tcp 10.0.0.1:443: connection refused") },
		"bad gateway": func() (*http.Response, error) {
			return quickRetryHTTPResponse(http.StatusBadGateway, "application/json", `{"error":{"message":"upstream broke","type":"server_error"}}`), nil
		},
	}
	for _, route := range quickRetryRoutes() {
		for name, fail := range failures {
			t.Run(route.name+"/"+name, func(t *testing.T) {
				upstream := &quickRetryUpstream{}
				upstream.respond = func(call int) (*http.Response, error) {
					if call < 3 {
						return fail()
					}
					return quickRetryHTTPResponse(http.StatusOK, route.contentType, route.success), nil
				}
				rec := route.serve(t, upstream)
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Equal(t, 1, strings.Count(rec.Body.String(), "quick-ok"), rec.Body.String())
				require.Equal(t, 3, upstream.hits)
				require.Equal(t, upstream.bodies[0], upstream.bodies[2])
			})
		}
	}
}

func TestUpstreamQuickRetrySkipsRateLimitAndClientErrors(t *testing.T) {
	for _, route := range quickRetryRoutes() {
		for _, status := range []int{http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusTooManyRequests} {
			t.Run(route.name+"/"+http.StatusText(status), func(t *testing.T) {
				upstream := &quickRetryUpstream{respond: func(int) (*http.Response, error) {
					return quickRetryHTTPResponse(status, "application/json", `{"error":{"message":"rejected","type":"invalid_request_error"}}`), nil
				}}
				rec := route.serve(t, upstream)
				require.NotEqual(t, http.StatusOK, rec.Code)
				require.Equal(t, 1, upstream.hits)
			})
		}
	}
}

func TestUpstreamQuickRetryIsBounded(t *testing.T) {
	for _, route := range quickRetryRoutes() {
		t.Run(route.name, func(t *testing.T) {
			upstream := &quickRetryUpstream{respond: func(int) (*http.Response, error) {
				return nil, errors.New("http2: client connection lost")
			}}
			rec := route.serve(t, upstream)
			require.Equal(t, http.StatusBadGateway, rec.Code)
			require.Equal(t, 3, upstream.hits)
		})
	}
}

type cutReader struct {
	reader io.Reader
	err    error
}

func (r *cutReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if errors.Is(err, io.EOF) {
		err = r.err
	}
	return n, err
}

func TestUpstreamQuickRetryBodyFailures(t *testing.T) {
	routes := quickRetryRoutes()
	cut := func(contentType, body string) *http.Response {
		resp := quickRetryHTTPResponse(http.StatusOK, contentType, "")
		resp.Body = io.NopCloser(&cutReader{reader: strings.NewReader(body), err: io.ErrUnexpectedEOF})
		return resp
	}
	for _, route := range routes {
		t.Run("cut before output/"+route.name, func(t *testing.T) {
			upstream := &quickRetryUpstream{}
			upstream.respond = func(call int) (*http.Response, error) {
				if call == 1 {
					return cut(route.contentType, ""), nil
				}
				return quickRetryHTTPResponse(http.StatusOK, route.contentType, route.success), nil
			}
			rec := route.serve(t, upstream)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Equal(t, 1, strings.Count(rec.Body.String(), "quick-ok"))
			require.Equal(t, 2, upstream.hits)
		})
	}
	t.Run("error payload in success response", func(t *testing.T) {
		upstream := &quickRetryUpstream{}
		upstream.respond = func(call int) (*http.Response, error) {
			if call == 1 {
				return quickRetryHTTPResponse(http.StatusOK, "text/event-stream", `data: {"error":{"message":"overheated","type":"server_error"}}`+"\n\n"), nil
			}
			return quickRetryHTTPResponse(http.StatusOK, "text/event-stream", quickRetryChatStream), nil
		}
		rec := routes[0].serve(t, upstream)
		require.Contains(t, rec.Body.String(), "quick-ok")
		require.NotContains(t, rec.Body.String(), "overheated")
		require.Equal(t, 2, upstream.hits)
	})
	t.Run("no replay after partial output", func(t *testing.T) {
		upstream := &quickRetryUpstream{respond: func(int) (*http.Response, error) {
			return cut("text/event-stream", `data: {"choices":[{"index":0,"delta":{"content":"partial"}}]}`+"\n\n"), nil
		}}
		rec := routes[0].serve(t, upstream)
		require.Equal(t, 1, strings.Count(rec.Body.String(), "partial"))
		require.Equal(t, 1, upstream.hits)
	})
}

func TestUpstreamQuickRetryStopsWhenClientLeaves(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithCancel(context.Background())
	upstream := &openAIResponsesFailoverCancelUpstream{onFirstDo: cancel}
	c, _ := newOpenAIResponsesFailoverTestContext(t, ctx)
	newOpenAIResponsesFailoverTestHandler(t, upstream).Responses(c)
	require.Len(t, upstream.calls(), 1)
}
