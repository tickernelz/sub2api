//go:build unit

package handler

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	reasoningCutChat = `data: {"id":"first","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":null,"reasoning_content":""},"finish_reason":null}]}` + "\n\n" +
		`data: {"id":"first","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"reasoning_content":"thought-one"},"finish_reason":null}]}` + "\n\n"
	reasoningDoneChat = `data: {"id":"second","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"thought-two"},"finish_reason":null}]}` + "\n\n" +
		`data: {"id":"second","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"content":"quick-ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}` + "\n\ndata: [DONE]\n\n"
	reasoningToolChat = `data: {"id":"first","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run","arguments":"{"}}]},"finish_reason":null}]}` + "\n\n"
	reasoningTextChat = `data: {"id":"first","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"content":"partial"},"finish_reason":null}]}` + "\n\n"

	reasoningCutAnthropic = `event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg_first","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"usage":{"input_tokens":900,"output_tokens":1}}}` + "\n\n" +
		`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}` + "\n\n" +
		`event: ping` + "\n" + `data: {"type":"ping"}` + "\n\n" +
		`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"thought-one"}}` + "\n\n"
	reasoningDoneAnthropic = `event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg_second","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"usage":{"input_tokens":3,"output_tokens":1}}}` + "\n\n" +
		`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}` + "\n\n" +
		`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"thought-two"}}` + "\n\n" +
		`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}` + "\n\n" +
		`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}` + "\n\n" +
		`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"quick-ok"}}` + "\n\n" +
		`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":1}` + "\n\n" +
		`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}` + "\n\n" +
		`event: message_stop` + "\n" + `data: {"type":"message_stop"}` + "\n\n"
	reasoningTextAnthropic = `event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"partial"}}` + "\n\n"
	reasoningToolAnthropic = `event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"run","input":{}}}` + "\n\n"

	reasoningCutResponses = `data: {"type":"response.created","response":{"id":"resp_first","object":"response","model":"gpt-5.4","status":"in_progress","output":[]}}` + "\n\n" +
		`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"rs_1","type":"reasoning","summary":[]}}` + "\n\n" +
		`data: {"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"summary_index":0,"delta":"thought-one"}` + "\n\n"
	reasoningDoneResponses = `data: {"type":"response.created","response":{"id":"resp_second","object":"response","model":"gpt-5.4","status":"in_progress","output":[]}}` + "\n\n" +
		`data: {"type":"response.reasoning_summary_text.delta","item_id":"rs_2","output_index":0,"summary_index":0,"delta":"thought-two"}` + "\n\n" +
		`data: {"type":"response.output_text.delta","item_id":"msg_2","output_index":1,"content_index":0,"delta":"quick-ok"}` + "\n\n" +
		`data: {"type":"response.completed","response":{"id":"resp_second","object":"response","model":"gpt-5.4","status":"completed","output":[{"id":"msg_2","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"done","annotations":[]}]}],"usage":{"input_tokens":3,"output_tokens":1,"total_tokens":4}}}` + "\n\n"
	reasoningTextResponses = `data: {"type":"response.output_text.delta","item_id":"msg_1","output_index":1,"content_index":0,"delta":"partial"}` + "\n\n"
	reasoningToolResponses = `data: {"type":"response.output_item.added","output_index":1,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"run","arguments":""}}` + "\n\n"

	reasoningCutGemini  = `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"thought-one","thought":true}]}}]}` + "\n\n"
	reasoningDoneGemini = `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"thought-two","thought":true}]}}]}` + "\n\n" +
		`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"quick-ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":1,"totalTokenCount":4}}` + "\n\n"
	reasoningTextGemini = `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"partial"}]}}]}` + "\n\n"
	reasoningToolGemini = `data: {"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"run","args":{}}}]}}]}` + "\n\n"
)

type reasoningReplayRoute struct {
	quickRetryRoute
	cut, text, tool string
}

func reasoningReplayRoutes() []reasoningReplayRoute {
	return reasoningReplayRoutesWithAccounts(1)
}

