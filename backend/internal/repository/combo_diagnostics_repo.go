package repository

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

const comboEventsWindow = `
WITH events AS (
    SELECT id, group_id, model_id, api_type, account_id, outcome, reason, error_class, attempt_number,
           duration_ms, first_token_ms, target_effort, effective_effort, combo_revision, created_at,
           COALESCE(NULLIF(request_id, ''), 'event-' || id) AS request_id,
           group_id || '|' || LOWER(model_id) AS target
    FROM combo_attempt_events
    WHERE combo_id = $1 AND created_at >= $2 AND ($3 = '' OR api_type = $3)
)`

func (r *comboRepository) AggregateAttempts(ctx context.Context, query service.ComboDiagnosticsQuery) (*service.ComboDiagnostics, error) {
	report := &service.ComboDiagnostics{
		Targets:      make([]service.ComboTargetMetrics, 0),
		Trend:        make([]service.ComboTrendPoint, 0),
		RecentErrors: make([]service.ComboAttemptEvent, 0),
	}
	for _, load := range []func(context.Context, service.ComboDiagnosticsQuery, *service.ComboDiagnostics) error{
		r.loadComboTotals, r.loadComboTargetMetrics, r.loadComboTrend, r.loadComboRecentErrors,
	} {
		if err := load(ctx, query, report); err != nil {
			return nil, err
		}
	}
	return report, nil
}

func (r *comboRepository) loadComboTotals(ctx context.Context, query service.ComboDiagnosticsQuery, report *service.ComboDiagnostics) error {
	return r.db.QueryRowContext(ctx, comboEventsWindow+`, requests AS (
    SELECT request_id,
           BOOL_OR(outcome = 'success') AS succeeded,
           BOOL_OR(error_class = 'canceled') AS canceled,
           COUNT(DISTINCT target) AS targets
    FROM events GROUP BY request_id
)
SELECT COUNT(*),
       COUNT(*) FILTER (WHERE succeeded),
       COUNT(*) FILTER (WHERE canceled AND NOT succeeded),
       COALESCE(SUM(targets - 1), 0)
FROM requests`, query.ComboID, query.Since, query.Endpoint).Scan(
		&report.Totals.Requests, &report.Totals.Succeeded, &report.Totals.Canceled, &report.Totals.Fallbacks,
	)
}

func (r *comboRepository) loadComboTargetMetrics(ctx context.Context, query service.ComboDiagnosticsQuery, report *service.ComboDiagnostics) error {
	rows, err := r.db.QueryContext(ctx, comboEventsWindow+`, routed AS (
    SELECT *,
           FIRST_VALUE(target) OVER (PARTITION BY request_id ORDER BY id) AS first_target,
           LAST_VALUE(target) OVER (
               PARTITION BY request_id ORDER BY id ROWS BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING
           ) AS last_target
    FROM events
), errors AS (
    SELECT target, JSONB_OBJECT_AGG(error_class, total) AS classes
    FROM (
        SELECT target, error_class, COUNT(*) AS total
        FROM events WHERE outcome <> 'success' GROUP BY target, error_class
    ) counted
    GROUP BY target
), last_errors AS (
    SELECT DISTINCT ON (target) target, error_class, created_at
    FROM events WHERE outcome <> 'success' AND error_class <> 'canceled'
    ORDER BY target, id DESC
)
SELECT MIN(routed.group_id), MIN(routed.model_id),
       COUNT(*),
       COUNT(*) FILTER (WHERE outcome = 'success'),
       COUNT(*) FILTER (WHERE routed.error_class = 'canceled'),
       (COUNT(*) FILTER (WHERE outcome = 'success'))::float8
           / NULLIF(COUNT(*) FILTER (WHERE routed.error_class <> 'canceled'), 0),
       PERCENTILE_CONT(0.5) WITHIN GROUP (ORDER BY duration_ms) FILTER (WHERE outcome = 'success'),
       PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY duration_ms) FILTER (WHERE outcome = 'success'),
       PERCENTILE_CONT(0.5) WITHIN GROUP (ORDER BY first_token_ms) FILTER (WHERE outcome = 'success' AND first_token_ms > 0),
       PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY first_token_ms) FILTER (WHERE outcome = 'success' AND first_token_ms > 0),
       COUNT(DISTINCT request_id) FILTER (WHERE routed.target <> first_target),
       COUNT(DISTINCT request_id) FILTER (WHERE routed.target <> last_target),
       COALESCE(errors.classes, '{}'::jsonb),
       last_errors.error_class, last_errors.created_at
FROM routed
LEFT JOIN errors ON errors.target = routed.target
LEFT JOIN last_errors ON last_errors.target = routed.target
GROUP BY routed.target, errors.classes, last_errors.error_class, last_errors.created_at
ORDER BY COUNT(*) DESC, routed.target`, query.ComboID, query.Since, query.Endpoint)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var metrics service.ComboTargetMetrics
		var classes []byte
		var lastClass sql.NullString
		var lastAt sql.NullTime
		if err := rows.Scan(
			&metrics.GroupID, &metrics.ModelID, &metrics.Attempts, &metrics.Successes, &metrics.Canceled, &metrics.SuccessRate,
			&metrics.LatencyP50Ms, &metrics.LatencyP95Ms, &metrics.FirstTokenP50, &metrics.FirstTokenP95,
			&metrics.FallbackIn, &metrics.FallbackOut, &classes, &lastClass, &lastAt,
		); err != nil {
			return err
		}
		if err := json.Unmarshal(classes, &metrics.Errors); err != nil {
			return err
		}
		metrics.LastErrorClass = lastClass.String
		if lastAt.Valid {
			metrics.LastErrorAt = &lastAt.Time
		}
		report.Targets = append(report.Targets, metrics)
	}
	return rows.Err()
}

