package stats

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ginuerzh/cuttle/internal/capture"
)

func gapKinds(out ConversationToolAudit) []string {
	kinds := make([]string, len(out.Completeness.Gaps))
	for i, g := range out.Completeness.Gaps {
		kinds[i] = g.Kind
	}
	return kinds
}

func hasGapKind(out ConversationToolAudit, kind string) bool {
	for _, g := range out.Completeness.Gaps {
		if g.Kind == kind {
			return true
		}
	}
	return false
}

func findGap(out ConversationToolAudit, kind string) (ToolAuditGap, bool) {
	for _, g := range out.Completeness.Gaps {
		if g.Kind == kind {
			return g, true
		}
	}
	return ToolAuditGap{}, false
}

func callByID(t *testing.T, out ConversationToolAudit, id string) ToolChainCall {
	t.Helper()
	for _, c := range out.Calls {
		if c.CallID == id {
			return c
		}
	}
	t.Fatalf("call %q not in %+v", id, out.Calls)
	return ToolChainCall{}
}

func okTurn(turn int, req string) auditTurn {
	return auditTurn{Turn: turn, RequestID: req, AuditState: "ok"}
}

func TestBuildConversationAuditComplete(t *testing.T) {
	turns := []auditTurn{
		{Turn: 1, RequestID: "r1", AuditState: "ok", FinishReason: "tool_calls"},
		okTurn(2, "r2"),
	}
	calls := []ToolCall{{
		CallID: "c1", RequestID: "r1", ToolName: "Bash", Arguments: `{"cmd":"ls"}`,
		Source: "response", Result: "done", ResultRequestID: "r2",
	}}
	out := buildConversationToolAudit(turns, calls, false, false)
	if out.Completeness.Verdict != "complete" {
		t.Fatalf("verdict = %q, gaps = %+v", out.Completeness.Verdict, out.Completeness.Gaps)
	}
	if len(out.Completeness.Gaps) != 0 {
		t.Fatalf("gaps = %+v, want none", out.Completeness.Gaps)
	}
	if len(out.Completeness.Caveats) != 0 {
		t.Fatalf("caveats = %v, want none", out.Completeness.Caveats)
	}
	if len(out.Calls) != 1 {
		t.Fatalf("calls = %+v", out.Calls)
	}
	c := out.Calls[0]
	if c.OriginTurn != 1 || c.OriginRequestID != "r1" || c.OriginUnknown || c.Orphan {
		t.Fatalf("call attribution = %+v", c)
	}
}

