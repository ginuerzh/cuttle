package rewriter

import "encoding/json"

// stopField names the stop-sequence field of one wire protocol. The Responses
// API has no equivalent, so a Chat or Anthropic request reaches a Responses-only
// model only after the upstream shim has already rejected this field.
func stopField(protocol string) string {
	switch protocol {
	case "chat":
		return "stop"
	case "anthropic":
		return "stop_sequences"
	default:
		return ""
	}
}

// dropStopSequences removes the protocol's stop-sequence field from a request
// body and reports the removed field name. The body is returned unchanged for
// every other protocol, when the field is absent, or when it is not a JSON
// object.
func dropStopSequences(body []byte, protocol string) ([]byte, string) {
	field := stopField(protocol)
	if field == "" || len(body) == 0 {
		return body, ""
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return body, ""
	}
	if _, ok := raw[field]; !ok {
		return body, ""
	}
	delete(raw, field)
	out, err := json.Marshal(raw)
	if err != nil {
		return body, ""
	}
	return out, field
}
