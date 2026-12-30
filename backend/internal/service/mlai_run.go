package service

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/mlai"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"go.uber.org/zap"
)

const (
	mlaiStartAttempts         = 4
	mlaiDailyHoldDuration     = 10 * time.Minute
	mlaiFinishTimeout         = 10 * time.Second
	mlaiTaskMaxBytes          = 4000
	mlaiProjectFolderLabel    = "sub2api"
	mlaiSessionRenewWindow    = 30 * 24 * time.Hour
	mlaiBudgetPersistInterval = 60 * time.Second
	mlaiRunJSONBufferMax      = 256 * 1024
)

var mlaiStartBackoff = []time.Duration{3 * time.Second, 8 * time.Second, 15 * time.Second}

type mlaiUpstreamDoer struct {
	upstream HTTPUpstream
	proxyURL string
	account  *Account
}

func (d mlaiUpstreamDoer) Do(req *http.Request) (*http.Response, error) {
	return d.upstream.Do(req, d.proxyURL, d.account.ID, d.account.Concurrency)
}

func (s *OpenAIGatewayService) mlaiClientFor(account *Account) *mlai.Client {
	var doer mlai.Doer
	if s != nil && s.httpUpstream != nil && account != nil {
		proxyURL := ""
		if account.ProxyID != nil && account.Proxy != nil {
			proxyURL = account.Proxy.URL()
		}
		doer = mlaiUpstreamDoer{upstream: s.httpUpstream, proxyURL: proxyURL, account: account}
	}
	return account.mlaiClient(doer)
}

func (s *OpenAIGatewayService) startMLAIRun(ctx context.Context, account *Account, requestedModel, effort, task string) (*mlai.StartResult, error) {
	return s.startMLAIRunWithClient(ctx, s.mlaiClientFor(account), account, requestedModel, effort, task)
}

func (s *OpenAIGatewayService) startMLAIRunWithClient(ctx context.Context, client *mlai.Client, account *Account, requestedModel, effort, task string) (*mlai.StartResult, error) {
	project := mlaiProjectID(account)
	request := mlai.StartRequest{
		Project:       project,
		Folder:        mlaiFolderLabel(account),
		Model:         requestedModel,
		Effort:        effort,
		Mode:          mlai.RunModeApprove,
		Task:          task,
		Steps:         mlai.MaxRunSteps,
		FolderProject: project,
	}
	deviceToken, tokenErr := s.mlaiDeviceToken(ctx, client, account)
	if tokenErr != nil {
		return nil, tokenErr
	}
	if request.RequestID == "" {
		request.RequestID = uuid.NewString()
	}
	var lastErr error
	for attempt := 0; attempt < mlaiStartAttempts; attempt++ {
		result, err := client.StartRun(ctx, deviceToken, request)
		if err == nil {
			return result, nil
		}
		lastErr = err
		if attempt < upstreamQuickRetryMax && ctx.Err() == nil && isMLAIStartQuickRetryable(err) {
			if !waitUpstreamQuickRetry(ctx, attempt+1) {
				return nil, ctx.Err()
			}
			continue
		}
		apiErr, retryable := mlai.IsStartUnavailable(err)
		if !retryable || attempt >= len(mlaiStartBackoff) {
			break
		}
		request.RetryKey = apiErr.RetryKey
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(mlaiStartBackoff[attempt]):
		}
	}
	return nil, lastErr
}

func isMLAIStartQuickRetryable(err error) bool {
	if _, startUnavailable := mlai.IsStartUnavailable(err); startUnavailable || mlai.IsDailyLimit(err) || mlai.IsSignInRequired(err) {
		return false
	}
	status := mlai.StatusCode(err)
	return isQuickRetryableUpstreamStatus(status) || (status == 0 && isOpenAIUpstreamConnectionResetError(err))
}

func (s *OpenAIGatewayService) startMLAIGatewayRun(ctx context.Context, account *Account, body []byte) (*mlai.StartResult, error) {
	billingModel := resolveOpenAIForwardModel(account, gjson.GetBytes(body, "model").String(), "")
	runModel := strings.TrimSpace(billingModel)
	effort := gjson.GetBytes(body, "reasoning_effort").String()
	if strings.TrimSpace(effort) == "" {
		effort = mlai.DefaultRunEffort
	}
	task := mlaiTaskFromBody(body)
	run, err := s.startMLAIRun(ctx, account, runModel, effort, task)
	if err != nil {
		return nil, s.mlaiRunFailoverError(account, nil, err)
	}
	s.recordMLAIRunBudget(account, run)
	return run, nil
}

