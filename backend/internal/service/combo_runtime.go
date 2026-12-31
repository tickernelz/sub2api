package service

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
)

const (
	comboStatePrefix      = "combo:runtime"
	comboAttemptWriteTime = 3 * time.Second
)

type ComboStateStore interface {
	Load(ctx context.Context, key string) (string, bool, error)
	Save(ctx context.Context, key, value string, ttl time.Duration) error
	Delete(ctx context.Context, key string) error
}

type ComboConfigSnapshot struct {
	Revision int64
	Combo    *ComboModel
}

func (s *ComboService) stateStoreOrDefault() ComboStateStore {
	if s != nil && s.stateStore != nil {
		return s.stateStore
	}
	return nil
}

func (s *ComboService) nowTime() time.Time {
	if s != nil && s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *ComboService) ComboAttemptBudget() (attempts int, retryWindow time.Duration, rest time.Duration) {
	attempts = 3
	retryWindow = 5 * time.Second
	rest = 60 * time.Second
	if s != nil && s.cfg != nil {
		if s.cfg.Gateway.ComboAttemptsPerModel > 0 {
			attempts = s.cfg.Gateway.ComboAttemptsPerModel
		}
		if s.cfg.Gateway.ComboRetryWindowSeconds > 0 {
			retryWindow = time.Duration(s.cfg.Gateway.ComboRetryWindowSeconds) * time.Second
		}
		if s.cfg.Gateway.ComboModelRestSeconds > 0 {
			rest = time.Duration(s.cfg.Gateway.ComboModelRestSeconds) * time.Second
		}
	}
	return attempts, retryWindow, rest
}

func ComboRestKey(target ComboTarget) string {
	key := strconv.FormatInt(target.GroupID, 10) + "|" + strings.ToLower(strings.TrimSpace(target.ModelID))
	for _, accountID := range target.ExcludedAccountIDs {
		key += "|-" + strconv.FormatInt(accountID, 10)
	}
	return key
}

func comboRestStateKey(target ComboTarget) string {
	return comboStatePrefix + ":rest:" + ComboRestKey(target)
}

func comboFailuresStateKey(target ComboTarget) string {
	return comboStatePrefix + ":failures:" + ComboRestKey(target)
}

func (s *ComboService) ComboRestUntil(ctx context.Context, target ComboTarget) (time.Time, bool) {
	store := s.stateStoreOrDefault()
	if store == nil {
		return time.Time{}, false
	}
	raw, ok, err := store.Load(ctx, comboRestStateKey(target))
	if err != nil || !ok {
		return time.Time{}, false
	}
	unix, parseErr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if parseErr != nil || unix <= 0 {
		return time.Time{}, false
	}
	until := time.Unix(unix, 0).UTC()
	if !until.After(s.nowTime()) {
		return time.Time{}, false
	}
	return until, true
}

func (s *ComboService) MarkComboTargetResting(ctx context.Context, target ComboTarget, until time.Time) {
	store := s.stateStoreOrDefault()
	if store == nil || until.IsZero() {
		return
	}
	ttl := until.Sub(s.nowTime()) + time.Minute
	if ttl <= 0 {
		return
	}
	if err := store.Save(ctx, comboRestStateKey(target), strconv.FormatInt(until.Unix(), 10), ttl); err == nil {
		_ = store.Delete(ctx, comboFailuresStateKey(target))
	}
}

func (s *ComboService) RecordComboTargetSuccess(ctx context.Context, target ComboTarget) {
	store := s.stateStoreOrDefault()
	if store == nil {
		return
	}
	_ = store.Delete(ctx, comboFailuresStateKey(target))
}

func (s *ComboService) RecordComboTargetFailure(ctx context.Context, target ComboTarget) int {
	store := s.stateStoreOrDefault()
	if store == nil {
		return 0
	}
	key := comboFailuresStateKey(target)
	count := 0
	if raw, ok, err := store.Load(ctx, key); err == nil && ok {
		if parsed, parseErr := strconv.Atoi(strings.TrimSpace(raw)); parseErr == nil && parsed > 0 {
			count = parsed
		}
	}
	count++
	_, _, restWindow := s.ComboAttemptBudget()
	if err := store.Save(ctx, key, strconv.Itoa(count), restWindow*10+time.Minute); err != nil {
		return count
	}
	return count
}

func (s *ComboService) ApplyComboTargetFailure(ctx context.Context, target ComboTarget) (restUntil time.Time, rested bool) {
	if s == nil {
		return time.Time{}, false
	}
	count := s.RecordComboTargetFailure(ctx, target)
	attempts, _, restWindow := s.ComboAttemptBudget()
	if attempts <= 0 {
		attempts = 3
	}
	if count < attempts {
		return time.Time{}, false
	}
	until := s.nowTime().Add(restWindow)
	s.MarkComboTargetResting(ctx, target, until)
	return until, true
}

type ComboAttemptRecord struct {
	APIType         string
	ComboTargetID   int64
	GroupID         int64
	ModelID         string
	AccountID       int64
	Outcome         string
	Reason          string
	ErrorClass      string
	DurationMs      int
	FirstTokenMs    int
	TargetEffort    string
	EffectiveEffort string
	ComboRevision   int64
}

