//go:build unit

package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	refusalOpening  = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"claude-opus-5-6\",\"usage\":{\"input_tokens\":700}}}\n\nevent: ping\ndata: {\"type\":\"ping\"}\n\n"
	refusalText     = "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"partial answer\"}}\n\nevent: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"
	refusalThinking = "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"hidden plan\"}}\n\nevent: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"
	refusalEnding   = "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"refusal\",\"stop_details\":{\"type\":\"refusal\",\"category\":\"reasoning_extraction\",\"explanation\":\"Blocked by policy.\"}},\"usage\":{\"output_tokens\":0}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
)

type refusalHandler struct {
	name   string
	chat   bool
	stream bool
	run    func(resp *http.Response, c *gin.Context) (inputTokens int, err error)
}

func refusalHandlers() []refusalHandler {
	const model = "claude-opus-5-6"
	claude, native, tools := &GatewayService{}, &OpenAIGatewayService{}, apicompat.ResponsesClientToolMapping{}
	fromClaude := func(result *ForwardResult, err error) (int, error) { return result.Usage.InputTokens, err }
	fromNative := func(result *OpenAIForwardResult, err error) (int, error) { return result.Usage.InputTokens, err }
	return []refusalHandler{
		{"claude chat stream", true, true, func(resp *http.Response, c *gin.Context) (int, error) {
			return fromClaude(claude.handleCCStreamingFromAnthropic(resp, c, model, model, nil, time.Now()))
		}},
		{"claude chat buffered", true, false, func(resp *http.Response, c *gin.Context) (int, error) {
			return fromClaude(claude.handleCCBufferedFromAnthropic(resp, c, model, model, nil, time.Now()))
		}},
		{"claude responses stream", false, true, func(resp *http.Response, c *gin.Context) (int, error) {
			return fromClaude(claude.handleResponsesStreamingResponse(resp, c, model, model, nil, time.Now(), tools))
		}},
		{"claude responses buffered", false, false, func(resp *http.Response, c *gin.Context) (int, error) {
			return fromClaude(claude.handleResponsesBufferedStreamingResponse(resp, c, model, model, nil, time.Now(), tools))
		}},
		{"native chat stream", true, true, func(resp *http.Response, c *gin.Context) (int, error) {
			return fromNative(native.handleCCStreamingFromNativeAnthropic(resp, c, model, model, model, nil, time.Now()))
		}},
		{"native chat buffered", true, false, func(resp *http.Response, c *gin.Context) (int, error) {
			return fromNative(native.handleCCBufferedFromNativeAnthropic(resp, c, model, model, model, nil, time.Now()))
		}},
		{"native responses stream", false, true, func(resp *http.Response, c *gin.Context) (int, error) {
			return fromNative(native.handleResponsesStreamingFromNativeAnthropic(resp, c, model, model, model, nil, time.Now(), tools))
		}},
		{"native responses buffered", false, false, func(resp *http.Response, c *gin.Context) (int, error) {
			return fromNative(native.handleResponsesBufferedFromNativeAnthropic(resp, c, model, model, model, nil, time.Now(), tools))
		}},
	}
}

func serveRefusal(t *testing.T, handler refusalHandler, body string) (*httptest.ResponseRecorder, *gin.Context, int, error) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	resp := &http.Response{Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Content-Type": {"text/event-stream"}}}
	inputTokens, err := handler.run(resp, c)
	return recorder, c, inputTokens, err
}

func TestClaudeRefusalBeforeOutputIsAnHTTPError(t *testing.T) {
	for _, handler := range refusalHandlers() {
		t.Run(handler.name, func(t *testing.T) {
			recorder, c, inputTokens, err := serveRefusal(t, handler, refusalOpening+refusalEnding)

			require.ErrorIs(t, err, errRefusedBeforeAnswer)
			require.Equal(t, http.StatusBadRequest, recorder.Code)
			require.Contains(t, recorder.Header().Get("Content-Type"), "application/json")
			require.Equal(t, "The model refused this request (reasoning_extraction): Blocked by policy.", gjson.Get(recorder.Body.String(), "error.message").String())
			require.Equal(t, 700, inputTokens)
			require.True(t, ClaudeRefused(c))
		})
	}
}

func TestClaudeRefusalAfterTextKeepsTheText(t *testing.T) {
	for _, handler := range refusalHandlers() {
		t.Run(handler.name, func(t *testing.T) {
			recorder, _, _, err := serveRefusal(t, handler, refusalOpening+refusalText+refusalEnding)

			require.NoError(t, err)
			require.Equal(t, http.StatusOK, recorder.Code)
			body := recorder.Body.String()
			require.Contains(t, body, "partial answer")
			require.Contains(t, body, "content_filter")
			require.NotContains(t, body, `"error":{`)
			if handler.chat {
				require.Equal(t, 1, strings.Count(body, "partial answer"))
			}
			if handler.chat && handler.stream {
				require.Equal(t, 1, strings.Count(body, `"role":"assistant"`))
				require.True(t, strings.HasSuffix(body, "data: [DONE]\n\n"))
			}
		})
	}
}

func TestClaudeRefusalAfterReasoningOnlyIsAnError(t *testing.T) {
	for _, handler := range refusalHandlers() {
		t.Run(handler.name, func(t *testing.T) {
			recorder, _, _, err := serveRefusal(t, handler, refusalOpening+refusalThinking+refusalEnding)

			require.ErrorIs(t, err, errRefusedBeforeAnswer)
			body := recorder.Body.String()
			require.Contains(t, body, "Blocked by policy.")
			require.NotContains(t, body, "content_filter")
			if !handler.stream {
				require.Equal(t, http.StatusBadRequest, recorder.Code)
				return
			}
			require.Equal(t, http.StatusOK, recorder.Code)
			require.NotContains(t, body, "[DONE]")
			if handler.chat {
				require.Contains(t, body, `data: {"error":{`)
			} else {
				require.Equal(t, 1, strings.Count(body, "event: response.failed\n"))
			}
		})
	}
}
