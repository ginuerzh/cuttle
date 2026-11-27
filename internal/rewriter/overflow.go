package rewriter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Context-overflow errors are the one error class the client agent acts on: it
// compacts its conversation and retries. Every wire API spells it differently,
// and a translated route otherwise hands the client the upstream's shape, which
// its agent does not recognize. shapeOverflow rewrites such a body into the
// inbound protocol's trigger shape, preserving the vendor's message.

// overflowFalsePositives are failures that mention size or limits but are not a
// conversation over the model's window. A byte cap in particular must never be
// told to compact: the conversation is not the problem.
var overflowFalsePositives = []string{
	"request body",
	"body is too large",
	"entity too large",
	"payload too large",
	"request_too_large",
	"rate limit",
	"quota",
	"overloaded",
	"too many requests",
}

// overflowPhrases are the words upstreams use for a prompt over the model's
// context window.
var overflowPhrases = []string{
	"context_length_exceeded",
	"context length",
	"context window",
	"prompt is too long",
	"input is too long",
	"maximum number of tokens",
	"maximum context",
	"exceeds the maximum",
	"too many tokens",
	"reduce the length",
}

func isContextOverflow(message, typ, code string) bool {
	text := strings.ToLower(strings.TrimSpace(strings.Join([]string{message, typ, code}, " ")))
	if text == "" {
		return false
	}
	for _, phrase := range overflowFalsePositives {
		if strings.Contains(text, phrase) {
			return false
		}
	}
	for _, phrase := range overflowPhrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

type errorEnvelope struct {
	Error   json.RawMessage `json:"error"`
	Type    string          `json:"type"`
	Message string          `json:"message"`
	Code    json.RawMessage `json:"code"`
	Status  string          `json:"status"`
}

type errorDetail struct {
	Message string          `json:"message"`
	Type    string          `json:"type"`
	Code    json.RawMessage `json:"code"`
	Status  string          `json:"status"`
}

// decodeErrorEnvelope reads the message, type and code of an error body. It
// rejects bodies without an error field or a top-level type of "error", so a
// successful reply that happens to quote these words is never rewritten.
func decodeErrorEnvelope(payload []byte) (message, typ, code string, ok bool) {
	var env errorEnvelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return "", "", "", false
	}
	if len(env.Error) == 0 && env.Type != "error" {
		return "", "", "", false
	}

	var detail errorDetail
	var detailOK bool
	if len(env.Error) > 0 && string(env.Error) != "null" {
		var asString string
		if json.Unmarshal(env.Error, &asString) == nil {
			message = strings.TrimSpace(asString)
		} else if json.Unmarshal(env.Error, &detail) == nil {
			detailOK = true
		}
	}
	if message == "" && detailOK {
		message = strings.TrimSpace(detail.Message)
	}
	if message == "" {
		message = strings.TrimSpace(env.Message)
	}
	if message == "" {
		return "", "", "", false
	}

	typ = firstNonEmpty(detail.Type, detail.Status, env.Type, env.Status)
	code = firstNonEmpty(rawText(detail.Code), rawText(env.Code))
	return message, typ, code, true
}

// rawText is a JSON string or number as text; empty for anything else.
func rawText(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	if unquoted, err := strconv.Unquote(s); err == nil {
		return strings.TrimSpace(unquoted)
	}
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return s
	}
	return ""
}

// shapeOverflow returns the body in inbound's error shape when it is a
// context-overflow error, or nil when the body is not one, the inbound is
// unknown, or the body already has that shape.
func shapeOverflow(body []byte, inbound string, contextLimit int) []byte {
	payload := bytes.TrimSpace(body)
	if len(payload) == 0 || len(payload) > maxErrorPayload || payload[0] != '{' {
		return nil
	}
	message, typ, code, ok := decodeErrorEnvelope(payload)
	if !ok || !isContextOverflow(message, typ, code) {
		return nil
	}

	message = strings.TrimSpace(message)
	if inbound == "anthropic" && !strings.HasPrefix(strings.ToLower(message), "prompt is too long") {
		message = "prompt is too long: " + message
	}
	if contextLimit > 0 && !strings.Contains(message, strconv.Itoa(contextLimit)) {
		message += fmt.Sprintf(" (model context: %d tokens)", contextLimit)
	}

	var out []byte
	var err error
	switch inbound {
	case "anthropic":
		var shaped struct {
			Type  string `json:"type"`
			Error struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		shaped.Type = "error"
		shaped.Error.Type = "invalid_request_error"
		shaped.Error.Message = message
		out, err = json.Marshal(shaped)
	case "openai-chat", "openai-responses":
		var shaped struct {
			Error struct {
				Message string `json:"message"`
				Type    string `json:"type"`
				Param   any    `json:"param"`
				Code    string `json:"code"`
			} `json:"error"`
		}
		shaped.Error.Message = message
		shaped.Error.Type = "invalid_request_error"
		shaped.Error.Code = "context_length_exceeded"
		out, err = json.Marshal(shaped)
	case "gemini":
		var shaped struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
				Status  string `json:"status"`
			} `json:"error"`
		}
		shaped.Error.Code = 400
		shaped.Error.Message = message
		shaped.Error.Status = "INVALID_ARGUMENT"
		out, err = json.Marshal(shaped)
	default:
		return nil
	}
	if err != nil || bytes.Equal(out, payload) {
		return nil
	}
	return out
}
