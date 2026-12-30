package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

const modelRegistryFixture = `{
	"zai": {"api": "https://api.z.ai/api/paas/v4", "models": {
		"glm-5.4": {"id": "glm-5.4", "name": "GLM-5.4", "reasoning": true, "reasoning_options": [{"type": "effort", "values": ["low", "high"]}], "modalities": {"input": ["text", "image"]}, "canonical_model_id": "zhipuai/glm-5.4"}
	}},
	"zhipuai": {"api": "https://open.bigmodel.cn/api/paas/v4", "models": {
		"glm-5.4": {"id": "glm-5.4", "name": "GLM-5.4", "reasoning": true, "reasoning_options": [{"type": "effort", "values": ["max", "low", "high"]}], "modalities": {"input": ["text", "image", "video"]}, "canonical_model_id": "zhipuai/glm-5.4"}
	}},
	"router-a": {"api": "https://a.test/v1", "models": {
		"vendor/glm-5.4": {"id": "vendor/glm-5.4", "name": "GLM", "reasoning_options": [{"type": "effort", "values": ["medium"]}], "canonical_model_id": "zhipuai/glm-5.4"},
		"split": {"id": "split", "reasoning_options": [{"type": "effort", "values": ["low", "high"]}], "modalities": {"input": ["text", "image"]}, "canonical_model_id": "maker/split"},
		"mixed": {"id": "mixed", "reasoning_options": [{"type": "effort", "values": ["low"]}], "canonical_model_id": "maker/mixed"},
		"twin": {"id": "twin", "canonical_model_id": "one/twin"},
		"plain": {"id": "plain", "reasoning": false, "modalities": {"input": ["text"]}, "canonical_model_id": "maker/plain"}
	}},
	"router-b": {"api": "https://b.test/v1", "models": {
		"split": {"id": "split", "reasoning_options": [{"type": "effort", "values": [null, "high", "max"]}], "modalities": {"input": ["text"]}, "canonical_model_id": "maker/split"},
		"mixed": {"id": "mixed", "reasoning_options": [], "canonical_model_id": "maker/mixed"},
		"twin": {"id": "twin", "canonical_model_id": "two/twin"}
	}}
}`

func loadedModelRegistry(t *testing.T) *ModelRegistry {
	t.Helper()
	registry := NewModelRegistry(fakeRegistryRemote{body: modelRegistryFixture}, t.TempDir())
	require.NoError(t, registry.Refresh(context.Background()))
	return registry
}

func registryAccount(baseURL string) *Account {
	return &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"api_key": "k", "base_url": baseURL}}
}

func TestModelRegistryMatchesProviderThenMakerAndNeverGuesses(t *testing.T) {
	registry := loadedModelRegistry(t)
	for _, test := range []struct {
		name, baseURL, model, id string
		known                    bool
		levels                   []string
	}{
		{"the account's provider wins", "https://api.z.ai/api/paas/v4", "glm-5.4", "zai/glm-5.4", true, []string{"low", "high"}},
		{"an unlisted host uses the maker", "https://router.test/v1", "GLM-5.4", "zhipuai/glm-5.4", true, []string{"low", "high", "max"}},
		{"a routing prefix is ignored", "https://router.test/v1", "xpl/glm-5.4", "zhipuai/glm-5.4", true, []string{"low", "high", "max"}},
		{"providers must agree on a level", "https://router.test/v1", "split", "maker/split", true, []string{"high"}},
		{"a model without reasoning", "https://router.test/v1", "plain", "maker/plain", true, []string{}},
		{"one name for two models", "https://router.test/v1", "twin", "", false, nil},
		{"a similar name", "https://router.test/v1", "glm-5.4-custom", "", false, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := registry.Resolve(registryAccount(test.baseURL), test.model)
			require.Equal(t, test.id, got.RegistryID)
			require.Equal(t, test.known, got.EffortKnown)
			require.Equal(t, test.levels, got.EffortLevels)
		})
	}
	require.False(t, registry.Resolve(registryAccount("https://router.test/v1"), "mixed").EffortKnown)
	require.Nil(t, registry.Resolve(registryAccount("https://router.test/v1"), "split").Image)
	require.True(t, *registry.Resolve(registryAccount("https://router.test/v1"), "glm-5.4").Video)
}

