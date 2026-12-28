package stats

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ginuerzh/cuttle/internal/agent"
)

func TestTimelineAcrossBothLegacyCaps(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	calls := make([]ToolCall, 0, 6000)
	for i := 1; i <= 2000; i++ {
		id := fmt.Sprintf("turn-%04d", i)
		// Ties in timestamps must respect the global request sequence.
		ts := int64(i / 4)
		if _, err := tx.ExecContext(ctx, `INSERT INTO requests(request_id,seq,sid,ts,model,provider,conversation_id,status,tool_audit_state,input_tokens)
  VALUES(?,?,?,?,'m','p','long',200,'ok',?)`, id, i, id, ts, map[int]int{1000: 65000, 1001: 5000}[i]); err != nil {
			t.Fatal(err)
		}
		for j := 1; j <= 3; j++ {
			c := ToolCall{Scope: "long", ConversationID: "long", RequestID: id, CallID: fmt.Sprintf("call-%04d", (i-1)*3+j), Source: "response", ResponseOrdinal: j, TS: time.UnixMilli(ts), ToolName: "Read", Arguments: "internal/private-file.go"}
			if i == 2000 && j == 3 {
				c.ResultRequestID = id
				c.ResultStatus = "error"
				c.Result = "tail evidence"
			}
			calls = append(calls, c)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := s.PutToolCalls(ctx, calls); err != nil {
		t.Fatal(err)
	}
	p, err := s.ConversationPage(ctx, "long", time.Time{}, time.Time{}, 1000, 200)
	if err != nil || p.Turns != 2000 || len(p.TurnsList) != 200 || p.TurnsList[0].Turn != 1001 || !p.TurnsList[0].CompactionDrop || p.Compactions != 1 {
		t.Fatalf("bad page %v", err)
	}
	a, err := s.Timeline(ctx, "long")
	if err != nil {
		t.Fatal(err)
	}
	if a.Turns != 2000 || len(a.Calls) != 6000 || a.Evidence.Turns != 2000 || a.TruncatedCalls || len(a.Density) != 200 || a.Density[199] != 30 || hasGapKind(a.ConversationToolAudit, "truncated_turns") {
		t.Fatal("incomplete index")
	}
	last := a.Calls[5999]
	if last.Turn != 2000 || last.ResultTurn != 2000 || last.ResultStatus != "error" || last.CallID != "call-6000" {
		t.Fatalf("tail %#v", last)
	}
	wire, _ := json.Marshal(a)
	if strings.Contains(string(wire), "tail evidence") || strings.Contains(string(wire), "private-file") {
		t.Fatal("payload leaked to timeline")
	}
	ids, err := s.TimelineMatches(ctx, "long", "tail evidence")
	if err != nil || len(ids) != 1 || ids[0] != last.CallID {
		t.Fatalf("search %v %v", ids, err)
	}
	result, err := s.TimelinePayloads(ctx, "long", ids)
	if err != nil || len(result) != 1 || result[0].Result != "tail evidence" {
		t.Fatal("missing detail", err)
	}
	other, err := s.TimelinePayloads(ctx, "other", ids)
	if err != nil || len(other) != 0 {
		t.Fatal("cross-conversation lookup")
	}
}

func TestTimelineDispatchIdentity(t *testing.T) {
	a, b := agent.AgentIdentity("one"), agent.AgentIdentity("two")
	turns := []auditTurn{{RequestID: "m1"}, {RequestID: "a", AgentID: a}, {RequestID: "b", AgentID: b}, {RequestID: "m2"}, {RequestID: "m3"}, {RequestID: "a2", AgentID: a}, {RequestID: "m4"}}
	calls := []ToolCall{
		{CallID: "1", RequestID: "m1", Source: "response", ToolName: "Agent", ResultRequestID: "m2", Result: "agentId: one (resume)"},
		{CallID: "2", RequestID: "m1", Source: "response", ToolName: "Task", ResultRequestID: "m3", Result: `{"agent_id":"two"}`},
		{CallID: "3", RequestID: "m3", Source: "response", ToolName: "Agent", Arguments: `{"resume":"one"}`, ResultRequestID: "m4"},
		{CallID: "4", RequestID: "m3", Source: "response", ToolName: "Agent", Arguments: `{"resume":"one"}`, ResultRequestID: "m4", Result: "agentId: two"},
		{CallID: "5", RequestID: "m3", Source: "response", ToolName: "Agent"},
	}
	got := makeTimeline(turns, calls).Dispatches
	if len(got) != 5 || got[0].Start != 1 || got[0].End != 4 || got[0].Child != "agent:"+a || got[1].Child != "agent:"+b || got[1].End != 5 || got[2].Child != got[0].Child || got[2].Start != 5 || got[2].End != 7 || got[3].Child != "" || got[4].End != 0 || got[4].Child != "" {
		t.Fatalf("%+v", got)
	}
}

func TestTimelineLaterSuccessRequiresSameThreadAndExplicitOutcome(t *testing.T) {
	turns := []auditTurn{{RequestID: "a"}, {RequestID: "b", AgentID: "sibling"}, {RequestID: "c"}, {RequestID: "d"}}
	var calls []ToolCall
	for _, turn := range turns {
		calls = append(calls, ToolCall{Source: "response", RequestID: turn.RequestID, CallID: turn.RequestID, ToolName: "Bash", ArgumentsFingerprint: "fp", ResultRequestID: "d", ResultStatus: "success"})
	}
	calls[0].ResultStatus = "error"
	calls[2].ResultStatus = ""
	if got := makeTimeline(turns, calls).Calls[0].LaterSuccessID; got != "d" {
		t.Fatalf("got %q", got)
	}
}

func TestTimelineMatchesASCIIOnlyCaseFolding(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if err := s.PutToolCalls(ctx, []ToolCall{
		{Scope: "uni", ConversationID: "uni", RequestID: "r1", CallID: "c-uni", Source: "response", ToolName: "Read", Arguments: "ÜBER/Config.yaml"},
	}); err != nil {
		t.Fatal(err)
	}
	ids, err := s.TimelineMatches(ctx, "uni", "ÜBER/config")
	if err != nil || len(ids) != 1 || ids[0] != "c-uni" {
		t.Fatalf("expected non-ASCII uppercase match, got %v %v", ids, err)
	}
}
