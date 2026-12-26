package mlai

import (
	"errors"
	"net/http"
	"strings"
)

const (
	CodeStartUnavailable = "start_unavailable"
	CodeDailyRunLimit    = "daily_run_limit"
	CodeDailyRunUpgrade  = "daily_run_upgrade"
	CodeTrialHours       = "trial_hours"
	CodeBillingLimit     = "billing_limit"
	CodeSignInRequired   = "sign_in_required"
	CodeRunTokenInvalid  = "run_token_invalid"
	CodeRunLimitReached  = "limit_reached"
	CodeRunStepLimit     = "step_limit"
	CodeRunBudgetLimit   = "budget_exceeded"
	CodeNotConfigured    = "not_configured"
)

type Error struct {
	Status   int
	Code     string
	Message  string
	Step     string
	RetryKey string
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	code := strings.TrimSpace(e.Code)
	if code == "" {
		code = "http_error"
	}
	message := strings.TrimSpace(e.Message)
	if message == "" {
		message = http.StatusText(e.Status)
	}
	return "mlai: " + code + ": " + message
}

func ErrorCode(err error) string {
	var apiErr *Error
	if errors.As(err, &apiErr) {
		return apiErr.Code
	}
	return ""
}

func IsStartUnavailable(err error) (*Error, bool) {
	var apiErr *Error
	if errors.As(err, &apiErr) && apiErr.Code == CodeStartUnavailable && apiErr.RetryKey != "" {
		return apiErr, true
	}
	return nil, false
}

func IsDailyLimit(err error) bool {
	code := ErrorCode(err)
	return code == CodeDailyRunLimit || code == CodeDailyRunUpgrade
}

func IsSignInRequired(err error) bool {
	if ErrorCode(err) == CodeSignInRequired {
		return true
	}
	return StatusCode(err) == http.StatusUnauthorized
}

func StatusCode(err error) int {
	var apiErr *Error
	if errors.As(err, &apiErr) {
		return apiErr.Status
	}
	return 0
}

func IsRunLimitCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case CodeRunLimitReached, CodeRunStepLimit, CodeRunBudgetLimit, "step_limit_reached", "budget_limit":
		return true
	}
	return false
}
