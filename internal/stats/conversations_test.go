package stats

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestConversationsListAndUngrouped(t *testing.T) {
	st, _ := openStoreAt(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

	// Conversation A: 2 main turns (with compaction) + 1 subagent turn, 2 nodes.
	rows := []Request{
		{
			ID: "a1", SID: "a1", TS: base, Provider: "p1", Node: "n1",
			ClientModel: "claude-sonnet", UserAgent: "claude-cli/1.0",
			ConversationID: "conv-a", ConversationTitle: "Refactor SQLite queries",
			Status: 200, InputTokens: 50000, OutputTokens: 1000, CachedTokens: 25000,
		},
		{
			ID: "a2", SID: "a2", TS: base.Add(time.Minute), Provider: "p1", Node: "n1",
			ClientModel: "claude-sonnet", UserAgent: "claude-cli/1.0",
			ConversationID: "conv-a", AgentID: "ag1", Subagent: true,
			Status: 200, InputTokens: 5000, OutputTokens: 200, CachedTokens: 0,
		},
		{
			ID: "a3", SID: "a3", TS: base.Add(2 * time.Minute), Provider: "p1", Node: "n2",
			ClientModel: "claude-sonnet", UserAgent: "claude-cli/1.0",
			ConversationID: "conv-a",
			Status:         500, Error: "upstream failed", Retries: 2, Truncated: true,
			InputTokens: 20000, OutputTokens: 500, CachedTokens: 10000,
		},
		// Conversation B: 1 turn, higher total input tokens.
		{
			ID: "b1", SID: "b1", TS: base.Add(3 * time.Minute), Provider: "p1", Node: "n1",
			ClientModel:    "gpt-5",
			ConversationID: "conv-b", ConversationTitle: "Big context run",
			Status: 200, InputTokens: 120000, OutputTokens: 1000, CachedTokens: 60000,
		},
		// Ungrouped requests (empty conversation_id).
		{
			ID: "u1", SID: "u1", TS: base.Add(4 * time.Minute), Provider: "p1", Node: "n1",
			Status: 200, InputTokens: 1000,
		},
		{
			ID: "u2", SID: "u2", TS: base.Add(5 * time.Minute), Provider: "p1", Node: "n1",
			Status: 200, InputTokens: 1000,
		},
	}
	for _, r := range rows {
		if err := st.Insert(ctx, r); err != nil {
			t.Fatalf("Insert %s: %v", r.ID, err)
		}
	}

	res, err := st.Conversations(ctx, Filter{From: base.Add(-time.Minute), To: base.Add(10 * time.Minute)}, ConversationListOptions{
		Sort: "last_ts",
	})
	if err != nil {
		t.Fatalf("Conversations: %v", err)
	}
	if res.UngroupedCount != 2 {
		t.Fatalf("UngroupedCount = %d, want 2", res.UngroupedCount)
	}
	if len(res.Conversations) != 2 {
		t.Fatalf("len(Conversations) = %d, want 2", len(res.Conversations))
	}
	if res.Conversations[0].ConversationID != "conv-b" {
		t.Fatalf("first by last_ts = %q, want conv-b", res.Conversations[0].ConversationID)
	}
	convA := res.Conversations[1]
	if convA.Title != "Refactor SQLite queries" || convA.MainTurns != 2 || convA.SubagentTurns != 1 || convA.DistinctNodes != 2 || convA.Errors != 1 || convA.Retries != 2 || convA.Truncated != 1 || convA.Compactions != 1 {
		t.Fatalf("unexpected convA summary: %+v", convA)
	}
	if convA.CacheHitRate <= 0.4 || convA.CacheHitRate >= 0.5 {
		t.Fatalf("convA.CacheHitRate = %v, want ~0.466", convA.CacheHitRate)
	}

	// Sort by turns puts conv-a first.
	byTurns, err := st.Conversations(ctx, Filter{From: base.Add(-time.Minute), To: base.Add(10 * time.Minute)}, ConversationListOptions{
		Sort: "turns",
	})
	if err != nil {
		t.Fatalf("Conversations by turns: %v", err)
	}
	if byTurns.Conversations[0].ConversationID != "conv-a" {
		t.Fatalf("first by turns = %q, want conv-a", byTurns.Conversations[0].ConversationID)
	}
}

func TestConversationDetailFullRetentionAndCompaction(t *testing.T) {
	st, _ := openStoreAt(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

	// 4 turns spanning 40 minutes:
	// T1 (0m): main 40k
	// T2 (10m): subagent 4k (must NOT trigger compactionDrop)
	// T3 (30m): main 60k
	// T4 (40m): main 25k (<= 60k * 0.6 => compactionDrop = true)
	turns := []Request{
		{ID: "t1", SID: "t1", TS: base, Provider: "p1", Node: "n1", ConversationID: "conv-long", ConversationTitle: "Long session", Status: 200, InputTokens: 40000},
		{ID: "t2", SID: "t2", TS: base.Add(10 * time.Minute), Provider: "p1", Node: "n1", ConversationID: "conv-long", AgentID: "ag1", Subagent: true, Status: 200, InputTokens: 4000},
		{ID: "t3", SID: "t3", TS: base.Add(30 * time.Minute), Provider: "p1", Node: "n1", ConversationID: "conv-long", Status: 200, InputTokens: 60000},
		{ID: "t4", SID: "t4", TS: base.Add(40 * time.Minute), Provider: "p1", Node: "n1", ConversationID: "conv-long", Status: 200, InputTokens: 25000},
	}
	for _, r := range turns {
		if err := st.Insert(ctx, r); err != nil {
			t.Fatalf("Insert %s: %v", r.ID, err)
		}
	}

	// Pass a 15-minute window covering only T3 and T4.
	detail, err := st.ConversationDetail(ctx, "conv-long", base.Add(28*time.Minute), base.Add(43*time.Minute))
	if err != nil || detail == nil {
		t.Fatalf("ConversationDetail: %v, %v", detail, err)
	}
	if detail.Title != "Long session" {
		t.Fatalf("Title = %q, want Long session", detail.Title)
	}
	if len(detail.TurnsList) != 4 {
		t.Fatalf("len(TurnsList) = %d, want 4 (full retention)", len(detail.TurnsList))
	}
	if detail.TurnsList[0].InWindow || detail.TurnsList[1].InWindow {
		t.Fatalf("expected T1/T2 InWindow=false, got %v/%v", detail.TurnsList[0].InWindow, detail.TurnsList[1].InWindow)
	}
	if !detail.TurnsList[2].InWindow || !detail.TurnsList[3].InWindow {
		t.Fatalf("expected T3/T4 InWindow=true, got %v/%v", detail.TurnsList[2].InWindow, detail.TurnsList[3].InWindow)
	}
	if detail.TurnsList[1].CompactionDrop {
		t.Fatal("subagent turn T2 must not trigger CompactionDrop")
	}
	if !detail.TurnsList[3].CompactionDrop || detail.Compactions != 1 {
		t.Fatalf("expected T4 CompactionDrop=true and Compactions=1, got %v / %d", detail.TurnsList[3].CompactionDrop, detail.Compactions)
	}

	// Unknown ID returns nil.
	missing, err := st.ConversationDetail(ctx, "does-not-exist", time.Time{}, time.Time{})
	if err != nil || missing != nil {
		t.Fatalf("unknown ID = (%v, %v), want (nil, nil)", missing, err)
	}
}

func TestConversationDetailTruncatesAt1000Turns(t *testing.T) {
	st, _ := openStoreAt(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO requests (request_id, seq, sid, ts, model, provider, conversation_id, status) VALUES (?,?,?,?,?,?,?,200)`)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	for i := 0; i < 1005; i++ {
		id := fmt.Sprintf("r-%04d", i)
		if _, err := stmt.ExecContext(ctx, id, i+1, id, base.Add(time.Duration(i)*time.Second).UnixMilli(), "m1", "p1", "conv-huge"); err != nil {
			t.Fatalf("exec %d: %v", i, err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	detail, err := st.ConversationDetail(ctx, "conv-huge", time.Time{}, time.Time{})
	if err != nil || detail == nil {
		t.Fatalf("ConversationDetail: %v, %v", detail, err)
	}
	if len(detail.TurnsList) != 1000 || !detail.TruncatedTurns {
		t.Fatalf("got len=%d truncated=%v, want 1000/true", len(detail.TurnsList), detail.TruncatedTurns)
	}
	if detail.Turns != 1005 || detail.MainTurns != 1005 {
		t.Fatalf("got summary turns=%d main=%d, want 1005/1005", detail.Turns, detail.MainTurns)
	}
}
