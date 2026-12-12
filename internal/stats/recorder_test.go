package stats

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ginuerzh/llm-api-converter/engine"

	"github.com/ginuerzh/cuttle/internal/agent"
	"github.com/ginuerzh/cuttle/internal/capture"
)

func TestRecorderCopiesRewriteFields(t *testing.T) {
	s := newStore(t)
	facts := NewFacts()
	ctx := context.Background()
	sid := "rid"

	facts.AddInboundProtocol(sid, "anthropic")
	facts.AddRewriteError(sid, "stream_rewrite", "response", "end", 7)

	body, err := json.Marshal(map[string]any{
		"sid":  sid,
		"node": "route/provider/node",
		"time": time.Now().UTC(),
		"http": map[string]any{"statusCode": 200},
		"err":  "rewrite failed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewRecorder(s, facts, nil, nil).Record(ctx, body); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get(ctx, sid)
	if err != nil || got == nil {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if got.InboundProtocol != "anthropic" || got.ErrorStage != "stream_rewrite" ||
		got.ErrorDirection != "response" || got.SSEPhase != "end" || got.EventIndex != 7 {
		t.Fatalf("row = %+v", got)
	}
}

func TestRecorderRecordsGatewayKey(t *testing.T) {
	s := newStore(t)
	facts := NewFacts()
	sid := "gateway-key"

	facts.AddInboundProtocol(sid, "anthropic")
	facts.AddRewriteError(sid, "stream_rewrite", "response", "end", 7)

	body, err := json.Marshal(map[string]any{
		"sid":  sid,
		"node": "route/provider/node",
		"time": time.Now().UTC(),
		"http": map[string]any{"statusCode": 200},
		"err":  "rewrite failed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewRecorder(s, facts, nil, nil).Record(WithGatewayKeyID(context.Background(), "gk_0000000001"), body); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get(context.Background(), sid)
	if err != nil || got == nil {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if got.GatewayKey != "gk_0000000001" {
		t.Fatalf("gateway key = %q, want the key id", got.GatewayKey)
	}
}

func TestRecorderStoresStreamTTFT(t *testing.T) {
	s := newStore(t)
	facts := NewFacts()
	ctx := context.Background()
	sid := "ttft-rec"
	start := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)

	facts.Add(sid, "", "", engine.Result{Stream: true})
	facts.MarkFirstResponse(sid, start.Add(400*time.Millisecond))

	body, err := json.Marshal(map[string]any{
		"sid": sid, "node": "route/provider/node",
		"time": start, "duration": 2 * time.Second,
		"http": map[string]any{"statusCode": 200},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewRecorder(s, facts, nil, nil).Record(ctx, body); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get(ctx, sid)
	if err != nil || got == nil {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if !got.Stream || got.TTFTMS != 400 {
		t.Fatalf("stream/ttft = %v/%d, want true/400", got.Stream, got.TTFTMS)
	}
}

func TestRecorderSkipsTTFTForNonStreaming(t *testing.T) {
	s := newStore(t)
	facts := NewFacts()
	ctx := context.Background()
	sid := "ttft-plain"
	start := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)

	facts.MarkFirstResponse(sid, start.Add(200*time.Millisecond))
	body, err := json.Marshal(map[string]any{
		"sid": sid, "node": "route/provider/node",
		"time": start, "duration": time.Second,
		"http": map[string]any{"statusCode": 200},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewRecorder(s, facts, nil, nil).Record(ctx, body); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get(ctx, sid)
	if err != nil || got == nil {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if got.Stream || got.TTFTMS != 0 {
		t.Fatalf("stream/ttft = %v/%d, want false/0", got.Stream, got.TTFTMS)
	}
}

func TestRecorderClampsStreamTTFT(t *testing.T) {
	start := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		first    time.Time
		duration time.Duration
		want     int64
	}{
		{"before-start", start.Add(-time.Second), 2 * time.Second, 0},
		{"after-end", start.Add(3 * time.Second), 2 * time.Second, 2000},
		{"sub-millisecond", start.Add(500 * time.Microsecond), time.Second, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(t)
			facts := NewFacts()
			ctx := context.Background()
			sid := "ttft-" + tc.name

			facts.Add(sid, "", "", engine.Result{Stream: true})
			facts.MarkFirstResponse(sid, tc.first)
			body, err := json.Marshal(map[string]any{
				"sid": sid, "node": "route/provider/node",
				"time": start, "duration": tc.duration,
				"http": map[string]any{"statusCode": 200},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := NewRecorder(s, facts, nil, nil).Record(ctx, body); err != nil {
				t.Fatal(err)
			}

			got, err := s.Get(ctx, sid)
			if err != nil || got == nil {
				t.Fatalf("get = %+v err=%v", got, err)
			}
			if got.TTFTMS != tc.want {
				t.Fatalf("ttft = %d, want %d", got.TTFTMS, tc.want)
			}
		})
	}
}

func TestRecorderUsesUpstreamErrorSummary(t *testing.T) {
	s := newStore(t)
	facts := NewFacts()
	ctx := context.Background()
	sid := "rid"

	facts.AddUpstreamError(sid, "rate limit exceeded", "rate_limit_error")
	body, err := json.Marshal(map[string]any{
		"sid":  sid,
		"node": "route/provider/node",
		"time": time.Now().UTC(),
		"http": map[string]any{"statusCode": 429},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewRecorder(s, facts, nil, nil).Record(ctx, body); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get(ctx, sid)
	if err != nil || got == nil {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if got.Error != "rate limit exceeded" || got.ErrorClass != ErrorClassUpstreamQuota {
		t.Fatalf("row = %+v", got)
	}
}

func TestRecorderCopiesRequestContext(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	sid := "ctx"
	body, err := json.Marshal(map[string]any{
		"sid":    sid,
		"node":   "route/provider/node",
		"time":   time.Now().UTC(),
		"client": "10.0.0.5:12345",
		"http": map[string]any{
			"statusCode":  200,
			"method":      "POST",
			"uri":         "/chat/completions",
			"originalUri": "/v1/messages",
			"request": map[string]any{
				"header": map[string][]string{
					"User-Agent":      {"claude-code/1.0"},
					"X-Forwarded-For": {"203.0.113.9, 10.0.0.1"},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewRecorder(s, NewFacts(), nil, nil).Record(ctx, body); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get(ctx, sid)
	if err != nil || got == nil {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if got.URI != "/v1/messages" || got.Method != "POST" ||
		got.ClientIP != "203.0.113.9" || got.UserAgent != "claude-code/1.0" {
		t.Fatalf("row = %+v", got)
	}
}

func TestRecorderClientStatusForUpstreamFailure(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	sid := "timeout"
	body, err := json.Marshal(map[string]any{
		"sid":  sid,
		"node": "route/provider/node",
		"time": time.Now().UTC(),
		"err":  "read tcp 10.0.0.1:1234->1.2.3.4:443: i/o timeout",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewRecorder(s, NewFacts(), nil, nil).Record(ctx, body); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, sid)
	if err != nil || got == nil {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if got.ClientStatus != 502 || got.ErrorClass != ErrorClassGatewayTimeout {
		t.Fatalf("row = %+v", got)
	}
}

func TestRecorderMarksSilentStreamTruncation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		finish    string
		done      bool
		truncated bool
	}{
		{"no terminal event", "", false, true},
		{"finish reason", "stop", false, false},
		{"done sentinel", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(t)
			facts := NewFacts()
			ctx := context.Background()
			sid := "stream"
			facts.Add(sid, "p", "chat", engine.Result{Stream: true})
			facts.AddStreamState(sid, tc.finish, tc.done)
			body, err := json.Marshal(map[string]any{
				"sid":  sid,
				"node": "r/p/n",
				"time": time.Now().UTC(),
				"http": map[string]any{"statusCode": 200},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := NewRecorder(s, facts, nil, nil).Record(ctx, body); err != nil {
				t.Fatal(err)
			}
			got, err := s.Get(ctx, sid)
			if err != nil || got == nil {
				t.Fatalf("get = %+v err=%v", got, err)
			}
			if got.Truncated != tc.truncated || got.SawDone != tc.done || got.FinishReason != tc.finish {
				t.Fatalf("row = %+v", got)
			}
		})
	}
}

func TestRecorderMarksUpstreamTruncationWithoutStream(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	sid := "truncated-no-stream"
	body, err := json.Marshal(map[string]any{
		"sid":  sid,
		"node": "r/p/n",
		"time": time.Now().UTC(),
		"err":  "unexpected EOF",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewRecorder(s, NewFacts(), nil, nil).Record(ctx, body); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, sid)
	if err != nil || got == nil {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if !got.Truncated || got.ErrorClass != ErrorClassUpstreamTruncated || got.ClientStatus != 502 {
		t.Fatalf("row = %+v", got)
	}
}

func TestRecorderCaptureErrorMode(t *testing.T) {
	s := newStore(t)
	facts := NewFacts()
	mgr := capture.NewManager(capture.Policy{Mode: "errors", MaxBytes: 64})
	rec := NewRecorder(s, facts, nil, mgr)
	ctx := context.Background()

	for _, tc := range []struct {
		sid    string
		status int
		err    string
	}{
		{"ok", 200, ""},
		{"bad", 500, "boom"},
	} {
		if _, ok := mgr.Start(tc.sid, "r", "", "", "m"); !ok {
			t.Fatalf("%s not captured", tc.sid)
		}
		mgr.Offer(tc.sid, "request", []byte("in"), []byte("out"), "", 0, 0)
		body, _ := json.Marshal(map[string]any{
			"sid": tc.sid, "node": "r/p/n", "time": time.Now().UTC(),
			"http": map[string]any{
				"statusCode": tc.status,
				"request": map[string]any{"header": map[string][]string{
					"User-Agent":    {"cli"},
					"Authorization": {"Bearer secret"},
				}},
				"response": map[string]any{"header": map[string][]string{
					"Retry-After": {"30"},
					"Set-Cookie":  {"session=secret"},
				}},
			},
			"err": tc.err,
		})
		if err := rec.Record(ctx, body); err != nil {
			t.Fatal(err)
		}
	}
	// Errors mode, success: the buffered bodies are dropped but the header
	// snapshot is kept, so the row is headers-only rather than absent.
	if c, _ := s.GetCapture(ctx, "ok"); c == nil {
		t.Fatal("successful request lost its header snapshot")
	} else if c.RequestOriginal != "" || c.RequestRewritten != "" {
		t.Fatalf("successful request kept bodies: %+v", c)
	} else if c.RequestHeaders["user-agent"] != "cli" {
		t.Fatalf("successful request headers = %+v", c.RequestHeaders)
	}
	if c, _ := s.GetCapture(ctx, "bad"); c == nil || c.RequestRewritten != "out" {
		t.Fatalf("failed request capture = %+v", c)
	} else {
		if c.RequestHeaders["user-agent"] != "cli" || c.ResponseHeaders["retry-after"] != "30" {
			t.Fatalf("capture headers = %+v / %+v", c.RequestHeaders, c.ResponseHeaders)
		}
		// Inverted deliberately: nothing is filtered by default any more, so
		// credential headers are stored like every other header. The header
		// under investigation during an auth failure is usually the
		// credential itself, and the operator owns the database.
		if c.RequestHeaders["authorization"] != "Bearer secret" {
			t.Fatalf("request authorization header = %+v, want carried through", c.RequestHeaders)
		}
		if c.ResponseHeaders["set-cookie"] != "session=secret" {
			t.Fatalf("response set-cookie header = %+v, want carried through", c.ResponseHeaders)
		}
	}
}

func TestRecorderCaptureOffWritesNothing(t *testing.T) {
	s := newStore(t)
	mgr := capture.NewManager(capture.Policy{Mode: "off"})
	rec := NewRecorder(s, NewFacts(), nil, mgr)
	body, _ := json.Marshal(map[string]any{
		"sid": "off", "node": "r/p/n", "time": time.Now().UTC(),
		"http": map[string]any{"statusCode": 200},
	})
	if err := rec.Record(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.GetCapture(context.Background(), "off"); c != nil {
		t.Fatalf("off mode wrote capture: %+v", c)
	}
}

func TestRecorderRecordsRetries(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	sid := "retried"

	body, err := json.Marshal(map[string]any{
		"sid":     sid,
		"node":    "route/provider/node",
		"time":    time.Now().UTC(),
		"http":    map[string]any{"statusCode": 200},
		"retries": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewRecorder(s, NewFacts(), nil, nil).Record(ctx, body); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get(ctx, sid)
	if err != nil || got == nil {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if got.Retries != 1 {
		t.Fatalf("retries = %d, want 1", got.Retries)
	}
}

func TestParseNodeNameIgnoresKeySegment(t *testing.T) {
	for _, in := range []string{"route/provider/node/account-a", "route/provider/node/1"} {
		route, provider, node := parseNodeName(in)
		if route != "route" || provider != "provider" || node != "node" {
			t.Fatalf("parseNodeName(%q) = %q/%q/%q, want route/provider/node", in, route, provider, node)
		}
	}
}

func TestRecorderRecordsDiscardedAttempts(t *testing.T) {
	s := newStore(t)
	body, err := json.Marshal(map[string]any{
		"sid":  "rid",
		"node": "r1/p1/n2",
		"time": time.Now().UTC(),
		"http": map[string]any{
			"statusCode": 200,
			"attempts": []map[string]any{{
				"attempt":        0,
				"node":           "r1/p1/n1",
				"statusCode":     429,
				"responseHeader": map[string][]string{"Retry-After": {"79477"}},
				"responseBody":   []byte(`{"error":{"type":"rate_limit_error","message":"Rate limit exceeded."}}`),
				"durationMs":     9000,
				"bytesIn":        1000,
				"bytesOut":       60,
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr := capture.NewManager(capture.Policy{Mode: "header"})
	if err := NewRecorder(s, NewFacts(), nil, mgr).Record(context.Background(), body); err != nil {
		t.Fatal(err)
	}

	got, err := s.AttemptsForRequest(context.Background(), "rid")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("attempts = %+v, want 1", got)
	}
	a := got[0]
	if a.Node != "n1" || a.Provider != "p1" || a.Route != "r1" || a.Status != 429 {
		t.Fatalf("attempt = %+v", a)
	}
	if a.Error != "Rate limit exceeded." || a.ErrorClass != "upstream_quota" {
		t.Fatalf("attempt message/class = %q/%q", a.Error, a.ErrorClass)
	}
	if a.ResponseHeaders["retry-after"] != "79477" {
		t.Fatalf("attempt headers = %+v", a.ResponseHeaders)
	}
	if a.DurationMS != 9000 || a.BytesIn != 1000 || a.BytesOut != 60 {
		t.Fatalf("attempt duration/bytes = %d/%d/%d", a.DurationMS, a.BytesIn, a.BytesOut)
	}
	if a.BodyPreview != `{"error":{"type":"rate_limit_error","message":"Rate limit exceeded."}}` {
		t.Fatalf("attempt preview = %q", a.BodyPreview)
	}
}

func TestRecorderAttemptHeadersFollowCaptureMode(t *testing.T) {
	ctx := context.Background()
	buildBody := func(sid string) []byte {
		body, err := json.Marshal(map[string]any{
			"sid":  sid,
			"node": "r1/p1/n2",
			"time": time.Now().UTC(),
			"http": map[string]any{
				"statusCode": 200,
				"attempts": []map[string]any{{
					"attempt":    0,
					"node":       "r1/p1/n1",
					"statusCode": 429,
					"responseHeader": map[string][]string{
						"Retry-After": {"30"},
						"Set-Cookie":  {"session=secret"},
					},
					"responseBody": []byte("rate limited"),
					"durationMs":   5,
				}},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return body
	}

	t.Run("off stores no attempt response headers", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "off"})
		if err := NewRecorder(s, NewFacts(), nil, mgr).Record(ctx, buildBody("attempt-off")); err != nil {
			t.Fatal(err)
		}
		got, err := s.AttemptsForRequest(ctx, "attempt-off")
		if err != nil || len(got) != 1 {
			t.Fatalf("attempts = %+v err=%v, want 1", got, err)
		}
		if len(got[0].ResponseHeaders) != 0 {
			t.Fatalf("off-mode attempt headers = %+v, want none", got[0].ResponseHeaders)
		}
	})

	t.Run("header stores every attempt response header including set-cookie", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "header"})
		if err := NewRecorder(s, NewFacts(), nil, mgr).Record(ctx, buildBody("attempt-header")); err != nil {
			t.Fatal(err)
		}
		got, err := s.AttemptsForRequest(ctx, "attempt-header")
		if err != nil || len(got) != 1 {
			t.Fatalf("attempts = %+v err=%v, want 1", got, err)
		}
		if got[0].ResponseHeaders["retry-after"] != "30" || got[0].ResponseHeaders["set-cookie"] != "session=secret" {
			t.Fatalf("header-mode attempt headers = %+v, want retry-after and set-cookie", got[0].ResponseHeaders)
		}
	})
}

func TestRecordHeaderSnapshotDialFailureKeepsRequestHeaders(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	mgr := capture.NewManager(capture.Policy{Mode: "header"})
	rec := NewRecorder(s, NewFacts(), nil, mgr)
	// Dial failure: ro.HTTP is present with request headers but no response
	// side at all (no response, no originalResponse).
	httpPayload := map[string]any{
		"statusCode": 0,
		"request": map[string]any{"header": map[string][]string{
			"Accept":     {"forwarded-accept"},
			"User-Agent": {"cuttle/9.9"},
		}},
		"originalRequest": map[string]any{"header": map[string][]string{
			"Accept":     {"client-accept"},
			"User-Agent": {"client-ua"},
		}},
	}
	if err := rec.Record(ctx, snapshotBody(t, "dial-fail", httpPayload, "r/p/n", "dial tcp: connect: connection refused")); err != nil {
		t.Fatal(err)
	}
	c, _ := s.GetCapture(ctx, "dial-fail")
	if c == nil {
		t.Fatal("dial failure wrote no capture")
	}
	if c.RequestHeaders["accept"] != "client-accept" || c.RequestHeaders["user-agent"] != "client-ua" {
		t.Fatalf("client request headers = %+v", c.RequestHeaders)
	}
	if c.RequestHeadersForwarded["accept"] != "forwarded-accept" || c.RequestHeadersForwarded["user-agent"] != "cuttle/9.9" {
		t.Fatalf("forwarded request headers = %+v", c.RequestHeadersForwarded)
	}
	if len(c.ResponseHeadersOriginal) != 0 || len(c.ResponseHeaders) != 0 {
		t.Fatalf("response headers = original:%+v delivered:%+v, want none", c.ResponseHeadersOriginal, c.ResponseHeaders)
	}
}

func TestRecorderIgnoresPayloadWithoutAttempts(t *testing.T) {
	s := newStore(t)
	body := []byte(`{"sid":"rid2","node":"r1/p1/n1","http":{"statusCode":429}}`)
	if err := NewRecorder(s, NewFacts(), nil, nil).Record(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	got, err := s.AttemptsForRequest(context.Background(), "rid2")
	if err != nil || len(got) != 0 {
		t.Fatalf("attempts = %+v err = %v, want none", got, err)
	}
	row, err := s.Get(context.Background(), "rid2")
	if err != nil || row == nil || row.Status != 429 {
		t.Fatalf("parent row = %+v err = %v", row, err)
	}
}

func TestRecorderAttemptFallsBackToParent(t *testing.T) {
	s := newStore(t)
	ts := time.Now().UTC().Truncate(time.Millisecond)
	ctx := WithGatewayKeyID(context.Background(), "gk_0123456789")
	body, err := json.Marshal(map[string]any{
		"sid":  "rid3",
		"node": "r1/p1/n1",
		"time": ts,
		"http": map[string]any{
			"statusCode": 200,
			"attempts": []map[string]any{{
				"attempt":    0,
				"error":      "dial tcp: connect: connection refused",
				"statusCode": 0,
				"node":       "",
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewRecorder(s, NewFacts(), nil, nil).Record(ctx, body); err != nil {
		t.Fatal(err)
	}

	got, err := s.AttemptsForRequest(context.Background(), "rid3")
	if err != nil || len(got) != 1 {
		t.Fatalf("attempts = %+v err = %v, want 1", got, err)
	}
	a := got[0]
	if a.Route != "r1" || a.Provider != "p1" || a.Node != "n1" {
		t.Fatalf("attempt node = %q/%q/%q, want the parent's r1/p1/n1", a.Route, a.Provider, a.Node)
	}
	if a.GatewayKey != "gk_0123456789" {
		t.Fatalf("attempt gateway key = %q", a.GatewayKey)
	}
	if a.Error != "dial tcp: connect: connection refused" || a.ErrorClass != ErrorClassNetwork {
		t.Fatalf("attempt message/class = %q/%q", a.Error, a.ErrorClass)
	}
	if !a.TS.Equal(ts) {
		t.Fatalf("attempt ts = %v, want the parent's %v", a.TS, ts)
	}
	if len(a.ResponseHeaders) != 0 || a.BodyPreview != "" {
		t.Fatalf("dial failure headers/preview = %+v/%q", a.ResponseHeaders, a.BodyPreview)
	}
}

func TestRecorderSubagentClass(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()

	// No node: the request failed before a node ran, and the class must still
	// come from the client headers.
	body, err := json.Marshal(map[string]any{
		"sid":  "sub",
		"time": time.Now().UTC(),
		"http": map[string]any{
			"statusCode": 502,
			"request": map[string]any{
				"header": map[string][]string{
					"X-Parent-Session-Id": {"ses_parent1"},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewRecorder(s, NewFacts(), nil, nil).Record(ctx, body); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "sub")
	if err != nil || got == nil {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if !got.Subagent || got.SubagentSource != agent.SourceOpenCode {
		t.Fatalf("row = %+v, want subagent opencode", got)
	}

	lead, err := json.Marshal(map[string]any{
		"sid":  "lead",
		"time": time.Now().UTC(),
		"http": map[string]any{
			"statusCode": 200,
			"request": map[string]any{
				"header": map[string][]string{"User-Agent": {"opencode/2.3.0"}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := NewRecorder(s, NewFacts(), nil, nil).Record(ctx, lead); err != nil {
		t.Fatal(err)
	}
	got, err = s.Get(ctx, "lead")
	if err != nil || got == nil {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if got.Subagent || got.SubagentSource != "" {
		t.Fatalf("row = %+v, want no subagent", got)
	}
}

// snapshotHTTP builds one recorder HTTP payload whose four header sources
// carry distinct values, so a test can tell which side each stored map came
// from: originalRequest is the client side, request the forwarded side,
// originalResponse the upstream side and response the delivered side.
func snapshotHTTP(status int) map[string]any {
	return map[string]any{
		"statusCode": status,
		"request": map[string]any{"header": map[string][]string{
			"Accept":        {"forwarded-accept"},
			"User-Agent":    {"cuttle/9.9"},
			"Authorization": {"Bearer forwarded-secret"},
		}},
		"originalRequest": map[string]any{"header": map[string][]string{
			"Accept":        {"client-accept"},
			"User-Agent":    {"client-ua"},
			"Authorization": {"Bearer client-secret"},
		}},
		"response": map[string]any{"header": map[string][]string{
			"Accept":     {"delivered-accept"},
			"Set-Cookie": {"delivered=1"},
		}},
		"originalResponse": map[string]any{"header": map[string][]string{
			"Accept":     {"upstream-accept"},
			"Set-Cookie": {"upstream=1"},
		}},
	}
}

func snapshotBody(t *testing.T, sid string, httpPayload map[string]any, node, errText string) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"sid":  sid,
		"node": node,
		"time": time.Now().UTC(),
		"http": httpPayload,
		"err":  errText,
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func assertSnapshotBodiesEmpty(t *testing.T, c *capture.Capture) {
	t.Helper()
	if c.RequestOriginal != "" || c.RequestRewritten != "" ||
		c.ResponseOriginal != "" || c.ResponseRewritten != "" ||
		c.SSEFirstOriginal != "" || c.SSEFirstRewritten != "" ||
		c.SSELastOriginal != "" || c.SSELastRewritten != "" {
		t.Fatalf("capture carries bodies: %+v", c)
	}
}

func TestRecordHeaderSnapshotByMode(t *testing.T) {
	ctx := context.Background()

	t.Run("off writes no row even with HTTP populated", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "off"})
		rec := NewRecorder(s, NewFacts(), nil, mgr)
		if err := rec.Record(ctx, snapshotBody(t, "off", snapshotHTTP(200), "r/p/n", "")); err != nil {
			t.Fatal(err)
		}
		if c, _ := s.GetCapture(ctx, "off"); c != nil {
			t.Fatalf("off mode wrote capture: %+v", c)
		}
		row, _ := s.Get(ctx, "off")
		if row == nil || row.HasCapture || row.HasBodyCapture {
			t.Fatalf("row = %+v, want no capture flags", row)
		}
	})

	t.Run("header success writes four maps and no bodies", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "header", MaxBytes: 64})
		rec := NewRecorder(s, NewFacts(), nil, mgr)
		// header mode opens no capture session: Start declines and Record
		// synthesizes the snapshot without one.
		if _, ok := mgr.Start("hdr", "r", "", "", "m"); ok {
			t.Fatal("header mode opened a capture session")
		}
		if err := rec.Record(ctx, snapshotBody(t, "hdr", snapshotHTTP(200), "r/p/n", "")); err != nil {
			t.Fatal(err)
		}
		if _, ok := mgr.Finish("hdr"); ok {
			t.Fatal("header mode left a capture session behind")
		}
		c, _ := s.GetCapture(ctx, "hdr")
		if c == nil {
			t.Fatal("header mode wrote no capture")
		}
		assertSnapshotBodiesEmpty(t, c)
		if c.Reason != "mode:header" {
			t.Fatalf("reason = %q, want mode:header", c.Reason)
		}
		if c.RequestHeaders["accept"] != "client-accept" || c.RequestHeaders["user-agent"] != "client-ua" {
			t.Fatalf("client request headers = %+v", c.RequestHeaders)
		}
		if c.RequestHeadersForwarded["accept"] != "forwarded-accept" || c.RequestHeadersForwarded["user-agent"] != "cuttle/9.9" {
			t.Fatalf("forwarded request headers = %+v", c.RequestHeadersForwarded)
		}
		if c.ResponseHeadersOriginal["accept"] != "upstream-accept" || c.ResponseHeadersOriginal["set-cookie"] != "upstream=1" {
			t.Fatalf("original response headers = %+v", c.ResponseHeadersOriginal)
		}
		if c.ResponseHeaders["accept"] != "delivered-accept" || c.ResponseHeaders["set-cookie"] != "delivered=1" {
			t.Fatalf("delivered response headers = %+v", c.ResponseHeaders)
		}
		row, _ := s.Get(ctx, "hdr")
		if row == nil || !row.HasCapture || row.HasBodyCapture {
			t.Fatalf("row = %+v, want hasCapture true and hasBodyCapture false", row)
		}
	})

	t.Run("headerNames nil stores authorization and set-cookie", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "header"})
		rec := NewRecorder(s, NewFacts(), nil, mgr)
		if err := rec.Record(ctx, snapshotBody(t, "creds", snapshotHTTP(200), "r/p/n", "")); err != nil {
			t.Fatal(err)
		}
		c, _ := s.GetCapture(ctx, "creds")
		if c == nil {
			t.Fatal("no capture")
		}
		if c.RequestHeaders["authorization"] != "Bearer client-secret" {
			t.Fatalf("client authorization = %+v", c.RequestHeaders)
		}
		if c.RequestHeadersForwarded["authorization"] != "Bearer forwarded-secret" {
			t.Fatalf("forwarded authorization = %+v", c.RequestHeadersForwarded)
		}
		if c.ResponseHeadersOriginal["set-cookie"] != "upstream=1" || c.ResponseHeaders["set-cookie"] != "delivered=1" {
			t.Fatalf("set-cookie original/delivered = %+v / %+v", c.ResponseHeadersOriginal, c.ResponseHeaders)
		}
	})

	t.Run("errors success keeps headers and drops bodies", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "errors", MaxBytes: 64})
		rec := NewRecorder(s, NewFacts(), nil, mgr)
		if _, ok := mgr.Start("err-ok", "r", "", "", "m"); !ok {
			t.Fatal("errors mode did not open a session")
		}
		mgr.Offer("err-ok", "request", []byte("in"), []byte("out"), "", 0, 0)
		if err := rec.Record(ctx, snapshotBody(t, "err-ok", snapshotHTTP(200), "r/p/n", "")); err != nil {
			t.Fatal(err)
		}
		c, _ := s.GetCapture(ctx, "err-ok")
		if c == nil {
			t.Fatal("successful errors-mode request lost its header snapshot")
		}
		assertSnapshotBodiesEmpty(t, c)
		if c.Reason != "mode:errors" {
			t.Fatalf("reason = %q, want mode:errors", c.Reason)
		}
		if c.RequestHeaders["user-agent"] != "client-ua" || c.RequestHeadersForwarded["user-agent"] != "cuttle/9.9" {
			t.Fatalf("request headers = %+v / %+v", c.RequestHeaders, c.RequestHeadersForwarded)
		}
		row, _ := s.Get(ctx, "err-ok")
		if row == nil || !row.HasCapture || row.HasBodyCapture {
			t.Fatalf("row = %+v, want headers-only capture flags", row)
		}
	})

	t.Run("errors failure keeps headers and bodies", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "errors", MaxBytes: 64})
		rec := NewRecorder(s, NewFacts(), nil, mgr)
		if _, ok := mgr.Start("err-bad", "r", "", "", "m"); !ok {
			t.Fatal("errors mode did not open a session")
		}
		mgr.Offer("err-bad", "request", []byte("in"), []byte("out"), "", 0, 0)
		if err := rec.Record(ctx, snapshotBody(t, "err-bad", snapshotHTTP(500), "r/p/n", "boom")); err != nil {
			t.Fatal(err)
		}
		c, _ := s.GetCapture(ctx, "err-bad")
		if c == nil || c.RequestRewritten != "out" || c.RequestOriginal != "in" {
			t.Fatalf("failed capture = %+v", c)
		}
		if c.RequestHeaders["user-agent"] != "client-ua" || c.ResponseHeaders["set-cookie"] != "delivered=1" {
			t.Fatalf("failed capture headers = %+v / %+v", c.RequestHeaders, c.ResponseHeaders)
		}
		row, _ := s.Get(ctx, "err-bad")
		if row == nil || !row.HasBodyCapture {
			t.Fatalf("row = %+v, want hasBodyCapture true", row)
		}
	})

	t.Run("sample skipped request still gets headers", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "sample", SampleRate: 0, MaxBytes: 64})
		rec := NewRecorder(s, NewFacts(), nil, mgr)
		if _, ok := mgr.Start("sampled-out", "r", "", "", "m"); ok {
			t.Fatal("sampleRate 0 opened a session")
		}
		if err := rec.Record(ctx, snapshotBody(t, "sampled-out", snapshotHTTP(200), "r/p/n", "")); err != nil {
			t.Fatal(err)
		}
		c, _ := s.GetCapture(ctx, "sampled-out")
		if c == nil {
			t.Fatal("skipped sample wrote no header row")
		}
		assertSnapshotBodiesEmpty(t, c)
		if c.Reason != "mode:sample" {
			t.Fatalf("reason = %q, want mode:sample", c.Reason)
		}
		if c.RequestHeadersForwarded["user-agent"] != "cuttle/9.9" {
			t.Fatalf("forwarded headers = %+v", c.RequestHeadersForwarded)
		}
	})

	t.Run("matching rule in header mode yields one bodies and headers row", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "header", MaxBytes: 64})
		if _, err := mgr.AddRule("r", "", "", "m", "investigate", 10, time.Hour); err != nil {
			t.Fatal(err)
		}
		rec := NewRecorder(s, NewFacts(), nil, mgr)
		if _, ok := mgr.Start("ruled", "r", "", "", "m"); !ok {
			t.Fatal("rule did not open a session")
		}
		mgr.Offer("ruled", "request", []byte("in"), []byte("out"), "", 0, 0)
		if err := rec.Record(ctx, snapshotBody(t, "ruled", snapshotHTTP(200), "r/p/n", "")); err != nil {
			t.Fatal(err)
		}
		c, _ := s.GetCapture(ctx, "ruled")
		if c == nil || c.RequestRewritten != "out" {
			t.Fatalf("rule capture = %+v", c)
		}
		if c.Reason != "investigate" {
			t.Fatalf("reason = %q, want investigate", c.Reason)
		}
		if c.RequestHeaders["user-agent"] != "client-ua" || c.RequestHeadersForwarded["user-agent"] != "cuttle/9.9" {
			t.Fatalf("rule capture headers = %+v / %+v", c.RequestHeaders, c.RequestHeadersForwarded)
		}
	})

	t.Run("nil HTTP writes no row and does not panic", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "header"})
		rec := NewRecorder(s, NewFacts(), nil, mgr)
		body, _ := json.Marshal(map[string]any{
			"sid": "nohttp", "node": "r/p/n", "time": time.Now().UTC(), "err": "dial failed",
		})
		if err := rec.Record(ctx, body); err != nil {
			t.Fatal(err)
		}
		if c, _ := s.GetCapture(ctx, "nohttp"); c != nil {
			t.Fatalf("nil HTTP wrote capture: %+v", c)
		}
	})

	t.Run("all maps empty and no bodies writes no row", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "header"})
		rec := NewRecorder(s, NewFacts(), nil, mgr)
		empty := map[string]any{"statusCode": 200}
		if err := rec.Record(ctx, snapshotBody(t, "empty", empty, "r/p/n", "")); err != nil {
			t.Fatal(err)
		}
		if c, _ := s.GetCapture(ctx, "empty"); c != nil {
			t.Fatalf("empty snapshot wrote capture: %+v", c)
		}
	})

	t.Run("unrouted 502 gets a header row", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "header"})
		rec := NewRecorder(s, NewFacts(), nil, mgr)
		if err := rec.Record(ctx, snapshotBody(t, "unrouted", snapshotHTTP(502), "", "no route")); err != nil {
			t.Fatal(err)
		}
		c, _ := s.GetCapture(ctx, "unrouted")
		if c == nil {
			t.Fatal("unrouted 502 wrote no capture")
		}
		if c.RequestHeaders["user-agent"] != "client-ua" || c.RequestHeadersForwarded["user-agent"] != "cuttle/9.9" {
			t.Fatalf("unrouted headers = %+v / %+v", c.RequestHeaders, c.RequestHeadersForwarded)
		}
	})

	t.Run("headerNames accept narrows all maps and attempts", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "header", HeaderNames: []string{"accept"}})
		rec := NewRecorder(s, NewFacts(), nil, mgr)
		httpPayload := snapshotHTTP(200)
		httpPayload["attempts"] = []map[string]any{{
			"attempt":    0,
			"node":       "r/p/n0",
			"statusCode": 429,
			"responseHeader": map[string][]string{
				"Accept":        {"attempt-accept"},
				"Retry-After":   {"30"},
				"Authorization": {"Bearer attempt-secret"},
			},
			"responseBody": []byte("rate limited"),
			"durationMs":   5,
		}}
		if err := rec.Record(ctx, snapshotBody(t, "narrowed", httpPayload, "r/p/n", "")); err != nil {
			t.Fatal(err)
		}
		c, _ := s.GetCapture(ctx, "narrowed")
		if c == nil {
			t.Fatal("narrowed capture missing")
		}
		for name, m := range map[string]map[string]string{
			"requestHeaders":          c.RequestHeaders,
			"requestHeadersForwarded": c.RequestHeadersForwarded,
			"responseHeadersOriginal": c.ResponseHeadersOriginal,
			"responseHeaders":         c.ResponseHeaders,
		} {
			if len(m) != 1 || m["accept"] == "" {
				t.Fatalf("%s = %+v, want only accept", name, m)
			}
		}
		if c.RequestHeaders["accept"] != "client-accept" ||
			c.RequestHeadersForwarded["accept"] != "forwarded-accept" ||
			c.ResponseHeadersOriginal["accept"] != "upstream-accept" ||
			c.ResponseHeaders["accept"] != "delivered-accept" {
			t.Fatalf("narrowed accepts = %+v / %+v / %+v / %+v", c.RequestHeaders, c.RequestHeadersForwarded, c.ResponseHeadersOriginal, c.ResponseHeaders)
		}
		attempts, err := s.AttemptsForRequest(ctx, "narrowed")
		if err != nil || len(attempts) != 1 {
			t.Fatalf("attempts = %+v err=%v, want 1", attempts, err)
		}
		if len(attempts[0].ResponseHeaders) != 1 || attempts[0].ResponseHeaders["accept"] != "attempt-accept" {
			t.Fatalf("attempt headers = %+v, want only accept", attempts[0].ResponseHeaders)
		}
	})

	t.Run("oversize header map stays in budget and marks truncation", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "header"})
		rec := NewRecorder(s, NewFacts(), nil, mgr)
		httpPayload := snapshotHTTP(200)
		big := strings.Repeat("a", 64<<10)
		httpPayload["originalRequest"] = map[string]any{"header": map[string][]string{
			"Accept": {"client-accept"},
			"X-Big":  {big},
		}}
		if err := rec.Record(ctx, snapshotBody(t, "big", httpPayload, "r/p/n", "")); err != nil {
			t.Fatal(err)
		}
		c, _ := s.GetCapture(ctx, "big")
		if c == nil {
			t.Fatal("oversize capture missing")
		}
		charged := 0
		for _, m := range []map[string]string{c.RequestHeaders, c.RequestHeadersForwarded, c.ResponseHeadersOriginal, c.ResponseHeaders} {
			for name, value := range m {
				if strings.Contains(value, big) {
					t.Fatalf("oversize value stored under %q", name)
				}
				charged += len(name) + len(value) + 4
			}
		}
		if charged > maxHeaderSnapshotBytes {
			t.Fatalf("charged snapshot size = %d, want <= %d", charged, maxHeaderSnapshotBytes)
		}
		found := false
		for _, field := range c.TruncatedFields {
			if field == capture.FieldHeaderSnapshot {
				found = true
			}
		}
		if !found {
			t.Fatalf("TruncatedFields = %v, want %q", c.TruncatedFields, capture.FieldHeaderSnapshot)
		}
	})

	t.Run("mode off with on-demand rule captures attempt response headers", func(t *testing.T) {
		s := newStore(t)
		mgr := capture.NewManager(capture.Policy{Mode: "off"})
		if _, err := mgr.AddRule("r", "", "", "", "debug", 5, time.Hour); err != nil {
			t.Fatal(err)
		}
		if _, ok := mgr.Start("off-rule", "r", "", "", "m"); !ok {
			t.Fatal("rule did not start capture")
		}
		rec := NewRecorder(s, NewFacts(), nil, mgr)
		httpPayload := snapshotHTTP(200)
		httpPayload["attempts"] = []map[string]any{{
			"attempt":        0,
			"node":           "r/p/n",
			"statusCode":     429,
			"durationMs":     10,
			"responseHeader": map[string][]string{"Retry-After": {"3"}},
		}}
		if err := rec.Record(ctx, snapshotBody(t, "off-rule", httpPayload, "r/p/n", "")); err != nil {
			t.Fatal(err)
		}
		attempts, err := s.AttemptsForRequest(ctx, "off-rule")
		if err != nil || len(attempts) != 1 {
			t.Fatalf("attempts = %+v err=%v, want 1", attempts, err)
		}
		if attempts[0].ResponseHeaders["retry-after"] != "3" {
			t.Fatalf("attempt headers = %+v, want retry-after=3", attempts[0].ResponseHeaders)
		}
	})
}

func TestRecorderConversationIdentityAndTitle(t *testing.T) {
	st, _ := openStoreAt(t)
	facts := NewFacts()
	rec := NewRecorder(st, facts, nil, nil)
	ctx := context.Background()

	facts.AddConversationTitle("sid-main", "Fix gateway timeout")
	payloadMain := `{"sid":"sid-main","time":"2026-12-12T10:00:00Z","node":"rt/p1/n1","http":{"statusCode":200,"originalRequest":{"header":{"X-Claude-Code-Session-Id":["raw-sess-1"]}},"request":{"header":{}},"response":{"header":{}}}}`
	if err := rec.Record(ctx, []byte(payloadMain)); err != nil {
		t.Fatalf("Record main: %v", err)
	}

	facts.AddConversationTitle("sid-sub", "Subagent prompt should drop")
	payloadSub := `{"sid":"sid-sub","time":"2026-12-12T10:01:00Z","node":"rt/p1/n1","http":{"statusCode":200,"originalRequest":{"header":{"X-Claude-Code-Session-Id":["raw-sess-2"],"X-Claude-Code-Agent-Id":["raw-agent-9"],"X-Claude-Code-Subagent":["true"]}},"request":{"header":{}},"response":{"header":{}}}}`
	if err := rec.Record(ctx, []byte(payloadSub)); err != nil {
		t.Fatalf("Record sub: %v", err)
	}

	mainRow, err := st.Get(ctx, "sid-main")
	if err != nil || mainRow == nil {
		t.Fatalf("Get main: %v, %v", mainRow, err)
	}
	if len(mainRow.ConversationID) != 64 || mainRow.AgentID != "" || mainRow.ConversationTitle != "Fix gateway timeout" {
		t.Fatalf("mainRow = (%q, %q, %q)", mainRow.ConversationID, mainRow.AgentID, mainRow.ConversationTitle)
	}
	if !facts.IsConversationTitled(mainRow.ConversationID) {
		t.Fatal("expected main conversation to be marked titled in Facts")
	}

	subRow, err := st.Get(ctx, "sid-sub")
	if err != nil || subRow == nil {
		t.Fatalf("Get sub: %v, %v", subRow, err)
	}
	if len(subRow.ConversationID) != 64 || len(subRow.AgentID) != 64 {
		t.Fatalf("subRow IDs = (%q, %q), want 64-char hashes", subRow.ConversationID, subRow.AgentID)
	}
	if subRow.ConversationTitle != "" {
		t.Fatalf("subagent title = %q, want empty", subRow.ConversationTitle)
	}
}
