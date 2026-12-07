package rewriter

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	corerewriter "github.com/go-gost/core/rewriter"

	"github.com/ginuerzh/llm-api-converter/engine"
)

func bodyHasField(t *testing.T, body []byte, field string) bool {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	_, ok := raw[field]
	return ok
}

func TestDropStopSequencesProtocols(t *testing.T) {
	cases := []struct {
		name, protocol, body, removed string
	}{
		{"chat stop", "chat", `{"model":"m","max_tokens":64,"stop":["</severity>"]}`, "stop"},
		{"anthropic stop_sequences", "anthropic", `{"model":"m","max_tokens":64,"stop_sequences":["</severity>"]}`, "stop_sequences"},
		{"chat without stop", "chat", `{"model":"m","max_tokens":64}`, ""},
		{"chat stop_sequences is not the chat field", "chat", `{"model":"m","stop_sequences":["x"]}`, ""},
		{"anthropic stop is not the anthropic field", "anthropic", `{"model":"m","stop":["x"]}`, ""},
		{"responses keeps its body", "responses", `{"model":"m","stop":["x"]}`, ""},
		{"gemini keeps its body", "gemini", `{"model":"m","stop":["x"]}`, ""},
		{"unknown protocol", "unknown", `{"model":"m","stop":["x"]}`, ""},
		{"invalid json", "chat", `nope`, ""},
		{"empty body", "chat", ``, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, removed := dropStopSequences([]byte(tc.body), tc.protocol)
			if removed != tc.removed {
				t.Fatalf("dropStopSequences(%s, %q) removed = %q, want %q", tc.body, tc.protocol, removed, tc.removed)
			}
			if tc.removed == "" {
				if string(out) != tc.body {
					t.Fatalf("dropStopSequences(%s, %q) = %s, want unchanged", tc.body, tc.protocol, out)
				}
				return
			}
			if bodyHasField(t, out, tc.removed) {
				t.Fatalf("dropStopSequences(%s, %q) = %s, want %q removed", tc.body, tc.protocol, out, tc.removed)
			}
			// Everything else must survive untouched.
			if !bodyHasField(t, out, "model") {
				t.Fatalf("dropStopSequences(%s, %q) = %s, want model kept", tc.body, tc.protocol, out)
			}
		})
	}
}

func TestRewriteDropsStopSequences(t *testing.T) {
	// engineProtocol is the converter's name for the wire API: the gateway maps
	// provider.Chat to "openai" before it reaches the engine.
	cases := []struct {
		name, protocol, engineProtocol, direction, uri, body, field string
		drop                                                        bool
		wantField                                                   bool
	}{
		{
			name: "anthropic to chat upstream", protocol: "chat", engineProtocol: "openai", direction: "request",
			uri: "/v1/messages", body: `{"model":"subq-savant-1.4-free","max_tokens":64,"stop_sequences":["</severity>"],"messages":[{"role":"user","content":"hi"}]}`,
			field: "stop", drop: true, wantField: false,
		},
		{
			name: "anthropic to chat upstream without the flag", protocol: "chat", engineProtocol: "openai", direction: "request",
			uri: "/v1/messages", body: `{"model":"subq-savant-1.4-free","max_tokens":64,"stop_sequences":["</severity>"],"messages":[{"role":"user","content":"hi"}]}`,
			field: "stop", drop: false, wantField: true,
		},
		{
			name: "chat passthrough request", protocol: "chat", engineProtocol: "openai", direction: "request",
			uri: "/v1/chat/completions", body: `{"model":"subq-savant-1.4-free","max_tokens":64,"stop":["</severity>"],"messages":[{"role":"user","content":"hi"}]}`,
			field: "stop", drop: true, wantField: false,
		},
		{
			name: "anthropic passthrough request", protocol: "anthropic", engineProtocol: "anthropic", direction: "request",
			uri: "/v1/messages", body: `{"model":"subq-savant-1.4-free","max_tokens":64,"stop_sequences":["</severity>"],"messages":[{"role":"user","content":"hi"}]}`,
			field: "stop_sequences", drop: true, wantField: false,
		},
		{
			name: "response direction is untouched", protocol: "chat", engineProtocol: "openai", direction: "response",
			uri: "/v1/chat/completions", body: `{"model":"subq-savant-1.4-free","stop":["</severity>"]}`,
			field: "stop", drop: true, wantField: true,
		},
		{
			name: "count tokens is untouched", protocol: "chat", engineProtocol: "openai", direction: "request",
			uri: "/v1/messages/count_tokens", body: `{"model":"subq-savant-1.4-free","max_tokens":64,"stop":["</severity>"]}`,
			field: "stop", drop: true, wantField: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := engine.New(engine.Options{
				Model:        "subq-savant-1.4-free",
				ResolveModel: func(string, string) (string, string, string) { return "subq-savant-1.4-free", tc.engineProtocol, "" },
			})
			rw := New(eng, Options{Protocol: tc.protocol, DropStopSequences: tc.drop, Sink: &sinkStub{}})
			out, err := rw.Rewrite(context.Background(), []byte(tc.body),
				corerewriter.MetadataRewriteOption(map[string]any{"sid": "s1", "direction": tc.direction, "uri": tc.uri}))
			if err != nil {
				t.Fatalf("Rewrite(%s) error = %v", tc.body, err)
			}
			if got := bodyHasField(t, out, tc.field); got != tc.wantField {
				t.Fatalf("Rewrite(%s) field %q present = %v, want %v; body %s", tc.body, tc.field, got, tc.wantField, out)
			}
		})
	}
}

func TestRewriteDropsStopSequencesStreamEnd(t *testing.T) {
	// The end phase carries no body. A stop-sequence drop must leave it
	// alone, keep the stream state observable, and not turn it into an error.
	sink := &sinkStub{}
	eng := engine.New(engine.Options{
		Model:        "subq-savant-1.4-free",
		ResolveModel: func(string, string) (string, string, string) { return "subq-savant-1.4-free", "openai", "" },
	})
	rw := New(eng, Options{Protocol: "chat", DropStopSequences: true, Sink: sink})
	// Prime the session so the end phase sees the stream converter.
	if _, err := rw.Rewrite(context.Background(), []byte(`{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`),
		corerewriter.MetadataRewriteOption(map[string]any{"sid": "s1", "direction": "request", "uri": "/v1/messages"})); err != nil {
		t.Fatal(err)
	}
	if _, err := rw.Rewrite(context.Background(), []byte(`data: {"type":"response.created","response":{"id":"resp_1"}}`),
		corerewriter.MetadataRewriteOption(map[string]any{"sid": "s1", "direction": "response", "uri": "/v1/messages", "sse_phase": "start"})); err != nil {
		t.Fatal(err)
	}
	out, err := rw.Rewrite(context.Background(), nil,
		corerewriter.MetadataRewriteOption(map[string]any{"sid": "s1", "direction": "response", "uri": "/v1/messages", "sse_phase": "end"}))
	if err != nil {
		t.Fatalf("Rewrite(end) error = %v", err)
	}
	if !strings.Contains(string(out), "message_stop") {
		t.Fatalf("Rewrite(end) = %q, want the Anthropic terminal", out)
	}
	if !sink.done {
		t.Fatalf("sink sawDone = false, want the end phase reported as terminal; sink = %+v", sink)
	}
}
