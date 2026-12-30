package service

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
)

const (
	comboAliasIndexTTL     = 5 * time.Second
	comboAliasIndexTimeout = 2 * time.Second
)

type ComboAliasInfo struct {
	ComboKey    string
	DisplayName string
	Status      string
}

type comboAliasIndex struct {
	mu             sync.Mutex
	keys           map[string]struct{}
	loadedAt       time.Time
	generation     uint64
	keysGeneration uint64
	refreshing     bool
}

func (i *comboAliasIndex) invalidate() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.generation++
}

func (i *comboAliasIndex) load(ctx context.Context, repo ComboRepository, now time.Time) map[string]struct{} {
	i.mu.Lock()
	current := i.keys != nil && i.keysGeneration == i.generation
	if current && (i.refreshing || now.Sub(i.loadedAt) < comboAliasIndexTTL) {
		defer i.mu.Unlock()
		return i.keys
	}
	generation := i.generation
	i.refreshing = true
	i.mu.Unlock()

	query, cancel := context.WithTimeout(context.WithoutCancel(ctx), comboAliasIndexTimeout)
	defer cancel()
	aliases, err := repo.ListReservedAliases(query)

	i.mu.Lock()
	defer i.mu.Unlock()
	i.refreshing = false
	if err != nil {
		i.loadedAt = now
		return i.keys
	}
	keys := make(map[string]struct{}, len(aliases))
	for _, alias := range aliases {
		keys[strings.ToLower(strings.TrimSpace(alias))] = struct{}{}
	}
	i.keys, i.keysGeneration, i.loadedAt = keys, generation, now
	return keys
}

func (s *ComboService) HasReservedAliases(ctx context.Context) bool {
	return s != nil && s.repo != nil && len(s.aliases.load(ctx, s.repo, s.now())) > 0
}

// IsReservedAlias reports whether a model name belongs to a combo, including inactive and deleted ones.
func (s *ComboService) IsReservedAlias(ctx context.Context, model string) bool {
	if s == nil || s.repo == nil {
		return false
	}
	_, reserved := s.aliases.load(ctx, s.repo, s.now())[strings.ToLower(strings.TrimSpace(model))]
	return reserved
}

func (s *ComboService) ensureAliasAvailable(ctx context.Context, comboKey string) error {
	if slices.Contains(claude.DefaultModelIDs(), comboKey) ||
		slices.Contains(openai.DefaultModelIDs(), comboKey) ||
		slices.Contains(xai.DefaultModelIDs(), comboKey) {
		return ErrComboAliasBusy
	}
	used, err := s.repo.AliasUsedByModel(ctx, comboKey)
	if err != nil {
		return err
	}
	if used {
		return ErrComboAliasBusy
	}
	return nil
}

func (s *ComboService) ListActiveAliasesForGroup(ctx context.Context, groupID int64) ([]ComboAliasInfo, error) {
	if s == nil || s.repo == nil || groupID <= 0 {
		return nil, nil
	}
	return s.repo.ListActiveAliasesForGroup(ctx, groupID)
}
