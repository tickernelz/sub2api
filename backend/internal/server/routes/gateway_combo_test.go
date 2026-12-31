//go:build unit

package routes

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	comboTestAlias   = "work-assistant"
	comboTestModelA  = "claude-opus-4-5"
	comboTestModelB  = "claude-opus-4-7"
	comboTestAliasA  = "vendor-text-model"
	comboTestGroupA  = int64(5101)
	comboTestGroupB  = int64(5102)
	comboTestAccount = int64(100)
)

type comboTestCall struct {
	accountID int64
	path      string
	model     string
	effort    string
	system    string
	body      string
}

type comboTestUpstream struct {
	service.HTTPUpstream

	mu     sync.Mutex
	calls  []comboTestCall
	script func(call comboTestCall, nth int) (int, string)
	onCall func()
}

func (u *comboTestUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	return u.serve(req, accountID), nil
}

func (u *comboTestUpstream) DoWithTLS(req *http.Request, _ string, accountID int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.serve(req, accountID), nil
}

func (u *comboTestUpstream) serve(req *http.Request, accountID int64) *http.Response {
	body, _ := io.ReadAll(req.Body)
	call := comboTestCall{
		accountID: accountID,
		path:      req.URL.Path,
		model:     gjson.GetBytes(body, "model").String(),
		effort:    gjson.GetBytes(body, "output_config.effort").String(),
		system:    gjson.GetBytes(body, "system").Raw,
		body:      string(body),
	}
	u.mu.Lock()
	u.calls = append(u.calls, call)
	nth := len(u.calls)
	u.mu.Unlock()
	if u.onCall != nil {
		u.onCall()
	}
	status, text := u.script(call, nth)
	if status != http.StatusOK {
		return comboTestResponse(status, "application/json", fmt.Sprintf(`{"type":"error","error":{"type":"api_error","message":%q}}`, text))
	}
	switch {
	case strings.HasSuffix(call.path, "/chat/completions"):
		return comboTestResponse(status, "text/event-stream", fmt.Sprintf(
			"data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":%q,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q}}]}\n\n"+
				"data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":%[1]q,\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n\ndata: [DONE]\n\n",
			call.model, text))
	case strings.HasSuffix(call.path, "/responses"):
		answer := fmt.Sprintf(`{"id":"resp_1","object":"response","status":"completed","model":%q,"output":[{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":%q,"annotations":[]}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`, call.model, text)
		if !gjson.GetBytes(body, "stream").Bool() {
			return comboTestResponse(status, "application/json", answer)
		}
		return comboTestResponse(status, "text/event-stream", fmt.Sprintf(
			"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"model\":%q}}\n\ndata: {\"type\":\"response.output_text.delta\",\"item_id\":\"msg_1\",\"output_index\":0,\"content_index\":0,\"delta\":%q}\n\ndata: {\"type\":\"response.completed\",\"response\":%s}\n\n",
			call.model, text, answer))
	}
	if gjson.GetBytes(body, "stream").Bool() {
		return comboTestResponse(status, "text/event-stream", comboTestStream(call.model, text))
	}
	return comboTestResponse(status, "application/json", fmt.Sprintf(
		`{"id":"msg_1","type":"message","role":"assistant","model":%q,"content":[{"type":"text","text":%q}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`, call.model, text))
}

func (u *comboTestUpstream) snapshot() []comboTestCall {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]comboTestCall(nil), u.calls...)
}

