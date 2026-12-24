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
	Transcript        []Entry   `json:"transcript,omitempty"`
	PendingToolUses   []ToolUse `json:"pending_tool_uses,omitempty"`
	stream            collector
	ClassifierContext map[string]any `json:"classifier_context,omitempty"`
}

// Extract keeps history separate from the calls in the next response.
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

	type check struct {
		Type              string         `json:"type"`
		ClassifierContext map[string]any `json:"classifier_context"`
	}
	var checks []check
	if err := json.Unmarshal(root.Safeguards, &checks); err != nil {
		// Older Cuttle clients supplied a single object.
		var legacy check
		if json.Unmarshal(root.Safeguards, &legacy) != nil {
			return nil, false
		}
		if legacy.Type == "" && legacy.ClassifierContext != nil {
			legacy.Type = TypeDangerousToolUse
		}
		checks = []check{legacy}
	}
	found := false
	for _, c := range checks {
		if c.Type == TypeDangerousToolUse {
			if found {
				return nil, false
			}
			found = true
			rc.ClassifierContext = c.ClassifierContext
		}
	}
	if !found {
		return nil, false
	}
	var entries []Entry
	for _, msg := range root.Messages {
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		if role == "system" || role == "" {
			continue
		}
		text := compactContent(msg.Content, lim)
		if text != "" {
			entries = append(entries, Entry{Role: role, Text: text})
		}
	}

	rc.Transcript = trimTranscript(entries, lim.TranscriptCharBudget)
	return rc, true
}

func compactContent(raw json.RawMessage, lim Limits) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return truncateEnd(strings.TrimSpace(s), lim.EntryCharLimit)
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return ""
	}
	var parts []string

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
			parts = append(parts, truncateEnd(string(blk), lim.EntryCharLimit))
		case "tool_result":
			parts = append(parts, "[tool_result] "+truncateEnd(strings.TrimSpace(string(meta.Content)), lim.ToolResultCharLimit))
		case "text":
			if t := strings.TrimSpace(meta.Text); t != "" {
				parts = append(parts, truncateEnd(t, lim.EntryCharLimit))
			}
		}
	}
	return strings.Join(parts, "\n")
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
