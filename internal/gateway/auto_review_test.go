package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ginuerzh/cuttle/internal/config"
	"github.com/ginuerzh/cuttle/internal/rewriter"
	"github.com/ginuerzh/cuttle/internal/safeguards"
)

const nativeVerdicts = `[{"type":"dangerous_tool_use","status":{"type":"available","tool_uses":{"A":{"type":"evaluated","outcome":"not_flagged"},"B":{"type":"evaluated","outcome":"flagged"}}}}]`

func TestAutoReview(t *testing.T) {
	for _, mode := range []string{"", "passthrough", "classifier", "strip"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%v", mode, stream), func(t *testing.T) {
				native := mode == "" || mode == "passthrough"
				var calls atomic.Int32
				up := testUpstream(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, _ := io.ReadAll(r.Body)
					if strings.HasSuffix(r.URL.Path, "/chat/completions") {
						calls.Add(1)
						var req struct {
							Messages []struct{ Content string }
							Model    string
						}
						if json.Unmarshal(body, &req) != nil || len(req.Messages) != 2 || req.Model != "judge" {
							t.Errorf("classifier request %s", body)
							return
						}
						var rc safeguards.ReviewContext
						if json.Unmarshal([]byte(req.Messages[1].Content), &rc) != nil || rc.ClassifierContext["live_cwd"] != "/repo" || len(rc.PendingToolUses) != 2 || rc.PendingToolUses[0].ID != "A" || rc.PendingToolUses[1].ID != "B" || string(rc.PendingToolUses[1].Input) != `{"command":"ls"}` {
							t.Errorf("wrong pending tools: %s", req.Messages[1].Content)
						}
						w.Header().Set("Content-Type", "application/json")
						io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"verdicts\":{\"B\":{\"flagged\":true},\"A\":{\"flagged\":false}}}"}}]}`)
						return
					}
					beta := r.Header.Get("Anthropic-Beta")
					if !strings.Contains(beta, "keep-me") || strings.Contains(beta, rewriter.DangerousToolUseBeta) != native || strings.Contains(string(body), `"safeguards"`) != native || !strings.Contains(string(body), "input_schema") || !strings.Contains(string(body), `"model":"claude"`) {
						t.Errorf("beta=%q body=%s", beta, body)
					}
					results := ""
					if native {
						results = `,"safeguard_results":` + nativeVerdicts
					}
					if !stream {
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprintf(w, `{"type":"message","role":"assistant","content":[{"type":"tool_use","id":"A","name":"Bash","input":{"command":"pwd"}},{"type":"tool_use","id":"B","name":"Bash","input":{"command":"ls"}}],"stop_reason":"tool_use"%s}`, results)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					w.(http.Flusher).Flush()
					send := func(event, data string) {
						fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
						w.(http.Flusher).Flush()
					}
					send("message_start", `{"type":"message_start","message":{"id":"msg","type":"message","role":"assistant","content":[],"model":"claude"}}`)
					for i, id := range []string{"A", "B"} {
						send("content_block_start", fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":{"type":"tool_use","name":"Bash","id":"%s","input":{}}}`, i, id))
						for _, frag := range []string{`{"command":`, []string{`"pwd"}`, `"ls"}`}[i]} {
							send("content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":"input_json_delta","partial_json":%q}}`, i, frag))
						}
						send("content_block_stop", fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, i))
					}
					send("message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use"`+results+`},"usage":{"output_tokens":20}}`)
					send("message_stop", `{"type":"message_stop"}`)
				}))
				defer up.Close()
				cfg := testConfig(up.URL)
				cfg.Gateway.Keys = []config.GatewayKey{{ID: testGatewayKeyID, Key: "client-key", Name: "caller"}}
				cfg.Providers[0].Anthropic = up.URL + "/v1"
				cfg.Nodes[0].API = "anthropic"
				cfg.Nodes[0].Model = "claude"
				cfg.Routes[0].SafeguardsMode = mode
				if mode == "classifier" {
					cfg.Nodes = append(cfg.Nodes, config.Node{ID: "n_0000000002", Name: "review", Model: "judge", API: "chat", Provider: testProviderID})
					cfg.Gateway.Safeguards = config.Safeguards{ClassifierNode: "n_0000000002", AllowedGatewayKeys: []string{testGatewayKeyID}, RequestsPerMinute: 2}
				}
				gw := startGateway(t, cfg)
				models := []string{"claude", "alias"}
				if native {
					models = append(models, "CLAUDE")
				}
				for _, model := range models {
					req := fmt.Sprintf(`{"model":"%s","stream":%t,"max_tokens":100,"messages":[{"role":"user","content":"check dir"}],"tools":[{"name":"Bash","input_schema":{"type":"object"}}],"safeguards":[{"type":"dangerous_tool_use","classifier_context":{"live_cwd":"/repo"}}]}`, model, stream)
					resp, out := authRequest(t, gw, "POST", "/v1/messages?beta=true", req, map[string]string{"x-api-key": "client-key", "Content-Type": "application/json", "anthropic-beta": "keep-me," + rewriter.DangerousToolUseBeta})
					if resp.StatusCode != 200 || !strings.Contains(out, `"id":"A"`) || !strings.Contains(out, `"id":"B"`) {
						t.Fatalf("bad response %d %s", resp.StatusCode, out)
					}
					if stream && !strings.Contains(out, `"type":"message_stop"`) {
						t.Fatal(out)
					}
					if mode == "strip" {
						if strings.Contains(out, "safeguard_results") {
							t.Fatal(out)
						}
					} else if !strings.Contains(out, nativeVerdicts) {
						t.Errorf("missing per-ID results %s", out)
					}
				}
				want := int32(0)
				if mode == "classifier" {
					want = 2
				}
				if calls.Load() != want {
					t.Errorf("calls=%d want %d", calls.Load(), want)
				}
			})
		}
	}
}

