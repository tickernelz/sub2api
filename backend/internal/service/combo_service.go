package service

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

type ComboRepository interface {
	List(ctx context.Context, includeInactive bool) ([]ComboSummary, error)
	Get(ctx context.Context, id int64) (*ComboModel, error)
	GetByKey(ctx context.Context, comboKey string) (*ComboModel, error)
	LookupByKey(ctx context.Context, comboKey string) (*ComboModel, error)
	Create(ctx context.Context, combo *ComboModel) (*ComboModel, error)
	Update(ctx context.Context, combo *ComboModel, expectedRevision int64) (*ComboModel, error)
	SoftDelete(ctx context.Context, id int64) error
	UpdateStatus(ctx context.Context, id int64, status string, expectedRevision int64) (*ComboModel, error)
	UpdateForcedTarget(ctx context.Context, id int64, forced ComboTargetKey, expectedRevision int64) (*ComboModel, error)
	InsertAttemptEvent(ctx context.Context, event *ComboAttemptEvent) error
	AggregateAttempts(ctx context.Context, query ComboDiagnosticsQuery) (*ComboDiagnostics, error)
	DeleteAttemptEventsBefore(ctx context.Context, before time.Time) error
	ListActiveAliasesForGroup(ctx context.Context, groupID int64) ([]ComboAliasInfo, error)
	ListReservedAliases(ctx context.Context) ([]string, error)
	AliasUsedByModel(ctx context.Context, comboKey string) (bool, error)
}

type ComboService struct {
	repo        ComboRepository
	groupRepo   GroupRepository
	accountRepo AccountRepository
	routeRepo   CompositeModelRouteRepository
	cfg         *config.Config
	stateStore  ComboStateStore
	nowFn       func() time.Time
	registry    *ModelRegistry
	aliases     comboAliasIndex
	lastPrune   atomic.Int64
}

func NewComboService(
	repo ComboRepository,
	groupRepo GroupRepository,
	accountRepo AccountRepository,
	routeRepo CompositeModelRouteRepository,
) *ComboService {
	return &ComboService{
		repo:        repo,
		groupRepo:   groupRepo,
		accountRepo: accountRepo,
		routeRepo:   routeRepo,
		stateStore:  NewMemoryComboStateStore(),
		nowFn:       time.Now,
	}
}

func ProvideComboService(
	repo ComboRepository,
	groupRepo GroupRepository,
	accountRepo AccountRepository,
	routeRepo CompositeModelRouteRepository,
	cfg *config.Config,
	registry *ModelRegistry,
) *ComboService {
	svc := NewComboService(repo, groupRepo, accountRepo, routeRepo)
	svc.ConfigureRuntime(cfg, nil)
	svc.SetModelRegistry(registry)
	return svc
}

func (s *ComboService) SetModelRegistry(registry *ModelRegistry) {
	s.registry = registry
}

func (s *ComboService) SearchModelRegistry(query string) ModelRegistrySearchResult {
	return s.registry.Search(query)
}

func (s *ComboService) planResolver() *ComboPlanResolver {
	return NewComboPlanResolver(s.groupRepo, s.accountRepo, s.routeRepo, s.registry)
}

func (s *ComboService) ConfigureRuntime(cfg *config.Config, stateStore ComboStateStore) {
	if s == nil {
		return
	}
	s.cfg = cfg
	if stateStore != nil {
		s.stateStore = stateStore
	}
}

func (s *ComboService) now() time.Time {
	if s != nil && s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *ComboService) List(ctx context.Context, includeInactive bool) ([]ComboSummary, error) {
	if s == nil || s.repo == nil {
		return nil, ErrComboNotFound
	}
	return s.repo.List(ctx, includeInactive)
}

func (s *ComboService) Get(ctx context.Context, id int64) (*ComboModel, error) {
	if s == nil || s.repo == nil {
		return nil, ErrComboNotFound
	}
	return s.repo.Get(ctx, id)
}

func (s *ComboService) GetByKey(ctx context.Context, comboKey string) (*ComboModel, error) {
	if s == nil || s.repo == nil {
		return nil, ErrComboNotFound
	}
	return s.repo.GetByKey(ctx, strings.ToLower(strings.TrimSpace(comboKey)))
}

