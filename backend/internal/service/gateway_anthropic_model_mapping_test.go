package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestResolveAnthropicGatewayModelCoversEveryAuthType(t *testing.T) {
	t.Parallel()

	mapping := map[string]any{"public-alias": "claude-opus-5-6"}
	for _, accountType := range []string{AccountTypeOAuth, AccountTypeSetupToken, AccountTypeAPIKey, AccountTypeServiceAccount} {
		t.Run(accountType+"/explicit mapping", func(t *testing.T) {
			account := &Account{
				Platform:    PlatformAnthropic,
				Type:        accountType,
				Credentials: map[string]any{"model_mapping": mapping},
			}
			mapped, source := resolveAnthropicGatewayModel(account, "public-alias")
			require.Equal(t, "claude-opus-5-6", mapped)
			require.Equal(t, "account", source)
		})
	}

	t.Run("oauth native short alias falls back to dated id", func(t *testing.T) {
		account := &Account{Platform: PlatformAnthropic, Type: AccountTypeOAuth}
		mapped, source := resolveAnthropicGatewayModel(account, "claude-sonnet-4-5")
		require.Equal(t, "claude-sonnet-4-5-20250929", mapped)
		require.Equal(t, "prefix", source)
	})

	t.Run("vertex service account normalizes dated id", func(t *testing.T) {
		account := &Account{Platform: PlatformAnthropic, Type: AccountTypeServiceAccount}
		mapped, source := resolveAnthropicGatewayModel(account, "claude-sonnet-4-5")
		require.Equal(t, "claude-sonnet-4-5@20250929", mapped)
		require.Equal(t, "vertex", source)
	})

	t.Run("vertex service account normalizes the mapped target too", func(t *testing.T) {
		account := &Account{
			Platform: PlatformAnthropic,
			Type:     AccountTypeServiceAccount,
			Credentials: map[string]any{
				"model_mapping": map[string]any{"public-alias": "claude-sonnet-4-5"},
			},
		}
		mapped, source := resolveAnthropicGatewayModel(account, "public-alias")
		require.Equal(t, "claude-sonnet-4-5@20250929", mapped)
		require.Equal(t, "account", source)
	})

	t.Run("bedrock explicit mapping wins over default", func(t *testing.T) {
		account := &Account{
			Platform: PlatformAnthropic,
			Type:     AccountTypeBedrock,
			Credentials: map[string]any{
				"aws_region":    "eu-west-1",
				"model_mapping": map[string]any{"public-alias": "claude-sonnet-4-6"},
			},
		}
		mapped, source := resolveAnthropicGatewayModel(account, "public-alias")
		require.Equal(t, "eu.anthropic.claude-sonnet-4-6", mapped)
		require.Equal(t, "account", source)
	})
}

func TestIsModelSupportedByAccount_AnthropicOAuthExplicitShortAliasMapping(t *testing.T) {
	svc := &GatewayService{}
	account := &Account{
		Platform: PlatformAnthropic,
		Type:     AccountTypeOAuth,
		Credentials: map[string]any{
			"model_mapping": map[string]any{"claude-sonnet-4-5": "claude-opus-4-6"},
		},
	}
	require.True(t, svc.isModelSupportedByAccount(account, "claude-sonnet-4-5"),
		"an explicit mapping key must stay selectable for OAuth accounts before native alias normalization")
}

func TestGatewayService_ForwardAppliesAnthropicOAuthModelMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, accountType := range []string{AccountTypeOAuth, AccountTypeSetupToken} {
		t.Run(accountType, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)

			body := []byte(`{"model":"public-alias","stream":false,"max_tokens":16,"messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}`)
			parsed, err := ParseGatewayRequest(NewRequestBodyRef(body), PlatformAnthropic)
			require.NoError(t, err)

			upstream := &anthropicHTTPUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-6","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)),
			}}
			svc := newForwardPartialUsageServiceForTest(upstream)
			account := newAnthropicOAuthAccountForPartialUsageTest()
			account.Type = accountType
			account.Credentials["model_mapping"] = map[string]any{"public-alias": "claude-opus-5-6"}

			result, err := svc.Forward(context.Background(), c, account, parsed)
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Equal(t, "claude-opus-5-6", gjson.GetBytes(upstream.lastBody, "model").String())
			require.Equal(t, "claude-opus-5-6", result.UpstreamModel)
		})
	}
}
