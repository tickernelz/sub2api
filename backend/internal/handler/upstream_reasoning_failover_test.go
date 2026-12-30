//go:build unit

package handler

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func requireSingleStreamError(t *testing.T, body string) {
	t.Helper()
	failures := 0
	for _, line := range strings.Split(body, "\n") {
		require.False(t, strings.HasPrefix(line, "{"), body)
		if payload, ok := strings.CutPrefix(line, "data: "); ok && (gjson.Get(payload, "error").IsObject() || gjson.Get(payload, "response.error").IsObject()) {
			failures++
		}
	}
	require.Equal(t, 1, failures, body)
	require.NotContains(t, body, "[DONE]")
}

func TestReasoningFailoverContinuesOnTheNextAccount(t *testing.T) {
	for _, route := range reasoningReplayRoutesWithAccounts(2) {
		for name, tc := range map[string]struct {
			first int
			next  func() *http.Response
		}{
			"cut every time": {3, func() *http.Response { return reasoningCutResponse(route.cut, io.ErrUnexpectedEOF) }},
			"then rate limited": {2, func() *http.Response {
				return quickRetryHTTPResponse(http.StatusTooManyRequests, "application/json", `{"error":{"message":"slow down","type":"rate_limit_error"}}`)
			}},
		} {
			t.Run(route.name+"/"+name, func(t *testing.T) {
				upstream := &quickRetryUpstream{}
				upstream.respond = func(call int) (*http.Response, error) {
					switch {
					case call == 1:
						return reasoningCutResponse(route.cut, io.ErrUnexpectedEOF), nil
					case call <= tc.first:
						return tc.next(), nil
					default:
						return quickRetryHTTPResponse(http.StatusOK, "text/event-stream", route.success), nil
					}
				}
				body := route.serve(t, upstream).Body.String()
				require.Len(t, upstream.served, tc.first+1, body)
				require.Equal(t, upstream.served[0], upstream.served[tc.first-1])
				require.NotEqual(t, upstream.served[0], upstream.served[tc.first])
				require.Contains(t, body, "thought-two")
				require.Contains(t, body, "quick-ok")
				requireSingleReply(t, body)
			})
		}
	}
}

func TestReasoningFailoverEndsWithOneErrorWhenEveryAccountFails(t *testing.T) {
	for _, route := range reasoningReplayRoutesWithAccounts(2) {
		t.Run(route.name, func(t *testing.T) {
			upstream := &quickRetryUpstream{respond: func(int) (*http.Response, error) {
				return reasoningCutResponse(route.cut, io.ErrUnexpectedEOF), nil
			}}
			body := route.serve(t, upstream).Body.String()
			require.Equal(t, 6, upstream.hits, body)
			requireSingleStreamError(t, body)
		})
	}
}

func TestStreamsCutBeforeOutputMoveToTheNextAccount(t *testing.T) {
	for _, count := range []int{1, 2} {
		for _, route := range reasoningReplayRoutesWithAccounts(count) {
			t.Run(route.name+map[int]string{1: "/no other account", 2: "/next account"}[count], func(t *testing.T) {
				upstream := &quickRetryUpstream{}
				upstream.respond = func(int) (*http.Response, error) {
					if len(upstream.served) > 0 && upstream.served[0] != upstream.served[len(upstream.served)-1] {
						return quickRetryHTTPResponse(http.StatusOK, "text/event-stream", route.success), nil
					}
					return reasoningCutResponse("", io.ErrUnexpectedEOF), nil
				}
				rec := route.serve(t, upstream)
				if count == 1 {
					if rec.Code == http.StatusOK {
						requireSingleStreamError(t, rec.Body.String())
						return
					}
					require.Equal(t, http.StatusBadGateway, rec.Code, rec.Body.String())
					require.True(t, gjson.Get(rec.Body.String(), "error").IsObject(), rec.Body.String())
					return
				}
				require.Contains(t, rec.Body.String(), "quick-ok")
				requireSingleReply(t, rec.Body.String())
			})
		}
	}
}

