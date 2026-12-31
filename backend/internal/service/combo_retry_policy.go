package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

const (
	ComboErrorClassTransient    = "transient"
	ComboErrorClassAccount      = "account"
	ComboErrorClassTimeout      = "timeout"
	ComboErrorClassRejected     = "rejected"
	ComboErrorClassRefused      = "refused"
	ComboErrorClassCanceled     = "canceled"
	ComboErrorClassUnsupported  = "unsupported_input"
	ComboErrorClassUnknown      = "unknown"
	ComboErrorClassUnavailable  = "unavailable"
	ComboErrorClassBlocked      = "request_blocked"
	ComboErrorClassPartialWrite = "partial_output"
)

type ComboNextAction string

const (
	ComboActionSuccess       ComboNextAction = "success"
	ComboActionRetryModel    ComboNextAction = "retry_model"
	ComboActionNextModel     ComboNextAction = "next_model"
	ComboActionStopCanceled  ComboNextAction = "stop_canceled"
	ComboActionStopPartial   ComboNextAction = "stop_partial_output"
	ComboActionStopRequest   ComboNextAction = "stop_request"
	ComboActionStopExhausted ComboNextAction = "stop_exhausted"
)

type ComboAttemptFailure struct {
	StatusCode     int
	ErrorClass     string
	Duration       time.Duration
	StreamStarted  bool
	ClientCanceled bool
	Reason         string
}

type ComboRetryDecision struct {
	Action     ComboNextAction
	ErrorClass string
	Reason     string
}

func comboFailureCountsAgainstModel(class string) bool {
	switch class {
	case ComboErrorClassRejected, ComboErrorClassRefused, ComboErrorClassUnsupported, ComboErrorClassUnavailable:
		return false
	default:
		return true
	}
}

func ClassifyComboFailure(failure ComboAttemptFailure) string {
	if failure.ClientCanceled {
		return ComboErrorClassCanceled
	}
	if strings.TrimSpace(failure.ErrorClass) != "" {
		return strings.ToLower(strings.TrimSpace(failure.ErrorClass))
	}
	if failure.StreamStarted {
		return ComboErrorClassPartialWrite
	}
	switch failure.StatusCode {
	case http.StatusTooManyRequests,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusPaymentRequired:
		return ComboErrorClassAccount
	case http.StatusBadRequest,
		http.StatusNotFound,
		http.StatusRequestEntityTooLarge,
		http.StatusUnprocessableEntity:
		return ComboErrorClassRejected
	case http.StatusRequestTimeout:
		return ComboErrorClassTimeout
	case http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return ComboErrorClassTransient
	case 0:
		return ComboErrorClassTransient
	default:
		return ComboErrorClassUnknown
	}
}

func ClassifyComboFailoverError(err error, duration time.Duration) ComboAttemptFailure {
	failure := ComboAttemptFailure{Duration: duration}
	if err == nil {
		return failure
	}
	if errors.Is(err, context.Canceled) {
		failure.ClientCanceled = true
		return failure
	}
	var failoverErr *UpstreamFailoverError
	if errors.As(err, &failoverErr) && failoverErr != nil {
		failure.StatusCode = failoverErr.StatusCode
		failure.Reason = string(failoverErr.Reason)
		switch {
		case failoverErr.Stage == GatewayFailureStageAccountAuth || failoverErr.IsCredentialFailure():
			failure.ErrorClass = ComboErrorClassAccount
		case failoverErr.Stage == GatewayFailureStageRequestCompatibility:
			failure.ErrorClass = ComboErrorClassRejected
		case failoverErr.ConnectionResetBeforeOutput || failoverErr.StreamReadErrorCode != "":
			failure.ErrorClass = ComboErrorClassTransient
		}
		if failoverErr.ConnectionResetBeforeOutput || failoverErr.StreamReadErrorCode != "" {
			failure.StreamStarted = false
		}
		return failure
	}
	if errors.Is(err, context.DeadlineExceeded) {
		failure.ErrorClass = ComboErrorClassTimeout
	}
	return failure
}

func DecideComboRetry(failure ComboAttemptFailure, attemptsUsed int, maxAttempts int, retryWindow time.Duration) ComboRetryDecision {
	class := ClassifyComboFailure(failure)
	decision := ComboRetryDecision{ErrorClass: class}
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	if retryWindow <= 0 {
		retryWindow = 5 * time.Second
	}
	switch class {
	case ComboErrorClassCanceled:
		decision.Action = ComboActionStopCanceled
		decision.Reason = "client canceled"
		return decision
	case ComboErrorClassPartialWrite:
		decision.Action = ComboActionStopPartial
		decision.Reason = "output already sent to client"
		return decision
	case ComboErrorClassBlocked:
		decision.Action = ComboActionStopRequest
		decision.Reason = "request refused for this key"
		return decision
	case ComboErrorClassRejected, ComboErrorClassRefused, ComboErrorClassTimeout, ComboErrorClassUnsupported, ComboErrorClassUnavailable:
		decision.Action = ComboActionNextModel
		decision.Reason = "no retry for " + class
		return decision
	}
	if attemptsUsed >= maxAttempts {
		decision.Action = ComboActionNextModel
		decision.Reason = "attempt budget reached"
		return decision
	}
	if failure.Duration > retryWindow {
		decision.Action = ComboActionNextModel
		decision.Reason = "failed attempt ran longer than retry window"
		return decision
	}
	decision.Action = ComboActionRetryModel
	decision.Reason = "quick retry within budget"
	return decision
}