func (s *ComboService) RecordComboAttempt(ctx context.Context, combo *ComboModel, record ComboAttemptRecord, attemptNumber int) {
	if s == nil || s.repo == nil || combo == nil {
		return
	}
	event := &ComboAttemptEvent{
		ComboID:         combo.ID,
		ComboKey:        combo.ComboKey,
		ComboTargetID:   record.ComboTargetID,
		RequestID:       ComboRequestIDFromContext(ctx),
		APIType:         record.APIType,
		GroupID:         record.GroupID,
		ModelID:         record.ModelID,
		AccountID:       record.AccountID,
		Outcome:         record.Outcome,
		Reason:          record.Reason,
		ErrorClass:      record.ErrorClass,
		AttemptNumber:   attemptNumber,
		DurationMs:      record.DurationMs,
		FirstTokenMs:    record.FirstTokenMs,
		TargetEffort:    record.TargetEffort,
		EffectiveEffort: record.EffectiveEffort,
		ComboRevision:   record.ComboRevision,
	}
	if event.Outcome == "" {
		if event.ErrorClass == "" {
			event.Outcome = "success"
		} else {
			event.Outcome = "failure"
		}
	}
	background, cancel := context.WithTimeout(context.WithoutCancel(ctx), comboAttemptWriteTime)
	defer cancel()
	_ = s.repo.InsertAttemptEvent(background, event)
	s.pruneAttemptEvents(background)
}

type comboAttemptTrackerKey struct{}

type ComboAttemptTracker struct {
	mu       sync.Mutex
	attempts map[int64]int
}

func WithComboAttemptTracker(ctx context.Context) (context.Context, *ComboAttemptTracker) {
	tracker := &ComboAttemptTracker{attempts: make(map[int64]int)}
	return context.WithValue(ctx, comboAttemptTrackerKey{}, tracker), tracker
}

func ComboAttemptTrackerFromContext(ctx context.Context) *ComboAttemptTracker {
	if ctx == nil {
		return nil
	}
	tracker, _ := ctx.Value(comboAttemptTrackerKey{}).(*ComboAttemptTracker)
	return tracker
}

func (t *ComboAttemptTracker) Next(targetID int64) int {
	if t == nil {
		return 1
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.attempts[targetID]++
	return t.attempts[targetID]
}

func (t *ComboAttemptTracker) Count(targetID int64) int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.attempts[targetID]
}

func ComboRequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if requestID, _ := ctx.Value(comboRequestIDKey{}).(string); strings.TrimSpace(requestID) != "" {
		return requestID
	}
	if clientRequestID, _ := ctx.Value(ctxkey.ClientRequestID).(string); strings.TrimSpace(clientRequestID) != "" {
		return clientRequestID
	}
	if requestID, _ := ctx.Value(ctxkey.RequestID).(string); strings.TrimSpace(requestID) != "" {
		return requestID
	}
	return ""
}

type comboRequestIDKey struct{}

func WithComboRequestID(ctx context.Context, requestID string) context.Context {
	if strings.TrimSpace(requestID) == "" {
		return ctx
	}
	return context.WithValue(ctx, comboRequestIDKey{}, requestID)
}

func (s *ComboService) LoadConfigSnapshot(ctx context.Context, comboKey string) (*ComboConfigSnapshot, error) {
	if s == nil || s.repo == nil {
		return nil, ErrComboNotFound
	}
	key := strings.ToLower(strings.TrimSpace(comboKey))
	if key == "" {
		return nil, ErrComboNotFound
	}
	combo, err := s.repo.LookupByKey(ctx, key)
	if err != nil {
		return nil, err
	}
	if combo == nil {
		return nil, ErrComboNotFound
	}
	if ComboTrialFromContext(ctx).Covers(key) {
		combo.Status = ComboStatusActive
	}
	return &ComboConfigSnapshot{Revision: combo.Revision, Combo: combo}, nil
}

type MemoryComboStateStore struct {
	mu    sync.Mutex
	items map[string]memoryComboStateItem
}

type memoryComboStateItem struct {
	value     string
	expiresAt time.Time
}

func NewMemoryComboStateStore() *MemoryComboStateStore {
	return &MemoryComboStateStore{items: make(map[string]memoryComboStateItem)}
}

func (m *MemoryComboStateStore) Load(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.items[key]
	if !ok {
		return "", false, nil
	}
	if !item.expiresAt.IsZero() && !time.Now().Before(item.expiresAt) {
		delete(m.items, key)
		return "", false, nil
	}
	return item.value, true, nil
}

func (m *MemoryComboStateStore) Save(_ context.Context, key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	expiresAt := time.Time{}
	if ttl > 0 {
		expiresAt = time.Now().Add(ttl)
	}
	m.items[key] = memoryComboStateItem{value: value, expiresAt: expiresAt}
	return nil
}

func (m *MemoryComboStateStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, key)
	return nil
}
