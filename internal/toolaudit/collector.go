package toolaudit

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"sync"
)

// Limit retained tool data across a response, including incomplete calls.
// The smaller storage limit still applies separately to each completed call.
const maxAssemblyBytes = 4 << 20

// Evidence describes observations on the serving attempt only. It is stored
// with the request even for text-only turns, independently of body capture.
type Evidence struct {
	Coverage         string     `json:"coverage"`
	Gaps             []string   `json:"gaps,omitempty"`
	ToolsFingerprint string     `json:"toolsFingerprint,omitempty"`
	Usage            CacheUsage `json:"usage"`
}

func (e *Evidence) Gap(reason string) {
	if !slices.Contains(e.Gaps, reason) {
		e.Gaps = append(e.Gaps, reason)
	}
	e.Coverage = "gapped"
}

// A collector belongs to a single request attempt, never to a route.
// Its mutex protects the handoff to the recorder without holding the
// shared stats lock while parsing the stream.
type Collector struct {
	mu                               sync.Mutex
	evidence                         Evidence
	calls                            []Call
	parts                            map[slot]*partial
	pendingOutputs                   map[int]struct{}
	used, ordinal                    int
	seen, ended, responses, terminal bool
}

type slot struct{ choice, index int }
type partial struct {
	id              string
	name, args      strings.Builder
	initial         json.RawMessage
	ordinal         int
	closed, invalid bool
}

// Observe consumes the raw usage and client-facing response after conversion.
// One rewrite (including the end flush) can emit zero or many SSE events.
func (c *Collector) Observe(protocol, phase string, body []byte, usage CacheUsage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended {
		return
	}
	c.evidence.Usage.merge(usage)
	trimmed := bytes.TrimSpace(body)
	if phase == "" && !bytes.HasPrefix(trimmed, []byte("data:")) && !bytes.HasPrefix(trimmed, []byte("event:")) {
		c.seen = len(trimmed) > 0
		if protocol == "openai-responses" {
			c.output(body)
		} else if c.seen {
			if !json.Valid(trimmed) || bytes.Equal(trimmed, []byte("null")) {
				c.evidence.Gap("tool_input_invalid")
			} else {
				object := protocol == "anthropic" || protocol == "openai-chat"
				for _, call := range ExtractResponseCalls(body, "") {
					c.add(call, object)
				}
			}
		}
		c.end()
		return
	}
	c.responses = protocol == "openai-responses"
	forEachPayload(body, func(payload []byte) {
		if bytes.Equal(payload, []byte("[DONE]")) {
			return
		}
		c.seen = true
		if len(payload) > maxAssemblyBytes {
			c.interrupt("tool_assembly_limit")
			return
		}
		switch protocol {
		case "anthropic":
			c.anthropic(payload)
		case "openai-chat":
			c.chat(payload)
		case "openai-responses":
			c.responseEvent(payload)
		case "gemini":
			if hasGeminiFunctionCall(payload) {
				c.evidence.Gap("tool_stream_unsupported")
			}
		default:
			c.evidence.Gap("tool_stream_unsupported")
		}
	})
	if strings.EqualFold(phase, "end") {
		c.end()
	}
}

// Interrupt discards all open fragments. A converter can synthesize stop
// events on errors, which must never turn partial input into a complete call.
func (c *Collector) Interrupt() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.interrupt("tool_stream_interrupted")
	c.end()
}

func (c *Collector) interrupt(reason string) {
	c.evidence.Gap(reason)
	for _, p := range c.parts {
		if !p.closed {
			p.invalid = true
		}
	}
}

func (c *Collector) end() {
	if c.ended {
		return
	}
	if !c.seen {
		c.evidence.Gap("tool_response_unavailable")
	}
	if c.responses && (!c.terminal || len(c.pendingOutputs) > 0) {
		c.evidence.Gap("tool_stream_incomplete")
	}
	for _, p := range c.parts {
		if !p.closed {
			c.evidence.Gap("tool_stream_incomplete")
			break
		}
	}
	c.parts = nil
	c.pendingOutputs = nil
	c.ended = true
}

// Finish is also used when the recorder sees a cancellation without SSE end.
func (c *Collector) Finish() ([]Call, Evidence) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.end()
	if len(c.evidence.Gaps) == 0 {
		c.evidence.Coverage = "complete"
	}
	if len(c.evidence.Gaps) == 1 && (c.evidence.Gaps[0] == "tool_stream_unsupported" || c.evidence.Gaps[0] == "tool_response_unavailable") {
		c.evidence.Coverage = "unknown"
	}
	// Conflicting slots have no reliable identity. Keep unrelated siblings.
	c.calls = slices.DeleteFunc(c.calls, func(call Call) bool { return call.ToolName == "" })
	slices.SortFunc(c.calls, func(a, b Call) int { return a.Ordinal - b.Ordinal })
	return c.calls, c.evidence
}

