//go:build unit

package routes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type comboTestKeyRepo struct {
	service.APIKeyRepository
	keys []service.APIKey
}

func (r *comboTestKeyRepo) ListByUserID(context.Context, int64, pagination.PaginationParams, service.APIKeyListFilters) ([]service.APIKey, *pagination.PaginationResult, error) {
	return r.keys, nil, nil
}

func (g *comboTestGateway) runComboTest(t *testing.T, body string, keys ...service.APIKey) (int, string, admin.ComboTestResult) {
	t.Helper()
	handler := admin.NewComboHandler(g.combos, service.NewAPIKeyService(&comboTestKeyRepo{keys: keys}, nil, nil, nil, nil, nil, nil))
	handler.ServeTestsWith(g.router)
	router := gin.New()
	router.POST("/combos/:id/test", func(c *gin.Context) {
		c.Set(string(servermiddleware.ContextKeyUser), servermiddleware.AuthSubject{UserID: 51})
	}, handler.Test)
	request := httptest.NewRequest(http.MethodPost, "/combos/9/test", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	var result admin.ComboTestResult
	if data := gjson.Get(recorder.Body.String(), "data"); data.IsObject() {
		require.NoError(t, json.Unmarshal([]byte(data.Raw), &result))
	}
	return recorder.Code, recorder.Body.String(), result
}

func TestComboTestRequestFollowsTheClientRoute(t *testing.T) {
	for _, endpoint := range []string{"messages", "chat_completions", "responses"} {
		t.Run(endpoint, func(t *testing.T) {
			gateway := newComboTestGateway(t, func(call comboTestCall, _ int) (int, string) {
				if call.model == comboTestModelB {
					return http.StatusBadRequest, "model B refused this"
				}
				return http.StatusOK, "pong"
			})
			gateway.repo.edit(func(combo *service.ComboModel) {
				combo.Status = service.ComboStatusDraft
				combo.ForcedGroupID, combo.ForcedModelID = comboTestGroupB, comboTestModelB
				combo.Targets[0].EffortOverride = service.ComboEffortHigh
			})
			key := *gateway.key
			key.Name, key.Status = "admin key", service.StatusAPIKeyActive
			code, body, result := gateway.runComboTest(t, `{"endpoint":"`+endpoint+`","prompt":"custom question"}`, key)

			require.Equal(t, http.StatusOK, code, body)
			require.True(t, result.Success, body)
			require.Equal(t, []string{"pong", "admin key"}, []string{result.Answer, result.APIKeyName})
			require.Len(t, result.Attempts, 2)
			failed, answered := result.Attempts[0], result.Attempts[1]
			require.Equal(t, comboTestModelB, failed.ModelID)
			require.Equal(t, http.StatusBadRequest, failed.StatusCode)
			require.Contains(t, failed.Message, "model B refused this")
			require.Equal(t, service.ComboErrorClassRejected, failed.ErrorClass)
			require.True(t, answered.Success)
			require.Equal(t, []string{comboTestModelA, "high"}, []string{answered.ModelID, answered.Effort})
			require.NotEmpty(t, answered.AccountName)
			calls := gateway.upstream.snapshot()
			require.Len(t, calls, 2)
			require.Contains(t, calls[1].body, "custom question")
			answerLimit := gjson.Get(calls[1].body, "max_tokens").Int() - gjson.Get(calls[1].body, "thinking.budget_tokens").Int()
			require.LessOrEqual(t, answerLimit, int64(2048))
			require.Equal(t, http.StatusNotFound, gateway.post("/v1/messages", `{"model":"`+comboTestAlias+`","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`).Code)
		})
	}
}

func TestComboTestRequestReportsAFailure(t *testing.T) {
	gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusBadRequest, "refused" })
	key := *gateway.key
	key.Status = service.StatusAPIKeyActive
	code, body, result := gateway.runComboTest(t, `{}`, key)
	require.Equal(t, http.StatusOK, code, body)
	require.False(t, result.Success)
	require.NotEmpty(t, result.Error)
	require.Len(t, result.Attempts, 2)
	require.Contains(t, gateway.upstream.snapshot()[0].body, "pong")
}

func TestComboTestRequestPicksAUsableKey(t *testing.T) {
	gateway := newComboTestGateway(t, func(comboTestCall, int) (int, string) { return http.StatusOK, "pong" })
	usable := *gateway.key
	usable.Name, usable.Status = "usable", service.StatusAPIKeyActive
	past := time.Now().Add(-time.Hour)
	expired, limited, elsewhere, ungrouped := usable, usable, usable, usable
	expired.ExpiresAt = &past
	limited.IPWhitelist = []string{"10.0.0.1"}
	elsewhere.Group = &service.Group{ID: 999, Status: service.StatusActive}
	ungrouped.Group = nil
	gateway.repo.edit(func(combo *service.ComboModel) {
		combo.ScopeAllGroups, combo.AccessGroupIDs = false, []int64{comboTestGroupA}
	})
	unusable := []service.APIKey{expired, limited, elsewhere, ungrouped}

	code, body, _ := gateway.runComboTest(t, `{}`, unusable...)
	require.Equal(t, http.StatusBadRequest, code)
	require.Contains(t, body, "COMBO_TEST_NEEDS_KEY")
	require.Empty(t, gateway.upstream.snapshot())
	_, _, result := gateway.runComboTest(t, `{}`, append(unusable, usable)...)
	require.Equal(t, "usable", result.APIKeyName)
	code, _, _ = gateway.runComboTest(t, `{"prompt":"`+strings.Repeat("x", 4001)+`"}`, usable)
	require.Equal(t, http.StatusBadRequest, code)
}
