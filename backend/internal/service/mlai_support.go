package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/mlai"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	mlaiUsageSampledAtKey    = "mlai_usage_sampled_at"
	mlaiUsageModelKey        = "mlai_usage_models"
	mlaiUsageEffortsKey      = "mlai_usage_efforts"
	mlaiUsageDefaultKey      = "mlai_usage_default_model"
	mlaiUsageCreditsLabelKey = "mlai_usage_credits_label"
	mlaiUsageRunBudgetKey    = "mlai_usage_run_budget"
	mlaiUsageTokensLeftKey   = "mlai_usage_account_tokens_left"
	mlaiUsageBillingKey      = "mlai_usage_billing"
	mlaiUsageBaselineKey     = "mlai_usage_daily_baseline"
	mlaiSettingsTimeout      = 15 * time.Second
	mlaiBaselineCaptureSpan  = 10 * time.Minute
)

func (s *AccountTestService) MLAIFetchCapabilities(ctx context.Context, account *Account) (*mlai.Capabilities, error) {
	if account == nil || !account.IsMLAI() {
		return nil, newUpstreamModelSyncUnsupportedError("Account is not an ML.ai account", nil)
	}
	if strings.TrimSpace(account.GetMLAIDeviceToken()) == "" {
		return nil, newUpstreamModelSyncConfigError("No ML.ai device token is available", nil)
	}
	client := account.mlaiClient(s.mlaiDoer(account))
	probeCtx, cancel := context.WithTimeout(ctx, mlaiSettingsTimeout)
	defer cancel()
	caps, err := client.FetchCapabilities(probeCtx)
	if err != nil {
		return nil, newUpstreamModelSyncUpstreamError("Failed to read ML.ai capabilities", err)
	}
	return caps, nil
}

func (s *AccountTestService) mlaiDoer(account *Account) mlai.Doer {
	if s == nil || s.httpUpstream == nil || account == nil {
		return nil
	}
	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	return mlaiTestUpstreamDoer{upstream: s.httpUpstream, proxyURL: proxyURL, account: account}
}

type mlaiTestUpstreamDoer struct {
	upstream HTTPUpstream
	proxyURL string
	account  *Account
}

func (d mlaiTestUpstreamDoer) Do(req *http.Request) (*http.Response, error) {
	return d.upstream.Do(req, d.proxyURL, d.account.ID, d.account.Concurrency)
}

func MLAIModelIDsFromCapabilities(caps *mlai.Capabilities) []string {
	if caps == nil {
		return nil
	}
	seen := make(map[string]struct{}, len(caps.Models))
	ids := make([]string, 0, len(caps.Models))
	for _, model := range caps.Models {
		if !model.Available || strings.TrimSpace(model.ID) == "" {
			continue
		}
		if _, exists := seen[model.ID]; exists {
			continue
		}
		seen[model.ID] = struct{}{}
		ids = append(ids, model.ID)
	}
	if len(ids) == 0 {
		return DefaultMLAIModelIDs()
	}
	return ids
}

func (s *AccountTestService) fetchMLAIUpstreamModels(ctx context.Context, account *Account) ([]string, []byte, error) {
	caps, err := s.MLAIFetchCapabilities(ctx, account)
	if err != nil {
		return nil, nil, err
	}
	ids := MLAIModelIDsFromCapabilities(caps)
	if len(ids) == 0 {
		return nil, nil, newUpstreamModelSyncUpstreamError("ML.ai returned no available models", nil)
	}
	body := []byte(strings.Join(ids, "\n"))
	if caps.DefaultModel != "" {
		body = []byte(caps.DefaultModel + "\n" + string(body))
	}
	return ids, body, nil
}

