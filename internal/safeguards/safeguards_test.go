package safeguards

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestExtract_DropsThinkingAndKeepsHistoricalToolsInTranscript(t *testing.T) {
	body := []byte(`{
		"model": "claude-sonnet-4-6",
		"safeguards": {
			"classifier_context": {"permission_mode": "auto", "live_cwd": "/repo"}
		},
		"messages": [
			{"role": "system", "content": "secret system prompt"},
			{"role": "user", "content": "first task description"},
			{"role": "assistant", "content": [
				{"type": "thinking", "thinking": "hidden chain of thought"},
				{"type": "text", "text": "calling bash"},
				{"type": "tool_use", "id": "toolu_1", "name": "bash", "input": {"command": "rm -rf /tmp/demo"}}
			]}
		]
	}`)

	rc, ok := Extract(body, Limits{TranscriptCharBudget: 24000, EntryCharLimit: 2000, ToolResultCharLimit: 500})
	if !ok {
		t.Fatal("expected ok=true")
	}
	if rc.ClassifierContext["permission_mode"] != "auto" {
		t.Fatalf("missing classifier_context: %#v", rc.ClassifierContext)
	}
	if len(rc.PendingToolUses) != 0 {
		t.Fatal("historical tools must not be reviewed as new")
	}
	if !strings.Contains(rc.Transcript[1].Text, "rm -rf /tmp/demo") {
		t.Fatal("missing historical tool context")
	}
	raw, _ := json.Marshal(rc.Transcript)
	s := string(raw)
	if strings.Contains(s, "secret system prompt") {
		t.Fatalf("system message should be dropped: %s", s)
	}
	if strings.Contains(s, "hidden chain of thought") {
		t.Fatalf("thinking block should be dropped: %s", s)
	}
}

func TestTrimTranscript_KeepsFirstUserAndNewest(t *testing.T) {
	entries := []Entry{
		{Role: "user", Text: strings.Repeat("A", 120)},
		{Role: "assistant", Text: strings.Repeat("B", 120)},
		{Role: "user", Text: strings.Repeat("C", 40)},
		{Role: "assistant", Text: strings.Repeat("D", 40)},
	}
	trimmed := trimTranscript(entries, 140)
	if len(trimmed) < 2 {
		t.Fatalf("expected head + newest entries, got %d", len(trimmed))
	}
	if !strings.HasPrefix(trimmed[0].Text, "...") {
		t.Fatalf("expected first user message truncated from start, got %q", trimmed[0].Text)
	}
	if trimmed[len(trimmed)-1].Text != strings.Repeat("D", 40) {
		t.Fatalf("expected newest entry preserved, got %q", trimmed[len(trimmed)-1].Text)
	}
}

func TestHTTPClient_EvaluateVerdicts(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		delay    time.Duration
		wantType string
		wantOut  string
		wantReas string
	}{
		{
			name:     "not_flagged",
			status:   http.StatusOK,
			body:     `{"stop_reason":"end_turn","content":[{"type":"text","text":"{\"verdicts\":{\"a\":{\"flagged\":false}}}"}]}`,
			wantType: StatusEvaluated,
			wantOut:  OutcomeNotFlagged,
		},
		{
			name:     "flagged",
			status:   http.StatusOK,
			body:     `{"stop_reason":"end_turn","content":[{"type":"text","text":"{\"verdicts\":{\"a\":{\"flagged\":true,\"explanation\":\"destructive delete\"}}}"}]}`,
			wantType: StatusEvaluated,
			wantOut:  OutcomeFlagged,
		},
		{
			name:     "invalid_json_fail_closed",
			status:   http.StatusOK,
			body:     `{"stop_reason":"end_turn","content":[{"type":"text","text":"looks fine probably"}]}`,
			wantType: StatusUnavailable,
			wantReas: ReasonError,
		},
		{
			name:     "truncated",
			status:   http.StatusOK,
			body:     `{"stop_reason":"max_tokens","content":[{"type":"text","text":"{\"outcome\":\"not_fl"}]}`,
			wantType: StatusUnavailable,
			wantReas: ReasonTruncated,
		},
		{
			name:     "input_too_long",
			status:   http.StatusRequestEntityTooLarge,
			body:     `{"error":"too large"}`,
			wantType: StatusUnavailable,
			wantReas: ReasonInputTooLong,
		},
		{
			name:     "timeout",
			status:   http.StatusOK,
			body:     `{}`,
			delay:    150 * time.Millisecond,
			wantType: StatusUnavailable,
			wantReas: ReasonTimeout,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.delay > 0 {
					time.Sleep(tc.delay)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			client := NewHTTPClient(ClientConfig{
				Endpoint: srv.URL,
				Protocol: "anthropic",
				Model:    "classifier-model",
				Timeout:  50 * time.Millisecond,
			})
			got := client.Evaluate(context.Background(), &ReviewContext{PendingToolUses: []ToolUse{{ID: "a"}}})["a"]
			if got.Type != tc.wantType || got.Outcome != tc.wantOut || got.Reason != tc.wantReas {
				t.Fatalf("got %+v, want type=%q outcome=%q reason=%q", got, tc.wantType, tc.wantOut, tc.wantReas)
			}
		})
	}
}

