package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/domain"
)

const (
	vertexAnthropicPublisherModelsPrefix = "publishers/anthropic/models/"
	bedrockModelsMaxPages                = 20
)

var bedrockModelsRegionPattern = regexp.MustCompile(`^[a-z0-9-]+$`)

// buildVertexPublisherModelsURLForPublisher constructs the v1beta1 publisher model list URL.
func buildVertexPublisherModelsURLForPublisher(location, publisher, pageToken string) (string, error) {
	location = strings.TrimSpace(location)
	if location == "" {
		location = vertexDefaultLocation
	}
	if !vertexLocationPattern.MatchString(location) {
		return "", fmt.Errorf("invalid vertex location: %s", location)
	}
	publisher = strings.TrimSpace(publisher)
	if publisher == "" {
		return "", errors.New("vertex publisher is required")
	}
	host := vertexAPIHost(location)
	query := url.Values{"pageSize": []string{strconv.Itoa(vertexPublisherModelsPageSize)}}
	if pageToken != "" {
		query.Set("pageToken", pageToken)
	}
	return fmt.Sprintf("https://%s/v1beta1/publishers/%s/models?%s", host, url.PathEscape(publisher), query.Encode()), nil
}

// fetchVertexAnthropicUpstreamModels lists the Claude models available to a
// Vertex AI service-account Anthropic account. The publisher catalog endpoint
// only accepts OAuth2 access tokens, not API keys.
func (s *AccountTestService) fetchVertexAnthropicUpstreamModels(ctx context.Context, account *Account) ([]string, error) {
	if account == nil {
		return nil, newUpstreamModelSyncConfigError("Account is required", nil)
	}
	if account.IsVertexAPIKey() {
		return nil, newUpstreamModelSyncUnsupportedError("Vertex API key accounts do not support upstream model listing", nil)
	}
	if _, err := parseVertexServiceAccountKey(account); err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid Vertex service account credentials", err)
	}
	location := account.VertexLocation("")
	if _, err := buildVertexPublisherModelsURLForPublisher(location, "anthropic", ""); err != nil {
		return nil, newUpstreamModelSyncConfigError("Invalid Vertex location", err)
	}
	if s.claudeTokenProvider == nil {
		return nil, newUpstreamModelSyncConfigError("Claude token provider is not configured", nil)
	}
	accessToken, err := s.claudeTokenProvider.GetAccessToken(ctx, account)
	if err != nil {
		return nil, newUpstreamModelSyncUpstreamError("Failed to get Vertex access token", err)
	}
	accessToken = strings.TrimSpace(accessToken)
	if accessToken == "" {
		return nil, newUpstreamModelSyncConfigError("No Vertex access token is available", nil)
	}

	return listVertexAnthropicPublisherModels(location, func(page int, listURL string) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
		if err != nil {
			return nil, newUpstreamModelSyncConfigError("Invalid Vertex model list URL", err)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer "+accessToken)
		body, err := s.readUpstreamModelsResponse(req, account)
		if err != nil {
			var syncErr *UpstreamModelSyncError
			if page > 0 && errors.As(err, &syncErr) {
				syncErr.StatusCode = 0
			}
			return nil, err
		}
		return body, nil
	})
}

