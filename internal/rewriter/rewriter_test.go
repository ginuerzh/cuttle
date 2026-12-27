package rewriter

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/ginuerzh/llm-api-converter/engine"
	corerewriter "github.com/go-gost/core/rewriter"

	"github.com/ginuerzh/cuttle/internal/capture"
	cuttlelogging "github.com/ginuerzh/cuttle/internal/logging"
	"github.com/ginuerzh/cuttle/internal/toolaudit"
)

type sinkStub struct {
	sid, message, typ string
	effort            string
	finish            string
	done              bool
	marked            int
	markedAt          time.Time
	title             string
	titled            map[string]struct{}
	collector         toolaudit.Collector
	auditFacts        []toolaudit.Facts
	auditStates       []string
	usageCW           int
	usageReasoning    int
	seenCalls         map[string]bool
	seenResults       map[string]bool
}

func (s *sinkStub) Add(_, _, _ string, res engine.Result)               { s.effort = res.Effort }
func (s *sinkStub) AddInboundProtocol(string, string)                   {}
func (s *sinkStub) AddRewriteError(string, string, string, string, int) {}
func (s *sinkStub) AddUpstreamError(sid, message, typ string) {
	s.sid, s.message, s.typ = sid, message, typ
}

func (s *sinkStub) AddStreamState(sid, finishReason string, sawDone bool) {
	s.finish, s.done = finishReason, sawDone
}

func (s *sinkStub) MarkFirstResponse(sid string, at time.Time) {
	if s.marked == 0 {
		s.markedAt = at
	}
	s.marked++
}

func (s *sinkStub) AddConversationTitle(_, title string) {
	if s.title == "" {
		s.title = title
	}
}

func (s *sinkStub) HasConversationTitle(string) bool {
	return s.title != ""
}

func (s *sinkStub) IsConversationTitled(convID string) bool {
	_, ok := s.titled[convID]
	return ok
}

func TestRewriteReportsStreamState(t *testing.T) {
	sink := &sinkStub{}
	rw := New(engine.New(engine.Options{}), Options{Sink: sink, Protocol: "chat"})
	meta := func() corerewriter.RewriteOption {
		return corerewriter.MetadataRewriteOption(map[string]any{
			"sid":       "sid-1",
			"direction": "response",
			"uri":       "/v1/chat/completions",
			"sse_phase": "event",
		})
	}
	if _, err := rw.Rewrite(context.Background(), []byte(`data: {"choices":[{"finish_reason":"stop"}]}`), meta()); err != nil {
		t.Fatal(err)
	}
	if sink.finish != "stop" || sink.done {
		t.Fatalf("sink = %+v", sink)
	}
	if _, err := rw.Rewrite(context.Background(), []byte(`data: [DONE]`), meta()); err != nil {
		t.Fatal(err)
	}
	if !sink.done {
		t.Fatalf("sink = %+v", sink)
	}
}

// TestRewriteReportsFinishReasonForPlainBody covers the non-streaming response:
// it carries no SSE phase, so the state was never observed and the row kept an
// empty finish_reason even though the body names one.
func TestRewriteReportsFinishReasonForPlainBody(t *testing.T) {
	sink := &sinkStub{}
	rw := New(engine.New(engine.Options{}), Options{Sink: sink, Protocol: "anthropic"})
	meta := corerewriter.MetadataRewriteOption(map[string]any{
		"sid":       "sid-1",
		"direction": "response",
		"uri":       "/v1/messages",
	})
	if _, err := rw.Rewrite(context.Background(), []byte(`{"type":"message","stop_reason":"max_tokens"}`), meta); err != nil {
		t.Fatal(err)
	}
	if sink.finish != "length" || sink.done {
		t.Fatalf("sink = %+v", sink)
	}

	// A request body is not a response: it must not be read as stream state.
	sink = &sinkStub{}
	rw = New(engine.New(engine.Options{}), Options{Sink: sink, Protocol: "anthropic"})
	reqMeta := corerewriter.MetadataRewriteOption(map[string]any{
		"sid":       "sid-2",
		"direction": "request",
		"uri":       "/v1/messages",
	})
	if _, err := rw.Rewrite(context.Background(), []byte(`{"max_tokens":64,"stop_reason":"max_tokens"}`), reqMeta); err != nil {
		t.Fatal(err)
	}
	if sink.finish != "" {
		t.Fatalf("request body recorded a finish reason: %+v", sink)
	}
}