type MLAIPlanUsage struct {
	Plan                string   `json:"plan,omitempty"`
	Status              string   `json:"status,omitempty"`
	Paid                bool     `json:"paid,omitempty"`
	Unlimited           bool     `json:"unlimited,omitempty"`
	Access              string   `json:"access,omitempty"`
	TrialActive         bool     `json:"trial_active,omitempty"`
	TrialEndsAt         string   `json:"trial_ends_at,omitempty"`
	PeriodStart         string   `json:"period_start,omitempty"`
	PeriodEnd           string   `json:"period_end,omitempty"`
	CancelAtPeriodEnd   bool     `json:"cancel_at_period_end,omitempty"`
	Runs                int      `json:"runs,omitempty"`
	DailyRunLimit       int      `json:"daily_run_limit,omitempty"`
	DailyRuns           *int     `json:"daily_runs,omitempty"`
	DailyWorkspaceLimit int      `json:"daily_workspace_limit,omitempty"`
	CreditsUsed         int64    `json:"credits_used,omitempty"`
	CreditsBank         int64    `json:"credits_bank,omitempty"`
	CreditsAllowance    *int64   `json:"credits_allowance,omitempty"`
	CreditsMonthlyLeft  *int64   `json:"credits_monthly_left,omitempty"`
	CreditsAvailable    *int64   `json:"credits_available,omitempty"`
	CreditsRunning      int      `json:"credits_running,omitempty"`
	CPUAllowance        int64    `json:"cpu_allowance,omitempty"`
	CPUUsed             int64    `json:"cpu_used,omitempty"`
	ReviewsAllowance    int64    `json:"reviews_allowance,omitempty"`
	ReviewsUsed         int64    `json:"reviews_used,omitempty"`
	FrontierBalance     int64    `json:"frontier_balance,omitempty"`
	FrontierSpent       int64    `json:"frontier_spent,omitempty"`
	FrontierFee         float64  `json:"frontier_fee,omitempty"`
	DefaultModel        string   `json:"default_model,omitempty"`
	Models              []string `json:"models,omitempty"`
	Efforts             []string `json:"efforts,omitempty"`
	PlanCreditsLabel    string   `json:"plan_credits_label,omitempty"`
	RunBudget           int64    `json:"run_budget,omitempty"`
	AccountTokensLeft   int64    `json:"account_tokens_left,omitempty"`
	SampledAt           string   `json:"sampled_at,omitempty"`
}

func (s *AccountUsageService) getMLAIUsage(ctx context.Context, account *Account, forceProbe bool) (*UsageInfo, error) {
	info := &UsageInfo{Source: "passive"}
	if account == nil {
		return info, nil
	}
	var probeErr error
	if forceProbe || strings.TrimSpace(mlaiExtraString(account.Extra[mlaiUsageSampledAtKey])) == "" || strings.TrimSpace(mlaiExtraString(account.Extra[mlaiUsageBillingKey])) == "" {
		updates, err := s.probeMLAIUsage(ctx, account)
		if err != nil {
			probeErr = err
		}
		if len(updates) > 0 {
			_, freshBilling := updates[mlaiUsageBillingKey]
			mergeAccountExtra(account, updates)
			if s.accountRepo != nil && account.ID > 0 {
				persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				if updateErr := s.accountRepo.UpdateExtra(persistCtx, account.ID, updates); updateErr != nil && probeErr == nil {
					probeErr = updateErr
				}
			}
			if freshBilling {
				info.Source = "active"
			}
		}
	}
	plan := mlaiPlanUsageFromExtra(account)
	if plan != nil {
		info.MLAIPlan = plan
		if sampledAt, err := time.Parse(time.RFC3339, strings.TrimSpace(plan.SampledAt)); err == nil {
			info.UpdatedAt = &sampledAt
		}
		if plan.Status != "" {
			info.SubscriptionTierRaw = firstNonEmptyMLAI(plan.Plan, plan.Status)
			info.SubscriptionTier = strings.ToUpper(info.SubscriptionTierRaw)
		}
	}
	if probeErr != nil {
		info.Error = probeErr.Error()
	}
	s.addWindowStats(ctx, account, info)
	return info, nil
}

