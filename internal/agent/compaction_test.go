package agent_test

import (
	"net/http"
	"testing"

	"github.com/go-gost/core/routing"
	xrouting "github.com/go-gost/x/routing"

	"github.com/ginuerzh/cuttle/internal/agent"
)

func TestCompactionRuleMatchesKnownSignals(t *testing.T) {
	m, err := xrouting.NewMatcher(agent.CompactionRule())
	if err != nil {
		t.Fatalf("rule does not parse: %v", err)
	}
	tests := []struct {
		name   string
		header http.Header
		body   string
		want   bool
	}{
		{
			name: "claude code system",
			body: `{"model":"m","system":[{"type":"text","text":"You are a helpful AI assistant tasked with summarizing conversations."}],"messages":[]}`,
			want: true,
		},
		{
			name: "claude code ask",
			body: `{"model":"m","system":"sys","messages":[{"role":"user","content":[{"type":"text","text":"Your task is to create a detailed summary of the conversation so far"}]}]}`,
			want: true,
		},
		{
			name: "opencode system",
			body: `{"model":"m","messages":[{"role":"system","content":"You are a context summarization agent."}]}`,
			want: true,
		},
		{
			name: "codex trigger",
			body: `{"model":"m","input":[{"type":"message","role":"user","content":"hi"},{"type":"compaction_trigger"}]}`,
			want: true,
		},
		{
			name:   "codex header",
			header: http.Header{"X-Openai-Subagent": {"compact"}},
			body:   `{"model":"m","input":[]}`,
			want:   true,
		},
		{
			name:   "dsh header",
			header: http.Header{"X-Deepseek-Harness-Compact": {"1"}},
			body:   `{"model":"m","messages":[]}`,
			want:   true,
		},
		{
			name: "gemini cli system",
			body: `{"model":"m","systemInstruction":{"parts":[{"text":"You are a specialized system component responsible for distilling chat history into a structured XML <state_snapshot>"}]},"contents":[]}`,
			want: true,
		},
		{
			name: "normal turn",
			body: `{"model":"m","system":"sys","messages":[{"role":"user","content":"fix the tests"}]}`,
			want: false,
		},
		{
			name:   "unrelated codex subagent",
			header: http.Header{"X-Openai-Subagent": {"review"}},
			body:   `{"model":"m","input":[]}`,
			want:   false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &routing.Request{Header: tt.header, Body: []byte(tt.body)}
			if got := m.Match(req); got != tt.want {
				t.Fatalf("Match = %v, want %v", got, tt.want)
			}
		})
	}
}
