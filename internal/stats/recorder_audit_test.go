package stats

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ginuerzh/cuttle/internal/capture"
	"github.com/ginuerzh/cuttle/internal/toolaudit"
)

func auditPayload(t *testing.T, sid string, convHeader bool) []byte {
	t.Helper()
	headers := map[string][]string{"User-Agent": {"cli"}}
	if convHeader {
		headers["X-Claude-Code-Session-Id"] = []string{"raw-sess-audit"}
	}
	body, err := json.Marshal(map[string]any{
		"sid":  sid,
		"node": "rt/p1/n1",
		"time": time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC),
		"http": map[string]any{
			"statusCode":      200,
			"originalRequest": map[string]any{"header": headers},
			"request":         map[string]any{"header": map[string][]string{}},
			"response":        map[string]any{"header": map[string][]string{}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestRecorderWritesToolCallsAndAuditColumns(t *testing.T) {
	s := newStore(t)
	facts := NewFacts()
	ctx := context.Background()
	sid := "tool-audit"

	facts.AddToolAudit(sid, toolaudit.Facts{
		Calls:     []toolaudit.Call{{CallID: "c1", ToolName: "bash", Arguments: `{"cmd":"ls"}`}},
		Results:   []toolaudit.Result{{CallID: "c1", Result: "ok", IsError: true}},
		GenParams: `{"maxTokens":64}`, ContentCounts: `{"textBlocks":1}`,
		SystemSHA256: "abc", SystemTokens: 5,
	})
	facts.AddUsageDetails(sid, 11, 22)

	if err := NewRecorder(s, facts, nil, nil).Record(ctx, auditPayload(t, sid, true)); err != nil {
		t.Fatal(err)
	}

	row, err := s.Get(ctx, sid)
	if err != nil || row == nil {
		t.Fatalf("get = %+v, %v", row, err)
	}
	if row.CacheWriteTokens != 11 || row.ReasoningTokens != 22 || row.GenParams != `{"maxTokens":64}` ||
		row.ContentCounts != `{"textBlocks":1}` || row.SystemSHA256 != "abc" || row.SystemTokens != 5 {
		t.Fatalf("audit columns = %+v", row)
	}
	if row.ConversationID == "" {
		t.Fatal("conversation id empty")
	}

	calls, _, err := s.ToolCallsByConversation(ctx, row.ConversationID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("tool calls = %+v", calls)
	}
	c := calls[0]
	if c.CallID != "c1" || c.ToolName != "bash" || c.Arguments != `{"cmd":"ls"}` ||
		c.Result != "ok" || c.ResultRequestID != sid || !c.IsError || c.RequestID != sid {
		t.Fatalf("tool call row = %+v", c)
	}
	if !facts.HasToolAuditCall(row.ConversationID, "c1") || !facts.HasToolAuditResult(row.ConversationID, "c1") {
		t.Fatal("seen sets not marked after successful write")
	}
}

func TestRecorderToolCallSources(t *testing.T) {
	s := newStore(t)
	facts := NewFacts()
	ctx := context.Background()
	sid := "tool-sources"

	facts.AddToolAudit(sid, toolaudit.Facts{
		Calls: []toolaudit.Call{
			{CallID: "c-response", ToolName: "bash", Arguments: "{}", FromResponse: true},
			{CallID: "c-request", ToolName: "bash", Arguments: "{}"},
		},
		Results: []toolaudit.Result{{CallID: "c-result-only", Result: "ok"}},
	})
	if err := NewRecorder(s, facts, nil, nil).Record(ctx, auditPayload(t, sid, true)); err != nil {
		t.Fatal(err)
	}
	row, err := s.Get(ctx, sid)
	if err != nil || row == nil {
		t.Fatalf("get = %+v, %v", row, err)
	}
	calls, _, err := s.ToolCallsByConversation(ctx, row.ConversationID, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"c-response":    "response",
		"c-request":     "request",
		"c-result-only": "request",
	}
	if len(calls) != len(want) {
		t.Fatalf("tool calls = %+v", calls)
	}
	for _, c := range calls {
		if c.Source != want[c.CallID] {
			t.Fatalf("%s Source = %q, want %q (row %+v)", c.CallID, c.Source, want[c.CallID], c)
		}
	}
}

func TestRecorderWritesToolAuditState(t *testing.T) {
	s := newStore(t)
	facts := NewFacts()
	ctx := context.Background()

	facts.AddToolAuditState("audit-ok", toolaudit.AuditStateOK)
	facts.AddToolAuditState("audit-off", toolaudit.AuditStateOff)

	rec := NewRecorder(s, facts, nil, nil)
	for _, sid := range []string{"audit-ok", "audit-off", "audit-none"} {
		if err := rec.Record(ctx, auditPayload(t, sid, false)); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]string{
		"audit-ok":   toolaudit.AuditStateOK,
		"audit-off":  toolaudit.AuditStateOff,
		"audit-none": toolaudit.AuditStateUnavailable,
	}
	for sid, state := range want {
		row, err := s.Get(ctx, sid)
		if err != nil || row == nil {
			t.Fatalf("get %s = %+v, %v", sid, row, err)
		}
		if row.ToolAuditState != state {
			t.Fatalf("%s ToolAuditState = %q, want %q", sid, row.ToolAuditState, state)
		}
	}
}

func TestRecorderCapsAndTruncatesToolCalls(t *testing.T) {
	s := newStore(t)
	facts := NewFacts()
	ctx := context.Background()
	sid := "tool-cap"

	big := strings.Repeat("a", toolaudit.MaxArgumentsBytes+100)
	calls := make([]toolaudit.Call, 0, toolaudit.MaxCallsPerRequest+5)
	calls = append(calls, toolaudit.Call{
		CallID: "big", ToolName: strings.Repeat("n", 200), Arguments: big,
	})
	for i := 0; i < toolaudit.MaxCallsPerRequest+4; i++ {
		calls = append(calls, toolaudit.Call{CallID: "c" + string(rune('0'+i%10)) + "-" + time.Duration(i).String(), ToolName: "t"})
	}
	facts.AddToolAudit(sid, toolaudit.Facts{Calls: calls})
	facts.ToolCollector(sid, 0).Observe("anthropic", "", []byte(`{"content":[]}`), toolaudit.CacheUsage{})

	if err := NewRecorder(s, facts, nil, nil).Record(ctx, auditPayload(t, sid, true)); err != nil {
		t.Fatal(err)
	}
	row, _ := s.Get(ctx, sid)
	got, truncated, err := s.ToolCallsByConversation(ctx, row.ConversationID, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if truncated || len(got) != toolaudit.MaxCallsPerRequest {
		t.Fatalf("rows = %d truncated=%v, want %d", len(got), truncated, toolaudit.MaxCallsPerRequest)
	}
	if got[0].ArgumentsFingerprint != toolaudit.ArgumentsFingerprint(big) || !strings.Contains(string(row.AuditEvidence), "tool_row_limit") || !strings.Contains(string(row.AuditEvidence), "tool_name_truncated") {
		t.Fatalf("capture limits or fingerprint lost: %s", row.AuditEvidence)
	}
	if got[0].CallID != "big" || !got[0].ArgumentsTruncated || len(got[0].Arguments) > toolaudit.MaxArgumentsBytes || len(got[0].ToolName) > toolaudit.MaxToolNameBytes {
		t.Fatalf("truncation row = %+v len(args)=%d len(name)=%d", got[0], len(got[0].Arguments), len(got[0].ToolName))
	}
}

func TestRecorderToolCallWriteFailureDoesNotMarkSeen(t *testing.T) {
	s := newStore(t)
	facts := NewFacts()
	ctx := context.Background()
	sid := "tool-fail"
	if _, err := s.db.Exec(`CREATE TRIGGER fail_tool_calls BEFORE INSERT ON request_tool_calls BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	facts.AddToolAudit(sid, toolaudit.Facts{Calls: []toolaudit.Call{{CallID: "c1", ToolName: "bash", Arguments: "{}"}}})

	if err := NewRecorder(s, facts, nil, nil).Record(ctx, auditPayload(t, sid, true)); err != nil {
		t.Fatalf("Record returned error on tool write failure: %v", err)
	}
	row, _ := s.Get(ctx, sid)
	if row == nil {
		t.Fatal("request row missing after tool write failure")
	}
	if facts.HasToolAuditCall(row.ConversationID, "c1") {
		t.Fatal("failed tool write must not mark the call seen")
	}
}

func TestRecorderCaptureSnapshotOriginAndErrorModePreserveMarkers(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	mgr := capture.NewManager(capture.Policy{Mode: "header", MaxBytes: 64})
	rec := NewRecorder(s, NewFacts(), nil, mgr)

	if err := rec.Record(ctx, auditPayload(t, "hdr", false)); err != nil {
		t.Fatal(err)
	}
	cap, err := s.GetCapture(ctx, "hdr")
	if err != nil || cap == nil {
		t.Fatalf("header capture = %+v, %v", cap, err)
	}
	if cap.Origin != "header" {
		t.Fatalf("snapshot origin = %q, want header", cap.Origin)
	}

	errsMgr := capture.NewManager(capture.Policy{Mode: "errors", MaxBytes: 64})
	recErrs := NewRecorder(s, NewFacts(), nil, errsMgr)
	if _, ok := errsMgr.Start("ok", "r", "", "", "m"); !ok {
		t.Fatal("not captured")
	}
	errsMgr.Offer("ok", "response", []byte("data: x"), []byte("data: x"), "start", 0, 0)
	if err := recErrs.Record(ctx, auditPayload(t, "ok", false)); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCapture(ctx, "ok")
	if err != nil || got == nil {
		t.Fatalf("errors capture = %+v, %v", got, err)
	}
	if got.Origin != "errors" || got.SSERetention != "" {
		t.Fatalf("errors-mode success markers = %q/%q, want errors/empty", got.Origin, got.SSERetention)
	}
}

func TestRecorderEmptyResultMarksSeen(t *testing.T) {
	s := newStore(t)
	facts := NewFacts()
	ctx := context.Background()
	sid := "empty-result"
	facts.AddToolAudit(sid, toolaudit.Facts{
		Calls:   []toolaudit.Call{{CallID: "c1", ToolName: "rm", Arguments: "{}"}},
		Results: []toolaudit.Result{{CallID: "c1", Result: "", IsError: true}},
	})
	if err := NewRecorder(s, facts, nil, nil).Record(ctx, auditPayload(t, sid, true)); err != nil {
		t.Fatal(err)
	}
	row, _ := s.Get(ctx, sid)
	calls, _, err := s.ToolCallsByConversation(ctx, row.ConversationID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].ResultRequestID != sid || !calls[0].IsError {
		t.Fatalf("row = %+v", calls)
	}
	if !facts.HasToolAuditResult(row.ConversationID, "c1") {
		t.Fatal("empty result not marked seen")
	}
}

func TestRecorderConversationlessDoesNotMarkSeen(t *testing.T) {
	s := newStore(t)
	facts := NewFacts()
	ctx := context.Background()
	sid := "no-conv"
	facts.AddToolAudit(sid, toolaudit.Facts{
		Calls:   []toolaudit.Call{{CallID: "c1", ToolName: "bash", Arguments: "{}"}},
		Results: []toolaudit.Result{{CallID: "c1", Result: "ok"}},
	})
	if err := NewRecorder(s, facts, nil, nil).Record(ctx, auditPayload(t, sid, false)); err != nil {
		t.Fatal(err)
	}
	if len(facts.toolSeen) != 0 || len(facts.toolResSeen) != 0 {
		t.Fatalf("conversationless request polluted seen sets: %d/%d", len(facts.toolSeen), len(facts.toolResSeen))
	}
	calls, _, err := s.ToolCallsByConversation(ctx, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	_ = calls
}
