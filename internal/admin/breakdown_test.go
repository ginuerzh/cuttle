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

func TestBreakdownEndpoint(t *testing.T) {
	s, rel, _, ts := newTestAdmin(t)
	s.mu.Lock()
	s.cfg.Providers = []config.Provider{{ID: "p1", Name: "Anthropic Main"}}
	s.cfg.Nodes = []config.Node{{ID: "n1", Name: "Claude Sonnet Node", Provider: "p1"}}
	s.cfg.Entrypoints = []config.Entrypoint{{ID: "e1", Name: "Claude", Match: []string{"claude-*"}}}
	s.mu.Unlock()

	// Unauthenticated request is rejected.
	resp, err := http.Get(ts.URL + "/api/stats/breakdown")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", resp.StatusCode)
	}

	client, _ := login(t, ts.URL)
	base := time.Now().Add(-2 * time.Hour).Truncate(time.Hour)
	for _, row := range []stats.Request{
		{ID: "b1", TS: base.Add(time.Minute), Node: "n1", Provider: "p1", ClientModel: "claude-sonnet", Status: 200, Stream: true, TTFTMS: 400, DurationMS: 1400, InputTokens: 500, CachedTokens: 200, OutputTokens: 100},
		{ID: "b2", TS: base.Add(2 * time.Minute), Node: "n1", Provider: "p1", ClientModel: "claude-sonnet", Status: 502, Error: "upstream err", ErrorClass: "upstream_5xx"},
	} {
		if err := rel.store.Insert(context.Background(), row); err != nil {
			t.Fatal(err)
		}
	}

	get := func(v url.Values) (int, []byte) {
		t.Helper()
		resp := doJSON(t, client, http.MethodGet, ts.URL+"/api/stats/breakdown?"+v.Encode(), "", "")
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, b
	}

	window := url.Values{
		"from":    {base.UTC().Format(time.RFC3339)},
		"to":      {base.Add(time.Hour).UTC().Format(time.RFC3339)},
		"groupBy": {"node"},
		"compare": {"1"},
	}
	code, b := get(window)
	if code != http.StatusOK {
		t.Fatalf("GET breakdown = %d: %s", code, b)
	}
	var res stats.BreakdownResult
	if err := jsonDecode(bytes.NewReader(b), &res); err != nil {
		t.Fatal(err)
	}
	if res.KPI.Requests != 2 || res.KPI.Errors != 1 {
		t.Fatalf("KPI = %+v, want 2 req / 1 err", res.KPI)
	}
	if res.Previous == nil {
		t.Fatalf("expected Previous when compare=1")
	}
	if len(res.Items) != 1 || res.Items[0].Key != "n1" || res.Items[0].Label != "Claude Sonnet Node" {
		t.Fatalf("items = %+v, want resolved label 'Claude Sonnet Node'", res.Items)
	}

	// Unknown groupBy returns 400.
	bad := url.Values{"groupBy": {"error_stage"}}
	if code, b := get(bad); code != http.StatusBadRequest {
		t.Fatalf("groupBy=error_stage = %d: %s, want 400", code, b)
	}

	// Unknown entrypoint returns 200 with empty items array.
	gone := url.Values{
		"from":       {window.Get("from")},
		"to":         {window.Get("to")},
		"entrypoint": {"e_missing"},
	}
	code, b = get(gone)
	if code != http.StatusOK {
		t.Fatalf("unknown entrypoint = %d: %s, want 200", code, b)
	}
	if !bytes.Contains(b, []byte(`"items":[]`)) {
		t.Fatalf("unknown entrypoint body = %s, want empty items array", b)
	}
}
