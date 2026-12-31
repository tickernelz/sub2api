package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/tidwall/gjson"
)

func TestDetectComboRequestMedia(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		image bool
		video bool
	}{
		{name: "text only", body: `{"messages":[{"role":"user","content":"hi"}]}`},
		{
			name:  "anthropic image block",
			body:  `{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","data":"x"}}]}]}`,
			image: true,
		},
		{
			name:  "openai chat image url",
			body:  `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://x/y.png"}}]}]}`,
			image: true,
		},
		{
			name:  "responses input image",
			body:  `{"input":[{"role":"user","content":[{"type":"input_image","image_url":"https://x/y.png"}]}]}`,
			image: true,
		},
		{
			name:  "responses video reference",
			body:  `{"input":[{"role":"user","content":[{"type":"input_video_reference","file_id":"file-1","execution":"server"}]}],"tools":[{"type":"video_read","execution":"server"}]}`,
			video: true,
		},
		{
			name:  "image and video together",
			body:  `{"messages":[{"role":"user","content":[{"type":"image"},{"type":"video_url","video_url":{"url":"https://x/y.mp4"}}]}]}`,
			image: true,
			video: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			media := detectComboRequestMedia([]byte(tc.body))
			if media.HasImage != tc.image {
				t.Fatalf("HasImage = %v, want %v", media.HasImage, tc.image)
			}
			if media.HasVideo != tc.video {
				t.Fatalf("HasVideo = %v, want %v", media.HasVideo, tc.video)
			}
		})
	}
}

func TestBuildComboAttemptBodySwitchesModelAndEffort(t *testing.T) {
	entry := service.ComboPlanEntry{
		Target: service.ComboTarget{GroupID: 1, ModelID: "claude-sonnet-4-5"},
		Effort: service.ComboEffortDecision{Target: "max", Effective: "max"},
	}
	combo := &service.ComboModel{ComboKey: "asisten-kerja", SystemInstruction: "Answer in Indonesian."}
	body, err := buildComboAttemptBody([]byte(`{"model":"asisten-kerja","stream":true,"messages":[{"role":"user","content":"hi"}]}`),
		service.CompositeRouteEndpointMessages, entry, combo)
	if err != nil {
		t.Fatalf("buildComboAttemptBody: %v", err)
	}
	if got := gjson.GetBytes(body, "model").String(); got != "claude-sonnet-4-5" {
		t.Fatalf("model = %q", got)
	}
	if got := gjson.GetBytes(body, "output_config.effort").String(); got != "max" {
		t.Fatalf("effort = %q", got)
	}
	if got := gjson.GetBytes(body, "system").String(); got != "Answer in Indonesian." {
		t.Fatalf("system = %q", got)
	}
	if !gjson.GetBytes(body, "stream").Bool() {
		t.Fatal("stream flag dropped")
	}
}

func TestBuildComboAttemptBodyAdaptsEffortPerEndpoint(t *testing.T) {
	entry := service.ComboPlanEntry{
		Target: service.ComboTarget{GroupID: 2, ModelID: "gpt-5.1"},
		Effort: service.ComboEffortDecision{Target: "max", Effective: "xhigh"},
	}
	combo := &service.ComboModel{ComboKey: "asisten-kerja"}
	body, err := buildComboAttemptBody([]byte(`{"model":"asisten-kerja","messages":[{"role":"user","content":"hi"}]}`),
		service.CompositeRouteEndpointChatCompletions, entry, combo)
	if err != nil {
		t.Fatalf("buildComboAttemptBody: %v", err)
	}
	if got := gjson.GetBytes(body, "reasoning_effort").String(); got != "xhigh" {
		t.Fatalf("reasoning_effort = %q", got)
	}
	if gjson.GetBytes(body, "output_config.effort").Exists() {
		t.Fatal("anthropic effort field leaked into chat completions body")
	}
}

func TestBuildComboAttemptBodyPrependsInstructionToExistingSystem(t *testing.T) {
	entry := service.ComboPlanEntry{
		Target: service.ComboTarget{GroupID: 1, ModelID: "claude-sonnet-4-5"},
	}
	combo := &service.ComboModel{ComboKey: "asisten-kerja", SystemInstruction: "Combo rule."}
	body, err := buildComboAttemptBody([]byte(`{"model":"asisten-kerja","system":"Client rule.","messages":[]}`),
		service.CompositeRouteEndpointMessages, entry, combo)
	if err != nil {
		t.Fatalf("buildComboAttemptBody: %v", err)
	}
	if got := gjson.GetBytes(body, "system").String(); got != "Combo rule.\n\nClient rule." {
		t.Fatalf("system = %q", got)
	}
}

func TestBuildComboAttemptBodyDropsUnsupportedEffort(t *testing.T) {
	entry := service.ComboPlanEntry{
		Target: service.ComboTarget{GroupID: 1, ModelID: "claude-sonnet-4-5"},
		Effort: service.ComboEffortDecision{Target: "minimal", Omitted: true},
	}
	body, err := buildComboAttemptBody([]byte(`{"model":"asisten-kerja","output_config":{"effort":"minimal"},"messages":[]}`),
		service.CompositeRouteEndpointMessages, entry, &service.ComboModel{})
	if err != nil {
		t.Fatalf("buildComboAttemptBody: %v", err)
	}
	if gjson.GetBytes(body, "output_config.effort").Exists() {
		t.Fatalf("effort should be omitted, got %s", gjson.GetBytes(body, "output_config.effort").Raw)
	}
}

func TestBuildComboAttemptBodyDropsSettingsTheModelRefuses(t *testing.T) {
	for _, tc := range []struct{ name, model, endpoint, body, want string }{
		{
			"claude sampling and thinking budget", "claude-opus-5-6", service.CompositeRouteEndpointMessages,
			`{"model":"x","temperature":0.2,"top_k":5,"thinking":{"type":"enabled","budget_tokens":2048},"messages":[]}`,
			`{"model":"m","thinking":{"type":"adaptive"},"messages":[]}`,
		},
		{
			"claude without thinking", "claude-opus-5-6", service.CompositeRouteEndpointMessages,
			`{"model":"x","thinking":{"type":"disabled"},"messages":[]}`, `{"model":"m","messages":[]}`,
		},
		{
			"older claude keeps sampling", "claude-opus-4-5", service.CompositeRouteEndpointMessages,
			`{"model":"x","temperature":0.2,"messages":[]}`, `{"model":"m","temperature":0.2,"messages":[]}`,
		},
		{
			"model that always reasons", "gpt-6.1-sol", service.CompositeRouteEndpointChatCompletions,
			`{"model":"x","reasoning_effort":"none","messages":[]}`, `{"model":"m","messages":[],"reasoning_effort":"low"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := service.ComboPlanEntry{Target: service.ComboTarget{GroupID: 1, ModelID: "m"}, UpstreamModels: []string{tc.model}}
			body, err := buildComboAttemptBody([]byte(tc.body), tc.endpoint, entry, &service.ComboModel{})
			if err != nil {
				t.Fatalf("buildComboAttemptBody: %v", err)
			}
			if string(body) != tc.want {
				t.Fatalf("body = %s, want %s", body, tc.want)
			}
		})
	}
}
