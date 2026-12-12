package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"
)

func shaHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestSessionIdentity_HeaderPriorityAndAgentPairing(t *testing.T) {
	t.Run("nil and empty headers", func(t *testing.T) {
		conv, ag := SessionIdentity(nil)
		if conv != "" || ag != "" {
			t.Fatalf("got (%q, %q), want empty", conv, ag)
		}
		conv, ag = SessionIdentity(http.Header{})
		if conv != "" || ag != "" {
			t.Fatalf("got (%q, %q), want empty", conv, ag)
		}
	})

	t.Run("all 8 session headers recognized", func(t *testing.T) {
		headers := []string{
			"x-claude-code-session-id",
			"x-opencode-session",
			"x-session-affinity",
			"x-session-id",
			"session_id",
			"session-id",
			"x-conversation-id",
			"x-deepseek-harness-session-id",
		}
		for _, name := range headers {
			h := http.Header{}
			h.Set(name, "  sess-123  ")
			conv, ag := SessionIdentity(h)
			if len(conv) != 64 || conv != shaHex("sess-123") {
				t.Errorf("header %s: conv = %q, want %q", name, conv, shaHex("sess-123"))
			}
			if ag != "" {
				t.Errorf("header %s: ag = %q, want empty", name, ag)
			}
		}
	})

	t.Run("first non-empty header wins by priority", func(t *testing.T) {
		h := http.Header{}
		h.Set("x-opencode-session", "opencode-1")
		h.Set("x-claude-code-session-id", "claude-1")
		h.Set("x-conversation-id", "conv-1")
		conv, _ := SessionIdentity(h)
		if conv != shaHex("claude-1") {
			t.Fatalf("conv = %q, want %q", conv, shaHex("claude-1"))
		}
	})

	t.Run("pairs conversation with x-claude-code-agent-id", func(t *testing.T) {
		h := http.Header{}
		h.Set("x-claude-code-session-id", "sess-main")
		h.Set("x-claude-code-agent-id", "sub-42")
		conv, ag := SessionIdentity(h)
		if conv != shaHex("sess-main") {
			t.Fatalf("conv = %q, want %q", conv, shaHex("sess-main"))
		}
		if len(ag) != 64 || ag != shaHex("sub-42") {
			t.Fatalf("ag = %q, want %q", ag, shaHex("sub-42"))
		}
	})
}

func TestConversationIDFromClientID(t *testing.T) {
	conv := shaHex("sess-main")
	ag := shaHex("sub-42")
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"other:abc", ""},
		{"cuttle:", ""},
		{"cuttle:" + conv, conv},
		{"cuttle:" + conv + "|agent:" + ag, conv},
	}
	for _, tc := range cases {
		if got := ConversationIDFromClientID(tc.in); got != tc.want {
			t.Errorf("ConversationIDFromClientID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
