package admin

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

type ComboHandler struct {
	comboService  *service.ComboService
	apiKeyService *service.APIKeyService
	gateway       http.Handler
}

func NewComboHandler(comboService *service.ComboService, apiKeyService *service.APIKeyService) *ComboHandler {
	return &ComboHandler{comboService: comboService, apiKeyService: apiKeyService}
}

type ComboTargetRequest struct {
	GroupID            int64    `json:"group_id" binding:"required"`
	ModelID            string   `json:"model_id" binding:"required"`
	VisionMode         string   `json:"vision_mode"`
	VideoMode          string   `json:"video_mode"`
	RegistryModel      string   `json:"registry_model"`
	EffortLevels       []string `json:"effort_levels"`
	EffortOverride     string   `json:"effort_override"`
	ExcludedAccountIDs []int64  `json:"excluded_account_ids"`
}

type ComboModelRequest struct {
	ComboKey          string               `json:"combo_key" binding:"required"`
	DisplayName       string               `json:"display_name"`
	Description       string               `json:"description"`
	Status            string               `json:"status" binding:"omitempty,oneof=draft active disabled"`
	DefaultEffort     string               `json:"default_effort" binding:"omitempty,oneof=minimal low medium high xhigh max"`
	AllowVision       *bool                `json:"allow_vision"`
	AllowVideoRead    *bool                `json:"allow_video_read"`
	SystemInstruction string               `json:"system_instruction"`
	ScopeAllGroups    bool                 `json:"scope_all_groups"`
	ForcedGroupID     int64                `json:"forced_group_id"`
	ForcedModelID     string               `json:"forced_model_id"`
	AccessGroupIDs    []int64              `json:"access_group_ids"`
	Targets           []ComboTargetRequest `json:"targets" binding:"required"`
	Revision          *int64               `json:"revision"`
}

type ComboStatusRequest struct {
	Status   string `json:"status" binding:"required,oneof=draft active disabled"`
	Revision *int64 `json:"revision"`
}

type ComboForceRequest struct {
	GroupID  int64  `json:"group_id"`
	ModelID  string `json:"model_id"`
	Revision int64  `json:"revision" binding:"required"`
}

type ComboPreviewRequest struct {
	ComboKey        string               `json:"combo_key"`
	Status          string               `json:"status" binding:"omitempty,oneof=draft active disabled"`
	DefaultEffort   string               `json:"default_effort" binding:"omitempty,oneof=minimal low medium high xhigh max"`
	AllowVision     *bool                `json:"allow_vision"`
	AllowVideoRead  *bool                `json:"allow_video_read"`
	ScopeAllGroups  bool                 `json:"scope_all_groups"`
	ForcedGroupID   int64                `json:"forced_group_id"`
	ForcedModelID   string               `json:"forced_model_id"`
	AccessGroupIDs  []int64              `json:"access_group_ids"`
	Targets         []ComboTargetRequest `json:"targets" binding:"required"`
	Endpoint        string               `json:"endpoint" binding:"omitempty,oneof=messages count_tokens responses chat_completions"`
	AccessGroupID   int64                `json:"access_group_id"`
	HasImage        bool                 `json:"has_image"`
	HasVideo        bool                 `json:"has_video"`
	HasTools        bool                 `json:"has_tools"`
	RequestedEffort string               `json:"requested_effort"`
}

func (r ComboModelRequest) toService(comboID int64) *service.ComboModel {
	combo := &service.ComboModel{
		ID:                comboID,
		ComboKey:          r.ComboKey,
		DisplayName:       r.DisplayName,
		Description:       r.Description,
		Status:            r.Status,
		DefaultEffort:     r.DefaultEffort,
		AllowVision:       true,
		AllowVideoRead:    false,
		SystemInstruction: r.SystemInstruction,
		ScopeAllGroups:    r.ScopeAllGroups,
		ForcedGroupID:     r.ForcedGroupID,
		ForcedModelID:     r.ForcedModelID,
		AccessGroupIDs:    append([]int64(nil), r.AccessGroupIDs...),
	}
	if r.AllowVision != nil {
		combo.AllowVision = *r.AllowVision
	}
	if r.AllowVideoRead != nil {
		combo.AllowVideoRead = *r.AllowVideoRead
	}
	for i, target := range r.Targets {
		combo.Targets = append(combo.Targets, service.ComboTarget{
			Position:           i + 1,
			GroupID:            target.GroupID,
			ModelID:            target.ModelID,
			VisionMode:         target.VisionMode,
			VideoMode:          target.VideoMode,
			RegistryModel:      target.RegistryModel,
			EffortLevels:       target.EffortLevels,
			EffortOverride:     target.EffortOverride,
			ExcludedAccountIDs: target.ExcludedAccountIDs,
		})
	}
	return combo
}

