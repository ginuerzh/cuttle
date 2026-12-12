package stats

import (
	"context"
	"errors"
	"fmt"
)

// ErrInvalidGroupBy is returned when Breakdown receives a groupBy dimension
// outside the 7 clickable filter dimensions.
var ErrInvalidGroupBy = errors.New("invalid breakdown groupBy")

var breakdownColumns = map[string]string{
	"node":          "node",
	"provider":      "provider",
	"route":         "route",
	"client_model":  "client_model",
	"gateway_key":   "gateway_key",
	"finish_reason": "finish_reason",
	"error_class":   "error_class",
}

// ValidBreakdownGroupBy reports whether groupBy is an allowed breakdown
// dimension (empty defaults to "node").
func ValidBreakdownGroupBy(groupBy string) bool {
	if groupBy == "" {
		return true
	}
	_, ok := breakdownColumns[groupBy]
	return ok
}

// WindowKPI summarizes the filtered request window for the Sessions KPI strip.
type WindowKPI struct {
	Requests        int64    `json:"requests"`
	Errors          int64    `json:"errors"`
	ErrorRate       float64  `json:"errorRate"`
	RetriedRequests int64    `json:"retriedRequests"`
	TotalAttempts   int64    `json:"totalAttempts"`
	Truncated       int64    `json:"truncated"`
	EarlyFinish     int64    `json:"earlyFinish"`
	InputTokens     int64    `json:"inputTokens"`
	OutputTokens    int64    `json:"outputTokens"`
	CachedTokens    int64    `json:"cachedTokens"`
	CacheHitRate    float64  `json:"cacheHitRate"`
	TTFTP50MS       *int64   `json:"ttftP50Ms,omitempty"`
	TTFTP95MS       *int64   `json:"ttftP95Ms,omitempty"`
	TPS             *float64 `json:"tps,omitempty"`
}

// BreakdownItem is one grouped row in BreakdownResult.
type BreakdownItem struct {
	Key             string `json:"key"`
	Label           string `json:"label,omitempty"`
	Requests        int64  `json:"requests"`
	Errors          int64  `json:"errors"`
	RetriedRequests int64  `json:"retriedRequests"`
	Truncated       int64  `json:"truncated"`
	InputTokens     int64  `json:"inputTokens"`
	OutputTokens    int64  `json:"outputTokens"`
	CachedTokens    int64  `json:"cachedTokens"`
	AvgTTFTMS       *int64 `json:"avgTtftMs,omitempty"`
}

// BreakdownOptions configures Store.Breakdown.
type BreakdownOptions struct {
	GroupBy string
	Limit   int
	Compare bool
}

// BreakdownResult is the payload of GET /api/stats/breakdown.
type BreakdownResult struct {
	GroupBy  string          `json:"groupBy"`
	KPI      WindowKPI       `json:"kpi"`
	Previous *WindowKPI      `json:"previous,omitempty"`
	Items    []BreakdownItem `json:"items"`
	Others   *BreakdownItem  `json:"others,omitempty"`
}

