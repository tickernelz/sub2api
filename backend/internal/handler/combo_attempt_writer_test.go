package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func TestComboAttemptWriterBuffersPreludeAndCommitsOnVisibleOutput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Writer = &comboTestResponseWriter{ResponseWriter: c.Writer, recorder: recorder}

	writer := newComboAttemptWriter(c.Writer, service.CompositeRouteEndpointMessages, true, nil)
	prelude := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{}}\n\n"
	if _, err := writer.WriteString(prelude); err != nil {
		t.Fatalf("write prelude: %v", err)
	}
	if writer.committed {
		t.Fatal("prelude must stay buffered before visible output")
	}
	if recorder.Body.Len() != 0 {
		t.Fatalf("client received bytes before commit: %q", recorder.Body.String())
	}

	delta := "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\n\n"
	if _, err := writer.WriteString(delta); err != nil {
		t.Fatalf("write delta: %v", err)
	}
	if !writer.committed {
		t.Fatal("visible output must commit the response")
	}
	if got, want := recorder.Body.String(), prelude+delta; got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}

	writer.discard()
	if got := recorder.Body.String(); got != prelude+delta {
		t.Fatalf("discard touched a committed response: %q", got)
	}
}

func TestComboAttemptWriterDiscardsUncommittedAttempt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Writer = &comboTestResponseWriter{ResponseWriter: c.Writer, recorder: recorder}

	writer := newComboAttemptWriter(c.Writer, service.CompositeRouteEndpointResponses, true, nil)
	prelude := "event: response.created\ndata: {\"type\":\"response.created\"}\n\n"
	if _, err := writer.WriteString(prelude); err != nil {
		t.Fatalf("write prelude: %v", err)
	}
	writer.discard()
	if writer.Size() != 0 {
		t.Fatalf("buffer not cleared: %d", writer.Size())
	}
	if recorder.Body.Len() != 0 {
		t.Fatalf("client received bytes from discarded attempt: %q", recorder.Body.String())
	}

	final := "event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n"
	if _, err := writer.WriteString(final); err != nil {
		t.Fatalf("write final: %v", err)
	}
	if got := recorder.Body.String(); got != final {
		t.Fatalf("body = %q, want %q", got, final)
	}
}

func TestComboAttemptWriterNonStreamHoldsWholeBodyUntilCommit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Writer = &comboTestResponseWriter{ResponseWriter: c.Writer, recorder: recorder}

	writer := newComboAttemptWriter(c.Writer, service.CompositeRouteEndpointChatCompletions, false, nil)
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)
	if _, err := writer.WriteString(`{"id":"x"}`); err != nil {
		t.Fatalf("write: %v", err)
	}
	if writer.committed || recorder.Body.Len() != 0 {
		t.Fatal("non-stream output must wait for commit")
	}
	if err := writer.commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if got := recorder.Body.String(); got != `{"id":"x"}` {
		t.Fatalf("body = %q", got)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q", got)
	}
}

func TestComboAttemptWriterSendsVisibleChatDeltaImmediately(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Writer = &comboTestResponseWriter{ResponseWriter: c.Writer, recorder: recorder}

	writer := newComboAttemptWriter(c.Writer, service.CompositeRouteEndpointChatCompletions, true, nil)
	roleChunk := "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n"
	if _, err := writer.WriteString(roleChunk); err != nil {
		t.Fatalf("write role chunk: %v", err)
	}
	if writer.committed {
		t.Fatal("role-only chunk is prelude and must stay buffered")
	}
	contentChunk := "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"
	if _, err := writer.WriteString(contentChunk); err != nil {
		t.Fatalf("write content chunk: %v", err)
	}
	if !writer.committed {
		t.Fatal("content chunk must commit")
	}
	if got, want := recorder.Body.String(), roleChunk+contentChunk; got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

type comboTestResponseWriter struct {
	gin.ResponseWriter
	recorder *httptest.ResponseRecorder
}

func (w *comboTestResponseWriter) Flush() {
	w.ResponseWriter.Flush()
}

func (w *comboTestResponseWriter) WriteHeader(code int) {
	w.ResponseWriter.WriteHeader(code)
}
