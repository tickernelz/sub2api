package handler

import (
	"bytes"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type comboAttemptWriter struct {
	gin.ResponseWriter

	protocol  string
	streaming bool

	committed bool
	headers   http.Header
	status    int
	buffer    bytes.Buffer
	scanned   int
	failed    bool
}

type comboSSEFrameKind int

const (
	comboSSEFramePrelude comboSSEFrameKind = iota
	comboSSEFrameVisible
	comboSSEFrameError
)

func newComboAttemptWriter(parent gin.ResponseWriter, protocol string, streaming bool) *comboAttemptWriter {
	return &comboAttemptWriter{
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
	w.buffer.Write(data)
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

func (w *comboAttemptWriter) committedBytes() int {
	if w.committed {
		return w.ResponseWriter.Size()
	}
	return w.buffer.Len()
}

func (w *comboAttemptWriter) bufferHasVisibleOutput() bool {
	if !w.streaming || w.failed || w.status >= http.StatusBadRequest {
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
		}
	}
}

func (w *comboAttemptWriter) commit() error {
	if w.committed {
		return nil
	}
	target := w.ResponseWriter.Header()
	for key, values := range w.headers {
		target[key] = append([]string(nil), values...)
	}
	w.committed = true
	w.ResponseWriter.WriteHeader(w.status)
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