func comboTestStream(model, text string) string {
	events := []string{
		fmt.Sprintf(`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":%q,"content":[],"stop_reason":null,"usage":{"input_tokens":3,"output_tokens":1}}}`, model),
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%q}}`, text),
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
		`{"type":"message_stop"}`,
	}
	var stream strings.Builder
	for _, event := range events {
		stream.WriteString("event: " + gjson.Get(event, "type").String() + "\ndata: " + event + "\n\n")
	}
	return stream.String()
}

func comboTestResponse(status int, contentType, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{contentType}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

type comboTestRepo struct {
	service.ComboRepository

	mu     sync.Mutex
	combo  service.ComboModel
	events []service.ComboAttemptEvent
}

func (r *comboTestRepo) edit(change func(combo *service.ComboModel)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	change(&r.combo)
	r.combo.Revision++
}

func (r *comboTestRepo) LookupByKey(context.Context, string) (*service.ComboModel, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	combo := r.combo
	combo.Targets = append([]service.ComboTarget(nil), r.combo.Targets...)
	return &combo, nil
}

func (r *comboTestRepo) Get(ctx context.Context, _ int64) (*service.ComboModel, error) {
	return r.LookupByKey(ctx, comboTestAlias)
}

func (r *comboTestRepo) ListReservedAliases(context.Context) ([]string, error) {
	return []string{comboTestAlias}, nil
}

func (r *comboTestRepo) ListActiveAliasesForGroup(context.Context, int64) ([]service.ComboAliasInfo, error) {
	return []service.ComboAliasInfo{{ComboKey: comboTestAlias, Status: service.ComboStatusActive}}, nil
}

func (r *comboTestRepo) InsertAttemptEvent(_ context.Context, event *service.ComboAttemptEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, *event)
	return nil
}

func (r *comboTestRepo) DeleteAttemptEventsBefore(context.Context, time.Time) error { return nil }

type comboTestGroupRepo struct {
	service.GroupRepository
	groups map[int64]*service.Group
}

func (r *comboTestGroupRepo) GetByID(_ context.Context, id int64) (*service.Group, error) {
	if group, ok := r.groups[id]; ok {
		return group, nil
	}
	return nil, service.ErrGroupNotFound
}

func (r *comboTestGroupRepo) GetByIDLite(ctx context.Context, id int64) (*service.Group, error) {
	return r.GetByID(ctx, id)
}

type comboTestSettings struct {
	service.SettingRepository
}

func (comboTestSettings) GetValue(context.Context, string) (string, error) {
	return "", service.ErrSettingNotFound
}

func (comboTestSettings) Get(context.Context, string) (*service.Setting, error) {
	return nil, service.ErrSettingNotFound
}

func (comboTestSettings) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (comboTestSettings) GetAll(context.Context) (map[string]string, error) {
	return map[string]string{}, nil
}

type comboTestGateway struct {
	router   *gin.Engine
	upstream *comboTestUpstream
	repo     *comboTestRepo
	groups   *comboTestGroupRepo
	accounts *compositeDispatchAccountRepo
	combos   *service.ComboService
	key      *service.APIKey
}

func newComboTestGateway(t *testing.T, script func(call comboTestCall, nth int) (int, string)) *comboTestGateway {
	t.Helper()
	gin.SetMode(gin.TestMode)

	groups := &comboTestGroupRepo{groups: map[int64]*service.Group{}}
	accounts := &compositeDispatchAccountRepo{}
	targets := make([]service.ComboTarget, 0, 2)
	for index, target := range []struct {
		groupID int64
		model   string
	}{{comboTestGroupA, comboTestModelA}, {comboTestGroupB, comboTestModelB}} {
		groups.groups[target.groupID] = &service.Group{
			ID: target.groupID, Name: target.model, Platform: service.PlatformAnthropic, Status: service.StatusActive, Hydrated: true,
		}
		accountID := comboTestAccount + int64(index)
		accounts.accounts = append(accounts.accounts, service.Account{
			ID: accountID, Name: target.model, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
			Status: service.StatusActive, Schedulable: true, Concurrency: 4, Priority: 1,
			Credentials: map[string]any{
				"api_key":       "test-key",
				"base_url":      "https://combo-upstream.test",
				"model_mapping": map[string]any{target.model: target.model},
			},
			GroupIDs:      []int64{target.groupID},
			AccountGroups: []service.AccountGroup{{AccountID: accountID, GroupID: target.groupID, Priority: 1}},
		})
		targets = append(targets, service.ComboTarget{ID: int64(index + 1), Position: index + 1, GroupID: target.groupID, ModelID: target.model})
	}
	repo := &comboTestRepo{combo: service.ComboModel{
		ID: 9, ComboKey: comboTestAlias, Status: service.ComboStatusActive, Revision: 1,
		AllowVision: true, ScopeAllGroups: true, Targets: targets,
	}}

	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Gateway.MaxBodySize = 1024 * 1024
	cfg.Gateway.TextMaxBodySize = 1024 * 1024
	cfg.Gateway.MaxAccountSwitches = 3
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true

	upstream := &comboTestUpstream{script: script}
	billing := service.NewBillingService(cfg, nil)
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	concurrency := service.NewConcurrencyService(&compositeDispatchConcurrencyCache{})
	deferred := &service.DeferredService{}
	resolver := service.NewCompositeRouteResolver(nil)
	generic := service.NewGatewayService(
		accounts, groups, nil, nil, nil, nil, nil, nil, cfg, nil,
		concurrency, billing, nil, billingCache, nil,
		upstream, deferred, nil, nil, nil, nil, service.NewSettingService(comboTestSettings{}, cfg), nil, nil, nil,
		resolver, nil, nil,
	)
	openAI := service.NewOpenAIGatewayService(
		accounts, nil, nil, nil, nil, nil, nil, cfg, nil, nil,
		billing, nil, billingCache, upstream, deferred,
		nil, nil, nil, nil, nil, nil, nil,
	)
	openAIHandler := handler.NewOpenAIGatewayHandler(openAI, concurrency, billingCache, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
	combos := service.NewComboService(repo, groups, accounts, nil)
	combos.SetModelRegistry(testModelRegistry)
	handlers := &handler.Handlers{
		Gateway: handler.ProvideGatewayHandler(
			generic, openAI, nil, nil, nil, concurrency, billingCache, nil, &service.APIKeyService{}, nil, nil, nil, nil,
			cfg, nil, nil, nil, openAIHandler, combos,
		),
		OpenAIGateway: openAIHandler,
		AsyncImage:    handler.NewAsyncImageHandler(nil, nil),
	}

	user := &service.User{ID: 51, Status: service.StatusActive}
	keyGroupID := comboTestGroupA
	apiKey := &service.APIKey{ID: 52, GroupID: &keyGroupID, User: user, Group: groups.groups[keyGroupID]}
	router := gin.New()
	RegisterGatewayRoutes(router, handlers, servermiddleware.APIKeyAuthMiddleware(func(c *gin.Context) {
		c.Set(string(servermiddleware.ContextKeyAPIKey), apiKey)
		c.Set(string(servermiddleware.ContextKeyUser), servermiddleware.AuthSubject{UserID: user.ID, Concurrency: 1})
		c.Next()
	}), nil, nil, nil, nil, resolver, cfg)
	return &comboTestGateway{router: router, upstream: upstream, repo: repo, groups: groups, accounts: accounts, combos: combos, key: apiKey}
}

func (g *comboTestGateway) post(path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	g.router.ServeHTTP(recorder, request)
	return recorder
}

type comboTestAPI struct {
	path      string
	body      string
	errorPath string
}

func comboTestAPIs() []comboTestAPI {
	messages := `{"model":"` + comboTestAlias + `","max_tokens":64,"messages":[{"role":"user","content":"hi"}],"stream":%t}`
	chat := `{"model":"` + comboTestAlias + `","messages":[{"role":"user","content":"hi"}],"stream":%t}`
	responses := `{"model":"` + comboTestAlias + `","input":"hi","stream":%t}`
	return []comboTestAPI{
		{path: "/v1/messages", body: messages},
		{path: "/v1/chat/completions", body: chat},
		{path: "/chat/completions", body: chat},
		{path: "/v1/responses", body: responses},
		{path: "/responses", body: responses},
		{path: "/backend-api/codex/responses", body: responses},
	}
}

func TestComboFallsBackToNextModelOnEveryAPI(t *testing.T) {
	for _, api := range comboTestAPIs() {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s stream=%t", api.path, stream), func(t *testing.T) {
				gateway := newComboTestGateway(t, func(call comboTestCall, _ int) (int, string) {
					if call.model == comboTestModelA {
						return http.StatusBadRequest, "first model refused"
					}
					return http.StatusOK, "answer from second"
				})
				response := gateway.post(api.path, fmt.Sprintf(api.body, stream))

				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				require.Contains(t, response.Body.String(), "answer from second")
				require.NotContains(t, response.Body.String(), "first model refused")
				calls := gateway.upstream.snapshot()
				require.Len(t, calls, 2)
				require.Equal(t, comboTestModelA, calls[0].model)
				require.Equal(t, comboTestModelB, calls[1].model)
			})
		}
	}
}

func TestComboRetriesTransientFailureOnSameModel(t *testing.T) {
	for _, api := range comboTestAPIs() {
		t.Run(api.path, func(t *testing.T) {
			gateway := newComboTestGateway(t, func(_ comboTestCall, nth int) (int, string) {
				if nth < 3 {
					return http.StatusServiceUnavailable, "busy"
				}
				return http.StatusOK, "recovered"
			})
			response := gateway.post(api.path, fmt.Sprintf(api.body, true))

			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			require.Contains(t, response.Body.String(), "recovered")
			require.NotContains(t, response.Body.String(), "busy")
			calls := gateway.upstream.snapshot()
			require.Len(t, calls, 3)
			for _, call := range calls {
				require.Equal(t, comboTestModelA, call.model)
			}
		})
	}
}

func TestComboReturnsNativeErrorAfterEveryModelFails(t *testing.T) {
	for _, api := range comboTestAPIs() {
		t.Run(api.path, func(t *testing.T) {
			gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) {
				return http.StatusServiceUnavailable, "busy"
			})
			response := gateway.post(api.path, fmt.Sprintf(api.body, false))

			require.GreaterOrEqual(t, response.Code, http.StatusInternalServerError)
			require.NotEmpty(t, gjson.Get(response.Body.String(), "error.message").String(), response.Body.String())
			if api.path == "/v1/messages" {
				require.Equal(t, "error", gjson.Get(response.Body.String(), "type").String())
			}
			require.Len(t, gateway.upstream.snapshot(), 6)
			require.Len(t, gateway.repo.events, 6)
		})
	}
}

func TestComboSkipsRestingModelOnTheNextRequest(t *testing.T) {
	gateway := newComboTestGateway(t, func(call comboTestCall, _ int) (int, string) {
		if call.model == comboTestModelA {
			return http.StatusServiceUnavailable, "busy"
		}
		return http.StatusOK, "answer"
	})
	api := comboTestAPIs()[0]
	require.Equal(t, http.StatusOK, gateway.post(api.path, fmt.Sprintf(api.body, false)).Code)
	require.Len(t, gateway.upstream.snapshot(), 4)
	require.Equal(t, http.StatusOK, gateway.post(api.path, fmt.Sprintf(api.body, false)).Code)
	calls := gateway.upstream.snapshot()
	require.Len(t, calls, 5)
	require.Equal(t, comboTestModelB, calls[4].model)
}

func TestComboRecomputesEffortAndInstructionForEveryModel(t *testing.T) {
	gateway := newComboTestGateway(t, func(call comboTestCall, _ int) (int, string) {
		if call.model == comboTestModelA {
			return http.StatusBadRequest, "refused"
		}
		return http.StatusOK, "answer"
	})
	gateway.repo.edit(func(combo *service.ComboModel) { combo.SystemInstruction = "Answer briefly." })
	response := gateway.post("/v1/messages", `{"model":"`+comboTestAlias+`","max_tokens":64,"system":"Client rule.","output_config":{"effort":"max"},"messages":[{"role":"user","content":"hi"}]}`)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	calls := gateway.upstream.snapshot()
	require.Len(t, calls, 2)
	require.Equal(t, "high", calls[0].effort)
	require.Equal(t, "max", calls[1].effort)
	for _, call := range calls {
		require.Equal(t, 1, strings.Count(call.system, "Answer briefly."))
		require.Contains(t, call.system, "Client rule.")
	}
}

func TestComboUsesLatestConfigWhenAModelIsRemovedMidRequest(t *testing.T) {
	gateway := newComboTestGateway(t, func(call comboTestCall, _ int) (int, string) {
		if call.model == comboTestModelA {
			return http.StatusServiceUnavailable, "busy"
		}
		return http.StatusOK, "answer"
	})
	var once sync.Once
	gateway.upstream.onCall = func() {
		once.Do(func() {
			gateway.repo.edit(func(combo *service.ComboModel) { combo.Targets = combo.Targets[1:] })
		})
	}
	response := gateway.post("/v1/messages", fmt.Sprintf(comboTestAPIs()[0].body, false))

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	calls := gateway.upstream.snapshot()
	require.Len(t, calls, 2)
	require.Equal(t, comboTestModelB, calls[1].model)
}

func TestComboDisabledMidRequestFinishesTheRunningAttemptOnly(t *testing.T) {
	for _, attemptStatus := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(attemptStatus), func(t *testing.T) {
			gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return attemptStatus, "running attempt" })
			gateway.upstream.onCall = func() {
				gateway.repo.edit(func(combo *service.ComboModel) { combo.Status = service.ComboStatusDisabled })
			}
			response := gateway.post("/v1/messages", fmt.Sprintf(comboTestAPIs()[0].body, false))

			require.Len(t, gateway.upstream.snapshot(), 1)
			if attemptStatus == http.StatusOK {
				require.Equal(t, http.StatusOK, response.Code)
				require.Contains(t, response.Body.String(), "running attempt")
				return
			}
			require.GreaterOrEqual(t, response.Code, http.StatusInternalServerError)
			require.Equal(t, "error", gjson.Get(response.Body.String(), "type").String())
		})
	}
}

func TestComboNeverForwardsAnUnavailableAlias(t *testing.T) {
	gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusOK, "answer" })
	gateway.repo.edit(func(combo *service.ComboModel) { combo.Status = service.ComboStatusDisabled })
	for _, api := range comboTestAPIs() {
		require.Equal(t, http.StatusNotFound, gateway.post(api.path, fmt.Sprintf(api.body, false)).Code, api.path)
	}
	require.Equal(t, http.StatusBadRequest, gateway.post("/v1/embeddings", `{"model":"`+comboTestAlias+`","input":"hi"}`).Code)
	require.Equal(t, http.StatusBadRequest, gateway.post("/antigravity/v1/messages", fmt.Sprintf(comboTestAPIs()[0].body, false)).Code)
	require.Empty(t, gateway.upstream.snapshot())
}

func TestComboRejectsVideoWithoutCallingATextModel(t *testing.T) {
	gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusOK, "answer" })
	gateway.repo.edit(func(combo *service.ComboModel) { combo.AllowVideoRead = true })
	response := gateway.post("/v1/responses", `{"model":"`+comboTestAlias+`","input":[{"role":"user","content":[{"type":"input_video","video_url":"https://example.test/a.mp4"}]}]}`)

	require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), "can read video")
	require.Empty(t, gateway.upstream.snapshot())
}

func TestComboLeavesOrdinaryModelsOnTheirExistingPath(t *testing.T) {
	gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusOK, "direct" })
	response := gateway.post("/v1/messages", `{"model":"`+comboTestModelA+`","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Len(t, gateway.upstream.snapshot(), 1)
	require.Empty(t, gateway.repo.events)
}