func TestModelRegistryCoversGPTAndClaudeFromTheirMakers(t *testing.T) {
	registry := codexModelRegistry.Load()
	for model, levels := range map[string][]string{
		"gpt-5.4":                        {"low", "medium", "high", "xhigh"},
		"gpt-6":                          {"low", "medium", "high", "xhigh", "max"},
		"openai/gpt-6-astra-high":        {"low", "medium", "high", "xhigh", "max"},
		"claude-opus-4-6":                {"low", "medium", "high", "max"},
		"anthropic/claude-opus-4.7":      {"low", "medium", "high", "xhigh", "max"},
		"us.anthropic.claude-sonnet-5-6": {"low", "medium", "high", "xhigh", "max"},
		"claude-opus-5-6[1m]":            {"low", "medium", "high", "xhigh", "max"},
		"claude-opus-5-6-thinking":       {"low", "medium", "high", "xhigh", "max"},
		"claude-haiku-4-5":               {},
		"deepseek-flash":                 {"low", "high", "max"},
		"claude-opus-4-8":                {"low", "medium", "high", "xhigh", "max"},
		"grok-4.6-latest":                {"low", "medium", "high", "xhigh"},
		"claude-mythos-5-2":              nil,
	} {
		got := registry.Resolve(nil, model)
		require.Equal(t, levels != nil, got.EffortKnown, model)
		if levels != nil {
			require.Equal(t, levels, got.EffortLevels, model)
		}
	}
}

func TestModelRegistryKeepsTheLastCopyWhenTheSourceFails(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, NewModelRegistry(fakeRegistryRemote{body: modelRegistryFixture}, dir).Refresh(context.Background()))

	for _, remote := range []fakeRegistryRemote{{err: errors.New("offline")}, {body: "<html>"}, {body: "{}"}} {
		restarted := NewModelRegistry(remote, dir)
		require.NoError(t, restarted.load())
		require.Error(t, restarted.Refresh(context.Background()))
		require.True(t, restarted.Resolve(registryAccount("https://router.test/v1"), "glm-5.4").EffortKnown)
		require.NoError(t, NewModelRegistry(remote, dir).load())
	}
}

func TestModelRegistrySearchListsSharedModelsFirst(t *testing.T) {
	registry := loadedModelRegistry(t)
	found := registry.Search("GLM 5.4")
	require.NotNil(t, found.UpdatedAt)
	ids := make([]string, 0, len(found.Models))
	for _, model := range found.Models {
		ids = append(ids, model.RegistryID)
	}
	require.Equal(t, []string{"zhipuai/glm-5.4", "zai/glm-5.4", "router-a/vendor/glm-5.4"}, ids)
	require.Empty(t, registry.Search(" ").Models)
	require.Empty(t, (*ModelRegistry)(nil).Search("glm").Models)
}

func TestComboCandidateUsesTheRegistryUntilSetByHand(t *testing.T) {
	registry := loadedModelRegistry(t)
	group := &Group{ID: 5, Platform: PlatformOpenAI}
	maker, zai, unknown := *registryAccount("https://router.test/v1"), *registryAccount("https://api.z.ai/api/paas/v4"), *registryAccount("https://router.test/v1")
	maker.Credentials["model_mapping"] = map[string]any{"alias": "glm-5.4"}
	zai.Credentials["model_mapping"] = map[string]any{"alias": "glm-5.4"}
	unknown.Credentials["model_mapping"] = map[string]any{"alias": "house-model"}
	levels := func(target ComboTarget, accounts ...Account) (ComboTargetCandidate, []string) {
		target.GroupID, target.ModelID = 5, "alias"
		candidate := buildComboTargetCandidate(registry, target, group, accounts)
		return candidate, candidate.effortLevelsFor(CompositeRouteEndpointChatCompletions)
	}

	candidate, got := levels(ComboTarget{}, maker)
	require.Equal(t, []string{"low", "high", "max"}, got)
	require.True(t, candidate.SupportsVision)
	require.Equal(t, []string{"zhipuai/glm-5.4"}, candidate.RegistryModels)

	_, got = levels(ComboTarget{}, maker, zai)
	require.Equal(t, []string{"low", "high"}, got)

	candidate, got = levels(ComboTarget{}, maker, unknown)
	require.Empty(t, got)
	require.False(t, candidate.EffortKnown)
	require.Equal(t, []string{"house-model"}, candidate.UnmatchedModels)

	candidate, got = levels(ComboTarget{RegistryModel: "zhipuai/glm-5.4"}, unknown)
	require.Equal(t, []string{"low", "high", "max"}, got)
	require.True(t, candidate.SupportsVision)

	candidate, got = levels(ComboTarget{RegistryModel: "zhipuai/glm-5.4", VisionMode: ComboCapabilityNo, EffortLevels: []string{"medium"}}, unknown)
	require.Equal(t, []string{"medium"}, got)
	require.False(t, candidate.SupportsVision)

	candidate, got = levels(ComboTarget{EffortLevels: []string{}}, maker)
	require.Empty(t, got)
	require.True(t, candidate.EffortKnown)

	candidate, _ = levels(ComboTarget{RegistryModel: "gone/model"}, maker)
	require.Equal(t, []string{"gone/model"}, candidate.UnmatchedModels)
}