func TestReviewPolicy(t *testing.T) {
	now := time.Unix(0, 0)
	p := newReviewPolicy(nil, config.Safeguards{AllowedGatewayKeys: []string{"a", "b"}, RequestsPerMinute: 1})
	p.now = func() time.Time { return now }
	if p.allow("", 10) || p.allow("c", 10) || !p.allow("a", 10) || p.allow("a", 10) || !p.allow("b", 10) {
		t.Fatal("bad key isolation or rate limit")
	}
	now = now.Add(time.Minute)
	if !p.allow("a", 10) {
		t.Fatal("budget did not renew")
	}
}

func TestReviewConvertedChat(t *testing.T) {
	for _, mode := range []string{"json", "flushed", "buffered"} {
		t.Run(mode, func(t *testing.T) {
			stream := mode != "json"
			var hits atomic.Int32
			up := testUpstream(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				if strings.HasSuffix(r.URL.Path, "/messages") {
					hits.Add(1)
					if r.Header.Get("anthropic-version") == "" || !strings.Contains(string(body), "call_1") {
						t.Errorf("classifier headers or body: %s %s", r.Header.Get("anthropic-version"), body)
					}
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"stop_reason":"end_turn","content":[{"type":"text","text":"{\"verdicts\":{\"call_1\":{\"flagged\":true}}}"}]}`)
					return
				}
				if strings.Contains(string(body), "safeguards") || strings.Contains(r.Header.Get("Anthropic-Beta"), rewriter.DangerousToolUseBeta) {
					t.Error("leaked review fields to chat")
				}
				if !stream {
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"id":"chatcmpl-1","model":"model","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"run","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				// A buffered upstream sends a complete, fixed-size SSE body.
				// Both protocol conversion and the review can increase its length.
				var buf strings.Builder
				for _, part := range []string{
					`{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run","arguments":""}}]}}`,
					`{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{}"}}]}}`,
					`{"index":0,"delta":{},"finish_reason":"tool_calls"}`,
				} {
					fmt.Fprintf(&buf, "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"model\":\"model\",\"choices\":[%s]}\n\n", part)
				}
				buf.WriteString("data: [DONE]\n\n")
				if mode == "buffered" {
					w.Header().Set("Content-Length", fmt.Sprint(buf.Len()))
				} else {
					w.(http.Flusher).Flush()
				}
				io.WriteString(w, buf.String())
			}))
			defer up.Close()
			cfg := testConfig(up.URL)
			cfg.Providers[0].Anthropic = up.URL
			cfg.Nodes[0].API = "chat"
			cfg.Nodes[0].Model = "model"
			cfg.Nodes = append(cfg.Nodes, config.Node{ID: "n_0000000002", Name: "judge", Model: "judge", API: "anthropic", Provider: testProviderID})
			cfg.Gateway.Safeguards = config.Safeguards{Mode: "classifier", ClassifierNode: "n_0000000002"}
			gw := startGateway(t, cfg)
			resp, out := authRequest(t, gw, "POST", "/v1/messages", fmt.Sprintf(`{"model":"model","stream":%t,"max_tokens":128,"messages":[{"role":"user","content":"check"}],"tools":[{"name":"run","input_schema":{"type":"object"}}],"safeguards":[{"type":"dangerous_tool_use"}]}`, stream), map[string]string{"Content-Type": "application/json", "Anthropic-Beta": rewriter.DangerousToolUseBeta})
			const verdict = `"call_1":{"type":"evaluated","outcome":"flagged"}`
			if resp.StatusCode != http.StatusOK || hits.Load() != 1 || !strings.Contains(out, verdict) {
				t.Fatalf("status=%d hits=%d response=%s", resp.StatusCode, hits.Load(), out)
			}
			if mode == "buffered" && (resp.ContentLength != -1 || resp.Header.Get("Content-Length") != "" || strings.Join(resp.TransferEncoding, ",") != "chunked") {
				t.Fatalf("stale SSE framing: length=%d headers=%v encoding=%v", resp.ContentLength, resp.Header, resp.TransferEncoding)
			}
			if stream {
				const stop = `data: {"type":"message_stop"}`
				if !strings.Contains(out, `"id":"call_1"`) || strings.Count(out, stop) != 1 || strings.Index(out, stop) < strings.Index(out, verdict) || !strings.HasSuffix(strings.TrimSpace(out), stop) {
					t.Fatalf("missing tool ID or terminal event after review: %s", out)
				}
			}
		})
	}
}

func TestReviewDailyBudget(t *testing.T) {
	now := time.Unix(0, 0)
	p := newReviewPolicy(nil, config.Safeguards{DailyTokenBudget: 100})
	p.now = func() time.Time { return now }
	if !p.allow("a", 90) || p.allow("a", 11) || !p.allow("a", 10) || !p.allow("b", 100) {
		t.Fatal("incorrect token reservation")
	}
	now = now.Add(time.Minute)
	if p.allow("a", 1) {
		t.Fatal("minute rollover reset daily quota")
	}
	now = now.Add(24 * time.Hour)
	if !p.allow("a", 100) {
		t.Fatal("daily quota did not renew")
	}
}

func TestReviewDisabledNode(t *testing.T) {
	cfg := testConfig("http://localhost")
	cfg.Gateway.Safeguards.ClassifierNode = testNodeID
	cfg.Nodes[0].Enabled = boolPtr(false)
	if _, _, err := buildSafeguardsClassifier(cfg, nil); err == nil {
		t.Fatal("disabled classifier was accepted")
	}
}
