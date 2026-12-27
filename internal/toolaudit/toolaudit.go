// Package toolaudit extracts structured tool-call and audit facts from LLM
// request and response bodies across the four supported wire protocols.
package toolaudit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"strings"

	"github.com/ginuerzh/cuttle/internal/tokenest"
)

const (
	MaxArgumentsBytes  = 8 << 10
	MaxToolNameBytes   = 128
	MaxCallsPerRequest = 256
)

// Call is one extracted tool invocation.
type Call struct {
	CallID       string `json:"callId"`
	ToolName     string `json:"toolName"`
	Arguments    string `json:"arguments,omitempty"`
	Pairing      string `json:"pairing,omitempty"`
	Ordinal      int    `json:"-"`
	FromResponse bool   `json:"-"`
}

// Result is one extracted tool result paired by call id.
type Result struct {
	CallID      string `json:"callId"`
	Result      string `json:"result,omitempty"`
	IsError     bool   `json:"isError,omitempty"`
	Status      string `json:"resultStatus,omitempty"`
	Fingerprint string `json:"-"`
}

// Facts bundles the per-request audit extracts.
type Facts struct {
	Calls            []Call
	Results          []Result
	GenParams        string
	ContentCounts    string
	SystemSHA256     string
	SystemTokens     int
	ToolsFingerprint string
}

// HasAny reports whether f carries anything worth recording.
func (f Facts) HasAny() bool {
	return len(f.Calls) > 0 || len(f.Results) > 0 || f.GenParams != "" ||
		f.ContentCounts != "" || f.SystemSHA256 != "" || f.ToolsFingerprint != ""
}

// GenerationParams is the JSON payload stored in requests.gen_params.
type GenerationParams struct {
	MaxTokens   *int     `json:"maxTokens,omitempty"`
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"topP,omitempty"`
	HasStop     bool     `json:"hasStop,omitempty"`
	ToolChoice  string   `json:"toolChoice,omitempty"`
}

// ContentCounts is the JSON payload stored in requests.content_counts.
type ContentCounts struct {
	TextBlocks     int `json:"textBlocks,omitempty"`
	ThinkingBlocks int `json:"thinkingBlocks,omitempty"`
	ImageBlocks    int `json:"imageBlocks,omitempty"`
	DocumentBlocks int `json:"documentBlocks,omitempty"`
	TextTokens     int `json:"textTokens,omitempty"`
	ThinkingTokens int `json:"thinkingTokens,omitempty"`
	ImageTokens    int `json:"imageTokens,omitempty"`
	DocumentTokens int `json:"documentTokens,omitempty"`
}

func requestProtocol(uri string) string {
	if i := strings.IndexByte(uri, '?'); i >= 0 {
		uri = uri[:i]
	}
	switch {
	case uri == "/v1/messages" || uri == "/v1/messages/count_tokens":
		return "anthropic"
	case uri == "/v1/chat/completions":
		return "chat"
	case uri == "/v1/responses":
		return "responses"
	case strings.HasPrefix(uri, "/v1beta/models/"):
		return "gemini"
	}
	return ""
}

func isCountTokensURI(uri string) bool {
	if i := strings.IndexByte(uri, '?'); i >= 0 {
		uri = uri[:i]
	}
	return uri == "/v1/messages/count_tokens"
}

func nonEmptyRaw(raw json.RawMessage) bool {
	t := strings.TrimSpace(string(raw))
	if t == "" || t == "null" {
		return false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s != ""
	}
	var arr []json.RawMessage
	if json.Unmarshal(raw, &arr) == nil {
		return len(arr) > 0
	}
	return true
}

func normalizeToolChoice(raw json.RawMessage) string {
	t := strings.TrimSpace(string(raw))
	if t == "" || t == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Function *struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	name := obj.Name
	if name == "" && obj.Function != nil {
		name = obj.Function.Name
	}
	if obj.Type == "" {
		return name
	}
	if name == "" {
		return obj.Type
	}
	return obj.Type + ":" + name
}

func marshalParams(p GenerationParams) string {
	if p.MaxTokens == nil && p.Temperature == nil && p.TopP == nil && !p.HasStop && p.ToolChoice == "" {
		return ""
	}
	b, err := json.Marshal(p)
	if err != nil {
		return ""
	}
	return string(b)
}

func marshalCounts(c ContentCounts) string {
	if c == (ContentCounts{}) {
		return ""
	}
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return string(b)
}

func textTokens(s string) int {
	if s == "" {
		return 0
	}
	return int(math.Ceil(tokenest.EstimateText(s)))
}

type contentCounter struct {
	ContentCounts
}

func (c *contentCounter) addText(s string) {
	c.TextBlocks++
	c.TextTokens += textTokens(s)
}

func (c *contentCounter) addThinking(s string) {
	c.ThinkingBlocks++
	c.ThinkingTokens += textTokens(s)
}

func (c *contentCounter) addImage() {
	c.ImageBlocks++
	c.ImageTokens += tokenest.ImageTokens
}

func (c *contentCounter) addDocument() {
	c.DocumentBlocks++
	c.DocumentTokens += tokenest.DocumentTokens
}

// blocks walks an array of typed content blocks shared by the Anthropic,
// Responses and Chat content-part shapes.
func (c *contentCounter) blocks(raw json.RawMessage) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			c.addText(s)
		}
		return
	}
	if trimmed[0] != '[' {
		return
	}
	var parts []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Thinking string `json:"thinking"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return
	}
	for _, p := range parts {
		switch strings.ToLower(strings.TrimSpace(p.Type)) {
		case "text", "input_text", "output_text":
			c.addText(p.Text)
		case "thinking", "reasoning_text", "reasoning":
			c.addThinking(p.Text + p.Thinking)
		case "image", "input_image", "image_url":
			c.addImage()
		case "document", "input_file", "file":
			c.addDocument()
		}
	}
}

