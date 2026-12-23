package mlai

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

const (
	RunModeApprove  = "approve"
	RunModePlan     = "plan"
	RunRoleEngineer = "engineer"

	DefaultRunSteps  = 120
	MaxRunSteps      = 490
	DefaultRunEffort = "medium"

	requestIdempotencyKeyLen = 36
)

type StartRequest struct {
	Project       string
	Folder        string
	FolderProject string
	Title         string
	Model         string
	Effort        string
	Mode          string
	Steps         int
	Task          string
	RequestID     string
	RetryKey      string
}

type StartResult struct {
	RunID             string       `json:"runId"`
	Token             string       `json:"token"`
	Expires           int64        `json:"expires"`
	Budget            int64        `json:"budget"`
	AccountTokensLeft int64        `json:"accountTokensLeft"`
	Gateway           string       `json:"gateway"`
	Model             StartModel   `json:"model"`
	Caps              StartCaps    `json:"caps"`
	Harness           string       `json:"harness"`
	Raw               gjson.Result `json:"-"`
}

type StartModel struct {
	ID              string `json:"id"`
	ContextWindow   int    `json:"contextWindow"`
	ResponseReserve int    `json:"responseReserve"`
	Vision          bool   `json:"vision"`
}

type StartCaps struct {
	Efforts        []string          `json:"efforts"`
	NativeTools    bool              `json:"nativeTools"`
	Stream         bool              `json:"stream"`
	ReasoningField bool              `json:"reasoningField"`
	MaxTokensField string            `json:"maxTokensField"`
	Review         bool              `json:"review"`
	Notes          bool              `json:"notes"`
	Headers        map[string]string `json:"headers"`
}

func (c StartCaps) TokensField() string {
	if strings.TrimSpace(c.MaxTokensField) == "max_completion_tokens" {
		return "max_completion_tokens"
	}
	return "max_tokens"
}

func (r *StartResult) ExpiresAt() time.Time {
	if r == nil || r.Expires <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(r.Expires)
}

func normalizeRunSteps(steps int) int {
	if steps <= 0 {
		return DefaultRunSteps
	}
	if steps > MaxRunSteps {
		return MaxRunSteps
	}
	return steps
}

func normalizeRunMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case RunModePlan:
		return RunModePlan
	case "auto":
		return "auto"
	case "brief":
		return "brief"
	default:
		return RunModeApprove
	}
}

func normalizeRequestID(value string) string {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	if len(trimmed) == requestIdempotencyKeyLen {
		if _, err := uuid.Parse(trimmed); err == nil {
			return trimmed
		}
	}
	return uuid.NewString()
}

func (c *Client) StartRun(ctx context.Context, deviceToken string, req StartRequest) (*StartResult, error) {
	requestID := normalizeRequestID(req.RequestID)
	project := strings.TrimSpace(req.Project)
	if project == "" {
		project = uuid.NewString()
	}
	folder := strings.TrimSpace(req.Folder)
	if folder == "" {
		folder = "laptop"
	}
	run := map[string]any{
		"mode":         normalizeRunMode(req.Mode),
		"effort":       strings.TrimSpace(req.Effort),
		"role":         RunRoleEngineer,
		"planApproval": "off",
		"askFirst":     "never",
		"steps":        normalizeRunSteps(req.Steps),
		"task":         req.Task,
		"engineCaps":   1,
		"requestId":    requestID,
	}
	if model := strings.TrimSpace(req.Model); model != "" {
		run["model"] = model
	}
	payload := map[string]any{
		"action":        "start",
		"names":         2,
		"project":       project,
		"folder":        folder,
		"folderProject": firstNonEmpty(req.FolderProject, project),
		"title":         RunTitleFromTask(req.Task),
		"run":           run,
	}
	if retryKey := strings.TrimSpace(req.RetryKey); retryKey != "" {
		payload["retryKey"] = retryKey
	}
	result, err := c.do(ctx, laptopPath, requestOptions{
		action:        "start",
		token:         deviceToken,
		authenticated: true,
		payload:       payload,
	})
	if err != nil {
		return nil, err
	}
	out := &StartResult{
		RunID:             result.Get("runId").String(),
		Token:             result.Get("token").String(),
		Expires:           result.Get("expires").Int(),
		Budget:            result.Get("budget").Int(),
		AccountTokensLeft: result.Get("accountTokensLeft").Int(),
		Gateway:           result.Get("gateway").String(),
		Harness:           result.Get("harness").String(),
		Model: StartModel{
			ID:              result.Get("model.id").String(),
			ContextWindow:   int(result.Get("model.contextWindow").Int()),
			ResponseReserve: int(result.Get("model.responseReserve").Int()),
			Vision:          result.Get("model.vision").Bool(),
		},
		Caps: StartCaps{
			Efforts:        stringSlice(result.Get("caps.efforts")),
			NativeTools:    result.Get("caps.nativeTools").Bool(),
			Stream:         result.Get("caps.stream").Bool(),
			ReasoningField: result.Get("caps.reasoningField").Bool(),
			MaxTokensField: result.Get("caps.maxTokensField").String(),
			Review:         result.Get("caps.review").Bool(),
			Notes:          result.Get("caps.notes").Bool(),
			Headers:        stringMap(result.Get("caps.headers")),
		},
		Raw: result,
	}
	if out.Token == "" {
		return nil, &Error{Status: http.StatusBadGateway, Code: "start_missing_token", Message: "start response has no run token"}
	}
	if out.Gateway == "" {
		return nil, &Error{Status: http.StatusBadGateway, Code: "start_missing_gateway", Message: "start response has no gateway"}
	}
	return out, nil
}

