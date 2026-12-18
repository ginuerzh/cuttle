package stats

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ginuerzh/cuttle/internal/capture"
)

func TestToolCallsPutAndBackfill(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

	if err := s.PutToolCalls(ctx, []ToolCall{{
		Scope: "conv1", CallID: "c1", RequestID: "r1", ConversationID: "conv1", AgentID: "a1",
		ToolName: "bash", Arguments: `{"cmd":"ls"}`, TS: base,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutToolCalls(ctx, []ToolCall{{
		Scope: "conv1", CallID: "c1", RequestID: "r2", ConversationID: "conv1",
		Result: "ok", ResultRequestID: "r2", IsError: true, TS: base.Add(time.Minute),
	}}); err != nil {
		t.Fatal(err)
	}

	got, truncated, err := s.ToolCallsByConversation(ctx, "conv1", 10)
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		t.Fatal("unexpected truncated")
	}
	if len(got) != 1 {
		t.Fatalf("rows = %+v", got)
	}
	row := got[0]
	if row.RequestID != "r1" || row.ResultRequestID != "r2" || row.Result != "ok" || !row.IsError ||
		row.ToolName != "bash" || row.Arguments != `{"cmd":"ls"}` || !row.TS.Equal(base) {
		t.Fatalf("row = %+v", row)
	}
}

func TestToolCallsSourcePreserved(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

	if err := s.PutToolCalls(ctx, []ToolCall{{
		Scope: "conv", CallID: "c1", RequestID: "r1", ConversationID: "conv",
		ToolName: "bash", Source: "response", TS: base,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutToolCalls(ctx, []ToolCall{{
		Scope: "conv", CallID: "c1", RequestID: "r2", ConversationID: "conv",
		Source: "request", Result: "ok", ResultRequestID: "r2", TS: base.Add(time.Minute),
	}, {
		Scope: "conv", CallID: "c2", RequestID: "r1", ConversationID: "conv",
		ToolName: "bash", Source: "request", TS: base,
	}}); err != nil {
		t.Fatal(err)
	}

	got, _, err := s.ToolCallsByConversation(ctx, "conv", 10)
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]ToolCall, len(got))
	for _, row := range got {
		byID[row.CallID] = row
	}
	if byID["c1"].Source != "response" {
		t.Fatalf("c1 Source = %q, want response (first-seen wins), row = %+v", byID["c1"].Source, byID["c1"])
	}
	if byID["c1"].Result != "ok" || byID["c1"].ResultRequestID != "r2" {
		t.Fatalf("c1 result not backfilled: %+v", byID["c1"])
	}
	if byID["c2"].Source != "request" {
		t.Fatalf("c2 Source = %q, want request, row = %+v", byID["c2"].Source, byID["c2"])
	}
	b, err := json.Marshal(byID["c2"])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"source":"request"`) {
		t.Fatalf("c2 JSON missing source: %s", b)
	}
}

func TestOldDBToolCallSourceDefaultEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.sqlite")
	ctx := context.Background()
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

	seed, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.PutToolCalls(ctx, []ToolCall{{
		Scope: "conv", CallID: "old", RequestID: "r1", ConversationID: "conv", ToolName: "bash", TS: base,
	}}); err != nil {
		seed.Close()
		t.Fatal(err)
	}
	if _, err := seed.db.Exec(`ALTER TABLE request_tool_calls DROP COLUMN source`); err != nil {
		seed.Close()
		t.Fatalf("drop source: %v", err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	got, _, err := s.ToolCallsByConversation(ctx, "conv", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("rows = %+v", got)
	}
	if got[0].Source != "" {
		t.Fatalf("old Source = %q, want empty", got[0].Source)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_tool_calls') WHERE name = 'source'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("source column count = %d, want 1", n)
	}
}

func TestToolCallsLimitAndTruncated(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for i, id := range []string{"c1", "c2", "c3"} {
		if err := s.PutToolCalls(ctx, []ToolCall{{
			Scope: "conv", CallID: id, RequestID: "r1", ConversationID: "conv",
			ToolName: "bash", TS: base.Add(time.Duration(i) * time.Second),
		}}); err != nil {
			t.Fatal(err)
		}
	}
	got, truncated, err := s.ToolCallsByConversation(ctx, "conv", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated || len(got) != 2 || got[0].CallID != "c1" || got[1].CallID != "c2" {
		t.Fatalf("got=%+v truncated=%v", got, truncated)
	}
	byReq, _, err := s.ToolCallsByRequest(ctx, "r1", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(byReq) != 3 {
		t.Fatalf("by request rows = %+v", byReq)
	}
}

func TestCleanupToolCalls(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	if err := s.PutToolCalls(ctx, []ToolCall{
		{Scope: "conv", CallID: "old", RequestID: "r1", ConversationID: "conv", ToolName: "bash", TS: base},
		{Scope: "conv", CallID: "new", RequestID: "r2", ConversationID: "conv", ToolName: "bash", TS: base.Add(time.Hour)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Cleanup(ctx, base.Add(time.Minute), base, base); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.ToolCallsByConversation(ctx, "conv", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].CallID != "new" {
		t.Fatalf("rows after cleanup = %+v", got)
	}
}

func TestRequestAuditColumnsRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	req := Request{
		ID: "r1", SID: "s1", TS: base, Provider: "p", Model: "m", Status: 200,
		CacheWriteTokens: 3, ReasoningTokens: 4,
		GenParams: `{"maxTokens":10}`, ContentCounts: `{"textBlocks":1}`,
		SystemSHA256: "abc", SystemTokens: 5,
	}
	if err := s.Insert(ctx, req); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "r1")
	if err != nil || got == nil {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if got.CacheWriteTokens != 3 || got.ReasoningTokens != 4 || got.GenParams != `{"maxTokens":10}` ||
		got.ContentCounts != `{"textBlocks":1}` || got.SystemSHA256 != "abc" || got.SystemTokens != 5 {
		t.Fatalf("row = %+v", got)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"cacheWriteTokens", "reasoningTokens", "genParams", "contentCounts", "systemSha256", "systemTokens"} {
		if strings.Contains(string(b), key) {
			t.Fatalf("request JSON leaked %q: %s", key, b)
		}
	}
}

func TestRequestToolAuditStateRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	req := Request{
		ID: "r-state", SID: "s-state", TS: base, Provider: "p", Model: "m", Status: 200,
		ConversationID: "conv-state", ToolAuditState: "ok",
	}
	if err := s.Insert(ctx, req); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "r-state")
	if err != nil || got == nil {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if got.ToolAuditState != "ok" {
		t.Fatalf("Get ToolAuditState = %q, want ok", got.ToolAuditState)
	}
	list, err := s.Query(ctx, Filter{ConversationID: "conv-state"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ToolAuditState != "ok" {
		t.Fatalf("Query = %+v, want one ok row", list)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "toolAuditState") {
		t.Fatalf("request JSON leaked toolAuditState: %s", b)
	}
	detail, err := s.ConversationDetail(ctx, "conv-state", base.Add(-time.Hour), base.Add(time.Hour))
	if err != nil || detail == nil {
		t.Fatalf("detail = %+v, %v", detail, err)
	}
	if len(detail.TurnsList) != 1 || detail.TurnsList[0].AuditState != "ok" {
		t.Fatalf("turns = %+v, want one ok turn", detail.TurnsList)
	}
}

func TestOldDBToolAuditStateDefaultEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.sqlite")
	ctx := context.Background()
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

	seed, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Insert(ctx, Request{ID: "old", TS: base, Provider: "p", Model: "m"}); err != nil {
		seed.Close()
		t.Fatal(err)
	}
	if _, err := seed.db.Exec(`ALTER TABLE requests DROP COLUMN tool_audit_state`); err != nil {
		seed.Close()
		t.Fatalf("drop tool_audit_state: %v", err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	row, err := s.Get(ctx, "old")
	if err != nil || row == nil {
		t.Fatalf("get old = %+v, %v", row, err)
	}
	if row.ToolAuditState != "" {
		t.Fatalf("old ToolAuditState = %q, want empty", row.ToolAuditState)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('requests') WHERE name = 'tool_audit_state'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("tool_audit_state column count = %d, want 1", n)
	}
}

func TestOldDBCaptureMarkersUnknown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`CREATE TABLE requests (
			request_id TEXT PRIMARY KEY, sid TEXT NOT NULL DEFAULT '', ts INTEGER NOT NULL,
			model TEXT NOT NULL DEFAULT '', provider TEXT NOT NULL DEFAULT '', node TEXT NOT NULL DEFAULT '',
			protocol TEXT NOT NULL DEFAULT '', effort TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '', duration_ms INTEGER NOT NULL DEFAULT 0,
			input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0,
			cached_tokens INTEGER NOT NULL DEFAULT 0, stream INTEGER NOT NULL DEFAULT 0,
			bytes_in INTEGER NOT NULL DEFAULT 0, bytes_out INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE request_captures (
			request_id TEXT PRIMARY KEY,
			request_original TEXT NOT NULL DEFAULT '', request_rewritten TEXT NOT NULL DEFAULT '',
			response_original TEXT NOT NULL DEFAULT '', response_rewritten TEXT NOT NULL DEFAULT '',
			sse_first_original TEXT NOT NULL DEFAULT '', sse_first_rewritten TEXT NOT NULL DEFAULT '',
			sse_last_original TEXT NOT NULL DEFAULT '', sse_last_rewritten TEXT NOT NULL DEFAULT '',
			request_sha256 TEXT NOT NULL DEFAULT '', response_sha256 TEXT NOT NULL DEFAULT '',
			request_headers TEXT NOT NULL DEFAULT '{}', response_headers TEXT NOT NULL DEFAULT '{}',
			sse_events INTEGER NOT NULL DEFAULT 0, reason TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL DEFAULT 0
		)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().UnixMilli()
	if _, err := db.Exec(`INSERT INTO request_captures(request_id, reason, created_at) VALUES('old', 'mode:errors', ?)`, now); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	got, err := s.GetCapture(context.Background(), "old")
	if err != nil || got == nil {
		t.Fatalf("old capture = %+v, %v", got, err)
	}
	if got.Origin != "" || got.SSERetention != "" {
		t.Fatalf("old markers = %q/%q, want empty/empty", got.Origin, got.SSERetention)
	}
}

func TestToolCallsEmptyResultBackfill(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	if err := s.PutToolCalls(ctx, []ToolCall{{
		Scope: "conv", CallID: "c1", RequestID: "r1", ConversationID: "conv",
		ToolName: "bash", TS: base,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutToolCalls(ctx, []ToolCall{{
		Scope: "conv", CallID: "c1", RequestID: "r2", ConversationID: "conv",
		Result: "", ResultRequestID: "r2", IsError: true, TS: base.Add(time.Minute),
	}}); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.ToolCallsByConversation(ctx, "conv", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ResultRequestID != "r2" || !got[0].IsError {
		t.Fatalf("row = %+v", got)
	}
}

func TestToolCallsTSIndexExists(t *testing.T) {
	s := newStore(t)
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_tool_calls_ts'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("idx_tool_calls_ts count = %d, want 1", n)
	}
}

func TestCaptureMarkerRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	cap := &capture.Capture{Origin: "rule", SSERetention: "first_last", CreatedAt: time.Now()}
	if err := s.PutCapture(ctx, "r1", cap); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCapture(ctx, "r1")
	if err != nil || got == nil {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if got.Origin != "rule" || got.SSERetention != "first_last" {
		t.Fatalf("markers = %q/%q", got.Origin, got.SSERetention)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"captureOrigin":"rule"`) || !strings.Contains(string(b), `"sseRetention":"first_last"`) {
		t.Fatalf("json = %s", b)
	}
}