func (s *ComboService) Create(ctx context.Context, combo *ComboModel) (*ComboModel, error) {
	if s == nil || s.repo == nil {
		return nil, ErrComboNotFound
	}
	if err := ValidateComboModel(combo); err != nil {
		return nil, err
	}
	if err := s.validateTargets(ctx, combo); err != nil {
		return nil, err
	}
	if combo.Status == ComboStatusActive {
		if err := s.ensureActivatable(ctx, combo); err != nil {
			return nil, err
		}
	}
	if err := s.ensureAliasAvailable(ctx, combo.ComboKey); err != nil {
		return nil, err
	}
	defer s.aliases.invalidate()
	return s.repo.Create(ctx, combo)
}

func (s *ComboService) Update(ctx context.Context, combo *ComboModel, expectedRevision int64) (*ComboModel, error) {
	if s == nil || s.repo == nil {
		return nil, ErrComboNotFound
	}
	if combo == nil {
		return nil, ErrComboInvalid
	}
	if err := ValidateComboModel(combo); err != nil {
		return nil, err
	}
	if err := s.validateTargets(ctx, combo); err != nil {
		return nil, err
	}
	if combo.Status == ComboStatusActive {
		if err := s.ensureActivatable(ctx, combo); err != nil {
			return nil, err
		}
	}
	if err := s.ensureAliasAvailable(ctx, combo.ComboKey); err != nil {
		return nil, err
	}
	defer s.aliases.invalidate()
	return s.repo.Update(ctx, combo, expectedRevision)
}

func (s *ComboService) SetStatus(ctx context.Context, id int64, status string, expectedRevision int64) (*ComboModel, error) {
	if s == nil || s.repo == nil {
		return nil, ErrComboNotFound
	}
	normalized := NormalizeComboStatus(status)
	if normalized == ComboStatusActive {
		combo, err := s.repo.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		combo.Status = normalized
		if err := s.ensureActivatable(ctx, combo); err != nil {
			return nil, err
		}
	}
	return s.repo.UpdateStatus(ctx, id, normalized, expectedRevision)
}

// ForceTarget makes new requests try one target first; an empty target returns to the priority order.
func (s *ComboService) ForceTarget(ctx context.Context, id int64, forced ComboTargetKey, expectedRevision int64) (*ComboModel, error) {
	combo, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if forced.GroupID != 0 || forced.ModelID != "" {
		target, ok := combo.TargetByGroupModel(forced.GroupID, forced.ModelID)
		if !ok {
			return nil, ErrComboInvalid.WithMetadata(map[string]string{"reason": "the forced model is not in this combo"})
		}
		forced = ComboTargetKey{GroupID: target.GroupID, ModelID: target.ModelID}
	}
	return s.repo.UpdateForcedTarget(ctx, id, forced, expectedRevision)
}

// Duplicate saves a draft copy of a combo under the first free key.
func (s *ComboService) Duplicate(ctx context.Context, id int64) (*ComboModel, error) {
	source, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	baseKey := comboCopySuffix.ReplaceAllString(source.ComboKey, "")
	baseName := comboCopySuffix.ReplaceAllString(source.DisplayName, "")
	for number := 1; number <= comboCopiesLimit; number++ {
		suffix := "copy"
		if number > 1 {
			suffix += " " + strconv.Itoa(number)
		}
		duplicate := *source
		duplicate.ID, duplicate.Status = 0, ComboStatusDraft
		duplicate.ComboKey = comboCopyText(baseKey, "-"+strings.ReplaceAll(suffix, " ", "-"))
		if baseName != "" {
			duplicate.DisplayName = comboCopyText(baseName, " "+suffix)
		}
		created, err := s.Create(ctx, &duplicate)
		if errors.Is(err, ErrComboExists) || errors.Is(err, ErrComboAliasBusy) {
			continue
		}
		return created, err
	}
	return nil, ErrComboExists
}

