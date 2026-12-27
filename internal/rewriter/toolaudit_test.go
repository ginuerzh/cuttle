package rewriter

import (
	"context"
	"testing"

	"github.com/ginuerzh/llm-api-converter/engine"
	corerewriter "github.com/go-gost/core/rewriter"
	xctx "github.com/go-gost/x/ctx"

	"github.com/ginuerzh/cuttle/internal/toolaudit"
)

func (s *sinkStub) ToolCollector(_ string, _ int) *toolaudit.Collector { return &s.collector }

func (s *sinkStub) AddToolAudit(_ string, f toolaudit.Facts) {
	s.auditFacts = append(s.auditFacts, f)
}

func (s *sinkStub) AddToolAuditState(_ string, state string) {
	s.auditStates = append(s.auditStates, state)
}

func (s *sinkStub) AddUsageDetails(_ string, cacheWrite, reasoning int) {
	if cacheWrite > s.usageCW {
		s.usageCW = cacheWrite
	}
	if reasoning > s.usageReasoning {
		s.usageReasoning = reasoning
	}
}

func (s *sinkStub) HasToolAuditCall(scope, callID string) bool {
	return s.seenCalls[scope+"\x00"+callID]
}

func (s *sinkStub) HasToolAuditResult(scope, callID string) bool {
	return s.seenResults[scope+"\x00"+callID]
}

func (s *sinkStub) MarkToolAuditCall(scope, callID string) {
	if s.seenCalls == nil {
		s.seenCalls = map[string]bool{}
	}
	s.seenCalls[scope+"\x00"+callID] = true
}

func (s *sinkStub) MarkToolAuditResult(scope, callID string) {
	if s.seenResults == nil {
		s.seenResults = map[string]bool{}
	}
	s.seenResults[scope+"\x00"+callID] = true
}

func auditMeta(sid, direction, uri, phase string) corerewriter.RewriteOption {
	md := map[string]any{"sid": sid, "direction": direction, "uri": uri}
	if phase != "" {
		md["sse_phase"] = phase
	}
	return corerewriter.MetadataRewriteOption(md)
}

func TestRewriteToolAuditRequest(t *testing.T) {
	sink := &sinkStub{}
	rw := New(engine.New(engine.Options{}), Options{Sink: sink, ToolAudit: true, Protocol: "anthropic"})
	body := []byte(`{"system":"you are helpful","max_tokens":64,"messages":[
		{"role":"user","content":[{"type":"text","text":"run ls"}]},
		{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"bash","input":{"cmd":"ls"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}
	]}`)
	if _, err := rw.Rewrite(context.Background(), body, auditMeta("s1", "request", "/v1/messages", "")); err != nil {
		t.Fatal(err)
	}
	if len(sink.auditFacts) != 1 {
		t.Fatalf("audit facts = %d, want 1", len(sink.auditFacts))
	}
	f := sink.auditFacts[0]
	if len(f.Calls) != 1 || f.Calls[0].CallID != "toolu_1" || len(f.Results) != 1 || f.Results[0].Result != "ok" {
		t.Fatalf("facts = %+v", f)
	}
	if f.GenParams == "" || f.ContentCounts == "" || f.SystemSHA256 == "" {
		t.Fatalf("missing extracts: %+v", f)
	}
}

func TestRewriteToolAuditDisabled(t *testing.T) {
	sink := &sinkStub{}
	rw := New(engine.New(engine.Options{}), Options{Sink: sink, ToolAudit: false, Protocol: "anthropic"})
	body := []byte(`{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"bash","input":{}}]}]}`)
	if _, err := rw.Rewrite(context.Background(), body, auditMeta("s1", "request", "/v1/messages", "")); err != nil {
		t.Fatal(err)
	}
	if len(sink.auditFacts) != 0 {
		t.Fatalf("audit facts = %+v, want none", sink.auditFacts)
	}
}

func TestRewriteToolAuditFiltersSeen(t *testing.T) {
	sink := &sinkStub{seenCalls: map[string]bool{"conv1\x00toolu_1": true}}
	rw := New(engine.New(engine.Options{}), Options{Sink: sink, ToolAudit: true, Protocol: "anthropic"})
	body := []byte(`{"messages":[
		{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"bash","input":{}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}
	]}`)
	ctx := xctx.ContextWithClientID(context.Background(), xctx.ClientID("cuttle:conv1"))
	if _, err := rw.Rewrite(ctx, body, auditMeta("s1", "request", "/v1/messages", "")); err != nil {
		t.Fatal(err)
	}
	if len(sink.auditFacts) != 1 {
		t.Fatalf("audit facts = %d, want 1 (result only)", len(sink.auditFacts))
	}
	if len(sink.auditFacts[0].Calls) != 0 || len(sink.auditFacts[0].Results) != 1 {
		t.Fatalf("facts = %+v", sink.auditFacts[0])
	}
}

