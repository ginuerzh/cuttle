package rewriter

import (
	"encoding/json"
	"strings"
)

// DangerousToolUseBeta is the anthropic-beta token paired with the top-level
// safeguards request body field for Claude Code auto mode reviews.
const DangerousToolUseBeta = "dangerous-tool-use-2026-09-03"

// stripSafeguardsField removes the top-level "safeguards" key from a JSON
// request body. It returns the original slice and false when the body is not a
// JSON object or carries no safeguards field.
func stripSafeguardsField(body []byte) ([]byte, bool) {
	if len(body) == 0 {
		return body, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return body, false
	}
	if _, ok := raw["safeguards"]; !ok {
		return body, false
	}
	delete(raw, "safeguards")
	out, err := json.Marshal(raw)
	if err != nil {
		return body, false
	}
	return out, true
}

// stripAnthropicBetaToken removes exact comma-separated occurrences of token
// (case-insensitive) from an anthropic-beta header value.
func stripAnthropicBetaToken(headerVal, token string) (string, bool) {
	if headerVal == "" || token == "" {
		return headerVal, false
	}
	parts := strings.Split(headerVal, ",")
	kept := make([]string, 0, len(parts))
	changed := false
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t == "" {
			continue
		}
		if strings.EqualFold(t, token) {
			changed = true
			continue
		}
		kept = append(kept, t)
	}
	if !changed {
		return headerVal, false
	}
	return strings.Join(kept, ","), true
}
