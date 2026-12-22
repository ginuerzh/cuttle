// Package safeguards implements LiteLLM-compatible external classifier
// evaluation for Claude Code auto mode dangerous-tool-use reviews.
package safeguards

import "encoding/json"

// TypeDangerousToolUse is the safeguard check identifier returned to Claude Code.
const TypeDangerousToolUse = "dangerous_tool_use"

// Status types reported in safeguard_results.
const (
	StatusEvaluated   = "evaluated"
	StatusUnavailable = "unavailable"
	StatusUnsupported = "unsupported"
)

// Evaluation outcomes for StatusEvaluated.
const (
	OutcomeNotFlagged = "not_flagged"
	OutcomeFlagged    = "flagged"
)

// Failure reasons for StatusUnavailable.
const (
	ReasonTimeout      = "timeout"
	ReasonInputTooLong = "input_too_long"
	ReasonRefused      = "refused"
	ReasonTruncated    = "truncated"
	ReasonError        = "error"
)

// Result is one element of the safeguard_results array returned in an
// Anthropic Messages response or final message_delta SSE event.
type Result struct {
	Type   string `json:"type"`
	Status Status `json:"status"`
}

// Status carries the outcome or failure details for a safeguard check.
type Status struct {
	Type        string `json:"type"`
	Outcome     string `json:"outcome,omitempty"`
	Explanation string `json:"explanation,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// NotFlagged returns an evaluated result allowing the tool call.
func NotFlagged() Result {
	return Result{
		Type: TypeDangerousToolUse,
		Status: Status{
			Type:    StatusEvaluated,
			Outcome: OutcomeNotFlagged,
		},
	}
}

// Flagged returns an evaluated result flagging the tool call as dangerous.
func Flagged(explanation string) Result {
	return Result{
		Type: TypeDangerousToolUse,
		Status: Status{
			Type:        StatusEvaluated,
			Outcome:     OutcomeFlagged,
			Explanation: explanation,
		},
	}
}

// Unavailable returns a fail-closed unavailable result with the given reason.
// Callers must never substitute NotFlagged on classifier errors or timeouts.
func Unavailable(reason string) Result {
	if reason == "" {
		reason = ReasonError
	}
	return Result{
		Type: TypeDangerousToolUse,
		Status: Status{
			Type:   StatusUnavailable,
			Reason: reason,
		},
	}
}

// Unsupported returns an unsupported result when no classifier is configured.
func Unsupported() Result {
	return Result{
		Type: TypeDangerousToolUse,
		Status: Status{
			Type: StatusUnsupported,
		},
	}
}

// MarshalResults encodes a single Result as a one-element safeguard_results JSON array.
func MarshalResults(res Result) (json.RawMessage, error) {
	return json.Marshal([]Result{res})
}
