package service

import (
	"context"
	"time"
)

const (
	comboEventRetention        = 30 * 24 * time.Hour
	comboEventCleanupInterval  = time.Hour
	comboEventCleanupTimeout   = 30 * time.Second
	comboDiagnosticsBuckets    = 24
	comboAdviceMinAttempts     = 20
	comboAdviceSuccessGap      = 0.10
	comboAdviceSuccessSlack    = 0.02
	comboAdviceLatencyMultiple = 2

	ComboAdviceErrors  = "errors"
	ComboAdviceLatency = "latency"
)

var comboDiagnosticsPeriods = map[string]time.Duration{
	"1h":  time.Hour,
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
}

type ComboDiagnosticsQuery struct {
	ComboID  int64
	Endpoint string
	Since    time.Time
	Bucket   time.Duration
}

type ComboTargetMetrics struct {
	GroupID          int64            `json:"group_id"`
	ModelID          string           `json:"model_id"`
	Position         int              `json:"position"`
	ExcludedAccounts int              `json:"excluded_accounts"`
	Attempts         int64            `json:"attempts"`
	Successes        int64            `json:"successes"`
	Canceled         int64            `json:"canceled"`
	SuccessRate      *float64         `json:"success_rate"`
	LatencyP50Ms     *float64         `json:"latency_p50_ms"`
	LatencyP95Ms     *float64         `json:"latency_p95_ms"`
	FirstTokenP50    *float64         `json:"first_token_p50_ms"`
	FirstTokenP95    *float64         `json:"first_token_p95_ms"`
	FallbackIn       int64            `json:"fallback_in"`
	FallbackOut      int64            `json:"fallback_out"`
	Errors           map[string]int64 `json:"errors"`
	LastErrorClass   string           `json:"last_error_class,omitempty"`
	LastErrorAt      *time.Time       `json:"last_error_at,omitempty"`
	Advice           string           `json:"advice,omitempty"`
}

type ComboTrendPoint struct {
	At       time.Time `json:"at"`
	Requests int64     `json:"requests"`
	Failed   int64     `json:"failed"`
}

type ComboDiagnosticsTotals struct {
	Requests  int64 `json:"requests"`
	Succeeded int64 `json:"succeeded"`
	Canceled  int64 `json:"canceled"`
	Fallbacks int64 `json:"fallbacks"`
}

type ComboDiagnostics struct {
	Period       string                 `json:"period"`
	Endpoint     string                 `json:"endpoint"`
	Since        time.Time              `json:"since"`
	Totals       ComboDiagnosticsTotals `json:"totals"`
	Targets      []ComboTargetMetrics   `json:"targets"`
	Trend        []ComboTrendPoint      `json:"trend"`
	RecentErrors []ComboAttemptEvent    `json:"recent_errors"`
}

func (s *ComboService) Diagnostics(ctx context.Context, comboID int64, period, endpoint string) (*ComboDiagnostics, error) {
	window, ok := comboDiagnosticsPeriods[period]
	if !ok {
		period, window = "24h", comboDiagnosticsPeriods["24h"]
	}
	combo, err := s.Get(ctx, comboID)
	if err != nil {
		return nil, err
	}
	bucket := window / comboDiagnosticsBuckets
	since := s.now().UTC().Add(-window).Truncate(bucket)
	report, err := s.repo.AggregateAttempts(ctx, ComboDiagnosticsQuery{
		ComboID: comboID, Endpoint: endpoint, Since: since, Bucket: bucket,
	})
	if err != nil {
		return nil, err
	}
	report.Period, report.Endpoint, report.Since = period, endpoint, since
	report.Targets = arrangeComboMetrics(combo.Targets, report.Targets)
	return report, nil
}

func arrangeComboMetrics(targets []ComboTarget, measured []ComboTargetMetrics) []ComboTargetMetrics {
	byKey := make(map[ComboTargetKey]ComboTargetMetrics, len(measured))
	for _, metrics := range measured {
		byKey[ComboKeyForTarget(ComboTarget{GroupID: metrics.GroupID, ModelID: metrics.ModelID})] = metrics
	}
	current := make([]ComboTargetMetrics, 0, len(targets))
	for index, target := range targets {
		key := ComboKeyForTarget(target)
		metrics := byKey[key]
		delete(byKey, key)
		metrics.GroupID, metrics.ModelID, metrics.Position = target.GroupID, target.ModelID, index+1
		metrics.ExcludedAccounts = len(target.ExcludedAccountIDs)
		current = append(current, metrics)
	}
	for index := range current {
		current[index].Advice = comboPriorityAdvice(current[index], current[index+1:])
	}
	for _, metrics := range measured {
		if _, removed := byKey[ComboKeyForTarget(ComboTarget{GroupID: metrics.GroupID, ModelID: metrics.ModelID})]; removed {
			current = append(current, metrics)
		}
	}
	for index := range current {
		if current[index].Errors == nil {
			current[index].Errors = map[string]int64{}
		}
	}
	return current
}

func comboPriorityAdvice(metrics ComboTargetMetrics, lower []ComboTargetMetrics) string {
	if !metrics.hasEnoughAttempts() {
		return ""
	}
	advice := ""
	for _, other := range lower {
		if !other.hasEnoughAttempts() {
			continue
		}
		if *other.SuccessRate-*metrics.SuccessRate >= comboAdviceSuccessGap {
			return ComboAdviceErrors
		}
		if metrics.LatencyP50Ms != nil && other.LatencyP50Ms != nil &&
			*other.SuccessRate >= *metrics.SuccessRate-comboAdviceSuccessSlack &&
			*metrics.LatencyP50Ms > comboAdviceLatencyMultiple**other.LatencyP50Ms {
			advice = ComboAdviceLatency
		}
	}
	return advice
}

func (m ComboTargetMetrics) hasEnoughAttempts() bool {
	return m.SuccessRate != nil && m.Attempts-m.Canceled >= comboAdviceMinAttempts
}

func (s *ComboService) pruneAttemptEvents(ctx context.Context) {
	now := s.now()
	last := s.lastPrune.Load()
	if now.UnixNano()-last < int64(comboEventCleanupInterval) || !s.lastPrune.CompareAndSwap(last, now.UnixNano()) {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), comboEventCleanupTimeout)
	go func() {
		defer cancel()
		_ = s.repo.DeleteAttemptEventsBefore(cleanup, now.Add(-comboEventRetention))
	}()
}
