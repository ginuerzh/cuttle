package stats

import (
	"context"
	"math"
	"time"
)

// SeriesPoint is one bucket of the session time series. Bucket is the start of
// the bucket in UTC.
type SeriesPoint struct {
	Bucket          time.Time `json:"bucket"`
	Requests        int64     `json:"requests"`
	Errors          int64     `json:"errors"`
	RetriedRequests int64     `json:"retriedRequests,omitempty"`
	Truncated       int64     `json:"truncated,omitempty"`
	EarlyFinish     int64     `json:"earlyFinish,omitempty"`
	InputTokens     int64     `json:"inputTokens,omitempty"`
	OutputTokens    int64     `json:"outputTokens,omitempty"`
	CachedTokens    int64     `json:"cachedTokens,omitempty"`
	TTFTP50MS       *int64    `json:"ttftP50Ms,omitempty"`
	TTFTP95MS       *int64    `json:"ttftP95Ms,omitempty"`
	TPS             *float64  `json:"tps,omitempty"`
}

// SeriesOptions configures optional heavy aggregations for SeriesWithOptions.
type SeriesOptions struct {
	IncludeLatency bool
}

// Series is the payload of GET /api/stats/series. Only non-empty buckets are
// present, in ascending order: the caller pads the gaps so a quiet window is
// visibly zero instead of absent.
type Series struct {
	Points []SeriesPoint `json:"points"`
}

// Series aggregates the filtered request rows into fixed-width buckets. It
// reuses the list endpoint's filter (window, provider, route, node, key, client
// model, error class, only-errors, captured) so a chart and its list can never
// disagree.
func (s *Store) Series(ctx context.Context, f Filter, bucket time.Duration) (Series, error) {
	return s.SeriesWithOptions(ctx, f, bucket, SeriesOptions{})
}

// SeriesWithOptions aggregates the filtered request rows into fixed-width
// buckets, optionally computing per-bucket streaming TTFT P50/P95 quantiles.
func (s *Store) SeriesWithOptions(ctx context.Context, f Filter, bucket time.Duration, opt SeriesOptions) (Series, error) {
	out := Series{Points: []SeriesPoint{}}

	width := bucket.Milliseconds()
	if width <= 0 {
		width = time.Hour.Milliseconds()
	}
	// Buckets are relative to the window start, not the epoch: the console draws
	// its bars at from+i*width, and an epoch-aligned bucket would start before
	// from and be dropped (losing the window's first partial bucket).
	offset := f.From.UnixMilli()
	if f.From.IsZero() {
		offset = 0
	}
	where, args := f.where()
	q := `SELECT ((ts - ?) / ?) * ? + ? AS b,
		COUNT(*),
		COALESCE(SUM(CASE WHEN ` + failedExpr + ` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN retries > 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN truncated != 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN ` + earlyFinishExpr + ` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(input_tokens), 0),
		COALESCE(SUM(output_tokens), 0),
		COALESCE(SUM(cached_tokens), 0),
		COALESCE(SUM(CASE WHEN stream != 0 AND output_tokens > 0 AND duration_ms > ttft_ms THEN output_tokens ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN stream != 0 AND output_tokens > 0 AND duration_ms > ttft_ms THEN (duration_ms - ttft_ms) ELSE 0 END), 0)
		FROM requests` + where + ` GROUP BY b ORDER BY b`
	queryArgs := append([]any{offset, width, width, offset}, args...)

	rows, err := s.db.QueryContext(ctx, q, queryArgs...)
	if err != nil {
		return out, err
	}
	defer rows.Close()

	bucketIdx := make(map[int64]int)
	for rows.Next() {
		var (
			ms       int64
			point    SeriesPoint
			tpsOut   int64
			tpsGenMS int64
		)
		if err := rows.Scan(
			&ms,
			&point.Requests,
			&point.Errors,
			&point.RetriedRequests,
			&point.Truncated,
			&point.EarlyFinish,
			&point.InputTokens,
			&point.OutputTokens,
			&point.CachedTokens,
			&tpsOut,
			&tpsGenMS,
		); err != nil {
			return out, err
		}
		point.Bucket = time.UnixMilli(ms).UTC()
		if tpsOut > 0 && tpsGenMS > 0 {
			v := float64(tpsOut) / (float64(tpsGenMS) / 1000.0)
			point.TPS = &v
		}
		bucketIdx[ms] = len(out.Points)
		out.Points = append(out.Points, point)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	if !opt.IncludeLatency || len(out.Points) == 0 {
		return out, nil
	}

	latWhere := where
	if latWhere == "" {
		latWhere = " WHERE stream != 0 AND ttft_ms > 0"
	} else {
		latWhere += " AND stream != 0 AND ttft_ms > 0"
	}
	latQ := `SELECT ((ts - ?) / ?) * ? + ? AS b, ttft_ms
		FROM requests` + latWhere + ` ORDER BY b, ttft_ms`
	latRows, err := s.db.QueryContext(ctx, latQ, queryArgs...)
	if err != nil {
		return out, err
	}
	defer latRows.Close()

	var (
		curBucket int64
		hasCur    bool
		samples   []int64
	)
	flush := func() {
		if !hasCur || len(samples) == 0 {
			return
		}
		if idx, ok := bucketIdx[curBucket]; ok {
			out.Points[idx].TTFTP50MS = percentileInt64(samples, 0.50)
			out.Points[idx].TTFTP95MS = percentileInt64(samples, 0.95)
		}
	}
	for latRows.Next() {
		var b, ttft int64
		if err := latRows.Scan(&b, &ttft); err != nil {
			return out, err
		}
		if !hasCur || b != curBucket {
			flush()
			curBucket = b
			hasCur = true
			samples = samples[:0]
		}
		samples = append(samples, ttft)
	}
	if err := latRows.Err(); err != nil {
		return out, err
	}
	flush()

	return out, nil
}

// percentileInt64 computes the nearest-rank percentile on a non-empty sorted
// slice of millisecond samples.
func percentileInt64(sorted []int64, p float64) *int64 {
	n := len(sorted)
	if n == 0 {
		return nil
	}
	idx := int(math.Ceil(p*float64(n))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	v := sorted[idx]
	return &v
}
