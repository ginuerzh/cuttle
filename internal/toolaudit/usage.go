package toolaudit

import (
	"bytes"
	"encoding/json"
)

// UsageDetails carries the finer-grained usage counters not stored in the basic
// token columns.
type UsageDetails struct {
	CacheWrite int
	Reasoning  int
}

// HasAny reports whether any usage detail was found.
func (u UsageDetails) HasAny() bool { return u.CacheWrite > 0 || u.Reasoning > 0 }

type usageDetailFields struct {
	CacheWriteTokens int `json:"cache_write_tokens"`
	ReasoningTokens  int `json:"reasoning_tokens"`
}

type usageBlock struct {
	CacheCreationInputTokens int               `json:"cache_creation_input_tokens"`
	InputTokensDetails       usageDetailFields `json:"input_tokens_details"`
	CompletionTokensDetails  usageDetailFields `json:"completion_tokens_details"`
	OutputTokensDetails      usageDetailFields `json:"output_tokens_details"`
}

type usageEnvelope struct {
	Usage   usageBlock `json:"usage"`
	Message *struct {
		Usage usageBlock `json:"usage"`
	} `json:"message"`
	Response *struct {
		Usage usageBlock `json:"usage"`
	} `json:"response"`
	UsageMetadata *struct {
		ThoughtsTokenCount int `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
}

// ExtractUsage reads cache-write and reasoning token counts from a JSON body or
// an SSE frame, taking the maximum over every known protocol path.
func ExtractUsage(b []byte) UsageDetails {
	if len(b) == 0 {
		return UsageDetails{}
	}
	var out UsageDetails
	for _, payload := range usagePayloads(b) {
		var env usageEnvelope
		if json.Unmarshal(payload, &env) != nil {
			continue
		}
		addUsageBlock(&out, env.Usage)
		if env.Message != nil {
			addUsageBlock(&out, env.Message.Usage)
		}
		if env.Response != nil {
			addUsageBlock(&out, env.Response.Usage)
		}
		if env.UsageMetadata != nil && env.UsageMetadata.ThoughtsTokenCount > out.Reasoning {
			out.Reasoning = env.UsageMetadata.ThoughtsTokenCount
		}
	}
	return out
}

func addUsageBlock(out *UsageDetails, u usageBlock) {
	cw := u.CacheCreationInputTokens
	if u.InputTokensDetails.CacheWriteTokens > cw {
		cw = u.InputTokensDetails.CacheWriteTokens
	}
	if cw > out.CacheWrite {
		out.CacheWrite = cw
	}
	reason := max(u.CompletionTokensDetails.ReasoningTokens, u.OutputTokensDetails.ReasoningTokens)
	if reason > out.Reasoning {
		out.Reasoning = reason
	}
}

// usagePayloads returns the JSON payloads of an SSE body or a single JSON body.
func usagePayloads(b []byte) [][]byte {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '{' || trimmed[0] == '[' {
		return [][]byte{trimmed}
	}
	var out [][]byte
	for _, line := range bytes.Split(trimmed, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		v := bytes.TrimSpace(line[len("data:"):])
		if len(v) == 0 || bytes.Equal(v, []byte("[DONE]")) {
			continue
		}
		out = append(out, v)
	}
	return out
}
