package admin

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type MLAIOAuthHandler struct {
	mlaiOAuthService *service.MLAIOAuthService
	adminService     service.AdminService
}

func NewMLAIOAuthHandler(mlaiOAuthService *service.MLAIOAuthService, adminService service.AdminService) *MLAIOAuthHandler {
	return &MLAIOAuthHandler{mlaiOAuthService: mlaiOAuthService, adminService: adminService}
}

type mlaiLoginStartRequest struct {
	ProxyID *int64 `json:"proxy_id"`
	Label   string `json:"label"`
	BaseURL string `json:"base_url"`
}

type mlaiLoginStartResponse struct {
	LoginID      string `json:"login_id"`
	AuthorizeURL string `json:"authorize_url"`
	State        string `json:"state"`
	ExpiresIn    int    `json:"expires_in"`
}

func (h *MLAIOAuthHandler) StartLogin(c *gin.Context) {
	var req mlaiLoginStartRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	start, err := h.mlaiOAuthService.StartLogin(c.Request.Context(), req.ProxyID, strings.TrimSpace(req.Label), req.BaseURL)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, mlaiLoginStartResponse{
		LoginID:      start.LoginID,
		AuthorizeURL: start.AuthorizeURL,
		State:        start.State,
		ExpiresIn:    start.ExpiresIn,
	})
}

type mlaiLoginCompleteRequest struct {
	LoginID     string         `json:"login_id" binding:"required"`
	Callback    string         `json:"callback"`
	Code        string         `json:"code"`
	Name        string         `json:"name"`
	Notes       *string        `json:"notes"`
	ProxyID     *int64         `json:"proxy_id"`
	BaseURL     string         `json:"base_url"`
	GroupIDs    []int64        `json:"group_ids"`
	Credentials map[string]any `json:"credentials"`
	Extra       map[string]any `json:"extra"`

	Concurrency        int      `json:"concurrency"`
	Priority           int      `json:"priority"`
	RateMultiplier     *float64 `json:"rate_multiplier"`
	LoadFactor         *int     `json:"load_factor"`
	ExpiresAt          *int64   `json:"expires_at"`
	AutoPauseOnExpired *bool    `json:"auto_pause_on_expired"`
}

var mlaiLoginCredentialOptions = []string{"model_mapping", "temp_unschedulable_enabled", "temp_unschedulable_rules"}

func (r *mlaiLoginCompleteRequest) validate() error {
	if r.RateMultiplier != nil && *r.RateMultiplier < 0 {
		return infraerrors.BadRequest("INVALID_RATE_MULTIPLIER", "rate_multiplier must be >= 0")
	}
	sanitizeExtraBaseRPM(r.Extra)
	return service.ValidateUpstreamRequestIDHeaderExtra(r.Extra)
}

func (r *mlaiLoginCompleteRequest) callbackInput() string {
	if trimmed := strings.TrimSpace(r.Callback); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(r.Code)
}

type mlaiLoginCompleteResponse struct {
	Account *dto.Account `json:"account"`
	Email   string       `json:"email,omitempty"`
	Name    string       `json:"name,omitempty"`
}

func (h *MLAIOAuthHandler) CompleteLogin(c *gin.Context) {
	var req mlaiLoginCompleteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	if err := req.validate(); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	result, err := h.mlaiOAuthService.CompleteLogin(c.Request.Context(), req.LoginID, req.callbackInput(), req.BaseURL)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = strings.TrimSpace(result.Email)
	}
	if name == "" {
		name = strings.TrimSpace(result.Name)
	}
	if name == "" {
		name = "ML.ai Account"
	}
	credentials := h.mlaiOAuthService.BuildCredentials(result, req.BaseURL)
	for _, key := range mlaiLoginCredentialOptions {
		if value, ok := req.Credentials[key]; ok && value != nil {
			credentials[key] = value
		}
	}
	account, err := h.adminService.CreateAccount(c.Request.Context(), &service.CreateAccountInput{
		Name:               name,
		Notes:              req.Notes,
		Platform:           service.PlatformMLAI,
		Type:               service.AccountTypeOAuth,
		Credentials:        credentials,
		Extra:              req.Extra,
		ProxyID:            req.ProxyID,
		Concurrency:        req.Concurrency,
		Priority:           req.Priority,
		RateMultiplier:     req.RateMultiplier,
		LoadFactor:         req.LoadFactor,
		GroupIDs:           req.GroupIDs,
		ExpiresAt:          req.ExpiresAt,
		AutoPauseOnExpired: req.AutoPauseOnExpired,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, mlaiLoginCompleteResponse{
		Account: dto.AccountFromService(account),
		Email:   result.Email,
		Name:    result.Name,
	})
}

func (h *MLAIOAuthHandler) RefreshAccount(c *gin.Context) {
	accountID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid account ID")
		return
	}
	account, err := h.adminService.GetAccount(c.Request.Context(), accountID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if account == nil || !account.IsMLAI() {
		response.Error(c, http.StatusBadRequest, "Account is not an ML.ai account")
		return
	}
	response.Success(c, gin.H{
		"has_session": account.GetMLAIDeviceToken() != "",
		"email":       account.GetCredential("email"),
		"label":       account.GetCredential("label"),
		"expires_at":  account.GetCredential("expires_at"),
	})
}
