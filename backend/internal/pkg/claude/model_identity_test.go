package claude

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsOpus55OpenRouterExactAlias(t *testing.T) {
	t.Parallel()
	for _, model := range []string{"claude-opus-5-5", "anthropic/claude-opus-5.5"} {
		require.True(t, IsOpus55(model), model)
	}
	for _, model := range []string{"claude-opus-5", "anthropic/claude-opus-5.6", "anthropic/claude-opus-5.5-preview"} {
		require.False(t, IsOpus55(model), model)
	}
}

func TestIsSonnet55(t *testing.T) {
	t.Parallel()
	for _, model := range []string{
		"claude-sonnet-5-5",
		"anthropic/claude-sonnet-5.5",
		"anthropic.claude-sonnet-5-5",
		"us.anthropic.claude-sonnet-5-5",
		"us-gov.anthropic.claude-sonnet-5-5",
		"global.anthropic.claude-sonnet-5-5-thinking",
	} {
		require.True(t, IsSonnet55(model), model)
	}
	for _, model := range []string{"claude-sonnet-5", "claude-sonnet-5-5-preview", "claude-opus-5-5"} {
		require.False(t, IsSonnet55(model), model)
	}
}

func TestIsHaiku55(t *testing.T) {
	t.Parallel()
	for _, model := range []string{
		"claude-haiku-5-5",
		"anthropic/claude-haiku-5.5",
		"anthropic.claude-haiku-5-5",
		"us.anthropic.claude-haiku-5-5",
		"global.anthropic.claude-haiku-5-5-thinking",
	} {
		require.True(t, IsHaiku55(model), model)
	}
	for _, model := range []string{"claude-haiku-5", "claude-haiku-4-5", "claude-haiku-4-5-20251001", "claude-sonnet-5-5", "claude-opus-5-5"} {
		require.False(t, IsHaiku55(model), model)
	}
}

func TestClaude56ModelID(t *testing.T) {
	t.Parallel()
	for model, id := range map[string]string{
		"claude-opus-5-6":                    "claude-opus-5-6",
		"anthropic/claude-sonnet-5.6":        "claude-sonnet-5-6",
		"models/claude-opus-5-6-thinking":    "claude-opus-5-6",
		"claude-sonnet-5-6-20261221":         "claude-sonnet-5-6",
		"claude-opus-5-6@20261221":           "claude-opus-5-6",
		"global.anthropic.claude-opus-5-6":   "claude-opus-5-6",
		"global.anthropic.claude-sonnet-5-6": "claude-sonnet-5-6",
		"us.anthropic.claude-opus-5-6":       "claude-opus-5-6",
		"us-gov.anthropic.claude-sonnet-5-6": "claude-sonnet-5-6",
		"claude-opus-5-5":                    "",
		"claude-sonnet-5-6-preview":          "",
		"claude-opus-5-6@latest":             "",
		"claude-opus-5-60":                   "",
	} {
		require.Equal(t, id, Claude56ModelID(model), model)
	}
}