func TestRewriteMarksFirstResponseOnce(t *testing.T) {
	sink := &sinkStub{}
	rw := New(engine.New(engine.Options{}), Options{Sink: sink, Protocol: "chat"})
	meta := func(direction, phase string) corerewriter.RewriteOption {
		return corerewriter.MetadataRewriteOption(map[string]any{
			"sid": "sid-1", "direction": direction,
			"uri": "/v1/chat/completions", "sse_phase": phase,
		})
	}

	if _, err := rw.Rewrite(context.Background(), []byte(`data: {"choices":[]}`), meta("response", "start")); err != nil {
		t.Fatal(err)
	}
	first := sink.markedAt
	if sink.marked != 1 || first.IsZero() {
		t.Fatalf("after start: marked=%d at=%v", sink.marked, first)
	}

	if _, err := rw.Rewrite(context.Background(), []byte(`data: {"choices":[]}`), meta("response", "event")); err != nil {
		t.Fatal(err)
	}
	if sink.marked != 2 || !sink.markedAt.Equal(first) {
		t.Fatalf("after event: marked=%d at=%v, want first %v", sink.marked, sink.markedAt, first)
	}

	if _, err := rw.Rewrite(context.Background(), nil, meta("response", "end")); err != nil {
		t.Fatal(err)
	}
	if _, err := rw.Rewrite(context.Background(), []byte(`{}`), meta("request", "")); err != nil {
		t.Fatal(err)
	}
	if sink.marked != 2 {
		t.Fatalf("end/request marked first response: %d", sink.marked)
	}
}

func TestRewriteReportsUpstreamError(t *testing.T) {
	sink := &sinkStub{}
	rw := New(engine.New(engine.Options{}), Options{Sink: sink, Protocol: "chat"})
	_, err := rw.Rewrite(context.Background(),
		[]byte(`{"error":{"message":"boom","type":"overloaded_error"}}`),
		corerewriter.MetadataRewriteOption(map[string]any{
			"sid":       "sid-1",
			"direction": "response",
			"uri":       "/v1/chat/completions",
		}))
	if err != nil {
		t.Fatal(err)
	}
	if sink.message != "boom" || sink.typ != "overloaded_error" || sink.sid != "sid-1" {
		t.Fatalf("sink = %+v", sink)
	}
}

func TestRewritePreservesExplicitClientEffortLevel(t *testing.T) {
	cases := []struct {
		name string
		uri  string
		body string
		want string
	}{
		{
			name: "anthropic max",
			uri:  "/v1/messages",
			body: `{"model":"claude-sonnet-5","output_config":{"effort":"max"},"messages":[{"role":"user","content":"hi"}]}`,
			want: "max",
		},
		{
			name: "anthropic xhigh",
			uri:  "/v1/messages",
			body: `{"model":"claude-sonnet-5","output_config":{"effort":"xhigh"},"messages":[{"role":"user","content":"hi"}]}`,
			want: "xhigh",
		},
		{
			name: "openai reasoning_effort max",
			uri:  "/v1/chat/completions",
			body: `{"model":"gpt-5","reasoning_effort":"max","messages":[{"role":"user","content":"hi"}]}`,
			want: "max",
		},
		{
			name: "reasoning effort max",
			uri:  "/v1/responses",
			body: `{"model":"gpt-5","reasoning":{"effort":"max"},"messages":[{"role":"user","content":"hi"}]}`,
			want: "max",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sink := &sinkStub{}
			rw := New(engine.New(engine.Options{}), Options{Sink: sink, Protocol: "chat"})
			_, err := rw.Rewrite(context.Background(), []byte(tc.body),
				corerewriter.MetadataRewriteOption(map[string]any{
					"sid": "sid-1", "direction": "request", "uri": tc.uri,
				}))
			if err != nil {
				t.Fatal(err)
			}
			if sink.effort != tc.want {
				t.Fatalf("effort = %q, want %q", sink.effort, tc.want)
			}
		})
	}
}

