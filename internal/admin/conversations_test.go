package admin

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/ginuerzh/cuttle/internal/config"
	"github.com/ginuerzh/cuttle/internal/stats"
)

func TestConversationEndpoints(t *testing.T) {
	s, rel, _, ts := newTestAdmin(t)
	s.mu.Lock()
	s.cfg.Providers = []config.Provider{{ID: "p1", Name: "Anthropic Main"}}
	s.cfg.Nodes = []config.Node{{ID: "n1", Name: "Claude Sonnet Node", Provider: "p1"}}
	s.mu.Unlock()

	// Unauthenticated requests are rejected.
	for _, path := range []string{"/api/stats/conversations", "/api/stats/conversations/conv1"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauth %s status = %d, want 401", path, resp.StatusCode)
		}
	}

	client, _ := login(t, ts.URL)
	base := time.Now().Add(-2 * time.Hour).Truncate(time.Hour)
	for _, row := range []stats.Request{
		{
			ID:                "c1-t1",
			TS:                base.Add(time.Minute),
			ConversationID:    "conv-alpha",
			ConversationTitle: "Refactor stats store queries",
			Node:              "n1",
			Provider:          "p1",
			ClientModel:       "claude-sonnet",
			Status:            200,
			InputTokens:       30_000,
			CachedTokens:      15_000,
			OutputTokens:      400,
			UserAgent:         "claude-cli/1.0",
		},
		{
			ID:             "c1-t2",
			TS:             base.Add(30 * time.Minute),
			ConversationID: "conv-alpha",
			Node:           "n1",
			Provider:       "p1",
			ClientModel:    "claude-sonnet",
			Status:         200,
			InputTokens:    12_000,
			CachedTokens:   6_000,
			OutputTokens:   300,
			UserAgent:      "claude-cli/1.0",
		},
		{
			ID:          "ungrouped-1",
			TS:          base.Add(35 * time.Minute),
			Node:        "n1",
			Provider:    "p1",
			ClientModel: "claude-sonnet",
			Status:      200,
			InputTokens: 1000,
		},
	} {
		if err := rel.store.Insert(context.Background(), row); err != nil {
			t.Fatal(err)
		}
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

	// 1. Invalid sort returns 400.
	if code, b := get("/api/stats/conversations?sort=bogus"); code != http.StatusBadRequest {
		t.Fatalf("invalid sort = %d: %s, want 400", code, b)
	}

	// 2. List conversations returns resolved node name, title, and ungroupedCount.
	q := url.Values{
		"from": {base.UTC().Format(time.RFC3339)},
		"to":   {base.Add(time.Hour).UTC().Format(time.RFC3339)},
	}
	code, b := get("/api/stats/conversations?" + q.Encode())
	if code != http.StatusOK {
		t.Fatalf("GET conversations = %d: %s", code, b)
	}
	var listRes stats.ConversationListResult
	if err := jsonDecode(bytes.NewReader(b), &listRes); err != nil {
		t.Fatal(err)
	}
	if listRes.UngroupedCount != 1 {
		t.Fatalf("ungroupedCount = %d, want 1", listRes.UngroupedCount)
	}
	if len(listRes.Conversations) != 1 {
		t.Fatalf("conversations = %d, want 1", len(listRes.Conversations))
	}
	conv := listRes.Conversations[0]
	if conv.Title != "Refactor stats store queries" || conv.LastNodeName != "Claude Sonnet Node" || conv.Compactions != 1 {
		t.Fatalf("conversation = %+v", conv)
	}

	// 3. Unknown conversation detail returns 404.
	if code, b := get("/api/stats/conversations/does-not-exist"); code != http.StatusNotFound {
		t.Fatalf("unknown conversation = %d: %s, want 404", code, b)
	}

	// 4. Full-retention detail returns all turns with InWindow annotation and resolved names.
	dq := url.Values{
		"from": {base.Add(20 * time.Minute).UTC().Format(time.RFC3339)},
		"to":   {base.Add(time.Hour).UTC().Format(time.RFC3339)},
	}
	code, b = get("/api/stats/conversations/conv-alpha?" + dq.Encode())
	if code != http.StatusOK {
		t.Fatalf("GET conversation detail = %d: %s", code, b)
	}
	var detail stats.ConversationDetail
	if err := jsonDecode(bytes.NewReader(b), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Title != "Refactor stats store queries" || detail.LastNodeName != "Claude Sonnet Node" {
		t.Fatalf("detail header = %+v", detail.ConversationSummary)
	}
	if len(detail.TurnsList) != 2 {
		t.Fatalf("turns = %d, want 2", len(detail.TurnsList))
	}
	if detail.TurnsList[0].InWindow || !detail.TurnsList[1].InWindow {
		t.Fatalf("inWindow = [%v, %v], want [false, true]", detail.TurnsList[0].InWindow, detail.TurnsList[1].InWindow)
	}
	if detail.TurnsList[0].NodeName != "Claude Sonnet Node" || detail.TurnsList[0].ProviderName != "Anthropic Main" {
		t.Fatalf("turn names = %+v", detail.TurnsList[0])
	}
	if !detail.TurnsList[1].CompactionDrop {
		t.Fatalf("expected CompactionDrop on T2")
	}

	// 5. Single request endpoint includes conversationId and conversationTitle.
	code, b = get("/api/requests/c1-t2")
	if code != http.StatusOK {
		t.Fatalf("GET /api/requests/c1-t2 = %d: %s", code, b)
	}
	if !bytes.Contains(b, []byte(`"conversationId":"conv-alpha"`)) || !bytes.Contains(b, []byte(`"conversationTitle":"Refactor stats store queries"`)) {
		t.Fatalf("single request body missing conversation fields: %s", b)
	}

	// 6. ?conversation= filters /api/requests and /api/stats/series.
	q.Set("conversation", "conv-alpha")
	code, b = get("/api/requests?" + q.Encode())
	if code != http.StatusOK {
		t.Fatalf("GET /api/requests?conversation = %d: %s", code, b)
	}
	var reqs []requestView
	if err := jsonDecode(bytes.NewReader(b), &reqs); err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 2 {
		t.Fatalf("filtered requests = %d, want 2", len(reqs))
	}

	code, b = get("/api/stats/series?" + q.Encode())
	if code != http.StatusOK {
		t.Fatalf("GET /api/stats/series?conversation = %d: %s", code, b)
	}
	var series seriesResponse
	if err := jsonDecode(bytes.NewReader(b), &series); err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, pt := range series.Points {
		total += pt.Requests
	}
	if total != 2 {
		t.Fatalf("filtered series total = %d, want 2", total)
	}
}
