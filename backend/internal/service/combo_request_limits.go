package service

import (
	"slices"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ComboToolLimit is what an account loses on tool calls of a model that needs the Responses API for them.
type ComboToolLimit int

const (
	ComboToolsWithoutReasoning ComboToolLimit = iota + 1
	ComboToolsRefused
)

func (c *ComboTargetCandidate) recordToolLimits(account *Account, model string) {
	if !toolCallsNeedResponses(model) || !account.IsOpenAICompatible() ||
		resolveUpstreamProtocol(account, APIProtocolResponses, model, nil) != APIProtocolChatCompletions {
		return
	}
	limit := ComboToolsWithoutReasoning
	if openai.RequiresResponsesForToolCalls(model) {
		limit = ComboToolsRefused
	}
	for _, endpoint := range c.Endpoints {
		if resolveUpstreamProtocol(account, comboInboundProtocol(endpoint), model, nil) != APIProtocolChatCompletions {
			continue
		}
		if c.ToolLimits == nil {
			c.ToolLimits = make(map[string]map[int64]ComboToolLimit, len(c.Endpoints))
		}
		if c.ToolLimits[endpoint] == nil {
			c.ToolLimits[endpoint] = make(map[int64]ComboToolLimit)
		}
		c.ToolLimits[endpoint][account.ID] = limit
	}
}

// splitComboToolAccounts keeps the accounts that reason during tool calls, or else those that answer them without reasoning.
func splitComboToolAccounts(ready []int64, limits map[int64]ComboToolLimit) (usable, avoided []int64, losesReasoning bool) {
	limit := ComboToolLimit(0)
	if !slices.ContainsFunc(ready, func(accountID int64) bool { return limits[accountID] == limit }) {
		limit, losesReasoning = ComboToolsWithoutReasoning, true
	}
	for _, accountID := range ready {
		if limits[accountID] == limit {
			usable = append(usable, accountID)
		} else {
			avoided = append(avoided, accountID)
		}
	}
	return usable, avoided, losesReasoning
}

// AlwaysReasons reports whether a model of the entry refuses requests that switch reasoning off.
func (e ComboPlanEntry) AlwaysReasons() bool {
	return slices.ContainsFunc(e.UpstreamModels, func(model string) bool {
		return openai.ValidateGPT61ReasoningEffort(model, ComboEffortNone) != nil
	})
}

// RelaxClaudeRequest drops the sampling and thinking settings that a Claude 5.5 or later model refuses.
func RelaxClaudeRequest(body []byte, model string) ([]byte, error) {
	if validateClaude55Request(body, model) == nil {
		return body, nil
	}
	refused := []string{"temperature", "top_p", "top_k", "thinking"}
	if mode := gjson.GetBytes(body, "thinking.type").String(); mode == "enabled" || mode == "adaptive" {
		refused[3] = "thinking.budget_tokens"
		adaptive, err := sjson.SetBytes(body, "thinking.type", "adaptive")
		if err != nil {
			return nil, err
		}
		body = adaptive
	}
	for _, field := range refused {
		trimmed, err := sjson.DeleteBytes(body, field)
		if err != nil {
			return nil, err
		}
		body = trimmed
	}
	return body, nil
}
