package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type anthropicModelsTokenCacheStub struct {
	token string
}

func (c *anthropicModelsTokenCacheStub) GetAccessToken(context.Context, string) (string, error) {
	if c.token == "" {
		return "", errors.New("missing token")
	}
	return c.token, nil
}

func (c *anthropicModelsTokenCacheStub) SetAccessToken(context.Context, string, string, time.Duration) error {
	return nil
}

func (c *anthropicModelsTokenCacheStub) DeleteAccessToken(context.Context, string) error {
	return nil
}

func (c *anthropicModelsTokenCacheStub) AcquireRefreshLock(context.Context, string, time.Duration) (bool, error) {
	return false, nil
}

func (c *anthropicModelsTokenCacheStub) ReleaseRefreshLock(context.Context, string) error {
	return nil
}

func TestBuildVertexPublisherModelsURLForAnthropic(t *testing.T) {
	t.Parallel()

	u, err := buildVertexPublisherModelsURLForPublisher("global", "anthropic", "")
	require.NoError(t, err)
	require.Equal(t, "https://aiplatform.googleapis.com/v1beta1/publishers/anthropic/models?pageSize=300", u)

	u, err = buildVertexPublisherModelsURLForPublisher("us-central1", "anthropic", "next")
	require.NoError(t, err)
	require.Equal(t, "https://us-central1-aiplatform.googleapis.com/v1beta1/publishers/anthropic/models?pageSize=300&pageToken=next", u)
}

func TestFetchUpstreamSupportedModelsVertexAnthropicServiceAccountPaginatesClaude(t *testing.T) {
	t.Parallel()

	upstream := &httpUpstreamRecorder{responses: []*http.Response{
		vertexModelsJSONResponse(http.StatusOK, `{"publisherModels":[
			{"name":"publishers/anthropic/models/claude-sonnet-4-5@20250929"},
			{"name":"publishers/google/models/gemini-3.8-flash"}
		],"nextPageToken":"page-2"}`),
		vertexModelsJSONResponse(http.StatusOK, `{"publisherModels":[
			{"name":" publishers/anthropic/models/claude-opus-4-6 "},
			{"name":"publishers/anthropic/models/claude-sonnet-4-5@20250929"},
			{"name":"publishers/anthropic/models/not-claude"}
		]}`),
	}}
	svc := &AccountTestService{
		httpUpstream:        upstream,
		cfg:                 upstreamModelSyncTestConfig(),
		claudeTokenProvider: NewClaudeTokenProvider(nil, &anthropicModelsTokenCacheStub{token: "ya29.vertex-token"}, nil),
	}
	account := &Account{
		ID:       174,
		Platform: PlatformAnthropic,
		Type:     AccountTypeServiceAccount,
		Credentials: map[string]any{
			"location": "europe-west4",
			"service_account_json": map[string]any{
				"type":         "service_account",
				"project_id":   "proj",
				"private_key":  "-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----\n",
				"client_email": "svc@proj.iam.gserviceaccount.com",
			},
		},
	}

	models, err := svc.FetchUpstreamSupportedModels(context.Background(), account)
	require.NoError(t, err)
	require.Equal(t, []string{"claude-opus-4-6", "claude-sonnet-4-5@20250929"}, models)
	require.Len(t, upstream.requests, 2)
	require.Equal(t, "https://europe-west4-aiplatform.googleapis.com/v1beta1/publishers/anthropic/models?pageSize=300", upstream.requests[0].URL.String())
	require.Equal(t, "https://europe-west4-aiplatform.googleapis.com/v1beta1/publishers/anthropic/models?pageSize=300&pageToken=page-2", upstream.requests[1].URL.String())
	for _, req := range upstream.requests {
		require.Equal(t, "Bearer ya29.vertex-token", req.Header.Get("Authorization"))
	}
}

func bedrockModelSyncTestService(upstream *httpUpstreamRecorder) *AccountTestService {
	return &AccountTestService{
		httpUpstream: upstream,
		cfg:          upstreamModelSyncTestConfig(),
	}
}

func bedrockModelSyncResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestFetchUpstreamSupportedModelsBedrockAnthropicSigV4(t *testing.T) {
	t.Parallel()

	upstream := &httpUpstreamRecorder{responses: []*http.Response{
		bedrockModelSyncResponse(`{"modelSummaries":[
			{"modelId":"anthropic.claude-opus-5-6"},
			{"modelId":"anthropic.claude-sonnet-5-6"},
			{"modelId":"amazon.nova-pro-v1:0"},
			{"modelId":"anthropic.claude-3-5-sonnet-20241022-v2:0"}
		],"nextToken":"foundation-2"}`),
		bedrockModelSyncResponse(`{"modelSummaries":[
			{"modelId":"anthropic.claude-3-5-sonnet-20241022-v2:0"}
		]}`),
		bedrockModelSyncResponse(`{"inferenceProfileSummaries":[
			{"inferenceProfileId":"global.anthropic.claude-opus-5-6"},
			{"inferenceProfileId":"us.anthropic.claude-sonnet-5-6"},
			{"inferenceProfileId":"us.amazon.nova-pro"}
		]}`),
	}}
	svc := bedrockModelSyncTestService(upstream)
	account := &Account{
		ID:       240,
		Platform: PlatformAnthropic,
		Type:     AccountTypeBedrock,
		Credentials: map[string]any{
			"auth_mode":             "sigv4",
			"aws_region":            "us-east-1",
			"aws_access_key_id":     "AKIAEXAMPLE",
			"aws_secret_access_key": "secret",
		},
	}

	models, err := svc.FetchUpstreamSupportedModels(context.Background(), account)
	require.NoError(t, err)
	require.Equal(t, []string{"anthropic.claude-3-5-sonnet-20241022-v2:0", "claude-opus-5-6", "claude-sonnet-5-6"}, models)
	require.Len(t, upstream.requests, 3)
	require.Equal(t, "https://bedrock.us-east-1.amazonaws.com/foundation-models", upstream.requests[0].URL.String())
	require.Equal(t, "https://bedrock.us-east-1.amazonaws.com/foundation-models?nextToken=foundation-2", upstream.requests[1].URL.String())
	require.Equal(t, "https://bedrock.us-east-1.amazonaws.com/inference-profiles?typeEquals=SYSTEM_DEFINED", upstream.requests[2].URL.String())
	for _, req := range upstream.requests {
		require.Contains(t, req.Header.Get("Authorization"), "AWS4-HMAC-SHA256")
		require.NotEmpty(t, req.Header.Get("X-Amz-Date"))
	}
}

func TestFetchUpstreamSupportedModelsBedrockAnthropicAPIKey(t *testing.T) {
	t.Parallel()

	upstream := &httpUpstreamRecorder{responses: []*http.Response{
		bedrockModelSyncResponse(`{"modelSummaries":[{"modelId":"anthropic.claude-sonnet-5-6"}]}`),
		bedrockModelSyncResponse(`{"inferenceProfileSummaries":[]}`),
	}}
	svc := bedrockModelSyncTestService(upstream)
	account := &Account{
		ID:       241,
		Platform: PlatformAnthropic,
		Type:     AccountTypeBedrock,
		Credentials: map[string]any{
			"auth_mode":  "apikey",
			"aws_region": "eu-west-1",
			"api_key":    "bedrock-api-key",
		},
	}

	models, err := svc.FetchUpstreamSupportedModels(context.Background(), account)
	require.NoError(t, err)
	require.Equal(t, []string{"claude-sonnet-5-6"}, models)
	require.Len(t, upstream.requests, 2)
	require.Equal(t, "https://bedrock.eu-west-1.amazonaws.com/foundation-models", upstream.requests[0].URL.String())
	for _, req := range upstream.requests {
		require.Equal(t, "Bearer bedrock-api-key", req.Header.Get("Authorization"))
	}
}
