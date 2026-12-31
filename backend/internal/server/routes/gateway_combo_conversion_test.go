//go:build unit

package routes

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type comboTestUpstreamAccount struct {
	name      string
	platform  string
	protocol  string
	responses string
	paths     [3]string
}

func comboTestUpstreamAccounts() []comboTestUpstreamAccount {
	const messages, chat, responses = "/v1/messages", "/v1/chat/completions", "/v1/responses"
	return []comboTestUpstreamAccount{
		{name: "anthropic", platform: service.PlatformAnthropic, paths: [3]string{messages, messages, messages}},
		{name: "openai chat only", platform: service.PlatformOpenAI, responses: "force_chat_completions", paths: [3]string{chat, chat, chat}},
		{name: "openai responses", platform: service.PlatformOpenAI, responses: "force_responses", paths: [3]string{responses, responses, responses}},
		{name: "experiential adaptive", platform: service.PlatformExperiential, protocol: "adaptive", responses: "force_responses", paths: [3]string{messages, chat, responses}},
	}
}

func (u comboTestUpstreamAccount) apply(account *service.Account, model string) {
	account.Platform = u.platform
	account.Extra = map[string]any{}
	if u.responses != "" {
		account.Extra["openai_responses_mode"] = u.responses
	}
	account.Credentials = map[string]any{
		"api_key": "test-key", "base_url": "https://combo-upstream.test", "model_mapping": map[string]any{"house-alias": model},
	}
	if u.protocol != "" {
		account.Credentials["api_protocol"] = u.protocol
		account.Credentials["api_base_urls"] = map[string]any{
			"anthropic": "https://combo-upstream.test", "chat_completions": "https://combo-upstream.test/v1", "responses": "https://combo-upstream.test/v1",
		}
	}
}

func (g *comboTestGateway) serveFirstTargetFrom(upstream comboTestUpstreamAccount, model string) {
	g.groups.groups[comboTestGroupA].Platform = upstream.platform
	upstream.apply(&g.accounts.accounts[0], model)
	g.repo.edit(func(combo *service.ComboModel) { combo.Targets[0].ModelID = "house-alias" })
}

func comboTestSentEffort(body string) string {
	if gjson.Get(body, "thinking.type").String() == "disabled" {
		return "none"
	}
	sent := gjson.GetMany(body, "output_config.effort", "reasoning_effort", "reasoning.effort")
	return sent[0].String() + sent[1].String() + sent[2].String()
}

func TestComboAnswersEveryAPIFromEveryUpstreamProtocol(t *testing.T) {
	for _, upstream := range comboTestUpstreamAccounts() {
		for index, api := range []comboTestAPI{comboTestAPIs()[0], comboTestAPIs()[1], comboTestAPIs()[3]} {
			for _, stream := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s %s stream=%t", upstream.name, api.path, stream), func(t *testing.T) {
					gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusOK, "converted answer" })
					gateway.serveFirstTargetFrom(upstream, "claude-opus-4-5")
					response := gateway.post(api.path, fmt.Sprintf(api.body, stream))

					require.Equal(t, http.StatusOK, response.Code, response.Body.String())
					require.Contains(t, response.Body.String(), "converted answer")
					calls := gateway.upstream.snapshot()
					require.Len(t, calls, 1)
					require.Equal(t, upstream.paths[index], calls[0].path)
					require.Equal(t, "claude-opus-4-5", calls[0].model)
				})
			}
		}
	}
}

func TestComboCountsTokensForOpenAIGroupsWithoutTheDispatchSwitch(t *testing.T) {
	gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusNotFound, "no such endpoint" })
	gateway.serveFirstTargetFrom(comboTestUpstreamAccounts()[1], "deepseek-v4-flash")
	gateway.repo.edit(func(combo *service.ComboModel) { combo.Targets = combo.Targets[:1] })
	response := gateway.post("/v1/messages/count_tokens", fmt.Sprintf(comboTestAPIs()[0].body, false))

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Positive(t, gjson.Get(response.Body.String(), "input_tokens").Int())
}