func TestBuildConversationAuditGaps(t *testing.T) {
	cases := []struct {
		name           string
		turns          []auditTurn
		calls          []ToolCall
		truncatedTurns bool
		truncatedCalls bool
		wantKind       string
		wantVerdict    string
	}{
		{
			name:        "legacy",
			turns:       []auditTurn{{Turn: 1, RequestID: "r1", AuditState: ""}},
			wantKind:    "legacy",
			wantVerdict: "unknown",
		},
		{
			name:        "audit_off",
			turns:       []auditTurn{{Turn: 1, RequestID: "r1", AuditState: "off"}},
			wantKind:    "audit_off",
			wantVerdict: "gapped",
		},
		{
			name:        "audit_unavailable",
			turns:       []auditTurn{{Turn: 1, RequestID: "r1", AuditState: "unavailable"}},
			wantKind:    "audit_unavailable",
			wantVerdict: "gapped",
		},
		{
			name:           "truncated_turns",
			turns:          []auditTurn{okTurn(1, "r1")},
			truncatedTurns: true,
			wantKind:       "truncated_turns",
			wantVerdict:    "gapped",
		},
		{
			name:           "truncated_calls",
			turns:          []auditTurn{okTurn(1, "r1")},
			truncatedCalls: true,
			wantKind:       "truncated_calls",
			wantVerdict:    "gapped",
		},
		{
			name:  "arguments_truncated",
			turns: []auditTurn{okTurn(1, "r1"), okTurn(2, "r2")},
			calls: []ToolCall{{
				CallID: "c1", RequestID: "r1", ToolName: "Bash", Source: "response",
				ArgumentsTruncated: true, Result: "done", ResultRequestID: "r2",
			}},
			wantKind:    "arguments_truncated",
			wantVerdict: "gapped",
		},
		{
			name:  "result_truncated",
			turns: []auditTurn{okTurn(1, "r1"), okTurn(2, "r2")},
			calls: []ToolCall{{
				CallID: "c1", RequestID: "r1", ToolName: "Bash", Source: "response",
				ResultTruncated: true, Result: "done", ResultRequestID: "r2",
			}},
			wantKind:    "result_truncated",
			wantVerdict: "gapped",
		},
		{
			name:  "orphan_result",
			turns: []auditTurn{okTurn(1, "r1"), okTurn(2, "r2")},
			calls: []ToolCall{{
				CallID: "gemini:orphan:1", RequestID: "r1", ToolName: "",
				Result: "done", ResultRequestID: "r1", Source: "request",
			}},
			wantKind:    "orphan_result",
			wantVerdict: "gapped",
		},
		{
			name:  "missing_result",
			turns: []auditTurn{okTurn(1, "r1"), okTurn(2, "r2")},
			calls: []ToolCall{{
				CallID: "c1", RequestID: "r1", ToolName: "Bash", Source: "response",
			}},
			wantKind:    "missing_result",
			wantVerdict: "gapped",
		},
		{
			name: "tail_call_missing",
			turns: []auditTurn{
				{Turn: 1, RequestID: "r1", AuditState: "ok", FinishReason: "tool_calls"},
			},
			wantKind:    "tail_call_missing",
			wantVerdict: "gapped",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := buildConversationToolAudit(tc.turns, tc.calls, tc.truncatedTurns, tc.truncatedCalls)
			g, ok := findGap(out, tc.wantKind)
			if !ok {
				t.Fatalf("gaps %v missing kind %q", gapKinds(out), tc.wantKind)
			}
			if out.Completeness.Verdict != tc.wantVerdict {
				t.Fatalf("verdict = %q, want %q (gaps %v)", out.Completeness.Verdict, tc.wantVerdict, gapKinds(out))
			}
			if tc.name == "orphan_result" {
				if g.CallID != "gemini:orphan:1" {
					t.Fatalf("orphan gap = %+v", g)
				}
				c := callByID(t, out, "gemini:orphan:1")
				if !c.Orphan {
					t.Fatalf("orphan call not flagged: %+v", c)
				}
				if hasGapKind(out, "missing_result") || hasGapKind(out, "tail_call_missing") {
					t.Fatalf("orphan must not produce missing/tail gaps: %v", gapKinds(out))
				}
			}
			if tc.name == "legacy" && (g.Turn != 1 || g.RequestID != "r1") {
				t.Fatalf("legacy gap = %+v, want turn 1 / r1", g)
			}
		})
	}
}

