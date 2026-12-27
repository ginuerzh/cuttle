package stats

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ginuerzh/cuttle/internal/toolaudit"
)

func TestStreamAuditRecorderRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	facts := NewFacts()
	rec := NewRecorder(s, facts, nil, nil)
	write := func(sid string) *Request {
		t.Helper()
		if err := rec.Record(ctx, auditPayload(t, sid, true)); err != nil {
			t.Fatal(err)
		}
		r, err := s.Get(ctx, sid)
		if err != nil || r == nil || r.HasCapture {
			t.Fatalf("request=%+v err=%v", r, err)
		}
		return r
	}
	facts.AddToolAuditState("r1", "ok")
	facts.AddToolAudit("r1", toolaudit.ExtractRequest("/v1/messages", []byte(`{"messages":[],"tools":[{"name":"read"}]}`)))
	facts.AddStreamState("r1", "tool_calls", true)
	c := facts.ToolCollector("r1", 0)
	_, u := toolaudit.InspectUsage([]byte(`{"message":{"usage":{"input_tokens":7,"cache_read_input_tokens":0,"cache_creation_input_tokens":5}}}`), "anthropic")
	c.Observe("anthropic", "start", []byte(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"z","name":"read","input":{}}}`), u)
	c.Observe("anthropic", "event", []byte(`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"a","name":"pwd","input":{}}}`), toolaudit.CacheUsage{})
	c.Observe("anthropic", "event", []byte(`{"type":"content_block_stop","index":1}`), toolaudit.CacheUsage{})
	c.Observe("anthropic", "end", []byte(`{"type":"content_block_stop","index":0}`), toolaudit.CacheUsage{})
	row := write("r1")
	var e toolaudit.Evidence
	if err := json.Unmarshal(row.AuditEvidence, &e); err != nil || e.Coverage != "complete" || e.ToolsFingerprint == "" || e.Usage.TotalInput == nil || *e.Usage.TotalInput != 12 || e.Usage.Read == nil || *e.Usage.Read != 0 {
		t.Fatalf("audit=%s err=%v", row.AuditEvidence, err)
	}
	read := func() *ConversationToolAudit {
		t.Helper()
		a, err := s.ToolAuditConversation(ctx, row.ConversationID, 10)
		if err != nil || len(a.Calls) != 2 {
			t.Fatalf("read=%+v err=%v", a, err)
		}
		for i, id := range []string{"z", "a"} {
			ch := a.Calls[i]
			if ch.Source != "response" || ch.CallID != id || ch.ResponseOrdinal != i+1 || ch.OriginRequestID != "r1" || ch.ArgumentsFingerprint != toolaudit.ArgumentsFingerprint("{}") {
				t.Fatalf("call=%+v", ch)
			}
		}
		return a
	}
	a := read()
	if a.Completeness.Verdict != "complete" || a.Calls[0].ResultState != "pending" || a.Calls[1].ResultState != "pending" {
		t.Fatalf("tail=%+v", a)
	}
	// Replayed history from a cold seen set must not replace the original observation.
	facts.AddToolAuditState("r2", "ok")
	facts.AddToolAudit("r2", toolaudit.ExtractRequest("/v1/messages", []byte(`{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"z","name":"read","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"z","content":"failed","is_error":true}]}]}`)))
	facts.ToolCollector("r2", 0).Observe("anthropic", "", []byte(`{"content":[]}`), toolaudit.CacheUsage{})
	textOnly := write("r2")
	if len(textOnly.AuditEvidence) == 0 {
		t.Fatal("text-only turn lost evidence")
	}
	a = read()
	got := a.Calls[0]
	if got.ResultRequestID != "r2" || got.Result != "failed" || got.ResultState != "reported" || !got.IsError || got.ResultStatus != "error" || got.ResultFingerprint == "" || a.Calls[1].ResultState != "missing" || !hasGapKind(*a, "missing_result") {
		t.Fatalf("result=%+v", a)
	}
	b, err := json.Marshal(a)
	if err != nil || strings.Contains(string(b), "v1:") {
		t.Fatalf("digest leaked: %s %v", b, err)
	}
}

