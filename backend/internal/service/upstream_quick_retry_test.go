//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type quickRetryMLAIUpstream struct {
	*mlaiPoolUpstream
	startFailures int
	chatFailures  int
	chatCuts      int
}

func (u *quickRetryMLAIUpstream) Do(req *http.Request, proxyURL string, accountID int64, concurrency int) (*http.Response, error) {
	lost := errors.New("http2: client connection lost")
	if strings.HasSuffix(req.URL.Path, "/chat/completions") {
		if u.chatFailures > 0 {
			u.chatFailures--
			return nil, lost
		}
		if u.chatCuts > 0 {
			u.chatCuts--
			return openAIResetRetryStreamResponse("cut", &openAIChatStreamReadErrorCloser{
				payload: []byte(`data: {"id":"first","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"thought"}}]}` + "\n\n"),
				err:     lost,
			}), nil
		}
	} else if u.startFailures > 0 {
		u.startFailures--
		return nil, lost
	}
	return u.mlaiPoolUpstream.Do(req, proxyURL, accountID, concurrency)
}

func TestUpstreamQuickRetryRecoversMLAI(t *testing.T) {
	for name, upstream := range map[string]*quickRetryMLAIUpstream{
		"chat connection lost": {mlaiPoolUpstream: newMLAIPoolUpstream(), chatFailures: 2},
		"run start lost":       {mlaiPoolUpstream: newMLAIPoolUpstream(), startFailures: 2},
		"cut while reasoning":  {mlaiPoolUpstream: newMLAIPoolUpstream(), chatCuts: 2},
	} {
		t.Run(name, func(t *testing.T) {
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
			account := mlaiPoolAccount(990, "mlai-quick-retry")
			c, rec, body := mlaiPoolContext(t, "sess-quick", "pixis-opus", "hello")
			result, err := ForwardWithUpstreamQuickRetry(c.Request.Context(), c, account, func(ctx context.Context) (*OpenAIForwardResult, error) {
				return svc.ForwardAsChatCompletions(ctx, c, account, body, "", "")
			})
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Equal(t, 1, strings.Count(rec.Body.String(), "PONG"))
			_, chats, _ := upstream.counts()
			require.Equal(t, 1, chats)
			waitMLAIRunReleases(t, svc)
			svc.CloseMLAIRuns()
		})
	}
}

func TestUpstreamQuickRetryDefersTransportCooldown(t *testing.T) {
	for _, tc := range []struct{ failures, calls, cooldowns int }{{2, 3, 0}, {9, 3, 1}} {
		c, _ := newOpenAITransportErrTestContext()
		repo := &openaiTransportAccountRepoStub{}
		svc := &OpenAIGatewayService{accountRepo: repo, cfg: &config.Config{}}
		account := rawChatCompletionsTestAccount()
		calls := 0
		_, err := ForwardWithUpstreamQuickRetry(c.Request.Context(), c, account, func(ctx context.Context) (*OpenAIForwardResult, error) {
			calls++
			if calls <= tc.failures {
				return nil, svc.handleOpenAIUpstreamTransportError(ctx, c, account, errors.New("dial tcp: connection refused"), false)
			}
			return &OpenAIForwardResult{}, nil
		})
		require.Equal(t, tc.cooldowns == 1, err != nil)
		require.Equal(t, tc.calls, calls)
		require.Len(t, repo.tempUnschedCalls, tc.cooldowns)
	}
}

func TestUpstreamQuickRetryEligibility(t *testing.T) {
	pluginErr := &PluginTransportError{Message: "http2: client connection lost", RequestSent: true}
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"bad gateway":         {&UpstreamFailoverError{StatusCode: 502}, true},
		"in-band api error":   {&UpstreamFailoverError{StatusCode: 403, ResponseBody: []byte(`{"error":{"type":"api_error"}}`)}, true},
		"forbidden":           {&UpstreamFailoverError{StatusCode: 403}, false},
		"overloaded":          {&UpstreamFailoverError{StatusCode: 529}, false},
		"rate limited":        {&UpstreamFailoverError{StatusCode: 429}, false},
		"credential failure":  {&UpstreamFailoverError{StatusCode: 502, Stage: GatewayFailureStageAccountAuth}, false},
		"completed or idle":   {&UpstreamFailoverError{StatusCode: 502, SkipQuickRetry: true}, false},
		"handler owned":       {&UpstreamFailoverError{StatusCode: 502, RetryableOnSameAccount: true}, false},
		"plugin already sent": {pluginErr, false},
		"client canceled":     {context.Canceled, false},
	} {
		require.Equal(t, tc.want, upstreamQuickRetryAllowed(tc.err), name)
	}
}

func TestClassifyRawChatLine(t *testing.T) {
	for line, want := range map[string]rawChatLineKind{
		"":            rawChatLinePrelude,
		": keepalive": rawChatLinePrelude,
		`data: {"choices":[{"delta":{"role":"assistant","content":null,"reasoning_content":null,"tool_calls":[]},"finish_reason":null}]}`: rawChatLinePrelude,
		`data: {"choices":[{"delta":{"reasoning_content":"x"}}]}`:                                                                         rawChatLineReasoning,
		`data: {"choices":[{"delta":{"content":"","reasoning":"x"},"finish_reason":""}]}`:                                                 rawChatLineReasoning,
		`data: {"choices":[{"delta":{"reasoning":"x"}},{"delta":{"content":"y"}}]}`:                                                       rawChatLineOutput,
		`data: {"choices":[{"delta":{"content":"y"}}]}`:                                                                                   rawChatLineOutput,
		`data: {"choices":[{"delta":{"refusal":"no"}}]}`:                                                                                  rawChatLineOutput,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0}]}}]}`:                                                                      rawChatLineOutput,
		`data: {"choices":[{"delta":{"reasoning":"x","reasoning_details":[{"signature":"s"}]}}]}`:                                         rawChatLineOutput,
		`data: {"choices":[{"delta":{"reasoning_content":"x"},"finish_reason":"length"}]}`:                                                rawChatLineOutput,
		`data: {"choices":[{"delta":{"reasoning_content":"x"}}],"usage":{"completion_tokens":1}}`:                                         rawChatLineOutput,
		`data: {"error":{"message":"broke"}}`:                                                                                             rawChatLineOutput,
		"data: [DONE]":                                                                                                                    rawChatLineOutput,
	} {
		require.Equal(t, want, classifyRawChatLine(line), line)
	}
}