func TestRewriteKeepsEngineEffortBand(t *testing.T) {
	sink := &sinkStub{}
	rw := New(engine.New(engine.Options{}), Options{Sink: sink, Protocol: "chat"})
	_, err := rw.Rewrite(context.Background(),
		[]byte(`{"model":"claude-sonnet","thinking":{"type":"enabled","budget_tokens":20000},"messages":[{"role":"user","content":"hi"}]}`),
		corerewriter.MetadataRewriteOption(map[string]any{
			"sid": "sid-1", "direction": "request", "uri": "/v1/messages",
		}))
	if err != nil {
		t.Fatal(err)
	}
	if sink.effort != "high" {
		t.Fatalf("effort = %q, want high", sink.effort)
	}
}

func TestRequestEffort(t *testing.T) {
	cases := []struct {
		name      string
		direction string
		body      string
		want      string
	}{
		{"output_config max", "request", `{"output_config":{"effort":"max"}}`, "max"},
		{"output_config xhigh", "request", `{"output_config":{"effort":"xhigh"}}`, "xhigh"},
		{"reasoning_effort high", "request", `{"reasoning_effort":"high"}`, "high"},
		{"minimal becomes low", "request", `{"reasoning_effort":"minimal"}`, "low"},
		{"gemini high", "request", `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"high"}}}`, "high"},
		{"unknown", "request", `{"reasoning_effort":"extreme"}`, ""},
		{"response direction", "response", `{"output_config":{"effort":"max"}}`, ""},
		{"not json", "request", `nope`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := requestEffort(tc.direction, []byte(tc.body)); got != tc.want {
				t.Fatalf("requestEffort = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReplaceModelField(t *testing.T) {
	in := []byte(`{"model":"claude-sonnet","messages":[{"role":"user","content":"hi"}],"n":1}`)
	out := replaceModelField(in, "deepseek-v4-flash")

	var v map[string]json.RawMessage
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	var model string
	if err := json.Unmarshal(v["model"], &model); err != nil || model != "deepseek-v4-flash" {
		t.Fatalf("model = %q (err %v), want deepseek-v4-flash", model, err)
	}
	if string(v["messages"]) != `[{"role":"user","content":"hi"}]` {
		t.Fatalf("messages changed: %s", v["messages"])
	}
	if string(v["n"]) != "1" {
		t.Fatalf("n changed: %s", v["n"])
	}

	bad := []byte("not-json")
	if got := replaceModelField(bad, "target"); string(got) != string(bad) {
		t.Fatalf("invalid JSON changed: %s", got)
	}
	if got := replaceModelField(in, ""); string(got) != string(in) {
		t.Fatalf("empty target changed the body: %s", got)
	}
}

func TestRewritePassesAttemptToCapture(t *testing.T) {
	capMgr := capture.NewManager(capture.Policy{Mode: "errors", MaxBytes: 256})
	rw := New(engine.New(engine.Options{}), Options{Capture: capMgr, Protocol: "chat", Route: "r"})
	body := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`)
	meta := func(attempt int) corerewriter.RewriteOption {
		return corerewriter.MetadataRewriteOption(map[string]any{
			"sid":       "s1",
			"direction": "request",
			"uri":       "/v1/chat/completions",
			"attempt":   attempt,
		})
	}
	if _, err := rw.Rewrite(context.Background(), body, meta(0)); err != nil {
		t.Fatal(err)
	}
	if _, err := rw.Rewrite(context.Background(), body, meta(1)); err != nil {
		t.Fatal(err)
	}
	cap, ok := capMgr.Finish("s1")
	if !ok {
		t.Fatal("no capture recorded")
	}
	if got := cap.RequestOriginal; got != string(body) {
		t.Fatalf("requestOriginal = %q, want the body once", got)
	}
}

func TestRewriteCapturesOriginalEffort(t *testing.T) {
	capMgr := capture.NewManager(capture.Policy{Mode: "errors", MaxBytes: 1 << 20})
	eng := engine.New(engine.Options{ResolveModel: func(string, string) (string, string, string) {
		return "deepseek-v4.1-flash", "openai", ""
	}})
	rw := New(eng, Options{
		Capture: capMgr, Protocol: "chat", Route: "r",
		UpstreamEfforts: []string{"low", "high", "xhigh"},
	})
	body := []byte(`{"model":"claude-sonnet-5-5","reasoning_effort":"max","messages":[{"role":"user","content":"hi"}]}`)
	out, err := rw.Rewrite(context.Background(), body, requestMeta("/v1/chat/completions"))
	if err != nil {
		t.Fatal(err)
	}
	if got := nestedString(t, out, []string{"reasoning_effort"}); got != "xhigh" {
		t.Fatalf("reasoning_effort = %q, want xhigh; body = %s", got, out)
	}
	cap, ok := capMgr.Finish("s1")
	if !ok {
		t.Fatal("no capture recorded")
	}
	if got := cap.RequestOriginal; got != string(body) {
		t.Fatalf("requestOriginal = %q, want the pre-clamp client body %q", got, body)
	}
	if got := nestedString(t, []byte(cap.RequestRewritten), []string{"reasoning_effort"}); got != "xhigh" {
		t.Fatalf("captured reasoning_effort = %q, want xhigh; body = %s", got, cap.RequestRewritten)
	}
}

func TestRewriteCapturesOriginalEffortOnEngineError(t *testing.T) {
	capMgr := capture.NewManager(capture.Policy{Mode: "errors", MaxBytes: 1 << 20})
	// Gemini client -> Responses upstream has no converter (Chat -> Responses
	// is supported since converter v0.8.0), so the engine fails loudly.
	eng := engine.New(engine.Options{ResolveModel: func(string, string) (string, string, string) {
		return "subq-savant-1.4-free", "responses", ""
	}})
	rw := New(eng, Options{
		Capture: capMgr, Protocol: "responses", Route: "r",
		UpstreamEfforts: []string{"low", "high", "xhigh"},
	})
	body := []byte(`{"model":"claude-sonnet-5-5","contents":[{"parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"thinkingLevel":"max"}}}`)
	out, err := rw.Rewrite(context.Background(), body, requestMeta("/v1/chat/completions"))
	if err == nil {
		t.Fatal("Rewrite error = nil, want an unsupported gemini-to-responses conversion error")
	}
	if string(out) != string(body) {
		t.Fatalf("Rewrite error body = %s, want the pre-clamp client body %s", out, body)
	}
	cap, ok := capMgr.Finish("s1")
	if !ok {
		t.Fatal("no capture recorded")
	}
	if got := cap.RequestOriginal; got != string(body) {
		t.Fatalf("requestOriginal = %q, want the pre-clamp client body %q", got, body)
	}
	if cap.RequestRewritten != "" {
		t.Fatalf("requestRewritten = %q, want empty after engine failure", cap.RequestRewritten)
	}
}

func TestRewriteLogsChangedEffortPaths(t *testing.T) {
	var buf bytes.Buffer
	log, err := cuttlelogging.NewWithWriter("debug", "json", &buf)
	if err != nil {
		t.Fatal(err)
	}
	rw := New(engine.New(engine.Options{}), Options{
		Logger: log, Protocol: "chat",
		UpstreamEfforts: []string{"low", "high", "xhigh"},
	})
	body := []byte(`{"model":"m","reasoning_effort":"low","output_config":{"effort":"max"}}`)
	if _, err := rw.Rewrite(context.Background(), body, requestMeta("/custom")); err != nil {
		t.Fatal(err)
	}
	entries := clampLogEntries(t, &buf)
	if len(entries) != 1 {
		t.Fatalf("clamp log entries = %d, want 1; logs = %s", len(entries), buf.String())
	}
	if got := entries[0]["client_effort"]; got != "low" {
		t.Fatalf("client_effort = %v, want low; log = %s", got, buf.String())
	}
	assertEffortChange(t, entries[0], "output_config.effort", "max", "xhigh")
}

func TestRewriteLogsClientEffortAfterConversion(t *testing.T) {
	var buf bytes.Buffer
	log, err := cuttlelogging.NewWithWriter("debug", "json", &buf)
	if err != nil {
		t.Fatal(err)
	}
	eng := engine.New(engine.Options{ResolveModel: func(string, string) (string, string, string) {
		return "deepseek-v4.1-flash", "openai", ""
	}})
	rw := New(eng, Options{
		Logger: log, Protocol: "chat",
		UpstreamEfforts: []string{"low", "high", "xhigh"},
	})
	body := []byte(`{"model":"claude-sonnet-5-5","output_config":{"effort":"xhigh"},"thinking":{"type":"enabled","budget_tokens":16000},"messages":[{"role":"user","content":"hi"}],"max_tokens":64}`)
	if _, err := rw.Rewrite(context.Background(), body, requestMeta("/v1/messages")); err != nil {
		t.Fatal(err)
	}
	entries := clampLogEntries(t, &buf)
	if len(entries) != 1 {
		t.Fatalf("clamp log entries = %d, want 1; logs = %s", len(entries), buf.String())
	}
	if got := entries[0]["client_effort"]; got != "xhigh" {
		t.Fatalf("client_effort = %v, want xhigh; log = %s", got, buf.String())
	}
	assertEffortChange(t, entries[0], "reasoning_effort", "max", "xhigh")
}

func clampLogEntries(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var entries []map[string]any
	dec := json.NewDecoder(bytes.NewReader(buf.Bytes()))
	for {
		var entry map[string]any
		if err := dec.Decode(&entry); err == io.EOF {
			return entries
		} else if err != nil {
			t.Fatalf("decode clamp logs %q: %v", buf.String(), err)
		}
		if entry["msg"] == "clamp effort" {
			entries = append(entries, entry)
		}
	}
}

func assertEffortChange(t *testing.T, entry map[string]any, path, requested, effective string) {
	t.Helper()
	if _, ok := entry["requested"]; ok {
		t.Fatalf("clamp log still has ambiguous requested field: %#v", entry)
	}
	if _, ok := entry["effective"]; ok {
		t.Fatalf("clamp log still has ambiguous effective field: %#v", entry)
	}
	changes, ok := entry["changes"].([]any)
	if !ok || len(changes) != 1 {
		t.Fatalf("changes = %#v, want one field-level change; log = %#v", entry["changes"], entry)
	}
	change, ok := changes[0].(map[string]any)
	if !ok {
		t.Fatalf("change = %#v, want object", changes[0])
	}
	if change["path"] != path || change["requested"] != requested || change["effective"] != effective {
		t.Fatalf("change = %#v, want path=%q requested=%q effective=%q", change, path, requested, effective)
	}
}

func TestRewriteClampsEffortAndKeepsClientLevel(t *testing.T) {
	cases := []struct {
		name    string
		efforts []string
		want    string
	}{
		{"declared ceiling", []string{"low", "high", "xhigh"}, "xhigh"},
		{"silent catalog", nil, "high"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sink := &sinkStub{}
			eng := engine.New(engine.Options{ResolveModel: func(string, string) (string, string, string) {
				return "deepseek-v4.1-flash", "openai", ""
			}})
			rw := New(eng, Options{
				Sink: sink, Protocol: "chat",
				UpstreamEfforts: tc.efforts,
			})
			out, err := rw.Rewrite(context.Background(),
				[]byte(`{"model":"claude-sonnet-5-5","reasoning_effort":"max","messages":[{"role":"user","content":"hi"}]}`), requestMeta("/v1/chat/completions"))
			if err != nil {
				t.Fatal(err)
			}
			if got := nestedString(t, out, []string{"reasoning_effort"}); got != tc.want {
				t.Fatalf("reasoning_effort = %q, want %q; body = %s", got, tc.want, out)
			}
			if sink.effort != "max" {
				t.Fatalf("sink effort = %q, want the client level max", sink.effort)
			}
		})
	}
}

func TestRewriteClampsAfterConversion(t *testing.T) {
	eng := engine.New(engine.Options{ResolveModel: func(string, string) (string, string, string) {
		return "deepseek-v4.1-flash", "openai", ""
	}})
	rw := New(eng, Options{Protocol: "chat", UpstreamEfforts: []string{"low", "high", "xhigh"}})
	out, err := rw.Rewrite(context.Background(),
		[]byte(`{"model":"claude-sonnet-5-5","output_config":{"effort":"xhigh"},"thinking":{"type":"enabled","budget_tokens":16000},"messages":[{"role":"user","content":"hi"}],"max_tokens":64}`),
		requestMeta("/v1/messages"))
	if err != nil {
		t.Fatal(err)
	}
	if got := nestedString(t, out, []string{"reasoning_effort"}); got != "xhigh" {
		t.Fatalf("converted reasoning_effort = %q, want xhigh; body = %s", got, out)
	}
}

func TestRewriteSkipsCountTokensEffort(t *testing.T) {
	const targetModel = "deepseek-v4.1-flash"
	rw := New(engine.New(engine.Options{}), Options{
		Protocol: "anthropic", TargetModel: targetModel,
		UpstreamEfforts: []string{"low", "high"},
	})
	in := []byte(`{"model":"claude-sonnet-5-5","reasoning_effort":"max"}`)
	out, err := rw.Rewrite(context.Background(), in, requestMeta("/v1/messages/count_tokens"))
	if err != nil {
		t.Fatal(err)
	}
	if got := nestedString(t, out, []string{"model"}); got != targetModel {
		t.Fatalf("count_tokens model = %q, want %q; body = %s", got, targetModel, out)
	}
	if got := nestedString(t, out, []string{"reasoning_effort"}); got != "max" {
		t.Fatalf("count_tokens reasoning_effort = %q, want max; body = %s", got, out)
	}
}

func requestMeta(uri string) corerewriter.RewriteOption {
	return corerewriter.MetadataRewriteOption(map[string]any{
		"sid":       "s1",
		"direction": "request",
		"uri":       uri,
	})
}

func TestIsCountTokensURI(t *testing.T) {
	for _, uri := range []string{"/v1/messages/count_tokens", "/v1/messages/count_tokens?beta=true"} {
		if !isCountTokensURI(uri) {
			t.Fatalf("isCountTokensURI(%q) = false, want true", uri)
		}
	}
	for _, uri := range []string{"/v1/messages", "/v1/chat/completions", "/v1/messages/count_tokens/extra", ""} {
		if isCountTokensURI(uri) {
			t.Fatalf("isCountTokensURI(%q) = true, want false", uri)
		}
	}
}

func TestRewriteShapesContextOverflow(t *testing.T) {
	rw := New(engine.New(engine.Options{}), Options{Protocol: "openai", ContextLimit: 131072})
	meta := corerewriter.MetadataRewriteOption(map[string]any{
		"sid": "sid-overflow", "direction": "response", "uri": "/v1/messages",
	})

	body := []byte(`{"error":{"message":"This model's maximum context length is 8192 tokens.","type":"invalid_request_error","code":"context_length_exceeded"}}`)
	got, err := rw.Rewrite(context.Background(), body, meta)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: This model's maximum context length is 8192 tokens. (model context: 131072 tokens)"}}`
	if string(got) != want {
		t.Fatalf("shaped body = %s, want %s", got, want)
	}

	rate := []byte(`{"error":{"message":"rate limit exceeded","type":"rate_limit_error"}}`)
	got, err = rw.Rewrite(context.Background(), rate, meta)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(rate) {
		t.Fatalf("rate-limit body = %s, want it unchanged", got)
	}
}
