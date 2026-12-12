package stats

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestSeriesBucketsRequestsAndErrors(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)

	rows := []Request{
		{ID: "a", SID: "a", TS: base.Add(10 * time.Second), Provider: "p1", Status: 200},
		{ID: "b", SID: "b", TS: base.Add(50 * time.Second), Provider: "p1", Status: 429, Error: "slow down"},
		{ID: "c", SID: "c", TS: base.Add(2*time.Minute + 5*time.Second), Provider: "p1", Status: 200},
		{ID: "d", SID: "d", TS: base.Add(5*time.Minute + time.Second), Provider: "p2", Status: 502, Error: "bad gateway"},
	}
	for _, r := range rows {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.Series(ctx, Filter{From: base, To: base.Add(6 * time.Minute), Provider: "p1"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Points) != 2 {
		t.Fatalf("points = %+v, want the two non-empty p1 buckets", got.Points)
	}
	if !got.Points[0].Bucket.Equal(base) || got.Points[0].Requests != 2 || got.Points[0].Errors != 1 {
		t.Fatalf("first point = %+v, want base bucket 2 requests / 1 error", got.Points[0])
	}
	if !got.Points[1].Bucket.Equal(base.Add(2*time.Minute)) || got.Points[1].Requests != 1 || got.Points[1].Errors != 0 {
		t.Fatalf("second point = %+v, want the +2m bucket with one healthy request", got.Points[1])
	}

	failed, err := s.Series(ctx, Filter{From: base, To: base.Add(6 * time.Minute), OnlyErrors: true}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed.Points) != 2 {
		t.Fatalf("failed points = %+v, want the two failed buckets", failed.Points)
	}
	if failed.Points[0].Requests != 1 || failed.Points[0].Errors != 1 {
		t.Fatalf("failed[0] = %+v, want one failed request", failed.Points[0])
	}
	if !failed.Points[1].Bucket.Equal(base.Add(5 * time.Minute)) {
		t.Fatalf("failed[1] = %+v, want the +5m bucket", failed.Points[1])
	}

	// A window that does not start on a bucket boundary keeps its first partial
	// bucket: bars are drawn at from+i*width, so an epoch-aligned bucket would
	// fall before from and be dropped.
	offsetBase := base.Add(23 * time.Second)
	offsetRows := []Request{
		{ID: "e", SID: "e", TS: offsetBase.Add(10 * time.Second), Provider: "p3", Status: 200},
		{ID: "f", SID: "f", TS: offsetBase.Add(70 * time.Second), Provider: "p3", Status: 429, Error: "slow"},
	}
	for _, r := range offsetRows {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	unaligned, err := s.Series(ctx, Filter{From: offsetBase, To: offsetBase.Add(3 * time.Minute), Provider: "p3"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(unaligned.Points) != 2 {
		t.Fatalf("unaligned points = %+v, want the two buckets inside the window", unaligned.Points)
	}
	if !unaligned.Points[0].Bucket.Equal(offsetBase) {
		t.Fatalf("first unaligned bucket = %s, want the window start %s", unaligned.Points[0].Bucket, offsetBase)
	}
	if !unaligned.Points[1].Bucket.Equal(offsetBase.Add(time.Minute)) {
		t.Fatalf("second unaligned bucket = %s", unaligned.Points[1].Bucket)
	}
	if got := unaligned.Points[0].Requests + unaligned.Points[1].Requests; got != 2 {
		t.Fatalf("unaligned total = %d, want both rows counted", got)
	}

	empty, err := s.Series(ctx, Filter{From: base.Add(10 * time.Minute), To: base.Add(11 * time.Minute)}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Points == nil || len(empty.Points) != 0 {
		t.Fatalf("empty series = %+v, want a non-nil empty slice", empty.Points)
	}
}

func TestSeriesExtendedScalars(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)

	rows := []Request{
		// Bucket 0: streaming healthy + retry + truncated + two early-finish subagents (0 and 80 output tokens)
		{ID: "r1", SID: "r1", TS: base.Add(5 * time.Second), Status: 200, Stream: true, Retries: 2, InputTokens: 1000, CachedTokens: 600, OutputTokens: 200, TTFTMS: 500, DurationMS: 2500},
		{ID: "r2", SID: "r2", TS: base.Add(20 * time.Second), Status: 200, Stream: true, Truncated: true, FinishReason: "length", InputTokens: 500, CachedTokens: 100, OutputTokens: 100, TTFTMS: 200, DurationMS: 1200},
		{ID: "r3", SID: "r3", TS: base.Add(30 * time.Second), Status: 200, Subagent: true, FinishReason: "stop", OutputTokens: 0},
		{ID: "r4", SID: "r4", TS: base.Add(40 * time.Second), Status: 200, Subagent: true, FinishReason: "stop", OutputTokens: 80},
		// Non-early-finish subagent (> 200 output tokens)
		{ID: "r5", SID: "r5", TS: base.Add(50 * time.Second), Status: 200, Subagent: true, FinishReason: "stop", OutputTokens: 250},
		// Bucket 1: non-streaming error row
		{ID: "r6", SID: "r6", TS: base.Add(time.Minute + 10*time.Second), Status: 502, Error: "upstream failed", InputTokens: 300},
	}
	for _, r := range rows {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.SeriesWithOptions(ctx, Filter{From: base, To: base.Add(2 * time.Minute)}, time.Minute, SeriesOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Points) != 2 {
		t.Fatalf("points = %+v, want 2 buckets", got.Points)
	}

	b0 := got.Points[0]
	if b0.Requests != 5 || b0.Errors != 0 || b0.RetriedRequests != 1 || b0.Truncated != 1 || b0.EarlyFinish != 2 {
		t.Fatalf("bucket 0 counts = %+v, want req=5 err=0 retried=1 trunc=1 early=2", b0)
	}
	if b0.InputTokens != 1500 || b0.OutputTokens != 630 || b0.CachedTokens != 700 {
		t.Fatalf("bucket 0 tokens = %+v, want in=1500 out=630 cached=700", b0)
	}
	// Streaming gen: r1 (200 tok / 2000ms) + r2 (100 tok / 1000ms) = 300 tok / 3.0s = 100.0 tok/s
	if b0.TPS == nil || math.Abs(*b0.TPS-100.0) > 1e-6 {
		t.Fatalf("bucket 0 TPS = %v, want 100.0", b0.TPS)
	}
	if b0.TTFTP50MS != nil || b0.TTFTP95MS != nil {
		t.Fatalf("bucket 0 TTFT quantiles should be nil when IncludeLatency is false: %+v", b0)
	}

	b1 := got.Points[1]
	if b1.Requests != 1 || b1.Errors != 1 || b1.TPS != nil {
		t.Fatalf("bucket 1 = %+v, want req=1 err=1 tps=nil", b1)
	}

	// EarlyFinish parity check with Query(Filter{EarlyFinish: true})
	earlyRows, err := s.Query(ctx, Filter{From: base, To: base.Add(2 * time.Minute), EarlyFinish: true})
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(earlyRows)) != b0.EarlyFinish {
		t.Fatalf("earlyRows = %d, series EarlyFinish = %d, want exact parity", len(earlyRows), b0.EarlyFinish)
	}
}

func TestSeriesLatencyQuantiles(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 11, 13, 0, 0, 0, time.UTC)

	// Bucket 0: 10 streaming rows with TTFT 100..1000ms
	for i := 1; i <= 10; i++ {
		if err := s.Insert(ctx, Request{
			ID:         "lat-" + string(rune('a'+i)),
			TS:         base.Add(time.Duration(i) * time.Second),
			Status:     200,
			Stream:     true,
			TTFTMS:     int64(i * 100),
			DurationMS: int64(i*100 + 500),
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Bucket 1: non-streaming row only
	if err := s.Insert(ctx, Request{
		ID:         "nonstream",
		TS:         base.Add(time.Minute + 5*time.Second),
		Status:     200,
		Stream:     false,
		TTFTMS:     0,
		DurationMS: 400,
	}); err != nil {
		t.Fatal(err)
	}

	got, err := s.SeriesWithOptions(ctx, Filter{From: base, To: base.Add(2 * time.Minute)}, time.Minute, SeriesOptions{IncludeLatency: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Points) != 2 {
		t.Fatalf("points = %+v, want 2 buckets", got.Points)
	}
	if got.Points[0].TTFTP50MS == nil || *got.Points[0].TTFTP50MS != 500 {
		t.Fatalf("bucket 0 TTFTP50MS = %v, want 500", got.Points[0].TTFTP50MS)
	}
	if got.Points[0].TTFTP95MS == nil || *got.Points[0].TTFTP95MS != 1000 {
		t.Fatalf("bucket 0 TTFTP95MS = %v, want 1000", got.Points[0].TTFTP95MS)
	}
	if got.Points[1].TTFTP50MS != nil || got.Points[1].TTFTP95MS != nil {
		t.Fatalf("bucket 1 TTFT quantiles should be nil for non-streaming bucket: %+v", got.Points[1])
	}
}
