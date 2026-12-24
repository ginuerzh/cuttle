package safeguards

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

type reviewFunc func(*ReviewContext) map[string]Verdict

func (f reviewFunc) Evaluate(_ context.Context, r *ReviewContext) map[string]Verdict { return f(r) }

func TestReviewRequestShape(t *testing.T) {
	for _, input := range []string{"null", "false", "[]", "{}", `[{"type":"other"}]`, `[{"type":"dangerous_tool_use"},{"type":"dangerous_tool_use"}]`, `[{"type":"dangerous_tool_use","classifier_context":42}]`} {
		if _, ok := Extract([]byte(`{"safeguards":`+input+`}`), Limits{}); ok {
			t.Errorf("accepted %s", input)
		}
	}
	rc, ok := Extract([]byte(`{"safeguards":[{"type":"other"},{"type":"dangerous_tool_use","classifier_context":{"live_cwd":"/repo"}}]}`), Limits{})
	if !ok || rc.ClassifierContext["live_cwd"] != "/repo" {
		t.Fatal("missing selected context")
	}
}

func TestReviewBody(t *testing.T) {
	const a = `{"type":"tool_use","id":"a","name":"test","input":{"x":1}}`
	const b = `{"type":"tool_use","id":"b","name":"test","input":{}}`
	for _, tc := range []struct {
		name, content, stop, want string
		calls                     int
	}{
		{"empty", "", "end_turn", `"tool_uses":{}`, 0},
		{"duplicate", a + "," + a, "tool_use", `"a":{"type":"unavailable","reason":"error"}`, 0},
		{"missingInput", `{"type":"tool_use","id":"a","name":"test"}`, "tool_use", `"reason":"truncated"`, 0},
		{"missingID", `{"type":"tool_use","name":"test","input":{}}`, "tool_use", `"type":"unsupported"`, 0},
		{"truncatedLast", a + "," + b, "max_tokens", `"b":{"type":"unavailable","reason":"truncated"}`, 1},
		{"textLast", a + `,{"type":"text","text":"test"}`, "max_tokens", `"a":{"type":"evaluated","outcome":"flagged"}`, 1},
		{"noVerdict", b, "tool_use", `"b":{"type":"unavailable","reason":"error"}`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			spy := reviewFunc(func(rc *ReviewContext) map[string]Verdict {
				calls++
				if len(rc.PendingToolUses) != 1 {
					t.Fatal("expected one complete call")
				}
				return map[string]Verdict{"a": {Type: StatusEvaluated, Outcome: OutcomeFlagged}}
			})
			out := reviewBody(context.Background(), &ReviewContext{}, spy, []byte(fmt.Sprintf(`{"type":"message","content":[%s],"stop_reason":"%s"}`, tc.content, tc.stop)))
			if calls != tc.calls || !strings.Contains(string(out), tc.want) {
				t.Fatalf("%d calls, %s", calls, out)
			}
		})
	}
}

func TestReviewPreservesNativeAndErrors(t *testing.T) {
	spy := reviewFunc(func(*ReviewContext) map[string]Verdict { t.Fatal("unexpected review"); return nil })
	for _, body := range []string{`{"type":"error","error":{"message":"unavailable"}}`, `{"type":"message","content":[],"safeguard_results":[{"type":"dangerous_tool_use","status":{"type":"available","tool_uses":{}}}]}`, "null", "broken"} {
		if string(reviewBody(context.Background(), &ReviewContext{}, spy, []byte(body))) != body {
			t.Fatalf("changed %s", body)
		}
	}
}

func TestReviewStreamFramingAndCleanup(t *testing.T) {
	const start = `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"a","name":"Bash","input":{}}}`
	const fragment = `{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{"}}`
	const end = `{"type":"content_block_stop","index":1}`
	const stop = `{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`
	const usage = `{"type":"message_delta","delta":{},"usage":{"output_tokens":1}}`
	const terminal = `{"type":"message_stop"}`
	frame := func(data string) string { return "data: " + data + "\r\n\r\n" }
	for _, tc := range []struct {
		name, frames, want string
		calls              int
	}{
		{"joined", frame(start) + frame(end) + frame(usage) + frame(stop) + frame(terminal), `"outcome":"flagged"`, 1},
		{"unclosed", frame(start) + frame(stop), `"reason":"truncated"`, 0},
		{"badJSON", frame(start) + frame(fragment) + frame(end) + frame(stop), `"reason":"truncated"`, 0},
		{"maxTokens", frame(start) + frame(end) + frame(strings.Replace(stop, "tool_use", "max_tokens", 1)), `"reason":"truncated"`, 0},
		{"native", frame(start) + frame(end) + frame(`{"type":"message_delta","delta":{"stop_reason":"tool_use","safeguard_results":[{"type":"dangerous_tool_use","status":{"type":"available","tool_uses":{}}}]}}`), `"tool_uses":{}`, 0},
		{"declined", frame(start) + frame(end) + frame(`{"type":"message_delta","delta":{"stop_reason":"tool_use","safeguard_results":[{"type":"dangerous_tool_use","status":{"type":"unsupported"}}]}}`), `"outcome":"flagged"`, 1},
		{"aborted", frame(start) + frame(terminal), frame(terminal), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewStore()
			s.Put("a", &ReviewContext{})
			calls := 0
			spy := reviewFunc(func(*ReviewContext) map[string]Verdict {
				calls++
				return map[string]Verdict{"a": {Type: StatusEvaluated, Outcome: OutcomeFlagged}}
			})
			got := string(s.Review(context.Background(), "a", "event", []byte(tc.frames), spy))
			if !strings.Contains(got, tc.want) || calls != tc.calls || s.Take("a") != nil || !strings.HasSuffix(got, "\r\n\r\n") {
				t.Fatalf("%d: %q", calls, got)
			}
			if tc.name == "joined" && (!strings.Contains(got, frame(usage)) || !strings.HasSuffix(got, frame(terminal)) || strings.Count(got, "safeguard_results") != 1) {
				t.Fatal(got)
			}
		})
	}
}