func TestRewriteToolAuditConversationlessSkipsSeenCheck(t *testing.T) {
	sink := &sinkStub{seenCalls: map[string]bool{"req:s1\x00toolu_1": true}}
	rw := New(engine.New(engine.Options{}), Options{Sink: sink, ToolAudit: true, Protocol: "anthropic"})
	body := []byte(`{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"bash","input":{}}]}]}`)
	if _, err := rw.Rewrite(context.Background(), body, auditMeta("s1", "request", "/v1/messages", "")); err != nil {
		t.Fatal(err)
	}
	if len(sink.auditFacts) != 1 || len(sink.auditFacts[0].Calls) != 1 {
		t.Fatalf("audit facts = %+v, want the unfiltered call", sink.auditFacts)
	}
}

func TestRewriteToolAuditCountTokensSkipped(t *testing.T) {
	sink := &sinkStub{}
	rw := New(engine.New(engine.Options{}), Options{Sink: sink, ToolAudit: true, Protocol: "anthropic"})
	body := []byte(`{"max_tokens":1,"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"bash","input":{}}]}]}`)
	if _, err := rw.Rewrite(context.Background(), body, auditMeta("s1", "request", "/v1/messages/count_tokens", "")); err != nil {
		t.Fatal(err)
	}
	if len(sink.auditFacts) != 0 {
		t.Fatalf("count_tokens audit facts = %+v", sink.auditFacts)
	}
}

func TestRewriteToolAuditResponseNonStream(t *testing.T) {
	sink := &sinkStub{}
	rw := New(engine.New(engine.Options{}), Options{Sink: sink, ToolAudit: true, Protocol: "anthropic"})
	body := []byte(`{"content":[{"type":"tool_use","id":"toolu_1","name":"bash","input":{"cmd":"ls"}}],"usage":{"cache_creation_input_tokens":7}}`)
	if _, err := rw.Rewrite(context.Background(), body, auditMeta("s1", "response", "/v1/messages", "")); err != nil {
		t.Fatal(err)
	}
	calls, evidence := sink.collector.Finish()
	if evidence.Coverage != "complete" || len(calls) != 1 || calls[0].CallID != "toolu_1" {
		t.Fatalf("response calls = %+v evidence=%+v", calls, evidence)
	}
	if sink.usageCW != 7 {
		t.Fatalf("usage cache write = %d, want 7", sink.usageCW)
	}
}

func TestRewriteToolAuditResponseCompletedEvent(t *testing.T) {
	sink := &sinkStub{}
	rw := New(engine.New(engine.Options{}), Options{Sink: sink, ToolAudit: true, Protocol: "anthropic"})
	body := []byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"output\":[{\"type\":\"function_call\",\"call_id\":\"call_1\",\"name\":\"bash\",\"arguments\":\"{}\"}],\"usage\":{\"output_tokens_details\":{\"reasoning_tokens\":9}}}}\n\n")
	if _, err := rw.Rewrite(context.Background(), body, auditMeta("s1", "response", "/v1/responses", "event")); err != nil {
		t.Fatal(err)
	}
	calls, evidence := sink.collector.Finish()
	if evidence.Coverage != "complete" || len(calls) != 1 {
		t.Fatalf("response calls = %+v evidence=%+v", calls, evidence)
	}
	if sink.usageReasoning != 9 {
		t.Fatalf("usage reasoning = %d, want 9", sink.usageReasoning)
	}
}

func TestRewriteToolAuditState(t *testing.T) {
	tests := []struct {
		name       string
		toolAudit  bool
		direction  string
		uri        string
		body       []byte
		wantStates []string
	}{
		{"enabled request", true, "request", "/v1/messages", []byte(`{"messages":[]}`), []string{toolaudit.AuditStateOK}},
		{"disabled request", false, "request", "/v1/messages", []byte(`{"messages":[]}`), []string{toolaudit.AuditStateOff}},
		{"count tokens skipped", true, "request", "/v1/messages/count_tokens?beta=true", []byte(`{"messages":[]}`), []string{toolaudit.AuditStateSkipped}},
		{"response direction", true, "response", "/v1/messages", []byte(`{}`), nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sink := &sinkStub{}
			rw := New(engine.New(engine.Options{}), Options{Sink: sink, ToolAudit: tc.toolAudit, Protocol: "anthropic"})
			if _, err := rw.Rewrite(context.Background(), tc.body, auditMeta("s1", tc.direction, tc.uri, "")); err != nil {
				t.Fatal(err)
			}
			if len(sink.auditStates) != len(tc.wantStates) {
				t.Fatalf("audit states = %v, want %v", sink.auditStates, tc.wantStates)
			}
			for i := range tc.wantStates {
				if sink.auditStates[i] != tc.wantStates[i] {
					t.Fatalf("audit states = %v, want %v", sink.auditStates, tc.wantStates)
				}
			}
		})
	}
}

func TestRewriteToolAuditStopReasonAloneDoesNotInventCall(t *testing.T) {
	sink := &sinkStub{}
	rw := New(engine.New(engine.Options{}), Options{Sink: sink, ToolAudit: true, Protocol: "anthropic"})
	body := []byte(`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}`)
	if _, err := rw.Rewrite(context.Background(), body, auditMeta("s1", "response", "/v1/messages", "event")); err != nil {
		t.Fatal(err)
	}
	if calls, _ := sink.collector.Finish(); len(calls) != 0 || len(sink.auditFacts) != 0 {
		t.Fatalf("audit facts = %+v, want none", sink.auditFacts)
	}
}
