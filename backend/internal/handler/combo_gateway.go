package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const comboRequestBlockedKey = "combo_request_blocked"

var errComboAttemptFailed = errors.New("combo attempt failed")

func markComboRequestBlocked(c *gin.Context, decision *securityaudit.Decision) {
	if decision != nil && !decision.AllowNextStage {
		c.Set(comboRequestBlockedKey, true)
	}
}

// ComboRoute answers requests whose model is a combo alias and passes every other request through.
func (h *GatewayHandler) ComboRoute(dispatch gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if h == nil || h.comboService == nil || c.Request == nil || c.Request.Method != http.MethodPost ||
			!h.comboService.HasReservedAliases(c.Request.Context()) {
			c.Next()
			return
		}
		body, model, ok := comboRequestModel(c)
		if !ok {
			return
		}
		if !h.comboService.IsReservedAlias(c.Request.Context(), model) {
			c.Next()
			return
		}
		h.serveCombo(c, strings.ToLower(model), body, dispatch)
		c.Abort()
	}
}

func comboRequestModel(c *gin.Context) ([]byte, string, bool) {
	if model := strings.TrimSpace(c.Param("model")); model != "" {
		return nil, model, true
	}
	if action := strings.Trim(c.Param("modelAction"), "/ "); action != "" {
		model, _, _ := strings.Cut(action, ":")
		return nil, model, true
	}
	contentType := c.GetHeader("Content-Type")
	if contentType != "" && !strings.Contains(strings.ToLower(contentType), "json") {
		return nil, "", true
	}
	body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		if !middleware2.RejectRequestBodyReadError(c, "middleware.combo_route", err) {
			middleware2.AbortWithRequestBodyReadFailure(c, "middleware.combo_route", err)
		}
		return nil, "", false
	}
	requestmodel.ResetRequestBody(c.Request, body)
	return body, strings.TrimSpace(requestmodel.FromBodyForRoute(c.FullPath(), contentType, body)), true
}

func comboEndpointForRoute(fullPath string) string {
	path := strings.TrimPrefix(strings.TrimPrefix(fullPath, "/backend-api/codex"), "/v1")
	switch path {
	case "/messages":
		return service.CompositeRouteEndpointMessages
	case "/messages/count_tokens":
		return service.CompositeRouteEndpointCountTokens
	case "/chat/completions":
		return service.CompositeRouteEndpointChatCompletions
	case "/responses", "/responses/*subpath":
		return service.CompositeRouteEndpointResponses
	default:
		return ""
	}
}

func (h *GatewayHandler) serveCombo(c *gin.Context, alias string, body []byte, dispatch gin.HandlerFunc) {
	endpoint := comboEndpointForRoute(c.FullPath())
	if endpoint == "" {
		writeComboError(c, http.StatusBadRequest, fmt.Sprintf("Model %q is a combo and works with Messages, Chat Completions and Responses only", alias))
		return
	}
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil || apiKey.Group == nil {
		writeComboError(c, http.StatusNotFound, comboRejectMessage(alias, service.ComboSkipReasonGroupNotAllowed))
		return
	}
	stream := gjson.GetBytes(body, "stream").Bool()
	setOpsRequestContext(c, alias, stream)
	media := detectComboRequestMedia(body)
	runner := &comboRequestRunner{
		c:        c,
		endpoint: endpoint,
		body:     body,
		stream:   stream,
		scope:    service.NewComboRequestScope(alias, apiKey),
		client:   &comboClientStream{startedAt: time.Now()},
		dispatch: dispatch,
	}
	canUseGroup := func(ctx context.Context, group *service.Group) bool {
		return group.ID == apiKey.Group.ID ||
			(h.cfg != nil && h.cfg.RunMode == config.RunModeSimple) ||
			h.apiKeyService.CanUserUseGroup(ctx, apiKey.User, group)
	}
	execution := service.ComboExecutionRequest{
		ComboKey:        alias,
		Endpoint:        endpoint,
		AccessGroupID:   apiKey.Group.ID,
		HasImage:        media.HasImage,
		HasVideo:        media.HasVideo,
		HasTools:        comboRequestHasTools(body, endpoint),
		RequestedEffort: comboRequestedEffort(body, endpoint),
		CanUseGroup:     canUseGroup,
		Runner:          runner,
	}
	previousResponseID := strings.TrimSpace(gjson.GetBytes(body, "previous_response_id").String())
	if previousResponseID != "" && h.openAIGatewayService != nil {
		execution.CanUseGroup = func(ctx context.Context, group *service.Group) bool {
			return canUseGroup(ctx, group) && h.openAIGatewayService.HasPreviousResponseBinding(ctx, &group.ID, previousResponseID)
		}
	}
	orchestrator := service.NewComboOrchestrator(h.comboService)
	result := orchestrator.Execute(c.Request.Context(), execution)
	if previousResponseID != "" && result.Rejected && result.RejectReason == service.ComboSkipReasonGroupNotAllowed {
		execution.CanUseGroup = canUseGroup
		result = orchestrator.Execute(c.Request.Context(), execution)
	}
	runner.adoptLastAttempt()
	if result.Success || result.Outcome.Committed || result.Outcome.ClientCanceled {
		return
	}
	if result.Rejected {
		writeComboError(c, comboRejectStatus(result.RejectReason), comboRejectMessage(alias, result.RejectReason))
		return
	}
	runner.replayLastFailure(alias)
}

