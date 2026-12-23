package service

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/mlai"
)

const (
	DefaultMLAIBaseURL   = mlai.DefaultBaseURL
	DefaultMLAITestModel = "pixis-opus"
	MLAIAuthKindOAuth    = "oauth"
	MLAIRunTokenKind     = "mlai_run"
	mlaiDeviceTokenKey   = "access_token"
)

var defaultMLAIModelIDs = []string{
	"pixis-opus",
	"pixis",
	"pixis-sol",
	"gpt-6-astra",
	"grok-4.7",
	"mlai-coder",
	"claude-sonnet-5.5",
	"claude-fable-5.2",
	"glm-5.3",
	"ml-ai-forge",
}

func DefaultMLAIModelIDs() []string {
	return append([]string(nil), defaultMLAIModelIDs...)
}

func DefaultMLAIProtocolRules() []ProtocolRule {
	return []ProtocolRule{{Pattern: "*", Protocol: APIProtocolChatCompletions}}
}

func (a *Account) IsMLAI() bool {
	return a != nil && a.Platform == PlatformMLAI
}

func (a *Account) IsMLAIOAuth() bool {
	return a.IsMLAI() && a.Type == AccountTypeOAuth
}

func (a *Account) GetMLAIDeviceToken() string {
	if !a.IsMLAI() {
		return ""
	}
	return strings.TrimSpace(a.GetCredential(mlaiDeviceTokenKey))
}

func (a *Account) GetMLAIBaseURL() string {
	baseURL := ""
	if a != nil {
		baseURL = strings.TrimSpace(a.GetCredential("base_url"))
	}
	if baseURL == "" {
		return DefaultMLAIBaseURL
	}
	client := mlai.NewClient(nil).WithBaseURL(baseURL)
	return client.BaseURL()
}

func (a *Account) GetMLAIEmail() string {
	if !a.IsMLAI() {
		return ""
	}
	return strings.TrimSpace(a.GetCredential("email"))
}

func (a *Account) mlaiClient(doer mlai.Doer) *mlai.Client {
	return mlai.NewClient(doer).WithBaseURL(a.GetMLAIBaseURL())
}

func (a *Account) mlaiClientWithProxy() *mlai.Client {
	client := mlai.NewClient(nil)
	if a != nil && a.ProxyID != nil && a.Proxy != nil {
		if parsed, err := url.Parse(strings.TrimSpace(a.Proxy.URL())); err == nil && parsed.Host != "" {
			client = mlai.NewClient(&http.Client{Timeout: 45 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(parsed)}})
		}
	}
	return client.WithBaseURL(a.GetMLAIBaseURL())
}

func (a *Account) mlaiDeviceLabel() string {
	if label := strings.TrimSpace(a.GetCredential("label")); label != "" {
		return label
	}
	if name := strings.TrimSpace(a.Name); name != "" {
		return name
	}
	return mlai.ClientSurface
}

func (a *Account) mlaiChatModel(requested string) string {
	return strings.TrimSpace(requested)
}
