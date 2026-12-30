package service

import (
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestComboScopeBillsTheOriginalKey(t *testing.T) {
	billingGroup := &Group{ID: 1}
	original := &APIKey{ID: 5, GroupID: &billingGroup.ID, Group: billingGroup}
	attempt := NewComboRequestScope("work-assistant", original).KeyForTarget(&Group{ID: 2})

	require.Equal(t, int64(2), *attempt.GroupID)
	require.Same(t, original, ComboBillingKey(attempt))
	require.Equal(t, int64(1), *original.GroupID)
}

func TestComboScopeChecksEligibilityOncePerRequest(t *testing.T) {
	scope := NewComboRequestScope("work-assistant", &APIKey{ID: 5})
	full, platform := 0, 0
	check := func(name string) error {
		return scope.checkEligibility(name, func() error { full++; return nil }, func() error { platform++; return nil })
	}
	for _, name := range []string{PlatformOpenAI, PlatformOpenAI, PlatformAnthropic, PlatformAnthropic} {
		require.NoError(t, check(name))
	}
	require.Equal(t, 1, full)
	require.Equal(t, 1, platform)
}

func TestComboScopeStopsOnlyForCallerFailures(t *testing.T) {
	deny := func(err error) *ComboRequestScope {
		scope := NewComboRequestScope("work-assistant", &APIKey{ID: 5})
		require.Error(t, scope.checkEligibility(PlatformOpenAI, func() error { return err }, nil))
		return scope
	}
	require.True(t, deny(errors.New("insufficient balance")).StopsRequest(http.StatusForbidden))
	require.False(t, deny(ErrUserPlatformDailyQuotaExhausted).StopsRequest(http.StatusTooManyRequests))
	require.True(t, NewComboRequestScope("work-assistant", &APIKey{ID: 5}).StopsRequest(http.StatusTooManyRequests))
	require.False(t, NewComboRequestScope("work-assistant", &APIKey{ID: 5}).StopsRequest(http.StatusServiceUnavailable))
}
