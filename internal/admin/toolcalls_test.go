package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ginuerzh/cuttle/internal/stats"
)

func TestToolCallsEndpoint(t *testing.T) {
	_, rel, _, ts := newTestAdmin(t)
	ctx := context.Background()

	resp, err := http.Get(ts.URL + "/api/stats/tool-calls?conversation=conv1")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", resp.StatusCode)
	}

	client, _ := login(t, ts.URL)
	base := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := rel.store.PutToolCalls(ctx, []stats.ToolCall{
		{Scope: "conv1", CallID: "c1", RequestID: "r1", ConversationID: "conv1", ToolName: "bash", TS: base},
		{Scope: "conv1", CallID: "c2", RequestID: "r1", ConversationID: "conv1", ToolName: "read", TS: base.Add(time.Second)},
		{Scope: "conv1", CallID: "c3", RequestID: "r2", ConversationID: "conv1", ToolName: "write", TS: base.Add(2 * time.Second)},
	}); err != nil {
		t.Fatal(err)
	}

	get := func(path string) (int, []byte) {
		t.Helper()
		resp := doJSON(t, client, http.MethodGet, ts.URL+path, "", "")
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, b
	}

	if code, b := get("/api/stats/tool-calls"); code != http.StatusBadRequest {
		t.Fatalf("missing params = %d: %s, want 400", code, b)
	}

	code, b := get("/api/stats/tool-calls?conversation=unknown")
	if code != http.StatusOK {
		t.Fatalf("unknown conversation = %d: %s", code, b)
	}
	var empty struct {
		Calls          []stats.ToolCall             `json:"calls"`
		TruncatedCalls bool                         `json:"truncatedCalls"`
		Completeness   *stats.ToolAuditCompleteness `json:"completeness"`
		Evidence       *stats.ToolAuditEvidence     `json:"evidence"`
	}
	if err := json.Unmarshal(b, &empty); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	if empty.Calls == nil || len(empty.Calls) != 0 || empty.TruncatedCalls {
		t.Fatalf("unknown conversation payload = %s", b)
	}
	if empty.Completeness == nil || empty.Completeness.Verdict != "unknown" ||
		empty.Completeness.Gaps == nil || len(empty.Completeness.Gaps) != 0 {
		t.Fatalf("unknown conversation completeness = %s", b)
	}
	if empty.Evidence == nil || *empty.Evidence != (stats.ToolAuditEvidence{}) {
		t.Fatalf("unknown conversation evidence = %s", b)
	}
	if !strings.Contains(string(b), `"gaps":[]`) || !strings.Contains(string(b), `"calls":[]`) {
		t.Fatalf("unknown conversation arrays = %s", b)
	}

	code, b = get("/api/stats/tool-calls?conversation=conv1&limit=2")
	if code != http.StatusOK {
		t.Fatalf("conv listing = %d: %s", code, b)
	}
	var got struct {
		Calls          []stats.ToolCall `json:"calls"`
		TruncatedCalls bool             `json:"truncatedCalls"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	if !got.TruncatedCalls || len(got.Calls) != 2 || got.Calls[0].CallID != "c1" || got.Calls[1].CallID != "c2" {
		t.Fatalf("limit payload = %s", b)
	}

	code, b = get("/api/stats/tool-calls?request=r2")
	if code != http.StatusOK {
		t.Fatalf("request listing = %d: %s", code, b)
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	if len(got.Calls) != 1 || got.Calls[0].CallID != "c3" {
		t.Fatalf("request payload = %s", b)
	}
	if strings.Contains(string(b), `"completeness"`) || strings.Contains(string(b), `"evidence"`) {
		t.Fatalf("request payload must omit completeness/evidence: %s", b)
	}

	code, b = get("/api/stats/tool-calls?conversation=conv1&limit=5000")
	if code != http.StatusOK {
		t.Fatalf("limit clamp = %d: %s", code, b)
	}

	srvNoStats, _, _, ts2 := newTestAdmin(t)
	srvNoStats.stats = nil
	client2, _ := login(t, ts2.URL)
	resp2 := doJSON(t, client2, http.MethodGet, ts2.URL+"/api/stats/tool-calls?conversation=conv1", "", "")
	b2, _ := io.ReadAll(resp2.Body)
	if resp2.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(b2), "stats disabled") {
		t.Fatalf("disabled = %d: %s", resp2.StatusCode, b2)
	}
}

func TestToolCallsConversationCompleteness(t *testing.T) {
	_, rel, _, ts := newTestAdmin(t)
	ctx := context.Background()
	base := time.Now().Add(-time.Hour).Truncate(time.Second)

	for _, row := range []stats.Request{
		{ID: "cr1", SID: "cr1", TS: base, Provider: "p1", Status: 200, ConversationID: "conv-complete", ToolAuditState: "ok", FinishReason: "tool_calls"},
		{ID: "cr2", SID: "cr2", TS: base.Add(time.Minute), Provider: "p1", Status: 200, ConversationID: "conv-complete", ToolAuditState: "ok"},
	} {
		if err := rel.store.Insert(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	if err := rel.store.PutToolCalls(ctx, []stats.ToolCall{
		{Scope: "conv-complete", CallID: "cc1", RequestID: "cr1", ConversationID: "conv-complete", ToolName: "bash", Source: "response", Result: "done", ResultRequestID: "cr2", TS: base},
	}); err != nil {
		t.Fatal(err)
	}

	client, _ := login(t, ts.URL)
	resp := doJSON(t, client, http.MethodGet, ts.URL+"/api/stats/tool-calls?conversation=conv-complete", "", "")
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("conversation = %d: %s", resp.StatusCode, b)
	}
	var got struct {
		Calls          []stats.ToolChainCall        `json:"calls"`
		TruncatedCalls bool                         `json:"truncatedCalls"`
		Completeness   *stats.ToolAuditCompleteness `json:"completeness"`
		Evidence       *stats.ToolAuditEvidence     `json:"evidence"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	if got.Completeness == nil || got.Completeness.Verdict != "complete" {
		t.Fatalf("completeness = %s", b)
	}
	if got.Completeness.Gaps == nil || len(got.Completeness.Gaps) != 0 || !strings.Contains(string(b), `"gaps":[]`) {
		t.Fatalf("gaps = %s", b)
	}
	if got.Evidence == nil || got.Evidence.Turns != 2 || got.Evidence.Missing != 2 {
		t.Fatalf("evidence = %s", b)
	}
	if len(got.Calls) != 1 || got.Calls[0].CallID != "cc1" || got.Calls[0].Source != "response" || got.Calls[0].OriginTurn != 1 || got.Calls[0].OriginRequestID != "cr1" {
		t.Fatalf("calls = %s", b)
	}
	if !strings.Contains(string(b), `"evidence"`) || !strings.Contains(string(b), `"originTurn":1`) || !strings.Contains(string(b), `"source":"response"`) {
		t.Fatalf("raw payload = %s", b)
	}
	// Embedded ToolCall JSON stays flat: decoding into []ToolCall also works.
	var flat []stats.ToolCall
	var raw struct {
		Calls []stats.ToolCall `json:"calls"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf("decode flat %s: %v", b, err)
	}
	flat = raw.Calls
	if len(flat) != 1 || flat[0].CallID != "cc1" || flat[0].Source != "response" {
		t.Fatalf("flat calls = %+v", flat)
	}
}

func TestRequestDetailAuditFields(t *testing.T) {
	_, rel, _, ts := newTestAdmin(t)
	ctx := context.Background()

	row := stats.Request{
		ID: "req-audit", SID: "req-audit", TS: time.Now().UTC(), Node: "n1", Provider: "p1",
		Status: 200, CacheWriteTokens: 3, ReasoningTokens: 4,
		GenParams: `{"maxTokens":9}`, ContentCounts: `{"textBlocks":2}`,
		SystemSHA256: "deadbeef", SystemTokens: 7, ToolAuditState: "ok",
		AuditEvidence: json.RawMessage(`{"coverage":"complete","usage":{"read":0}}`),
	}
	if err := rel.store.Insert(ctx, row); err != nil {
		t.Fatal(err)
	}

	client, _ := login(t, ts.URL)
	resp := doJSON(t, client, http.MethodGet, ts.URL+"/api/requests/req-audit", "", "")
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("detail = %d: %s", resp.StatusCode, b)
	}
	var detail map[string]any
	if err := json.Unmarshal(b, &detail); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	for _, key := range []string{"cacheWriteTokens", "reasoningTokens", "genParams", "contentCounts", "systemSha256", "systemTokens", "auditState", "auditEvidence"} {
		if _, ok := detail[key]; !ok {
			t.Fatalf("detail missing %q: %s", key, b)
		}
	}
	if detail["genParams"] != `{"maxTokens":9}` || detail["systemSha256"] != "deadbeef" || detail["auditState"] != "ok" {
		t.Fatalf("detail values = %v", detail)
	}

	resp = doJSON(t, client, http.MethodGet, ts.URL+"/api/requests", "", "")
	b, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list = %d: %s", resp.StatusCode, b)
	}
	if strings.Contains(string(b), "genParams") || strings.Contains(string(b), "systemSha256") || strings.Contains(string(b), "auditState") || strings.Contains(string(b), "auditEvidence") {
		t.Fatalf("list leaked audit fields: %s", b)
	}
}

func TestToolTimelineAPI(t *testing.T) {
	_, rel, _, ts := newTestAdmin(t)
	client, csrf := login(t, ts.URL)
	ctx := context.Background()
	if err := rel.store.Insert(ctx, stats.Request{ID: "r", SID: "r", ConversationID: "foo", TS: time.Now(), ToolAuditState: "ok", Status: 200}); err != nil {
		t.Fatal(err)
	}
	if err := rel.store.PutToolCalls(ctx, []stats.ToolCall{
		{Scope: "foo", ConversationID: "foo", CallID: "cid", Source: "response", RequestID: "r", ToolName: "Read", Arguments: "OnlyInPayload"},
		{Scope: "foo", ConversationID: "foo", CallID: "cid-uni", Source: "response", RequestID: "r", ToolName: "Read", Arguments: "ÜBER/Payload"},
	}); err != nil {
		t.Fatal(err)
	}
	check := func(path, body string, status int, contains string) {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		resp := doJSON(t, client, method, ts.URL+"/api/stats/"+path, body, csrf)
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != status || !strings.Contains(string(data), contains) {
			t.Fatalf("%s %d %s", path, resp.StatusCode, data)
		}
	}
	check("tool-calls?conversation=foo&view=timeline", "", 200, `"density":[2]`)
	check("tool-calls/lookup", `{"conversation":"foo","ids":["cid"]}`, 200, "OnlyInPayload")
	check("tool-calls/lookup", `{"conversation":"foo","query":"onlyinpayload"}`, 200, `["cid"]`)
	check("tool-calls/lookup", `{"conversation":"foo","query":"ÜBER/payload"}`, 200, `["cid-uni"]`)
	check("tool-calls/lookup", `{"conversation":"foo","ids":[]}`, 400, "expected")
	check("conversations/foo?turnOffset=1&turnLimit=100", "", 200, `"turnsList":[]`)
	check("conversations/foo?turnOffset=-1", "", 400, "turnOffset")
}
