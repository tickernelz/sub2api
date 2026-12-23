package mlai

import (
	"net/http"
	"net/url"
	"strings"
)

const (
	GatewayMainModel  = "main"
	GatewayChatPath   = "/chat/completions"
	gatewayTimeoutMax = 280
)

func ChatCompletionsURL(gateway string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(gateway), "/")
	if trimmed == "" {
		return "", &Error{Status: http.StatusBadGateway, Code: "gateway_missing", Message: "run has no gateway"}
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return "", &Error{Status: http.StatusBadGateway, Code: "gateway_invalid", Message: "run gateway is not an https url"}
	}
	if strings.HasSuffix(trimmed, GatewayChatPath) {
		return trimmed, nil
	}
	return trimmed + GatewayChatPath, nil
}

func (c *Client) ApplyGatewayHeaders(header http.Header, runToken string, caps StartCaps, stream bool) {
	if header == nil {
		return
	}
	header.Set("User-Agent", EngineUserAgent)
	header.Set("Content-Type", "application/json")
	header.Set("Authorization", "Bearer "+strings.TrimSpace(runToken))
	if stream {
		header.Set("Accept", "text/event-stream")
	} else {
		header.Set("Accept", "application/json")
	}
	for key, value := range caps.Headers {
		if strings.TrimSpace(key) == "" {
			continue
		}
		header.Set(key, value)
	}
}

func ApplyGatewayBody(body []byte, caps StartCaps) []byte {
	if len(body) == 0 {
		return body
	}
	updated := body
	if !caps.ReasoningField {
		updated = removeJSONField(updated, "include_reasoning")
	}
	return updated
}

func ClampEffort(efforts []string, requested string) string {
	requested = strings.ToLower(strings.TrimSpace(requested))
	if len(efforts) == 0 {
		return ""
	}
	for _, effort := range efforts {
		if strings.ToLower(effort) == requested {
			return effort
		}
	}
	return efforts[0]
}
