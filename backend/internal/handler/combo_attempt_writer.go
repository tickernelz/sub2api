package handler

import (
	"bytes"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const comboKeepaliveDelay = 10 * time.Second

type comboAttemptWriter struct {
	gin.ResponseWriter

	protocol  string
	streaming bool
	client    *comboClientStream
	refused   func() bool

	committed   bool
	committedAt time.Time
	headers     http.Header
	status      int
	buffer      bytes.Buffer
	scanned     int
	failed      bool
}

type comboClientStream struct {
	startedAt time.Time
	opened    bool
}

func (s *comboClientStream) keepAlive(parent gin.ResponseWriter) {
	if s == nil || time.Since(s.startedAt) < comboKeepaliveDelay {
		return
	}
	if !s.opened {
		parent.Header().Set("Content-Type", "text/event-stream")
		parent.Header().Set("Cache-Control", "no-cache")
		parent.Header().Set("X-Accel-Buffering", "no")
		parent.WriteHeader(http.StatusOK)
		s.opened = true
	}
	_, _ = parent.Write([]byte(": keepalive\n\n"))
	parent.Flush()
}

type comboSSEFrameKind int

const (
	comboSSEFramePrelude comboSSEFrameKind = iota
	comboSSEFrameVisible
	comboSSEFrameError
)

func newComboAttemptWriter(parent gin.ResponseWriter, protocol string, streaming bool, client *comboClientStream) *comboAttemptWriter {
	return &comboAttemptWriter{
		client:         client,
		ResponseWriter: parent,
		protocol:       protocol,
		streaming:      streaming,
		headers:        make(http.Header),
		status:         http.StatusOK,
	}
}

func (w *comboAttemptWriter) Header() http.Header {
	if w.committed {
		return w.ResponseWriter.Header()
	}
	return w.headers
}

func (w *comboAttemptWriter) WriteHeader(code int) {
	if w.committed {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.status = code
}

func (w *comboAttemptWriter) WriteHeaderNow() {
	if w.committed {
		w.ResponseWriter.WriteHeaderNow()
	}
}

func (w *comboAttemptWriter) Write(data []byte) (int, error) {
	if w.committed {
		return w.ResponseWriter.Write(data)
	}
	_, _ = w.buffer.Write(data)
	if w.streaming && w.bufferHasVisibleOutput() {
		if err := w.commit(); err != nil {
			return 0, err
		}
	}
	return len(data), nil
}

func (w *comboAttemptWriter) WriteString(data string) (int, error) {
	return w.Write([]byte(data))
}

func (w *comboAttemptWriter) Status() int {
	if w.committed {
		return w.ResponseWriter.Status()
	}
	return w.status
}

func (w *comboAttemptWriter) Size() int {
	if w.committed {
		return w.ResponseWriter.Size()
	}
	return w.buffer.Len()
}

func (w *comboAttemptWriter) Written() bool {
	if w.committed {
		return w.ResponseWriter.Written()
	}
	return w.buffer.Len() > 0
}

func (w *comboAttemptWriter) Flush() {
	if w.committed {
		w.ResponseWriter.Flush()
	}
}

func (w *comboAttemptWriter) bufferHasVisibleOutput() bool {
	if !w.streaming || w.failedBeforeOutput() || w.status >= http.StatusBadRequest {
		return false
	}
	for {
		size := comboSSEFrameLength(w.buffer.Bytes()[w.scanned:])
		if size == 0 {
			return false
		}
		frame := string(w.buffer.Bytes()[w.scanned : w.scanned+size])
		w.scanned += size
		switch classifyComboSSEFrame(w.protocol, frame) {
		case comboSSEFrameVisible:
			return true
		case comboSSEFrameError:
			w.failed = true
			return false
		case comboSSEFramePrelude:
			w.client.keepAlive(w.ResponseWriter)
		}
	}
}

func (w *comboAttemptWriter) failedBeforeOutput() bool {
	return w.failed || w.refused != nil && w.refused()
}

func (w *comboAttemptWriter) holdsCompleteResponse() bool {
	if w.failedBeforeOutput() || w.status >= http.StatusBadRequest || w.buffer.Len() == 0 {
		return false
	}
	if !strings.Contains(w.headers.Get("Content-Type"), "text/event-stream") {
		return true
	}
	if w.streaming {
		return false
	}
	remaining := w.buffer.Bytes()
	for size := comboSSEFrameLength(remaining); size > 0; size = comboSSEFrameLength(remaining) {
		if classifyComboSSEFrame(w.protocol, string(remaining[:size])) == comboSSEFrameError {
			return false
		}
		remaining = remaining[size:]
	}
	return true
}

func (w *comboAttemptWriter) commit() error {
	if w.committed {
		return nil
	}
	w.committed = true
	w.committedAt = time.Now()
	if w.client == nil || !w.client.opened {
		target := w.ResponseWriter.Header()
		for key, values := range w.headers {
			target[key] = append([]string(nil), values...)
		}
		w.ResponseWriter.WriteHeader(w.status)
	}
	if w.buffer.Len() > 0 {
		if _, err := w.ResponseWriter.Write(w.buffer.Bytes()); err != nil {
			return err
		}
		w.buffer.Reset()
	}
	w.ResponseWriter.Flush()
	return nil
}

func (w *comboAttemptWriter) discard() {
	if w.committed {
		return
	}
	w.buffer.Reset()
	w.scanned = 0
	w.failed = false
	w.headers = make(http.Header)
	w.status = http.StatusOK
}

func comboSSEFrameLength(body []byte) int {
	size := 0
	for _, separator := range []string{"\n\n", "\r\n\r\n"} {
		index := bytes.Index(body, []byte(separator))
		if index >= 0 && (size == 0 || index+len(separator) < size) {
			size = index + len(separator)
		}
	}
	return size
}

func classifyComboSSEFrame(protocol, frame string) comboSSEFrameKind {
	var dataLines []string
	for _, line := range strings.Split(frame, "\n") {
		line = strings.TrimRight(line, "\r")
		if name, ok := strings.CutPrefix(line, "event:"); ok {
			if strings.TrimSpace(name) == "error" {
				return comboSSEFrameError
			}
			continue
		}
		if data, ok := strings.CutPrefix(line, "data:"); ok {
			dataLines = append(dataLines, strings.TrimSpace(data))
			continue
		}
		if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "id:") || strings.HasPrefix(line, "retry:") {
			continue
		}
		return comboSSEFrameVisible
	}
	payload := strings.Join(dataLines, "\n")
	if payload == "" {
		return comboSSEFramePrelude
	}
	kind := gjson.Get(payload, "type").String()
	if kind == "error" || kind == "response.failed" || gjson.Get(payload, "error").IsObject() {
		return comboSSEFrameError
	}
	prelude := false
	switch protocol {
	case service.CompositeRouteEndpointMessages, service.CompositeRouteEndpointCountTokens:
		prelude = anthropicSSEPayloadIsPrelude(payload)
	case service.CompositeRouteEndpointResponses:
		prelude = responsesSSEPayloadIsPrelude(kind)
	default:
		prelude = openAIChatSSEPayloadIsPrelude(payload)
	}
	if prelude {
		return comboSSEFramePrelude
	}
	return comboSSEFrameVisible
}

func anthropicSSEPayloadIsPrelude(payload string) bool {
	switch gjson.Get(payload, "type").String() {
	case "", "ping", "message_start", "content_block_stop":
		return true
	case "content_block_start":
		blockType := gjson.Get(payload, "content_block.type").String()
		return blockType == "text" || blockType == "thinking"
	default:
		return false
	}
}

func responsesSSEPayloadIsPrelude(kind string) bool {
	switch kind {
	case "", "response.created", "response.in_progress", "response.queued", "response.metadata":
		return true
	default:
		return false
	}
}

func openAIChatSSEPayloadIsPrelude(payload string) bool {
	if payload == "" {
		return true
	}
	if payload == "[DONE]" {
		return false
	}
	if !gjson.Valid(payload) {
		return false
	}
	chunk := gjson.Parse(payload)
	choices := chunk.Get("choices")
	if !choices.IsArray() || chunk.Get("error").Exists() || chunk.Get("usage").Type != gjson.Null || chunk.Get("type").Exists() {
		return false
	}
	for _, choice := range choices.Array() {
		delta := choice.Get("delta")
		if !delta.IsObject() || choice.Get("finish_reason").Type != gjson.Null || choice.Get("message").Exists() {
			return false
		}
		safe := true
		delta.ForEach(func(key, value gjson.Result) bool {
			switch key.String() {
			case "role":
				safe = value.String() == "assistant"
			case "content":
				safe = value.String() == ""
			default:
				safe = false
			}
			return safe
		})
		if !safe {
			return false
		}
	}
	return true
}