func comboCopyText(base, suffix string) string {
	runes := []rune(base)
	return string(runes[:min(len(runes), comboKeyMaxLen-len(suffix))]) + suffix
}

func (s *ComboService) Delete(ctx context.Context, id int64) error {
	if s == nil || s.repo == nil {
		return ErrComboNotFound
	}
	defer s.aliases.invalidate()
	return s.repo.SoftDelete(ctx, id)
}

func (s *ComboService) PreviewPlan(ctx context.Context, combo *ComboModel, req ComboRequest) (ComboPreview, error) {
	now := s.now()
	candidates, err := NewComboPlanBuilder(s).buildCandidates(ctx, combo)
	if err != nil {
		return ComboPreview{}, err
	}
	if err := s.countComboTargetAccounts(ctx, candidates); err != nil {
		return ComboPreview{}, err
	}
	if req.Endpoint == "" {
		req.Endpoint = CompositeRouteEndpointMessages
	}
	return buildComboPreview(combo, req, candidates, ResolveComboPlan(combo, req, candidates, now)), nil
}

func (s *ComboService) countComboTargetAccounts(ctx context.Context, candidates map[ComboTargetKey]ComboTargetCandidate) error {
	if s.accountRepo == nil {
		return nil
	}
	accountsByGroup := make(map[int64][]Account)
	for key, candidate := range candidates {
		groupID := candidate.Target.GroupID
		accounts, loaded := accountsByGroup[groupID]
		if !loaded {
			var err error
			if accounts, err = s.accountRepo.ListByGroup(ctx, groupID); err != nil {
				return err
			}
			accountsByGroup[groupID] = accounts
		}
		for i := range accounts {
			switch {
			case !comboAccountServesModel(candidate.Group, &accounts[i], candidate.Target.ModelID):
			case candidate.Target.excludesAccount(accounts[i].ID):
				candidate.ExcludedAccounts++
			default:
				candidate.TotalAccounts++
			}
		}
		candidate.TotalAccounts = max(candidate.TotalAccounts, candidate.ReadyAccounts)
		candidates[key] = candidate
	}
	return nil
}

func (s *ComboService) validateTargets(ctx context.Context, combo *ComboModel) error {
	if s.groupRepo == nil {
		return nil
	}
	for _, target := range combo.Targets {
		if _, err := s.groupRepo.GetByID(ctx, target.GroupID); err != nil {
			return ErrComboInvalid.WithCause(err).WithMetadata(map[string]string{"group_id": strconv.FormatInt(target.GroupID, 10)})
		}
		if err := s.validateExclusions(ctx, target); err != nil {
			return err
		}
	}
	for _, groupID := range combo.AccessGroupIDs {
		if _, err := s.groupRepo.GetByID(ctx, groupID); err != nil {
			return ErrComboInvalid.WithCause(err).WithMetadata(map[string]string{"access_group_id": strconv.FormatInt(groupID, 10)})
		}
	}
	return nil
}

func (s *ComboService) validateExclusions(ctx context.Context, target ComboTarget) error {
	if len(target.ExcludedAccountIDs) == 0 {
		return nil
	}
	models, err := s.GroupModels(ctx, target.GroupID, target.ModelID)
	if err != nil {
		return err
	}
	for _, model := range models {
		if !slices.ContainsFunc(model.Accounts, func(account ComboModelAccount) bool { return !target.excludesAccount(account.ID) }) {
			return ErrComboNoAccountLeft.WithMetadata(map[string]string{"model": target.ModelID})
		}
	}
	return nil
}

func (s *ComboService) ensureActivatable(ctx context.Context, combo *ComboModel) error {
	candidates, err := s.planResolver().BuildCandidateMap(ctx, combo)
	if err != nil {
		return err
	}
	for _, endpoint := range []string{CompositeRouteEndpointMessages, CompositeRouteEndpointChatCompletions, CompositeRouteEndpointResponses} {
		if plan := ResolveComboPlan(combo, ComboRequest{Endpoint: endpoint}, candidates, s.now()); len(plan.Entries) > 0 {
			return nil
		}
	}
	return ErrComboInvalid.WithMetadata(map[string]string{"reason": "no target has a ready account"})
}
