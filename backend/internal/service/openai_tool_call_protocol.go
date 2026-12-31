package service

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
)

func toolCallsNeedResponses(model string) bool {
	return openai.IsGPT6SolOrLunaModelSpelling(model) || openai.RequiresResponsesForToolCalls(model)
}

// toolCallProtocol moves tool calls that Chat Completions refuses to Responses when the account offers it.
func (s *OpenAIGatewayService) toolCallProtocol(ctx context.Context, account *Account, protocol, routingModel string, body []byte, defaultMappedModel string) string {
	if protocol != APIProtocolChatCompletions || !chatCompletionsRefusesTools(resolveMappedUpstreamModel(account, body, defaultMappedModel), body) {
		return protocol
	}
	return s.resolveUpstreamProtocolFor(ctx, account, APIProtocolResponses, routingModel)
}

func chatCompletionsRefusesTools(model string, body []byte) bool {
	if !toolCallsNeedResponses(model) || len(gjson.GetBytes(body, "tools").Array()) == 0 && len(gjson.GetBytes(body, "functions").Array()) == 0 {
		return false
	}
	return openai.RequiresResponsesForToolCalls(model) ||
		gjson.GetBytes(body, "reasoning_effort").String() != ComboEffortNone && gjson.GetBytes(body, "thinking.type").String() != "disabled"
}
