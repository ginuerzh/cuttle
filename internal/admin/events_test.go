package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/ginuerzh/cuttle/internal/authfail"
	"github.com/ginuerzh/cuttle/internal/capture"
	gwconfig "github.com/ginuerzh/cuttle/internal/config"
	"github.com/ginuerzh/cuttle/internal/health"
	"github.com/ginuerzh/cuttle/internal/stats"
)

type eventSnapshot struct {
	Type             string                 `json:"type"`
	Since            string                 `json:"since"`
	To               string                 `json:"to"`
	Metrics          stats.GraphMetrics     `json:"metrics"`
	Health           []health.Route         `json:"health"`
	EntrypointHealth []health.Entrypoint    `json:"entrypointHealth"`
	AuthFailures     *authfail.Snapshot     `json:"authFailures"`
	Captures         []capture.CaptureScope `json:"captures"`
}

func newEventsAdmin(t *testing.T) (*Server, *recordingReloader, *httptest.Server) {
	t.Helper()
	s, rel, _, ts := newTestAdmin(t)
	t.Cleanup(s.Close)
	s.wsInterval = 20 * time.Millisecond
	s.wsPctInterval = 20 * time.Millisecond
	s.wsMaxAge = 2 * time.Hour
	return s, rel, ts
}

func dialEvents(t *testing.T, tsURL string, jar http.CookieJar, query, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	u := "ws" + strings.TrimPrefix(tsURL, "http") + "/api/events" + query
	h := http.Header{}
	if origin != "" {
		h.Set("Origin", origin)
	}
	conn, resp, err := (&websocket.Dialer{Jar: jar}).Dial(u, h)
	if conn != nil {
		t.Cleanup(func() { conn.Close() })
	}
	return conn, resp, err
}

func readSnapshot(t *testing.T, conn *websocket.Conn) eventSnapshot {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		var msg eventSnapshot
		if err := conn.ReadJSON(&msg); err != nil {
			t.Fatalf("read snapshot: %v", err)
		}
		switch msg.Type {
		case "snapshot":
			return msg
		case "error":
			t.Fatalf("server error: %+v", msg)
		}
	}
}

func waitForRequests(t *testing.T, conn *websocket.Conn, want int64) eventSnapshot {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	last := int64(0)
	for {
		snap := readSnapshot(t, conn)
		got := snap.Metrics.Nodes["provider:p"].Requests
		if got < last {
			t.Fatalf("requests decreased: %d -> %d", last, got)
		}
		last = got
		if got == want {
			return snap
		}
		if time.Now().After(deadline) {
			t.Fatalf("requests = %d, want %d", got, want)
		}
	}
}

