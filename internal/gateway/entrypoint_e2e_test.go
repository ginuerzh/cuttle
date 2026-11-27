package gateway_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ginuerzh/cuttle/internal/config"
	"github.com/ginuerzh/cuttle/internal/gateway"
)

// bindings builds an entrypoint's ordered route bindings from route ids for the
// external test package. The fixtures use probe-less bindings, which are always
// eligible.
func bindings(ids ...string) []config.RouteBinding {
	out := make([]config.RouteBinding, len(ids))
	for i, id := range ids {
		out[i] = config.RouteBinding{Route: id}
	}
	return out
}

func writeEntrypointConfig(t *testing.T, dir, upstream string, catchallBeforeStrong bool) string {
	t.Helper()
	entrypoints := `
entrypoints:
  - name: fast
    match: ["gpt-4.5*"]
    routes:
      - route: fast
  - name: strong
    match: ["claude-opus*", "gpt-5.5*"]
    routes:
      - route: strong
  - name: default
    match: ["*"]
    routes:
      - route: fast
`
	if catchallBeforeStrong {
		entrypoints = `
entrypoints:
  - name: fast
    match: ["gpt-4.5*"]
    routes:
      - route: fast
  - name: default
    match: ["*"]
    routes:
      - route: fast
  - name: strong
    match: ["claude-opus*", "gpt-5.5*"]
    routes:
      - route: strong
`
	}
	body := fmt.Sprintf(`
gateway:
  listen: "127.0.0.1:0"
stats:
  path: %q
providers:
  - name: up
    type: generic
    chat: %q
nodes:
  - name: fast-node
    provider: up
    model: fast-model
  - name: strong-node
    provider: up
    model: strong-model
routes:
  - name: fast
    nodes: [fast-node]
  - name: strong
    nodes: [strong-node]
%s`, filepath.Join(dir, "stats.sqlite"), upstream, entrypoints)
	path := filepath.Join(dir, "cuttle.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func gatewayFromConfig(t *testing.T, path string) *gateway.Gateway {
	t.Helper()
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	gw, err := gateway.New(cfg, nil)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if err := gw.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { gw.Close() })
	return gw
}

func postModelAndBody(t *testing.T, gw *gateway.Gateway, model string) string {
	t.Helper()
	resp, err := http.Post("http://"+gw.Addr().String()+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"`+model+`","messages":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s status = %d: %s", model, resp.StatusCode, b)
	}
	return string(b)
}

func TestEntrypointConfigEndToEnd(t *testing.T) {
	var gotModel string
	upstream := testUpstream(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotModel = string(b)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	dir := t.TempDir()
	gw := gatewayFromConfig(t, writeEntrypointConfig(t, dir, upstream.URL, false))

	for _, tc := range []struct {
		model string
		want  string
	}{
		{"gpt-4.5", "fast-model"},
		{"claude-opus-4-5", "strong-model"},
		{"gpt-5.5", "strong-model"},
		{"unknown-model", "fast-model"},
	} {
		gotModel = ""
		postModelAndBody(t, gw, tc.model)
		if !strings.Contains(gotModel, `"model":"`+tc.want+`"`) {
			t.Fatalf("%s upstream body = %s, want model %s", tc.model, gotModel, tc.want)
		}
	}

	// Reorder entrypoints so the catch-all is before strong. Specificity,
	// not file order, decides precedence: claude-opus-4-5 still matches
	// claude-opus* and must route to strong.
	reloaded, err := config.Load(writeEntrypointConfig(t, dir, upstream.URL, true))
	if err != nil {
		t.Fatalf("reload load: %v", err)
	}
	if err := gw.Reload(reloaded); err != nil {
		t.Fatalf("reload: %v", err)
	}
	gotModel = ""
	postModelAndBody(t, gw, "claude-opus-4-5")
	if !strings.Contains(gotModel, `"model":"strong-model"`) {
		t.Fatalf("after reorder upstream body = %s, want strong-model", gotModel)
	}
	gotModel = ""
	postModelAndBody(t, gw, "gpt-5.5")
	if !strings.Contains(gotModel, `"model":"strong-model"`) {
		t.Fatalf("after reorder upstream body = %s, want strong-model (gpt-5.5* beats the catchall)", gotModel)
	}
}

func TestEntrypointCompactBindingRoutesSummarizeRequest(t *testing.T) {
	var gotModels []string
	upstream := testUpstream(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(b, &body)
		gotModels = append(gotModels, body.Model)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"x","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	defer upstream.Close()

	dir := t.TempDir()
	body := fmt.Sprintf(`
gateway:
  listen: "127.0.0.1:0"
stats:
  path: %q
providers:
  - name: up
    type: generic
    chat: %q
nodes:
  - name: fast-node
    provider: up
    model: fast-model
  - name: strong-node
    provider: up
    model: strong-model
routes:
  - name: fast
    nodes: [fast-node]
  - name: strong
    nodes: [strong-node]
entrypoints:
  - name: claude
    match: ["claude-*"]
    routes:
      - route: fast
        when: compact
      - route: strong
`, filepath.Join(dir, "stats.sqlite"), upstream.URL)
	path := filepath.Join(dir, "cuttle.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	gw := gatewayFromConfig(t, path)

	post := func(payload string) {
		t.Helper()
		resp, err := http.Post("http://"+gw.Addr().String()+"/v1/messages", "application/json", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("status = %d: %s", resp.StatusCode, b)
		}
	}

	post(`{"model":"claude-sonnet-4","max_tokens":1000,"system":[{"type":"text","text":"You are a helpful AI assistant tasked with summarizing conversations."}],"messages":[{"role":"user","content":"hi"}]}`)
	if len(gotModels) != 1 || gotModels[0] != "fast-model" {
		t.Fatalf("compaction upstream models = %v, want [fast-model]", gotModels)
	}

	post(`{"model":"claude-sonnet-4","max_tokens":1000,"system":[{"type":"text","text":"You are Claude Code."}],"messages":[{"role":"user","content":"fix the tests"}]}`)
	if len(gotModels) != 2 || gotModels[1] != "strong-model" {
		t.Fatalf("normal upstream models = %v, want [fast-model strong-model]", gotModels)
	}
}