func TestComboManualImageSettingDecidesTheRoute(t *testing.T) {
	image := `{"model":"` + comboTestAlias + `","max_tokens":64,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}`
	for _, test := range []struct{ first, want string }{
		{service.ComboCapabilityAuto, comboTestModelB},
		{service.ComboCapabilityYes, comboTestAliasA},
		{service.ComboCapabilityNo, comboTestModelB},
	} {
		t.Run(test.first, func(t *testing.T) {
			gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusOK, "answer" })
			gateway.accounts.accounts[0].Credentials["model_mapping"] = map[string]any{comboTestAliasA: comboTestAliasA}
			gateway.repo.edit(func(combo *service.ComboModel) {
				combo.Targets[0].ModelID = comboTestAliasA
				combo.Targets[0].VisionMode = test.first
			})
			response := gateway.post("/v1/messages", image)

			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			calls := gateway.upstream.snapshot()
			require.Len(t, calls, 1)
			require.Equal(t, test.want, calls[0].model)
			require.Contains(t, calls[0].body, "iVBORw0KGgo=")
		})
	}
}

func TestComboForwardsVideoIntactOrSkipsTheModel(t *testing.T) {
	const videoURL = "https://media.test/clip.mp4"
	bodies := []struct{ path, body string }{
		{"/v1/messages", `{"model":"` + comboTestAlias + `","max_tokens":64,"messages":[{"role":"user","content":[{"type":"video","source":{"type":"url","url":"` + videoURL + `"}},{"type":"text","text":"hi"}]}]}`},
		{"/v1/chat/completions", `{"model":"` + comboTestAlias + `","messages":[{"role":"user","content":[{"type":"video_url","video_url":{"url":"` + videoURL + `"}},{"type":"text","text":"hi"}]}]}`},
		{"/v1/responses", `{"model":"` + comboTestAlias + `","input":[{"role":"user","content":[{"type":"input_video","video_url":"` + videoURL + `"},{"type":"input_text","text":"hi"}]}]}`},
	}
	for _, test := range []struct {
		name        string
		platform    string
		credentials map[string]any
		extra       map[string]any
		forwards    []string
	}{
		{name: "anthropic", platform: service.PlatformAnthropic, forwards: []string{"/v1/messages"}},
		{name: "openai chat", platform: service.PlatformOpenAI, extra: map[string]any{"openai_responses_mode": "force_chat_completions"}, forwards: []string{"/v1/chat/completions"}},
		{name: "openai responses", platform: service.PlatformOpenAI, extra: map[string]any{"openai_responses_mode": "force_responses"}, forwards: []string{"/v1/responses"}},
		{name: "kimi adaptive", platform: service.PlatformKimi, credentials: map[string]any{"api_protocol": "adaptive"}, forwards: []string{"/v1/messages", "/v1/chat/completions", "/v1/responses"}},
		{name: "kimi anthropic", platform: service.PlatformKimi, credentials: map[string]any{"api_protocol": "anthropic"}, forwards: []string{"/v1/messages"}},
		{name: "zhipu chat", platform: service.PlatformZhipu, credentials: map[string]any{"api_protocol": "chat_completions"}, forwards: []string{"/v1/chat/completions"}},
		{name: "experiential adaptive", platform: service.PlatformExperiential, credentials: map[string]any{"api_protocol": "adaptive"}, forwards: []string{"/v1/messages", "/v1/chat/completions", "/v1/responses"}},
		{name: "opencode by model", platform: service.PlatformOpenCodeGo},
		{name: "gemini", platform: service.PlatformGemini},
	} {
		for _, request := range bodies {
			t.Run(test.name+" "+request.path, func(t *testing.T) {
				gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusBadRequest, "refused" })
				gateway.groups.groups[comboTestGroupA].Platform = test.platform
				gateway.groups.groups[comboTestGroupA].AllowMessagesDispatch = true
				account := &gateway.accounts.accounts[0]
				account.Platform, account.Extra = test.platform, test.extra
				for key, value := range test.credentials {
					account.Credentials[key] = value
				}
				if test.credentials["api_protocol"] == "adaptive" {
					delete(account.Credentials, "base_url")
				}
				gateway.repo.edit(func(combo *service.ComboModel) {
					combo.AllowVideoRead = true
					combo.Targets = combo.Targets[:1]
					combo.Targets[0].VideoMode = service.ComboCapabilityYes
				})
				response := gateway.post(request.path, request.body)

				calls := gateway.upstream.snapshot()
				if !slices.Contains(test.forwards, request.path) {
					require.Equal(t, http.StatusBadRequest, response.Code)
					require.Contains(t, response.Body.String(), "can read video")
					require.Empty(t, calls)
					return
				}
				require.NotEmpty(t, calls, response.Body.String())
				for _, call := range calls {
					require.Contains(t, call.body, videoURL)
				}
			})
		}
	}
}

