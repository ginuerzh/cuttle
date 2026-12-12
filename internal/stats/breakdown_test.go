package stats

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"
)

func TestBreakdownGroupsAndOthers(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 11, 14, 0, 0, 0, time.UTC)

	// Insert 8 nodes with distinct counts and streaming TTFTs.
	for n := 1; n <= 8; n++ {
		nodeID := fmt.Sprintf("n%d", n)
		count := 9 - n // n1 has 8 reqs, n2 has 7, ..., n8 has 1
		for i := 0; i < count; i++ {
			req := Request{
				ID:           fmt.Sprintf("%s-%d", nodeID, i),
				TS:           base.Add(time.Duration(n*10+i) * time.Second),
				Node:         nodeID,
				Provider:     "p1",
				Status:       200,
				Stream:       true,
				TTFTMS:       int64(n * 100),
				DurationMS:   int64(n*100 + 1000),
				InputTokens:  1000,
				CachedTokens: 500,
				OutputTokens: 100,
			}
			if n == 1 && i == 0 {
				req.Retries = 2
			}
			if n == 2 && i == 0 {
				req.Status = 502
				req.Error = "bad gateway"
				req.ErrorClass = "upstream_5xx"
			}
			if n == 3 && i == 0 {
				req.Subagent = true
				req.FinishReason = "stop"
				req.OutputTokens = 60
			}
			if err := s.Insert(ctx, req); err != nil {
				t.Fatal(err)
			}
		}
	}

	got, err := s.Breakdown(ctx, Filter{From: base, To: base.Add(time.Hour)}, BreakdownOptions{
		GroupBy: "node",
		Limit:   3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.GroupBy != "node" {
		t.Fatalf("groupBy = %q, want node", got.GroupBy)
	}
	// Total requests: 8+7+6+5+4+3+2+1 = 36
	if got.KPI.Requests != 36 || got.KPI.Errors != 1 || got.KPI.TotalAttempts != 38 {
		t.Fatalf("KPI = %+v, want req=36 err=1 attempts=38", got.KPI)
	}
	if got.KPI.EarlyFinish != 1 {
		t.Fatalf("KPI.EarlyFinish = %d, want 1", got.KPI.EarlyFinish)
	}
	if math.Abs(got.KPI.CacheHitRate-0.5) > 1e-6 {
		t.Fatalf("KPI.CacheHitRate = %v, want 0.5", got.KPI.CacheHitRate)
	}
	if got.KPI.TTFTP50MS == nil || got.KPI.TTFTP95MS == nil || got.KPI.TPS == nil {
		t.Fatalf("KPI latency/TPS should be populated: %+v", got.KPI)
	}

	if len(got.Items) != 3 {
		t.Fatalf("items len = %d, want 3", len(got.Items))
	}
	if got.Items[0].Key != "n1" || got.Items[0].Requests != 8 || got.Items[0].AvgTTFTMS == nil || *got.Items[0].AvgTTFTMS != 100 {
		t.Fatalf("item[0] = %+v, want n1 req=8 avgTtft=100", got.Items[0])
	}
	if got.Items[1].Key != "n2" || got.Items[1].Requests != 7 || got.Items[1].Errors != 1 {
		t.Fatalf("item[1] = %+v, want n2 req=7 err=1", got.Items[1])
	}

	// Remaining 5 nodes: n4(5*400) + n5(4*500) + n6(3*600) + n7(2*700) + n8(1*800) = 15 reqs, sum=8000, avg=533
	if got.Others == nil || got.Others.Requests != 15 {
		t.Fatalf("others = %+v, want 15 requests", got.Others)
	}
	if got.Others.AvgTTFTMS == nil || *got.Others.AvgTTFTMS != 8000/15 {
		t.Fatalf("others.AvgTTFTMS = %v, want %d", got.Others.AvgTTFTMS, 8000/15)
	}
}

func TestBreakdownComparePreviousWindow(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 11, 15, 0, 0, 0, time.UTC)

	// Previous window [14:00, 15:00): 2 requests, 1 error
	for _, r := range []Request{
		{ID: "p1", TS: base.Add(-30 * time.Minute), Provider: "provA", Status: 200},
		{ID: "p2", TS: base.Add(-10 * time.Minute), Provider: "provA", Status: 500, Error: "boom"},
		// Different provider in previous window should be excluded by filter
		{ID: "p3", TS: base.Add(-5 * time.Minute), Provider: "provB", Status: 200},
		// Current window [15:00, 16:00): 1 request, 0 errors
		{ID: "c1", TS: base.Add(15 * time.Minute), Provider: "provA", Status: 200},
	} {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.Breakdown(ctx, Filter{From: base, To: base.Add(time.Hour), Provider: "provA"}, BreakdownOptions{
		GroupBy: "provider",
		Compare: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.KPI.Requests != 1 || got.KPI.Errors != 0 {
		t.Fatalf("current KPI = %+v, want 1 req / 0 err", got.KPI)
	}
	if got.Previous == nil || got.Previous.Requests != 2 || got.Previous.Errors != 1 {
		t.Fatalf("previous KPI = %+v, want 2 req / 1 err", got.Previous)
	}
}

func TestBreakdownRejectsUnknownGroupBy(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	for _, bad := range []string{"error_stage", "model", "bogus"} {
		_, err := s.Breakdown(ctx, Filter{}, BreakdownOptions{GroupBy: bad})
		if !errors.Is(err, ErrInvalidGroupBy) {
			t.Fatalf("groupBy=%q err = %v, want ErrInvalidGroupBy", bad, err)
		}
	}
}

func TestBreakdownClampsCacheHitRate(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 11, 16, 0, 0, 0, time.UTC)

	if err := s.Insert(ctx, Request{
		ID:           "dirty-cache",
		TS:           base.Add(time.Minute),
		Node:         "n1",
		Status:       200,
		InputTokens:  100,
		CachedTokens: 150,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Breakdown(ctx, Filter{From: base, To: base.Add(time.Hour)}, BreakdownOptions{GroupBy: "node"})
	if err != nil {
		t.Fatal(err)
	}
	if got.KPI.CacheHitRate != 1.0 {
		t.Fatalf("CacheHitRate = %v, want 1.0", got.KPI.CacheHitRate)
	}
}
