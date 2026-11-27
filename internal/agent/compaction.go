package agent

import (
	"regexp"
	"strconv"
	"strings"
)

// Compaction classification: the agent's own summarize call is not a turn of
// the conversation. A binding conditioned on this class can send it to a
// cheaper model without moving the conversation's normal traffic.
//
// The prompts are the agents' own, read from each release; the classification
// is only as good as the table. Body matching sees at most x's matcher body
// prefix (1 MiB by default), which covers the system prompt and recent turns of
// a conversation within current model windows, but not an arbitrarily large
// history.

// compactionPrompts are the system or last-user prompts agents use when
// compacting their conversation.
var compactionPrompts = []string{
	// Claude Code /compact and auto-compact
	"You are a helpful AI assistant tasked with summarizing conversations.",
	"Your task is to create a detailed summary of the conversation so far",
	// OpenCode
	"You are a context summarization agent.",
	// Pi
	"You are a context summarization assistant.",
	// Gemini CLI
	"You are a specialized system component responsible for distilling chat history into a structured XML <state_snapshot>",
	// Qwen Code
	"You are the component that summarizes a conversation when its context window is about to overflow.",
	// Minis
	"You are a context compaction engine. Your summary will REPLACE the original messages in the conversation context window.",
	"Compact this conversation into a context summary:",
	// Kimi Code
	"You are a helpful assistant that compacts conversation context.",
	"You are now given a task to compact this conversation context",
	// Alma
	"You are compacting a long conversation so it can continue WITHOUT losing context.",
	"You are UPDATING an existing conversation summary with new activity so the conversation can continue WITHOUT losing context.",
	"Merge the previous summary with the new conversation.",
	"Here is the full conversation to compact.",
	// Codex and magpie's own summary ask
	"You are performing a CONTEXT CHECKPOINT COMPACTION.",
	// DeepSeek Harness compaction-basic
	"You are now acting as a compaction engine for this AI coding assistant.",
}

// compactionPattern is one regexp matching any known prompt or Codex's
// compaction trigger, safe to embed in a Go string literal.
func compactionPattern() string {
	patterns := make([]string, 0, len(compactionPrompts)+1)
	for _, prompt := range compactionPrompts {
		patterns = append(patterns, regexp.QuoteMeta(prompt))
	}
	patterns = append(patterns, regexp.QuoteMeta("compaction_trigger"))
	return strings.Join(patterns, "|")
}

// CompactionRule returns the x routing rule that matches an agent compacting
// its conversation. Headers identify Codex and DSH; body fields identify the
// prompt-based agents on every wire protocol cuttle serves.
func CompactionRule() string {
	pattern := strconv.Quote(compactionPattern())
	clauses := []string{
		`Header("x-openai-subagent", "compact")`,
		`HeaderRegexp("x-deepseek-harness-compact", "(?i)^(1|true|yes|on|compact)$")`,
	}
	for _, path := range []string{
		"system",
		"instructions",
		"messages",
		"input",
		"systemInstruction",
		"contents",
	} {
		clauses = append(clauses, "BodyJSON("+strconv.Quote(path)+", "+pattern+")")
	}
	return strings.Join(clauses, " || ")
}