func TestComboNeverUsesAnExcludedAccount(t *testing.T) {
	const kept = int64(200)
	for _, platform := range []string{
		service.PlatformAnthropic, service.PlatformOpenAI, service.PlatformKimi, service.PlatformZhipu, service.PlatformExperiential,
	} {
		for _, path := range []string{"/v1/messages", "/v1/messages/count_tokens", "/v1/chat/completions", "/v1/responses"} {
			t.Run(platform+" "+path, func(t *testing.T) {
				status := http.StatusServiceUnavailable
				gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return status, "reply" })
				group := gateway.groups.groups[comboTestGroupA]
				group.Platform, group.AllowMessagesDispatch = platform, true
				preferred := &gateway.accounts.accounts[0]
				preferred.Platform = platform
				spare := *preferred
				spare.ID, spare.Priority = kept, 50
				spare.AccountGroups = []service.AccountGroup{{AccountID: kept, GroupID: comboTestGroupA, Priority: 50}}
				gateway.accounts.accounts = append(gateway.accounts.accounts, spare)
				gateway.repo.edit(func(combo *service.ComboModel) {
					combo.Targets = combo.Targets[:1]
					combo.Targets[0].ExcludedAccountIDs = []int64{comboTestAccount}
				})
				body := `{"model":%q,"max_tokens":64,"input":"hi","messages":[{"role":"user","content":"hi"}]}`
				gateway.post(path, fmt.Sprintf(body, comboTestAlias))

				require.NotEmpty(t, gateway.repo.events)
				for _, event := range gateway.repo.events {
					require.Contains(t, []int64{0, kept}, event.AccountID)
				}
				comboCalls := gateway.upstream.snapshot()
				for _, call := range comboCalls {
					require.Equal(t, kept, call.accountID)
				}
				status = http.StatusOK
				gateway.post(path, fmt.Sprintf(body, comboTestModelA))
				if direct := gateway.upstream.snapshot()[len(comboCalls):]; len(direct) > 0 {
					require.NotEmpty(t, comboCalls)
					require.Equal(t, comboTestAccount, direct[0].accountID)
				}
			})
		}
	}
}

