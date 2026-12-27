package toolaudit

import (
	"bytes"
	"encoding/json"
	"math"
)

// UsageDetails carries the finer-grained usage counters not stored in the basic
// token columns.
type UsageDetails struct {
	CacheWrite int
	Reasoning  int
}

func (u UsageDetails) HasAny() bool { return u.CacheWrite > 0 || u.Reasoning > 0 }

// CacheUsage preserves counter presence. A nil pointer means unreported,
// including when the provider omits the whole usage block.
type CacheUsage struct {
	Protocol      string `json:"protocol,omitempty"`
	ReportedInput *int64 `json:"reportedInput,omitempty"`
	Read          *int64 `json:"read,omitempty"`
	Write         *int64 `json:"write,omitempty"`
	TotalInput    *int64 `json:"totalInput,omitempty"`
}

// Keep the latest reported value of each field within the current attempt.
// A later output-only delta must not erase the input usage at message_start.
func (u *CacheUsage) merge(next CacheUsage) {
	if next.ReportedInput == nil && next.Read == nil && next.Write == nil && (next.Protocol == "" || next.Protocol == u.Protocol) {
		return
	}
	if next.Protocol != "" {
		u.Protocol = next.Protocol
	}
	if next.ReportedInput != nil {
		u.ReportedInput = next.ReportedInput
	}
	if next.Read != nil {
		u.Read = next.Read
	}
	if next.Write != nil {
		u.Write = next.Write
	}
	u.TotalInput = nil
	if u.ReportedInput == nil || *u.ReportedInput < 0 || (u.Read != nil && *u.Read < 0) || (u.Write != nil && *u.Write < 0) {
		return
	}
	total := *u.ReportedInput
	switch u.Protocol {
	case "anthropic":
		if u.Read == nil || u.Write == nil || *u.Read > math.MaxInt64-total {
			return
		}
		total += *u.Read
		if *u.Write > math.MaxInt64-total {
			return
		}
		total += *u.Write
	case "chat", "responses", "openai-chat", "openai-responses", "gemini":
		if u.Read != nil && *u.Read > total {
			return
		}
	default:
		return
	}
	u.TotalInput = &total
}

type usageDetailFields struct {
	Cached           *int64 `json:"cached_tokens"`
	CacheWriteTokens *int64 `json:"cache_write_tokens"`
	ReasoningTokens  int    `json:"reasoning_tokens"`
}

type usageBlock struct {
	Input                    *int64            `json:"input_tokens"`
	Prompt                   *int64            `json:"prompt_tokens"`
	CacheRead                *int64            `json:"cache_read_input_tokens"`
	CacheCreationInputTokens *int64            `json:"cache_creation_input_tokens"`
	PromptTokensDetails      usageDetailFields `json:"prompt_tokens_details"`
	InputTokensDetails       usageDetailFields `json:"input_tokens_details"`
	CompletionTokensDetails  usageDetailFields `json:"completion_tokens_details"`
	OutputTokensDetails      usageDetailFields `json:"output_tokens_details"`
}

type usageEnvelope struct {
	Usage   *usageBlock `json:"usage"`
	Message *struct {
		Usage *usageBlock `json:"usage"`
	} `json:"message"`
	Response *struct {
		Usage *usageBlock `json:"usage"`
	} `json:"response"`
	UsageMetadata *struct {
		Prompt             *int64 `json:"promptTokenCount"`
		Cached             *int64 `json:"cachedContentTokenCount"`
		ThoughtsTokenCount int    `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
}

func ExtractUsage(b []byte) UsageDetails {
	details, _ := InspectUsage(b, "")
	return details
}

// InspectUsage reads original upstream bytes, before protocol conversion.
// Keep the original maxima for existing charts independent of diagnostics.
func InspectUsage(b []byte, protocol string) (UsageDetails, CacheUsage) {
	var details UsageDetails
	cache := CacheUsage{Protocol: protocol}
	if !bytes.Contains(b, []byte("usage")) {
		return details, cache
	}
	forEachPayload(b, func(payload []byte) {
		var env usageEnvelope
		if json.Unmarshal(payload, &env) != nil {
			return
		}
		add := func(u *usageBlock) {
			if u == nil {
				return
			}
			for _, cw := range []*int64{u.CacheCreationInputTokens, u.InputTokensDetails.CacheWriteTokens} {
				if cw != nil && *cw > int64(details.CacheWrite) {
					details.CacheWrite = int(*cw)
				}
			}
			details.Reasoning = max(details.Reasoning, u.CompletionTokensDetails.ReasoningTokens, u.OutputTokensDetails.ReasoningTokens)
			switch protocol {
			case "anthropic":
				cache.merge(CacheUsage{ReportedInput: u.Input, Read: u.CacheRead, Write: u.CacheCreationInputTokens})
			case "chat", "openai-chat":
				cache.merge(CacheUsage{ReportedInput: u.Prompt, Read: u.PromptTokensDetails.Cached, Write: u.PromptTokensDetails.CacheWriteTokens})
			case "responses", "openai-responses":
				cache.merge(CacheUsage{ReportedInput: u.Input, Read: u.InputTokensDetails.Cached, Write: u.InputTokensDetails.CacheWriteTokens})
			}
		}
		add(env.Usage)
		if env.Message != nil {
			add(env.Message.Usage)
		}
		if env.Response != nil {
			add(env.Response.Usage)
		}
		if u := env.UsageMetadata; u != nil {
			details.Reasoning = max(details.Reasoning, u.ThoughtsTokenCount)
			if protocol == "gemini" {
				cache.merge(CacheUsage{ReportedInput: u.Prompt, Read: u.Cached})
			}
		}
	})
	return details, cache
}
