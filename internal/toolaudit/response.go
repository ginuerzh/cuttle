package toolaudit

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
)

// TruncateBytes cuts s to at most max bytes on a valid UTF-8 boundary. A
// non-positive max disables truncation.
func TruncateBytes(s string, max int) (string, bool) {
	if max <= 0 || len(s) <= max {
		return s, false
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

// ssePayload returns the JSON payload of an SSE frame (joining data: lines) or
// the raw body when it is already JSON.
func ssePayload(b []byte) []byte {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '{' || trimmed[0] == '[' {
		return trimmed
	}
	var lines [][]byte
	for _, line := range bytes.Split(trimmed, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		v := bytes.TrimSpace(line[len("data:"):])
		if len(v) > 0 {
			lines = append(lines, v)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return bytes.Join(lines, []byte("\n"))
}

// ExtractResponseCalls extracts assembled tool calls from a non-streaming
// response body, or from a Responses API terminal event frame. Other SSE
// frames (Anthropic/Chat streaming deltas) are not assembled here.
func ExtractResponseCalls(b []byte, ssePhase string) []Call {
	phase := strings.ToLower(strings.TrimSpace(ssePhase))
	if phase == "end" {
		return nil
	}
	payload := b
	if phase != "" {
		payload = ssePayload(b)
		if len(payload) == 0 {
			return nil
		}
		var env struct {
			Type     string          `json:"type"`
			Response json.RawMessage `json:"response"`
		}
		if json.Unmarshal(payload, &env) != nil {
			return nil
		}
		switch env.Type {
		case "response.completed", "response.incomplete", "response.failed":
			payload = env.Response
		default:
			return nil
		}
	}
	return responseCallsFromPayload(payload)
}

func responseCallsFromPayload(payload []byte) []Call {
	if len(payload) == 0 {
		return nil
	}
	var env struct {
		Output []struct {
			Type      string          `json:"type"`
			CallID    string          `json:"call_id"`
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Arguments string          `json:"arguments"`
			Input     json.RawMessage `json:"input"`
		} `json:"output"`
		Content []struct {
			Type  string          `json:"type"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
		Choices []struct {
			Message struct {
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Candidates []struct {
			Content struct {
				Parts []json.RawMessage `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if json.Unmarshal(payload, &env) != nil {
		return nil
	}

	var calls []Call
	if len(env.Output) > 0 {
		for _, it := range env.Output {
			if it.Type != "function_call" && it.Type != "custom_tool_call" {
				continue
			}
			id := it.CallID
			if id == "" {
				id = it.ID
			}
			args := it.Arguments
			if args == "" && len(it.Input) > 0 {
				var s string
				if json.Unmarshal(it.Input, &s) == nil {
					args = s
				} else {
					args = compactJSON(it.Input)
				}
			}
			calls = append(calls, Call{CallID: id, ToolName: it.Name, Arguments: args, FromResponse: true})
		}
		return calls
	}
	for _, choice := range env.Choices {
		for _, tc := range choice.Message.ToolCalls {
			calls = append(calls, Call{
				CallID:       tc.ID,
				ToolName:     tc.Function.Name,
				Arguments:    tc.Function.Arguments,
				FromResponse: true,
			})
		}
	}
	if len(calls) > 0 {
		return calls
	}
	for _, block := range env.Content {
		if block.Type != "tool_use" {
			continue
		}
		calls = append(calls, Call{
			CallID:       block.ID,
			ToolName:     block.Name,
			Arguments:    compactJSON(block.Input),
			FromResponse: true,
		})
	}
	if len(calls) > 0 {
		return calls
	}
	geminiOrdinal := map[string]int{}
	for _, cand := range env.Candidates {
		for _, raw := range cand.Content.Parts {
			var part struct {
				FunctionCall *struct {
					Name string          `json:"name"`
					Args json.RawMessage `json:"args"`
				} `json:"functionCall"`
			}
			if json.Unmarshal(raw, &part) != nil || part.FunctionCall == nil {
				continue
			}
			name := part.FunctionCall.Name
			geminiOrdinal[name]++
			calls = append(calls, Call{
				CallID:       "gemini:resp:" + name + ":" + strconv.Itoa(geminiOrdinal[name]),
				ToolName:     name,
				Arguments:    compactJSON(part.FunctionCall.Args),
				Pairing:      "heuristic",
				FromResponse: true,
			})
		}
	}
	return calls
}