func insertRequest(t *testing.T, rel *recordingReloader, id string, ts time.Time) {
	t.Helper()
	if err := rel.store.Insert(context.Background(), stats.Request{
		ID: id, TS: ts, Provider: "p", Status: 200, DurationMS: 10,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestEventsCarriesRouteHealth(t *testing.T) {
	_, rel, ts := newEventsAdmin(t)
	rel.health = []health.Route{{
		ID:          "r_0000000001",
		Name:        "r",
		MaxFails:    1,
		FailTimeout: "10s",
		Nodes:       []health.Node{{ID: "n_0000000001", Name: "n", ProviderID: "p_0000000001", FailCount: 1, Dead: true}},
	}}
	client, _ := login(t, ts.URL)
	conn, _, err := dialEvents(t, ts.URL, client.Jar, "?range=1h", "")
	if err != nil {
		t.Fatal(err)
	}
	snap := readSnapshot(t, conn)
	if len(snap.Health) != 1 || !snap.Health[0].Nodes[0].Dead {
		t.Fatalf("health = %+v", snap.Health)
	}
}

func readRawSnapshot(t *testing.T, conn *websocket.Conn, wantCaptures bool) eventSnapshot {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read snapshot: %v", err)
		}
		var probe struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			t.Fatal(err)
		}
		if probe.Type != "snapshot" {
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		_, present := fields["captures"]
		if present != wantCaptures {
			t.Fatalf("captures present = %v, want %v (raw = %s)", present, wantCaptures, raw)
		}
		var snap eventSnapshot
		if err := json.Unmarshal(raw, &snap); err != nil {
			t.Fatal(err)
		}
		return snap
	}
}

func TestSnapshotCarriesCaptures(t *testing.T) {
	s, _, ts := newEventsAdmin(t)
	client, _ := login(t, ts.URL)

	// Fresh server, no rules: captures field absent.
	conn, _, err := dialEvents(t, ts.URL, client.Jar, "?range=1h", "")
	if err != nil {
		t.Fatal(err)
	}
	if snap := readRawSnapshot(t, conn, false); len(snap.Captures) != 0 {
		t.Fatalf("captures = %+v, want empty", snap.Captures)
	}
	conn.Close()

	nodeID := "n_0000000001"
	if _, err := s.capture.AddRule("", nodeID, "", "", "panel:quick", 200, time.Minute); err != nil {
		t.Fatal(err)
	}
	// Wide rule (route+node) must not appear.
	if _, err := s.capture.AddRule("r_0000000001", nodeID, "", "", "wide", 5, time.Minute); err != nil {
		t.Fatal(err)
	}

	conn, _, err = dialEvents(t, ts.URL, client.Jar, "?range=1h", "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	snap := readRawSnapshot(t, conn, true)
	if len(snap.Captures) != 1 {
		t.Fatalf("captures = %+v, want one node row", snap.Captures)
	}
	got := snap.Captures[0]
	if got.Node != nodeID || got.Route != "" || got.Provider != "" || got.Used != 0 || got.Limit != 200 {
		t.Fatalf("capture scope = %+v, want {node:%s used:0 limit:200}", got, nodeID)
	}
}

func TestSnapshotCarriesEntrypointHealth(t *testing.T) {
	_, rel, ts := newEventsAdmin(t)
	rel.entrypoints = []health.Entrypoint{{
		ID:     "e_0000000001",
		Name:   "fast",
		Active: health.ActiveBinding{RouteID: "r_0000000001"},
		Bindings: []health.Binding{
			{Index: 0, RouteID: "r_0000000001", RouteName: "primary", Eligible: true},
			{Index: 1, RouteID: "r_0000000002", RouteName: "backup", Eligible: false},
		},
	}}
	client, _ := login(t, ts.URL)
	conn, _, err := dialEvents(t, ts.URL, client.Jar, "?range=1h", "")
	if err != nil {
		t.Fatal(err)
	}
	snap := readSnapshot(t, conn)
	if len(snap.EntrypointHealth) != 1 {
		t.Fatalf("entrypoint health = %+v, want 1", snap.EntrypointHealth)
	}
	ep := snap.EntrypointHealth[0]
	if ep.ID != "e_0000000001" || ep.Name != "fast" || ep.Active.RouteID != "r_0000000001" {
		t.Fatalf("entrypoint health = %+v", ep)
	}
	if len(ep.Bindings) != 2 || !ep.Bindings[0].Eligible || ep.Bindings[1].Eligible {
		t.Fatalf("bindings = %+v", ep.Bindings)
	}
}

type authFailuresReloader struct {
	tracker *authfail.Tracker
}

func (r authFailuresReloader) Reload(*gwconfig.Config) error { return nil }

func (r authFailuresReloader) AuthFailures() *authfail.Tracker { return r.tracker }

func TestNewWiresAuthFailuresFromReloader(t *testing.T) {
	tracker := authfail.New(1)
	server := New("", &gwconfig.Config{}, authFailuresReloader{tracker: tracker}, nil)
	if server.authFailures != tracker {
		t.Fatal("admin server did not pick up the data-plane auth failure tracker")
	}
}

func TestEventsCarriesAuthFailures(t *testing.T) {
	s, _, ts := newEventsAdmin(t)
	tr := authfail.New(5)
	tr.Add(authfail.Failure{
		TS:        time.Now(),
		Reason:    "invalid",
		Method:    http.MethodPost,
		Path:      "/v1/messages",
		ClientIP:  "192.0.2.7",
		UserAgent: "claude-code",
	})
	s.SetAuthFailures(tr)

	client, _ := login(t, ts.URL)
	conn, _, err := dialEvents(t, ts.URL, client.Jar, "?range=1h", "")
	if err != nil {
		t.Fatal(err)
	}
	snap := readSnapshot(t, conn)
	if snap.AuthFailures == nil || len(snap.AuthFailures.Recent) != 1 {
		t.Fatalf("auth failures = %+v", snap.AuthFailures)
	}
	got := snap.AuthFailures.Recent[0]
	if got.Reason != "invalid" || got.ClientIP != "192.0.2.7" || got.Path != "/v1/messages" {
		t.Fatalf("auth failure = %+v", got)
	}
}

func TestEventsClearAuthFailures(t *testing.T) {
	s, _, ts := newEventsAdmin(t)
	tracker := authfail.New(5)
	tracker.Add(authfail.Failure{TS: time.Now(), Reason: "invalid", ClientIP: "192.0.2.7"})
	s.SetAuthFailures(tracker)

	client, csrf := login(t, ts.URL)
	resp := doJSON(t, client, http.MethodDelete, ts.URL+"/api/auth-failures", "", csrf)
	if resp.StatusCode != http.StatusNoContent {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("clear status = %d body = %s, want 204", resp.StatusCode, b)
	}

	conn, _, err := dialEvents(t, ts.URL, client.Jar, "?range=1h", "")
	if err != nil {
		t.Fatal(err)
	}
	snap := readSnapshot(t, conn)
	if snap.AuthFailures == nil || len(snap.AuthFailures.Recent) != 0 {
		t.Fatalf("auth failures after clear = %+v", snap.AuthFailures)
	}
}

func TestEventsRequiresAuth(t *testing.T) {
	_, _, ts := newEventsAdmin(t)
	conn, resp, err := dialEvents(t, ts.URL, nil, "?range=1h", "")
	if conn != nil {
		t.Fatalf("unexpected connection")
	}
	if err != websocket.ErrBadHandshake {
		t.Fatalf("err = %v, want ErrBadHandshake", err)
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %v, want 401", resp)
	}
}

func TestEventsRejectsCrossOrigin(t *testing.T) {
	_, _, ts := newEventsAdmin(t)
	client, _ := login(t, ts.URL)

	conn, resp, err := dialEvents(t, ts.URL, client.Jar, "?range=1h", "http://evil.example")
	if conn != nil {
		t.Fatalf("unexpected connection")
	}
	if err != websocket.ErrBadHandshake {
		t.Fatalf("err = %v, want ErrBadHandshake", err)
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %v, want 403", resp)
	}

	conn, _, err = dialEvents(t, ts.URL, client.Jar, "?range=1h", ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	readSnapshot(t, conn)
}

func TestEventsSnapshotIsMonotonicAndCatchesLateRows(t *testing.T) {
	_, rel, ts := newEventsAdmin(t)
	client, _ := login(t, ts.URL)
	conn, _, err := dialEvents(t, ts.URL, client.Jar, "?range=1h", ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	first := readSnapshot(t, conn)
	if got := first.Metrics.Nodes["provider:p"].Requests; got != 0 {
		t.Fatalf("initial requests = %d, want 0", got)
	}

	insertRequest(t, rel, "first", time.Now())
	waitForRequests(t, conn, 1)

	// The row started before the previous tick but is inserted late.
	insertRequest(t, rel, "late", time.Now().Add(-time.Minute))
	waitForRequests(t, conn, 2)
}

func TestEventsResetReconnectsAtZero(t *testing.T) {
	_, rel, ts := newEventsAdmin(t)
	client, _ := login(t, ts.URL)
	conn, _, err := dialEvents(t, ts.URL, client.Jar, "?range=1h", ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	insertRequest(t, rel, "before-reset", time.Now())
	waitForRequests(t, conn, 1)
	conn.Close()

	conn, _, err = dialEvents(t, ts.URL, client.Jar, "?reset=1", ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	snap := readSnapshot(t, conn)
	if got := snap.Metrics.Nodes["provider:p"].Requests; got != 0 {
		t.Fatalf("reset requests = %d, want 0", got)
	}
	since, err := time.Parse(time.RFC3339, snap.Since)
	if err != nil {
		t.Fatal(err)
	}
	if delta := time.Since(since); delta < -5*time.Second || delta > 10*time.Second {
		t.Fatalf("reset since = %v, delta = %v", since, delta)
	}

	insertRequest(t, rel, "after-reset", time.Now())
	waitForRequests(t, conn, 1)
}

// TestEventsTailsAttempts pins the live attempt tail: a retried request
// recorded after the snapshot must carry its discarded attempt, its final
// failure status and the attempt edge into the next snapshot.
func TestEventsTailsAttempts(t *testing.T) {
	s, rel, ts := newEventsAdmin(t)
	s.mu.Lock()
	s.cfg.Routes = []gwconfig.Route{{ID: "r_0000000001", Name: "route", Nodes: []string{"n_0000000001"}}}
	s.cfg.Nodes = []gwconfig.Node{{ID: "n_0000000001", Name: "node", Provider: "p_0000000001"}}
	s.mu.Unlock()

	client, _ := login(t, ts.URL)
	conn, _, err := dialEvents(t, ts.URL, client.Jar, "?range=1h", ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	first := readSnapshot(t, conn)
	if got := first.Metrics.Nodes["node:n_0000000001"].Attempts; got != 0 {
		t.Fatalf("initial attempts = %d, want 0", got)
	}

	if err := rel.store.Insert(context.Background(), stats.Request{
		ID: "retried", TS: time.Now(), Route: "r_0000000001", Node: "n_0000000001",
		Provider: "p_0000000001", Status: 502,
		Attempts: []stats.Attempt{{
			RequestID: "retried", Attempt: 0, Route: "r_0000000001",
			Node: "n_0000000001", Provider: "p_0000000001", Status: 429,
		}},
	}); err != nil {
		t.Fatal(err)
	}

	snap := waitForNodeAttempts(t, conn, "node:n_0000000001", 1)
	node := snap.Metrics.Nodes["node:n_0000000001"]
	if node.AttemptStatus["429"] != 1 || node.RetriedRequests != 1 || node.FailureStatus["502"] != 1 {
		t.Fatalf("node = %+v", node)
	}
	if got := snap.Metrics.Edges["route:r_0000000001|node:n_0000000001"]; got.Attempts != 1 || got.RetriedRequests != 1 {
		t.Fatalf("edge = %+v", got)
	}
}

func waitForNodeAttempts(t *testing.T, conn *websocket.Conn, node string, want int64) eventSnapshot {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	last := int64(0)
	for {
		snap := readSnapshot(t, conn)
		got := snap.Metrics.Nodes[node].Attempts
		if got < last {
			t.Fatalf("attempts decreased: %d -> %d", last, got)
		}
		last = got
		if got == want {
			return snap
		}
		if time.Now().After(deadline) {
			t.Fatalf("attempts on %s = %d, want %d", node, got, want)
		}
	}
}

func TestEventsClosesOnLogout(t *testing.T) {
	_, _, ts := newEventsAdmin(t)
	client, csrf := login(t, ts.URL)
	conn, _, err := dialEvents(t, ts.URL, client.Jar, "?range=1h", ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	readSnapshot(t, conn)

	resp := doJSON(t, client, http.MethodPost, ts.URL+"/api/logout", "", csrf)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", resp.StatusCode)
	}
	expectClosed(t, conn)
}

func TestEventsClosesOnSessionExpiry(t *testing.T) {
	s, _, ts := newEventsAdmin(t)
	client, _ := login(t, ts.URL)
	conn, _, err := dialEvents(t, ts.URL, client.Jar, "?range=1h", ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	readSnapshot(t, conn)

	s.mu.Lock()
	s.sessions = make(map[string]time.Time)
	s.mu.Unlock()
	expectClosed(t, conn)
}

func TestEventsClosesOnServerClose(t *testing.T) {
	s, _, ts := newEventsAdmin(t)
	client, _ := login(t, ts.URL)
	conn, _, err := dialEvents(t, ts.URL, client.Jar, "?range=1h", ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	readSnapshot(t, conn)

	s.Close()
	expectClosed(t, conn)
}

func TestEventsClosesWhenSessionExceedsMaxAge(t *testing.T) {
	s, _, ts := newEventsAdmin(t)
	s.wsMaxAge = 50 * time.Millisecond
	client, _ := login(t, ts.URL)
	conn, _, err := dialEvents(t, ts.URL, client.Jar, "?range=1h", ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	readSnapshot(t, conn)
	expectClosed(t, conn)
}

func expectClosed(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}

func TestParseSubscription(t *testing.T) {
	now := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name  string
		query url.Values
		want  time.Time
		ok    bool
	}{
		{"range", url.Values{"range": {"1h"}}, now.Add(-time.Hour), true},
		{"reset", url.Values{"reset": {"1"}}, now, true},
		{"since", url.Values{"since": {now.Add(-2 * time.Hour).Format(time.RFC3339)}}, now.Add(-2 * time.Hour), true},
		{"future since clamps", url.Values{"since": {now.Add(time.Hour).Format(time.RFC3339)}}, now, true},
		{"old since clamps", url.Values{"since": {now.Add(-8 * 24 * time.Hour).Format(time.RFC3339)}}, now.Add(-7 * 24 * time.Hour), true},
		{"range wins default", url.Values{}, now.Add(-time.Hour), true},
		{"invalid range", url.Values{"range": {"nope"}}, time.Time{}, false},
		{"range too short", url.Values{"range": {"30s"}}, time.Time{}, false},
		{"range too long", url.Values{"range": {"25h"}}, time.Time{}, false},
		{"invalid since", url.Values{"since": {"bad"}}, time.Time{}, false},
		{"since wins over range", url.Values{"range": {"1h"}, "since": {now.Add(-2 * time.Hour).Format(time.RFC3339)}}, now.Add(-2 * time.Hour), true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseSubscription(tc.query, now)
			if tc.ok {
				if err != nil {
					t.Fatal(err)
				}
				if !got.Equal(tc.want) {
					t.Fatalf("since = %v, want %v", got, tc.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("since = %v, want error", got)
			}
		})
	}
}

func TestSameOrigin(t *testing.T) {
	cases := []struct {
		name   string
		origin string
		want   bool
	}{
		{"empty", "", true},
		{"match", "http://example.com", true},
		{"mismatch", "http://evil.example", false},
		{"port mismatch", "http://example.com:8080", false},
		{"invalid", "://bad", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "http://example.com/api/events", nil)
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if got := sameOrigin(r); got != tc.want {
				t.Fatalf("sameOrigin = %v, want %v", got, tc.want)
			}
		})
	}
}
