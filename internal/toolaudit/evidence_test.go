package toolaudit

import (
	"strings"
	"testing"
)

func TestDiagnosticCachePresence(t *testing.T) {
	_, absent := InspectUsage([]byte(`{"usage":{"prompt_tokens":42}}`), "chat")
	if absent.Read != nil || absent.Write != nil || absent.TotalInput == nil || *absent.TotalInput != 42 {
		t.Fatalf("absent=%+v", absent)
	}
	for _, tc := range []struct {
		protocol, body string
		total, read    int64
	}{
		{"chat", `{"usage":{"prompt_tokens":42,"prompt_tokens_details":{"cached_tokens":0}}}`, 42, 0},
		{"responses", `{"response":{"usage":{"input_tokens":42,"input_tokens_details":{"cached_tokens":10}}}}`, 42, 10},
		{"gemini", `{"usageMetadata":{"promptTokenCount":42,"cachedContentTokenCount":10}}`, 42, 10},
		{"anthropic", `{"message":{"usage":{"input_tokens":30,"cache_read_input_tokens":10,"cache_creation_input_tokens":2}}}`, 42, 10},
	} {
		_, u := InspectUsage([]byte("data: "+tc.body+"\n\n"), tc.protocol)
		u.merge(CacheUsage{Protocol: tc.protocol})
		if u.TotalInput == nil || *u.TotalInput != tc.total || u.Read == nil || *u.Read != tc.read {
			t.Errorf("%s: %+v", tc.protocol, u)
		}
	}
	for _, body := range []string{
		`{"usage":{"input_tokens":10,"cache_read_input_tokens":2}}`,
		`{"usage":{"input_tokens":10,"cache_read_input_tokens":-2,"cache_creation_input_tokens":0}}`,
		`{"usage":{"input_tokens":9223372036854775807,"cache_read_input_tokens":1,"cache_creation_input_tokens":0}}`,
	} {
		_, u := InspectUsage([]byte(body), "anthropic")
		if u.TotalInput != nil {
			t.Fatalf("invented total for %s", body)
		}
	}
	details, diag := InspectUsage([]byte("data: "+`{"usage":{"input_tokens":10,"cache_read_input_tokens":3,"cache_creation_input_tokens":5}}`+"\n\ndata: "+`{"usage":{"cache_creation_input_tokens":0}}`+"\n\n"), "anthropic")
	if details.CacheWrite != 5 || diag.Write == nil || *diag.Write != 0 || diag.TotalInput == nil || *diag.TotalInput != 13 {
		t.Fatalf("chart=%+v diagnostic=%+v", details, diag)
	}
}

func TestAuditFingerprintsAndStatus(t *testing.T) {
	const a = `{"name":"read","input_schema":{"type":"object"}}`
	const b = `{"name":"write"}`
	defs := func(tools string) string {
		return ExtractRequest("/v1/messages", []byte(`{"messages":[],"tools":[`+tools+`]}`)).ToolsFingerprint
	}
	h := defs(a + "," + b)
	if !strings.HasPrefix(h, "v1:") || defs(a+", "+b) != h || defs(b+","+a) == h || defs(strings.Replace(a, "object", "string", 1)+","+b) == h {
		t.Fatalf("ordered tools=%q", h)
	}
	if ArgumentsFingerprint(`{"z":1,"a":[1,2]}`) != ArgumentsFingerprint(`{"a":[1,2], "z":1}`) || ArgumentsFingerprint(`{"z":9007199254740992}`) == ArgumentsFingerprint(`{"z":9007199254740993}`) {
		t.Fatal("argument normalization lost precision or depends on key order")
	}
	results := ExtractRequest("/v1/messages", []byte(`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"ok"},{"type":"tool_result","tool_use_id":"b","content":"ok","is_error":false},{"type":"tool_result","tool_use_id":"c","content":"failed","is_error":true}]}]}`)).Results
	if len(results) != 3 || results[0].Status != "" || results[1].Status != "success" || results[2].Status != "error" || results[0].Fingerprint == "" || results[0].Fingerprint != results[1].Fingerprint || results[0].Fingerprint == results[2].Fingerprint {
		t.Fatalf("results=%+v", results)
	}
	chat := ExtractRequest("/v1/chat/completions", []byte(`{"messages":[{"role":"tool","tool_call_id":"a","content":"error"}]}`))
	if len(chat.Results) != 1 || chat.Results[0].Status != "" || chat.Results[0].IsError {
		t.Fatalf("inferred outcome from text: %+v", chat)
	}
}

func TestToolsFingerprintNullMatchesOmitted(t *testing.T) {
	omitted := ExtractRequest("/v1/chat/completions", []byte(`{"messages":[]}`)).ToolsFingerprint
	empty := ExtractRequest("/v1/chat/completions", []byte(`{"messages":[],"tools":[]}`)).ToolsFingerprint
	nullTools := ExtractRequest("/v1/chat/completions", []byte(`{"messages":[],"tools":null}`)).ToolsFingerprint
	if omitted == "" || omitted != empty || omitted != nullTools {
		t.Fatalf("omitted=%q empty=%q null=%q", omitted, empty, nullTools)
	}
}
