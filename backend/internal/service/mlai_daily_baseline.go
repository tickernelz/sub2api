package service

import (
	"context"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

func (s *OpenAIGatewayService) rememberMLAIBaselineAccount(account *Account) {
	if s == nil || account == nil || account.ID <= 0 || !account.IsMLAI() {
		return
	}
	s.mlaiBaselineAccounts.Store(account.ID, struct{}{})
}

func (s *OpenAIGatewayService) captureMLAIDailyBaselines(now time.Time) {
	if s == nil || s.accountRepo == nil || !mlaiBaselineWindowOpen(now) {
		return
	}
	s.mlaiBaselineAccounts.Range(func(key, _ any) bool {
		accountID, ok := key.(int64)
		if !ok {
			s.mlaiBaselineAccounts.Delete(key)
			return true
		}
		account, err := s.loadMLAIBaselineAccount(accountID)
		if errors.Is(err, ErrAccountNotFound) {
			s.mlaiBaselineAccounts.Delete(key)
			return true
		}
		if err != nil {
			logger.L().Warn("mlai_daily_baseline_load_failed", zap.Int64("account_id", accountID), zap.Error(err))
			return true
		}
		s.captureMLAIDailyBaseline(account, now)
		return true
	})
}

func (s *OpenAIGatewayService) loadMLAIBaselineAccount(accountID int64) (*Account, error) {
	ctx, cancel := context.WithTimeout(context.Background(), mlaiSettingsTimeout)
	defer cancel()
	return s.accountRepo.GetByID(ctx, accountID)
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