func (s *OpenAIGatewayService) recordMLAIRunBudget(account *Account, run *mlai.StartResult) {
	if s == nil || account == nil || run == nil {
		return
	}
	if run.Budget <= 0 && run.AccountTokensLeft <= 0 {
		return
	}
	updates := map[string]any{
		mlaiUsageRunBudgetKey:  run.Budget,
		mlaiUsageTokensLeftKey: run.AccountTokensLeft,
	}
	mergeAccountExtra(account, updates)
	if s.accountRepo == nil || account.ID <= 0 {
		return
	}
	now := time.Now()
	if last, ok := s.mlaiBudgetPersistAt.Load(account.ID); ok {
		if at, isTime := last.(time.Time); isTime && now.Sub(at) < mlaiBudgetPersistInterval {
			return
		}
	}
	s.mlaiBudgetPersistAt.Store(account.ID, now)
	go func() {
		persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.accountRepo.UpdateExtra(persistCtx, account.ID, updates); err != nil {
			logger.L().Warn("mlai_run_budget_persist_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		}
	}()
}

func (a *Account) mlaiGatewayHeaders(header http.Header, runToken string, caps mlai.StartCaps, stream bool) {
	for key := range header {
		if strings.EqualFold(key, "Accept-Language") {
			header.Del(key)
		}
	}
	mlai.NewClient(nil).ApplyGatewayHeaders(header, runToken, caps, stream)
}

func mlaiFolderLabel(account *Account) string {
	if account == nil {
		return mlaiProjectFolderLabel
	}
	name := strings.TrimSpace(account.Name)
	var cleaned strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			_, _ = cleaned.WriteRune(r)
		default:
			_, _ = cleaned.WriteRune('-')
		}
	}
	label := strings.Trim(cleaned.String(), "-.")
	if len(label) > 80 {
		label = label[:80]
	}
	if label == "" {
		return mlaiProjectFolderLabel
	}
	return label
}

const (
	mlaiSessionRenewRetryCooldown = 10 * time.Minute
	mlaiSessionExpiresKey         = "expires_at"
)

func (s *OpenAIGatewayService) mlaiDeviceToken(ctx context.Context, client *mlai.Client, account *Account) (string, error) {
	token := ""
	if account != nil {
		token = account.GetMLAIDeviceToken()
	}
	if token == "" {
		return "", &mlai.Error{Status: http.StatusUnauthorized, Code: mlai.CodeSignInRequired, Message: "sign in to ML AI Code first"}
	}
	if s == nil || client == nil || account == nil {
		return token, nil
	}
	expires := account.GetCredentialAsInt64(mlaiSessionExpiresKey)
	if expires <= 0 || time.Until(time.UnixMilli(expires)) > mlaiSessionRenewWindow {
		return token, nil
	}
	now := time.Now()
	if last, ok := s.mlaiSessionRenewAt.Load(account.ID); ok {
		if at, isTime := last.(time.Time); isTime && now.Sub(at) < mlaiSessionRenewRetryCooldown {
			return token, nil
		}
	}
	s.mlaiSessionRenewAt.Store(account.ID, now)
	renewCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mlaiFinishTimeout)
	defer cancel()
	renewed, err := client.RenewSession(renewCtx, token)
	if err != nil {
		logger.L().Warn("mlai_session_renew_failed", zap.Int64("account_id", account.ID), zap.Error(err))
		return token, nil
	}
	if renewed == nil || !renewed.Renewed || renewed.Token == "" {
		return token, nil
	}
	credentials := shallowCopyMap(account.Credentials)
	credentials[mlaiDeviceTokenKey] = renewed.Token
	if renewed.Expires > 0 {
		credentials[mlaiSessionExpiresKey] = renewed.Expires
	}
	credentials["last_refresh"] = now.UTC().Format(time.RFC3339)
	if err := persistAccountCredentials(renewCtx, s.accountRepo, account, credentials); err != nil {
		logger.L().Warn("mlai_session_renew_persist_failed", zap.Int64("account_id", account.ID), zap.Error(err))
	}
	return renewed.Token, nil
}

func mlaiProjectID(account *Account) string {
	seed := "mlai-project"
	if account != nil {
		seed = "mlai-project:" + account.Platform + ":" + uuid.NewSHA1(uuid.NameSpaceURL, []byte(account.Name)).String()
	}
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte(seed)).String()
}