func TestBuildConversationAuditVerdictRules(t *testing.T) {
	t.Run("all legacy unknown", func(t *testing.T) {
		out := buildConversationToolAudit([]auditTurn{
			{Turn: 1, RequestID: "r1", AuditState: ""},
			{Turn: 2, RequestID: "r2", AuditState: ""},
		}, nil, false, false)
		if out.Completeness.Verdict != "unknown" {
			t.Fatalf("verdict = %q, gaps %v", out.Completeness.Verdict, gapKinds(out))
		}
	})
	t.Run("legacy plus ok gapped", func(t *testing.T) {
		out := buildConversationToolAudit([]auditTurn{
			{Turn: 1, RequestID: "r1", AuditState: ""},
			okTurn(2, "r2"),
		}, nil, false, false)
		if out.Completeness.Verdict != "gapped" || !hasGapKind(out, "legacy") {
			t.Fatalf("verdict = %q gaps %v", out.Completeness.Verdict, gapKinds(out))
		}
	})
	t.Run("all off gapped", func(t *testing.T) {
		out := buildConversationToolAudit([]auditTurn{
			{Turn: 1, RequestID: "r1", AuditState: "off"},
		}, nil, false, false)
		if out.Completeness.Verdict != "gapped" {
			t.Fatalf("verdict = %q, gaps %v", out.Completeness.Verdict, gapKinds(out))
		}
	})
	t.Run("skipped only unknown", func(t *testing.T) {
		out := buildConversationToolAudit([]auditTurn{
			{Turn: 1, RequestID: "r1", AuditState: "skipped"},
		}, nil, false, false)
		if out.Completeness.Verdict != "unknown" {
			t.Fatalf("verdict = %q, gaps %v", out.Completeness.Verdict, gapKinds(out))
		}
		if out.Evidence.Turns != 0 || len(out.Completeness.Gaps) != 0 {
			t.Fatalf("skipped-only evidence/gaps = %+v %v", out.Evidence, out.Completeness.Gaps)
		}
	})
	t.Run("complete with heuristic caveat", func(t *testing.T) {
		out := buildConversationToolAudit([]auditTurn{okTurn(1, "r1"), okTurn(2, "r2")}, []ToolCall{{
			CallID: "c1", RequestID: "r1", ToolName: "Bash", Source: "response",
			Pairing: "heuristic", Result: "done", ResultRequestID: "r2",
		}}, false, false)
		if out.Completeness.Verdict != "complete" {
			t.Fatalf("verdict = %q gaps %v", out.Completeness.Verdict, gapKinds(out))
		}
		found := false
		for _, c := range out.Completeness.Caveats {
			if c == "heuristic_pairing" {
				found = true
			}
		}
		if !found {
			t.Fatalf("caveats = %v, want heuristic_pairing", out.Completeness.Caveats)
		}
	})
	t.Run("response call satisfies tail check", func(t *testing.T) {
		out := buildConversationToolAudit([]auditTurn{
			{Turn: 1, RequestID: "r1", AuditState: "ok", FinishReason: "tool_calls"},
		}, []ToolCall{{
			CallID: "c1", RequestID: "r1", ToolName: "Bash", Source: "response",
		}}, false, false)
		if hasGapKind(out, "tail_call_missing") {
			t.Fatalf("tail gap fired despite response call: %v", gapKinds(out))
		}
		if out.Completeness.Verdict != "complete" {
			t.Fatalf("verdict = %q gaps %v", out.Completeness.Verdict, gapKinds(out))
		}
	})
	t.Run("off tail does not fire", func(t *testing.T) {
		out := buildConversationToolAudit([]auditTurn{
			{Turn: 1, RequestID: "r1", AuditState: "off", FinishReason: "tool_calls"},
		}, nil, false, false)
		if hasGapKind(out, "tail_call_missing") {
			t.Fatalf("tail gap fired for off turn: %v", gapKinds(out))
		}
	})
	t.Run("legacy tail does not fire", func(t *testing.T) {
		out := buildConversationToolAudit([]auditTurn{
			{Turn: 1, RequestID: "r1", AuditState: "", FinishReason: "tool_calls"},
		}, nil, false, false)
		if hasGapKind(out, "tail_call_missing") {
			t.Fatalf("tail gap fired for legacy turn: %v", gapKinds(out))
		}
		if out.Completeness.Verdict != "unknown" {
			t.Fatalf("verdict = %q", out.Completeness.Verdict)
		}
	})
}

func TestBuildConversationAuditGapOrder(t *testing.T) {
	var turns []auditTurn
	for i := 1; i <= 10; i++ {
		turns = append(turns, okTurn(i, fmt.Sprintf("r%d", i)))
	}
	turns[9].AuditState = "off" // turnGap at turn 10
	calls := []ToolCall{{
		CallID: "c1", RequestID: "r2", ToolName: "Bash", Source: "response",
		ArgumentsTruncated: true, Result: "done", ResultRequestID: "r3",
	}}
	out := buildConversationToolAudit(turns, calls, true, false)
	if len(out.Completeness.Gaps) == 0 || out.Completeness.Gaps[0].Kind != "truncated_turns" {
		t.Fatalf("global gap must come first: %v", gapKinds(out))
	}
	idxTurn2, idxTurn10 := -1, -1
	for i, g := range out.Completeness.Gaps {
		switch g.Turn {
		case 2:
			if idxTurn2 < 0 {
				idxTurn2 = i
			}
		case 10:
			if idxTurn10 < 0 {
				idxTurn10 = i
			}
		}
	}
	if idxTurn2 < 0 || idxTurn10 < 0 || idxTurn2 > idxTurn10 {
		t.Fatalf("gaps out of turn order: idx turn2=%d turn10=%d gaps=%+v", idxTurn2, idxTurn10, out.Completeness.Gaps)
	}
}