func (r *comboRepository) loadComboTrend(ctx context.Context, query service.ComboDiagnosticsQuery, report *service.ComboDiagnostics) error {
	rows, err := r.db.QueryContext(ctx, comboEventsWindow+`, requests AS (
    SELECT request_id, MIN(created_at) AS started_at,
           BOOL_OR(outcome = 'success' OR error_class = 'canceled') AS settled
    FROM events GROUP BY request_id
), buckets AS (
    SELECT GENERATE_SERIES($2::timestamptz, NOW(), MAKE_INTERVAL(secs => $4)) AS at
)
SELECT buckets.at, COUNT(requests.request_id), COUNT(requests.request_id) FILTER (WHERE NOT settled)
FROM buckets
LEFT JOIN requests ON requests.started_at >= buckets.at AND requests.started_at < buckets.at + MAKE_INTERVAL(secs => $4)
GROUP BY buckets.at ORDER BY buckets.at`, query.ComboID, query.Since, query.Endpoint, query.Bucket.Seconds())
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var point service.ComboTrendPoint
		if err := rows.Scan(&point.At, &point.Requests, &point.Failed); err != nil {
			return err
		}
		report.Trend = append(report.Trend, point)
	}
	return rows.Err()
}

func (r *comboRepository) loadComboRecentErrors(ctx context.Context, query service.ComboDiagnosticsQuery, report *service.ComboDiagnostics) error {
	rows, err := r.db.QueryContext(ctx, comboEventsWindow+`
SELECT id, request_id, api_type, group_id, model_id, account_id, outcome, reason, error_class,
       attempt_number, duration_ms, first_token_ms, target_effort, effective_effort, combo_revision, created_at
FROM events
WHERE outcome <> 'success' AND error_class <> 'canceled'
ORDER BY id DESC
LIMIT 20`, query.ComboID, query.Since, query.Endpoint)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		event := service.ComboAttemptEvent{ComboID: query.ComboID}
		if err := rows.Scan(
			&event.ID, &event.RequestID, &event.APIType, &event.GroupID, &event.ModelID, &event.AccountID, &event.Outcome,
			&event.Reason, &event.ErrorClass, &event.AttemptNumber, &event.DurationMs, &event.FirstTokenMs,
			&event.TargetEffort, &event.EffectiveEffort, &event.ComboRevision, &event.CreatedAt,
		); err != nil {
			return err
		}
		report.RecentErrors = append(report.RecentErrors, event)
	}
	return rows.Err()
}
