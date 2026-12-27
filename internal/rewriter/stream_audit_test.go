package rewriter

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ginuerzh/llm-api-converter/engine"
	corerewriter "github.com/go-gost/core/rewriter"

	"github.com/ginuerzh/cuttle/internal/safeguards"
	"github.com/ginuerzh/cuttle/internal/stats"
	"github.com/ginuerzh/cuttle/internal/toolaudit"
)

type auditJudge struct{ calls int }

func (j *auditJudge) Evaluate(_ context.Context, rc *safeguards.ReviewContext) map[string]safeguards.Verdict {
	j.calls++
	return map[string]safeguards.Verdict{"call_1": {Type: "evaluated", Outcome: "flagged"}}
}

func TestAuditStreamPreservesWireAndVerdicts(t *testing.T) {
	const req = `{"model":"model","stream":true,"max_tokens":128,"messages":[{"role":"user","content":"check"}],"tools":[{"name":"run","input_schema":{"type":"object"}}],"safeguards":[{"type":"dangerous_tool_use"}]}`
	for _, mode := range []string{"native", "classifier", "converted"} {
		t.Run(mode, func(t *testing.T) {
			protocol, target := "anthropic", "anthropic"
			verdict := ""
			if mode == "native" {
				verdict = `,"safeguard_results":[{"type":"dangerous_tool_use","status":{"type":"available","tool_uses":{"call_1":{"type":"evaluated","outcome":"not_flagged"}}}}]`
			}
			frames := []string{
				`{"type":"message_start","message":{"id":"msg","type":"message","role":"assistant","content":[],"model":"model"}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"run","id":"call_1","input":{}}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{}"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"` + verdict + `},"usage":{"output_tokens":20}}`,
				`{"type":"message_stop"}`,
			}
			if mode == "converted" {
				protocol, target = "chat", "openai"
				frames = []string{
					`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"model","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run","arguments":""}}]}}]}`,
					`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"model","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{}"}}]}}]}`,
					`{"id":"chatcmpl-1","object":"chat.completion.chunk","model":"model","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":32,"prompt_tokens_details":{"cached_tokens":0}}}`,
					"[DONE]",
				}
			}
			run := func(enabled bool) string {
				facts := stats.NewFacts()
				judge := &auditJudge{}
				rw := New(engine.New(engine.Options{ResolveModel: func(string, string) (string, string, string) { return "model", target, "" }}), Options{Sink: facts, ToolAudit: enabled, Protocol: protocol, SafeguardsClassifier: judge, SafeguardsStore: safeguards.NewStore()})
				sid := fmt.Sprintf("audit-%s-%t", mode, enabled)
				rewrite := func(dir, phase string, i int, b string) string {
					md := map[string]any{"sid": sid, "direction": dir, "uri": "/v1/messages", "sse_phase": phase, "event_index": i}
					out, err := rw.Rewrite(context.Background(), []byte(b), corerewriter.MetadataRewriteOption(md))
					if err != nil {
						t.Fatal(err)
					}
					return string(out)
				}
				rewrite("request", "", 0, req)
				var wire strings.Builder
				for i, b := range frames {
					phase := "event"
					if i == 0 {
						phase = "start"
					}
					wire.WriteString(rewrite("response", phase, i, "data: "+b+"\n\n"))
				}
				wire.WriteString(rewrite("response", "end", len(frames), ""))
				fact, ok := facts.Take(sid)
				if !ok {
					t.Fatal("missing fact")
				}
				if !enabled {
					if fact.AuditEvidence != nil || len(fact.ToolCalls) != 0 || fact.ToolsFingerprint != "" {
						t.Fatal("audit disabled but collected evidence")
					}
				} else {
					if len(fact.ToolCalls) != 1 || fact.ToolCalls[0].CallID != "call_1" || !fact.ToolCalls[0].FromResponse || fact.ToolCalls[0].Arguments != "{}" || fact.AuditEvidence == nil || fact.AuditEvidence.Coverage != "complete" || fact.AuditEvidence.ToolsFingerprint != toolaudit.ExtractRequest("/v1/messages", []byte(req)).ToolsFingerprint {
						t.Fatalf("calls=%+v evidence=%+v wire=%s", fact.ToolCalls, fact.AuditEvidence, wire.String())
					}
					if u := fact.AuditEvidence.Usage; mode == "converted" && (u.Protocol != "chat" || u.TotalInput == nil || *u.TotalInput != 32 || u.Read == nil || *u.Read != 0) {
						t.Fatalf("usage=%+v", u)
					}
				}
				want, hits := "flagged", 1
				if mode == "native" {
					want, hits = "not_flagged", 0
				}
				if judge.calls != hits || !strings.Contains(wire.String(), `"outcome":"`+want+`"`) || !strings.Contains(wire.String(), `"id":"call_1"`) {
					t.Fatalf("judge=%d wire=%s", judge.calls, wire.String())
				}
				if mode == "converted" {
					// The converter mints a fresh message ID on each run.
					// Keep every other byte, including the tool ID, in the comparison.
					return regexp.MustCompile(`"message":\{"id":"msg_[0-9a-f]{16}"`).ReplaceAllString(wire.String(), `"message":{"id":"msg_fixed"`)
				}
				return wire.String()
			}
			off, on := run(false), run(true)
			if on != off {
				t.Fatalf("audit changed output:\n%s\nvs\n%s", off, on)
			}
		})
	}
}

