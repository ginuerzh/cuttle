// Package safeguards reviews the tool calls emitted in an Anthropic message.
package safeguards

import "encoding/json"

const (
	TypeDangerousToolUse = "dangerous_tool_use"
	StatusAvailable      = "available"
	StatusEvaluated      = "evaluated"
	StatusUnavailable    = "unavailable"
	StatusUnsupported    = "unsupported"
	OutcomeNotFlagged    = "not_flagged"
	OutcomeFlagged       = "flagged"
	ReasonTimeout        = "timeout"
	ReasonInputTooLong   = "input_too_long"
	ReasonRefused        = "refused"
	ReasonTruncated      = "truncated"
	ReasonError          = "error"
)

type Result struct {
	Type   string `json:"type"`
	Status Status `json:"status"`
}

type Status struct {
	Type     string             `json:"type"`
	ToolUses map[string]Verdict `json:"tool_uses"`
}

type Verdict struct {
	Type        string `json:"type"`
	Outcome     string `json:"outcome,omitempty"`
	Explanation string `json:"explanation,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

func available(uses map[string]Verdict) Result {
	return Result{TypeDangerousToolUse, Status{StatusAvailable, uses}}
}
func Unavailable(reason string) Verdict {
	return Verdict{Type: StatusUnavailable, Reason: reason}
}

func MarshalResults(res Result) (json.RawMessage, error) {
	if res.Status.Type == StatusUnsupported {
		return json.Marshal([]map[string]any{{"type": TypeDangerousToolUse, "status": map[string]string{"type": StatusUnsupported}}})
	}
	return json.Marshal([]Result{res})
}
