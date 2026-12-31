package handler

import (
	"context"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (h *GatewayHandler) comboAliasesForGroup(ctx context.Context, apiKey *service.APIKey) []service.ComboAliasInfo {
	if h == nil || h.comboService == nil || apiKey == nil || apiKey.Group == nil {
		return nil
	}
	aliases, err := h.comboService.ListActiveAliasesForGroup(ctx, apiKey.Group.ID)
	if err != nil {
		return nil
	}
	return aliases
}

func (h *GatewayHandler) comboAliasIDsForGroup(ctx context.Context, apiKey *service.APIKey) []string {
	aliases := h.comboAliasesForGroup(ctx, apiKey)
	if len(aliases) == 0 {
		return nil
	}
	ids := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		key := strings.TrimSpace(alias.ComboKey)
		if key == "" {
			continue
		}
		ids = append(ids, key)
	}
	return ids
}

func (h *GatewayHandler) comboAliasAllowedForGroup(ctx context.Context, groupID int64, alias string) bool {
	if h == nil || h.comboService == nil || groupID <= 0 {
		return false
	}
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return false
	}
	if service.ComboTrialFromContext(ctx).Covers(alias) {
		return true
	}
	aliases, err := h.comboService.ListActiveAliasesForGroup(ctx, groupID)
	if err != nil {
		return false
	}
	for _, item := range aliases {
		if strings.EqualFold(strings.TrimSpace(item.ComboKey), alias) {
			return true
		}
	}
	return false
}

func (h *GatewayHandler) ComboAliasAllowedForGroup(ctx context.Context, groupID int64, alias string) bool {
	return h.comboAliasAllowedForGroup(ctx, groupID, alias)
}

func comboAliasDisplayName(alias service.ComboAliasInfo) string {
	if name := strings.TrimSpace(alias.DisplayName); name != "" {
		return name
	}
	return strings.TrimSpace(alias.ComboKey)
}

func appendComboAliasesToGeneric[T any](models []T, aliases []service.ComboAliasInfo, id func(T) string, build func(service.ComboAliasInfo) T) []T {
	if len(aliases) == 0 {
		return models
	}
	seen := make(map[string]struct{}, len(models)+len(aliases))
	for _, model := range models {
		seen[strings.ToLower(strings.TrimSpace(id(model)))] = struct{}{}
	}
	out := append([]T(nil), models...)
	for _, alias := range aliases {
		key := strings.ToLower(strings.TrimSpace(alias.ComboKey))
		if key == "" {
			continue
		}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, build(alias))
	}
	return out
}

func (h *GatewayHandler) appendComboAliasIDs(ctx context.Context, apiKey *service.APIKey, modelIDs []string) []string {
	aliases := h.comboAliasIDsForGroup(ctx, apiKey)
	if len(aliases) == 0 {
		return modelIDs
	}
	seen := make(map[string]struct{}, len(modelIDs)+len(aliases))
	for _, id := range modelIDs {
		seen[strings.ToLower(strings.TrimSpace(id))] = struct{}{}
	}
	out := append([]string(nil), modelIDs...)
	for _, alias := range aliases {
		key := strings.ToLower(alias)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, alias)
	}
	return out
}