type comboRequestRunner struct {
	c        *gin.Context
	endpoint string
	body     []byte
	stream   bool
	scope    *service.ComboRequestScope
	client   *comboClientStream
	dispatch gin.HandlerFunc

	last           *gin.Context
	lastWriter     *comboAttemptWriter
	lastTarget     service.ComboTargetKey
	upstreamErrors []*service.OpsUpstreamErrorEvent
}

func (r *comboRequestRunner) RunComboAttempt(ctx context.Context, call service.ComboAttemptCall) service.ComboAttemptOutcome {
	body, err := buildComboAttemptBody(r.body, r.endpoint, call.Entry, call.Combo)
	if err != nil {
		return service.ComboAttemptOutcome{Error: err, ErrorClass: service.ComboErrorClassRejected, Reason: "request body could not be adapted"}
	}
	startedAt := time.Now()
	writer := newComboAttemptWriter(r.c.Writer, r.endpoint, r.stream, r.client)
	attempt := r.c.Copy()
	attempt.Writer = writer
	writer.refused = func() bool { return service.ClaudeRefused(attempt) }
	attemptCtx := service.WithComboAttempt(context.WithValue(ctx, ctxkey.Group, call.Entry.Group), call.UnusableAccountIDs())
	attempt.Request = r.c.Request.Clone(attemptCtx)
	requestmodel.ResetRequestBody(attempt.Request, body)
	attempt.Set(string(middleware2.ContextKeyAPIKey), r.scope.KeyForTarget(call.Entry.Group))
	target := service.ComboKeyForTarget(call.Entry.Target)
	if r.last != nil && r.lastTarget == target {
		for _, key := range []string{securityAuditCompletedContextKey, pendingAccountModerationContextKey} {
			if value, ok := r.last.Get(key); ok {
				attempt.Set(key, value)
			}
		}
	}
	r.last, r.lastWriter, r.lastTarget = attempt, writer, target

	r.dispatch(attempt)

	r.collectUpstreamErrors(attempt)
	message := comboFailureMessage(attempt, writer)
	outcome := r.outcome(ctx, attempt, writer)
	outcome.Duration = time.Since(startedAt)
	service.ComboTrialFromContext(ctx).Record(call.Entry, outcome, attempt.GetString(service.OpsUpstreamModelKey), message)
	if writer.committed {
		outcome.FirstTokenMs = int(writer.committedAt.Sub(startedAt).Milliseconds())
	}
	if !r.stream {
		outcome.FirstTokenMs = 0
	}
	return outcome
}