func (s *AccountUsageService) probeMLAIUsage(ctx context.Context, account *Account) (map[string]any, error) {
	client, clientErr := account.mlaiClientWithProxy()
	if clientErr != nil {
		return nil, clientErr
	}
	probeCtx, cancel := context.WithTimeout(ctx, mlaiSettingsTimeout)
	defer cancel()
	updates := map[string]any{}
	var firstErr error
	if caps, err := client.FetchCapabilities(probeCtx); err != nil {
		firstErr = err
	} else if caps != nil {
		updates[mlaiUsageDefaultKey] = caps.DefaultModel
		updates[mlaiUsageModelKey] = MLAIModelIDsFromCapabilities(caps)
		for _, model := range caps.Models {
			if model.ID != caps.DefaultModel {
				continue
			}
			updates[mlaiUsageEffortsKey] = model.Efforts
			updates[mlaiUsageCreditsLabelKey] = model.CreditLabel
			break
		}
	}
	if billing, err := client.FetchBilling(probeCtx, account.GetMLAIDeviceToken()); err != nil {
		if firstErr == nil {
			firstErr = err
		}
	} else if billing != nil {
		now := time.Now().UTC()
		if encoded, marshalErr := json.Marshal(billing); marshalErr == nil {
			updates[mlaiUsageBillingKey] = string(encoded)
			updates[mlaiUsageSampledAtKey] = now.Format(time.RFC3339)
		}
		if mlaiBaselineDue(account, now) {
			for key, value := range mlaiBaselineUpdates(now, billing.Runs) {
				updates[key] = value
			}
		}
	}
	if firstErr != nil && len(updates) == 0 {
		return nil, firstErr
	}
	return updates, firstErr
}

func mlaiPlanUsageFromExtra(account *Account) *MLAIPlanUsage {
	if account == nil || account.Extra == nil {
		return nil
	}
	plan := &MLAIPlanUsage{
		DefaultModel:      strings.TrimSpace(mlaiExtraString(account.Extra[mlaiUsageDefaultKey])),
		PlanCreditsLabel:  strings.TrimSpace(mlaiExtraString(account.Extra[mlaiUsageCreditsLabelKey])),
		SampledAt:         strings.TrimSpace(mlaiExtraString(account.Extra[mlaiUsageSampledAtKey])),
		RunBudget:         mlaiExtraInt64(account.Extra[mlaiUsageRunBudgetKey]),
		AccountTokensLeft: mlaiExtraInt64(account.Extra[mlaiUsageTokensLeftKey]),
	}
	plan.Models = mlaiExtraStrings(account.Extra[mlaiUsageModelKey])
	plan.Efforts = mlaiExtraStrings(account.Extra[mlaiUsageEffortsKey])
	raw := strings.TrimSpace(mlaiExtraString(account.Extra[mlaiUsageBillingKey]))
	if raw != "" {
		parsed := gjson.Parse(raw)
		plan.Plan = parsed.Get("plan").String()
		plan.Status = parsed.Get("status").String()
		plan.Paid = parsed.Get("paid").Bool()
		plan.Unlimited = parsed.Get("unlimited").Bool()
		plan.Access = parsed.Get("access").String()
		plan.TrialActive = parsed.Get("trial.active").Bool()
		plan.TrialEndsAt = parsed.Get("trial.endsAt").String()
		plan.PeriodStart = parsed.Get("periodStart").String()
		plan.PeriodEnd = parsed.Get("periodEnd").String()
		plan.CancelAtPeriodEnd = parsed.Get("cancelAtPeriodEnd").Bool()
		plan.Runs = int(parsed.Get("runs").Int())
		plan.DailyRunLimit = int(parsed.Get("dailyLimits.run_start").Int())
		plan.DailyWorkspaceLimit = int(parsed.Get("dailyLimits.workspace_create").Int())
		plan.CreditsUsed = parsed.Get("credits.used").Int()
		plan.CreditsBank = parsed.Get("credits.bank").Int()
		plan.CreditsAllowance = mlaiOptionalInt64(parsed.Get("credits.allowance"))
		plan.CreditsMonthlyLeft = mlaiOptionalInt64(parsed.Get("credits.monthlyLeft"))
		plan.CreditsAvailable = mlaiOptionalInt64(parsed.Get("credits.available"))
		plan.CreditsRunning = int(parsed.Get("credits.running").Int())
		plan.CPUAllowance = parsed.Get("credits.cpu.allowance").Int()
		plan.CPUUsed = parsed.Get("credits.cpu.used").Int()
		plan.ReviewsAllowance = parsed.Get("credits.reviews.allowance").Int()
		plan.ReviewsUsed = parsed.Get("credits.reviews.used").Int()
		plan.FrontierBalance = parsed.Get("credits.frontier.balance").Int()
		plan.FrontierSpent = parsed.Get("credits.frontier.spent").Int()
		plan.FrontierFee = parsed.Get("credits.frontier.fee").Float()
	}
	if baseline := mlaiBaselineFromAccount(account); baseline != nil {
		if used, ok := mlaiDailyRunsUsed(plan, baseline); ok {
			plan.DailyRuns = &used
		}
	}
	if plan.DefaultModel == "" && plan.Plan == "" && plan.Status == "" && len(plan.Models) == 0 && plan.SampledAt == "" && plan.RunBudget == 0 && plan.AccountTokensLeft == 0 {
		return nil
	}
	return plan
}