// listVertexAnthropicPublisherModels paginates the Vertex Anthropic publisher
// catalog and keeps only claude-* model IDs.
func listVertexAnthropicPublisherModels(location string, fetchPage func(page int, listURL string) ([]byte, error)) ([]string, error) {
	models := make([]string, 0)
	pageToken := ""
	for page := 0; page < vertexPublisherModelsMaxPages; page++ {
		listURL, err := buildVertexPublisherModelsURLForPublisher(location, "anthropic", pageToken)
		if err != nil {
			return nil, newUpstreamModelSyncConfigError("Invalid Vertex location", err)
		}
		body, err := fetchPage(page, listURL)
		if err != nil {
			return nil, err
		}
		var response struct {
			PublisherModels []struct {
				Name string `json:"name"`
			} `json:"publisherModels"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(body, &response); err != nil {
			return nil, newUpstreamModelSyncUpstreamError("Upstream model list response was not valid JSON", err)
		}
		for _, entry := range response.PublisherModels {
			name := strings.TrimSpace(entry.Name)
			if !strings.HasPrefix(name, vertexAnthropicPublisherModelsPrefix) {
				continue
			}
			modelID := strings.TrimSpace(strings.TrimPrefix(name, vertexAnthropicPublisherModelsPrefix))
			if strings.HasPrefix(modelID, "claude-") && len(modelID) > len("claude-") {
				models = append(models, modelID)
			}
		}

		pageToken = strings.TrimSpace(response.NextPageToken)
		if pageToken == "" {
			if len(models) == 0 {
				return nil, newUpstreamModelSyncUpstreamError("Upstream returned no supported models", nil)
			}
			return dedupeAndSortModelIDs(models), nil
		}
	}
	return nil, newUpstreamModelSyncUpstreamError(
		"Upstream model list pagination did not finish",
		fmt.Errorf("more than %d pages", vertexPublisherModelsMaxPages),
	)
}

func buildBedrockControlPlaneURL(region, path string, query url.Values) (string, error) {
	region = strings.TrimSpace(region)
	if region == "" {
		region = defaultBedrockRegion
	}
	if !bedrockModelsRegionPattern.MatchString(region) {
		return "", fmt.Errorf("invalid bedrock region: %s", region)
	}
	base := fmt.Sprintf("https://bedrock.%s.amazonaws.com%s", region, path)
	if len(query) > 0 {
		base += "?" + query.Encode()
	}
	return base, nil
}

// fetchBedrockAnthropicUpstreamModels lists the Claude foundation models and
// system-defined inference profiles available to a Bedrock account, then maps
// Bedrock IDs back to public Claude names when the default mapping knows them.
func (s *AccountTestService) fetchBedrockAnthropicUpstreamModels(ctx context.Context, account *Account) ([]string, error) {
	if account == nil {
		return nil, newUpstreamModelSyncConfigError("Account is required", nil)
	}
	type bedrockRequestAuth struct {
		signer *BedrockSigner
		bearer string
	}
	var auth bedrockRequestAuth
	if account.IsBedrockAPIKey() {
		apiKey := strings.TrimSpace(account.GetCredential("api_key"))
		if apiKey == "" {
			return nil, newUpstreamModelSyncConfigError("No Bedrock API key is available", nil)
		}
		auth.bearer = apiKey
	} else {
		signer, err := NewBedrockSignerFromAccount(account)
		if err != nil {
			return nil, newUpstreamModelSyncConfigError("Invalid Bedrock credentials", err)
		}
		auth.signer = signer
	}
	region := bedrockRuntimeRegion(account)
	getJSON := func(path string, query url.Values) ([]byte, error) {
		listURL, err := buildBedrockControlPlaneURL(region, path, query)
		if err != nil {
			return nil, newUpstreamModelSyncConfigError("Invalid Bedrock model list URL", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
		if err != nil {
			return nil, newUpstreamModelSyncConfigError("Invalid Bedrock model list URL", err)
		}
		req.Header.Set("Accept", "application/json")
		if auth.signer != nil {
			if err := auth.signer.SignRequest(ctx, req, nil); err != nil {
				return nil, newUpstreamModelSyncUpstreamError("Failed to sign Bedrock model list request", err)
			}
		} else {
			req.Header.Set("Authorization", "Bearer "+auth.bearer)
		}
		return s.readUpstreamModelsResponse(req, account)
	}

	foundationIDs, foundationErr := listBedrockFoundationModelIDs(getJSON)
	inferenceIDs, inferenceErr := listBedrockInferenceProfileIDs(getJSON)
	if foundationErr != nil && inferenceErr != nil {
		return nil, foundationErr
	}
	combined := append(append([]string{}, foundationIDs...), inferenceIDs...)
	models := normalizeBedrockAnthropicModelIDs(combined)
	if len(models) == 0 {
		if inferenceErr != nil {
			return nil, inferenceErr
		}
		return nil, newUpstreamModelSyncUpstreamError("Upstream returned no supported models", nil)
	}
	return models, nil
}

func listBedrockFoundationModelIDs(getJSON func(path string, query url.Values) ([]byte, error)) ([]string, error) {
	models := make([]string, 0)
	nextToken := ""
	for page := 0; page < bedrockModelsMaxPages; page++ {
		query := url.Values{}
		if nextToken != "" {
			query.Set("nextToken", nextToken)
		}
		body, err := getJSON("/foundation-models", query)
		if err != nil {
			return nil, err
		}
		var response struct {
			ModelSummaries []struct {
				ModelID string `json:"modelId"`
			} `json:"modelSummaries"`
			NextToken string `json:"nextToken"`
		}
		if err := json.Unmarshal(body, &response); err != nil {
			return nil, newUpstreamModelSyncUpstreamError("Upstream model list response was not valid JSON", err)
		}
		for _, entry := range response.ModelSummaries {
			if modelID := strings.TrimSpace(entry.ModelID); modelID != "" {
				models = append(models, modelID)
			}
		}
		nextToken = strings.TrimSpace(response.NextToken)
		if nextToken == "" {
			return models, nil
		}
	}
	return nil, newUpstreamModelSyncUpstreamError(
		"Upstream model list pagination did not finish",
		fmt.Errorf("more than %d pages", bedrockModelsMaxPages),
	)
}

func listBedrockInferenceProfileIDs(getJSON func(path string, query url.Values) ([]byte, error)) ([]string, error) {
	models := make([]string, 0)
	nextToken := ""
	for page := 0; page < bedrockModelsMaxPages; page++ {
		query := url.Values{"typeEquals": []string{"SYSTEM_DEFINED"}}
		if nextToken != "" {
			query.Set("nextToken", nextToken)
		}
		body, err := getJSON("/inference-profiles", query)
		if err != nil {
			return nil, err
		}
		var response struct {
			InferenceProfileSummaries []struct {
				InferenceProfileID string `json:"inferenceProfileId"`
			} `json:"inferenceProfileSummaries"`
			NextToken string `json:"nextToken"`
		}
		if err := json.Unmarshal(body, &response); err != nil {
			return nil, newUpstreamModelSyncUpstreamError("Upstream model list response was not valid JSON", err)
		}
		for _, entry := range response.InferenceProfileSummaries {
			if profileID := strings.TrimSpace(entry.InferenceProfileID); profileID != "" {
				models = append(models, profileID)
			}
		}
		nextToken = strings.TrimSpace(response.NextToken)
		if nextToken == "" {
			return models, nil
		}
	}
	return nil, newUpstreamModelSyncUpstreamError(
		"Upstream model list pagination did not finish",
		fmt.Errorf("more than %d pages", bedrockModelsMaxPages),
	)
}

func normalizeBedrockAnthropicModelIDs(ids []string) []string {
	exactPublic := make(map[string]string, len(domain.DefaultBedrockModelMapping))
	basePublic := make(map[string]string, len(domain.DefaultBedrockModelMapping))
	publicKeys := make([]string, 0, len(domain.DefaultBedrockModelMapping))
	for publicID := range domain.DefaultBedrockModelMapping {
		publicKeys = append(publicKeys, publicID)
	}
	sort.Strings(publicKeys)
	for _, publicID := range publicKeys {
		target := strings.ToLower(strings.TrimSpace(domain.DefaultBedrockModelMapping[publicID]))
		if target == "" {
			continue
		}
		if _, exists := exactPublic[target]; !exists {
			exactPublic[target] = publicID
		}
		base := stripBedrockRegionPrefix(target)
		if existing, exists := basePublic[base]; !exists || (strings.HasSuffix(existing, "-thinking") && !strings.HasSuffix(publicID, "-thinking")) {
			basePublic[base] = publicID
		}
	}
	models := make([]string, 0, len(ids))
	for _, rawID := range ids {
		id := strings.ToLower(strings.TrimSpace(rawID))
		if !isAnthropicClaudeBedrockID(id) {
			continue
		}
		if publicID, ok := exactPublic[id]; ok {
			models = append(models, publicID)
			continue
		}
		if publicID, ok := basePublic[stripBedrockRegionPrefix(id)]; ok {
			models = append(models, publicID)
			continue
		}
		models = append(models, strings.TrimSpace(rawID))
	}
	return dedupeAndSortModelIDs(models)
}

func stripBedrockRegionPrefix(id string) string {
	lower := strings.ToLower(strings.TrimSpace(id))
	for _, prefix := range bedrockCrossRegionPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return lower[len(prefix):]
		}
	}
	return lower
}

func isAnthropicClaudeBedrockID(id string) bool {
	base := stripBedrockRegionPrefix(id)
	return strings.HasPrefix(base, "anthropic.") && strings.Contains(base, ".claude")
}