func TestBuildConversationAuditBogusState(t *testing.T) {
	out := buildConversationToolAudit([]auditTurn{
		{Turn: 1, RequestID: "r1", AuditState: "weird"},
	}, nil, false, false)
	if out.Completeness.Verdict != "unknown" {
		t.Fatalf("bogus-only verdict = %q, want unknown (gaps %v)", out.Completeness.Verdict, gapKinds(out))
	}
	if !hasGapKind(out, "legacy") {
		t.Fatalf("bogus state should emit legacy gap: %v", gapKinds(out))
	}
	mixed := buildConversationToolAudit([]auditTurn{
		{Turn: 1, RequestID: "r1", AuditState: "weird"},
		okTurn(2, "r2"),
	}, nil, false, false)
	if mixed.Completeness.Verdict != "gapped" {
		t.Fatalf("bogus+ok verdict = %q, want gapped (gaps %v)", mixed.Completeness.Verdict, gapKinds(mixed))
	}
}

func TestBuildConversationAuditAttribution(t *testing.T) {
	turns := []auditTurn{
		okTurn(1, "r1"),
		{Turn: 2, RequestID: "r2", AuditState: "skipped"},
		okTurn(3, "r3"),
		{Turn: 4, RequestID: "r4", AuditState: "ok", Subagent: true},
		{Turn: 5, RequestID: "r5", AuditState: "ok", Subagent: true, AgentID: "ag1"},
		{Turn: 6, RequestID: "r6", AuditState: "ok", Subagent: true},
	}
	calls := []ToolCall{
		{CallID: "resp", RequestID: "r3", ToolName: "Bash", Source: "response", Result: "x", ResultRequestID: "r3"},
		{CallID: "reqPrev", RequestID: "r3", ToolName: "Edit", Source: "request", Result: "x", ResultRequestID: "r3"},
		{CallID: "reqNoPrev", RequestID: "r1", ToolName: "Read", Source: "request", Result: "x", ResultRequestID: "r1"},
		{CallID: "missingReq", RequestID: "gone", AgentID: "agX", ToolName: "Grep", Source: "request", Result: "x", ResultRequestID: "gone"},
		{CallID: "subReq", RequestID: "r6", ToolName: "Bash", Source: "request", Result: "x", ResultRequestID: "r6"},
		{CallID: "agentResp", RequestID: "r5", ToolName: "Bash", Source: "response", Result: "x", ResultRequestID: "r5"},
	}
	out := buildConversationToolAudit(turns, calls, false, false)

	if c := callByID(t, out, "resp"); c.OriginTurn != 3 || c.OriginRequestID != "r3" || c.OriginUnknown {
		t.Fatalf("resp attribution = %+v, want turn 3/r3", c)
	}
	if c := callByID(t, out, "reqPrev"); c.OriginTurn != 1 || c.OriginRequestID != "r1" {
		t.Fatalf("reqPrev attribution = %+v, want previous non-skipped turn 1/r1 (skipping T2)", c)
	}
	if c := callByID(t, out, "reqNoPrev"); !c.OriginUnknown || c.OriginTurn != 0 || c.OriginRequestID != "" {
		t.Fatalf("reqNoPrev attribution = %+v, want originUnknown turn 0", c)
	}
	if c := callByID(t, out, "missingReq"); !c.OriginUnknown || c.OriginTurn != 0 || c.OriginAgentID != "agX" {
		t.Fatalf("missingReq attribution = %+v, want originUnknown agent fallback agX", c)
	}
	if c := callByID(t, out, "subReq"); c.OriginTurn != 4 || c.OriginRequestID != "r4" || !c.OriginSubagent {
		t.Fatalf("subReq attribution = %+v, want subagent thread previous turn 4/r4", c)
	}
	if c := callByID(t, out, "agentResp"); c.OriginTurn != 5 || c.OriginAgentID != "ag1" || !c.OriginSubagent {
		t.Fatalf("agentResp attribution = %+v, want agent:ag1 turn 5", c)
	}
	found := false
	for _, caveat := range out.Completeness.Caveats {
		if caveat == "unknown_origin" {
			found = true
		}
	}
	if !found {
		t.Fatalf("caveats = %v, want unknown_origin", out.Completeness.Caveats)
	}
}