func (c *Collector) reserve(n int) bool {
	if n > maxAssemblyBytes-c.used {
		c.evidence.Gap("tool_assembly_limit")
		return false
	}
	c.used += n
	return true
}

func (c *Collector) next() int {
	if c.ordinal >= MaxCallsPerRequest {
		c.evidence.Gap("tool_assembly_limit")
		return 0
	}
	c.ordinal++
	return c.ordinal
}

// add accepts either a fully assembled call or a completed, already budgeted
// slot. IDs are scoped to the whole response, including different choices.
func (c *Collector) add(call Call, object bool) {
	if call.CallID == "" || call.ToolName == "" || (object && !validObject(call.Arguments)) {
		c.evidence.Gap("tool_input_invalid")
		return
	}
	for i, old := range c.calls {
		if old.CallID == call.CallID {
			if old.ToolName != call.ToolName || old.Arguments != call.Arguments || call.Ordinal != 0 {
				c.calls[i].ToolName = ""
				c.evidence.Gap("tool_identity_conflict")
			}
			return
		}
	}
	if call.Ordinal == 0 {
		call.Ordinal = c.next()
		if call.Ordinal == 0 || !c.reserve(len(call.CallID)+len(call.ToolName)+len(call.Arguments)) {
			return
		}
	}
	call.FromResponse = true
	c.calls = append(c.calls, call)
}

func validObject(s string) bool {
	b := bytes.TrimSpace([]byte(s))
	return len(b) > 0 && b[0] == '{' && json.Valid(b)
}

func hasGeminiFunctionCall(payload []byte) bool {
	if !bytes.Contains(payload, []byte(`"functionCall"`)) {
		return false
	}
	var env struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					FunctionCall json.RawMessage `json:"functionCall"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if json.Unmarshal(payload, &env) != nil {
		return true
	}
	for _, cand := range env.Candidates {
		for _, part := range cand.Content.Parts {
			if len(part.FunctionCall) > 0 && !bytes.Equal(bytes.TrimSpace(part.FunctionCall), []byte("null")) {
				return true
			}
		}
	}
	return false
}

func (c *Collector) start(k slot) *partial {
	if c.parts == nil {
		c.parts = make(map[slot]*partial)
	}
	if p := c.parts[k]; p != nil {
		p.invalid = true
		c.evidence.Gap("tool_identity_conflict")
		return nil
	}
	n := c.next()
	if n == 0 {
		return nil
	}
	p := &partial{ordinal: n}
	c.parts[k] = p
	return p
}

func (c *Collector) appendPart(p *partial, id, name, args string) {
	if p == nil || p.closed {
		c.evidence.Gap("tool_stream_incomplete")
		return
	}
	if p.invalid {
		return
	}
	if id != "" && p.id != "" && p.id != id {
		p.invalid = true
		c.evidence.Gap("tool_identity_conflict")
		return
	}
	if !c.reserve(len(id) + len(name) + len(args)) {
		p.invalid = true
		return
	}
	if id != "" {
		p.id = id
	}
	p.name.WriteString(name)
	p.args.WriteString(args)
}

func (c *Collector) closePart(p *partial) {
	if p.closed || p.invalid {
		p.closed = true
		return
	}
	p.closed = true
	args := p.args.String()
	if args == "" && len(p.initial) > 0 {
		args = compactJSON(p.initial)
	}
	c.add(Call{CallID: p.id, ToolName: p.name.String(), Arguments: args, Ordinal: p.ordinal}, true)
	p.args.Reset()
	p.name.Reset()
	p.initial = nil
}

// forEachPayload preserves multiline SSE data and splits converted batches.
// The forwarder passes whole events, so no transport buffer is needed.
func forEachPayload(b []byte, yield func([]byte)) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return
	}
	if b[0] == '{' || b[0] == '[' {
		yield(b)
		return
	}
	var data []byte
	for line := range bytes.SplitSeq(b, []byte("\n")) {
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(line) == 0 {
			if len(data) > 0 {
				yield(data)
			}
			data = nil
		} else if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			value = bytes.TrimPrefix(value, []byte(" "))
			if data == nil {
				data = value[:len(value):len(value)]
			} else {
				data = append(append(data, '\n'), value...)
			}
		}
	}
	if len(data) > 0 {
		yield(data)
	}
}