func normalizeSystemParts(parts []string) (string, int) {
	joined := strings.Join(parts, "\n")
	norm := strings.Join(strings.Fields(joined), " ")
	if norm == "" {
		return "", 0
	}
	sum := sha256.Sum256([]byte(norm))
	tokens := int(math.Ceil(tokenest.EstimateText(norm) * tokenest.DefaultSafetyFactor))
	return hex.EncodeToString(sum[:]), tokens
}

// ExtractRequest parses one request body and returns the audit facts found.
// Unknown shapes and count_tokens requests yield zero facts.
func ExtractRequest(uri string, body []byte) Facts {
	proto := requestProtocol(uri)
	if proto == "" || isCountTokensURI(uri) || len(body) == 0 {
		return Facts{}
	}

	var f Facts
	var counter contentCounter
	var systemParts []string

	switch proto {
	case "anthropic":
		var env struct {
			Tools     json.RawMessage `json:"tools"`
			System    json.RawMessage `json:"system"`
			Messages  []anthropicMsg  `json:"messages"`
			MaxTokens *int            `json:"max_tokens"`
			Temp      *float64        `json:"temperature"`
			TopP      *float64        `json:"top_p"`
			Stop      json.RawMessage `json:"stop_sequences"`
			Choice    json.RawMessage `json:"tool_choice"`
		}
		if json.Unmarshal(body, &env) != nil {
			return Facts{}
		}
		f.ToolsFingerprint = toolsFingerprint(env.Tools)
		systemParts = append(systemParts, rawSystemTexts(env.System)...)
		for _, m := range env.Messages {
			counter.blocks(m.Content)
		}
		appendAnthropicCalls(&f, env.Messages)
		f.GenParams = marshalParams(GenerationParams{
			MaxTokens: env.MaxTokens, Temperature: env.Temp, TopP: env.TopP,
			HasStop: nonEmptyRaw(env.Stop), ToolChoice: normalizeToolChoice(env.Choice),
		})

	case "chat":
		var env struct {
			Tools     json.RawMessage `json:"tools"`
			Messages  []chatMsg       `json:"messages"`
			MaxTokens *int            `json:"max_tokens"`
			MaxComp   *int            `json:"max_completion_tokens"`
			Temp      *float64        `json:"temperature"`
			TopP      *float64        `json:"top_p"`
			Stop      json.RawMessage `json:"stop"`
			Choice    json.RawMessage `json:"tool_choice"`
		}
		if json.Unmarshal(body, &env) != nil {
			return Facts{}
		}
		f.ToolsFingerprint = toolsFingerprint(env.Tools)
		for _, m := range env.Messages {
			counter.blocks(m.Content)
			if m.ReasoningContent != "" {
				counter.addThinking(m.ReasoningContent)
			}
			if strings.EqualFold(m.Role, "system") || strings.EqualFold(m.Role, "developer") {
				for _, t := range rawSystemTexts(m.Content) {
					systemParts = append(systemParts, t)
				}
			}
		}
		appendChatCalls(&f, env.Messages)
		maxTokens := env.MaxTokens
		if maxTokens == nil {
			maxTokens = env.MaxComp
		}
		f.GenParams = marshalParams(GenerationParams{
			MaxTokens: maxTokens, Temperature: env.Temp, TopP: env.TopP,
			HasStop: nonEmptyRaw(env.Stop), ToolChoice: normalizeToolChoice(env.Choice),
		})

	case "responses":
		var env struct {
			Tools        json.RawMessage `json:"tools"`
			Input        json.RawMessage `json:"input"`
			Instructions string          `json:"instructions"`
			MaxOutput    *int            `json:"max_output_tokens"`
			Temp         *float64        `json:"temperature"`
			TopP         *float64        `json:"top_p"`
			Choice       json.RawMessage `json:"tool_choice"`
		}
		if json.Unmarshal(body, &env) != nil {
			return Facts{}
		}
		f.ToolsFingerprint = toolsFingerprint(env.Tools)
		if env.Instructions != "" {
			systemParts = append(systemParts, env.Instructions)
		}
		inputTrimmed := bytes.TrimSpace(env.Input)
		if len(inputTrimmed) > 0 && inputTrimmed[0] == '[' {
			var items []responsesItem
			if json.Unmarshal(inputTrimmed, &items) == nil {
				for _, it := range items {
					if len(bytes.TrimSpace(it.Content)) > 0 {
						counter.blocks(it.Content)
					} else {
						switch it.Type {
						case "input_text", "text":
							counter.addText(it.Text)
						case "input_image":
							counter.addImage()
						case "input_file":
							counter.addDocument()
						case "reasoning":
							counter.addThinking(it.Text)
						}
					}
					if strings.EqualFold(it.Role, "system") || strings.EqualFold(it.Role, "developer") {
						for _, t := range rawSystemTexts(it.Content) {
							systemParts = append(systemParts, t)
						}
					}
				}
				appendResponsesCalls(&f, items)
			}
		} else if len(inputTrimmed) > 0 {
			counter.blocks(env.Input)
		}
		f.GenParams = marshalParams(GenerationParams{
			MaxTokens: env.MaxOutput, Temperature: env.Temp, TopP: env.TopP,
			ToolChoice: normalizeToolChoice(env.Choice),
		})

	case "gemini":
		var env struct {
			Tools             json.RawMessage `json:"tools"`
			SystemInstruction *struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"systemInstruction"`
			SystemInstructionSnake *struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"system_instruction"`
			Contents         []geminiContent `json:"contents"`
			GenerationConfig struct {
				MaxOutputTokens *int     `json:"maxOutputTokens"`
				Temperature     *float64 `json:"temperature"`
				TopP            *float64 `json:"topP"`
				StopSequences   []string `json:"stopSequences"`
			} `json:"generationConfig"`
			ToolConfig *struct {
				FunctionCallingConfig struct {
					Mode string `json:"mode"`
				} `json:"functionCallingConfig"`
			} `json:"toolConfig"`
		}
		if json.Unmarshal(body, &env) != nil {
			return Facts{}
		}
		f.ToolsFingerprint = toolsFingerprint(env.Tools)
		if env.SystemInstruction != nil {
			for _, p := range env.SystemInstruction.Parts {
				systemParts = append(systemParts, p.Text)
			}
		}
		if env.SystemInstructionSnake != nil {
			for _, p := range env.SystemInstructionSnake.Parts {
				systemParts = append(systemParts, p.Text)
			}
		}
		for _, c := range env.Contents {
			for _, part := range c.Parts {
				switch {
				case part.Thought:
					counter.addThinking(part.Text)
				case part.Text != "":
					counter.addText(part.Text)
				case part.InlineData != nil:
					countMedia(&counter, part.InlineData.MimeType)
				case part.FileData != nil:
					countMedia(&counter, part.FileData.MimeType)
				}
			}
		}
		appendGeminiCalls(&f, env.Contents)
		mode := ""
		if env.ToolConfig != nil {
			mode = env.ToolConfig.FunctionCallingConfig.Mode
		}
		f.GenParams = marshalParams(GenerationParams{
			MaxTokens:   env.GenerationConfig.MaxOutputTokens,
			Temperature: env.GenerationConfig.Temperature,
			TopP:        env.GenerationConfig.TopP,
			HasStop:     len(env.GenerationConfig.StopSequences) > 0,
			ToolChoice:  mode,
		})
	}

	if fp, tokens := normalizeSystemParts(systemParts); fp != "" {
		f.SystemSHA256 = fp
		f.SystemTokens = tokens
	}
	f.ContentCounts = marshalCounts(counter.ContentCounts)

	return f
}

func countMedia(counter *contentCounter, mime string) {
	if strings.HasPrefix(strings.ToLower(mime), "image/") {
		counter.addImage()
		return
	}
	counter.addDocument()
}

// rawSystemTexts returns the plain-text segments of a system field that may be
// a string, an array of text blocks, or content parts.
func rawSystemTexts(raw json.RawMessage) []string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			return []string{s}
		}
		return nil
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return nil
	}
	var out []string
	for _, b := range blocks {
		if t := strings.ToLower(strings.TrimSpace(b.Type)); t != "" && t != "text" && t != "input_text" {
			continue
		}
		if b.Text != "" {
			out = append(out, b.Text)
		}
	}
	return out
}
