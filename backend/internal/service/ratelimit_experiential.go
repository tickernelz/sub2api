package service

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

const (
	experientialAccountActionCooldown = 10 * time.Minute
	experientialModelCooldown         = 10 * time.Minute

	experientialAccountActionReason  = "experiential_account_action"
	experientialPaymentModelReason   = "experiential_payment_required"
	experientialForbiddenModelReason = "experiential_model_forbidden"
)

var experientialAccountActionCodes = map[string]struct{}{
	"card_required":    {},
	"email_unverified": {},
	"org_under_review": {},
}

var experientialModelForbiddenCodes = map[string]struct{}{
	"model_not_granted":            {},
	"model_location_not_supported": {},
	"org_kyc_required":             {},
	"uncensored_access_suspended":  {},
}

func (s *RateLimitService) handleExperientialPaymentRequired(
	ctx context.Context,
	account *Account,
	responseBody []byte,
	upstreamMsg string,
	requestedModel string,
) bool {
	code := experientialErrorCode(responseBody, upstreamMsg)
	if _, accountAction := experientialAccountActionCodes[code]; accountAction {
		return s.tempUnschedulableExperiential(ctx, account, code, upstreamMsg)
	}
	requestedModel = strings.TrimSpace(requestedModel)
	if requestedModel == "" {
		return s.tempUnschedulableExperiential(ctx, account, code, upstreamMsg)
	}
	reason := experientialPaymentModelReason
	if code != "" {
		reason += ": " + code
	}
	s.applyExperientialModelCooldown(ctx, account, requestedModel, reason)
	return true
}

func (s *RateLimitService) handleExperientialForbidden(
	ctx context.Context,
	account *Account,
	upstreamMsg string,
	responseBody []byte,
	requestedModel string,
) bool {
	code := experientialErrorCode(responseBody, upstreamMsg)
	if code == "" && isExperientialPermissionNotGranted(responseBody, upstreamMsg) {
		code = "model_not_granted"
	}
	if code == "uncensored_end_user_suspended" {
		slog.Info(
			"experiential_forbidden_end_user_failover",
			"account_id", account.ID,
			"code", code,
		)
		return true
	}
	if _, known := experientialModelForbiddenCodes[code]; !known {
		slog.Info(
			"experiential_forbidden_failover_only",
			"account_id", account.ID,
			"code", code,
			"upstream_message", upstreamMsg,
		)
		return true
	}
	requestedModel = strings.TrimSpace(requestedModel)
	if requestedModel == "" {
		slog.Warn(
			"experiential_forbidden_without_model",
			"account_id", account.ID,
			"code", code,
			"upstream_message", upstreamMsg,
		)
		return true
	}
	reason := experientialForbiddenModelReason
	if code != "" {
		reason += ": " + code
	}
	s.applyExperientialModelCooldown(ctx, account, requestedModel, reason)
	return true
}

func (s *RateLimitService) tempUnschedulableExperiential(
	ctx context.Context,
	account *Account,
	code string,
	upstreamMsg string,
) bool {
	reason := experientialAccountActionReason
	if code != "" {
		reason += ": " + code
	}
	until := time.Now().Add(experientialAccountActionCooldown)
	s.notifyAccountSchedulingBlocked(account, until, reason)
	if err := s.accountRepo.SetTempUnschedulable(ctx, account.ID, until, reason); err != nil {
		slog.Warn(
			"experiential_account_action_set_temp_unschedulable_failed",
			"account_id", account.ID,
			"code", code,
			"error", err,
		)
		return true
	}
	slog.Info(
		"experiential_account_action_temp_unschedulable",
		"account_id", account.ID,
		"code", code,
		"until", until.UTC(),
		"upstream_message", upstreamMsg,
	)
	return true
}

func (s *RateLimitService) applyExperientialModelCooldown(
	ctx context.Context,
	account *Account,
	requestedModel string,
	reason string,
) {
	modelKey := modelRateLimitKeyForUpstreamModelNotFound(ctx, account, requestedModel)
	if modelKey == "" {
		slog.Warn(
			"experiential_model_cooldown_missing_model_key",
			"account_id", account.ID,
			"requested_model", requestedModel,
			"reason", reason,
		)
		return
	}
	now := time.Now()
	until := now.Add(experientialModelCooldown)
	setAccountModelRateLimitSnapshot(account, modelKey, until, reason, now)
	if err := s.accountRepo.SetModelRateLimit(ctx, account.ID, modelKey, until, reason); err != nil {
		slog.Warn(
			"experiential_model_rate_limit_set_failed",
			"account_id", account.ID,
			"model", modelKey,
			"reason", reason,
			"error", err,
		)
		return
	}
	slog.Info(
		"experiential_model_rate_limited",
		"account_id", account.ID,
		"model", modelKey,
		"reason", reason,
		"until", until.UTC(),
	)
}

func experientialErrorCode(responseBody []byte, upstreamMsg string) string {
	if code := strings.ToLower(strings.TrimSpace(extractUpstreamErrorCode(responseBody))); code != "" {
		return code
	}
	message := strings.TrimSpace(upstreamMsg)
	if message == "" {
		message = strings.TrimSpace(extractUpstreamErrorMessage(responseBody))
	}
	separator := strings.IndexByte(message, ':')
	if separator <= 0 {
		return ""
	}
	candidate := strings.ToLower(strings.TrimSpace(message[:separator]))
	if !isExperientialErrorCodeToken(candidate) {
		return ""
	}
	return candidate
}

func isExperientialErrorCodeToken(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

func isExperientialPermissionNotGranted(responseBody []byte, upstreamMsg string) bool {
	message := strings.ToLower(strings.TrimSpace(upstreamMsg))
	if message == "" {
		message = strings.ToLower(strings.TrimSpace(extractUpstreamErrorMessage(responseBody)))
	}
	if !strings.Contains(message, "not granted") {
		return false
	}
	errorType := strings.ToLower(strings.TrimSpace(gjson.GetBytes(responseBody, "error.type").String()))
	return errorType == "" || errorType == "permission_error"
}
