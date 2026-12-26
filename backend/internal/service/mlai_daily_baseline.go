package service

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

func (s *OpenAIGatewayService) rememberMLAIBaselineAccount(account *Account) {
	if s == nil || account == nil || !account.IsMLAI() {
		return
	}
	s.mlaiBaselineAccounts.Store(account.ID, account)
}

func (s *OpenAIGatewayService) captureMLAIDailyBaselines() {
	now := time.Now().UTC()
	s.mlaiBaselineAccounts.Range(func(key, value any) bool {
		account, ok := value.(*Account)
		if !ok {
			s.mlaiBaselineAccounts.Delete(key)
			return true
		}
		s.captureMLAIDailyBaseline(account, now)
		return true
	})
}

func (s *OpenAIGatewayService) captureMLAIDailyBaseline(account *Account, now time.Time) {
	if s == nil || account == nil || !account.IsMLAI() {
		return
	}
	if !mlaiBaselineDue(account, now) {
		return
	}
	client, err := account.mlaiClientWithProxy()
	if err != nil {
		return
	}
	probeCtx, cancel := context.WithTimeout(context.Background(), mlaiSettingsTimeout)
	defer cancel()
	billing, err := client.FetchBilling(probeCtx, account.GetMLAIDeviceToken())
	if err != nil || billing == nil {
		return
	}
	updates := mlaiBaselineUpdates(now, billing.Runs)
	if len(updates) == 0 {
		return
	}
	mergeAccountExtra(account, updates)
	if s.accountRepo == nil || account.ID <= 0 {
		return
	}
	if err := s.accountRepo.UpdateExtra(probeCtx, account.ID, updates); err != nil {
		logger.L().Warn("mlai_daily_baseline_persist_failed", zap.Int64("account_id", account.ID), zap.Error(err))
	}
}
