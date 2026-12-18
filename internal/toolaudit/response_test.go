package toolaudit

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestExtractResponseCallsNonStream(t *testing.T) {
	cases := []struct {
		name string
		body string
		want Call
	}{
		{
			name: "anthropic",
			body: `{"content":[{"type":"tool_use","id":"toolu_1","name":"bash","input":{"cmd":"ls"}}]}`,
			want: Call{CallID: "toolu_1", ToolName: "bash", Arguments: `{"cmd":"ls"}`},
		},
		{
			name: "chat",
			body: `{"choices":[{"message":{"tool_calls":[{"id":"call_1","function":{"name":"bash","arguments":"{}"}}]}}]}`,
			want: Call{CallID: "call_1", ToolName: "bash", Arguments: "{}"},
		},
		{
			name: "gemini",
			body: `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"bash","args":{"cmd":"ls"}}}]}}]}`,
			want: Call{CallID: "gemini:resp:bash:1", ToolName: "bash", Arguments: `{"cmd":"ls"}`, Pairing: "heuristic"},
		},
		{
			name: "responses bare",
			body: `{"output":[{"type":"function_call","call_id":"call_1","name":"bash","arguments":"{}"},{"type":"custom_tool_call","call_id":"c2","name":"cmd","input":"raw"}]}`,
			want: Call{CallID: "call_1", ToolName: "bash", Arguments: "{}"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := ExtractResponseCalls([]byte(tc.body), "")
			if len(calls) == 0 {
				t.Fatalf("no calls")
			}
			got := calls[0]
			if got.CallID != tc.want.CallID || got.ToolName != tc.want.ToolName || got.Arguments != tc.want.Arguments || got.Pairing != tc.want.Pairing {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}

	calls := ExtractResponseCalls([]byte(`{"output":[{"type":"function_call","call_id":"call_1","name":"bash","arguments":"{}"},{"type":"custom_tool_call","call_id":"c2","name":"cmd","input":"raw"}]}`), "")
	if len(calls) != 2 || calls[1].CallID != "c2" || calls[1].Arguments != "raw" {
		t.Fatalf("responses calls = %+v", calls)
	}
	if !calls[0].FromResponse || !calls[1].FromResponse {
		t.Fatalf("FromResponse not set")
	}
}

func TestExtractResponseCallsSSE(t *testing.T) {
	completed := "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"output\":[{\"type\":\"function_call\",\"call_id\":\"call_1\",\"name\":\"bash\",\"arguments\":\"{}\"}]}}\n\n"
	calls := ExtractResponseCalls([]byte(completed), "event")
	if len(calls) != 1 || calls[0].CallID != "call_1" {
		t.Fatalf("completed calls = %+v", calls)
	}
	for _, tc := range []struct{ body, phase string }{
		{`data: {"type":"response.output_text.delta","delta":"hi"}`, "event"},
		{completed, "end"},
		{`data: {"choices":[{"delta":{"tool_calls":[{"index":0}]}}]}`, "event"},
		{`event: message_delta\ndata: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}`, "event"},
	} {
		if got := ExtractResponseCalls([]byte(tc.body), tc.phase); len(got) != 0 {
			t.Fatalf("%s phase=%s: got %+v, want nil", tc.body, tc.phase, got)
		}
	}
}

func TestExtractUsage(t *testing.T) {
	cases := []struct {
		name string
		body string
		want UsageDetails
	}{
		{
			name: "anthropic message_start frame",
			body: `event: message_start` + "\n" + `data: {"type":"message_start","message":{"usage":{"cache_creation_input_tokens":123}}}`,
			want: UsageDetails{CacheWrite: 123},
		},
		{
			name: "anthropic non-stream",
			body: `{"usage":{"cache_creation_input_tokens":4,"output_tokens":2}}`,
			want: UsageDetails{CacheWrite: 4},
		},
		{
			name: "responses completed",
			body: `data: {"type":"response.completed","response":{"usage":{"input_tokens_details":{"cache_write_tokens":77},"output_tokens_details":{"reasoning_tokens":12}}}}`,
			want: UsageDetails{CacheWrite: 77, Reasoning: 12},
		},
		{
			name: "chat reasoning",
			body: `data: {"usage":{"completion_tokens_details":{"reasoning_tokens":5}}}`,
			want: UsageDetails{Reasoning: 5},
		},
		{
			name: "gemini thoughts",
			body: `{"usageMetadata":{"thoughtsTokenCount":9}}`,
			want: UsageDetails{Reasoning: 9},
		},
		{
			name: "none",
			body: `{"choices":[]}`,
			want: UsageDetails{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExtractUsage([]byte(tc.body)); got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}

func TestTruncateBytes(t *testing.T) {
	s := "ab" + strings.Repeat("é", 5) // é is 2 bytes
	got, trunc := TruncateBytes(s, 3)
	if !trunc || len(got) > 3 || !utf8.ValidString(got) || got != "ab" {
		t.Fatalf("got %q trunc=%v", got, trunc)
	}
	if got, trunc := TruncateBytes("abc", 3); trunc || got != "abc" {
		t.Fatalf("exact limit = %q/%v", got, trunc)
	}
	if got, trunc := TruncateBytes("abc", 0); trunc || got != "abc" {
		t.Fatalf("max<=0 = %q/%v", got, trunc)
	}
}