func TestClassifierRejectsAmbiguousAnswers(t *testing.T) {
	rc := &ReviewContext{PendingToolUses: []ToolUse{{ID: "a"}, {ID: "b"}}}
	for _, raw := range []string{`{}`, `{"outcome":"not_flagged"}`, `{"verdicts":{"a":{"flagged":"false"}}}`, `{"verdicts":{"a":{"flagged":null}}}`, `{"verdicts":{"a":{"flagged":true,"flagged":false}}}`, `{"verdicts":{"a":{"flagged":true},"a":{"flagged":false}}}`, `{"verdicts":{"a":{"flagged":false}}} extra`} {
		if got := parseVerdictJSON(raw, rc); got["a"].Type != StatusUnavailable {
			t.Errorf("accepted %s", raw)
		}
	}
	got := parseVerdictJSON(`{"verdicts":{"a":{"flagged":false},"z":{"flagged":false}}}`, rc)
	if len(got) != 2 || got["a"].Outcome != OutcomeNotFlagged || got["b"].Type != StatusUnavailable {
		t.Fatalf("%v", got)
	}
}

func TestReviewStreamRetryAndIsolation(t *testing.T) {
	s := NewStore()
	spy := reviewFunc(func(rc *ReviewContext) map[string]Verdict { t.Fatal("stale tools"); return nil })
	s.Put("a", &ReviewContext{})
	s.Put("b", &ReviewContext{})
	s.Review(context.Background(), "a", "start", []byte("data: "+`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"old","name":"run","input":{}}}`), spy)
	s.Put("a", &ReviewContext{})
	out := s.Review(context.Background(), "a", "event", []byte("data: "+`{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`), spy)
	if !json.Valid(extractSSEData(out)) || !strings.Contains(string(out), `"tool_uses":{}`) {
		t.Fatal(string(out))
	}
	s.Review(context.Background(), "b", "end", nil, spy)
	if s.Take("b") != nil {
		t.Fatal("end leaked context")
	}
}

func TestReviewRejectsBadClassifierFinish(t *testing.T) {
	rc := &ReviewContext{PendingToolUses: []ToolUse{{ID: "a", Input: json.RawMessage("{}")}}}
	c := NewHTTPClient(ClientConfig{Protocol: "chat"})
	for finish, reason := range map[string]string{"content_filter": ReasonRefused, "length": ReasonTruncated, "tool_calls": ReasonError, "": ReasonError} {
		body := fmt.Sprintf(`{"choices":[{"finish_reason":%q,"message":{"content":"{\"verdicts\":{\"a\":{\"flagged\":false}}}"}}]}`, finish)
		if got := c.parseResponse([]byte(body), rc)["a"]; got.Type != StatusUnavailable || got.Reason != reason {
			t.Fatalf("%s returned %+v", finish, got)
		}
	}
	cost, err := EstimatedReviewTokens(rc)
	if err != nil || cost <= classifierMaxOutput {
		t.Fatalf("cost=%d err=%v", cost, err)
	}
}

func TestReviewConcurrentSIDs(t *testing.T) {
	s := NewStore()
	for i := 0; i < 32; i++ {
		id := fmt.Sprintf("tool_%d", i)
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			s.Put(id, &ReviewContext{})
			spy := reviewFunc(func(rc *ReviewContext) map[string]Verdict {
				if len(rc.PendingToolUses) != 1 || rc.PendingToolUses[0].ID != id {
					t.Fatalf("wrong tools for %s: %v", id, rc.PendingToolUses)
				}
				return map[string]Verdict{id: Unavailable(ReasonTimeout)}
			})
			for _, event := range []string{
				fmt.Sprintf(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":%q,"name":"run","input":{}}}`, id),
				`{"type":"content_block_stop","index":0}`,
			} {
				s.Review(context.Background(), id, "event", []byte("data: "+event+"\n\n"), spy)
			}
			out := s.Review(context.Background(), id, "event", []byte("data: "+`{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`), spy)
			if !strings.Contains(string(out), fmt.Sprintf(`"%s":{"type":"unavailable","reason":"timeout"}`, id)) {
				t.Fatal(string(out))
			}
		})
	}
}
