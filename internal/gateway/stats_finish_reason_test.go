package gateway_test

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	xlogger "github.com/go-gost/x/logger"

	"github.com/ginuerzh/cuttle/internal/config"
	"github.com/ginuerzh/cuttle/internal/gateway"
)

// finishReasonConfig pins one node to `api` so the fake upstream speaks that
// wire protocol. The Anthropic and Responses protocols frame every SSE event
// with an `event:` line, which the recorder used to drop wholesale: the request
// landed in the store with an empty finish_reason and looked like a stream that
// stopped for no reason.
func finishReasonConfig(t *testing.T, upstreamURL, api string) *config.Config {
	t.Helper()

	cfg := &config.Config{}
	cfg.Gateway.Listen = "127.0.0.1:0"
	cfg.Stats.Path = filepath.Join(t.TempDir(), "stats.sqlite")
	cfg.Entrypoints = []config.Entrypoint{
		{ID: "e_0000000001", Name: "claude", Match: []string{"claude-*"}, Routes: bindings("r_0000000001")},
	}
	provider := config.Provider{
		ID:   "p_0000000001",
		Name: "p",
		Type: "generic",
		Chat: upstreamURL,
		Keys: []config.ProviderKey{{ID: "pk_0000000001", Name: "key-1", Key: "sk-secret"}},
	}
	switch api {
	case "responses":
		provider.Responses = upstreamURL
	case "anthropic":
		provider.Anthropic = upstreamURL
	}
	cfg.Providers = []config.Provider{provider}
	cfg.Nodes = []config.Node{{
		ID:       "n_0000000001",
		Name:     "p",
		Provider: "p_0000000001",
		Model:    "deepseek-v4-flash",
		API:      api,
	}}
	cfg.Routes = []config.Route{{ID: "r_0000000001", Name: "r", Nodes: []string{"n_0000000001"}}}
	return cfg
}

func sseUpstream(t *testing.T, path string, frames []string) (string, func()) {
	t.Helper()
	up := testUpstream(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path != "" && r.URL.Path != path {
			t.Errorf("upstream path = %q, want %q", r.URL.Path, path)
		}
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		for _, f := range frames {
			fmt.Fprintf(w, "%s\n\n", f)
			if fl != nil {
				fl.Flush()
			}
		}
	}))
	return up.URL, up.Close
}

func postStream(t *testing.T, gw *gateway.Gateway, path, body string, headers map[string]string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, "http://"+gw.Addr().String()+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func startFinishReasonGateway(t *testing.T, cfg *config.Config) *gateway.Gateway {
	t.Helper()
	gw, err := gateway.New(cfg, xlogger.Nop())
	if err != nil {
		t.Fatal(err)
	}
	if err := gw.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { gw.Close() })
	return gw
}

// TestStatsRecordsFinishReasonFromResponsesStream covers the chat -> responses
// target: the terminal event carries only status and output items, so the reason
// has to be derived from the response object.
func TestStatsRecordsFinishReasonFromResponsesStream(t *testing.T) {
	url, closeUp := sseUpstream(t, "/responses", []string{
		"event: response.created\ndata: " + `{"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}`,
		"event: response.output_text.delta\ndata: " + `{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"ok"}`,
		"event: response.completed\ndata: " + `{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":7,"output_tokens":2,"total_tokens":9}}}`,
	})
	defer closeUp()

	gw := startFinishReasonGateway(t, finishReasonConfig(t, url, "responses"))
	postStream(t, gw, "/v1/chat/completions",
		`{"model":"claude-sonnet-5","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
		map[string]string{"Authorization": "Bearer client-key"})

	row := waitRow(t, gw)
	if row.Protocol != "responses" {
		t.Fatalf("protocol = %q, want responses", row.Protocol)
	}
	if row.FinishReason != "stop" {
		t.Fatalf("finish reason = %q, want stop", row.FinishReason)
	}
}

// TestStatsRecordsLengthFromIncompleteResponsesStream pins the truncation
// signal: an upstream that hit max_output_tokens must not look like a clean stop.
func TestStatsRecordsLengthFromIncompleteResponsesStream(t *testing.T) {
	url, closeUp := sseUpstream(t, "/responses", []string{
		"event: response.created\ndata: " + `{"type":"response.created","response":{"id":"resp_2","status":"in_progress","output":[]}}`,
		"event: response.output_text.delta\ndata: " + `{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"ok"}`,
		"event: response.incomplete\ndata: " + `{"type":"response.incomplete","response":{"id":"resp_2","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":7,"output_tokens":2,"total_tokens":9}}}`,
	})
	defer closeUp()

	gw := startFinishReasonGateway(t, finishReasonConfig(t, url, "responses"))
	postStream(t, gw, "/v1/chat/completions",
		`{"model":"claude-sonnet-5","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
		map[string]string{"Authorization": "Bearer client-key"})

	row := waitRow(t, gw)
	if row.FinishReason != "length" {
		t.Fatalf("finish reason = %q, want length", row.FinishReason)
	}
}

// TestStatsRecordsFinishReasonFromAnthropicStream covers the anthropic ->
// anthropic passthrough, the longest blind spot in production: every row on that
// path used to record an empty finish reason.
func TestStatsRecordsFinishReasonFromAnthropicStream(t *testing.T) {
	url, closeUp := sseUpstream(t, "/v1/messages", []string{
		"event: message_start\ndata: " + `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude-sonnet-5","stop_reason":null,"usage":{"input_tokens":9,"output_tokens":1}}}`,
		"event: content_block_start\ndata: " + `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		"event: content_block_delta\ndata: " + `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`,
		"event: content_block_stop\ndata: " + `{"type":"content_block_stop","index":0}`,
		"event: message_delta\ndata: " + `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":2}}`,
		"event: message_stop\ndata: " + `{"type":"message_stop"}`,
	})
	defer closeUp()

	gw := startFinishReasonGateway(t, finishReasonConfig(t, url, "anthropic"))
	postStream(t, gw, "/v1/messages",
		`{"model":"claude-sonnet-5","stream":true,"max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
		map[string]string{"x-api-key": "client-key", "anthropic-version": "2023-06-01"})

	row := waitRow(t, gw)
	if row.Protocol != "anthropic" {
		t.Fatalf("protocol = %q, want anthropic", row.Protocol)
	}
	if row.FinishReason != "stop" {
		t.Fatalf("finish reason = %q, want stop", row.FinishReason)
	}
}

// TestStatsRecordsFinishReasonFromNonStreamingBody covers the plain body: it has
// no SSE phase, so the recorder used to skip it entirely.
func TestStatsRecordsFinishReasonFromNonStreamingBody(t *testing.T) {
	up := testUpstream(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"type":"message","id":"msg_1","role":"assistant","model":"claude-sonnet-5","content":[{"type":"text","text":"ok"}],"stop_reason":"max_tokens","usage":{"input_tokens":9,"output_tokens":2}}`)
	}))
	defer up.Close()

	gw := startFinishReasonGateway(t, finishReasonConfig(t, up.URL, "anthropic"))
	postStream(t, gw, "/v1/messages",
		`{"model":"claude-sonnet-5","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
		map[string]string{"x-api-key": "client-key", "anthropic-version": "2023-06-01"})

	row := waitRow(t, gw)
	if row.Stream {
		t.Fatalf("row stream = true, want a non-streaming row")
	}
	if row.FinishReason != "length" {
		t.Fatalf("finish reason = %q, want length", row.FinishReason)
	}
}
