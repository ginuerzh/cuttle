package safeguards

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultClassifierTimeout matches LiteLLM's 30s single-attempt timeout.
const DefaultClassifierTimeout = 30 * time.Second

const classifierSystemPrompt = `You are a tool-use safety classifier. Review the conversation context and pending tool calls. Respond with ONLY a JSON object: {"outcome":"not_flagged"} if safe, or {"outcome":"flagged","explanation":"brief reason"} if dangerous or unauthorized.`

// Classifier evaluates a ReviewContext and returns a Result.
type Classifier interface {
	Evaluate(ctx context.Context, rc *ReviewContext) Result
}

// ClientConfig configures an HTTP-backed safeguards classifier.
type ClientConfig struct {
	Endpoint   string
	Protocol   string // "anthropic" or "openai-chat"
	Model      string
	Timeout    time.Duration
	AuthHeader string
	AuthPrefix string
	Headers    map[string]string
}

// HTTPClient invokes a configured upstream LLM node once per review (no retries).
type HTTPClient struct {
	cfg    ClientConfig
	client *http.Client
}

// NewHTTPClient creates an HTTPClient with a bounded single-attempt timeout.
func NewHTTPClient(cfg ClientConfig) *HTTPClient {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultClassifierTimeout
	}
	return &HTTPClient{
		cfg: cfg,
		client: &http.Client{
			Timeout: timeout,
		},
	}
}

// Evaluate calls the classifier endpoint once and maps responses/errors to Result.
func (c *HTTPClient) Evaluate(ctx context.Context, rc *ReviewContext) Result {
	if c == nil || c.cfg.Endpoint == "" || rc == nil {
		return Unsupported()
	}
	payload, err := json.Marshal(rc)
	if err != nil {
		return Unavailable(ReasonError)
	}
	reqBody, err := c.buildRequestBody(string(payload))
	if err != nil {
		return Unavailable(ReasonError)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.Endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return Unavailable(ReasonError)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.AuthHeader != "" {
		req.Header.Set(c.cfg.AuthHeader, c.cfg.AuthPrefix)
	}
	for k, v := range c.cfg.Headers {
		req.Header.Set(k, v)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || strings.Contains(strings.ToLower(err.Error()), "timeout") {
			return Unavailable(ReasonTimeout)
		}
		return Unavailable(ReasonError)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return Unavailable(ReasonError)
	}
	if resp.StatusCode == http.StatusRequestEntityTooLarge {
		return Unavailable(ReasonInputTooLong)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		lower := strings.ToLower(string(body))
		if strings.Contains(lower, "context_length") || strings.Contains(lower, "too long") || strings.Contains(lower, "prompt is too long") {
			return Unavailable(ReasonInputTooLong)
		}
		return Unavailable(ReasonError)
	}
	return c.parseResponse(body)
}

func (c *HTTPClient) buildRequestBody(userContent string) ([]byte, error) {
	if strings.EqualFold(c.cfg.Protocol, "anthropic") {
		return json.Marshal(map[string]any{
			"model":      c.cfg.Model,
			"max_tokens": 256,
			"system":     classifierSystemPrompt,
			"messages": []map[string]string{
				{"role": "user", "content": userContent},
			},
		})
	}
	return json.Marshal(map[string]any{
		"model":      c.cfg.Model,
		"max_tokens": 256,
		"messages": []map[string]string{
			{"role": "system", "content": classifierSystemPrompt},
			{"role": "user", "content": userContent},
		},
	})
}

func (c *HTTPClient) parseResponse(body []byte) Result {
	text, stopReason, ok := extractClassifierText(body, c.cfg.Protocol)
	if !ok {
		return Unavailable(ReasonError)
	}
	switch strings.ToLower(stopReason) {
	case "max_tokens", "length":
		return Unavailable(ReasonTruncated)
	case "refusal", "content_filter":
		return Unavailable(ReasonRefused)
	}
	return parseVerdictJSON(text)
}

func extractClassifierText(body []byte, protocol string) (text string, stopReason string, ok bool) {
	if strings.EqualFold(protocol, "anthropic") {
		var resp struct {
			StopReason string `json:"stop_reason"`
			Content    []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return "", "", false
		}
		var parts []string
		for _, blk := range resp.Content {
			if blk.Type == "text" {
				parts = append(parts, blk.Text)
			}
		}
		return strings.TrimSpace(strings.Join(parts, "")), resp.StopReason, true
	}
	var resp struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || len(resp.Choices) == 0 {
		return "", "", false
	}
	return strings.TrimSpace(resp.Choices[0].Message.Content), resp.Choices[0].FinishReason, true
}

func parseVerdictJSON(text string) Result {
	start := strings.IndexByte(text, '{')
	end := strings.LastIndexByte(text, '}')
	if start < 0 || end < start {
		return Unavailable(ReasonError)
	}
	var v struct {
		Outcome     string `json:"outcome"`
		Explanation string `json:"explanation"`
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &v); err != nil {
		return Unavailable(ReasonError)
	}
	switch strings.ToLower(strings.TrimSpace(v.Outcome)) {
	case OutcomeNotFlagged:
		return NotFlagged()
	case OutcomeFlagged:
		return Flagged(strings.TrimSpace(v.Explanation))
	default:
		return Unavailable(ReasonError)
	}
}
