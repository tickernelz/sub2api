package service

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
)

const claudeOpeningQuietPeriod = 10 * time.Second

var errRefusedBeforeAnswer = errors.New("model refused the request before answering")

// ClaudeRefused reports whether Claude declined the request served on c.
func ClaudeRefused(c *gin.Context) bool {
	mark := GetOpsCyberPolicy(c)
	return mark != nil && mark.EffectiveAction() == ContentModerationActionClaudeSafeguard
}

// claudeReplyGate holds message_start until the model starts a block, so a refusal can still become an HTTP error.
type claudeReplyGate struct {
	held     *apicompat.AnthropicStreamEvent
	heldAt   time.Time
	answered bool
	refused  bool
}

// admit reports whether event may be converted, after the held opening when one is returned.
func (g *claudeReplyGate) admit(event *apicompat.AnthropicStreamEvent) (opening *apicompat.AnthropicStreamEvent, admitted bool) {
	if g.refused {
		return nil, false
	}
	switch event.Type {
	case "ping":
		return nil, g.held == nil
	case "message_start":
		g.held, g.heldAt = event, time.Now()
		return nil, false
	case "content_block_start":
		g.answered = g.answered || event.ContentBlock != nil && isClaudeAnswerBlock(event.ContentBlock)
	case "content_block_delta":
		g.answered = g.answered || event.Delta != nil && (event.Delta.Text != "" || event.Delta.PartialJSON != "")
	case "message_delta":
		if !g.answered && event.Delta != nil && isClaudeRefusalStopReason(event.Delta.StopReason) {
			g.held, g.refused = nil, true
			return nil, false
		}
	}
	return g.release(), true
}

func (g *claudeReplyGate) release() *apicompat.AnthropicStreamEvent {
	opening := g.held
	g.held = nil
	return opening
}

// quiet reports whether a keepalive should be skipped because writing it would commit the held response.
func (g *claudeReplyGate) quiet() bool {
	return g.held != nil && time.Since(g.heldAt) < claudeOpeningQuietPeriod
}

func isClaudeAnswerBlock(block *apicompat.AnthropicContentBlock) bool {
	switch block.Type {
	case "thinking", "redacted_thinking":
		return false
	case "text":
		return block.Text != ""
	default:
		return true
	}
}

func refusedWithoutAnswer(resp *apicompat.AnthropicResponse) bool {
	if !isClaudeRefusalStopReason(apicompat.AnthropicStopReasonString(resp.StopReason)) {
		return false
	}
	for i := range resp.Content {
		if isClaudeAnswerBlock(&resp.Content[i]) {
			return false
		}
	}
	return true
}

func refusalReplyMessage(c *gin.Context) string {
	category, detail := "", ""
	if mark := GetOpsCyberPolicy(c); mark != nil {
		category, detail = strings.TrimPrefix(mark.Category, "refusal:"), mark.Message
	} else if mark := GetOpsOpenAISafety(c); mark != nil {
		detail = mark.Message
	}
	message := "The model refused this request"
	if category != "" && category != "refusal" {
		message += " (" + category + ")"
	}
	if detail != "" {
		message += ": " + detail
	}
	return message
}

func clearUnsentStreamHeaders(c *gin.Context) {
	if c.Writer.Written() {
		return
	}
	for _, name := range []string{"Content-Type", "Cache-Control", "Connection", "X-Accel-Buffering"} {
		c.Writer.Header().Del(name)
	}
}

func writeChatRefusal(c *gin.Context) error {
	clearUnsentStreamHeaders(c)
	writeGatewayCCError(c, http.StatusBadRequest, "invalid_request_error", refusalReplyMessage(c))
	return errRefusedBeforeAnswer
}

func writeResponsesRefusal(c *gin.Context) error {
	clearUnsentStreamHeaders(c)
	writeResponsesError(c, http.StatusBadRequest, "invalid_request_error", refusalReplyMessage(c))
	return errRefusedBeforeAnswer
}

func writeResponsesStreamRefusal(c *gin.Context, state *apicompat.AnthropicEventToResponsesState, restorer *apicompat.ResponsesClientToolStreamRestorer) error {
	if !c.Writer.Written() {
		return writeResponsesRefusal(c)
	}
	writeAnthropicCompatResponsesStreamFailure(c, state, restorer, &anthropicCompatStreamFailure{
		err:     errRefusedBeforeAnswer,
		errType: "invalid_request_error",
		message: refusalReplyMessage(c),
	})
	return errRefusedBeforeAnswer
}