func TestComboSendsRegistryEffortToEveryUpstreamAPI(t *testing.T) {
	requests := []struct{ path, body string }{
		{"/v1/messages", `{"model":"` + comboTestAlias + `","max_tokens":64,"output_config":{"effort":"%s"},"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/chat/completions", `{"model":"` + comboTestAlias + `","reasoning_effort":"%s","messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/responses", `{"model":"` + comboTestAlias + `","reasoning":{"effort":"%s"},"input":"hi"}`},
	}
	for _, account := range []struct {
		platform, model, protocol string
		extra                     map[string]any
	}{
		{platform: service.PlatformOpenAI, model: "glm-5.4", extra: map[string]any{"openai_responses_mode": "force_chat_completions"}},
		{platform: service.PlatformOpenAI, model: "glm/glm-5.4", extra: map[string]any{"openai_responses_mode": "force_chat_completions"}},
		{platform: service.PlatformExperiential, model: "glm-5.4", protocol: "adaptive", extra: map[string]any{"openai_responses_mode": "force_responses"}},
		{platform: service.PlatformZhipu, model: "glm-5.4", protocol: "adaptive"},
		{platform: service.PlatformZhipu, model: "glm-5.4", protocol: "chat_completions"},
		{platform: service.PlatformZhipu, model: "glm-5.4", protocol: "anthropic"},
	} {
		for _, request := range requests {
			for asked, want := range map[string]string{"": "", "low": "low", "medium": "low", "high": "high", "xhigh": "high", "max": "max"} {
				t.Run(fmt.Sprintf("%s %s %s %s %s", account.platform, account.model, account.protocol, request.path, asked), func(t *testing.T) {
					gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusBadRequest, "refused" })
					group := gateway.groups.groups[comboTestGroupA]
					group.Platform, group.AllowMessagesDispatch = account.platform, true
					target := &gateway.accounts.accounts[0]
					target.Platform, target.Extra = account.platform, account.extra
					target.Credentials["model_mapping"] = map[string]any{"house-alias": account.model}
					if account.protocol != "" {
						target.Credentials["api_protocol"] = account.protocol
					}
					gateway.repo.edit(func(combo *service.ComboModel) {
						combo.Targets = combo.Targets[:1]
						combo.Targets[0].ModelID = "house-alias"
					})
					response := gateway.post(request.path, fmt.Sprintf(request.body, asked))

					calls := gateway.upstream.snapshot()
					require.NotEmpty(t, calls, response.Body.String())
					sent := gjson.GetMany(calls[0].body, "output_config.effort", "reasoning_effort", "reasoning.effort")
					effort := sent[0].String() + sent[1].String() + sent[2].String()
					if asked == "" {
						require.Contains(t, []string{"", "high"}, effort, calls[0].body)
					} else {
						require.Equal(t, want, effort, calls[0].body)
					}
					require.Equal(t, account.model, calls[0].model)
				})
			}
		}
	}
}
