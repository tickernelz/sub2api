package service

import (
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const upstreamReplayableOutputKey = "upstream_replayable_output"

type upstreamReplayableOutput struct {
	size  int
	state any
}

// markUpstreamOutputReplayable lets the next attempt continue the current response from state: the client holds nothing but unsigned reasoning.
func markUpstreamOutputReplayable(c *gin.Context, state any) {
	c.Set(upstreamReplayableOutputKey, upstreamReplayableOutput{size: OpenAICompactKeepaliveAdjustedWrittenSize(c), state: state})
}

func replayableUpstreamOutput(c *gin.Context) (upstreamReplayableOutput, bool) {
	value, _ := c.Get(upstreamReplayableOutputKey)
	output, ok := value.(upstreamReplayableOutput)
	return output, ok && c.Writer.Written() && output.size == OpenAICompactKeepaliveAdjustedWrittenSize(c)
}

// UpstreamOutputReplayable reports whether the client holds only reasoning and has been told nothing about a failure yet.
func UpstreamOutputReplayable(c *gin.Context) bool {
	_, ok := replayableUpstreamOutput(c)
	return ok
}

// KeepUpstreamOutputReplayable accounts for heartbeat bytes written between two attempts.
func KeepUpstreamOutputReplayable(c *gin.Context, written int) {
	value, _ := c.Get(upstreamReplayableOutputKey)
	output, ok := value.(upstreamReplayableOutput)
	if ok && output.size+written == OpenAICompactKeepaliveAdjustedWrittenSize(c) {
		markUpstreamOutputReplayable(c, output.state)
	}
}

// RefuseUnresumableUpstream skips an account whose upstream protocol cannot continue the reasoning the client already holds.
func RefuseUnresumableUpstream(c *gin.Context) error {
	if !UpstreamOutputReplayable(c) {
		return nil
	}
	return &UpstreamFailoverError{StatusCode: http.StatusBadGateway, Stage: GatewayFailureStageRequestCompatibility}
}

// resumedChatOutput returns what a Chat Completions reply must keep from the interrupted attempt, whichever upstream protocol served it.
func resumedChatOutput(c *gin.Context) (rawChatResume, bool) {
	if converted, ok := resumedUpstreamOutput[*apicompat.ResponsesEventToChatState](c); ok {
		return rawChatResume{id: converted.ID, created: converted.Created}, true
	}
	return resumedUpstreamOutput[rawChatResume](c)
}

// resumedUpstreamOutput returns the state left by the attempt whose response the current attempt continues.
func resumedUpstreamOutput[T any](c *gin.Context) (T, bool) {
	var zero T
	output, ok := replayableUpstreamOutput(c)
	if !ok {
		return zero, false
	}
	state, ok := output.state.(T)
	return state, ok
}

// chatStreamReplay tracks whether a converted Chat Completions stream can still be replayed into the same response.
type chatStreamReplay struct {
	c             *gin.Context
	state         *apicompat.ResponsesEventToChatState
	id            string
	reasoningOnly bool
}

func newChatStreamReplay(c *gin.Context, state *apicompat.ResponsesEventToChatState) *chatStreamReplay {
	replay := &chatStreamReplay{c: c, state: state, reasoningOnly: true}
	if prior, ok := resumedChatOutput(c); ok {
		replay.id = prior.id
		if prior.created != 0 {
			state.Created = prior.created
		}
		state.SentRole = true
	}
	return replay
}

func (r *chatStreamReplay) observeChunk(chunk *apicompat.ChatCompletionsChunk) {
	if r.id != "" {
		chunk.ID = r.id
	}
	r.reasoningOnly = r.reasoningOnly && chatChunkReasoningOnly(chunk)
}

func (r *chatStreamReplay) observeAnthropicEvent(event *apicompat.AnthropicStreamEvent) {
	if event.ContentBlock == nil {
		return
	}
	switch event.ContentBlock.Type {
	case "thinking", "redacted_thinking", "text":
	default:
		r.reasoningOnly = false
	}
}

func (r *chatStreamReplay) observeResponsesEvent(event *apicompat.ResponsesStreamEvent) {
	if event.Type == "response.output_item.added" && event.Item != nil && event.Item.Type != "reasoning" && event.Item.Type != "message" {
		r.reasoningOnly = false
	}
}

func (r *chatStreamReplay) mark() {
	if !r.reasoningOnly {
		return
	}
	if r.id != "" {
		r.state.ID = r.id
	}
	markUpstreamOutputReplayable(r.c, r.state)
}

// readRetryError returns the error that makes the quick retry continue this response, or nil when the failure is final.
func (r *chatStreamReplay) readRetryError(cause error) error {
	if r == nil || !r.reasoningOnly {
		return nil
	}
	r.mark()
	return upstreamReadQuickRetryError(r.c, cause)
}

func chatChunkReasoningOnly(chunk *apicompat.ChatCompletionsChunk) bool {
	if chunk.Usage != nil {
		return false
	}
	for i := range chunk.Choices {
		choice := &chunk.Choices[i]
		delta := &choice.Delta
		if (choice.FinishReason != nil && *choice.FinishReason != "") ||
			(delta.Content != nil && *delta.Content != "") ||
			(delta.Refusal != nil && *delta.Refusal != "") ||
			len(delta.ToolCalls) > 0 || len(delta.Annotations) > 0 {
			return false
		}
	}
	return true
}

// rawChatResume carries what a replayed raw Chat Completions stream must keep from the interrupted one.
type rawChatResume struct {
	id           string
	created      int64
	firstTokenMs *int
}

func (r rawChatResume) rewriteLine(line string) string {
	payload, ok := extractOpenAISSEDataLine(line)
	if !ok || !gjson.Valid(payload) {
		return line
	}
	if r.id != "" && gjson.Get(payload, "id").Exists() {
		if updated, err := sjson.Set(payload, "id", r.id); err == nil {
			payload = updated
		}
	}
	for i, choice := range gjson.Get(payload, "choices").Array() {
		if !choice.Get("delta.role").Exists() {
			continue
		}
		if updated, err := sjson.Delete(payload, "choices."+strconv.Itoa(i)+".delta.role"); err == nil {
			payload = updated
		}
	}
	return "data: " + payload
}
