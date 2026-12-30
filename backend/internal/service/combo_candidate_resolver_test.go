package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func comboCapabilityAccount(platform string, mapping map[string]any, imageModels ...any) Account {
	return Account{
		ID: 1, Platform: platform, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"api_key": "k", "model_mapping": mapping},
		Extra:       map[string]any{ImageInputModelsExtraKey: imageModels},
	}
}

func TestComboVisionFollowsTheMappedModelAndManualMode(t *testing.T) {
	alias := map[string]any{"seeing-alias": "vendor-vision", "blind-alias": "vendor-text"}
	for _, test := range []struct {
		name     string
		platform string
		model    string
		mode     string
		want     bool
	}{
		{"declared upstream behind an alias", PlatformDeepseek, "seeing-alias", ComboCapabilityAuto, true},
		{"declaration on a Gemini account", PlatformGemini, "seeing-alias", ComboCapabilityAuto, true},
		{"undeclared upstream behind an alias", PlatformDeepseek, "blind-alias", ComboCapabilityAuto, false},
		{"turned on by hand", PlatformDeepseek, "blind-alias", ComboCapabilityYes, true},
		{"turned off by hand", PlatformDeepseek, "seeing-alias", ComboCapabilityNo, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			account := comboCapabilityAccount(test.platform, alias, "vendor-vision")
			target := ComboTarget{GroupID: 5, ModelID: test.model, VisionMode: test.mode}
			candidate := buildComboTargetCandidate(target, &Group{ID: 5, Platform: test.platform}, []Account{account}, time.Now())
			require.Equal(t, 1, candidate.ReadyAccounts)
			require.Equal(t, test.want, candidate.SupportsVision)
		})
	}
}

func TestComboVideoNeedsEveryReadyAccountToForwardIt(t *testing.T) {
	mapping := map[string]any{"kimi-k3": "kimi-k3"}
	forwards := comboCapabilityAccount(PlatformOpenAI, mapping)
	forwards.Extra["openai_responses_mode"] = "force_chat_completions"
	converts := comboCapabilityAccount(PlatformOpenAI, mapping)
	converts.Extra["openai_responses_mode"] = "force_responses"
	target := ComboTarget{GroupID: 5, ModelID: "kimi-k3", VideoMode: ComboCapabilityYes}
	group := &Group{ID: 5, Platform: PlatformOpenAI}

	require.Equal(t, []string{CompositeRouteEndpointChatCompletions},
		buildComboTargetCandidate(target, group, []Account{forwards}, time.Now()).VideoEndpoints)
	require.Empty(t, buildComboTargetCandidate(target, group, []Account{forwards, converts}, time.Now()).VideoEndpoints)

	target.VideoMode = ComboCapabilityAuto
	automatic := buildComboTargetCandidate(target, group, []Account{forwards}, time.Now())
	require.Empty(t, automatic.VideoEndpoints)
	require.Equal(t, []string{CompositeRouteEndpointChatCompletions}, automatic.VideoPaths)
}
