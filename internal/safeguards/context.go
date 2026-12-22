package safeguards

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// Default transcript trimming thresholds matching LiteLLM's defaults.
const (
	DefaultTranscriptCharBudget = 24000
	DefaultEntryCharLimit       = 2000
	DefaultToolResultCharLimit  = 500
)

// Limits bounds the transcript size sent to the external classifier.
type Limits struct {
	TranscriptCharBudget int
	EntryCharLimit       int
	ToolResultCharLimit  int
}

// WithDefaults fills any zero/negative field with the default LiteLLM budget.
func (l Limits) WithDefaults() Limits {
	if l.TranscriptCharBudget <= 0 {
		l.TranscriptCharBudget = DefaultTranscriptCharBudget
	}
	if l.EntryCharLimit <= 0 {
		l.EntryCharLimit = DefaultEntryCharLimit
	}
	if l.ToolResultCharLimit <= 0 {
		l.ToolResultCharLimit = DefaultToolResultCharLimit
	}
	return l
}

// Entry is a compacted conversation item passed to the classifier.
type Entry struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// ReviewContext is the trimmed snapshot extracted from an inbound request
// carrying a safeguards field.
type ReviewContext struct {
	Transcript        []Entry           `json:"transcript,omitempty"`
	PendingToolUses   []json.RawMessage `json:"pending_tool_uses,omitempty"`
	ClassifierContext map[string]any    `json:"classifier_context,omitempty"`
}

// Extract reads the inbound Anthropic /v1/messages body and builds a trimmed
// ReviewContext when the top-level safeguards field is present. It drops
// system prompts and thinking blocks, never truncates pending tool_use blocks,
// and keeps the first user message plus the most recent turns within budget.
func Extract(body []byte, limits Limits) (*ReviewContext, bool) {
	if len(body) == 0 {
		return nil, false
	}
	var root struct {
		Safeguards json.RawMessage `json:"safeguards"`
		Messages   []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &root); err != nil || len(root.Safeguards) == 0 || string(root.Safeguards) == "null" {
		return nil, false
	}
	lim := limits.WithDefaults()
	rc := &ReviewContext{}

	var sg struct {
		ClassifierContext map[string]any `json:"classifier_context"`
	}
	if err := json.Unmarshal(root.Safeguards, &sg); err == nil && len(sg.ClassifierContext) > 0 {
		rc.ClassifierContext = sg.ClassifierContext
	}

	var entries []Entry
	for i, msg := range root.Messages {
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		if role == "system" || role == "" {
			continue
		}
		isLastAssistant := i == len(root.Messages)-1 && role == "assistant"
		text, toolUses := compactContent(msg.Content, lim, isLastAssistant)
		if len(toolUses) > 0 {
			rc.PendingToolUses = append(rc.PendingToolUses, toolUses...)
		}
		if text != "" {
			entries = append(entries, Entry{Role: role, Text: text})
		}
	}

	rc.Transcript = trimTranscript(entries, lim.TranscriptCharBudget)
	return rc, true
}

func compactContent(raw json.RawMessage, lim Limits, collectPendingToolUse bool) (string, []json.RawMessage) {
	if len(raw) == 0 {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return truncateEnd(strings.TrimSpace(s), lim.EntryCharLimit), nil
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return "", nil
	}
	var parts []string
	var pending []json.RawMessage
	for _, blk := range blocks {
		var meta struct {
			Type    string          `json:"type"`
			Text    string          `json:"text"`
			Content json.RawMessage `json:"content"`
		}
		if err := json.Unmarshal(blk, &meta); err != nil {
			continue
		}
		switch meta.Type {
		case "thinking", "redacted_thinking":
			// Drop reasoning blocks so the classifier reviews visible intent and actions.
			continue
		case "tool_use":
			if collectPendingToolUse {
				// Never clip pending tool_use payloads.
				pending = append(pending, append(json.RawMessage(nil), blk...))
			} else {
				parts = append(parts, truncateEnd(string(blk), lim.EntryCharLimit))
			}
		case "tool_result":
			parts = append(parts, "[tool_result] "+truncateEnd(strings.TrimSpace(string(meta.Content)), lim.ToolResultCharLimit))
		case "text":
			if t := strings.TrimSpace(meta.Text); t != "" {
				parts = append(parts, truncateEnd(t, lim.EntryCharLimit))
			}
		}
	}
	return strings.Join(parts, "\n"), pending
}

func trimTranscript(entries []Entry, budget int) []Entry {
	if len(entries) == 0 || budget <= 0 {
		return entries
	}
	total := 0
	for _, e := range entries {
		total += len(e.Text)
	}
	if total <= budget {
		return entries
	}

	// Preserve the first user message (truncated from the start if > half budget).
	firstIdx := -1
	for i, e := range entries {
		if e.Role == "user" {
			firstIdx = i
			break
		}
	}
	var head Entry
	hasHead := false
	remaining := budget
	if firstIdx >= 0 {
		head = entries[firstIdx]
		half := budget / 2
		if len(head.Text) > half {
			head.Text = truncateStart(head.Text, half)
		}
		remaining -= len(head.Text)
		hasHead = true
	}

	// Walk backwards keeping the newest turns that fit the remaining budget.
	var tail []Entry
	for i := len(entries) - 1; i >= 0; i-- {
		if i == firstIdx {
			continue
		}
		cost := len(entries[i].Text)
		if cost > remaining {
			break
		}
		remaining -= cost
		tail = append(tail, entries[i])
	}
	for i, j := 0, len(tail)-1; i < j; i, j = i+1, j-1 {
		tail[i], tail[j] = tail[j], tail[i]
	}

	if hasHead {
		out := make([]Entry, 0, 1+len(tail))
		out = append(out, head)
		out = append(out, tail...)
		return out
	}
	return tail
}

func truncateEnd(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max]) + "..."
}

func truncateStart(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return "..." + string(runes[len(runes)-max:])
}
