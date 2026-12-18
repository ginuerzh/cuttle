package toolaudit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/ginuerzh/cuttle/internal/tokenest"
)

func mustJSON(t *testing.T, raw string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
}

func TestExtractRequestGenerationParams(t *testing.T) {
	cases := []struct {
		name string
		uri  string
		body string
		want GenerationParams
	}{
		{
			name: "anthropic",
			uri:  "/v1/messages",
			body: `{"model":"m","max_tokens":128,"temperature":0,"top_p":0.9,"stop_sequences":["x"],"tool_choice":{"type":"tool","name":"read"},"messages":[]}`,
			want: GenerationParams{MaxTokens: intPtr(128), Temperature: floatPtr(0), TopP: floatPtr(0.9), HasStop: true, ToolChoice: "tool:read"},
		},
		{
			name: "chat max_completion_tokens fallback",
			uri:  "/v1/chat/completions",
			body: `{"messages":[],"max_completion_tokens":64,"stop":"end","tool_choice":{"type":"function","function":{"name":"bash"}}}`,
			want: GenerationParams{MaxTokens: intPtr(64), HasStop: true, ToolChoice: "function:bash"},
		},
		{
			name: "chat string tool_choice",
			uri:  "/v1/chat/completions",
			body: `{"messages":[],"tool_choice":"auto"}`,
			want: GenerationParams{ToolChoice: "auto"},
		},
		{
			name: "responses",
			uri:  "/v1/responses",
			body: `{"input":"hi","max_output_tokens":256,"temperature":1,"top_p":0.5,"tool_choice":{"type":"function","name":"ls"}}`,
			want: GenerationParams{MaxTokens: intPtr(256), Temperature: floatPtr(1), TopP: floatPtr(0.5), ToolChoice: "function:ls"},
		},
		{
			name: "gemini",
			uri:  "/v1beta/models/gemini-2.5-pro:generateContent",
			body: `{"contents":[],"generationConfig":{"maxOutputTokens":99,"temperature":0,"topP":0.8,"stopSequences":["z"]},"toolConfig":{"functionCallingConfig":{"mode":"AUTO"}}}`,
			want: GenerationParams{MaxTokens: intPtr(99), Temperature: floatPtr(0), TopP: floatPtr(0.8), HasStop: true, ToolChoice: "AUTO"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := ExtractRequest(tc.uri, []byte(tc.body))
			var got GenerationParams
			if f.GenParams == "" {
				t.Fatalf("GenParams empty")
			}
			mustJSON(t, f.GenParams, &got)
			if !equalParams(got, tc.want) {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}

func intPtr(v int) *int           { return &v }
func floatPtr(v float64) *float64 { return &v }

func equalParams(a, b GenerationParams) bool {
	if (a.MaxTokens == nil) != (b.MaxTokens == nil) || (a.MaxTokens != nil && *a.MaxTokens != *b.MaxTokens) {
		return false
	}
	if (a.Temperature == nil) != (b.Temperature == nil) || (a.Temperature != nil && *a.Temperature != *b.Temperature) {
		return false
	}
	if (a.TopP == nil) != (b.TopP == nil) || (a.TopP != nil && *a.TopP != *b.TopP) {
		return false
	}
	return a.HasStop == b.HasStop && a.ToolChoice == b.ToolChoice
}

func TestExtractRequestContentCounts(t *testing.T) {
	text := "hello world"
	textTokens := int(math.Ceil(tokenest.EstimateText(text)))
	cases := []struct {
		name string
		uri  string
		body string
		want ContentCounts
	}{
		{
			name: "anthropic",
			uri:  "/v1/messages",
			body: `{"messages":[{"role":"user","content":[{"type":"text","text":"hello world"},{"type":"thinking","thinking":"hmm"},{"type":"image","source":{}},{"type":"document","source":{}}]}]}`,
			want: ContentCounts{
				TextBlocks: 1, ThinkingBlocks: 1, ImageBlocks: 1, DocumentBlocks: 1,
				TextTokens:     textTokens,
				ThinkingTokens: int(math.Ceil(tokenest.EstimateText("hmm"))),
				ImageTokens:    tokenest.ImageTokens, DocumentTokens: tokenest.DocumentTokens,
			},
		},
		{
			name: "chat string and image",
			uri:  "/v1/chat/completions",
			body: `{"messages":[{"role":"user","content":"hello world"},{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AA"}}]}]}`,
			want: ContentCounts{TextBlocks: 1, ImageBlocks: 1, TextTokens: textTokens, ImageTokens: tokenest.ImageTokens},
		},
		{
			name: "gemini text and inline image",
			uri:  "/v1beta/models/x:generateContent",
			body: `{"contents":[{"role":"user","parts":[{"text":"hello world"},{"inlineData":{"mimeType":"image/png","data":"AA"}}]}]}`,
			want: ContentCounts{TextBlocks: 1, ImageBlocks: 1, TextTokens: textTokens, ImageTokens: tokenest.ImageTokens},
		},
		{
			name: "responses input",
			uri:  "/v1/responses",
			body: `{"input":[{"role":"user","content":[{"type":"input_text","text":"hello world"},{"type":"input_file","file_id":"f"}]}]}`,
			want: ContentCounts{TextBlocks: 1, DocumentBlocks: 1, TextTokens: textTokens, DocumentTokens: tokenest.DocumentTokens},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := ExtractRequest(tc.uri, []byte(tc.body))
			var got ContentCounts
			if f.ContentCounts == "" {
				t.Fatalf("ContentCounts empty")
			}
			mustJSON(t, f.ContentCounts, &got)
			if got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}

func TestExtractRequestSystemFingerprint(t *testing.T) {
	norm := "you are helpful"
	want := hex.EncodeToString(func() []byte {
		s := sha256.Sum256([]byte(norm))
		return s[:]
	}())
	wantTokens := int(math.Ceil(tokenest.EstimateText(norm) * tokenest.DefaultSafetyFactor))

	cases := []struct {
		name string
		uri  string
		body string
	}{
		{"anthropic string", "/v1/messages", `{"system":"you are   helpful","messages":[]}`},
		{"anthropic blocks", "/v1/messages", `{"system":[{"type":"text","text":"you are"},{"type":"text","text":"helpful"}],"messages":[]}`},
		{"chat system message", "/v1/chat/completions", `{"messages":[{"role":"system","content":"you are helpful"}]}`},
		{"responses instructions", "/v1/responses", `{"instructions":"you are helpful","input":"hi"}`},
		{"gemini systemInstruction", "/v1beta/models/x:generateContent", `{"systemInstruction":{"parts":[{"text":"you are helpful"}]},"contents":[]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := ExtractRequest(tc.uri, []byte(tc.body))
			if f.SystemSHA256 != want {
				t.Fatalf("sha = %q want %q", f.SystemSHA256, want)
			}
			if f.SystemTokens != wantTokens {
				t.Fatalf("tokens = %d want %d", f.SystemTokens, wantTokens)
			}
		})
	}

	empty := ExtractRequest("/v1/messages", []byte(`{"messages":[]}`))
	if empty.SystemSHA256 != "" || empty.SystemTokens != 0 {
		t.Fatalf("empty system = %q/%d", empty.SystemSHA256, empty.SystemTokens)
	}
}

func TestExtractRequestToolCallsAnthropic(t *testing.T) {
	body := `{"messages":[
		{"role":"assistant","content":[{"type":"text","text":"ok"},{"type":"tool_use","id":"toolu_1","name":"bash","input":{"cmd":"ls"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}],"is_error":true}]}
	]}`
	f := ExtractRequest("/v1/messages", []byte(body))
	if len(f.Calls) != 1 || f.Calls[0].CallID != "toolu_1" || f.Calls[0].ToolName != "bash" || f.Calls[0].Arguments != `{"cmd":"ls"}` {
		t.Fatalf("calls = %+v", f.Calls)
	}
	if len(f.Results) != 1 || f.Results[0].CallID != "toolu_1" || f.Results[0].Result != "a\nb" || !f.Results[0].IsError {
		t.Fatalf("results = %+v", f.Results)
	}
}

func TestExtractRequestToolCallsChat(t *testing.T) {
	body := `{"messages":[
		{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"bash","arguments":"{\"cmd\":\"ls\"}"}}]},
		{"role":"tool","tool_call_id":"call_1","content":"ok"},
		{"role":"assistant","function_call":{"name":"legacy","arguments":"{}"}},
		{"role":"function","name":"legacy","content":"old"}
	]}`
	f := ExtractRequest("/v1/chat/completions", []byte(body))
	if len(f.Calls) != 2 {
		t.Fatalf("calls = %+v", f.Calls)
	}
	if f.Calls[0].CallID != "call_1" || f.Calls[0].ToolName != "bash" || f.Calls[0].Arguments != `{"cmd":"ls"}` {
		t.Fatalf("call[0] = %+v", f.Calls[0])
	}
	if f.Calls[1].CallID != "chat:fn:1" || f.Calls[1].ToolName != "legacy" {
		t.Fatalf("call[1] = %+v", f.Calls[1])
	}
	if len(f.Results) != 2 || f.Results[0].CallID != "call_1" || f.Results[0].Result != "ok" {
		t.Fatalf("results = %+v", f.Results)
	}
	if f.Results[1].CallID != "chat:fn:1" || f.Results[1].Result != "old" {
		t.Fatalf("legacy result = %+v", f.Results[1])
	}
}

func TestExtractRequestToolCallsResponses(t *testing.T) {
	body := `{"input":[
		{"type":"function_call","call_id":"call_1","name":"bash","arguments":"{\"cmd\":\"ls\"}"},
		{"type":"custom_tool_call","call_id":"c2","name":"cmd","input":"raw input"},
		{"type":"function_call_output","call_id":"call_1","output":"ok"}
	]}`
	f := ExtractRequest("/v1/responses", []byte(body))
	if len(f.Calls) != 2 {
		t.Fatalf("calls = %+v", f.Calls)
	}
	if f.Calls[0].CallID != "call_1" || f.Calls[0].ToolName != "bash" || f.Calls[0].Arguments != `{"cmd":"ls"}` {
		t.Fatalf("call[0] = %+v", f.Calls[0])
	}
	if f.Calls[1].CallID != "c2" || f.Calls[1].ToolName != "cmd" || f.Calls[1].Arguments != "raw input" {
		t.Fatalf("call[1] = %+v", f.Calls[1])
	}
	if len(f.Results) != 1 || f.Results[0].CallID != "call_1" || f.Results[0].Result != "ok" {
		t.Fatalf("results = %+v", f.Results)
	}
}

func TestExtractRequestToolCallsResponsesPrefersCallID(t *testing.T) {
	body := `{"input":[{"type":"function_call","id":"fc_1","call_id":"call_real","name":"bash","arguments":"{}"}]}`
	f := ExtractRequest("/v1/responses", []byte(body))
	if len(f.Calls) != 1 || f.Calls[0].CallID != "call_real" {
		t.Fatalf("calls = %+v", f.Calls)
	}
}

func TestExtractRequestToolCallsGeminiHeuristic(t *testing.T) {
	body := `{"contents":[
		{"role":"model","parts":[{"functionCall":{"name":"bash","args":{"cmd":"ls"}}},{"functionCall":{"name":"bash","args":{"cmd":"ls"}}}]},
		{"role":"user","parts":[{"functionResponse":{"name":"bash","response":{"result":"ok"}}},{"functionResponse":{"name":"bash","response":{"error":"boom"}}},{"functionResponse":{"name":"other","response":{}}}]}
	]}`
	f := ExtractRequest("/v1beta/models/gemini-2.5-pro:generateContent", []byte(body))
	if len(f.Calls) != 2 || len(f.Results) != 3 {
		t.Fatalf("calls=%+v results=%+v", f.Calls, f.Results)
	}
	if f.Calls[0].Pairing != "heuristic" || f.Calls[0].CallID == "" || f.Calls[1].CallID == "" {
		t.Fatalf("calls = %+v", f.Calls)
	}
	if f.Calls[0].CallID == f.Calls[1].CallID {
		t.Fatalf("duplicate identical calls must get distinct ids: %q", f.Calls[0].CallID)
	}
	if f.Results[0].CallID != f.Calls[0].CallID || f.Results[0].Result != `{"result":"ok"}` || f.Results[0].IsError {
		t.Fatalf("result[0] = %+v", f.Results[0])
	}
	if f.Results[1].CallID != f.Calls[1].CallID || !f.Results[1].IsError {
		t.Fatalf("result[1] = %+v", f.Results[1])
	}
	if !strings.HasPrefix(f.Results[2].CallID, "gemini:orphan:other:") {
		t.Fatalf("orphan result = %+v", f.Results[2])
	}
}

func TestExtractRequestToolCallsResultsOnlyNoCalls(t *testing.T) {
	body := `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"late"}]}]}`
	f := ExtractRequest("/v1/messages", []byte(body))
	if len(f.Calls) != 0 || len(f.Results) != 1 || f.Results[0].CallID != "t1" {
		t.Fatalf("got calls=%+v results=%+v", f.Calls, f.Results)
	}
}

func TestExtractRequestResponsesCustomToolCallOutput(t *testing.T) {
	body := `{"input":[
		{"type":"custom_tool_call","call_id":"c2","name":"cmd","input":"raw"},
		{"type":"custom_tool_call_output","call_id":"c2","output":"done"}
	]}`
	f := ExtractRequest("/v1/responses", []byte(body))
	if len(f.Results) != 1 || f.Results[0].CallID != "c2" || f.Results[0].Result != "done" {
		t.Fatalf("results = %+v", f.Results)
	}
}

func TestExtractRequestResponsesReasoningNotDoubleCounted(t *testing.T) {
	body := `{"input":[{"type":"reasoning","content":[{"type":"reasoning_text","text":"think"}]}]}`
	f := ExtractRequest("/v1/responses", []byte(body))
	var counts ContentCounts
	mustJSON(t, f.ContentCounts, &counts)
	if counts.ThinkingBlocks != 1 {
		t.Fatalf("thinking blocks = %d, want 1 (%+v)", counts.ThinkingBlocks, counts)
	}
	if want := int(math.Ceil(tokenest.EstimateText("think"))); counts.ThinkingTokens != want {
		t.Fatalf("thinking tokens = %d, want %d", counts.ThinkingTokens, want)
	}
}

func TestExtractRequestStructuredToolResult(t *testing.T) {
	body := `{"input":[
		{"type":"function_call","call_id":"c1","name":"f","arguments":"{}"},
		{"type":"function_call_output","call_id":"c1","output":{"ok":true}}
	]}`
	f := ExtractRequest("/v1/responses", []byte(body))
	if len(f.Results) != 1 || f.Results[0].Result != `{"ok":true}` {
		t.Fatalf("results = %+v", f.Results)
	}
}

func TestExtractRequestSkipsCountTokensAndInvalid(t *testing.T) {
	for _, tc := range []struct {
		uri, body string
	}{
		{"/v1/messages/count_tokens", `{"system":"x","messages":[],"max_tokens":1}`},
		{"/v1/messages", `not json`},
		{"/unknown/path", `{"system":"x"}`},
	} {
		f := ExtractRequest(tc.uri, []byte(tc.body))
		if f.GenParams != "" || f.ContentCounts != "" || f.SystemSHA256 != "" {
			t.Fatalf("%s %q: got %+v, want zero facts", tc.uri, tc.body, f)
		}
	}
}