func TestReasoningFailoverStopsAfterVisibleOutputFromTheNextAccount(t *testing.T) {
	for _, route := range reasoningReplayRoutesWithAccounts(3) {
		for name, output := range map[string]string{"text": route.text, "tool": route.tool} {
			t.Run(route.name+"/"+name, func(t *testing.T) {
				upstream := &quickRetryUpstream{}
				upstream.respond = func(call int) (*http.Response, error) {
					if call <= 3 {
						return reasoningCutResponse(route.cut, io.ErrUnexpectedEOF), nil
					}
					return reasoningCutResponse(route.cut+output, io.ErrUnexpectedEOF), nil
				}
				body := route.serve(t, upstream).Body.String()
				require.Equal(t, 4, upstream.hits, body)
				require.NotContains(t, body, "[DONE]")
			})
		}
	}
}

func TestReasoningFailoverAcrossUpstreamProtocols(t *testing.T) {
	const chat = `{"model":"gpt-5.4","messages":[{"role":"user","content":"hello"}],"stream":true}`
	for name, tc := range map[string]struct {
		responsesFirst bool
		cut, success   string
	}{
		"chat then responses": {false, reasoningCutChat, reasoningDoneResponses},
		"responses then chat": {true, reasoningCutResponses, reasoningDoneChat},
	} {
		t.Run(name, func(t *testing.T) {
			accounts := reasoningAccounts(2, tc.responsesFirst)
			accounts[1].Extra = map[string]any{"openai_responses_supported": !tc.responsesFirst}
			upstream := &quickRetryUpstream{}
			upstream.respond = func(call int) (*http.Response, error) {
				if call <= 3 {
					return reasoningCutResponse(tc.cut, io.ErrUnexpectedEOF), nil
				}
				return quickRetryHTTPResponse(http.StatusOK, "text/event-stream", tc.success), nil
			}
			body := quickRetryOpenAIRoute(name, "/v1/chat/completions", chat, "text/event-stream", "", accounts...).serve(t, upstream).Body.String()
			require.Equal(t, 4, upstream.hits, body)
			require.Contains(t, body, "quick-ok")
			requireSingleReply(t, body)
		})
	}
}

func TestReasoningFailoverSkipsAccountsThatCannotContinue(t *testing.T) {
	for path, request := range map[string]string{
		"/v1/messages":  `{"model":"gpt-5.4","max_tokens":32,"messages":[{"role":"user","content":"hello"}],"stream":true}`,
		"/v1/responses": `{"model":"gpt-5.4","input":"hello","stream":true}`,
	} {
		for _, count := range []int{2, 3} {
			t.Run(path+map[int]string{2: "/none left", 3: "/third account"}[count], func(t *testing.T) {
				accounts := reasoningAccounts(count, false)
				accounts[1].Extra = map[string]any{"openai_responses_supported": true}
				upstream := &quickRetryUpstream{}
				upstream.respond = func(call int) (*http.Response, error) {
					if call <= 3 {
						return reasoningCutResponse(reasoningCutChat, io.ErrUnexpectedEOF), nil
					}
					return quickRetryHTTPResponse(http.StatusOK, "text/event-stream", reasoningDoneChat), nil
				}
				body := quickRetryOpenAIRoute(path, path, request, "text/event-stream", "", accounts...).serve(t, upstream).Body.String()
				require.NotContains(t, upstream.served, accounts[1].ID)
				if count == 2 {
					require.Equal(t, 3, upstream.hits, body)
					requireSingleStreamError(t, body)
					return
				}
				require.Equal(t, 4, upstream.hits, body)
				require.Contains(t, body, "quick-ok")
				requireSingleReply(t, body)
			})
		}
	}
}

