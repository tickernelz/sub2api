package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

const (
	upstreamQuickRetryMax          = 2
	upstreamQuickRetryBaseDelay    = 200 * time.Millisecond
	upstreamQuickRetryCountPrefix  = "upstream_quick_retry_count:"
	upstreamQuickRetryAvailableKey = "upstream_quick_retry_available"
)

type upstreamQuickRetryPendingKey struct{}

// ForwardWithUpstreamQuickRetry replays forward on the same account after an upstream-side failure, while the client holds no output or only replayable reasoning.
func ForwardWithUpstreamQuickRetry[T any](ctx context.Context, c *gin.Context, account *Account, forward func(context.Context) (*T, error)) (*T, error) {
	defer setUpstreamQuickRetryAvailable(c, false)
	var lastErr error
	for {
		pending := upstreamQuickRetriesRemaining(c, account) > 0
		setUpstreamQuickRetryAvailable(c, pending)
		attemptCtx := ctx
		if pending {
			attemptCtx = context.WithValue(ctx, upstreamQuickRetryPendingKey{}, true)
		}
		sizeBefore := OpenAICompactKeepaliveAdjustedWrittenSize(c)
		result, err := forward(attemptCtx)
		var failoverErr *UpstreamFailoverError
		if errors.As(err, &failoverErr) && lastErr != nil && failoverErr.IsCredentialFailure() {
			return result, lastErr
		}
		replayable := UpstreamOutputReplayable(c)
		if replayable && failoverErr != nil {
			failoverErr.RetryableOnSameAccount = false
		}
		if err == nil || !pending || !upstreamQuickRetryAllowed(err) ||
			(OpenAICompactKeepaliveAdjustedWrittenSize(c) != sizeBefore && !replayable) ||
			upstreamQuickRetriesRemaining(c, account) <= 0 ||
			ctx.Err() != nil || c.Request.Context().Err() != nil {
			return result, err
		}
		lastErr = err
		noteUpstreamQuickRetry(c, account)
		retry := upstreamQuickRetryMax - upstreamQuickRetriesRemaining(c, account)
		logger.FromContext(ctx).Warn("gateway.upstream_quick_retry",
			zap.Int64("account_id", account.ID),
			zap.String("platform", account.Platform),
			zap.Int("retry", retry),
			zap.Int("retry_max", upstreamQuickRetryMax),
			zap.String("error", sanitizeUpstreamErrorMessage(err.Error())),
		)
		if !waitUpstreamQuickRetry(c.Request.Context(), retry) {
			return result, err
		}
	}
}

func upstreamQuickRetryAllowed(err error) bool {
	var failoverErr *UpstreamFailoverError
	if errors.As(err, &failoverErr) {
		return upstreamQuickRetryFailoverAllowed(failoverErr)
	}
	var streamReadErr *openAIUpstreamStreamReadError
	return !errors.As(err, &streamReadErr) && isUpstreamReadFailureReplayable(err)
}

func isUpstreamReadFailureReplayable(err error) bool {
	return isOpenAIUpstreamConnectionResetError(err) && !openAIUpstreamRequestMayHaveReachedUpstreamViaPlugin(err)
}

func upstreamQuickRetryFailoverAllowed(failoverErr *UpstreamFailoverError) bool {
	if !failoverErr.ShouldRetryNextAccount() ||
		failoverErr.SkipQuickRetry || failoverErr.RetryableOnSameAccount ||
		failoverErr.SafeToFailoverAfterWrite || failoverErr.BoundUpstreamPassthrough ||
		failoverErr.streamUsageLimitReached || failoverErr.UpstreamRetryAfter > 0 ||
		failoverErr.Stage == GatewayFailureStageAccountAuth ||
		failoverErr.Stage == GatewayFailureStageRequestCompatibility ||
		failoverErr.ClientStatusCode == http.StatusBadRequest {
		return false
	}
	return isQuickRetryableUpstreamStatus(failoverErr.StatusCode) ||
		(failoverErr.StatusCode == http.StatusForbidden && isTransientUpstreamErrorPayload(failoverErr.ResponseBody))
}

func isQuickRetryableUpstreamStatus(statusCode int) bool {
	return statusCode >= http.StatusInternalServerError && statusCode < 600 && statusCode != 529
}

