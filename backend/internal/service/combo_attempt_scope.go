package service

import (
	"context"
	"errors"
	"net/http"
	"sync"
)

type ComboRequestScope struct {
	Alias      string
	BillingKey *APIKey

	mu               sync.Mutex
	admitted         bool
	refused          bool
	platformLimited  bool
	checkedPlatforms map[string]struct{}
}

func NewComboRequestScope(alias string, billingKey *APIKey) *ComboRequestScope {
	return &ComboRequestScope{Alias: alias, BillingKey: billingKey, checkedPlatforms: make(map[string]struct{})}
}

func (s *ComboRequestScope) KeyForTarget(group *Group) *APIKey {
	if s == nil || s.BillingKey == nil || group == nil {
		return nil
	}
	cloned := *s.BillingKey
	groupID := group.ID
	cloned.GroupID = &groupID
	cloned.Group = group
	cloned.comboScope = s
	return &cloned
}

func (s *ComboRequestScope) checkEligibility(platform string, full func() error, platformOnly func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.admitted {
		if err := full(); err != nil {
			if isUserPlatformQuotaExhausted(err) {
				s.platformLimited = true
			} else {
				s.refused = true
			}
			return err
		}
		s.admitted = true
		s.checkedPlatforms[platform] = struct{}{}
		return nil
	}
	if _, checked := s.checkedPlatforms[platform]; checked {
		return nil
	}
	if err := platformOnly(); err != nil {
		return err
	}
	s.checkedPlatforms[platform] = struct{}{}
	return nil
}

// StopsRequest reports whether the failure concerns the caller rather than the attempted model.
func (s *ComboRequestScope) StopsRequest(status int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refused || status == http.StatusTooManyRequests && !s.admitted && !s.platformLimited
}

func isUserPlatformQuotaExhausted(err error) bool {
	return errors.Is(err, ErrUserPlatformDailyQuotaExhausted) ||
		errors.Is(err, ErrUserPlatformWeeklyQuotaExhausted) ||
		errors.Is(err, ErrUserPlatformMonthlyQuotaExhausted)
}

func comboScopeOf(apiKey *APIKey) *ComboRequestScope {
	if apiKey == nil || apiKey.comboScope == nil || apiKey.comboScope.BillingKey == nil {
		return nil
	}
	return apiKey.comboScope
}

func ComboBillingKey(apiKey *APIKey) *APIKey {
	if scope := comboScopeOf(apiKey); scope != nil {
		return scope.BillingKey
	}
	return apiKey
}

type comboAttemptCtxKey struct{}

type comboAttemptContext struct {
	excludedAccountIDs map[int64]struct{}
}

func WithComboAttempt(ctx context.Context, excludedAccountIDs map[int64]struct{}) context.Context {
	return context.WithValue(ctx, comboAttemptCtxKey{}, &comboAttemptContext{excludedAccountIDs: excludedAccountIDs})
}

func IsComboAttempt(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	_, ok := ctx.Value(comboAttemptCtxKey{}).(*comboAttemptContext)
	return ok
}

func ComboExcludedAccountIDs(ctx context.Context) map[int64]struct{} {
	excluded := make(map[int64]struct{})
	if ctx == nil {
		return excluded
	}
	if attempt, ok := ctx.Value(comboAttemptCtxKey{}).(*comboAttemptContext); ok {
		for accountID := range attempt.excludedAccountIDs {
			excluded[accountID] = struct{}{}
		}
	}
	return excluded
}

func sameAccountAttemptLimit(ctx context.Context, configured int) int {
	if IsComboAttempt(ctx) && configured > 1 {
		return 1
	}
	return configured
}