func TestReasoningFailoverInsideCompositePool(t *testing.T) {
	for name, tc := range map[string]struct {
		path, request string
		serve         func(*GatewayHandler) gin.HandlerFunc
	}{
		"messages":  {"/v1/messages", `{"model":"my-model","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hello"}]}`, func(h *GatewayHandler) gin.HandlerFunc { return h.Messages }},
		"responses": {"/v1/responses", `{"model":"my-model","stream":true,"input":"hello"}`, func(h *GatewayHandler) gin.HandlerFunc { return h.Responses }},
		"chat":      {"/v1/chat/completions", `{"model":"my-model","stream":true,"messages":[{"role":"user","content":"hello"}]}`, func(h *GatewayHandler) gin.HandlerFunc { return h.ChatCompletions }},
	} {
		serve := func(t *testing.T, accounts ...*service.Account) (*compositePoolMessagesHarness, string) {
			h := newCompositePoolMessagesHarness(t, accounts)
			h.openAIUpstream.respond = func(_ compositePoolUpstreamCall, index int) *http.Response {
				if index < 3 {
					return reasoningCutResponse(reasoningCutChat, io.ErrUnexpectedEOF)
				}
				return quickRetryHTTPResponse(http.StatusOK, "text/event-stream", reasoningDoneChat)
			}
			c, rec := h.newRequest(t, tc.path, tc.request, service.PlatformAnthropic, service.PlatformKimi)
			tc.serve(h.handler)(c)
			return h, rec.Body.String()
		}
		t.Run(name+"/next account", func(t *testing.T) {
			h, body := serve(t, poolKimiAccount(43101, 41011, 0), poolKimiAccount(43102, 41011, 5))
			calls := h.openAIUpstream.snapshot()
			require.Len(t, calls, 4, body)
			require.EqualValues(t, 43102, calls[3].AccountID)
			require.Contains(t, body, "quick-ok")
			requireSingleReply(t, body)
			require.Len(t, h.usageRepo.snapshot(), 1)
		})
		if name == "chat" {
			continue
		}
		t.Run(name+"/only a native account left", func(t *testing.T) {
			h, body := serve(t, poolKimiAccount(43201, 41011, 0), poolAnthropicAccount(43202, 41011, 5))
			require.Len(t, h.openAIUpstream.snapshot(), 3, body)
			require.Empty(t, h.gwUpstream.snapshot())
			requireSingleStreamError(t, body)
		})
	}
}

func TestRawChatStreamDroppedMidEventStillContinues(t *testing.T) {
	for name, tail := range map[string]string{
		"inside a line":         `data: {"id":"first","choices":[{"index":0,"delta":{"reasoning_content":"lost`,
		"before the blank line": strings.TrimSuffix(reasoningCutChat[strings.LastIndex(reasoningCutChat, "data: "):], "\n"),
	} {
		t.Run(name, func(t *testing.T) {
			route := reasoningReplayRoutesWithAccounts(2)[0]
			upstream := &quickRetryUpstream{}
			upstream.respond = func(call int) (*http.Response, error) {
				if call <= 3 {
					return reasoningCutResponse(reasoningCutChat+tail, io.ErrUnexpectedEOF), nil
				}
				return quickRetryHTTPResponse(http.StatusOK, "text/event-stream", route.success), nil
			}
			body := route.serve(t, upstream).Body.String()
			require.Equal(t, 4, upstream.hits, body)
			require.NotContains(t, body, "lost")
			requireSingleReply(t, body)
			for _, event := range strings.Split(strings.TrimSpace(body), "\n\n") {
				require.LessOrEqual(t, strings.Count(event, "data: "), 1, body)
			}
		})
	}
}

func TestRawChatStreamResetsBeforeOutputMoveToTheNextAccount(t *testing.T) {
	const role = `data: {"id":"first","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}` + "\n\n"
	for _, count := range []int{1, 2} {
		upstream := &quickRetryUpstream{}
		upstream.respond = func(call int) (*http.Response, error) {
			if call <= 4 {
				return reasoningCutResponse(role, io.ErrUnexpectedEOF), nil
			}
			return quickRetryHTTPResponse(http.StatusOK, "text/event-stream", reasoningDoneChat), nil
		}
		rec := reasoningReplayRoutesWithAccounts(count)[0].serve(t, upstream)
		if count == 1 {
			require.Equal(t, 4, upstream.hits)
			require.Equal(t, http.StatusBadGateway, rec.Code)
			require.Equal(t, service.OpenAIUpstreamStreamReadErrorCode, gjson.Get(rec.Body.String(), "error.code").String(), rec.Body.String())
			continue
		}
		require.Equal(t, 5, upstream.hits)
		require.NotEqual(t, upstream.served[0], upstream.served[4])
		requireSingleReply(t, rec.Body.String())
	}
}