func TestBuildConversationAuditMissingResultPendingVsGap(t *testing.T) {
	out := buildConversationToolAudit(
		[]auditTurn{okTurn(1, "r1"), okTurn(2, "r2")},
		[]ToolCall{
			{CallID: "early", RequestID: "r1", ToolName: "Bash", Source: "response"},
			{CallID: "pending", RequestID: "r2", ToolName: "Bash", Source: "response"},
		}, false, false)
	var missing []string
	for _, g := range out.Completeness.Gaps {
		if g.Kind == "missing_result" {
			missing = append(missing, g.CallID)
		}
	}
	if len(missing) != 1 || missing[0] != "early" {
		t.Fatalf("missing_result callIDs = %v, want [early]; gaps=%v", missing, gapKinds(out))
	}
}

func TestBuildConversationAuditGeminiDedup(t *testing.T) {
	args := `{"cmd":"ls"}`
	mkTurns := func(n int) []auditTurn {
		turns := make([]auditTurn, n)
		for i := range turns {
			turns[i] = okTurn(i+1, fmt.Sprintf("r%d", i+1))
		}
		return turns
	}
	resp := func(req string) ToolCall {
		return ToolCall{
			CallID: "gemini:resp:Bash:1", RequestID: req, ToolName: "Bash", Arguments: args,
			Source: "response", Pairing: "heuristic",
		}
	}
	cand := func(id, req string) ToolCall {
		return ToolCall{
			CallID: id, RequestID: req, ToolName: "Bash", Arguments: args,
			Source: "request", Pairing: "heuristic", Result: "done", ResultRequestID: req,
		}
	}

	t.Run("merges immediate next request row", func(t *testing.T) {
		out := buildConversationToolAudit(mkTurns(3), []ToolCall{resp("r1"), cand("gemini:abc:1", "r2")}, false, false)
		if len(out.Calls) != 1 {
			t.Fatalf("calls = %+v, want merged single row", out.Calls)
		}
		c := out.Calls[0]
		if c.CallID != "gemini:resp:Bash:1" || c.Result != "done" || c.ResultRequestID != "r2" {
			t.Fatalf("merged call = %+v", c)
		}
		if c.OriginTurn != 1 {
			t.Fatalf("merged origin = %+v, want turn 1", c)
		}
		found := false
		for _, caveat := range out.Completeness.Caveats {
			if caveat == "heuristic_pairing" {
				found = true
			}
		}
		if !found {
			t.Fatalf("caveats = %v, want heuristic_pairing", out.Completeness.Caveats)
		}
		if hasGapKind(out, "missing_result") {
			t.Fatalf("merged call should not be missing result: %v", gapKinds(out))
		}
	})
	t.Run("legacy empty source merges by prefix", func(t *testing.T) {
		r := resp("r1")
		r.Source = ""
		c := cand("gemini:abc:1", "r2")
		c.Source = ""
		out := buildConversationToolAudit(mkTurns(3), []ToolCall{r, c}, false, false)
		if len(out.Calls) != 1 || out.Calls[0].Result != "done" || out.Calls[0].OriginTurn != 1 {
			t.Fatalf("legacy merged calls = %+v", out.Calls)
		}
	})
	t.Run("non-adjacent not merged", func(t *testing.T) {
		out := buildConversationToolAudit(mkTurns(3), []ToolCall{resp("r1"), cand("gemini:abc:1", "r3")}, false, false)
		if len(out.Calls) != 2 {
			t.Fatalf("calls = %+v, want 2 unmerged", out.Calls)
		}
	})
	t.Run("arguments mismatch not merged", func(t *testing.T) {
		c := cand("gemini:abc:1", "r2")
		c.Arguments = `{"cmd":"pwd"}`
		out := buildConversationToolAudit(mkTurns(3), []ToolCall{resp("r1"), c}, false, false)
		if len(out.Calls) != 2 {
			t.Fatalf("calls = %+v, want 2 unmerged", out.Calls)
		}
	})
	t.Run("duplicate name and args FIFO", func(t *testing.T) {
		r1 := resp("r1")
		r2 := resp("r2")
		r2.CallID = "gemini:resp:Bash:2"
		c1 := cand("gemini:a:1", "r2")
		c1.Result = "first"
		c1.ResultRequestID = "r2"
		c2 := cand("gemini:b:1", "r3")
		c2.Result = "second"
		c2.ResultRequestID = "r3"
		out := buildConversationToolAudit(mkTurns(4), []ToolCall{r1, r2, c1, c2}, false, false)
		if len(out.Calls) != 2 {
			t.Fatalf("calls = %+v, want 2 merged rows", out.Calls)
		}
		if got := callByID(t, out, "gemini:resp:Bash:1"); got.Result != "first" {
			t.Fatalf("first merged result = %+v", got)
		}
		if got := callByID(t, out, "gemini:resp:Bash:2"); got.Result != "second" {
			t.Fatalf("second merged result = %+v", got)
		}
	})
	t.Run("orphan prefix not merged", func(t *testing.T) {
		c := cand("gemini:orphan:x", "r2")
		out := buildConversationToolAudit(mkTurns(3), []ToolCall{resp("r1"), c}, false, false)
		if len(out.Calls) != 2 {
			t.Fatalf("calls = %+v, want orphan-prefix row unmerged", out.Calls)
		}
		if got := callByID(t, out, "gemini:resp:Bash:1"); got.Result != "" {
			t.Fatalf("response row wrongly merged: %+v", got)
		}
	})
}

