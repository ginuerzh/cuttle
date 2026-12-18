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
		Calls          []stats.ToolCall `json:"calls"`
		TruncatedCalls bool             `json:"truncatedCalls"`
	}
	if err := json.Unmarshal(b, &empty); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	if empty.Calls == nil || len(empty.Calls) != 0 || empty.TruncatedCalls {
		t.Fatalf("unknown conversation payload = %s", b)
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

func TestRequestDetailAuditFields(t *testing.T) {
	_, rel, _, ts := newTestAdmin(t)
	ctx := context.Background()

	row := stats.Request{
		ID: "req-audit", SID: "req-audit", TS: time.Now().UTC(), Node: "n1", Provider: "p1",
		Status: 200, CacheWriteTokens: 3, ReasoningTokens: 4,
		GenParams: `{"maxTokens":9}`, ContentCounts: `{"textBlocks":2}`,
		SystemSHA256: "deadbeef", SystemTokens: 7, ToolAuditState: "ok",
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
	for _, key := range []string{"cacheWriteTokens", "reasoningTokens", "genParams", "contentCounts", "systemSha256", "systemTokens", "auditState"} {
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
	if strings.Contains(string(b), "genParams") || strings.Contains(string(b), "systemSha256") || strings.Contains(string(b), "auditState") {
		t.Fatalf("list leaked audit fields: %s", b)
	}
}
