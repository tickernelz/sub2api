package service

import (
	"context"
	"maps"
	"time"
)

type ComboAttemptOutcome struct {
	StatusCode     int
	Error          error
	Duration       time.Duration
	FirstTokenMs   int
	AccountID      int64
	Committed      bool
	ClientCanceled bool
	ErrorClass     string
	Reason         string
}

func (o ComboAttemptOutcome) succeeded() bool {
	if o.Error != nil || o.ClientCanceled {
		return false
	}
	return o.StatusCode == 0 || (o.StatusCode >= 200 && o.StatusCode < 300)
}

func (o ComboAttemptOutcome) failure() ComboAttemptFailure {
	return ComboAttemptFailure{
		StatusCode:     o.StatusCode,
		ErrorClass:     o.ErrorClass,
		Duration:       o.Duration,
		StreamStarted:  o.Committed,
		ClientCanceled: o.ClientCanceled,
		Reason:         o.Reason,
	}
}

type ComboAttemptCall struct {
	Combo            *ComboModel
	Entry            ComboPlanEntry
	AttemptNumber    int
	FailedAccountIDs map[int64]struct{}
}

func (c ComboAttemptCall) UnusableAccountIDs() map[int64]struct{} {
	unusable := make(map[int64]struct{}, len(c.FailedAccountIDs)+len(c.Entry.Target.ExcludedAccountIDs)+len(c.Entry.AvoidedAccountIDs))
	maps.Copy(unusable, c.FailedAccountIDs)
	for _, accountIDs := range [][]int64{c.Entry.Target.ExcludedAccountIDs, c.Entry.AvoidedAccountIDs} {
		for _, accountID := range accountIDs {
			unusable[accountID] = struct{}{}
		}
	}
	return unusable
}

type ComboAttemptRunner interface {
	RunComboAttempt(ctx context.Context, call ComboAttemptCall) ComboAttemptOutcome
}

type ComboExecutionRequest struct {
	ComboKey        string
	Endpoint        string
	AccessGroupID   int64
	HasImage        bool
	HasVideo        bool
	HasTools        bool
	RequestedEffort string
	CanUseGroup     func(ctx context.Context, group *Group) bool
	Runner          ComboAttemptRunner
}

type ComboExecutionResult struct {
	Outcome        ComboAttemptOutcome
	Success        bool
	Attempted      bool
	Rejected       bool
	RejectReason   string
	StopReason     string
	LastErrorClass string
	Revision       int64
	Attempts       int
}

type ComboOrchestrator struct {
	service *ComboService
	builder *ComboPlanBuilder
}

func NewComboOrchestrator(service *ComboService) *ComboOrchestrator {
	return &ComboOrchestrator{service: service, builder: NewComboPlanBuilder(service)}
}