func mlaiTaskFromBody(body []byte) string {
	messages := gjson.GetBytes(body, "messages")
	if messages.IsArray() {
		items := messages.Array()
		for index := len(items) - 1; index >= 0; index-- {
			message := items[index]
			if message.Get("role").String() != "user" {
				continue
			}
			content := message.Get("content")
			text := ""
			if content.Type == gjson.String {
				text = content.String()
			} else if content.IsArray() {
				parts := make([]string, 0, len(content.Array()))
				for _, part := range content.Array() {
					if part.Get("text").Exists() {
						parts = append(parts, part.Get("text").String())
					}
				}
				text = strings.Join(parts, "\n")
			}
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			if len(text) > mlaiTaskMaxBytes {
				text = mlaiTruncateAtRuneBoundary(text, mlaiTaskMaxBytes)
			}
			return text
		}
	}
	if input := strings.TrimSpace(gjson.GetBytes(body, "input").String()); input != "" {
		if len(input) > mlaiTaskMaxBytes {
			input = mlaiTruncateAtRuneBoundary(input, mlaiTaskMaxBytes)
		}
		return input
	}
	return "Continue the conversation."
}

func mlaiTruncateAtRuneBoundary(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

func applyMLAIRunBody(body []byte, run *mlai.StartResult, requestedEffort string) []byte {
	updated := body
	if model, err := sjson.SetBytes(updated, "model", mlai.GatewayMainModel); err == nil {
		updated = model
	}
	if run != nil {
		effort := strings.TrimSpace(requestedEffort)
		if effort == "" {
			effort = gjson.GetBytes(updated, "reasoning_effort").String()
		}
		if clamped := mlai.ClampEffort(run.Caps.Efforts, effort); clamped != "" {
			if withEffort, err := sjson.SetBytes(updated, "reasoning_effort", clamped); err == nil {
				updated = withEffort
			}
		} else if removed, err := sjson.DeleteBytes(updated, "reasoning_effort"); err == nil {
			updated = removed
		}
		if run.Caps.TokensField() == "max_completion_tokens" {
			if maxTokens := gjson.GetBytes(updated, "max_tokens"); maxTokens.Exists() {
				if withField, err := sjson.SetBytes(updated, "max_completion_tokens", maxTokens.Value()); err == nil {
					updated = withField
				}
				if removed, err := sjson.DeleteBytes(updated, "max_tokens"); err == nil {
					updated = removed
				}
			}
		}
	}
	if withUsage, err := ensureOpenAIChatStreamUsage(updated); err == nil {
		updated = withUsage
	}
	if run != nil {
		updated = mlai.ApplyGatewayBody(updated, run.Caps)
	}
	return updated
}

type mlaiRunResponseBody struct {
	source      io.ReadCloser
	reader      *bufio.Reader
	pending     []byte
	usage       mlai.FinishUsage
	onClose     func(string, mlai.FinishUsage)
	onRelease   func(string, mlai.FinishUsage)
	once        sync.Once
	sawError    bool
	sawTerminal bool
	sawStream   bool
	jsonBody    []byte
}

func newMLAIRunResponseBody(source io.ReadCloser, onClose func(string, mlai.FinishUsage)) *mlaiRunResponseBody {
	return &mlaiRunResponseBody{source: source, reader: bufio.NewReader(source), onClose: onClose}
}

func (b *mlaiRunResponseBody) withRelease(onRelease func(string, mlai.FinishUsage)) *mlaiRunResponseBody {
	b.onRelease = onRelease
	return b
}

func mlaiWeightedTokens(usage gjson.Result) int {
	if !usage.Exists() {
		return 0
	}
	prompt := int(usage.Get("prompt_tokens").Int())
	completion := int(usage.Get("completion_tokens").Int())
	cached := int(usage.Get("prompt_tokens_details.cached_tokens").Int())
	if cached <= 0 {
		cached = int(usage.Get("cached_tokens").Int())
	}
	if prompt > 0 || completion > 0 {
		if cached > prompt {
			cached = prompt
		}
		weighted := float64(prompt-cached) + 0.2*float64(cached) + 3*float64(completion)
		if total := int(math.Round(weighted)); total > 0 {
			return total
		}
	}
	return int(usage.Get("total_tokens").Int())
}

func (b *mlaiRunResponseBody) finishState() string {
	switch {
	case b.sawError:
		return "error"
	case b.sawTerminal:
		return "completed"
	default:
		return "stopped"
	}
}

func (b *mlaiRunResponseBody) Read(p []byte) (int, error) {
	for len(b.pending) == 0 {
		line, err := b.reader.ReadBytes('\n')
		if len(line) > 0 {
			b.observeLine(line)
			b.pending = line
		}
		if err != nil {
			if len(b.pending) > 0 {
				break
			}
			return 0, err
		}
	}
	n := copy(p, b.pending)
	b.pending = b.pending[n:]
	return n, nil
}

func (b *mlaiRunResponseBody) Close() error {
	err := b.source.Close()
	b.once.Do(func() {
		b.finalizeBufferedJSON()
		state, usage := b.finishState(), b.usage
		if b.onRelease != nil {
			b.onRelease(state, usage)
		}
		if b.onClose != nil {
			go b.onClose(state, usage)
		}
	})
	return err
}

func (b *mlaiRunResponseBody) finalizeBufferedJSON() {
	if b.sawStream || len(b.jsonBody) == 0 {
		return
	}
	parsed := gjson.ParseBytes(b.jsonBody)
	if usage := parsed.Get("usage"); usage.Exists() {
		if total := mlaiWeightedTokens(usage); total > 0 {
			b.usage.Tokens = total
			b.usage.Calls = 1
		}
	}
	if parsed.Get("error").Exists() {
		b.sawError = true
	}
	if parsed.Get("choices").IsArray() && len(parsed.Get("choices").Array()) > 0 {
		b.sawTerminal = true
	}
}

func (b *mlaiRunResponseBody) observeLine(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if !b.sawStream {
		if _, ok := bytes.CutPrefix(trimmed, []byte("data:")); ok {
			b.sawStream = true
		} else if len(b.jsonBody) < mlaiRunJSONBufferMax && len(trimmed) > 0 {
			b.jsonBody = append(b.jsonBody, trimmed...)
		}
	}
	payload, ok := bytes.CutPrefix(trimmed, []byte("data:"))
	if !ok {
		return
	}
	payload = bytes.TrimSpace(payload)
	if len(payload) == 0 {
		return
	}
	if bytes.Equal(payload, []byte("[DONE]")) {
		b.sawTerminal = true
		return
	}
	parsed := gjson.ParseBytes(payload)
	if usage := parsed.Get("usage"); usage.Exists() {
		if total := mlaiWeightedTokens(usage); total > 0 {
			b.usage.Tokens = total
			b.usage.Calls = 1
		}
	}
	if parsed.Get("error").Exists() || parsed.Get("type").String() == "error" {
		b.sawError = true
	}
	for _, choice := range parsed.Get("choices").Array() {
		if choice.Get("finish_reason").String() != "" {
			b.sawTerminal = true
		}
	}
}

func (s *OpenAIGatewayService) finishMLAIRun(account *Account, run *mlai.StartResult, state string, usage mlai.FinishUsage) {
	s.finishMLAIRunWithClient(account, s.mlaiClientFor(account), run, state, usage)
}

func (s *OpenAIGatewayService) finishMLAIRunWithClient(account *Account, client *mlai.Client, run *mlai.StartResult, state string, usage mlai.FinishUsage) {
	if account == nil || run == nil || run.Token == "" || client == nil {
		return
	}
	if strings.TrimSpace(state) == "" {
		state = "completed"
	}
	ctx, cancel := context.WithTimeout(context.Background(), mlaiFinishTimeout)
	defer cancel()
	if err := client.FinishRun(ctx, run.Token, state, usage); err != nil {
		logger.L().Warn("mlai_run_finish_failed", zap.Int64("account_id", account.ID), zap.String("state", state), zap.Error(err))
	}
}

func (s *OpenAIGatewayService) mlaiRunFailoverError(account *Account, _ *gin.Context, err error) error {
	if err == nil {
		return nil
	}
	status := mlai.StatusCode(err)
	code := mlai.ErrorCode(err)
	if status == 0 {
		status = http.StatusBadGateway
	}
	if s != nil && s.rateLimitService != nil && account != nil && mlai.IsDailyLimit(err) {
		until := time.Now().Add(mlaiDailyHoldDuration)
		if midnight := nextUTCMidnight(time.Now()); midnight.Before(until) {
			until = midnight
		}
		s.rateLimitService.setCNProviderTempUnschedulable(context.Background(), account, until, "mlai_daily_run_limit", "mlai_daily_run_limit", "mlai_account_daily_limit")
	}
	if s != nil && s.rateLimitService != nil && account != nil && mlai.IsSignInRequired(err) {
		until := time.Now().Add(mlaiDailyHoldDuration)
		s.rateLimitService.setCNProviderTempUnschedulable(context.Background(), account, until, "mlai_sign_in_required", "mlai_sign_in_required", "mlai_account_sign_in_required")
	}
	return &UpstreamFailoverError{
		StatusCode:             status,
		ResponseBody:           []byte(err.Error()),
		RetryableOnSameAccount: false,
		RequestScopedTransient: false,
		NextAccountAction:      NextAccountRetry,
		Stage:                  GatewayFailureStageAccountAuth,
		Reason:                 GatewayFailureReason(firstNonEmptyMLAI(code, "mlai_run_start_failed")),
		ClientStatusCode:       http.StatusBadGateway,
		ClientMessage:          "ML.ai run could not be started",
	}
}

func nextUTCMidnight(now time.Time) time.Time {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day()+1, 0, 0, 0, 0, time.UTC)
}

func firstNonEmptyMLAI(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