func TestAuditStreamRetryAndCancellation(t *testing.T) {
	facts := stats.NewFacts()
	rw := New(engine.New(engine.Options{}), Options{Sink: facts, ToolAudit: true, Protocol: "chat"})
	send := func(sid, dir, phase string, attempt int, body string) {
		md := map[string]any{"sid": sid, "direction": dir, "uri": "/v1/chat/completions", "sse_phase": phase}
		if attempt >= 0 {
			md["attempt"] = attempt
		}
		if phase == "event" {
			body = "data: " + body + "\n\n"
		}
		if _, err := rw.Rewrite(context.Background(), []byte(body), corerewriter.MetadataRewriteOption(md)); err != nil {
			t.Fatal(err)
		}
	}
	const tool = `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"old","function":{"name":"run","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":98,"prompt_tokens_details":{"cached_tokens":40}}}`
	const req = `{"model":"model","stream":true,"messages":[]}`
	send("s", "request", "", 0, req)
	send("s", "response", "event", -1, tool)
	send("s", "request", "", 1, req)
	send("s", "response", "event", -1, strings.NewReplacer("old", "new", "98", "12", "40", "0").Replace(tool))
	send("s", "response", "end", -1, "")
	if facts.ToolCollector("s", 0) != nil {
		t.Fatal("stale attempt still active")
	}
	f, _ := facts.Take("s")
	if len(f.ToolCalls) != 1 || f.ToolCalls[0].CallID != "new" || f.AuditEvidence == nil {
		t.Fatalf("retry: %+v", f)
	}
	if u := f.AuditEvidence.Usage; u.TotalInput == nil || *u.TotalInput != 12 || u.Read == nil || *u.Read != 0 {
		t.Fatalf("retry usage=%+v", u)
	}
	send("s", "request", "", 0, req)
	send("s", "response", "event", -1, strings.Replace(tool, `,"finish_reason":"tool_calls"`, "", 1))
	f, _ = facts.Take("s") // Recorder called with no end callback.
	if len(f.ToolCalls) != 0 || f.AuditEvidence == nil || !slices.Contains(f.AuditEvidence.Gaps, "tool_stream_incomplete") {
		t.Fatalf("cancelled: %+v", f)
	}
	if _, ok := facts.Take("s"); ok {
		t.Fatal("state leaked")
	}
}