func (h *ComboHandler) List(c *gin.Context) {
	includeInactive := strings.EqualFold(strings.TrimSpace(c.Query("include_inactive")), "true")
	items, err := h.comboService.List(c.Request.Context(), includeInactive)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, items)
}

func (h *ComboHandler) Get(c *gin.Context) {
	id, ok := parseComboID(c)
	if !ok {
		return
	}
	combo, err := h.comboService.Get(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, combo)
}

func (h *ComboHandler) GroupModels(c *gin.Context) {
	groupID, err := strconv.ParseInt(strings.TrimSpace(c.Query("group_id")), 10, 64)
	if err != nil || groupID <= 0 {
		response.BadRequest(c, "Invalid group_id")
		return
	}
	models, err := h.comboService.GroupModels(c.Request.Context(), groupID, c.Query("model"))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, models)
}

func (h *ComboHandler) SearchModelRegistry(c *gin.Context) {
	response.Success(c, h.comboService.SearchModelRegistry(c.Query("q")))
}

func (h *ComboHandler) Create(c *gin.Context) {
	var req ComboModelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request body: "+err.Error())
		return
	}
	combo, err := h.comboService.Create(c.Request.Context(), req.toService(0))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Created(c, combo)
}

func (h *ComboHandler) Update(c *gin.Context) {
	id, ok := parseComboID(c)
	if !ok {
		return
	}
	var req ComboModelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request body: "+err.Error())
		return
	}
	expected := int64(0)
	if req.Revision != nil {
		expected = *req.Revision
	}
	combo, err := h.comboService.Update(c.Request.Context(), req.toService(id), expected)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, combo)
}

func (h *ComboHandler) UpdateStatus(c *gin.Context) {
	id, ok := parseComboID(c)
	if !ok {
		return
	}
	var req ComboStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request body: "+err.Error())
		return
	}
	expected := int64(0)
	if req.Revision != nil {
		expected = *req.Revision
	}
	combo, err := h.comboService.SetStatus(c.Request.Context(), id, req.Status, expected)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, combo)
}

func (h *ComboHandler) ForceTarget(c *gin.Context) {
	id, ok := parseComboID(c)
	if !ok {
		return
	}
	var req ComboForceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request body: "+err.Error())
		return
	}
	forced := service.ComboTargetKey{GroupID: req.GroupID, ModelID: strings.TrimSpace(req.ModelID)}
	combo, err := h.comboService.ForceTarget(c.Request.Context(), id, forced, req.Revision)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, combo)
}

func (h *ComboHandler) Duplicate(c *gin.Context) {
	id, ok := parseComboID(c)
	if !ok {
		return
	}
	combo, err := h.comboService.Duplicate(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Created(c, combo)
}

func (h *ComboHandler) Delete(c *gin.Context) {
	id, ok := parseComboID(c)
	if !ok {
		return
	}
	if err := h.comboService.Delete(c.Request.Context(), id); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"deleted": true, "id": id})
}

func (h *ComboHandler) Preview(c *gin.Context) {
	var req ComboPreviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request body: "+err.Error())
		return
	}
	combo := (&ComboModelRequest{
		ComboKey:       req.ComboKey,
		Status:         req.Status,
		DefaultEffort:  req.DefaultEffort,
		AllowVision:    req.AllowVision,
		AllowVideoRead: req.AllowVideoRead,
		ScopeAllGroups: req.ScopeAllGroups,
		ForcedGroupID:  req.ForcedGroupID,
		ForcedModelID:  req.ForcedModelID,
		AccessGroupIDs: req.AccessGroupIDs,
		Targets:        req.Targets,
	}).toService(0)
	if combo.ComboKey == "" {
		combo.ComboKey = "preview"
	}
	if combo.Status == "" {
		combo.Status = service.ComboStatusActive
	}
	if err := service.ValidateComboModel(combo); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	plan, err := h.comboService.PreviewPlan(c.Request.Context(), combo, service.ComboRequest{
		Endpoint:        req.Endpoint,
		AccessGroupID:   req.AccessGroupID,
		HasImage:        req.HasImage,
		HasVideo:        req.HasVideo,
		HasTools:        req.HasTools,
		RequestedEffort: req.RequestedEffort,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.JSON(http.StatusOK, response.Response{Code: 0, Message: "success", Data: plan})
}

func (h *ComboHandler) Diagnostics(c *gin.Context) {
	id, ok := parseComboID(c)
	if !ok {
		return
	}
	report, err := h.comboService.Diagnostics(c.Request.Context(), id, c.Query("period"), strings.TrimSpace(c.Query("endpoint")))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, report)
}

func parseComboID(c *gin.Context) (int64, bool) {
	raw := strings.TrimSpace(c.Param("id"))
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid id")
		return 0, false
	}
	return id, true
}