func isTransientUpstreamErrorPayload(body []byte) bool {
	upstreamErr := gjson.GetBytes(body, "error")
	if !upstreamErr.IsObject() {
		return false
	}
	switch upstreamErr.Get("type").String() {
	case "api_error", "server_error", "internal_server_error", "internal_error", "timeout_error", "upstream_error":
		return true
	default:
		return isQuickRetryableUpstreamStatus(int(upstreamErr.Get("code").Int()))
	}
}

func upstreamQuickRetriesRemaining(c *gin.Context, account *Account) int {
	if c == nil || c.Request == nil || account == nil || IsComboAttempt(c.Request.Context()) {
		return 0
	}
	if account.Platform == PlatformAntigravity && account.Type != AccountTypeAPIKey && account.Type != AccountTypeUpstream {
		return 0
	}
	if account.IsPoolMode() && account.GetPoolModeRetryCount() == 0 {
		return 0
	}
	return upstreamQuickRetryMax - c.GetInt(upstreamQuickRetryCountKey(account))
}

func upstreamQuickRetrySpent(c *gin.Context, account *Account) bool {
	return c != nil && account != nil && c.GetInt(upstreamQuickRetryCountKey(account)) >= upstreamQuickRetryMax
}

func noteUpstreamQuickRetry(c *gin.Context, account *Account) {
	if c == nil || account == nil {
		return
	}
	key := upstreamQuickRetryCountKey(account)
	c.Set(key, c.GetInt(key)+1)
}

func upstreamQuickRetryCountKey(account *Account) string {
	return upstreamQuickRetryCountPrefix + strconv.FormatInt(account.ID, 10)
}

func setUpstreamQuickRetryAvailable(c *gin.Context, available bool) {
	if c != nil {
		c.Set(upstreamQuickRetryAvailableKey, available)
	}
}

func waitUpstreamQuickRetry(ctx context.Context, retry int) bool {
	timer := time.NewTimer(time.Duration(max(retry, 1)) * upstreamQuickRetryBaseDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func upstreamQuickRetryPending(ctx context.Context) bool {
	pending, _ := ctx.Value(upstreamQuickRetryPendingKey{}).(bool)
	return pending
}

// upstreamReadQuickRetryError hands a read failure back for replay, on this account or the next, instead of answering the client.
func upstreamReadQuickRetryError(c *gin.Context, err error) error {
	replayable := UpstreamOutputReplayable(c)
	idle := replayable && errors.Is(err, errAnthropicNativeStreamIdle)
	if !idle && !isUpstreamReadFailureReplayable(err) && !errors.Is(err, ErrOpenAIUpstreamStreamTruncated) {
		return nil
	}
	spent := c != nil && !replayable && !c.GetBool(upstreamQuickRetryAvailableKey)
	if !upstreamAttemptReplaceable(c, spent) {
		return nil
	}
	failoverErr := &UpstreamFailoverError{StatusCode: http.StatusBadGateway, ResponseBody: openAITransportFailoverBody, SkipQuickRetry: idle}
	if replayable || spent {
		failoverErr.StreamReadErrorCode, failoverErr.ClientMessage = classifyOpenAIUpstreamStreamReadError(err)
	}
	if idle {
		return fmt.Errorf("%w: %w", failoverErr, err)
	}
	return failoverErr
}

// upstreamPayloadQuickRetryError hands an upstream error payload carried by a 200 response back for replay.
func upstreamPayloadQuickRetryError(c *gin.Context, payload []byte) error {
	if !isTransientUpstreamErrorPayload(payload) {
		return nil
	}
	return pendingUpstreamQuickRetryError(c, payload)
}

func pendingUpstreamQuickRetryError(c *gin.Context, body []byte) error {
	if !upstreamAttemptReplaceable(c, false) {
		return nil
	}
	return &UpstreamFailoverError{StatusCode: http.StatusBadGateway, ResponseBody: body}
}

// upstreamAttemptReplaceable reports whether a retry, or the next account when anotherAccount is set, can still answer the client.
func upstreamAttemptReplaceable(c *gin.Context, anotherAccount bool) bool {
	if c == nil || GetOpsCyberPolicy(c) != nil || GetOpsOpenAISafety(c) != nil {
		return false
	}
	available, managed := c.Get(upstreamQuickRetryAvailableKey)
	return managed && (UpstreamOutputReplayable(c) || (!c.Writer.Written() && (anotherAccount || available == true)))
}

func geminiSameAccountRetryAllowed(account *Account, statusCode int, body []byte) bool {
	return statusCode != http.StatusTooManyRequests || (account.IsVertexServiceAccount() && isVertexSharedCapacity429(body))
}