func (r *comboRequestRunner) outcome(ctx context.Context, attempt *gin.Context, writer *comboAttemptWriter) service.ComboAttemptOutcome {
	outcome := service.ComboAttemptOutcome{AccountID: boundAccountIDFromGinContext(attempt)}
	streamErrors := service.GetOpsStreamErrors(attempt)
	refused := service.ClaudeRefused(attempt)
	if writer.committed {
		outcome.Committed = true
		if len(streamErrors) > 0 {
			outcome.Error = errComboAttemptFailed
			outcome.StatusCode = comboFailureStatus(attempt, writer, streamErrors)
		}
		switch {
		case refused:
			outcome.Error = errComboAttemptFailed
			outcome.Reason = "Claude refused after output was sent"
		case ctx.Err() != nil:
			outcome.ClientCanceled = true
			outcome.Error = ctx.Err()
		}
		return outcome
	}
	if ctx.Err() != nil {
		outcome.ClientCanceled = true
		outcome.Error = ctx.Err()
		return outcome
	}
	if writer.holdsCompleteResponse() {
		if err := writer.commit(); err != nil {
			outcome.Error = err
			outcome.ClientCanceled = true
		}
		outcome.Committed = true
		return outcome
	}
	outcome.Error = errComboAttemptFailed
	outcome.StatusCode = comboFailureStatus(attempt, writer, streamErrors)
	switch {
	case refused:
		outcome.ErrorClass = service.ComboErrorClassRefused
	case attempt.GetBool(comboRequestBlockedKey) || r.scope.StopsRequest(writer.status):
		outcome.ErrorClass = service.ComboErrorClassBlocked
	case outcome.AccountID == 0 && writer.status >= http.StatusTooManyRequests:
		outcome.ErrorClass = service.ComboErrorClassUnavailable
		outcome.Reason = "no account could take the request"
	}
	return outcome
}

func comboFailureMessage(attempt *gin.Context, writer *comboAttemptWriter) string {
	if value, ok := attempt.Get(service.OpsUpstreamErrorsKey); ok {
		events, _ := value.([]*service.OpsUpstreamErrorEvent)
		for i := len(events) - 1; i >= 0; i-- {
			if message := strings.TrimSpace(events[i].Message); message != "" {
				return message
			}
		}
	}
	return strings.TrimSpace(gjson.GetBytes(writer.buffer.Bytes(), "error.message").String())
}

func comboFailureStatus(attempt *gin.Context, writer *comboAttemptWriter, streamErrors []service.OpsStreamError) int {
	if status := attempt.GetInt(service.OpsUpstreamStatusCodeKey); status >= http.StatusBadRequest {
		return status
	}
	for _, streamError := range streamErrors {
		if streamError.UpstreamStatus >= http.StatusBadRequest {
			return streamError.UpstreamStatus
		}
	}
	if writer.status >= http.StatusBadRequest {
		return writer.status
	}
	return http.StatusBadGateway
}

func (r *comboRequestRunner) collectUpstreamErrors(attempt *gin.Context) {
	if value, ok := attempt.Get(service.OpsUpstreamErrorsKey); ok {
		if events, ok := value.([]*service.OpsUpstreamErrorEvent); ok {
			r.upstreamErrors = append(r.upstreamErrors, events...)
		}
	}
}

func (r *comboRequestRunner) adoptLastAttempt() {
	if r.last == nil {
		return
	}
	for key, value := range r.last.Keys {
		switch key {
		case string(middleware2.ContextKeyAPIKey), opsModelKey:
		default:
			r.c.Set(key, value)
		}
	}
	if len(r.upstreamErrors) > 0 {
		r.c.Set(service.OpsUpstreamErrorsKey, r.upstreamErrors)
	}
	if accountID := boundAccountIDFromGinContext(r.last); accountID > 0 {
		r.c.Request = r.c.Request.WithContext(context.WithValue(r.c.Request.Context(), ctxkey.AccountID, accountID))
	}
}