type mlaiDailyBaseline struct {
	ResetAt   string `json:"reset_at"`
	Runs      int    `json:"runs"`
	SampledAt string `json:"sampled_at"`
}

func mlaiBaselineFromAccount(account *Account) *mlaiDailyBaseline {
	if account == nil || account.Extra == nil {
		return nil
	}
	raw := strings.TrimSpace(mlaiExtraString(account.Extra[mlaiUsageBaselineKey]))
	if raw == "" {
		return nil
	}
	parsed := gjson.Parse(raw)
	baseline := &mlaiDailyBaseline{
		ResetAt:   strings.TrimSpace(parsed.Get("reset_at").String()),
		Runs:      int(parsed.Get("runs").Int()),
		SampledAt: strings.TrimSpace(parsed.Get("sampled_at").String()),
	}
	if baseline.ResetAt == "" {
		return nil
	}
	return baseline
}

func mlaiBaselineDay(now time.Time) time.Time {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
}

func mlaiBaselineWindowOpen(now time.Time) bool {
	return now.UTC().Sub(mlaiBaselineDay(now)) <= mlaiBaselineCaptureSpan
}

func mlaiBaselineDue(account *Account, now time.Time) bool {
	if !mlaiBaselineWindowOpen(now) {
		return false
	}
	baseline := mlaiBaselineFromAccount(account)
	return baseline == nil || baseline.ResetAt != mlaiBaselineDay(now).Format(time.RFC3339)
}

func mlaiBaselineUpdates(now time.Time, runs int) map[string]any {
	encoded, err := json.Marshal(mlaiDailyBaseline{
		ResetAt:   mlaiBaselineDay(now).Format(time.RFC3339),
		Runs:      runs,
		SampledAt: now.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return nil
	}
	return map[string]any{mlaiUsageBaselineKey: string(encoded)}
}

func mlaiDailyRunsUsed(plan *MLAIPlanUsage, baseline *mlaiDailyBaseline) (int, bool) {
	if plan == nil || baseline == nil {
		return 0, false
	}
	reset, err := time.Parse(time.RFC3339, baseline.ResetAt)
	if err != nil {
		return 0, false
	}
	sampledAt, err := time.Parse(time.RFC3339, strings.TrimSpace(plan.SampledAt))
	if err != nil || sampledAt.Before(reset) || !sampledAt.Before(reset.Add(24*time.Hour)) {
		return 0, false
	}
	baselineAt, err := time.Parse(time.RFC3339, baseline.SampledAt)
	if err != nil || sampledAt.Before(baselineAt) {
		return 0, false
	}
	if plan.Runs < baseline.Runs {
		return 0, false
	}
	return plan.Runs - baseline.Runs, true
}

func mlaiOptionalInt64(value gjson.Result) *int64 {
	if !value.Exists() || value.Type == gjson.Null {
		return nil
	}
	parsed := value.Int()
	return &parsed
}

func mlaiExtraStrings(value any) []string {
	switch typed := value.(type) {
	case []string:
		return append([]string(nil), typed...)
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
				out = append(out, text)
			}
		}
		return out
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil
		}
		return strings.Split(typed, ",")
	}
	return nil
}

func mlaiExtraInt64(value any) int64 {
	switch typed := value.(type) {
	case float64:
		return int64(typed)
	case int:
		return int64(typed)
	case int64:
		return typed
	case string:
		var parsed int64
		_, _ = fmt.Sscanf(strings.TrimSpace(typed), "%d", &parsed)
		return parsed
	}
	return 0
}

