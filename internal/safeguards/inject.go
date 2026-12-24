package safeguards

import (
	"bytes"
	"encoding/json"
	"strings"
)

// InjectNonStreaming inserts safeguard_results at the top level of a
// non-streaming Anthropic Messages JSON response.
func InjectNonStreaming(body []byte, res Result) ([]byte, bool) {
	if len(body) == 0 {
		return body, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || raw == nil {
		return body, false
	}
	encoded, err := MarshalResults(res)
	if err != nil {
		return body, false
	}
	raw["safeguard_results"] = encoded
	out, err := json.Marshal(raw)
	if err != nil {
		return body, false
	}
	return out, true
}

// IsMessageDelta reports whether an SSE event frame represents an Anthropic
// message_delta event.
func IsMessageDelta(sseEvent []byte) bool {
	if len(sseEvent) == 0 {
		return false
	}
	data := extractSSEData(sseEvent)
	if len(data) == 0 {
		return false
	}
	var evt struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &evt); err != nil {
		return false
	}
	return evt.Type == "message_delta"
}

// InjectMessageDelta injects delta.safeguard_results into an Anthropic
// message_delta SSE event frame, preserving all other fields and event framing.
func InjectMessageDelta(sseEvent []byte, res Result) ([]byte, bool) {
	data := extractSSEData(sseEvent)
	if len(data) == 0 {
		return sseEvent, false
	}
	var evt map[string]json.RawMessage
	if err := json.Unmarshal(data, &evt); err != nil {
		return sseEvent, false
	}
	var typ string
	if rawType, ok := evt["type"]; !ok || json.Unmarshal(rawType, &typ) != nil || typ != "message_delta" {
		return sseEvent, false
	}
	delta := make(map[string]json.RawMessage)
	if rawDelta, ok := evt["delta"]; ok && len(rawDelta) > 0 && string(rawDelta) != "null" {
		if err := json.Unmarshal(rawDelta, &delta); err != nil {
			return sseEvent, false
		}
	}
	encoded, err := MarshalResults(res)
	if err != nil {
		return sseEvent, false
	}
	delta["safeguard_results"] = encoded
	newDelta, err := json.Marshal(delta)
	if err != nil {
		return sseEvent, false
	}
	evt["delta"] = newDelta
	newData, err := json.Marshal(evt)
	if err != nil {
		return sseEvent, false
	}
	return replaceSSEData(sseEvent, newData), true
}

func extractSSEData(sseEvent []byte) []byte {
	var data []byte
	for _, line := range bytes.Split(sseEvent, []byte("\n")) {
		trimmed := bytes.TrimSuffix(line, []byte("\r"))
		if bytes.HasPrefix(trimmed, []byte("data:")) {
			payload := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
			if len(data) > 0 {
				data = append(data, '\n')
			}
			data = append(data, payload...)
		}
	}
	return data
}

func replaceSSEData(sseEvent, newData []byte) []byte {
	lines := strings.Split(string(sseEvent), "\n")
	replaced := false
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		cr := ""
		trimmed := line
		if strings.HasSuffix(line, "\r") {
			cr = "\r"
			trimmed = strings.TrimSuffix(line, "\r")
		}
		if strings.HasPrefix(trimmed, "data:") {
			if !replaced {
				out = append(out, "data: "+string(newData)+cr)
				replaced = true
			}
			continue
		}
		out = append(out, line)
	}
	if !replaced {
		return []byte("data: " + string(newData) + "\n\n")
	}
	return []byte(strings.Join(out, "\n"))
}
