package handler

import (
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func buildComboAttemptBody(originalBody []byte, endpoint string, entry service.ComboPlanEntry, combo *service.ComboModel) ([]byte, error) {
	body := append([]byte(nil), originalBody...)
	modelID := strings.TrimSpace(entry.Target.ModelID)
	if modelID == "" {
		return body, nil
	}
	next, err := sjson.SetBytes(body, "model", modelID)
	if err != nil {
		return nil, err
	}
	body = next
	if combo != nil && strings.TrimSpace(combo.SystemInstruction) != "" {
		body, err = mergeComboSystemInstruction(body, endpoint, strings.TrimSpace(combo.SystemInstruction))
		if err != nil {
			return nil, err
		}
	}
	body, err = applyComboEffort(body, endpoint, entry.Effort)
	if err != nil {
		return nil, err
	}
	return body, nil
}

func mergeComboSystemInstruction(body []byte, endpoint string, instruction string) ([]byte, error) {
	switch endpoint {
	case service.CompositeRouteEndpointMessages, service.CompositeRouteEndpointCountTokens:
		return mergeAnthropicSystemInstruction(body, instruction)
	case service.CompositeRouteEndpointChatCompletions:
		return mergeChatSystemInstruction(body, instruction)
	case service.CompositeRouteEndpointResponses:
		return mergeResponsesInstruction(body, instruction)
	default:
		return body, nil
	}
}

func mergeAnthropicSystemInstruction(body []byte, instruction string) ([]byte, error) {
	system := gjson.GetBytes(body, "system")
	switch {
	case !system.Exists() || system.Type == gjson.Null:
		return sjson.SetBytes(body, "system", instruction)
	case system.IsArray():
		block, err := sjson.Set("", "type", "text")
		if err != nil {
			return nil, err
		}
		block, err = sjson.Set(block, "text", instruction)
		if err != nil {
			return nil, err
		}
		return prependJSONArrayItem(body, "system", block)
	case system.Type == gjson.String:
		combined := instruction
		if existing := strings.TrimSpace(system.String()); existing != "" {
			combined = instruction + "\n\n" + existing
		}
		return sjson.SetBytes(body, "system", combined)
	default:
		return body, nil
	}
}

func mergeChatSystemInstruction(body []byte, instruction string) ([]byte, error) {
	if !gjson.GetBytes(body, "messages").IsArray() {
		return body, nil
	}
	message, err := sjson.Set("", "role", "system")
	if err != nil {
		return nil, err
	}
	message, err = sjson.Set(message, "content", instruction)
	if err != nil {
		return nil, err
	}
	return prependJSONArrayItem(body, "messages", message)
}

func mergeResponsesInstruction(body []byte, instruction string) ([]byte, error) {
	instructions := gjson.GetBytes(body, "instructions")
	if instructions.Type == gjson.String && strings.TrimSpace(instructions.String()) != "" {
		combined := strings.TrimSpace(instructions.String()) + "\n\n" + instruction
		return sjson.SetBytes(body, "instructions", combined)
	}
	if instructions.Exists() && instructions.Type != gjson.Null && instructions.Type != gjson.String {
		return body, nil
	}
	return sjson.SetBytes(body, "instructions", instruction)
}

func prependJSONArrayItem(body []byte, path string, rawItem string) ([]byte, error) {
	array := gjson.GetBytes(body, path)
	if !array.IsArray() {
		return body, nil
	}
	items := array.Array()
	parts := make([]string, 0, len(items)+1)
	parts = append(parts, rawItem)
	for _, item := range items {
		parts = append(parts, item.Raw)
	}
	return sjson.SetRawBytes(body, path, []byte("["+strings.Join(parts, ",")+"]"))
}

func applyComboEffort(body []byte, endpoint string, effort service.ComboEffortDecision) ([]byte, error) {
	level := strings.ToLower(strings.TrimSpace(effort.Effective))
	if level == "" && !effort.Omitted {
		return body, nil
	}
	if effort.Omitted {
		level = ""
	}
	switch endpoint {
	case service.CompositeRouteEndpointMessages:
		if level == service.ComboEffortMinimal {
			level = ""
		}
		if level == "" {
			return sjson.DeleteBytes(body, "output_config.effort")
		}
		return sjson.SetBytes(body, "output_config.effort", level)
	case service.CompositeRouteEndpointCountTokens:
		return body, nil
	case service.CompositeRouteEndpointChatCompletions:
		body, err := applyOpenAIComboEffortField(body, "reasoning_effort", "reasoning.effort", level)
		return body, err
	case service.CompositeRouteEndpointResponses:
		return applyOpenAIComboEffortField(body, "reasoning.effort", "reasoning_effort", level)
	default:
		return body, nil
	}
}

func applyOpenAIComboEffortField(body []byte, primaryPath, secondaryPath, level string) ([]byte, error) {
	if level == "" {
		body, err := sjson.DeleteBytes(body, primaryPath)
		if err != nil {
			return nil, err
		}
		return sjson.DeleteBytes(body, secondaryPath)
	}
	if gjson.GetBytes(body, secondaryPath).Exists() && !gjson.GetBytes(body, primaryPath).Exists() {
		return sjson.SetBytes(body, secondaryPath, level)
	}
	body, err := sjson.DeleteBytes(body, secondaryPath)
	if err != nil {
		return nil, err
	}
	return sjson.SetBytes(body, primaryPath, level)
}

func comboRequestedEffort(body []byte, endpoint string) string {
	paths := []string{"reasoning_effort", "reasoning.effort"}
	switch endpoint {
	case service.CompositeRouteEndpointMessages, service.CompositeRouteEndpointCountTokens:
		paths = []string{"output_config.effort"}
	case service.CompositeRouteEndpointResponses:
		paths = []string{"reasoning.effort", "reasoning_effort"}
	}
	for _, path := range paths {
		if value := strings.TrimSpace(gjson.GetBytes(body, path).String()); value != "" {
			return value
		}
	}
	return ""
}