func mlaiExtraString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []string:
		return strings.Join(typed, ",")
	}
	return ""
}

func (s *AccountTestService) testMLAIAccountConnection(c *gin.Context, account *Account, modelID string, prompt string) error {
	testModelID := strings.TrimSpace(modelID)
	if testModelID == "" {
		testModelID = DefaultMLAITestModel
	}
	if s.openaiGatewayService == nil {
		return s.sendErrorAndEnd(c, "OpenAI gateway service is not configured")
	}
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.Flush()
	s.sendEvent(c, TestEvent{Type: "test_start", Model: testModelID})
	s.sendEvent(c, TestEvent{Type: "status", Text: "Testing ML.ai run start and chat completions"})
	body := buildMLAITestChatBody(testModelID, prompt)
	run, err := s.openaiGatewayService.startMLAIGatewayRun(c.Request.Context(), account, body)
	if err != nil {
		return s.sendErrorAndEnd(c, err.Error())
	}
	gatewayURL, err := mlai.ChatCompletionsURL(run.Gateway)
	if err != nil {
		s.openaiGatewayService.finishMLAIRun(account, run, "error", mlai.FinishUsage{})
		return s.sendErrorAndEnd(c, err.Error())
	}
	adapted := applyMLAIRunBody(body, run, "")
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, gatewayURL, strings.NewReader(string(adapted)))
	if err != nil {
		s.openaiGatewayService.finishMLAIRun(account, run, "error", mlai.FinishUsage{})
		return s.sendErrorAndEnd(c, "Failed to create ML.ai gateway request")
	}
	mlai.NewClient(nil).ApplyGatewayHeaders(req.Header, run.Token, run.Caps, true)
	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	resp, err := s.httpUpstream.Do(req, proxyURL, account.ID, account.Concurrency)
	if err != nil {
		s.openaiGatewayService.finishMLAIRun(account, run, "error", mlai.FinishUsage{})
		return s.sendErrorAndEnd(c, "ML.ai gateway request failed: "+err.Error())
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		s.openaiGatewayService.finishMLAIRun(account, run, "error", mlai.FinishUsage{})
		return s.sendErrorAndEnd(c, "ML.ai gateway returned "+resp.Status)
	}
	wrapped := newMLAIRunResponseBody(resp.Body, func(state string, usage mlai.FinishUsage) {
		s.openaiGatewayService.finishMLAIRun(account, run, state, usage)
	})
	defer func() { _ = wrapped.Close() }()
	return s.processOpenAIChatCompletionsStream(c, wrapped)
}

func buildMLAITestChatBody(modelID, prompt string) []byte {
	text, _ := json.Marshal(prompt)
	if strings.TrimSpace(prompt) == "" {
		text = []byte(`"Reply with the single word PONG."`)
	}
	model, _ := json.Marshal(modelID)
	return []byte(`{"model":` + string(model) + `,"messages":[{"role":"user","content":` + string(text) + `}],"stream":true,"stream_options":{"include_usage":true}}`)
}

func MLAIModelOptions(account *Account, caps *mlai.Capabilities) []claude.Model {
	models := make([]claude.Model, 0)
	if caps != nil {
		for _, model := range caps.Models {
			if !model.Available || strings.TrimSpace(model.ID) == "" {
				continue
			}
			label := firstNonEmptyMLAI(model.Label, model.ID)
			models = append(models, claude.Model{ID: model.ID, Type: "model", DisplayName: label})
		}
	}
	if len(models) == 0 {
		for _, id := range DefaultMLAIModelIDs() {
			models = append(models, claude.Model{ID: id, Type: "model", DisplayName: id})
		}
	}
	if account == nil {
		return models
	}
	mapping := account.GetModelMapping()
	if len(mapping) == 0 {
		return models
	}
	out := make([]claude.Model, 0, len(models))
	for _, model := range models {
		mapped := account.GetMappedModel(model.ID)
		out = append(out, claude.Model{ID: model.ID, Type: "model", DisplayName: firstNonEmptyMLAI(mapped, model.ID)})
	}
	return out
}