func (r *comboRequestRunner) replayLastFailure(alias string) {
	writer := r.lastWriter
	message := fmt.Sprintf("Every model in combo %q failed to answer", alias)
	if writer == nil || writer.buffer.Len() == 0 {
		writeComboError(r.c, http.StatusBadGateway, message)
		return
	}
	if r.client.opened && writer.status >= http.StatusBadRequest {
		if upstream := strings.TrimSpace(gjson.GetBytes(writer.buffer.Bytes(), "error.message").String()); upstream != "" {
			message = upstream
		}
		writeComboStreamError(r.c, writer.status, message)
		return
	}
	if writer.status < http.StatusBadRequest && !writer.failedBeforeOutput() {
		writeComboError(r.c, http.StatusBadGateway, message)
		return
	}
	_ = writer.commit()
}

func writeComboError(c *gin.Context, status int, message string) {
	if c.Writer.Written() {
		writeComboStreamError(c, status, message)
		return
	}
	if status < http.StatusInternalServerError {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
	}
	errorType := "invalid_request_error"
	switch {
	case status == http.StatusNotFound:
		errorType = "not_found_error"
	case status >= http.StatusInternalServerError:
		errorType = "api_error"
	}
	envelope := gin.H{"error": gin.H{"type": errorType, "message": message}}
	if strings.Contains(c.FullPath(), "/messages") {
		envelope["type"] = "error"
	}
	c.JSON(status, envelope)
}

func writeComboStreamError(c *gin.Context, status int, message string) {
	service.MarkOpsStreamError(c, "api_error", message, status)
	if inboundIsResponses(c) && writeResponsesFailedSSE(c, "api_error", "", message) {
		return
	}
	event := gin.H{"error": gin.H{"type": "api_error", "message": message}}
	if strings.Contains(c.FullPath(), "/messages") {
		event["type"] = "error"
	}
	c.SSEvent("error", event)
	c.Writer.Flush()
}

func comboRejectStatus(reason string) int {
	switch reason {
	case service.ComboSkipReasonComboInactive, service.ComboSkipReasonGroupNotAllowed, service.ComboSkipReasonModelNotAllowed:
		return http.StatusNotFound
	case service.ComboSkipReasonComboMediaDenied, service.ComboSkipReasonVisionUnsupported, service.ComboSkipReasonVideoUnsupported, service.ComboSkipReasonVideoEndpoint,
		service.ComboSkipReasonEndpoint, service.ComboSkipReasonToolsNeedResponses, service.ComboSkipReasonReasoningRequired:
		return http.StatusBadRequest
	default:
		return http.StatusServiceUnavailable
	}
}

func comboRejectMessage(alias, reason string) string {
	switch reason {
	case service.ComboSkipReasonComboInactive, service.ComboSkipReasonGroupNotAllowed, service.ComboSkipReasonModelNotAllowed:
		return fmt.Sprintf("Model %q is not available for this API key", alias)
	case service.ComboSkipReasonComboMediaDenied:
		return fmt.Sprintf("Combo %q does not accept this kind of attachment", alias)
	case service.ComboSkipReasonVisionUnsupported:
		return fmt.Sprintf("No model in combo %q can read images", alias)
	case service.ComboSkipReasonVideoUnsupported:
		return fmt.Sprintf("No model in combo %q can read video", alias)
	case service.ComboSkipReasonVideoEndpoint:
		return fmt.Sprintf("No model in combo %q can read video through this API", alias)
	case service.ComboSkipReasonEndpoint:
		return fmt.Sprintf("No model in combo %q supports this API", alias)
	case service.ComboSkipReasonToolsNeedResponses:
		return fmt.Sprintf("No model in combo %q can call tools: its accounts only support Chat Completions and the model needs Responses for tool calls", alias)
	case service.ComboSkipReasonReasoningRequired:
		return fmt.Sprintf("No model in combo %q supports the required reasoning effort", alias)
	default:
		return fmt.Sprintf("No model in combo %q is ready right now", alias)
	}
}