func TestComboKeepsAClaudeNameServedByAnOpenAIGroup(t *testing.T) {
	gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusOK, "answer" })
	gateway.serveFirstTargetFrom(comboTestUpstreamAccounts()[1], comboTestModelA)
	gateway.accounts.accounts[0].Credentials["model_mapping"] = map[string]any{comboTestModelA: comboTestModelA}
	gateway.repo.edit(func(combo *service.ComboModel) { combo.Targets[0].ModelID = comboTestModelA })
	response := gateway.post("/v1/messages", fmt.Sprintf(comboTestAPIs()[0].body, false))

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	calls := gateway.upstream.snapshot()
	require.Len(t, calls, 1)
	require.Equal(t, comboTestAccount, calls[0].accountID)
	require.Equal(t, comboTestModelA, calls[0].model)
}

func TestDirectRequestsStillFollowTheGroupDispatchSwitch(t *testing.T) {
	gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusOK, "answer" })
	gateway.serveFirstTargetFrom(comboTestUpstreamAccounts()[1], "deepseek-v4-flash")
	response := gateway.post("/v1/messages", `{"model":"house-alias","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`)

	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	require.Empty(t, gateway.upstream.snapshot())
}

func TestComboAlwaysSendsTheFixedEffort(t *testing.T) {
	requests := []struct {
		path, body string
		efforts    []string
	}{
		{"/v1/messages", `{"model":"` + comboTestAlias + `","max_tokens":64%s,"messages":[{"role":"user","content":"hi"}]}`, []string{
			"", `,"output_config":{"effort":"max"}`, `,"output_config":{"effort":"low"}`, `,"thinking":{"type":"disabled"}`,
		}},
		{"/v1/chat/completions", `{"model":"` + comboTestAlias + `"%s,"messages":[{"role":"user","content":"hi"}]}`, []string{
			"", `,"reasoning_effort":"max"`, `,"reasoning":{"effort":"low"}`, `,"reasoning_effort":"none"`,
		}},
		{"/v1/responses", `{"model":"` + comboTestAlias + `"%s,"input":"hi"}`, []string{
			"", `,"reasoning":{"effort":"max"}`, `,"reasoning":{"effort":"low"}`, `,"reasoning":{"effort":"none"}`,
		}},
	}
	for _, upstream := range comboTestUpstreamAccounts() {
		model := "glm-5.4"
		if upstream.platform == service.PlatformAnthropic {
			model = comboTestModelB
		}
		for _, request := range requests {
			for _, asked := range request.efforts {
				t.Run(fmt.Sprintf("%s %s %s", upstream.name, request.path, asked), func(t *testing.T) {
					gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusOK, "answer" })
					gateway.serveFirstTargetFrom(upstream, model)
					gateway.repo.edit(func(combo *service.ComboModel) {
						combo.DefaultEffort = service.ComboEffortLow
						combo.Targets[0].EffortOverride = service.ComboEffortHigh
					})
					response := gateway.post(request.path, fmt.Sprintf(request.body, asked))

					require.Equal(t, http.StatusOK, response.Code, response.Body.String())
					calls := gateway.upstream.snapshot()
					require.Len(t, calls, 1)
					require.Equal(t, "high", gjson.Get(calls[0].body, "output_config.effort").String()+gjson.Get(calls[0].body, "reasoning_effort").String()+gjson.Get(calls[0].body, "reasoning.effort").String(), calls[0].body)
				})
			}
		}
	}
}

