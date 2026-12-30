package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func newComboWriterFixture(t *testing.T, protocol string) (*comboAttemptWriter, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	return newComboAttemptWriter(c.Writer, protocol, true, nil), recorder
}

func TestComboAttemptWriterHoldsFailuresBeforeOutput(t *testing.T) {
	cases := []struct {
		name     string
		protocol string
		status   int
		chunks   []string
	}{
		{"json error on stream request", service.CompositeRouteEndpointMessages, http.StatusBadGateway,
			[]string{`{"type":"error","error":{"type":"api_error","message":"x"}}`}},
		{"sse-shaped body with error status", service.CompositeRouteEndpointChatCompletions, http.StatusBadGateway,
			[]string{"data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"}},
		{"anthropic error event", service.CompositeRouteEndpointMessages, http.StatusOK,
			[]string{"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{}}\n\n", "event: error\ndata: {\"type\":\"error\",\"error\":{\"message\":\"x\"}}\n\n"}},
		{"responses failed event", service.CompositeRouteEndpointResponses, http.StatusOK,
			[]string{"event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{}}\n\n"}},
		{"chat error chunk then done", service.CompositeRouteEndpointChatCompletions, http.StatusOK,
			[]string{"data: {\"error\":{\"message\":\"x\"}}\n\n", "data: [DONE]\n\n"}},
		{"partial prelude frame", service.CompositeRouteEndpointMessages, http.StatusOK,
			[]string{"event: message_start\ndata: {\"type\":\"mess"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writer, recorder := newComboWriterFixture(t, tc.protocol)
			writer.WriteHeader(tc.status)
			writer.WriteHeaderNow()
			for _, chunk := range tc.chunks {
				if _, err := writer.WriteString(chunk); err != nil {
					t.Fatalf("write: %v", err)
				}
				writer.Flush()
			}
			if writer.committed || recorder.Body.Len() != 0 || recorder.Flushed {
				t.Fatalf("failure reached the client: committed=%v body=%q", writer.committed, recorder.Body.String())
			}
		})
	}
}

func TestComboAttemptWriterCommitsVisibleFrameSplitAcrossWrites(t *testing.T) {
	writer, recorder := newComboWriterFixture(t, service.CompositeRouteEndpointChatCompletions)
	first, second := "data: {\"choices\":[{\"delta\":{\"con", "tent\":\"hi\"}}]}\r\n\r\n"
	for i, chunk := range []string{first, second} {
		if _, err := writer.WriteString(chunk); err != nil {
			t.Fatalf("write: %v", err)
		}
		if writer.committed != (i == 1) {
			t.Fatalf("committed=%v after chunk %d", writer.committed, i)
		}
	}
	if got := recorder.Body.String(); got != first+second {
		t.Fatalf("body = %q", got)
	}
}
