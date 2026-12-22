package rewriter

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestStripSafeguardsField(t *testing.T) {
	in := []byte(`{"model":"deepseek-chat","safeguards":{"classifier_context":{"permission_mode":"auto"}},"messages":[{"role":"user","content":"hi"}]}`)
	out, ok := stripSafeguardsField(in)
	if !ok {
		t.Fatal("expected ok=true when safeguards field is present")
	}
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("invalid json output: %v", err)
	}
	if _, exists := parsed["safeguards"]; exists {
		t.Fatalf("safeguards field was not removed: %s", out)
	}
	if parsed["model"] != "deepseek-chat" {
		t.Fatalf("unexpected model: %v", parsed["model"])
	}

	unchanged := []byte(`{"model":"deepseek-chat","messages":[]}`)
	if got, ok := stripSafeguardsField(unchanged); ok || string(got) != string(unchanged) {
		t.Fatalf("expected unchanged body when safeguards absent, got ok=%v body=%s", ok, got)
	}

	nonJSON := []byte(`not-json`)
	if _, ok := stripSafeguardsField(nonJSON); ok {
		t.Fatal("expected ok=false for non-JSON body")
	}
}

func TestStripAnthropicBetaToken(t *testing.T) {
	got, changed := stripAnthropicBetaToken("interleaved-thinking-2025-05-14, dangerous-tool-use-2026-09-03, fine-grained-tool-streaming-2025-05-14", DangerousToolUseBeta)
	if !changed {
		t.Fatal("expected changed=true")
	}
	want := "interleaved-thinking-2025-05-14,fine-grained-tool-streaming-2025-05-14"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	only, changed := stripAnthropicBetaToken("dangerous-tool-use-2026-09-03", DangerousToolUseBeta)
	if !changed || only != "" {
		t.Fatalf("expected empty string and changed=true, got %q changed=%v", only, changed)
	}

	untouched, changed := stripAnthropicBetaToken("prompt-caching-2024-07-31", DangerousToolUseBeta)
	if changed || untouched != "prompt-caching-2024-07-31" {
		t.Fatalf("expected untouched header, got %q changed=%v", untouched, changed)
	}
}

func TestSafeguardsStripRewriter_RemovesOnlyTargetToken(t *testing.T) {
	rw := &SafeguardsStripRewriter{}
	raw := "Content-Type: application/json\r\nAnthropic-Beta: prompt-caching-2024-07-31, dangerous-tool-use-2026-09-03\r\n\r\n"

	out, err := rw.Rewrite(context.Background(), []byte(raw))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if strings.Contains(s, DangerousToolUseBeta) {
		t.Fatalf("target beta token was not stripped: %q", s)
	}
	if !strings.Contains(s, "prompt-caching-2024-07-31") {
		t.Fatalf("unrelated beta token was lost: %q", s)
	}
}

func TestSafeguardsStripRewriter_DeletesHeaderWhenEmpty(t *testing.T) {
	rw := &SafeguardsStripRewriter{}
	raw := "Content-Type: application/json\r\nAnthropic-Beta: dangerous-tool-use-2026-09-03\r\n\r\n"

	out, err := rw.Rewrite(context.Background(), []byte(raw))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(strings.ToLower(string(out)), "anthropic-beta") {
		t.Fatalf("empty Anthropic-Beta header should be deleted: %q", string(out))
	}
}
