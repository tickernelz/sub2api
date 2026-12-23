package service

import (
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/mlai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyurl"
)

const (
	DefaultMLAIBaseURL   = mlai.DefaultBaseURL
	DefaultMLAITestModel = "pixis-opus"
	MLAIAuthKindOAuth    = "oauth"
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

func (a *Account) mlaiClient(doer mlai.Doer) *mlai.Client {
	return mlai.NewClient(doer).WithBaseURL(a.GetMLAIBaseURL())
}

func (a *Account) mlaiClientWithProxy() (*mlai.Client, error) {
	client := mlai.NewClient(nil)
	if a != nil && a.ProxyID != nil && a.Proxy != nil {
		_, parsed, err := proxyurl.Parse(a.Proxy.URL())
		if err != nil {
			return nil, err
		}
		if parsed != nil {
			client = mlai.NewClient(&http.Client{Timeout: 45 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(parsed)}})
		}
	}
	return client.WithBaseURL(a.GetMLAIBaseURL()), nil
}
