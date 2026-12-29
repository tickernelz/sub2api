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
}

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
	if !w.streaming {
		return false
	}
	return comboSafeSSEPrefixBytes(w.protocol, w.buffer.Bytes()) < w.buffer.Len()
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
	w.headers = make(http.Header)
	w.status = http.StatusOK
}

func comboSafeSSEPrefixBytes(protocol string, body []byte) int {
	if len(body) == 0 {
		return 0
	}
	offset := 0
	for offset < len(body) {
		next := bytes.Index(body[offset:], []byte("\n\n"))
		if next < 0 {
			break
		}
		frame := body[offset : offset+next+2]
		if !comboSSEFrameIsPrelude(protocol, string(frame)) {
			break
		}
		offset += next + 2
	}
	return offset
}

func comboSSEFrameIsPrelude(protocol, frame string) bool {
	var dataLines []string
	for _, line := range strings.Split(frame, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") || strings.HasPrefix(line, "id:") || strings.HasPrefix(line, "retry:") {
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			continue
		}
		return false
	}
	if len(dataLines) == 0 {
		return true
	}
	payload := strings.Join(dataLines, "\n")
	switch protocol {
	case service.CompositeRouteEndpointMessages, service.CompositeRouteEndpointCountTokens:
		return anthropicSSEPayloadIsPrelude(payload)
	case service.CompositeRouteEndpointResponses:
		return responsesSSEPayloadIsPrelude(payload)
	default:
		return openAIChatSSEPayloadIsPrelude(payload)
	}
}

func anthropicSSEPayloadIsPrelude(payload string) bool {
	switch comboSSEJSONString(payload, "type") {
	case "", "ping", "message_start", "content_block_stop":
		return true
	case "content_block_start":
		return !strings.Contains(payload, `"tool_use"`) && !strings.Contains(payload, `"server_tool_use"`)
	default:
		return false
	}
}

func responsesSSEPayloadIsPrelude(payload string) bool {
	switch comboSSEJSONString(payload, "type") {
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

func comboSSEJSONString(payload, field string) string {
	marker := `"` + field + `"`
	index := strings.Index(payload, marker)
	if index < 0 {
		return ""
	}
	rest := payload[index+len(marker):]
	colon := strings.Index(rest, ":")
	if colon < 0 {
		return ""
	}
	rest = strings.TrimSpace(rest[colon+1:])
	if !strings.HasPrefix(rest, `"`) {
		return ""
	}
	end := strings.Index(rest[1:], `"`)
	if end < 0 {
		return ""
	}
	return rest[1 : 1+end]
}