// Breakdown computes the filter-aware window KPI (with optional previous-window
// comparison) and Top-N grouped breakdown in a single GROUP BY query.
func (s *Store) Breakdown(ctx context.Context, f Filter, opt BreakdownOptions) (BreakdownResult, error) {
	groupBy := opt.GroupBy
	if groupBy == "" {
		groupBy = "node"
	}
	col, ok := breakdownColumns[groupBy]
	if !ok {
		return BreakdownResult{}, fmt.Errorf("%w: %q", ErrInvalidGroupBy, groupBy)
	}
	limit := opt.Limit
	if limit <= 0 {
		limit = 6
	}
	if limit > 50 {
		limit = 50
	}

	out := BreakdownResult{
		GroupBy: groupBy,
		Items:   []BreakdownItem{},
	}

	kpi, err := s.windowKPI(ctx, f)
	if err != nil {
		return out, err
	}
	out.KPI = kpi

	if opt.Compare && !f.From.IsZero() && !f.To.IsZero() && f.To.After(f.From) {
		span := f.To.Sub(f.From)
		prevFilter := f
		prevFilter.From = f.From.Add(-span)
		prevFilter.To = f.From
		prevKPI, err := s.windowKPI(ctx, prevFilter)
		if err != nil {
			return out, err
		}
		out.Previous = &prevKPI
	}

	where, args := f.where()
	if groupBy == "error_class" || groupBy == "finish_reason" {
		if where == "" {
			where = " WHERE " + col + " != ''"
		} else {
			where += " AND " + col + " != ''"
		}
	}

	q := `SELECT COALESCE(` + col + `, '') AS k,
		COUNT(*) AS reqs,
		COALESCE(SUM(CASE WHEN ` + failedExpr + ` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN retries > 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN truncated != 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(input_tokens), 0),
		COALESCE(SUM(output_tokens), 0),
		COALESCE(SUM(cached_tokens), 0),
		COALESCE(SUM(CASE WHEN stream != 0 AND ttft_ms > 0 THEN ttft_ms ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN stream != 0 AND ttft_ms > 0 THEN 1 ELSE 0 END), 0)
		FROM requests` + where + ` GROUP BY k ORDER BY reqs DESC, k ASC`

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()

	var (
		others       BreakdownItem
		hasOthers    bool
		otherTTFTSum int64
		otherTTFTCnt int64
	)
	for rows.Next() {
		var (
			item    BreakdownItem
			ttftSum int64
			ttftCnt int64
		)
		if err := rows.Scan(
			&item.Key,
			&item.Requests,
			&item.Errors,
			&item.RetriedRequests,
			&item.Truncated,
			&item.InputTokens,
			&item.OutputTokens,
			&item.CachedTokens,
			&ttftSum,
			&ttftCnt,
		); err != nil {
			return out, err
		}
		if len(out.Items) < limit {
			if ttftCnt > 0 {
				avg := ttftSum / ttftCnt
				item.AvgTTFTMS = &avg
			}
			out.Items = append(out.Items, item)
		} else {
			hasOthers = true
			others.Requests += item.Requests
			others.Errors += item.Errors
			others.RetriedRequests += item.RetriedRequests
			others.Truncated += item.Truncated
			others.InputTokens += item.InputTokens
			others.OutputTokens += item.OutputTokens
			others.CachedTokens += item.CachedTokens
			otherTTFTSum += ttftSum
			otherTTFTCnt += ttftCnt
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if hasOthers {
		others.Key = "__others__"
		if otherTTFTCnt > 0 {
			avg := otherTTFTSum / otherTTFTCnt
			others.AvgTTFTMS = &avg
		}
		out.Others = &others
	}
	return out, nil
}

func (s *Store) windowKPI(ctx context.Context, f Filter) (WindowKPI, error) {
	var (
		kpi      WindowKPI
		retries  int64
		tpsOut   int64
		tpsGenMS int64
	)
	where, args := f.where()
	q := `SELECT
		COUNT(*),
		COALESCE(SUM(CASE WHEN ` + failedExpr + ` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN retries > 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(retries), 0),
		COALESCE(SUM(CASE WHEN truncated != 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN ` + earlyFinishExpr + ` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(input_tokens), 0),
		COALESCE(SUM(output_tokens), 0),
		COALESCE(SUM(cached_tokens), 0),
		COALESCE(SUM(CASE WHEN stream != 0 AND output_tokens > 0 AND duration_ms > ttft_ms THEN output_tokens ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN stream != 0 AND output_tokens > 0 AND duration_ms > ttft_ms THEN (duration_ms - ttft_ms) ELSE 0 END), 0)
		FROM requests` + where

	if err := s.db.QueryRowContext(ctx, q, args...).Scan(
		&kpi.Requests,
		&kpi.Errors,
		&kpi.RetriedRequests,
		&retries,
		&kpi.Truncated,
		&kpi.EarlyFinish,
		&kpi.InputTokens,
		&kpi.OutputTokens,
		&kpi.CachedTokens,
		&tpsOut,
		&tpsGenMS,
	); err != nil {
		return kpi, err
	}

	kpi.TotalAttempts = kpi.Requests + retries
	if kpi.Requests > 0 {
		kpi.ErrorRate = float64(kpi.Errors) / float64(kpi.Requests)
	}
	if kpi.InputTokens > 0 {
		rate := float64(kpi.CachedTokens) / float64(kpi.InputTokens)
		if rate > 1 {
			rate = 1
		}
		kpi.CacheHitRate = rate
	}
	if tpsOut > 0 && tpsGenMS > 0 {
		v := float64(tpsOut) / (float64(tpsGenMS) / 1000.0)
		kpi.TPS = &v
	}

	if kpi.Requests == 0 {
		return kpi, nil
	}

	latWhere := where
	if latWhere == "" {
		latWhere = " WHERE stream != 0 AND ttft_ms > 0"
	} else {
		latWhere += " AND stream != 0 AND ttft_ms > 0"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ttft_ms FROM requests`+latWhere+` ORDER BY ttft_ms`, args...)
	if err != nil {
		return kpi, err
	}
	defer rows.Close()

	var samples []int64
	for rows.Next() {
		var ttft int64
		if err := rows.Scan(&ttft); err != nil {
			return kpi, err
		}
		samples = append(samples, ttft)
	}
	if err := rows.Err(); err != nil {
		return kpi, err
	}
	if len(samples) > 0 {
		kpi.TTFTP50MS = percentileInt64(samples, 0.50)
		kpi.TTFTP95MS = percentileInt64(samples, 0.95)
	}
	return kpi, nil
}
