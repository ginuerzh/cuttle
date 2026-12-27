package toolaudit

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Compare the stateless extractor and assembly on exactly the same frames.
// Match individual IDs, not just totals (a duplicate can conceal a loss).
func TestCollectorTerminalFixtures(t *testing.T) {
	const block = `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"z","name":"read","input":{}}}`
	const delta = `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"x\":"}}`
	const rest = `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"文\"}"}}`
	const sibling = `{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"a","name":"empty","input":{}}}`
	const stop = `{"type":"content_block_stop","index":1}`
	const stop2 = `{"type":"content_block_stop","index":2}`
	const chat = `{"choices":[{"index":1,"delta":{"tool_calls":[{"index":0,"id":"z","function":{"name":"re","arguments":"{\"x\":"}}]}},{"index":0,"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"empty","arguments":"{}"}}]}}]}`
	const finish = `{"choices":[{"index":0,"finish_reason":"tool_calls"},{"index":1,"delta":{"tool_calls":[{"index":0,"function":{"name":"ad","arguments":"\"文\"}"}}]},"finish_reason":"tool_calls"}]}`
	const terminal = `{"type":"response.completed","response":{"output":[{"type":"function_call","call_id":"z","name":"read","arguments":"{\"x\":\"文\"}"},{"type":"custom_tool_call","call_id":"a","name":"empty","input":"{}"}]}}`
	for _, tc := range []struct {
		name, protocol string
		frames         []string
		ids            []string
		baseline       int
		gap            string
	}{
		{"blocks", "anthropic", []string{block, delta, sibling, stop2, rest, stop}, []string{"z", "a"}, 0, ""},
		{"open sibling", "anthropic", []string{block, delta, sibling, stop2}, []string{"a"}, 0, "tool_stream_incomplete"},
		{"invalid sibling", "anthropic", []string{block, delta, sibling, stop, stop2}, []string{"a"}, 0, "tool_input_invalid"},
		{"choices", "openai-chat", []string{chat, finish, "[DONE]"}, []string{"z", "a"}, 0, ""},
		{"missing finish", "openai-chat", []string{chat, "[DONE]"}, nil, 0, "tool_stream_incomplete"},
		{"wrong finish", "openai-chat", []string{chat, strings.Replace(finish, "tool_calls", "length", 1)}, []string{"z"}, 0, "tool_stream_incomplete"},
		{"identity conflict", "openai-chat", []string{chat, strings.Replace(finish, `"function"`, `"id":"other","function"`, 1)}, []string{"a"}, 0, "tool_identity_conflict"},
		{"responses", "openai-responses", []string{terminal, terminal}, []string{"z", "a"}, 4, ""},
		{"failed response", "openai-responses", []string{strings.Replace(terminal, "response.completed", "response.failed", 1)}, []string{"z", "a"}, 2, ""},
		{"incomplete response", "openai-responses", []string{strings.Replace(strings.Replace(terminal, "response.completed", "response.incomplete", 1), `"name":"empty"`, `"name":"empty","status":"in_progress"`, 1)}, []string{"z"}, 2, "tool_stream_incomplete"},
		{"omitted sibling", "openai-responses", []string{`{"type":"response.output_item.added","output_index":2,"item":{"type":"function_call"}}`, terminal}, []string{"z", "a"}, 2, "tool_stream_incomplete"},
		{"ambiguous slots", "openai-chat", []string{strings.Replace(chat, `"id":"a"`, `"id":"z"`, 1), finish}, nil, 0, "tool_identity_conflict"},
		{"missing terminal", "openai-responses", []string{`{"type":"response.function_call_arguments.done","arguments":"{}"}`}, nil, 0, "tool_stream_incomplete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var c Collector
			var old int
			for _, frame := range tc.frames {
				b := []byte("data: " + frame + "\r\n\r\n")
				old += len(ExtractResponseCalls(b, "event"))
				before := bytes.Clone(b)
				c.Observe(tc.protocol, "event", b, CacheUsage{})
				if !bytes.Equal(before, b) {
					t.Fatal("input modified")
				}
			}
			c.Observe(tc.protocol, "end", nil, CacheUsage{})
			got, e := c.Finish()
			if old != tc.baseline || len(got) != len(tc.ids) || (tc.gap == "" && e.Coverage != "complete") || (tc.gap != "" && (!slices.Contains(e.Gaps, tc.gap) || e.Coverage != "gapped")) {
				t.Fatalf("baseline=%d calls=%+v evidence=%+v", old, got, e)
			}
			for i, call := range got {
				if call.CallID != tc.ids[i] || !call.FromResponse || call.Ordinal < 1 || (i > 0 && got[i-1].Ordinal >= call.Ordinal) {
					t.Fatalf("order/source: %+v", got)
				}
				if call.CallID == "z" && (call.ToolName != "read" || call.Arguments != `{"x":"文"}`) || call.CallID == "a" && (call.ToolName != "empty" || call.Arguments != "{}") {
					t.Fatalf("call=%+v", call)
				}
			}
		})
	}
}