func TestBuildConversationAuditEvidence(t *testing.T) {
	turns := []auditTurn{
		{Turn: 1, RequestID: "r1", AuditState: "ok", HasCapture: true, HasBody: true, CaptureOrigin: "rule", SSERetention: "first_last", TruncatedFields: "requestOriginal"},
		{Turn: 2, RequestID: "r2", AuditState: "ok", HasCapture: true, HasBody: false, CaptureOrigin: ""},
		okTurn(3, "r3"),
		{Turn: 4, RequestID: "r4", AuditState: "skipped", HasCapture: true, HasBody: true, CaptureOrigin: "rule", SSERetention: "first_last", TruncatedFields: "x"},
	}
	out := buildConversationToolAudit(turns, nil, false, false)
	want := ToolAuditEvidence{Turns: 3, Captured: 2, BodyCaptured: 1, HeaderOnly: 1, Missing: 1, Legacy: 1, SSEFirstLast: 1, Truncated: 1}
	if out.Evidence != want {
		t.Fatalf("evidence = %+v, want %+v", out.Evidence, want)
	}
}

func TestToolAuditConversationStore(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

	seed := func(reqs []Request) {
		t.Helper()
		for _, r := range reqs {
			if err := s.Insert(ctx, r); err != nil {
				t.Fatal(err)
			}
		}
	}
	seed([]Request{
		{ID: "r1", SID: "r1", TS: base, Provider: "p1", Model: "m", Status: 200, ConversationID: "conv-audit", ToolAuditState: "ok", FinishReason: "tool_calls"},
		{ID: "r2", SID: "r2", TS: base.Add(time.Minute), Provider: "p1", Model: "m", Status: 200, ConversationID: "conv-audit", ToolAuditState: "ok"},
	})
	if err := s.PutCapture(ctx, "r1", &capture.Capture{
		RequestOriginal: "body", Origin: "rule", SSERetention: "first_last",
		TruncatedFields: []string{"requestOriginal"}, CreatedAt: base,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutCapture(ctx, "r2", &capture.Capture{CreatedAt: base}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutToolCalls(ctx, []ToolCall{
		{Scope: "conv-audit", CallID: "c1", RequestID: "r1", ConversationID: "conv-audit", ToolName: "Bash", Source: "response", Result: "done", ResultRequestID: "r2", TS: base},
		{Scope: "conv-audit", CallID: "c2", RequestID: "r1", ConversationID: "conv-audit", ToolName: "Read", Source: "response", Result: "done", ResultRequestID: "r2", TS: base},
		{Scope: "conv-audit", CallID: "c3", RequestID: "r1", ConversationID: "conv-audit", ToolName: "Grep", Source: "response", Result: "done", ResultRequestID: "r2", TS: base},
	}); err != nil {
		t.Fatal(err)
	}

	out, err := s.ToolAuditConversation(ctx, "conv-audit", 100)
	if err != nil {
		t.Fatal(err)
	}
	if out == nil {
		t.Fatal("ToolAuditConversation returned nil")
	}
	if out.Completeness.Verdict != "complete" {
		t.Fatalf("verdict = %q gaps %v", out.Completeness.Verdict, gapKinds(*out))
	}
	if len(out.Calls) != 3 || out.Calls[0].OriginTurn != 1 || out.Calls[0].OriginRequestID != "r1" {
		t.Fatalf("calls = %+v", out.Calls)
	}
	wantEv := ToolAuditEvidence{Turns: 2, Captured: 2, BodyCaptured: 1, HeaderOnly: 1, Missing: 0, Legacy: 1, SSEFirstLast: 1, Truncated: 1}
	if out.Evidence != wantEv {
		t.Fatalf("evidence = %+v, want %+v", out.Evidence, wantEv)
	}

	limited, err := s.ToolAuditConversation(ctx, "conv-audit", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !limited.TruncatedCalls || len(limited.Calls) != 2 || !hasGapKind(*limited, "truncated_calls") {
		t.Fatalf("limited = %+v gaps %v", limited, gapKinds(*limited))
	}
	if limited.Completeness.Verdict != "gapped" {
		t.Fatalf("limited verdict = %q", limited.Completeness.Verdict)
	}

	unknown, err := s.ToolAuditConversation(ctx, "no-such-conv", 100)
	if err != nil {
		t.Fatal(err)
	}
	if unknown == nil || unknown.Calls == nil || len(unknown.Calls) != 0 ||
		unknown.Completeness.Gaps == nil || len(unknown.Completeness.Gaps) != 0 ||
		unknown.Completeness.Verdict != "unknown" || unknown.Evidence != (ToolAuditEvidence{}) {
		t.Fatalf("unknown = %+v", unknown)
	}

	// >1000 turns: seed directly in one transaction, keep first 1000.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO requests (request_id, seq, sid, ts, model, provider, conversation_id, status, tool_audit_state) VALUES (?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1005; i++ {
		id := fmt.Sprintf("huge-%04d", i)
		if _, err := stmt.ExecContext(ctx, id, i+5000, id, base.Add(time.Duration(i)*time.Second).UnixMilli(), "m1", "p1", "conv-huge-audit", 200, "ok"); err != nil {
			t.Fatal(err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	huge, err := s.ToolAuditConversation(ctx, "conv-huge-audit", 100)
	if err != nil {
		t.Fatal(err)
	}
	if huge.Evidence.Turns != 1000 || !hasGapKind(*huge, "truncated_turns") {
		t.Fatalf("huge evidence=%+v gaps=%v", huge.Evidence, gapKinds(*huge))
	}
}

func TestToolAuditConversationJSONShape(t *testing.T) {
	out := buildConversationToolAudit(nil, nil, false, false)
	if out.Calls == nil || out.Completeness.Gaps == nil {
		t.Fatalf("empty audit has nil slices: %+v", out)
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"calls":[]`) {
		t.Fatalf("calls shape = %s", s)
	}
	if !strings.Contains(s, `"gaps":[]`) {
		t.Fatalf("gaps shape = %s", s)
	}
	if strings.Contains(s, "null") {
		t.Fatalf("json contains null slice: %s", s)
	}
	// Optional attribution fields omitted when zero.
	b, err = json.Marshal(ConversationToolAudit{Calls: []ToolChainCall{{ToolCall: ToolCall{CallID: "c1"}}}, Completeness: ToolAuditCompleteness{Verdict: "unknown", Gaps: []ToolAuditGap{}}})
	if err != nil {
		t.Fatal(err)
	}
	s = string(b)
	for _, key := range []string{`"originTurn"`, `"originRequestId"`, `"orphan"`, `"originUnknown"`} {
		if strings.Contains(s, key) {
			t.Fatalf("optional key %s leaked: %s", key, s)
		}
	}
	// Evidence camelCase, including sseFirstLast.
	b, err = json.Marshal(ToolAuditEvidence{Turns: 2, SSEFirstLast: 3})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"sseFirstLast":3`) || !strings.Contains(string(b), `"turns":2`) {
		t.Fatalf("evidence json = %s", b)
	}
}