func TestComboToolCallsOfModelsThatNeedResponses(t *testing.T) {
	requests := []struct{ path, body string }{
		{"/v1/messages", `{"model":"` + comboTestAlias + `","max_tokens":64,"output_config":{"effort":"high"},"tools":[{"name":"lookup","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/chat/completions", `{"model":"` + comboTestAlias + `","reasoning_effort":"high","tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}],"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/responses", `{"model":"` + comboTestAlias + `","reasoning":{"effort":"high"},"tools":[{"type":"function","name":"lookup","parameters":{"type":"object"}}],"input":"hi"}`},
	}
	accounts := comboTestUpstreamAccounts()
	chatOnly, responses, adaptive := accounts[1], accounts[2], accounts[3]
	const spare = int64(200)
	for _, test := range []struct {
		name, model string
		first       comboTestUpstreamAccount
		second      *comboTestUpstreamAccount
		override    string
		account     int64
		sent        string
		responses   bool
	}{
		{name: "chat only drops reasoning", model: "xpl/gpt-6-luna", first: chatOnly, account: comboTestAccount, sent: "none"},
		{name: "a responses account wins", model: "gpt-6-luna", first: chatOnly, second: &responses, account: spare, sent: "high", responses: true},
		{name: "a responses account wins for a strict model", model: "gpt-6.1-sol", first: chatOnly, second: &responses, account: spare, sent: "high", responses: true},
		{name: "an adaptive account keeps reasoning", model: "gpt-6-luna", first: adaptive, account: comboTestAccount, sent: "high"},
		{name: "a strict model without responses is skipped", model: "gpt-6.1-sol", first: chatOnly, account: comboTestAccount + 1, sent: "high"},
		{name: "a fixed effort goes to the next model", model: "gpt-6-luna", first: chatOnly, override: "high", account: comboTestAccount + 1, sent: "high"},
	} {
		for _, request := range requests {
			t.Run(test.name+" "+request.path, func(t *testing.T) {
				gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusOK, "answer" })
				gateway.serveFirstTargetFrom(test.first, test.model)
				if test.second != nil {
					extra := gateway.accounts.accounts[0]
					extra.ID, extra.Priority = spare, 50
					extra.AccountGroups = []service.AccountGroup{{AccountID: spare, GroupID: comboTestGroupA, Priority: 50}}
					test.second.apply(&extra, test.model)
					gateway.accounts.accounts = append(gateway.accounts.accounts, extra)
				}
				gateway.repo.edit(func(combo *service.ComboModel) { combo.Targets[0].EffortOverride = test.override })
				response := gateway.post(request.path, request.body)

				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				calls := gateway.upstream.snapshot()
				require.Len(t, calls, 1)
				require.Equal(t, test.account, calls[0].accountID)
				require.Equal(t, test.sent, comboTestSentEffort(calls[0].body), calls[0].body)
				require.Contains(t, calls[0].body, "lookup")
				if test.responses {
					require.True(t, strings.HasSuffix(calls[0].path, "/responses"), calls[0].path)
				}
			})
		}
	}
}

func TestComboTriesTheForcedModelFirst(t *testing.T) {
	force := func(combo *service.ComboModel) {
		combo.ForcedGroupID, combo.ForcedModelID = comboTestGroupB, comboTestModelB
	}
	for _, api := range comboTestAPIs() {
		t.Run(api.path, func(t *testing.T) {
			dead := ""
			gateway := newComboTestGateway(t, func(call comboTestCall, _ int) (int, string) {
				if call.model == dead {
					return http.StatusBadRequest, "refused"
				}
				return http.StatusOK, "answer from " + call.model
			})
			gateway.upstream.onCall = func() {
				if len(gateway.upstream.snapshot()) == 1 {
					gateway.repo.edit(force)
				}
			}
			models := func(from int) []string {
				var out []string
				for _, call := range gateway.upstream.snapshot()[from:] {
					out = append(out, call.model)
				}
				return out
			}
			running := gateway.post(api.path, fmt.Sprintf(api.body, true))
			require.Equal(t, http.StatusOK, running.Code)
			require.Contains(t, running.Body.String(), "answer from "+comboTestModelA)
			require.Equal(t, []string{comboTestModelA}, models(0))

			require.Equal(t, http.StatusOK, gateway.post(api.path, fmt.Sprintf(api.body, true)).Code)
			require.Equal(t, []string{comboTestModelB}, models(1))

			dead = comboTestModelB
			fallback := gateway.post(api.path, fmt.Sprintf(api.body, true))
			require.Equal(t, http.StatusOK, fallback.Code)
			require.Contains(t, fallback.Body.String(), "answer from "+comboTestModelA)
			require.Equal(t, []string{comboTestModelB, comboTestModelA}, models(2))

			gateway.repo.edit(func(combo *service.ComboModel) { combo.ForcedGroupID, combo.ForcedModelID = 0, "" })
			require.Equal(t, http.StatusOK, gateway.post(api.path, fmt.Sprintf(api.body, true)).Code)
			require.Equal(t, []string{comboTestModelA}, models(4))
		})
	}
}