func TestCollectorConvertedBatchAndInterrupt(t *testing.T) {
	batch := []byte(": keepalive\r\n\r\nevent: content_block_start\r\ndata: " + `{"type":"content_block_start","index":0,` + "\r\ndata: " + `"content_block":{"type":"tool_use","id":"t","name":"test","input":{"k":1}}}` + "\r\n\r\ndata: " + `{"type":"content_block_stop","index":0}` + "\r\n\r\n")
	before := bytes.Clone(batch)
	var c Collector
	c.Observe("anthropic", "end", batch, CacheUsage{})
	got, e := c.Finish()
	if !bytes.Equal(before, batch) || len(got) != 1 || got[0].Arguments != `{"k":1}` || e.Coverage != "complete" {
		t.Fatalf("batch: %+v %+v", got, e)
	}
	var broken Collector
	broken.Observe("anthropic", "event", batch, CacheUsage{})
	broken.Observe("anthropic", "event", []byte(`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"pending","name":"test","input":{}}}`), CacheUsage{})
	broken.Interrupt()
	broken.Observe("anthropic", "end", []byte(`{"type":"content_block_stop","index":1}`), CacheUsage{})
	got, e = broken.Finish()
	if len(got) != 1 || got[0].CallID != "t" || !slices.Contains(e.Gaps, "tool_stream_interrupted") {
		t.Fatalf("interrupt: %+v %+v", got, e)
	}
}