type FinishUsage struct {
	Tokens    int    `json:"tokens"`
	Calls     int    `json:"calls"`
	EndReason string `json:"endReason,omitempty"`
	ErrorCode string `json:"errorCode,omitempty"`
}

func FinishStates() []string {
	return []string{"completed", "limited", "error", "stopped", "interrupted"}
}

func normalizeFinishUsage(state string, usage FinishUsage) FinishUsage {
	if usage.EndReason == "" {
		for _, allowed := range FinishStates() {
			if allowed == state {
				usage.EndReason = state
				break
			}
		}
	}
	if state == "error" && usage.ErrorCode == "" {
		usage.ErrorCode = "run_error"
	}
	return usage
}

func (c *Client) FinishRun(ctx context.Context, runToken, state string, usage FinishUsage) error {
	payload := map[string]any{
		"action": "finish",
		"state":  state,
		"usage":  normalizeFinishUsage(state, usage),
	}
	_, err := c.do(ctx, laptopPath, requestOptions{
		action:        "finish",
		token:         runToken,
		authenticated: true,
		payload:       payload,
	})
	return err
}

func (c *Client) RunStatus(ctx context.Context, runToken string) (gjson.Result, error) {
	return c.do(ctx, laptopPath, requestOptions{
		action:        "status",
		token:         runToken,
		authenticated: true,
		payload:       map[string]any{"action": "status"},
	})
}

func (c *Client) Whoami(ctx context.Context, deviceToken string) (gjson.Result, error) {
	return c.do(ctx, laptopPath, requestOptions{
		action:        "whoami",
		token:         deviceToken,
		authenticated: true,
		payload:       map[string]any{"action": "whoami"},
	})
}

type RenewResult struct {
	Renewed bool   `json:"renewed"`
	Token   string `json:"token"`
	Expires int64  `json:"expires"`
}

func (c *Client) RenewSession(ctx context.Context, deviceToken string) (*RenewResult, error) {
	result, err := c.do(ctx, clientsPath, requestOptions{
		action:        "renew",
		token:         deviceToken,
		authenticated: true,
		payload:       map[string]any{"action": "renew"},
	})
	if err != nil {
		return nil, err
	}
	renewed := &RenewResult{
		Renewed: result.Get("renewed").Bool(),
		Token:   strings.TrimSpace(result.Get("token").String()),
		Expires: result.Get("expires").Int(),
	}
	if renewed.Renewed && !strings.HasPrefix(renewed.Token, "mlaid_") {
		return nil, &Error{Status: http.StatusBadGateway, Code: "renew_missing_token", Message: "renew response has no device token"}
	}
	return renewed, nil
}

func stringMap(value gjson.Result) map[string]string {
	if !value.IsObject() {
		return nil
	}
	out := map[string]string{}
	value.ForEach(func(key, item gjson.Result) bool {
		out[key.String()] = item.String()
		return true
	})
	return out
}
