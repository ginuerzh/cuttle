package rewriter

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	corerewriter "github.com/go-gost/core/rewriter"
	xctx "github.com/go-gost/x/ctx"

	"github.com/ginuerzh/llm-api-converter/engine"
)

func TestExtractConversationTitle_Protocols(t *testing.T) {
	t.Run("Anthropic string content", func(t *testing.T) {
		body := `{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"  Fix the   SQLite lock timeout\nin store.go  "}]}`
		got := extractConversationTitle("/v1/messages", []byte(body))
		if got != "Fix the SQLite lock timeout in store.go" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("Anthropic block array skips XML noise and picks next text block", func(t *testing.T) {
		body := `{"messages":[{"role":"user","content":[
			{"type":"text","text":"<system-reminder>internal context</system-reminder>"},
			{"type":"text","text":"<ide_opened_file>foo.go</ide_opened_file>\nRefactor session identity helper"}
		]}]}`
		got := extractConversationTitle("/v1/messages", []byte(body))
		if got != "Refactor session identity helper" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("OpenAI Chat skips system message and uses first user message", func(t *testing.T) {
		body := `{"messages":[{"role":"system","content":"You are helpful."},{"role":"user","content":"Add breakdown endpoint"},{"role":"user","content":"Second turn"}]}`
		got := extractConversationTitle("/v1/chat/completions", []byte(body))
		if got != "Add breakdown endpoint" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("OpenAI Responses string and array input", func(t *testing.T) {
		gotStr := extractConversationTitle("/v1/responses", []byte(`{"input":"Explain Go slices"}`))
		if gotStr != "Explain Go slices" {
			t.Fatalf("string input got %q", gotStr)
		}
		gotArr := extractConversationTitle("/v1/responses", []byte(`{"input":[{"role":"user","content":[{"type":"input_text","text":"Debug sticky routing"}]}]}`))
		if gotArr != "Debug sticky routing" {
			t.Fatalf("array input got %q", gotArr)
		}
	})

	t.Run("Gemini contents", func(t *testing.T) {
		body := `{"contents":[{"role":"user","parts":[{"text":"Summarize the diff"}]}]}`
		got := extractConversationTitle("/v1beta/models/gemini-2.5-pro:generateContent", []byte(body))
		if got != "Summarize the diff" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("skips count_tokens and noise-only bodies", func(t *testing.T) {
		body := `{"messages":[{"role":"user","content":"Hello"}]}`
		if got := extractConversationTitle("/v1/messages/count_tokens", []byte(body)); got != "" {
			t.Fatalf("count_tokens got %q, want empty", got)
		}
		noise := `{"messages":[{"role":"user","content":"<system-reminder>only noise</system-reminder><command-name>/clear</command-name>"}]}`
		if got := extractConversationTitle("/v1/messages", []byte(noise)); got != "" {
			t.Fatalf("noise-only got %q, want empty", got)
		}
	})
}

func TestExtractConversationTitle_RedactionAndTruncation(t *testing.T) {
	body := `{"messages":[{"role":"user","content":"Test Bearer eyJhbGciOiJIUzI1NiJ9.abc with sk-proj-1234567890abcdef and ghp_abcdef1234567890 and AIzaSyA1234567890abcdefghij"}]}`
	got := extractConversationTitle("/v1/messages", []byte(body))
	for _, secret := range []string{"eyJhbGci", "sk-proj-", "ghp_", "AIzaSyA"} {
		if strings.Contains(got, secret) {
			t.Fatalf("secret %q leaked in %q", secret, got)
		}
	}
	if !strings.Contains(got, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in %q", got)
	}

	longCN := strings.Repeat("多轮对话主题测试", 30) // 240 runes
	gotCN := extractConversationTitle("/v1/messages", []byte(`{"messages":[{"role":"user","content":"`+longCN+`"}]}`))
	if rc := utf8.RuneCountInString(gotCN); rc != maxConversationTitleRunes {
		t.Fatalf("rune count = %d, want %d (%q)", rc, maxConversationTitleRunes, gotCN)
	}
	if !strings.HasSuffix(gotCN, "…") {
		t.Fatalf("expected ellipsis suffix, got %q", gotCN)
	}
}

func TestRewriter_ConversationTitleOptionAndIdempotency(t *testing.T) {
	sink := &sinkStub{}
	rw := New(engine.New(engine.Options{}), Options{
		Protocol:          "chat",
		ConversationTitle: true,
		Sink:              sink,
	})
	body := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"First attempt title"}]}`)
	meta := map[string]any{"sid": "s1", "direction": "request", "uri": "/v1/chat/completions"}
	if _, err := rw.Rewrite(context.Background(), body, corerewriter.MetadataRewriteOption(meta)); err != nil {
		t.Fatalf("Rewrite 1: %v", err)
	}
	if sink.title != "First attempt title" {
		t.Fatalf("title = %q, want First attempt title", sink.title)
	}
	// Retry on same sid must not overwrite.
	body2 := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"Retry title"}]}`)
	if _, err := rw.Rewrite(context.Background(), body2, corerewriter.MetadataRewriteOption(meta)); err != nil {
		t.Fatalf("Rewrite 2: %v", err)
	}
	if sink.title != "First attempt title" {
		t.Fatalf("title after retry = %q, want First attempt title", sink.title)
	}

	// Disabled option skips extraction.
	sinkOff := &sinkStub{}
	rwOff := New(engine.New(engine.Options{}), Options{
		Protocol:          "chat",
		ConversationTitle: false,
		Sink:              sinkOff,
	})
	if _, err := rwOff.Rewrite(context.Background(), body, corerewriter.MetadataRewriteOption(meta)); err != nil {
		t.Fatalf("Rewrite off: %v", err)
	}
	if sinkOff.title != "" {
		t.Fatalf("disabled option recorded %q, want empty", sinkOff.title)
	}

	// Already-titled conversation in context skips body extraction on subsequent turns.
	sinkTitled := &sinkStub{titled: map[string]struct{}{"conv-hash-1": {}}}
	rwTitled := New(engine.New(engine.Options{}), Options{
		Protocol:          "chat",
		ConversationTitle: true,
		Sink:              sinkTitled,
	})
	ctxTitled := xctx.ContextWithClientID(context.Background(), xctx.ClientID("cuttle:conv-hash-1|agent:ag-1"))
	if _, err := rwTitled.Rewrite(ctxTitled, body, corerewriter.MetadataRewriteOption(meta)); err != nil {
		t.Fatalf("Rewrite titled: %v", err)
	}
	if sinkTitled.title != "" {
		t.Fatalf("already-titled conversation recorded %q, want empty", sinkTitled.title)
	}
}
