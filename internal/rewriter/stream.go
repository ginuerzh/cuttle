package rewriter

import (
	"bytes"
	"encoding/json"
	"strings"
)

// sseData returns the data payload of one SSE frame.
//
// x's scanner splits the stream on blank lines, so a frame arrives whole: the
// Anthropic and Responses protocols put an `event:` line before the payload and
// may add `id:` or comment lines. OpenAI chat frames carry only `data:`. A frame
// with no data line is treated as a bare JSON body, which is what the
// non-streaming path hands over.
func sseData(b []byte) []byte {
	payload := bytes.TrimSpace(b)
	if len(payload) == 0 {
		return nil
	}
	if payload[0] == '{' || payload[0] == '[' {
		return payload
	}
	var lines [][]byte
	for _, line := range bytes.Split(payload, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == ':' {
			continue // empty line or comment
		}
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue // event:, id:, retry: and anything unknown
		}
		if v := bytes.TrimSpace(line[len("data:"):]); len(v) > 0 {
			lines = append(lines, v)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	// A single event may spread its JSON over several data: lines.
	return bytes.Join(lines, []byte("\n"))
}

// normalizeFinishReason maps a protocol's terminal reason onto the OpenAI chat
// vocabulary, so one column means one thing no matter which upstream served the
// request. Unknown values pass through unchanged.
func normalizeFinishReason(reason string) string {
	switch reason {
	case "":
		return ""
	case "end_turn", "stop_sequence", "eos", "completed":
		return "stop"
	case "tool_use", "function_call", "tool_calls":
		return "tool_calls"
	case "max_tokens", "max_output_tokens", "length":
		return "length"
	case "refusal", "content_filter":
		return "content_filter"
	}
	return reason
}

// responsesStatus derives a finish reason from a Responses API response object.
// The stream's terminal event carries the whole response, including its output
// items, so a tool call is visible there even though the event has no
// finish_reason field of its own.
func responsesStatus(status, incompleteReason string, hasToolCall bool) string {
	switch status {
	case "incomplete":
		switch incompleteReason {
		case "max_output_tokens", "":
			return "length"
		case "content_filter":
			return "content_filter"
		}
		return incompleteReason
	case "completed":
		if hasToolCall {
			return "tool_calls"
		}
		return "stop"
	case "failed", "cancelled":
		return status
	}
	return ""
}

// extractStreamState observes one SSE frame or a non-streaming response body. It
// reports the terminal finish reason and whether the [DONE] sentinel was seen.
func extractStreamState(b []byte) (finishReason string, done bool) {
	payload := sseData(b)
	if len(payload) == 0 {
		return "", false
	}
	if bytes.Equal(payload, []byte("[DONE]")) {
		return "", true
	}
	if payload[0] != '{' {
		return "", false
	}

	type responseObject struct {
		StopReason        string `json:"stop_reason"`
		Status            string `json:"status"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Output []struct {
			Type string `json:"type"`
		} `json:"output"`
	}

	var env struct {
		Type       string `json:"type"`
		StopReason string `json:"stop_reason"`
		Delta      struct {
			StopReason string `json:"stop_reason"`
		} `json:"delta"`
		Choices []struct {
			FinishReason *string `json:"finish_reason"`
		} `json:"choices"`
		// A streamed event wraps the response object; a non-streaming body is
		// the response object itself, so both shapes are read here.
		Response responseObject `json:"response"`
		responseObject
	}
	if err := json.Unmarshal(payload, &env); err != nil {
		return "", false
	}

	if env.Delta.StopReason != "" {
		return normalizeFinishReason(strings.TrimSpace(env.Delta.StopReason)), false
	}
	if env.StopReason != "" {
		return normalizeFinishReason(strings.TrimSpace(env.StopReason)), false
	}
	if env.Response.StopReason != "" {
		return normalizeFinishReason(strings.TrimSpace(env.Response.StopReason)), false
	}
	// Streamed events carry the object under "response"; a non-streaming body is
	// the object itself. Prefer the wrapped one when both are present.
	for _, resp := range []responseObject{env.Response, env.responseObject} {
		if resp.Status == "" {
			continue
		}
		incompleteReason := ""
		if resp.IncompleteDetails != nil {
			incompleteReason = strings.TrimSpace(resp.IncompleteDetails.Reason)
		}
		hasToolCall := false
		for _, item := range resp.Output {
			switch item.Type {
			case "function_call", "custom_tool_call", "mcp_call", "local_shell_call":
				hasToolCall = true
			}
		}
		if reason := responsesStatus(strings.TrimSpace(resp.Status), incompleteReason, hasToolCall); reason != "" {
			return reason, false
		}
	}
	for _, choice := range env.Choices {
		if choice.FinishReason != nil {
			if reason := strings.TrimSpace(*choice.FinishReason); reason != "" {
				return normalizeFinishReason(reason), false
			}
		}
	}
	return "", false
}