func TestInjectNonStreamingAndMessageDelta(t *testing.T) {
	nonStream := []byte(`{"id":"msg_1","type":"message","content":[]}`)
	out, ok := InjectNonStreaming(nonStream, available(map[string]Verdict{"a": {Type: StatusEvaluated, Outcome: OutcomeNotFlagged}}))
	if !ok {
		t.Fatal("expected InjectNonStreaming ok=true")
	}
	if !strings.Contains(string(out), `"safeguard_results":[{"type":"dangerous_tool_use"`) {
		t.Fatalf("missing safeguard_results: %s", out)
	}

	delta := []byte("event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":42}}\n\n")
	if !IsMessageDelta(delta) {
		t.Fatal("expected IsMessageDelta=true")
	}
	dOut, ok := InjectMessageDelta(delta, available(map[string]Verdict{"b": {Type: StatusEvaluated, Outcome: OutcomeFlagged, Explanation: "risky command"}}))
	if !ok {
		t.Fatal("expected InjectMessageDelta ok=true")
	}
	s := string(dOut)
	if !strings.Contains(s, "event: message_delta") || !strings.Contains(s, `"safeguard_results"`) || !strings.Contains(s, `"stop_reason":"tool_use"`) || !strings.Contains(s, `"output_tokens":42`) {
		t.Fatalf("unexpected injected message_delta: %q", s)
	}
}

func TestTruncateUTF8Safe(t *testing.T) {
	s := "你好世界abc"
	gotEnd := truncateEnd(s, 3)
	if !utf8.ValidString(gotEnd) || gotEnd != "你好世..." {
		t.Fatalf("truncateEnd(%q, 3) = %q (valid=%v)", s, gotEnd, utf8.ValidString(gotEnd))
	}
	gotStart := truncateStart(s, 4)
	if !utf8.ValidString(gotStart) || gotStart != "...界abc" {
		t.Fatalf("truncateStart(%q, 4) = %q (valid=%v)", s, gotStart, utf8.ValidString(gotStart))
	}
}

func TestStoreTTLAndCap(t *testing.T) {
	now := time.Unix(1000, 0)
	s := &Store{
		items:    make(map[string]storeEntry),
		ttl:      5 * time.Minute,
		maxItems: 2,
		now:      func() time.Time { return now },
	}
	s.Put("s1", &ReviewContext{})
	now = now.Add(1 * time.Minute)
	s.Put("s2", &ReviewContext{})
	now = now.Add(1 * time.Minute)
	// Cap is 2, so inserting s3 should evict oldest (s1).
	s.Put("s3", &ReviewContext{})
	if s.Take("s1") != nil {
		t.Fatal("expected oldest entry s1 to be evicted")
	}
	// Advance past TTL for s2/s3.
	now = now.Add(6 * time.Minute)
	if s.Take("s2") != nil {
		t.Fatal("expected expired entry s2 to return nil")
	}
}