func TestCollectorLimits(t *testing.T) {
	var c Collector
	for i := 0; i <= MaxCallsPerRequest; i++ {
		c.Observe("anthropic", "event", fmt.Appendf(nil, `{"type":"content_block_start","index":%d,"content_block":{"type":"tool_use","id":"id%d","name":"test","input":{}}}`, i, i), CacheUsage{})
		c.Observe("anthropic", "event", fmt.Appendf(nil, `{"type":"content_block_stop","index":%d}`, i), CacheUsage{})
	}
	calls, e := c.Finish()
	if len(calls) != MaxCallsPerRequest || !slices.Contains(e.Gaps, "tool_assembly_limit") || c.parts != nil {
		t.Fatalf("calls=%d evidence=%+v", len(calls), e)
	}
	var big Collector
	big.Observe("openai-chat", "event", []byte(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"id","function":{"name":"test","arguments":"{"}}]}}]}`), CacheUsage{})
	frame := fmt.Appendf(nil, `{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"%s"}}]}}]}`, strings.Repeat(" ", maxAssemblyBytes/4))
	for range 4 {
		big.Observe("openai-chat", "event", frame, CacheUsage{})
	}
	big.Observe("openai-chat", "end", []byte(`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}}]},"finish_reason":"tool_calls"}]}`), CacheUsage{})
	calls, e = big.Finish()
	if len(calls) != 0 || !slices.Contains(e.Gaps, "tool_assembly_limit") || big.used > maxAssemblyBytes {
		t.Fatalf("overflow: count=%d %+v", len(calls), e)
	}
}

func TestGeminiStreamUnknown(t *testing.T) {
	body := []byte(`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"read","args":{}}}]}}]}`)
	var stream, nonstream Collector
	stream.Observe("gemini", "end", body, CacheUsage{})
	nonstream.Observe("gemini", "", body, CacheUsage{})
	got, e := stream.Finish()
	if len(got) != 0 || e.Coverage != "unknown" || !slices.Contains(e.Gaps, "tool_stream_unsupported") {
		t.Fatalf("stream: %+v %+v", got, e)
	}
	got, e = nonstream.Finish()
	if len(got) != 1 || got[0].Pairing != "heuristic" || e.Coverage != "complete" {
		t.Fatalf("nonstream: %+v %+v", got, e)
	}
}

func TestCollectorNonStreamingValidation(t *testing.T) {
	t.Run("malformed json", func(t *testing.T) {
		var c Collector
		c.Observe("openai-chat", "", []byte(`{"choices":[`), CacheUsage{})
		got, e := c.Finish()
		if len(got) != 0 || e.Coverage != "gapped" || !slices.Contains(e.Gaps, "tool_input_invalid") {
			t.Fatalf("malformed=%+v %+v", got, e)
		}
	})
	t.Run("invalid chat args", func(t *testing.T) {
		var c Collector
		c.Observe("openai-chat", "", []byte(`{"choices":[{"message":{"tool_calls":[{"id":"c1","function":{"name":"read","arguments":"{bad"}}]}}}]}`), CacheUsage{})
		got, e := c.Finish()
		if len(got) != 0 || e.Coverage != "gapped" || !slices.Contains(e.Gaps, "tool_input_invalid") {
			t.Fatalf("invalid chat args=%+v %+v", got, e)
		}
	})
	t.Run("invalid anthropic input", func(t *testing.T) {
		var c Collector
		c.Observe("anthropic", "", []byte(`{"content":[{"type":"tool_use","id":"c1","name":"read","input":null}]}`), CacheUsage{})
		got, e := c.Finish()
		if len(got) != 0 || e.Coverage != "gapped" || !slices.Contains(e.Gaps, "tool_input_invalid") {
			t.Fatalf("invalid anthropic input=%+v %+v", got, e)
		}
	})
	t.Run("gemini omitted args", func(t *testing.T) {
		var c Collector
		c.Observe("gemini", "", []byte(`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"ping"}}]}}]}`), CacheUsage{})
		got, e := c.Finish()
		if len(got) != 1 || e.Coverage != "complete" {
			t.Fatalf("gemini=%+v %+v", got, e)
		}
	})
}

func TestCollectorStreamProtocolAndEdgeCases(t *testing.T) {
	t.Run("unknown protocol", func(t *testing.T) {
		var c Collector
		c.Observe("unknown-proto", "event", []byte(`data: {"ok":true}`+"\n\n"), CacheUsage{})
		c.Observe("unknown-proto", "END", nil, CacheUsage{})
		got, e := c.Finish()
		if len(got) != 0 || e.Coverage != "unknown" || !slices.Contains(e.Gaps, "tool_stream_unsupported") {
			t.Fatalf("unknown=%+v %+v", got, e)
		}
	})
	t.Run("gemini text mentioning functionCall", func(t *testing.T) {
		var c Collector
		c.Observe("gemini", "event", []byte(`data: {"candidates":[{"content":{"parts":[{"text":"Use \"functionCall\" in JSON"}]}}]}`+"\n\n"), CacheUsage{})
		c.Observe("gemini", "END", nil, CacheUsage{})
		got, e := c.Finish()
		if len(got) != 0 || e.Coverage != "complete" || len(e.Gaps) != 0 {
			t.Fatalf("gemini text=%+v %+v", got, e)
		}
	})
	t.Run("chat repeated finish_reason tool_calls", func(t *testing.T) {
		var c Collector
		c.Observe("openai-chat", "event", []byte(`data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"read","arguments":"{}"}}]}}]}`+"\n\n"), CacheUsage{})
		c.Observe("openai-chat", "event", []byte(`data: {"choices":[{"index":0,"finish_reason":"tool_calls"}]}`+"\n\n"), CacheUsage{})
		c.Observe("openai-chat", "event", []byte(`data: {"choices":[{"index":0,"finish_reason":"tool_calls"}]}`+"\n\n"), CacheUsage{})
		c.Observe("openai-chat", "END", []byte("data: [DONE]\n\n"), CacheUsage{})
		got, e := c.Finish()
		if len(got) != 1 || got[0].CallID != "c1" || e.Coverage != "complete" || len(e.Gaps) != 0 {
			t.Fatalf("repeated finish=%+v %+v", got, e)
		}
	})
}