func TestStreamAuditCancelledWithSibling(t *testing.T) {
	s := newStore(t)
	f := NewFacts()
	f.AddToolAuditState("cancel", "ok")
	c := f.ToolCollector("cancel", 0)
	c.Observe("anthropic", "start", []byte(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"ok","name":"read","input":{}}}`), toolaudit.CacheUsage{})
	c.Observe("anthropic", "event", []byte(`{"type":"content_block_stop","index":0}`), toolaudit.CacheUsage{})
	c.Observe("anthropic", "event", []byte(`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"unfinished","name":"read","input":{}}}`), toolaudit.CacheUsage{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := NewRecorder(s, f, nil, nil).Record(ctx, auditPayload(t, "cancel", true)); err != nil {
		t.Fatal(err)
	}
	row, err := s.Get(context.Background(), "cancel")
	if err != nil || row == nil {
		t.Fatalf("get: %v %+v", err, row)
	}
	a, err := s.ToolAuditConversation(context.Background(), row.ConversationID, 10)
	if err != nil || a.Completeness.Verdict != "gapped" || !hasGapKind(*a, "tool_stream_incomplete") || !hasGapKind(*a, "tool_stream_interrupted") || len(a.Calls) != 1 || a.Calls[0].CallID != "ok" {
		t.Fatalf("audit=%+v err=%v", a, err)
	}
}

func TestStreamAuditRecoveredCallCannotSatisfyTail(t *testing.T) {
	a := buildConversationToolAudit([]auditTurn{{RequestID: "r1", AuditState: "ok"}, {RequestID: "r2", AuditState: "ok", FinishReason: "tool_calls"}}, []ToolCall{{RequestID: "r2", CallID: "prev", Source: "request", ToolName: "run", ResultRequestID: "r2"}}, false, false)
	gap, ok := findGap(a, "tail_call_missing")
	if !ok || gap.RequestID != "r2" || a.Calls[0].OriginRequestID != "r1" || a.Calls[0].ResultStatus != "" {
		t.Fatalf("audit=%+v", a)
	}
	unsupported := buildConversationToolAudit([]auditTurn{{RequestID: "g", AuditState: "ok", Coverage: "unknown", Gaps: []string{"tool_stream_unsupported"}}}, nil, false, false)
	if unsupported.Completeness.Verdict != "unknown" || !hasGapKind(unsupported, "tool_stream_unsupported") {
		t.Fatalf("unsupported=%+v", unsupported)
	}
}

func TestStreamAuditMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stream.db")
	ctx := context.Background()
	open := func() *Store {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	seed := open()
	if err := seed.Insert(ctx, Request{ID: "old", TS: time.Now(), ConversationID: "c", ToolAuditState: "ok", Stream: true}); err != nil {
		t.Fatal(err)
	}
	if err := seed.PutToolCalls(ctx, []ToolCall{{Scope: "c", ConversationID: "c", CallID: "old", RequestID: "old", ToolName: "read", Source: "response"}}); err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"requests DROP COLUMN audit_evidence", "request_tool_calls DROP COLUMN response_ordinal", "request_tool_calls DROP COLUMN arguments_fingerprint", "request_tool_calls DROP COLUMN result_fingerprint", "request_tool_calls DROP COLUMN result_status"} {
		if _, err := seed.db.Exec("ALTER TABLE " + column); err != nil {
			t.Fatal(err)
		}
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s := open()
		row, err := s.Get(ctx, "old")
		if err != nil || row == nil || row.AuditEvidence != nil {
			t.Fatalf("legacy=%+v err=%v", row, err)
		}
		a, err := s.ToolAuditConversation(ctx, "c", 10)
		if err != nil || a.Completeness.Verdict != "unknown" || len(a.Calls) != 1 || a.Calls[0].ResultStatus != "" || a.Calls[0].ResponseOrdinal != 0 || a.Calls[0].ArgumentsFingerprint != "" {
			t.Fatalf("migrated=%+v err=%v", a, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStreamAuditReusedIDDoesNotClaimPriorResult(t *testing.T) {
	for _, history := range []bool{false, true} {
		f := NewFacts()
		f.AddToolAuditState("s", "ok")
		prior := toolaudit.Facts{Results: []toolaudit.Result{{CallID: "shared", Result: "previous result"}}}
		if history {
			prior.Calls = []toolaudit.Call{{CallID: "shared", ToolName: "previous", Arguments: "{}"}}
		}
		f.AddToolAudit("s", prior)
		f.ToolCollector("s", 0).Observe("openai-chat", "end", []byte(`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"shared","function":{"name":"new","arguments":"{}"}},{"index":1,"id":"other","function":{"name":"read","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`), toolaudit.CacheUsage{})
		fact, _ := f.Take("s")
		rows := toolCallRows(buildToolCallRows(Request{ID: "s"}, fact))
		if len(rows) != 2 || rows[0].CallID != "other" || rows[0].ResultRequestID != "" || rows[1].Source != "request" || rows[1].CallID != "shared" || rows[1].Result != "previous result" || !slices.Contains(fact.AuditEvidence.Gaps, "tool_identity_conflict") {
			t.Fatalf("history=%v rows=%+v evidence=%+v", history, rows, fact.AuditEvidence)
		}
	}
}

