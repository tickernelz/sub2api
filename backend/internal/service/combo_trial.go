package service

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/tidwall/gjson"
)

var ErrComboTestNeedsKey = infraerrors.BadRequest("COMBO_TEST_NEEDS_KEY", "the test needs an active API key in a group that can use this combo")

// ComboTrial marks a test request: it reaches the combo before activation and collects what every attempt did.
type ComboTrial struct {
	ComboKey string

	mu         sync.Mutex
	attempts   []ComboTrialAttempt
	sentEffort *string
}

type ComboTrialAttempt struct {
	GroupID       int64  `json:"group_id"`
	ModelID       string `json:"model_id"`
	UpstreamModel string `json:"upstream_model"`
	AccountID     int64  `json:"account_id"`
	AccountName   string `json:"account_name"`
	Effort        string `json:"effort"`
	Success       bool   `json:"success"`
	StatusCode    int    `json:"status_code"`
	ErrorClass    string `json:"error_class"`
	Message       string `json:"message"`
	DurationMs    int64  `json:"duration_ms"`
}

type comboTrialCtxKey struct{}

func WithComboTrial(ctx context.Context, trial *ComboTrial) context.Context {
	return context.WithValue(ctx, comboTrialCtxKey{}, trial)
}

func ComboTrialFromContext(ctx context.Context) *ComboTrial {
	trial, _ := ctx.Value(comboTrialCtxKey{}).(*ComboTrial)
	return trial
}

// Covers reports whether the trial is for this combo.
func (t *ComboTrial) Covers(comboKey string) bool {
	return t != nil && strings.EqualFold(t.ComboKey, strings.TrimSpace(comboKey))
}

// ObserveComboTrialRequest notes the effort in the body that leaves for the provider, after every conversion.
func ObserveComboTrialRequest(req *http.Request) {
	if req == nil || req.GetBody == nil {
		return
	}
	trial := ComboTrialFromContext(req.Context())
	if trial == nil {
		return
	}
	reader, err := req.GetBody()
	if err != nil {
		return
	}
	defer func() { _ = reader.Close() }()
	body, err := io.ReadAll(reader)
	if err != nil || !gjson.GetBytes(body, "model").Exists() {
		return
	}
	effort := ""
	for _, path := range []string{"reasoning_effort", "reasoning.effort", "output_config.effort"} {
		if effort = gjson.GetBytes(body, path).String(); effort != "" {
			break
		}
	}
	switch thinking := gjson.GetBytes(body, "thinking.type").String(); {
	case thinking == "disabled":
		effort = ComboEffortNone
	case thinking == "enabled" && effort == "":
		return
	}
	trial.mu.Lock()
	defer trial.mu.Unlock()
	trial.sentEffort = &effort
}

func (t *ComboTrial) Record(entry ComboPlanEntry, outcome ComboAttemptOutcome, upstreamModel, message string) {
	if t == nil {
		return
	}
	attempt := ComboTrialAttempt{
		GroupID: entry.Target.GroupID, ModelID: entry.Target.ModelID, UpstreamModel: upstreamModel,
		AccountID: outcome.AccountID, Effort: entry.Effort.Effective, Success: outcome.succeeded(),
		StatusCode: outcome.StatusCode, DurationMs: outcome.Duration.Milliseconds(),
	}
	if !attempt.Success {
		attempt.ErrorClass, attempt.Message = ClassifyComboFailure(outcome.failure()), message
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.sentEffort != nil {
		attempt.Effort, t.sentEffort = *t.sentEffort, nil
	}
	t.attempts = append(t.attempts, attempt)
}

// TrialAttempts returns the collected attempts with account names.
func (s *ComboService) TrialAttempts(ctx context.Context, trial *ComboTrial) ([]ComboTrialAttempt, error) {
	trial.mu.Lock()
	attempts := append([]ComboTrialAttempt{}, trial.attempts...)
	trial.mu.Unlock()
	var accountIDs []int64
	for _, attempt := range attempts {
		if attempt.AccountID > 0 && !slices.Contains(accountIDs, attempt.AccountID) {
			accountIDs = append(accountIDs, attempt.AccountID)
		}
	}
	if len(accountIDs) == 0 {
		return attempts, nil
	}
	accounts, err := s.accountRepo.GetByIDs(ctx, accountIDs)
	if err != nil {
		return nil, err
	}
	for i := range attempts {
		for _, account := range accounts {
			if account.ID == attempts[i].AccountID {
				attempts[i].AccountName = account.Name
			}
		}
	}
	return attempts, nil
}

// KeyForComboTest picks the user's oldest usable key whose group may call the combo.
func (s *APIKeyService) KeyForComboTest(ctx context.Context, userID int64, combo *ComboModel) (*APIKey, error) {
	keys, _, err := s.apiKeyRepo.ListByUserID(ctx, userID, pagination.PaginationParams{Page: 1, PageSize: 1000, SortBy: "id", SortOrder: pagination.SortOrderAsc}, APIKeyListFilters{Status: StatusAPIKeyActive})
	if err != nil {
		return nil, err
	}
	for i := range keys {
		key := &keys[i]
		if key.Group == nil || !key.Group.IsActive() || key.Group.ClaudeCodeOnly || !combo.AllowsGroup(key.Group.ID) ||
			key.IsExpired() || key.IsQuotaExhausted() || len(key.IPWhitelist) > 0 || len(key.IPBlacklist) > 0 {
			continue
		}
		return key, nil
	}
	return nil, ErrComboTestNeedsKey
}
