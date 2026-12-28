package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
)

// sessionHeaders name the conversation a request belongs to. The list
// follows the headers the supported agents send; the first non-empty value
// wins. Keep it in sync with the clients cuttle serves.
var SessionHeaders = []string{
	"x-claude-code-session-id",
	"x-opencode-session",
	"x-session-affinity",
	"x-session-id",
	"session_id",
	"session-id",
	"x-conversation-id",
	"x-deepseek-harness-session-id",
}

// subagentHeader separates a Claude Code subagent's stick from its lead's.
const subagentHeader = "x-claude-code-agent-id"

// SessionIdentity returns the hashed conversation ID and optional subagent ID
// extracted from client request headers. Both values are 64-character lowercase
// SHA-256 hex strings when present, or empty strings when absent.
func SessionIdentity(h http.Header) (conversationID, agentID string) {
	if len(h) == 0 {
		return "", ""
	}
	for _, name := range SessionHeaders {
		if v := strings.TrimSpace(h.Get(name)); v != "" {
			conversationID = hashSessionValue(v)
			break
		}
	}
	if v := strings.TrimSpace(h.Get(subagentHeader)); v != "" {
		agentID = AgentIdentity(v)
	}
	return conversationID, agentID
}

// hashSessionValue keeps raw session and subagent values out of logs and
// storage while bounding the identity's length.
func hashSessionValue(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ConversationIDFromClientID extracts the hashed conversation ID from a sticky
// routing client ID ("cuttle:<conv>" or "cuttle:<conv>|agent:<ag>").
func ConversationIDFromClientID(clientID string) string {
	rest, ok := strings.CutPrefix(clientID, "cuttle:")
	if !ok || rest == "" {
		return ""
	}
	if conv, _, hasAgent := strings.Cut(rest, "|agent:"); hasAgent {
		return conv
	}
	return rest
}

// AgentIdentity uses the same identity for a tool's explicit agent reference
// and a subagent request header. Never persist the raw identifier.
func AgentIdentity(value string) string { return hashSessionValue(strings.TrimSpace(value)) }
