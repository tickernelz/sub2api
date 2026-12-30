package service

import (
	"context"
	"log/slog"
	"strings"
	"time"
)

const zhipuModelRateLimitReason = "zhipu_model_rate_limit"

var zhipuQuotaExhaustedCodes = map[string]struct{}{
	"1308": {},
	"1310": {},
	"1316": {},
	"1317": {},
	"1318": {},
	"1319": {},
	"1320": {},
	"1321": {},
}

var zhipuQuotaExhaustedMarkers = []string{
	"额度",
	"使用上限",
	"已用尽",
	"用完",
	"quota",
	"usage limit",
	"limit exhausted",
}

// applyZhipuReactive429 cools the whole account only when upstream reports an exhausted plan quota or balance;
// every other 429 cools just the requested model, because Z.AI applies request limits per model.
func (s *RateLimitService) applyZhipuReactive429(ctx context.Context, account *Account, responseBody []byte) bool {
	if s.cooldownZhipuQuotaToStatedReset(ctx, account, responseBody) {
		return true
	}
	_, quotaCode := zhipuQuotaExhaustedCodes[extractUpstreamErrorCode(responseBody)]
	if !quotaCode && cnProviderResponseIndicatesInsufficientBalance(responseBody) {
		s.handleCNProviderInsufficientBalance(ctx, account, extractUpstreamErrorMessage(responseBody))
		return true
	}
	if quotaCode || zhipuResponseMentionsExhaustedQuota(responseBody) {
		return account.IsCodingPlan() &&
			s.cooldownCNProviderToQuotaSnapshotReset(ctx, account, "429", "cn_coding_plan_rate_limited") != nil
	}
	return s.cooldownZhipuModel(ctx, account, responseBody)
}

func zhipuResponseMentionsExhaustedQuota(responseBody []byte) bool {
	body := strings.ToLower(string(responseBody))
	for _, marker := range zhipuQuotaExhaustedMarkers {
		if strings.Contains(body, marker) {
			return true
		}
	}
	return false
}

// cooldownZhipuModel returns false only when the request carries no model to scope the cooldown to.
func (s *RateLimitService) cooldownZhipuModel(ctx context.Context, account *Account, responseBody []byte) bool {
	modelKey := modelRateLimitKeyForUpstreamModelNotFound(ctx, account, tempUnschedulableModel(ctx, nil))
	if modelKey == "" {
		return false
	}
	code := extractUpstreamErrorCode(responseBody)
	cooldown, enabled := s.get429FallbackCooldown(ctx, account)
	if !enabled {
		slog.Info("zhipu_model_cooldown_ignored", "account_id", account.ID, "model", modelKey, "code", code)
		return true
	}
	resetAt := time.Now().Add(cooldown)
	if err := s.accountRepo.SetModelRateLimit(ctx, account.ID, modelKey, resetAt, zhipuModelRateLimitReason); err != nil {
		slog.Warn("zhipu_model_rate_limit_set_failed", "account_id", account.ID, "model", modelKey, "error", err)
		return true
	}
	slog.Info("zhipu_model_rate_limited", "account_id", account.ID, "model", modelKey, "code", code, "reset_at", resetAt.UTC())
	return true
}
