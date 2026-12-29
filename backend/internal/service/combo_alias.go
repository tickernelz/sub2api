package service

import "context"

type ComboAliasInfo struct {
	ComboKey    string
	DisplayName string
	Status      string
}

func (s *ComboService) ListActiveAliasesForGroup(ctx context.Context, groupID int64) ([]ComboAliasInfo, error) {
	if s == nil || s.repo == nil || groupID <= 0 {
		return nil, nil
	}
	return s.repo.ListActiveAliasesForGroup(ctx, groupID)
}
