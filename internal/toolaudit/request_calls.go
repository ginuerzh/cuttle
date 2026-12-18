package toolaudit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
)

func compactJSON(raw []byte) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var buf bytes.Buffer
	if json.Compact(&buf, trimmed) == nil {
		return buf.String()
	}
	return string(trimmed)
}

// contentText flattens a string-or-blocks content field into plain text, joining
// block texts with a newline so multi-block tool results stay readable.
func contentText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			return s
		}
		return ""
	}
	if trimmed[0] == '[' {
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(trimmed, &blocks) == nil {
			var parts []string
			for _, b := range blocks {
				if b.Text != "" {
					parts = append(parts, b.Text)
				}
			}
			return strings.Join(parts, "\n")
		}
	}
	return ""
}

func appendRequestCalls(f *Facts, proto string, body []byte) {
	switch proto {
	case "anthropic":
		extractAnthropicCalls(f, body)
	case "chat":
		extractChatCalls(f, body)
	case "responses":
		extractResponsesCalls(f, body)
	case "gemini":
		extractGeminiCalls(f, body)
	}
}

func extractAnthropicCalls(f *Facts, body []byte) {
	var env struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &env) != nil {
		return
	}
	for _, m := range env.Messages {
		trimmed := bytes.TrimSpace(m.Content)
		if len(trimmed) == 0 || trimmed[0] != '[' {
			continue
		}
		var blocks []struct {
			Type      string          `json:"type"`
			ID        string          `json:"id"`
			ToolUseID string          `json:"tool_use_id"`
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
			Content   json.RawMessage `json:"content"`
			IsError   bool            `json:"is_error"`
		}
		if json.Unmarshal(trimmed, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			switch b.Type {
			case "tool_use":
				f.Calls = append(f.Calls, Call{
					CallID:    b.ID,
					ToolName:  b.Name,
					Arguments: compactJSON(b.Input),
				})
			case "tool_result":
				f.Results = append(f.Results, Result{
					CallID:  b.ToolUseID,
					Result:  contentText(b.Content),
					IsError: b.IsError,
				})
			}
		}
	}
}

func extractChatCalls(f *Facts, body []byte) {
	var env struct {
		Messages []struct {
			Role       string          `json:"role"`
			Content    json.RawMessage `json:"content"`
			ToolCallID string          `json:"tool_call_id"`
			Name       string          `json:"name"`
			ToolCalls  []struct {
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
			FunctionCall *struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function_call"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &env) != nil {
		return
	}
	legacyOrdinal := 0
	legacyByName := map[string][]string{}
	for _, m := range env.Messages {
		for _, tc := range m.ToolCalls {
			f.Calls = append(f.Calls, Call{
				CallID:    tc.ID,
				ToolName:  tc.Function.Name,
				Arguments: tc.Function.Arguments,
			})
		}
		if m.FunctionCall != nil {
			legacyOrdinal++
			id := "chat:fn:" + strconv.Itoa(legacyOrdinal)
			f.Calls = append(f.Calls, Call{
				CallID:    id,
				ToolName:  m.FunctionCall.Name,
				Arguments: m.FunctionCall.Arguments,
			})
			legacyByName[m.FunctionCall.Name] = append(legacyByName[m.FunctionCall.Name], id)
		}
		switch strings.ToLower(strings.TrimSpace(m.Role)) {
		case "tool":
			f.Results = append(f.Results, Result{
				CallID: m.ToolCallID,
				Result: contentText(m.Content),
			})
		case "function":
			id := "chat:fn:" + m.Name
			if q := legacyByName[m.Name]; len(q) > 0 {
				id = q[0]
				legacyByName[m.Name] = q[1:]
			}
			f.Results = append(f.Results, Result{
				CallID: id,
				Result: contentText(m.Content),
			})
		}
	}
}

func extractResponsesCalls(f *Facts, body []byte) {
	var env struct {
		Input json.RawMessage `json:"input"`
	}
	if json.Unmarshal(body, &env) != nil {
		return
	}
	trimmed := bytes.TrimSpace(env.Input)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return
	}
	var items []struct {
		Type      string          `json:"type"`
		CallID    string          `json:"call_id"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Arguments string          `json:"arguments"`
		Input     json.RawMessage `json:"input"`
		Output    json.RawMessage `json:"output"`
	}
	if json.Unmarshal(trimmed, &items) != nil {
		return
	}
	for _, it := range items {
		switch it.Type {
		case "function_call", "custom_tool_call":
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
			f.Calls = append(f.Calls, Call{CallID: id, ToolName: it.Name, Arguments: args})
		case "function_call_output":
			f.Results = append(f.Results, Result{
				CallID: it.CallID,
				Result: contentText(it.Output),
			})
		}
	}
}

func extractGeminiCalls(f *Facts, body []byte) {
	var env struct {
		Contents []struct {
			Parts []json.RawMessage `json:"parts"`
		} `json:"contents"`
	}
	if json.Unmarshal(body, &env) != nil {
		return
	}
	sameCount := map[string]int{}
	unmatched := map[string][]string{}
	orphanCount := map[string]int{}
	for _, c := range env.Contents {
		for _, raw := range c.Parts {
			var part struct {
				FunctionCall *struct {
					Name string          `json:"name"`
					Args json.RawMessage `json:"args"`
				} `json:"functionCall"`
				FunctionResponse *struct {
					Name     string          `json:"name"`
					Response json.RawMessage `json:"response"`
				} `json:"functionResponse"`
			}
			if json.Unmarshal(raw, &part) != nil {
				continue
			}
			if part.FunctionCall != nil {
				name := part.FunctionCall.Name
				args := compactJSON(part.FunctionCall.Args)
				key := name + "\x00" + args
				sameCount[key]++
				sum := sha256.Sum256([]byte(key))
				id := "gemini:" + hex.EncodeToString(sum[:])[:16] + ":" + strconv.Itoa(sameCount[key])
				f.Calls = append(f.Calls, Call{
					CallID:    id,
					ToolName:  name,
					Arguments: args,
					Pairing:   "heuristic",
				})
				unmatched[name] = append(unmatched[name], id)
			}
			if part.FunctionResponse != nil {
				name := part.FunctionResponse.Name
				id := ""
				if q := unmatched[name]; len(q) > 0 {
					id = q[0]
					unmatched[name] = q[1:]
				} else {
					orphanCount[name]++
					id = "gemini:orphan:" + name + ":" + strconv.Itoa(orphanCount[name])
				}
				isErr := false
				var obj map[string]json.RawMessage
				if json.Unmarshal(part.FunctionResponse.Response, &obj) == nil {
					if e, ok := obj["error"]; ok {
						t := bytes.TrimSpace(e)
						if len(t) > 0 && !bytes.Equal(t, []byte("null")) && !bytes.Equal(t, []byte(`""`)) {
							isErr = true
						}
					}
				}
				f.Results = append(f.Results, Result{
					CallID:  id,
					Result:  compactJSON(part.FunctionResponse.Response),
					IsError: isErr,
				})
			}
		}
	}
}