func reasoningAccounts(count int, responsesSupported bool) []service.Account {
	accounts := preContentAccounts(count)
	for i := range accounts {
		accounts[i].Extra = map[string]any{"openai_responses_supported": responsesSupported}
	}
	return accounts
}

func reasoningReplayRoutesWithAccounts(count int) []reasoningReplayRoute {
	custom := reasoningAccounts(count, false)
	responses := reasoningAccounts(count, true)
	const sse = "text/event-stream"
	const chat = `{"model":"gpt-5.4","messages":[{"role":"user","content":"hello"}],"stream":true}`
	chatHandler := func(h *GatewayHandler) gin.HandlerFunc { return h.ChatCompletions }
	return []reasoningReplayRoute{
		{quickRetryOpenAIRoute("chat raw custom base url", "/v1/chat/completions", chat, sse, reasoningDoneChat, custom...), reasoningCutChat, reasoningTextChat, reasoningToolChat},
		{quickRetryOpenAIRoute("messages through chat upstream", "/v1/messages", `{"model":"gpt-5.4","max_tokens":32,"messages":[{"role":"user","content":"hello"}],"stream":true}`, sse, reasoningDoneChat, custom...), reasoningCutChat, reasoningTextChat, reasoningToolChat},
		{quickRetryOpenAIRoute("responses through chat upstream", "/v1/responses", `{"model":"gpt-5.4","input":"hello","stream":true}`, sse, reasoningDoneChat, custom...), reasoningCutChat, reasoningTextChat, reasoningToolChat},
		{quickRetryOpenAIRoute("chat through responses upstream", "/v1/chat/completions", chat, sse, reasoningDoneResponses, responses...), reasoningCutResponses, reasoningTextResponses, reasoningToolResponses},
		{quickRetryGatewayRouteWithAccounts(count, "chat through anthropic upstream", service.PlatformAnthropic, "/v1/chat/completions", "/v1/chat/completions",
			`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hello"}],"stream":true}`, reasoningDoneAnthropic, chatHandler), reasoningCutAnthropic, reasoningTextAnthropic, reasoningToolAnthropic},
		{quickRetryGatewayRouteWithAccounts(count, "chat through gemini upstream", service.PlatformGemini, "/v1/chat/completions", "/v1/chat/completions",
			`{"model":"gemini-2.5-flash","messages":[{"role":"user","content":"hello"}],"stream":true}`, reasoningDoneGemini, chatHandler), reasoningCutGemini, reasoningTextGemini, reasoningToolGemini},
	}
}

func reasoningCutResponse(body string, err error) *http.Response {
	resp := quickRetryHTTPResponse(http.StatusOK, "text/event-stream", "")
	resp.Body = io.NopCloser(&cutReader{reader: strings.NewReader(body), err: err})
	return resp
}

func requireSingleReply(t *testing.T, body string) {
	t.Helper()
	ids := map[string]bool{}
	counts := map[string]int{}
	for _, match := range regexp.MustCompile(`(?m)^data: (\{.*\})$`).FindAllStringSubmatch(body, -1) {
		event := gjson.Parse(match[1])
		require.False(t, event.Get("error").Exists(), body)
		counts[event.Get("type").String()]++
		for _, path := range []string{"id", "response.id", "message.id"} {
			if id := event.Get(path).String(); id != "" {
				ids[id] = true
			}
		}
		if event.Get("choices.0.delta.role").Exists() {
			counts["role"]++
		}
		if event.Get("content_block.type").String() == "thinking" {
			counts["thinking"]++
		}
	}
	require.Len(t, ids, 1, body)
	for _, name := range []string{"role", "thinking", "message_start", "message_stop", "response.created", "response.completed"} {
		require.LessOrEqual(t, counts[name], 1, "%s: %s", name, body)
	}
	require.LessOrEqual(t, strings.Count(body, "[DONE]"), 1)
}