func TestStreamAuditRetryClearsDiscardedFinish(t *testing.T) {
	facts := NewFacts()
	facts.ToolCollector("s", 0).Observe("anthropic", "", []byte(`{"content":[{"type":"tool_use","name":"test","id":"old","input":{}}]}`), toolaudit.CacheUsage{})
	facts.AddStreamState("s", "tool_calls", true)
	facts.ToolCollector("s", 1) // No response before disconnection.
	fact, _ := facts.Take("s")
	if fact.FinishReason != "" || fact.SawDone || len(fact.ToolCalls) != 0 || fact.AuditEvidence.Coverage != "unknown" {
		t.Fatalf("discarded attempt leaked: %+v", fact)
	}
}

func TestToolCallsOrderNullResponseOrdinalLast(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	ts := time.Now().UTC().Truncate(time.Millisecond)
	calls := []ToolCall{
		{Scope: "c1", ConversationID: "c1", RequestID: "r1", CallID: "a_recovered", ToolName: "read", Source: "request", ResponseOrdinal: 0, TS: ts},
		{Scope: "c1", ConversationID: "c1", RequestID: "r1", CallID: "z_first", ToolName: "read", Source: "response", ResponseOrdinal: 1, TS: ts},
		{Scope: "c1", ConversationID: "c1", RequestID: "r1", CallID: "m_second", ToolName: "write", Source: "response", ResponseOrdinal: 2, TS: ts},
	}
	if err := s.PutToolCalls(ctx, calls); err != nil {
		t.Fatal(err)
	}
	want := []string{"z_first", "m_second", "a_recovered"}
	for _, tc := range []struct {
		name string
		fn   func() ([]ToolCall, bool, error)
	}{
		{"conversation", func() ([]ToolCall, bool, error) { return s.ToolCallsByConversation(ctx, "c1", 10) }},
		{"request", func() ([]ToolCall, bool, error) { return s.ToolCallsByRequest(ctx, "r1", 10) }},
	} {
		got, _, err := tc.fn()
		if err != nil || len(got) != len(want) {
			t.Fatalf("%s: got=%+v err=%v", tc.name, got, err)
		}
		for i, id := range want {
			if got[i].CallID != id {
				t.Fatalf("%s: order=%+v want=%v", tc.name, got, want)
			}
		}
	}
}
