package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	comboTestTimeout   = 90 * time.Second
	comboTestMaxTokens = 2048
	comboTestPrompt    = `Ping. Reply with only "pong".`
)

type ComboTestRequest struct {
	Endpoint string `json:"endpoint" binding:"omitempty,oneof=messages chat_completions responses"`
	Prompt   string `json:"prompt" binding:"max=4000"`
}

type ComboTestResult struct {
	Success    bool                        `json:"success"`
	Answer     string                      `json:"answer"`
	Truncated  bool                        `json:"truncated"`
	StatusCode int                         `json:"status_code"`
	Error      string                      `json:"error"`
	APIKeyName string                      `json:"api_key_name"`
	DurationMs int64                       `json:"duration_ms"`
	Attempts   []service.ComboTrialAttempt `json:"attempts"`
}

// ServeTestsWith sets the router that test requests go through, the same one clients use.
func (h *ComboHandler) ServeTestsWith(gateway http.Handler) {
	h.gateway = gateway
}

func (h *ComboHandler) Test(c *gin.Context) {
	id, ok := parseComboID(c)
	if !ok {
		return
	}
	var req ComboTestRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request body: "+err.Error())
		return
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	combo, err := h.comboService.Get(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	key, err := h.apiKeyService.KeyForComboTest(c.Request.Context(), subject.UserID, combo)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	result, err := h.runComboTest(c.Request, combo, key, req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func (h *ComboHandler) runComboTest(parent *http.Request, combo *service.ComboModel, key *service.APIKey, req ComboTestRequest) (*ComboTestResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), comboTestTimeout)
	defer cancel()
	defer context.AfterFunc(parent.Context(), cancel)()
	trial := &service.ComboTrial{ComboKey: combo.ComboKey}
	path, body := comboTestCall(req, combo.ComboKey)
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	call, err := http.NewRequestWithContext(service.WithComboTrial(ctx, trial), http.MethodPost, path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	call.RemoteAddr = parent.RemoteAddr
	call.Header.Set("Content-Type", "application/json")
	call.Header.Set("Authorization", "Bearer "+key.Key)
	call.Header.Set("User-Agent", "sub2api-combo-test")

	reply := &comboTestReply{header: make(http.Header), status: http.StatusOK}
	startedAt := time.Now()
	h.gateway.ServeHTTP(reply, call)
	result := &ComboTestResult{
		Success: reply.status == http.StatusOK, StatusCode: reply.status, APIKeyName: key.Name, DurationMs: time.Since(startedAt).Milliseconds(),
	}
	answer := gjson.ParseBytes(reply.body.Bytes())
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		result.Success, result.Error = false, "No answer within "+comboTestTimeout.String()
	case result.Success:
		result.Answer, result.Truncated = comboTestAnswer(answer)
	default:
		result.Error = answer.Get("error.message").String()
		if result.Error == "" {
			result.Error = answer.Get("message").String()
		}
	}
	result.Attempts, err = h.comboService.TrialAttempts(context.WithoutCancel(parent.Context()), trial)
	return result, err
}

func comboTestCall(req ComboTestRequest, model string) (string, map[string]any) {
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		prompt = comboTestPrompt
	}
	if req.Endpoint == service.CompositeRouteEndpointResponses {
		return "/v1/responses", map[string]any{"model": model, "input": prompt, "max_output_tokens": comboTestMaxTokens}
	}
	body := map[string]any{"model": model, "max_tokens": comboTestMaxTokens, "messages": []map[string]string{{"role": "user", "content": prompt}}}
	if req.Endpoint == service.CompositeRouteEndpointChatCompletions {
		return "/v1/chat/completions", body
	}
	return "/v1/messages", body
}

func comboTestAnswer(reply gjson.Result) (text string, truncated bool) {
	var parts []string
	for _, path := range []string{`content.#(type=="text")#.text`, "choices.0.message.content", `output.#.content.#(type=="output_text")#.text`} {
		collectComboTestText(reply.Get(path), &parts)
	}
	truncated = reply.Get("stop_reason").String() == "max_tokens" || reply.Get("choices.0.finish_reason").String() == "length" ||
		reply.Get("status").String() == "incomplete"
	return strings.TrimSpace(strings.Join(parts, "")), truncated
}

func collectComboTestText(value gjson.Result, parts *[]string) {
	if value.IsArray() {
		for _, item := range value.Array() {
			collectComboTestText(item, parts)
		}
		return
	}
	if value.Type == gjson.String {
		*parts = append(*parts, value.String())
	}
}

type comboTestReply struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *comboTestReply) Header() http.Header            { return r.header }
func (r *comboTestReply) Write(data []byte) (int, error) { return r.body.Write(data) }
func (r *comboTestReply) WriteHeader(status int)         { r.status = status }
func (r *comboTestReply) Flush()                         {}
