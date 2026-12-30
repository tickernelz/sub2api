package service

import (
	"context"
	"strconv"
	"strings"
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
	InsertAttemptEvent(ctx context.Context, event *ComboAttemptEvent) error
	ListAttemptEvents(ctx context.Context, comboID int64, since time.Time, limit int) ([]ComboAttemptEvent, error)
	ListActiveAliasesForGroup(ctx context.Context, groupID int64) ([]ComboAliasInfo, error)
}

type ComboService struct {
	repo        ComboRepository
	groupRepo   GroupRepository
	accountRepo AccountRepository
	routeRepo   CompositeModelRouteRepository
	cfg         *config.Config
	stateStore  ComboStateStore
	nowFn       func() time.Time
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
	stateStore ComboStateStore,
) *ComboService {
	svc := NewComboService(repo, groupRepo, accountRepo, routeRepo)
	svc.ConfigureRuntime(cfg, stateStore)
	return svc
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
		if err := s.ensureActivatable(ctx, combo); err != nil {
			return nil, err
		}
	}
	return s.repo.UpdateStatus(ctx, id, normalized, expectedRevision)
}

func (s *ComboService) Delete(ctx context.Context, id int64) error {
	if s == nil || s.repo == nil {
		return ErrComboNotFound
	}
	return s.repo.SoftDelete(ctx, id)
}

func (s *ComboService) PreviewPlan(ctx context.Context, combo *ComboModel, req ComboRequest) (ComboPreview, error) {
	now := s.now()
	candidates, err := NewComboPlanBuilder(s).buildCandidates(ctx, combo, now)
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
			if accounts[i].IsModelSupported(candidate.Target.ModelID) {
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
	}
	for _, groupID := range combo.AccessGroupIDs {
		if _, err := s.groupRepo.GetByID(ctx, groupID); err != nil {
			return ErrComboInvalid.WithCause(err).WithMetadata(map[string]string{"access_group_id": strconv.FormatInt(groupID, 10)})
		}
	}
	return nil
}

func (s *ComboService) ensureActivatable(ctx context.Context, combo *ComboModel) error {
	resolver := NewComboPlanResolver(s.groupRepo, s.accountRepo, s.routeRepo)
	candidates, err := resolver.BuildCandidateMap(ctx, combo, s.now())
	if err != nil {
		return err
	}
	plan := ResolveComboPlan(combo, ComboRequest{Endpoint: CompositeRouteEndpointMessages}, candidates, s.now())
	if len(plan.Entries) == 0 {
		return ErrComboInvalid.WithMetadata(map[string]string{"reason": "no target has a ready account"})
	}
	return nil
}