func (o *ComboOrchestrator) Execute(ctx context.Context, req ComboExecutionRequest) ComboExecutionResult {
	result := ComboExecutionResult{}
	if o == nil || o.service == nil || req.Runner == nil {
		result.Rejected = true
		result.RejectReason = ComboSkipReasonComboInactive
		return result
	}
	maxAttempts, retryWindow, _ := o.service.ComboAttemptBudget()
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	attemptsByTarget := make(map[ComboTargetKey]int)
	failedAccounts := make(map[ComboTargetKey]map[int64]struct{})
	exhausted := make(map[ComboTargetKey]struct{})
	claudeRefused := false
	totalLimit := maxAttempts * comboTargetsLimit
	var lastOutcome ComboAttemptOutcome

	for result.Attempts < totalLimit {
		if ctx != nil && ctx.Err() != nil {
			lastOutcome.ClientCanceled = true
			if lastOutcome.Error == nil {
				lastOutcome.Error = ctx.Err()
			}
			result.Outcome = lastOutcome
			return result
		}
		plan, err := o.builder.Rebuild(ctx, ComboPlanRequest{
			ComboKey:        req.ComboKey,
			Endpoint:        req.Endpoint,
			AccessGroupID:   req.AccessGroupID,
			HasImage:        req.HasImage,
			HasVideo:        req.HasVideo,
			HasTools:        req.HasTools,
			RequestedEffort: req.RequestedEffort,
			CanUseGroup:     req.CanUseGroup,
		})
		if err != nil {
			if !result.Attempted {
				result.Rejected = true
				result.RejectReason = "config_unavailable"
			} else {
				result.StopReason = "config_unavailable"
			}
			result.Outcome = lastOutcome
			return result
		}
		result.Revision = plan.Revision
		if plan.Rejected {
			if !result.Attempted {
				result.Rejected = true
				result.RejectReason = plan.Reason
			} else {
				result.StopReason = plan.Reason
			}
			result.Outcome = lastOutcome
			return result
		}
		entry, ok := nextComboEntry(plan, exhausted, attemptsByTarget, maxAttempts, claudeRefused)
		if !ok {
			if !result.Attempted {
				result.Rejected = true
				result.RejectReason = comboRejectReason(plan.Skipped)
			}
			result.Outcome = lastOutcome
			return result
		}
		key := ComboKeyForTarget(entry.Target)
		if len(failedAccounts[key]) > 0 && !hasUntriedComboAccount(entry, failedAccounts[key]) {
			if result.LastErrorClass == ComboErrorClassAccount {
				exhausted[key] = struct{}{}
				continue
			}
			delete(failedAccounts, key)
		}
		attemptsByTarget[key]++
		attemptNumber := attemptsByTarget[key]

		startedAt := time.Now()
		call := ComboAttemptCall{
			Combo:         plan.Combo,
			Entry:         entry,
			AttemptNumber: attemptNumber,
		}
		if existing := failedAccounts[key]; len(existing) > 0 {
			call.FailedAccountIDs = make(map[int64]struct{}, len(existing))
			for accountID := range existing {
				call.FailedAccountIDs[accountID] = struct{}{}
			}
		}
		outcome := req.Runner.RunComboAttempt(ctx, call)
		if outcome.Duration <= 0 {
			outcome.Duration = time.Since(startedAt)
		}
		result.Attempted = true
		result.Attempts++
		result.Outcome = outcome
		lastOutcome = outcome

		success := outcome.succeeded()
		record := ComboAttemptRecord{
			APIType:         req.Endpoint,
			ComboTargetID:   entry.Target.ID,
			GroupID:         entry.Target.GroupID,
			ModelID:         entry.Target.ModelID,
			AccountID:       outcome.AccountID,
			DurationMs:      int(outcome.Duration.Milliseconds()),
			FirstTokenMs:    outcome.FirstTokenMs,
			TargetEffort:    entry.Effort.Target,
			EffectiveEffort: entry.Effort.Effective,
			ComboRevision:   plan.Revision,
			Reason:          outcome.Reason,
		}
		if success {
			record.Outcome = "success"
			o.service.RecordComboTargetSuccess(ctx, entry.Target)
			o.service.RecordComboAttempt(ctx, plan.Combo, record, attemptNumber)
			result.Success = true
			return result
		}
		if outcome.AccountID > 0 {
			if failedAccounts[key] == nil {
				failedAccounts[key] = make(map[int64]struct{})
			}
			failedAccounts[key][outcome.AccountID] = struct{}{}
		}
		failure := outcome.failure()
		decision := DecideComboRetry(failure, attemptNumber, maxAttempts, retryWindow)
		record.Outcome = "failure"
		record.ErrorClass = decision.ErrorClass
		result.LastErrorClass = decision.ErrorClass
		claudeRefused = claudeRefused || decision.ErrorClass == ComboErrorClassRefused
		if record.Reason == "" {
			record.Reason = decision.Reason
		}
		o.service.RecordComboAttempt(ctx, plan.Combo, record, attemptNumber)

		switch decision.Action {
		case ComboActionStopCanceled:
			outcome.ClientCanceled = true
			result.Outcome = outcome
			return result
		case ComboActionStopPartial:
			outcome.Committed = true
			result.Outcome = outcome
			return result
		case ComboActionStopRequest:
			result.StopReason = decision.ErrorClass
			return result
		}
		if comboFailureCountsAgainstModel(decision.ErrorClass) {
			o.service.ApplyComboTargetFailure(ctx, entry.Target)
		}
		switch decision.Action {
		case ComboActionRetryModel:
			continue
		default:
			exhausted[key] = struct{}{}
		}
	}
	result.Outcome = lastOutcome
	return result
}

func hasUntriedComboAccount(entry ComboPlanEntry, tried map[int64]struct{}) bool {
	for _, accountID := range entry.AccountIDs {
		if _, failed := tried[accountID]; !failed {
			return true
		}
	}
	return false
}

func comboRejectReason(skipped []ComboPlanSkip) string {
	reason := ""
	for _, skip := range skipped {
		switch skip.Reason {
		case ComboSkipReasonNoReadyAccounts, ComboSkipReasonResting:
			return ComboSkipReasonNoReadyAccounts
		}
		if reason == "" {
			reason = skip.Reason
		}
	}
	if reason == "" {
		return ComboSkipReasonNoReadyAccounts
	}
	return reason
}

func nextComboEntry(
	plan ComboRoutePlan,
	exhausted map[ComboTargetKey]struct{},
	attemptsByTarget map[ComboTargetKey]int,
	maxAttempts int,
	skipClaude bool,
) (ComboPlanEntry, bool) {
	for _, entry := range plan.Entries {
		key := ComboKeyForTarget(entry.Target)
		if _, done := exhausted[key]; done {
			continue
		}
		if attemptsByTarget[key] >= maxAttempts {
			continue
		}
		if skipClaude && (isClaudeModelName(entry.Target.ModelID) || isClaudeModelName(entry.UpstreamModels...)) {
			continue
		}
		return entry, true
	}
	return ComboPlanEntry{}, false
}
