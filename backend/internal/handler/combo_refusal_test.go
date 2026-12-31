package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const (
	refusedDelta  = `{"type":"message_delta","delta":{"stop_reason":"refusal","stop_details":{"type":"refusal","category":"reasoning_extraction","explanation":"Blocked by policy."}},"usage":{"output_tokens":0}}`
	messagesStart = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{}}\n\n"
	messagesText  = "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"from claude\"}}\n\n"
	refusedFrame  = "event: message_delta\ndata: " + refusedDelta + "\n\n"
	refusedReply  = `{"type":"message","content":[],"stop_reason":"refusal","stop_details":{"type":"refusal","category":"reasoning_extraction"}}`
)

type refusalComboRepo struct {
	service.ComboRepository
	combo  *service.ComboModel
	events []service.ComboAttemptEvent
}

func (r *refusalComboRepo) LookupByKey(context.Context, string) (*service.ComboModel, error) {
	return r.combo, nil
}

func (r *refusalComboRepo) InsertAttemptEvent(_ context.Context, event *service.ComboAttemptEvent) error {
	r.events = append(r.events, *event)
	return nil
}

func (r *refusalComboRepo) DeleteAttemptEventsBefore(context.Context, time.Time) error { return nil }

type refusalGroupRepo struct{ service.GroupRepository }

func (refusalGroupRepo) GetByIDLite(_ context.Context, id int64) (*service.Group, error) {
	return refusalGroup(id), nil
}

func refusalGroup(id int64) *service.Group {
	return &service.Group{ID: id, Platform: service.PlatformAnthropic, Status: service.StatusActive}
}

type refusalAccountRepo struct{ service.AccountRepository }

func (refusalAccountRepo) ListSchedulableByGroupID(_ context.Context, groupID int64) ([]service.Account, error) {
	return []service.Account{{ID: groupID * 100, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true}}, nil
}

type refusalComboRun struct {
	recorder *httptest.ResponseRecorder
	served   []string
	events   []service.ComboAttemptEvent
}

func runRefusalCombo(t *testing.T, path string, stream bool, models []string, claude func(c *gin.Context)) refusalComboRun {
	t.Helper()
	gin.SetMode(gin.TestMode)
	combo := &service.ComboModel{ID: 1, ComboKey: "team-combo", Status: service.ComboStatusActive, Revision: 1, AccessGroupIDs: []int64{1}}
	for i, model := range models {
		combo.Targets = append(combo.Targets, service.ComboTarget{ID: int64(i + 1), Position: i + 1, GroupID: 1, ModelID: model, VisionMode: "auto", VideoMode: "auto"})
	}
	repo := &refusalComboRepo{combo: combo}
	h := &GatewayHandler{
		cfg:          &config.Config{RunMode: config.RunModeSimple},
		comboService: service.NewComboService(repo, refusalGroupRepo{}, refusalAccountRepo{}, nil),
	}
	run := refusalComboRun{recorder: httptest.NewRecorder()}
	_, engine := gin.CreateTestContext(run.recorder)
	body := `{"model":"team-combo","messages":[{"role":"user","content":"hi"}]}`
	if stream {
		body = strings.Replace(body, `{"model"`, `{"stream":true,"model"`, 1)
	}
	engine.POST(path, func(c *gin.Context) {
		c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 1, Group: refusalGroup(1), User: &service.User{ID: 1}})
		h.serveCombo(c, "team-combo", []byte(body), func(c *gin.Context) {
			_, model, _ := comboRequestModel(c)
			run.served = append(run.served, model)
			if strings.HasPrefix(model, "claude") {
				claude(c)
				return
			}
			if stream {
				c.Header("Content-Type", "text/event-stream")
				_, _ = c.Writer.WriteString("data: {\"type\":\"content_block_delta\",\"choices\":[{\"delta\":{\"content\":\"from fallback\"}}],\"delta\":{\"text\":\"from fallback\"}}\n\n")
				return
			}
			c.JSON(http.StatusOK, gin.H{"text": "from fallback"})
		})
	})
	engine.ServeHTTP(run.recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	run.events = repo.events
	return run
}

func refuse(status int, contentType string, frames ...string) func(c *gin.Context) {
	return func(c *gin.Context) {
		c.Header("Content-Type", contentType)
		c.Status(status)
		for i, frame := range frames {
			if i == len(frames)-1 {
				service.MarkClaudeRefusalPayload(c, "", []byte(refusedDelta), nil)
			}
			_, _ = c.Writer.WriteString(frame)
		}
	}
}

func TestComboMovesPastClaudeWhenItRefusesBeforeOutput(t *testing.T) {
	models := []string{"claude-opus-5-6", "claude-sonnet-5-6", "deepseek-flash"}
	chatError := `{"error":{"type":"invalid_request_error","message":"Blocked by policy."}}`
	for _, tc := range []struct {
		name   string
		path   string
		stream bool
		claude func(c *gin.Context)
	}{
		{"chat stream", "/v1/chat/completions", true, refuse(http.StatusBadRequest, "application/json", chatError)},
		{"responses", "/v1/responses", false, refuse(http.StatusBadRequest, "application/json", chatError)},
		{"messages stream", "/v1/messages", true, refuse(http.StatusOK, "text/event-stream", messagesStart, refusedFrame)},
		{"messages", "/v1/messages", false, refuse(http.StatusOK, "application/json", refusedReply)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runRefusalCombo(t, tc.path, tc.stream, models, tc.claude)

			require.Equal(t, []string{"claude-opus-5-6", "deepseek-flash"}, run.served)
			require.Equal(t, http.StatusOK, run.recorder.Code)
			require.Contains(t, run.recorder.Body.String(), "from fallback")
			require.NotContains(t, run.recorder.Body.String(), "refusal")
			require.Len(t, run.events, 2)
			require.Equal(t, "failure", run.events[0].Outcome)
			require.Equal(t, service.ComboErrorClassRefused, run.events[0].ErrorClass)
			require.Equal(t, "success", run.events[1].Outcome)
		})
	}
}

func TestComboKeepsClaudeOutputWhenItRefusesMidway(t *testing.T) {
	run := runRefusalCombo(t, "/v1/messages", true, []string{"claude-opus-5-6", "deepseek-flash"},
		refuse(http.StatusOK, "text/event-stream", messagesStart, messagesText, refusedFrame))

	require.Equal(t, []string{"claude-opus-5-6"}, run.served)
	require.Equal(t, messagesStart+messagesText+refusedFrame, run.recorder.Body.String())
	require.Len(t, run.events, 1)
	require.Equal(t, "failure", run.events[0].Outcome)
	require.Equal(t, service.ComboErrorClassPartialWrite, run.events[0].ErrorClass)
}

func TestComboWithOnlyClaudeReturnsTheRefusal(t *testing.T) {
	models := []string{"claude-opus-5-6", "claude-sonnet-5-6"}

	run := runRefusalCombo(t, "/v1/messages", true, models, refuse(http.StatusOK, "text/event-stream", messagesStart, refusedFrame))
	require.Equal(t, []string{"claude-opus-5-6"}, run.served)
	require.Equal(t, messagesStart+refusedFrame, run.recorder.Body.String())

	chatError := `{"error":{"message":"Blocked by policy."}}`
	run = runRefusalCombo(t, "/v1/chat/completions", true, models, refuse(http.StatusBadRequest, "application/json", chatError))
	require.Equal(t, []string{"claude-opus-5-6"}, run.served)
	require.Equal(t, http.StatusBadRequest, run.recorder.Code)
	require.JSONEq(t, chatError, run.recorder.Body.String())
}
