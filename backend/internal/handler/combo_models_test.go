package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type comboAliasStubRepo struct {
	service.ComboRepository
	aliases []service.ComboAliasInfo
}

func (r *comboAliasStubRepo) ListActiveAliasesForGroup(context.Context, int64) ([]service.ComboAliasInfo, error) {
	return r.aliases, nil
}

type comboCounterAccountsRepo struct {
	service.AccountRepository
	accounts []service.Account
}

func (r *comboCounterAccountsRepo) ListSchedulableByGroupID(context.Context, int64) ([]service.Account, error) {
	return r.accounts, nil
}

func newComboModelsTestHandler(t *testing.T, aliases []service.ComboAliasInfo) (*GatewayHandler, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	comboService := service.NewComboService(&comboAliasStubRepo{aliases: aliases}, nil, nil, nil)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	accountRepo := &comboCounterAccountsRepo{accounts: []service.Account{{
		ID: 1, Platform: service.PlatformAnthropic, Type: service.AccountTypeOAuth, Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"model_mapping": map[string]any{"claude-sonnet-4-5": "claude-sonnet-4-5"}},
	}}}
	gatewayService := service.NewGatewayService(accountRepo, nil, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := &GatewayHandler{comboService: comboService, gatewayService: gatewayService, cfg: cfg}
	router := gin.New()
	group := &service.Group{ID: 7, Platform: service.PlatformAnthropic}
	apiKey := &service.APIKey{ID: 1, GroupID: &group.ID, Group: group}
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware2.ContextKeyAPIKey), apiKey)
		c.Next()
	})
	router.GET("/v1/models", h.Models)
	router.GET("/v1/models/:model", h.Models)
	return h, router
}

func TestModelsIncludesComboAliasOnce(t *testing.T) {
	_, router := newComboModelsTestHandler(t, []service.ComboAliasInfo{
		{ComboKey: "asisten-kerja", DisplayName: "Asisten Kerja", Status: service.ComboStatusActive},
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	ids := make([]string, 0)
	for _, item := range gjson.GetBytes(recorder.Body.Bytes(), "data").Array() {
		ids = append(ids, item.Get("id").String())
	}
	count := 0
	for _, id := range ids {
		if id == "asisten-kerja" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("combo alias appears %d times in %v", count, ids)
	}
}

func TestModelsServesComboAliasEntryByID(t *testing.T) {
	_, router := newComboModelsTestHandler(t, []service.ComboAliasInfo{
		{ComboKey: "asisten-kerja", DisplayName: "Asisten Kerja", Status: service.ComboStatusActive},
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/models/asisten-kerja", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if got := gjson.GetBytes(recorder.Body.Bytes(), "id").String(); got != "asisten-kerja" {
		t.Fatalf("id = %q, body = %s", got, recorder.Body.String())
	}
}

func TestComboAliasAllowedForGroupChecksActiveAliases(t *testing.T) {
	h, _ := newComboModelsTestHandler(t, []service.ComboAliasInfo{
		{ComboKey: "asisten-kerja", DisplayName: "Asisten Kerja", Status: service.ComboStatusActive},
	})
	ctx := context.Background()
	if !h.ComboAliasAllowedForGroup(ctx, 7, "asisten-kerja") {
		t.Fatal("allowed alias rejected")
	}
	if h.ComboAliasAllowedForGroup(ctx, 7, "asisten-lain") {
		t.Fatal("unknown alias accepted")
	}
	if h.ComboAliasAllowedForGroup(ctx, 0, "asisten-kerja") {
		t.Fatal("missing group accepted")
	}
}

func TestAppendComboAliasIDsSkipsDuplicates(t *testing.T) {
	h, _ := newComboModelsTestHandler(t, []service.ComboAliasInfo{{ComboKey: "asisten-kerja"}})
	group := &service.Group{ID: 7, Platform: service.PlatformAnthropic}
	apiKey := &service.APIKey{Group: group}
	models := h.appendComboAliasIDs(context.Background(), apiKey, []string{"claude-sonnet-4-5"})
	if got := strings.Join(models, ","); got != "claude-sonnet-4-5,asisten-kerja" {
		t.Fatalf("models = %q", got)
	}
	models = h.appendComboAliasIDs(context.Background(), apiKey, []string{"Asisten-Kerja"})
	if len(models) != 1 {
		t.Fatalf("duplicate alias appended: %v", models)
	}
}
