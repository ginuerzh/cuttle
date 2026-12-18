package stats

import (
	"testing"
	"time"

	"github.com/ginuerzh/llm-api-converter/engine"

	"github.com/ginuerzh/cuttle/internal/toolaudit"
)

func TestFactsNormalizesAnthropicInputTokens(t *testing.T) {
	f := NewFacts()
	f.Add("sid", "p", "anthropic", engine.Result{
		InputTokens: 260, OutputTokens: 5, CachedTokens: 161280,
	})
	fact, ok := f.Take("sid")
	if !ok {
		t.Fatal("fact not found")
	}
	if fact.InputTokens != 161540 {
		t.Fatalf("input tokens = %d, want 161540 (fresh 260 + cached 161280)", fact.InputTokens)
	}
	if fact.CachedTokens != 161280 {
		t.Fatalf("cached tokens = %d, want 161280", fact.CachedTokens)
	}
}

func TestFactsKeepsOpenAIInputTokens(t *testing.T) {
	f := NewFacts()
	f.Add("sid", "p", "chat", engine.Result{
		InputTokens: 1000, CachedTokens: 800,
	})
	fact, ok := f.Take("sid")
	if !ok {
		t.Fatal("fact not found")
	}
	if fact.InputTokens != 1000 {
		t.Fatalf("input tokens = %d, want 1000; cached tokens are already included", fact.InputTokens)
	}
}
func TestMarkFirstResponseKeepsFirstTimestamp(t *testing.T) {
	f := NewFacts()
	first := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	f.MarkFirstResponse("sid", first)
	f.MarkFirstResponse("sid", first.Add(time.Second))

	fact, ok := f.Take("sid")
	if !ok || !fact.FirstResponseAt.Equal(first) {
		t.Fatalf("first response = %v, want %v", fact.FirstResponseAt, first)
	}
}

func TestFactsConversationTitle(t *testing.T) {
	f := NewFacts()
	if f.HasConversationTitle("s1") {
		t.Fatal("expected false before AddConversationTitle")
	}
	f.AddConversationTitle("s1", "Initial title")
	if !f.HasConversationTitle("s1") {
		t.Fatal("expected true after AddConversationTitle")
	}
	// Idempotent on retry: second non-empty title must not overwrite.
	f.AddConversationTitle("s1", "Retry title")
	fact, ok := f.Take("s1")
	if !ok || fact.ConversationTitle != "Initial title" {
		t.Fatalf("Take = (%+v, %v), want Initial title", fact, ok)
	}

	if f.IsConversationTitled("conv-1") {
		t.Fatal("expected false before MarkConversationTitled")
	}
	f.MarkConversationTitled("conv-1")
	if !f.IsConversationTitled("conv-1") {
		t.Fatal("expected true after MarkConversationTitled")
	}
}

func TestAddToolAuditStatePrecedence(t *testing.T) {
	tests := []struct {
		name string
		adds []string
		want string
	}{
		{"off then ok", []string{toolaudit.AuditStateOff, toolaudit.AuditStateOK}, toolaudit.AuditStateOK},
		{"ok then off", []string{toolaudit.AuditStateOK, toolaudit.AuditStateOff}, toolaudit.AuditStateOK},
		{"ok then skipped", []string{toolaudit.AuditStateOK, toolaudit.AuditStateSkipped}, toolaudit.AuditStateOK},
		{"empty ignored", []string{""}, toolaudit.AuditStateUnknown},
		{"empty after ok", []string{toolaudit.AuditStateOK, ""}, toolaudit.AuditStateOK},
		{"skipped then off", []string{toolaudit.AuditStateSkipped, toolaudit.AuditStateOff}, toolaudit.AuditStateSkipped},
		{"off then skipped", []string{toolaudit.AuditStateOff, toolaudit.AuditStateSkipped}, toolaudit.AuditStateSkipped},
		{"unavailable then off", []string{toolaudit.AuditStateUnavailable, toolaudit.AuditStateOff}, toolaudit.AuditStateOff},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := NewFacts()
			for _, s := range tc.adds {
				f.AddToolAuditState("s1", s)
			}
			fact, _ := f.Take("s1")
			if fact.ToolAuditState != tc.want {
				t.Fatalf("ToolAuditState = %q, want %q", fact.ToolAuditState, tc.want)
			}
		})
	}
}

func TestFactsToolAuditMergeAndSets(t *testing.T) {
	f := NewFacts()
	f.AddToolAudit("s1", toolaudit.Facts{
		Calls:         []toolaudit.Call{{CallID: "c1", ToolName: "bash", Arguments: "{}"}},
		GenParams:     `{"maxTokens":10}`,
		ContentCounts: `{"textBlocks":1}`,
		SystemSHA256:  "abc",
		SystemTokens:  7,
	})
	f.AddToolAudit("s1", toolaudit.Facts{
		Calls:   []toolaudit.Call{{CallID: "c1", Arguments: "{\"x\":1}"}, {CallID: "c2", ToolName: "read", Arguments: "{}"}},
		Results: []toolaudit.Result{{CallID: "c1", Result: "ok", IsError: true}},
	})
	f.AddUsageDetails("s1", 5, 3)
	f.AddUsageDetails("s1", 2, 8)
	fact, ok := f.Take("s1")
	if !ok {
		t.Fatal("fact missing")
	}
	if len(fact.ToolCalls) != 2 || fact.ToolCalls[0].ToolName != "bash" || fact.ToolCalls[0].Arguments != "{}" {
		t.Fatalf("tool calls = %+v", fact.ToolCalls)
	}
	if len(fact.ToolResults) != 1 || fact.ToolResults[0].IsError != true {
		t.Fatalf("tool results = %+v", fact.ToolResults)
	}
	if fact.GenParams != `{"maxTokens":10}` || fact.ContentCounts != `{"textBlocks":1}` || fact.SystemSHA256 != "abc" || fact.SystemTokens != 7 {
		t.Fatalf("extracts = %+v", fact)
	}
	if fact.CacheWriteTokens != 5 || fact.ReasoningTokens != 8 {
		t.Fatalf("usage details = cw %d r %d", fact.CacheWriteTokens, fact.ReasoningTokens)
	}

	if f.HasToolAuditCall("conv", "c1") || f.HasToolAuditResult("conv", "c1") {
		t.Fatal("unexpected seen before Mark")
	}
	f.MarkToolAuditCall("conv", "c1")
	f.MarkToolAuditResult("conv", "c1")
	if !f.HasToolAuditCall("conv", "c1") || !f.HasToolAuditResult("conv", "c1") {
		t.Fatal("not seen after Mark")
	}
	if f.HasToolAuditCall("other", "c1") {
		t.Fatal("scope leaked across conversations")
	}
}
