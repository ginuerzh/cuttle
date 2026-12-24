package safeguards

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
)

// ToolUse contains the exact client-visible ID and arguments after conversion.
type ToolUse struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}
type block struct {
	Type string `json:"type"`
	ToolUse
}
type pending struct {
	ToolUse
	fragments       []byte
	partial, closed bool
	reason          string
}
type collector struct {
	mu            sync.Mutex
	tools         []*pending
	byIndex       map[int]*pending
	last          *pending
	size          int
	invalid, done bool
}

const maxReviewBytes = 4 << 20
const maxCalls = 256

func (c *collector) start(index int, b block, closed bool) {
	c.last = nil
	if c.byIndex == nil {
		c.byIndex = make(map[int]*pending)
	}
	if _, exists := c.byIndex[index]; exists {
		c.invalid = true
		return
	}
	if b.Type != "tool_use" {
		return
	}
	c.size += len(b.ID) + len(b.Name) + len(b.Input)
	if len(c.tools) >= maxCalls || c.size > maxReviewBytes || strings.TrimSpace(b.ID) == "" {
		c.invalid = true
		return
	}
	p := &pending{ToolUse: b.ToolUse, closed: closed}
	c.tools = append(c.tools, p)
	c.byIndex[index] = p
	c.last = p
}

func (c *collector) evaluate(ctx context.Context, rc *ReviewContext, clf Classifier, stop string) Result {
	if c.invalid {
		return Result{Type: TypeDangerousToolUse, Status: Status{Type: StatusUnsupported}}
	}
	if stop == "max_tokens" && c.last != nil {
		c.last.reason = ReasonTruncated
	}
	out := make(map[string]Verdict, len(c.tools))
	counts := make(map[string]int)
	for _, p := range c.tools {
		counts[p.ID]++
	}
	for _, p := range c.tools {
		if p.partial && len(p.fragments) > 0 {
			p.Input = p.fragments
		}
		switch {
		case !p.closed:
			p.reason = ReasonTruncated
		case counts[p.ID] != 1 || strings.TrimSpace(p.Name) == "":
			p.reason = ReasonError
		case !bytes.HasPrefix(bytes.TrimSpace(p.Input), []byte("{")) || !json.Valid(p.Input):
			p.reason = ReasonTruncated
		}
		if p.reason != "" {
			out[p.ID] = Unavailable(p.reason)
			continue
		}
		rc.PendingToolUses = append(rc.PendingToolUses, p.ToolUse)
	}
	if len(rc.PendingToolUses) > 0 {
		verdicts := clf.Evaluate(ctx, rc)
		for _, u := range rc.PendingToolUses {
			v := verdicts[u.ID]
			if v.Type != StatusUnavailable && (v.Type != StatusEvaluated || (v.Outcome != OutcomeFlagged && v.Outcome != OutcomeNotFlagged)) {
				v = Unavailable(ReasonError)
			}
			out[u.ID] = v
		}
	}
	return available(out)
}

// A native verdict is authoritative. Only an explicit unsupported response
// permits the configured fallback to issue its own decision.
func answered(raw json.RawMessage) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return false
	}
	var results []Result
	return json.Unmarshal(raw, &results) != nil || len(results) != 1 || results[0].Type != TypeDangerousToolUse || results[0].Status.Type != StatusUnsupported
}

func reviewBody(ctx context.Context, rc *ReviewContext, clf Classifier, data []byte) []byte {
	var msg struct {
		Type    string          `json:"type"`
		Content []block         `json:"content"`
		Stop    string          `json:"stop_reason"`
		Results json.RawMessage `json:"safeguard_results"`
	}
	if json.Unmarshal(data, &msg) != nil || msg.Type != "message" || msg.Content == nil || answered(msg.Results) {
		return data
	}
	c := &rc.stream
	for i, b := range msg.Content {
		c.start(i, b, true)
	}
	out, _ := InjectNonStreaming(data, c.evaluate(ctx, rc, clf, msg.Stop))
	return out
}

type event struct {
	Type  string `json:"type"`
	Index *int   `json:"index"`
	Block block  `json:"content_block"`
	Delta struct {
		Type    string          `json:"type"`
		Partial *string         `json:"partial_json"`
		Stop    string          `json:"stop_reason"`
		Results json.RawMessage `json:"safeguard_results"`
	} `json:"delta"`
}

func (c *collector) frame(ctx context.Context, rc *ReviewContext, clf Classifier, frame []byte) []byte {
	data := extractSSEData(frame)
	if c.done || len(data) == 0 {
		return frame
	}
	var e event
	if json.Unmarshal(data, &e) != nil {
		c.invalid = true
		return frame
	}
	switch e.Type {
	case "error", "message_stop":
		c.done = true
	case "message_delta":
		if e.Delta.Stop == "" {
			return frame
		}
		c.done = true
		if answered(e.Delta.Results) {
			return frame
		}
		out, _ := InjectMessageDelta(frame, c.evaluate(ctx, rc, clf, e.Delta.Stop))
		return out
	case "content_block_start", "content_block_delta", "content_block_stop":
		if e.Index == nil || *e.Index < 0 {
			c.invalid = true
			return frame
		}
		i := *e.Index
		p := c.byIndex[i]
		switch e.Type {
		case "content_block_start":
			c.start(i, e.Block, false)
		case "content_block_stop":
			if p != nil {
				p.closed = true
			}
		case "content_block_delta":
			if e.Delta.Type != "input_json_delta" {
				return frame
			}
			if p == nil || p.closed || e.Delta.Partial == nil {
				c.invalid = true
				return frame
			}
			c.size += len(*e.Delta.Partial)
			if c.size > maxReviewBytes {
				c.invalid = true
				return frame
			}
			p.partial = true
			p.fragments = append(p.fragments, *e.Delta.Partial...)
		}
	}
	return frame
}

// Review processes each complete SSE frame separately. A single conversion
// can emit several frames, including the final delta and message_stop.
func (s *Store) Review(ctx context.Context, sid, phase string, data []byte, clf Classifier) []byte {
	if phase == "" {
		if rc := s.Take(sid); rc != nil {
			return reviewBody(ctx, rc, clf, data)
		}
		return data
	}
	s.mu.Lock()
	entry, ok := s.items[sid]
	if ok && s.ttl > 0 && s.now().Sub(entry.createdAt) > s.ttl {
		delete(s.items, sid)
		ok = false
	}
	s.mu.Unlock()
	if !ok {
		return data
	}
	rc := entry.rc
	c := &rc.stream
	c.mu.Lock()
	defer c.mu.Unlock()
	var out bytes.Buffer
	start := 0
	for i := 0; i < len(data); {
		n := bytes.IndexByte(data[i:], '\n')
		if n < 0 {
			break
		}
		end := i + n + 1
		if n == 0 || n == 1 && data[i] == '\r' {
			out.Write(c.frame(ctx, rc, clf, data[start:end]))
			start = end
		}
		i = end
	}
	if start < len(data) {
		out.Write(c.frame(ctx, rc, clf, data[start:]))
	}
	if c.done || phase == "end" {
		c.done = true
		s.mu.Lock()
		if s.items[sid].rc == rc {
			delete(s.items, sid)
		}
		s.mu.Unlock()
	}
	return out.Bytes()
}
