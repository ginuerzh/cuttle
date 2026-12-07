package gateway_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// openCodeStopRejectingUpstream mimics opencode's Go inference endpoint for a
// model served only through the Responses API: its chat shim rejects a body that
// carries stop sequences, and accepts everything else. A model with a native
// chat-completions endpoint keeps accepting the field.
func openCodeStopRejectingUpstream(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models"):
			io.WriteString(w, `{"data":[
				{"id":"subq-savant-1.4-free","api":{"responses":{}},"recommended_api":"responses"},
				{"id":"deepseek-v4.1-flash","api":{"chat-completions":{}},"recommended_api":"chat-completions"}
			]}`)
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			bodies = append(bodies, string(b))
			mu.Unlock()
			if strings.Contains(string(b), `"stop"`) {
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"stop: Responses does not support stop sequences"}}`)
				return
			}
			io.WriteString(w, `{"id":"x","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
		default:
			t.Errorf("unexpected upstream path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), bodies...)
	}
}

func writeResponsesOnlyConfig(t *testing.T, dir, upstream string) string {
	t.Helper()
	body := fmt.Sprintf(`
gateway:
  listen: "127.0.0.1:0"
stats:
  path: %q
providers:
  - name: upstream
    type: generic
    chat: %q
nodes:
  - name: free-node
    provider: upstream
    model: subq-savant-1.4-free
    api: chat
  - name: native-node
    provider: upstream
    model: deepseek-v4.1-flash
    api: chat
routes:
  - name: free
    nodes: [free-node]
  - name: native
    nodes: [native-node]
entrypoints:
  - name: free
    match: ["claude-sonnet*"]
    routes:
      - route: free
  - name: native
    match: ["claude-haiku*"]
    routes:
      - route: native
`, filepath.Join(dir, "stats.sqlite"), upstream+"/v1")
	path := filepath.Join(dir, "cuttle.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// postAnthropic sends the side-channel request Claude Code issues with
// max_tokens:64 and a stop sequence, and returns the status and body.
func postAnthropic(t *testing.T, base, model string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/v1/messages",
		strings.NewReader(`{"model":"`+model+`","max_tokens":64,"stop_sequences":["</severity>"],"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// TestGatewayDropsStopSequencesOnlyForResponsesOnlyModels reproduces the
// production failure: an Anthropic client sends stop_sequences, cuttle converts
// to chat, and the upstream rejects the field. The Responses-only model must
// succeed with the field removed; a natively chat-served model keeps the field
// and still fails, which is what proves the drop is catalog-driven.
func TestGatewayDropsStopSequencesOnlyForResponsesOnlyModels(t *testing.T) {
	upstream, seen := openCodeStopRejectingUpstream(t)
	dir := t.TempDir()
	gw := gatewayFromConfig(t, writeResponsesOnlyConfig(t, dir, upstream.URL))
	base := "http://" + gw.Addr().String()

	status, body := postAnthropic(t, base, "claude-sonnet-5")
	if status != http.StatusOK {
		t.Fatalf("responses-only status = %d: %s", status, body)
	}
	if len(seen()) != 1 {
		t.Fatalf("upstream calls = %d, want 1", len(seen()))
	}
	got := seen()[0]
	if strings.Contains(got, `"stop"`) {
		t.Fatalf("upstream body = %s, want no stop field", got)
	}
	if !strings.Contains(got, `"max_tokens":64`) || !strings.Contains(got, `"subq-savant-1.4-free"`) {
		t.Fatalf("upstream body = %s, want max_tokens and target model kept", got)
	}

	status, body = postAnthropic(t, base, "claude-haiku-4-5")
	if status != http.StatusBadRequest {
		t.Fatalf("native model status = %d, want the upstream 400: %s", status, body)
	}
	if !strings.Contains(body, "does not support stop sequences") {
		t.Fatalf("native model body = %s, want the upstream stop rejection", body)
	}
	if n := len(seen()); n != 2 {
		t.Fatalf("upstream calls = %d, want 2", n)
	}
	if !strings.Contains(seen()[1], `"stop"`) {
		t.Fatalf("native upstream body = %s, want the stop field kept", seen()[1])
	}
}