func TestReasoningReplayContinuesTheSameResponse(t *testing.T) {
	for _, route := range reasoningReplayRoutes() {
		for name, failure := range map[string]error{"reset": io.ErrUnexpectedEOF, "clean end": io.EOF} {
			t.Run(route.name+"/"+name, func(t *testing.T) {
				upstream := &quickRetryUpstream{}
				upstream.respond = func(call int) (*http.Response, error) {
					switch call {
					case 1:
						return reasoningCutResponse(route.cut, failure), nil
					case 2:
						return quickRetryHTTPResponse(http.StatusBadGateway, "application/json", `{"error":{"message":"broke","type":"server_error"}}`), nil
					default:
						return quickRetryHTTPResponse(http.StatusOK, route.contentType, route.success), nil
					}
				}
				body := route.serve(t, upstream).Body.String()
				require.Equal(t, 3, upstream.hits, body)
				require.Equal(t, upstream.bodies[0], upstream.bodies[2])
				require.Contains(t, body, "thought-one")
				require.Contains(t, body, "thought-two")
				require.Contains(t, body, "quick-ok")
				requireSingleReply(t, body)
			})
		}
	}
}

func TestReasoningReplayStopsAfterVisibleOutput(t *testing.T) {
	for _, route := range reasoningReplayRoutes() {
		for name, output := range map[string]string{"text": route.text, "tool": route.tool} {
			t.Run(route.name+"/"+name, func(t *testing.T) {
				upstream := &quickRetryUpstream{respond: func(int) (*http.Response, error) {
					return reasoningCutResponse(route.cut+output, io.ErrUnexpectedEOF), nil
				}}
				body := route.serve(t, upstream).Body.String()
				require.Equal(t, 1, upstream.hits, body)
				require.NotContains(t, body, "[DONE]")
			})
		}
	}
}

func TestReasoningReplayIsBoundedAndEndsWithOneError(t *testing.T) {
	for _, route := range reasoningReplayRoutes() {
		for name, tc := range map[string]struct {
			hits int
			next func() *http.Response
		}{
			"cut again": {3, func() *http.Response { return reasoningCutResponse(route.cut, io.ErrUnexpectedEOF) }},
			"rate limited": {2, func() *http.Response {
				return quickRetryHTTPResponse(http.StatusTooManyRequests, "application/json", `{"error":{"message":"slow down","type":"rate_limit_error"}}`)
			}},
			"rejected": {2, func() *http.Response {
				return quickRetryHTTPResponse(http.StatusBadRequest, "application/json", `{"error":{"message":"rejected","type":"invalid_request_error"}}`)
			}},
		} {
			t.Run(route.name+"/"+name, func(t *testing.T) {
				upstream := &quickRetryUpstream{}
				upstream.respond = func(call int) (*http.Response, error) {
					if call == 1 {
						return reasoningCutResponse(route.cut, io.ErrUnexpectedEOF), nil
					}
					return tc.next(), nil
				}
				body := route.serve(t, upstream).Body.String()
				require.Equal(t, tc.hits, upstream.hits, body)
				failures := 0
				for _, line := range strings.Split(body, "\n") {
					require.False(t, strings.HasPrefix(line, "{"), body)
					if payload, ok := strings.CutPrefix(line, "data: "); ok && (gjson.Get(payload, "error").IsObject() || gjson.Get(payload, "response.error").IsObject()) {
						failures++
					}
				}
				require.Equal(t, 1, failures, body)
				require.NotContains(t, body, "[DONE]")
			})
		}
	}
}

func TestReasoningReplaySkipsHostedTools(t *testing.T) {
	custom := preContentAccounts(1)[0]
	custom.Extra = map[string]any{"openai_responses_supported": false}
	route := quickRetryOpenAIRoute("hosted", "/v1/chat/completions", `{"model":"gpt-5.4","web_search_options":{},"messages":[{"role":"user","content":"hello"}],"stream":true}`, "text/event-stream", reasoningDoneChat, custom)
	upstream := &quickRetryUpstream{respond: func(int) (*http.Response, error) {
		return reasoningCutResponse(reasoningCutChat, io.ErrUnexpectedEOF), nil
	}}
	route.serve(t, upstream)
	require.Equal(t, 1, upstream.hits)
}
