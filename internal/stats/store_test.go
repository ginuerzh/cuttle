package stats

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ginuerzh/cuttle/internal/agent"
	"github.com/ginuerzh/cuttle/internal/capture"
)

func newStore(t *testing.T) *Store {
	t.Helper()

	s, err := Open(filepath.Join(t.TempDir(), "stats.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestInsertQuerySummary(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)

	rows := []Request{
		{ID: "r1", SID: "s1", TS: base.Add(1 * time.Minute), Provider: "p", Model: "m1", Effort: "high", Status: 200, DurationMS: 10, InputTokens: 1, OutputTokens: 2},
		{ID: "r2", SID: "s2", TS: base.Add(2 * time.Minute), Provider: "p", Model: "m1", Effort: "low", Status: 200, DurationMS: 20, InputTokens: 3, OutputTokens: 4},
		{ID: "r3", SID: "s3", TS: base.Add(3 * time.Minute), Provider: "p", Model: "m2", Effort: "medium", Status: 500, Error: "boom", DurationMS: 30, InputTokens: 5, OutputTokens: 6},
		{ID: "r4", SID: "s4", TS: base.Add(4 * time.Minute), Provider: "q", Model: "m2", Effort: "none", Status: 200, DurationMS: 40, InputTokens: 7, OutputTokens: 8},
	}
	for _, r := range rows {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.Query(ctx, Filter{From: base, To: base.Add(time.Hour), Provider: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("query rows = %d, want 3", len(got))
	}
	if got[0].ID != "r3" {
		t.Fatalf("first row = %q, want newest first", got[0].ID)
	}

	sum, err := s.Summary(ctx, base, base.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if sum.Requests != 4 || sum.Errors != 1 {
		t.Fatalf("totals = %d/%d, want 4/1", sum.Requests, sum.Errors)
	}
	if sum.InputTokens != 16 || sum.OutputTokens != 20 {
		t.Fatalf("tokens = %d/%d, want 16/20", sum.InputTokens, sum.OutputTokens)
	}
	if sum.P50MS != 30 || sum.P95MS != 40 {
		t.Fatalf("percentiles = %d/%d, want 30/40", sum.P50MS, sum.P95MS)
	}
	if len(sum.ByProvider) != 2 || sum.ByProvider[0].Key != "p" {
		t.Fatalf("byProvider = %+v", sum.ByProvider)
	}
	if sum.ByEffort["high"] != 1 || sum.ByEffort["none"] != 1 {
		t.Fatalf("byEffort = %+v", sum.ByEffort)
	}

	one, err := s.Get(ctx, "r2")
	if err != nil || one == nil || one.SID != "s2" {
		t.Fatalf("get = %+v err=%v", one, err)
	}
}

func TestInsertQueryRetries(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)

	for _, r := range []Request{
		{ID: "r1", SID: "s1", TS: base, Retries: 2, Status: 200},
		{ID: "r2", SID: "s2", TS: base.Add(time.Minute), Status: 200},
	} {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	one, err := s.Get(ctx, "r1")
	if err != nil || one == nil {
		t.Fatalf("get = %+v err=%v", one, err)
	}
	if one.Retries != 2 {
		t.Fatalf("get retries = %d, want 2", one.Retries)
	}
	zero, err := s.Get(ctx, "r2")
	if err != nil || zero == nil {
		t.Fatalf("get = %+v err=%v", zero, err)
	}
	if zero.Retries != 0 {
		t.Fatalf("get retries = %d, want 0", zero.Retries)
	}

	list, err := s.Query(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]int, len(list))
	for _, r := range list {
		got[r.ID] = r.Retries
	}
	if len(got) != 2 || got["r1"] != 2 || got["r2"] != 0 {
		t.Fatalf("query retries = %+v, want r1=2 r2=0", got)
	}
}

func TestQueryNodeAndEntrypointFilters(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)
	window := Filter{From: base, To: base.Add(time.Hour)}

	for _, r := range []Request{
		{ID: "r1", TS: base, Provider: "p", Route: "r", Node: "n1", ClientModel: "gpt-4.5", Status: 200},
		{ID: "r2", TS: base.Add(time.Minute), Provider: "p", Route: "r", Node: "n2", ClientModel: "claude-haiku", Status: 500, Error: "boom"},
		{ID: "r3", TS: base.Add(2 * time.Minute), Provider: "q", Route: "r", Node: "n1", ClientModel: "", Status: 200},
		{ID: "r4", TS: base.Add(3 * time.Minute), Provider: "p", Route: "r", Node: "n3", ClientModel: "gpt_100%real", Status: 200},
	} {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	node := window
	node.Node = "n1"
	got, err := s.Query(ctx, node)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "r3" || got[1].ID != "r1" {
		t.Fatalf("node=n1 rows = %+v", got)
	}

	entrypoint := window
	entrypoint.ClientModelPatterns = []string{"gpt-4.5*"}
	got, err = s.Query(ctx, entrypoint)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "r1" {
		t.Fatalf("entrypoint rows = %+v", got)
	}

	catchall := window
	catchall.ClientModelPatterns = []string{"*"}
	got, err = s.Query(ctx, catchall)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("catchall rows = %d, want 4", len(got))
	}

	shadowed := window
	shadowed.ClientModelPatterns = []string{"*"}
	shadowed.ClientModelExcludes = []string{"gpt-4.5", "gpt_*"}
	got, err = s.Query(ctx, shadowed)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "r3" || got[1].ID != "r2" {
		t.Fatalf("shadowed catchall rows = %+v, want r3 and r2", got)
	}

	literal := window
	literal.ClientModelPatterns = []string{"gpt_*"}
	got, err = s.Query(ctx, literal)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "r4" {
		t.Fatalf("literal underscore rows = %+v", got)
	}

	failed := window
	failed.Node = "n2"
	failed.OnlyErrors = true
	got, err = s.Query(ctx, failed)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "r2" {
		t.Fatalf("failed rows = %+v", got)
	}
}

func TestTTFTRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)

	in := Request{
		ID: "ttft-1", SID: "ttft-1", TS: base, Provider: "p", Model: "m",
		Status: 200, DurationMS: 2000, TTFTMS: 450, OutputTokens: 80, Stream: true,
	}
	if err := s.Insert(ctx, in); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get(ctx, "ttft-1")
	if err != nil || got == nil {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if got.TTFTMS != 450 {
		t.Fatalf("ttft = %d, want 450", got.TTFTMS)
	}
}

func TestCleanupKeepsRollups(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

	if err := s.Insert(ctx, Request{ID: "old", TS: base, Provider: "p", Model: "m", Status: 200, InputTokens: 5}); err != nil {
		t.Fatal(err)
	}
	now := base.Add(48 * time.Hour)
	if err := s.Cleanup(ctx, now.Add(-24*time.Hour), now.Add(-90*24*time.Hour), now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	rows, err := s.Query(ctx, Filter{From: base.Add(-time.Hour), To: now})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("detail rows = %d, want 0 after cleanup", len(rows))
	}
	sum, err := s.Summary(ctx, base.Add(-time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Requests != 1 || sum.InputTokens != 5 {
		t.Fatalf("rollups lost: %+v", sum)
	}
}

func TestRequestsSchemaHasNoHeadersOrBody(t *testing.T) {
	s := newStore(t)
	rows, err := s.db.Query(`PRAGMA table_info(requests)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		lower := strings.ToLower(name)
		if strings.Contains(lower, "header") || strings.Contains(lower, "body") || strings.Contains(lower, "auth") {
			t.Fatalf("requests table must not store %q", name)
		}
	}
}

func TestFreshDatabaseIsVersion2(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != statsVersion {
		t.Fatalf("fresh user_version = %d, want %d", version, statsVersion)
	}

	rows, err := s.db.Query(`PRAGMA table_info(entity_labels)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	type column struct {
		typ string
		pk  int
	}
	cols := make(map[string]column)
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols[name] = column{typ: typ, pk: pk}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(cols) != 3 {
		t.Fatalf("entity_labels columns = %+v, want kind, id and name", cols)
	}
	for _, c := range []struct {
		name string
		pk   int
	}{{"kind", 1}, {"id", 2}, {"name", 0}} {
		got, ok := cols[c.name]
		if !ok {
			t.Fatalf("entity_labels has no %q column: %+v", c.name, cols)
		}
		if got.typ != "TEXT" || got.pk != c.pk {
			t.Fatalf("entity_labels.%s = %q pk %d, want TEXT pk %d", c.name, got.typ, got.pk, c.pk)
		}
	}
}

func TestTopologyPositions(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()

	empty, err := s.LoadTopologyPositions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(empty) != 0 {
		t.Fatalf("initial positions = %+v, want empty", empty)
	}

	first := map[string]Position{
		"entrypoint:fast": {X: 10, Y: 20},
		"node:deepseek":   {X: 30, Y: 40},
	}
	if err := s.SaveTopologyPositions(ctx, first); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadTopologyPositions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, first) {
		t.Fatalf("positions = %+v, want %+v", got, first)
	}

	second := map[string]Position{"route:fast": {X: -5.5, Y: 99}}
	if err := s.SaveTopologyPositions(ctx, second); err != nil {
		t.Fatal(err)
	}
	got, err = s.LoadTopologyPositions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, second) {
		t.Fatalf("replaced positions = %+v, want %+v", got, second)
	}

	if err := s.SaveTopologyPositions(ctx, nil); err != nil {
		t.Fatal(err)
	}
	got, err = s.LoadTopologyPositions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("cleared positions = %+v, want empty", got)
	}
}

func TestRequestRewriteFieldsRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	want := Request{
		ID: "rid", SID: "rid", TS: time.Now().UTC(),
		InboundProtocol: "anthropic",
		ErrorStage:      "stream_rewrite",
		ErrorDirection:  "response",
		ErrorClass:      ErrorClassUpstreamTruncated,
		SSEPhase:        "end",
		EventIndex:      7,
		URI:             "/v1/messages",
		Method:          "POST",
		ClientIP:        "203.0.113.9",
		UserAgent:       "claude-code/1.0",
		Upstream:        "172.67.69.147:443/chat/completions",
		ClientStatus:    502,
		FinishReason:    "tool_use",
		SawDone:         true,
		Truncated:       false,
	}
	if err := s.Insert(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "rid")
	if err != nil || got == nil {
		t.Fatalf("get = %+v err=%v", got, err)
	}
	if got.InboundProtocol != want.InboundProtocol || got.ErrorStage != want.ErrorStage ||
		got.ErrorDirection != want.ErrorDirection || got.ErrorClass != want.ErrorClass ||
		got.SSEPhase != want.SSEPhase || got.EventIndex != want.EventIndex ||
		got.URI != want.URI || got.Method != want.Method || got.ClientIP != want.ClientIP ||
		got.UserAgent != want.UserAgent || got.Upstream != want.Upstream ||
		got.ClientStatus != want.ClientStatus || got.FinishReason != want.FinishReason ||
		got.SawDone != want.SawDone || got.Truncated != want.Truncated {
		t.Fatalf("fields = %+v", got)
	}
}

func TestCaptureTruncatedFieldsRoundTrip(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()

	c := &capture.Capture{
		RequestOriginal: "abcd",
		TruncatedFields: []string{"requestOriginal", "sseLastOriginal"},
		CreatedAt:       time.Now().UTC(),
	}
	if err := s.PutCapture(ctx, "rid", c); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCapture(ctx, "rid")
	if err != nil || got == nil {
		t.Fatalf("capture = %+v err=%v", got, err)
	}
	if len(got.TruncatedFields) != 2 ||
		got.TruncatedFields[0] != "requestOriginal" ||
		got.TruncatedFields[1] != "sseLastOriginal" {
		t.Fatalf("truncatedFields = %+v", got.TruncatedFields)
	}

	if err := s.PutCapture(ctx, "rid2", &capture.Capture{RequestOriginal: "ok"}); err != nil {
		t.Fatal(err)
	}
	got2, err := s.GetCapture(ctx, "rid2")
	if err != nil || got2 == nil {
		t.Fatalf("capture2 = %+v err=%v", got2, err)
	}
	if len(got2.TruncatedFields) != 0 {
		t.Fatalf("truncatedFields2 = %+v, want none", got2.TruncatedFields)
	}
}

func TestCaptureRoundTripAndCleanup(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	req := Request{ID: "rid", SID: "rid", TS: time.Now().UTC()}
	if err := s.Insert(ctx, req); err != nil {
		t.Fatal(err)
	}
	c := &capture.Capture{
		RequestOriginal: "in", RequestRewritten: "out",
		ResponseOriginal: "up", ResponseRewritten: "down",
		RequestHeaders:  map[string]string{"user-agent": "cli"},
		ResponseHeaders: map[string]string{"retry-after": "30"},
		Reason:          "rule:1", SSIEvents: 2, CreatedAt: time.Now().UTC(),
	}
	if err := s.PutCapture(ctx, "rid", c); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCapture(ctx, "rid")
	if err != nil || got == nil || got.RequestRewritten != "out" || got.SSIEvents != 2 {
		t.Fatalf("capture = %+v err=%v", got, err)
	}
	if got.RequestHeaders["user-agent"] != "cli" || got.ResponseHeaders["retry-after"] != "30" {
		t.Fatalf("capture headers = %+v", got)
	}
	row, err := s.Get(ctx, "rid")
	if err != nil || row == nil || !row.HasCapture || row.Capture == nil {
		t.Fatalf("request = %+v err=%v", row, err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM requests`); err != nil {
		t.Fatal(err)
	}
	if err := s.Cleanup(ctx, time.Now().Add(time.Hour), time.Now().Add(time.Hour), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetCapture(ctx, "rid"); got != nil {
		t.Fatalf("capture survived cleanup: %+v", got)
	}
}

func TestCaptureForwardedHeadersRoundtrip(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()

	c := &capture.Capture{
		RequestOriginal: "in", RequestRewritten: "out",
		RequestHeaders:          map[string]string{"accept-encoding": "gzip", "user-agent": "cli"},
		RequestHeadersForwarded: map[string]string{"accept-encoding": "gzip", "user-agent": "cuttle"},
		ResponseHeadersOriginal: map[string]string{"set-cookie": "a=1", "x-upstream": "1"},
		ResponseHeaders:         map[string]string{"set-cookie": "a=1", "x-gateway": "1"},
		Reason:                  "mode:header",
		CreatedAt:               time.Now().UTC(),
	}
	if err := s.PutCapture(ctx, "rid", c); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCapture(ctx, "rid")
	if err != nil || got == nil {
		t.Fatalf("capture = %+v err=%v", got, err)
	}
	if !reflect.DeepEqual(got.RequestHeaders, c.RequestHeaders) ||
		!reflect.DeepEqual(got.RequestHeadersForwarded, c.RequestHeadersForwarded) ||
		!reflect.DeepEqual(got.ResponseHeadersOriginal, c.ResponseHeadersOriginal) ||
		!reflect.DeepEqual(got.ResponseHeaders, c.ResponseHeaders) {
		t.Fatalf("headers = req:%+v fwd:%+v respOrig:%+v resp:%+v, want %+v",
			got.RequestHeaders, got.RequestHeadersForwarded, got.ResponseHeadersOriginal, got.ResponseHeaders, c)
	}

	// A second PutCapture for the same request replaces (not merges) the maps.
	c.RequestHeadersForwarded = map[string]string{"user-agent": "cuttle-v2"}
	c.ResponseHeadersOriginal = map[string]string{"x-upstream": "2"}
	if err := s.PutCapture(ctx, "rid", c); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetCapture(ctx, "rid")
	if err != nil || got == nil {
		t.Fatalf("capture after replace = %+v err=%v", got, err)
	}
	if !reflect.DeepEqual(got.RequestHeadersForwarded, c.RequestHeadersForwarded) ||
		!reflect.DeepEqual(got.ResponseHeadersOriginal, c.ResponseHeadersOriginal) {
		t.Fatalf("forwarded headers after replace = fwd:%+v respOrig:%+v, want %+v",
			got.RequestHeadersForwarded, got.ResponseHeadersOriginal, c)
	}

	if capture.FieldHeaderSnapshot != "headerSnapshot" {
		t.Fatalf("FieldHeaderSnapshot = %q, want headerSnapshot", capture.FieldHeaderSnapshot)
	}
}

func TestCapturedFilterMeansBody(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	now := time.Now().UTC()

	for _, id := range []string{"header-only", "body"} {
		if err := s.Insert(ctx, Request{ID: id, SID: id, TS: now}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutCapture(ctx, "header-only", &capture.Capture{
		RequestHeaders:          map[string]string{"accept": "application/json"},
		RequestHeadersForwarded: map[string]string{"accept": "application/json"},
		Reason:                  "mode:header", CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutCapture(ctx, "body", &capture.Capture{
		RequestOriginal: "in", RequestHeaders: map[string]string{"accept": "application/json"},
		Reason: "mode:errors", CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	rows, err := s.Query(ctx, Filter{Captured: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != "body" {
		t.Fatalf("captured=1 rows = %+v, want only the body row", rows)
	}

	all, err := s.Query(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("all rows = %d, want 2", len(all))
	}
	byID := make(map[string]Request, len(all))
	for _, r := range all {
		byID[r.ID] = r
	}
	if h := byID["header-only"]; !h.HasCapture || h.HasBodyCapture {
		t.Fatalf("header-only row hasCapture=%v hasBodyCapture=%v, want true/false", h.HasCapture, h.HasBodyCapture)
	}
	if b := byID["body"]; !b.HasCapture || !b.HasBodyCapture {
		t.Fatalf("body row hasCapture=%v hasBodyCapture=%v, want true/true", b.HasCapture, b.HasBodyCapture)
	}

	// Detail (Get) carries the same answers.
	hdr, err := s.Get(ctx, "header-only")
	if err != nil || hdr == nil {
		t.Fatalf("get header-only = %+v err=%v", hdr, err)
	}
	if !hdr.HasCapture || hdr.HasBodyCapture {
		t.Fatalf("detail header-only hasCapture=%v hasBodyCapture=%v, want true/false", hdr.HasCapture, hdr.HasBodyCapture)
	}
	bod, err := s.Get(ctx, "body")
	if err != nil || bod == nil {
		t.Fatalf("get body = %+v err=%v", bod, err)
	}
	if !bod.HasCapture || !bod.HasBodyCapture {
		t.Fatalf("detail body hasCapture=%v hasBodyCapture=%v, want true/true", bod.HasCapture, bod.HasBodyCapture)
	}

	// has_body is set from any of the eight body-preview fields.
	bodyFields := []struct {
		name string
		set  func(*capture.Capture)
	}{
		{"RequestOriginal", func(c *capture.Capture) { c.RequestOriginal = "x" }},
		{"RequestRewritten", func(c *capture.Capture) { c.RequestRewritten = "x" }},
		{"ResponseOriginal", func(c *capture.Capture) { c.ResponseOriginal = "x" }},
		{"ResponseRewritten", func(c *capture.Capture) { c.ResponseRewritten = "x" }},
		{"SSEFirstOriginal", func(c *capture.Capture) { c.SSEFirstOriginal = "x" }},
		{"SSEFirstRewritten", func(c *capture.Capture) { c.SSEFirstRewritten = "x" }},
		{"SSELastOriginal", func(c *capture.Capture) { c.SSELastOriginal = "x" }},
		{"SSELastRewritten", func(c *capture.Capture) { c.SSELastRewritten = "x" }},
	}
	for i, f := range bodyFields {
		id := "field-" + f.name
		if err := s.Insert(ctx, Request{ID: id, SID: id, TS: now.Add(time.Duration(i+1) * time.Second)}); err != nil {
			t.Fatal(err)
		}
		cap := &capture.Capture{RequestHeaders: map[string]string{"accept": "x"}, CreatedAt: now}
		f.set(cap)
		if err := s.PutCapture(ctx, id, cap); err != nil {
			t.Fatal(err)
		}
		row, err := s.Get(ctx, id)
		if err != nil || row == nil {
			t.Fatalf("%s: get = %+v err=%v", f.name, row, err)
		}
		if !row.HasBodyCapture {
			t.Fatalf("%s alone did not set has_body (hasBodyCapture=false)", f.name)
		}
	}
}

func TestCaptureHasBodyFlipsOnHeaderOnlyReplace(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	now := time.Now().UTC()

	if err := s.Insert(ctx, Request{ID: "flip", SID: "flip", TS: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutCapture(ctx, "flip", &capture.Capture{
		RequestOriginal: "in", RequestHeaders: map[string]string{"accept": "application/json"},
		Reason: "mode:errors", CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	row, err := s.Get(ctx, "flip")
	if err != nil || row == nil {
		t.Fatalf("get after body capture = %+v err=%v", row, err)
	}
	if !row.HasCapture || !row.HasBodyCapture {
		t.Fatalf("after body put hasCapture=%v hasBodyCapture=%v, want true/true", row.HasCapture, row.HasBodyCapture)
	}

	// Replacing a body capture with a header-only one for the same request
	// flips has_body off (has_body = excluded.has_body in the upsert).
	if err := s.PutCapture(ctx, "flip", &capture.Capture{
		RequestHeaders: map[string]string{"accept": "application/json"},
		Reason:         "mode:header", CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	c, err := s.GetCapture(ctx, "flip")
	if err != nil || c == nil {
		t.Fatalf("get capture after header-only put = %+v err=%v", c, err)
	}
	if c.RequestOriginal != "" {
		t.Fatalf("header-only replace kept body preview: %+v", c)
	}
	row, err = s.Get(ctx, "flip")
	if err != nil || row == nil {
		t.Fatalf("get after header-only put = %+v err=%v", row, err)
	}
	if !row.HasCapture || row.HasBodyCapture {
		t.Fatalf("after header-only put hasCapture=%v hasBodyCapture=%v, want true/false", row.HasCapture, row.HasBodyCapture)
	}
	rows, err := s.Query(ctx, Filter{Captured: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("captured=1 rows = %+v, want none after flip to header-only", rows)
	}
}

func TestOldCaptureRowsReadAsNoBody(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`CREATE TABLE requests (
			request_id TEXT PRIMARY KEY, sid TEXT NOT NULL DEFAULT '', ts INTEGER NOT NULL,
			model TEXT NOT NULL DEFAULT '', provider TEXT NOT NULL DEFAULT '', node TEXT NOT NULL DEFAULT '',
			protocol TEXT NOT NULL DEFAULT '', effort TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '', duration_ms INTEGER NOT NULL DEFAULT 0,
			input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0,
			cached_tokens INTEGER NOT NULL DEFAULT 0, stream INTEGER NOT NULL DEFAULT 0,
			bytes_in INTEGER NOT NULL DEFAULT 0, bytes_out INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE request_captures (
			request_id TEXT PRIMARY KEY,
			request_original TEXT NOT NULL DEFAULT '', request_rewritten TEXT NOT NULL DEFAULT '',
			response_original TEXT NOT NULL DEFAULT '', response_rewritten TEXT NOT NULL DEFAULT '',
			sse_first_original TEXT NOT NULL DEFAULT '', sse_first_rewritten TEXT NOT NULL DEFAULT '',
			sse_last_original TEXT NOT NULL DEFAULT '', sse_last_rewritten TEXT NOT NULL DEFAULT '',
			request_sha256 TEXT NOT NULL DEFAULT '', response_sha256 TEXT NOT NULL DEFAULT '',
			request_headers TEXT NOT NULL DEFAULT '{}', response_headers TEXT NOT NULL DEFAULT '{}',
			sse_events INTEGER NOT NULL DEFAULT 0, reason TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL DEFAULT 0
		)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().UnixMilli()
	if _, err := db.Exec(`INSERT INTO requests(request_id, sid, ts, provider) VALUES('old', 'old', ?, 'p')`, now); err != nil {
		t.Fatal(err)
	}
	// The old row carries a body preview but no has_body column yet.
	if _, err := db.Exec(`INSERT INTO request_captures(request_id, request_original, request_headers, reason, created_at)
		VALUES('old', 'oldbody', '{"accept":"x"}', 'mode:errors', ?)`, now); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()

	got, err := s.GetCapture(ctx, "old")
	if err != nil || got == nil {
		t.Fatalf("old capture = %+v err=%v", got, err)
	}
	if got.RequestOriginal != "oldbody" || got.RequestHeaders["accept"] != "x" {
		t.Fatalf("old capture fields = %+v", got)
	}
	if len(got.RequestHeadersForwarded) != 0 || len(got.ResponseHeadersOriginal) != 0 {
		t.Fatalf("old capture new maps = fwd:%+v orig:%+v, want empty", got.RequestHeadersForwarded, got.ResponseHeadersOriginal)
	}

	row, err := s.Get(ctx, "old")
	if err != nil || row == nil {
		t.Fatalf("old request = %+v err=%v", row, err)
	}
	if !row.HasCapture || row.HasBodyCapture {
		t.Fatalf("old row hasCapture=%v hasBodyCapture=%v, want true/false", row.HasCapture, row.HasBodyCapture)
	}

	rows, err := s.Query(ctx, Filter{Captured: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("captured=1 rows = %+v, want none for a pre-upgrade capture row", rows)
	}
}

func TestOpenMigratesMonotonicSeq(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE requests (
		request_id TEXT PRIMARY KEY,
		sid TEXT NOT NULL DEFAULT '',
		ts INTEGER NOT NULL,
		model TEXT NOT NULL DEFAULT '',
		provider TEXT NOT NULL DEFAULT '',
		node TEXT NOT NULL DEFAULT '',
		protocol TEXT NOT NULL DEFAULT '',
		effort TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0,
		error TEXT NOT NULL DEFAULT '',
		duration_ms INTEGER NOT NULL DEFAULT 0,
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cached_tokens INTEGER NOT NULL DEFAULT 0,
		stream INTEGER NOT NULL DEFAULT 0,
		bytes_in INTEGER NOT NULL DEFAULT 0,
		bytes_out INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO requests(request_id, sid, ts, provider) VALUES('old', 'old', ?, 'p')`, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	var oldSeq int64
	if err := s.db.QueryRow(`SELECT seq FROM requests WHERE request_id = 'old'`).Scan(&oldSeq); err != nil {
		t.Fatal(err)
	}
	if oldSeq == 0 {
		t.Fatal("old row seq was not backfilled")
	}
	if err := s.Insert(context.Background(), Request{ID: "new", TS: time.Now(), Provider: "p"}); err != nil {
		t.Fatal(err)
	}
	var newSeq int64
	if err := s.db.QueryRow(`SELECT seq FROM requests WHERE request_id = 'new'`).Scan(&newSeq); err != nil {
		t.Fatal(err)
	}
	if newSeq <= oldSeq {
		t.Fatalf("new seq = %d, want greater than %d", newSeq, oldSeq)
	}

	if err := s.Insert(context.Background(), Request{
		ID: "new-ttft", TS: time.Now(), Provider: "p", TTFTMS: 123,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(context.Background(), "new-ttft")
	if err != nil || got == nil || got.TTFTMS != 123 {
		t.Fatalf("old database did not gain ttft_ms: %+v err=%v", got, err)
	}
}

func TestCleanupUsesCaptureRetain(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := s.Insert(ctx, Request{ID: "rid", SID: "rid", TS: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutCapture(ctx, "rid", &capture.Capture{
		Reason: "old", CreatedAt: now.Add(-48 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Cleanup(ctx, now.Add(-7*24*time.Hour), now.Add(-7*24*time.Hour), now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetCapture(ctx, "rid"); got != nil {
		t.Fatalf("old capture survived: %+v", got)
	}
	if row, _ := s.Get(ctx, "rid"); row == nil {
		t.Fatal("request should survive its shorter capture retention")
	}
}

func TestDeleteAllSessions(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if err := s.PutSession(ctx, "a", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSession(ctx, "b", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAllSessions(ctx); err != nil {
		t.Fatal(err)
	}
	sessions, err := s.LoadSessions(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 0 {
		t.Fatalf("sessions = %d, want 0", len(sessions))
	}
}

func TestProviderUsageFromRollups(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Hour)
	rows := []Request{
		{ID: "a1", SID: "a1", TS: base.Add(time.Minute), Provider: "a", Status: 200, InputTokens: 10, OutputTokens: 2, CachedTokens: 3},
		{ID: "a2", SID: "a2", TS: base.Add(2 * time.Minute), Provider: "a", Status: 500, Error: "boom", InputTokens: 20, OutputTokens: 4, CachedTokens: 5},
		{ID: "b1", SID: "b1", TS: base.Add(3 * time.Minute), Provider: "b", Status: 200, InputTokens: 7, OutputTokens: 1, CachedTokens: 2},
	}
	for _, r := range rows {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ProviderUsage(ctx, base, base.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("rows = %+v", got)
	}
	a := got[0]
	if a.Provider != "a" || a.Requests != 2 || a.Errors != 1 ||
		a.InputTokens != 30 || a.OutputTokens != 6 || a.CachedTokens != 8 {
		t.Fatalf("a = %+v", a)
	}
	if got[1].Provider != "b" || got[1].Requests != 1 || got[1].CachedTokens != 2 {
		t.Fatalf("b = %+v", got[1])
	}
}

func TestInsertRecordsGatewayKeyAndRollups(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 7, 10, 30, 0, 0, time.UTC)

	for _, r := range []Request{
		{ID: "a1", SID: "a1", TS: now, Provider: "p", GatewayKey: "alpha", Status: 200, InputTokens: 10, OutputTokens: 2, CachedTokens: 3},
		{ID: "a2", SID: "a2", TS: now.Add(time.Minute), Provider: "p", GatewayKey: "alpha", Status: 500, Error: "boom"},
		{ID: "c1", SID: "c1", TS: now.Add(2 * time.Minute), Provider: "p", Status: 200},
	} {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	rows, err := s.Query(ctx, Filter{GatewayKey: "alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("query rows = %d, want 2", len(rows))
	}
	for _, r := range rows {
		if r.GatewayKey != "alpha" {
			t.Fatalf("queried row = %+v, want gatewayKey alpha", r)
		}
	}

	usage, err := s.KeyUsage(ctx, now.Truncate(time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(usage) != 1 {
		t.Fatalf("key usage = %+v, want one alpha row", usage)
	}
	got := usage[0]
	if got.Key != "alpha" || got.Requests != 2 || got.Errors != 1 ||
		got.InputTokens != 10 || got.OutputTokens != 2 || got.CachedTokens != 3 {
		t.Fatalf("key usage = %+v", got)
	}
}

func TestOpenMigratesGatewayKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE requests (
		request_id TEXT PRIMARY KEY,
		sid TEXT NOT NULL DEFAULT '',
		ts INTEGER NOT NULL,
		model TEXT NOT NULL DEFAULT '',
		provider TEXT NOT NULL DEFAULT '',
		node TEXT NOT NULL DEFAULT '',
		protocol TEXT NOT NULL DEFAULT '',
		effort TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0,
		error TEXT NOT NULL DEFAULT '',
		duration_ms INTEGER NOT NULL DEFAULT 0,
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cached_tokens INTEGER NOT NULL DEFAULT 0,
		stream INTEGER NOT NULL DEFAULT 0,
		bytes_in INTEGER NOT NULL DEFAULT 0,
		bytes_out INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO requests(request_id, sid, ts, provider) VALUES('old', 'old', ?, 'p')`, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()

	found := false
	rows, err := s.db.Query(`PRAGMA table_info(requests)`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		if name == "gateway_key" {
			found = true
		}
	}
	rows.Close()
	if !found {
		t.Fatal("requests table did not gain gateway_key")
	}

	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'key_rollups'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatal("key_rollups table was not created")
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_requests_gateway_key_ts'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatal("idx_requests_gateway_key_ts index was not created")
	}

	old, err := s.Get(ctx, "old")
	if err != nil || old == nil {
		t.Fatalf("old row = %+v err=%v", old, err)
	}
	if old.GatewayKey != "" {
		t.Fatalf("old row gateway key = %q, want empty", old.GatewayKey)
	}

	if err := s.Insert(ctx, Request{
		ID: "new", TS: time.Now(), Provider: "p", GatewayKey: "alpha",
	}); err != nil {
		t.Fatalf("insert after migration: %v", err)
	}
}

func TestOpenMigratesRetries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE requests (
		request_id TEXT PRIMARY KEY,
		sid TEXT NOT NULL DEFAULT '',
		ts INTEGER NOT NULL,
		model TEXT NOT NULL DEFAULT '',
		provider TEXT NOT NULL DEFAULT '',
		node TEXT NOT NULL DEFAULT '',
		protocol TEXT NOT NULL DEFAULT '',
		effort TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0,
		error TEXT NOT NULL DEFAULT '',
		duration_ms INTEGER NOT NULL DEFAULT 0,
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cached_tokens INTEGER NOT NULL DEFAULT 0,
		stream INTEGER NOT NULL DEFAULT 0,
		bytes_in INTEGER NOT NULL DEFAULT 0,
		bytes_out INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO requests(request_id, sid, ts, provider) VALUES('old', 'old', ?, 'p')`, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()

	found := false
	rows, err := s.db.Query(`PRAGMA table_info(requests)`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		if name == "retries" {
			found = true
			if typ != "INTEGER" || dflt != "0" {
				t.Fatalf("retries column = %q default %v, want INTEGER default 0", typ, dflt)
			}
		}
	}
	rows.Close()
	if !found {
		t.Fatal("requests table did not gain retries")
	}

	old, err := s.Get(ctx, "old")
	if err != nil || old == nil {
		t.Fatalf("old row = %+v err=%v", old, err)
	}
	if old.Retries != 0 {
		t.Fatalf("old row retries = %d, want 0", old.Retries)
	}

	if err := s.Insert(ctx, Request{ID: "new", TS: time.Now(), Provider: "p", Retries: 3}); err != nil {
		t.Fatalf("insert after migration: %v", err)
	}
	got, err := s.Get(ctx, "new")
	if err != nil || got == nil {
		t.Fatalf("new row = %+v err=%v", got, err)
	}
	if got.Retries != 3 {
		t.Fatalf("new row retries = %d, want 3", got.Retries)
	}
}

func TestCleanupRemovesOldKeyRollups(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)

	if err := s.Insert(ctx, Request{
		ID: "old", SID: "old", TS: now.Add(-48 * time.Hour),
		Provider: "p", GatewayKey: "old", Status: 200,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Cleanup(ctx, now, now.Add(-24*time.Hour), now); err != nil {
		t.Fatal(err)
	}

	usage, err := s.KeyUsage(ctx, now.Add(-7*24*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if usage == nil {
		t.Fatal("key usage must be non-nil")
	}
	if len(usage) != 0 {
		t.Fatalf("old key rollups survived cleanup: %+v", usage)
	}
}

func TestProviderUsageMigratesOldRollups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE rollups (
		bucket TEXT NOT NULL,
		provider TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL DEFAULT '',
		requests INTEGER NOT NULL DEFAULT 0,
		errors INTEGER NOT NULL DEFAULT 0,
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (bucket, provider, model))`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	bucket := now.Truncate(time.Hour).Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO rollups
		(bucket, provider, model, requests, errors, input_tokens, output_tokens)
		VALUES (?, 'old', 'm', 1, 0, 10, 2)`, bucket); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.ProviderUsage(context.Background(), now.Truncate(time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Provider != "old" || got[0].CachedTokens != 0 {
		t.Fatalf("old rollup = %+v", got)
	}
}

func TestStoreSubagentColumns(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	window := Filter{From: base, To: base.Add(time.Hour)}

	for _, r := range []Request{
		{ID: "sub", TS: base.Add(1 * time.Minute), Provider: "p", Model: "m", Subagent: true, SubagentSource: agent.SourceCodex},
		{ID: "lead", TS: base.Add(2 * time.Minute), Provider: "p", Model: "m"},
	} {
		if err := s.Insert(ctx, r); err != nil {
			t.Fatal(err)
		}
	}

	all, err := s.Query(ctx, window)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Request{}
	for _, row := range all {
		byID[row.ID] = row
	}
	if got := byID["sub"]; !got.Subagent || got.SubagentSource != agent.SourceCodex {
		t.Fatalf("sub row = %+v, want subagent codex", got)
	}
	if got := byID["lead"]; got.Subagent || got.SubagentSource != "" {
		t.Fatalf("lead row = %+v, want no subagent", got)
	}

	yes, no := true, false
	subs, err := s.Query(ctx, Filter{From: base, To: base.Add(time.Hour), Subagent: &yes})
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 || subs[0].ID != "sub" {
		t.Fatalf("subagent=1 rows = %+v, want only sub", subs)
	}
	leads, err := s.Query(ctx, Filter{From: base, To: base.Add(time.Hour), Subagent: &no})
	if err != nil {
		t.Fatal(err)
	}
	if len(leads) != 1 || leads[0].ID != "lead" {
		t.Fatalf("subagent=0 rows = %+v, want only lead", leads)
	}
}

func TestStoreSubagentColumnsAddedToExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.sqlite")
	ctx := context.Background()
	base := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)

	seed, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Insert(ctx, Request{ID: "old", TS: base, Provider: "p", Model: "m"}); err != nil {
		seed.Close()
		t.Fatal(err)
	}
	// Simulate a database written before these columns existed.
	for _, col := range []string{"subagent", "subagent_source"} {
		if _, err := seed.db.Exec(`ALTER TABLE requests DROP COLUMN ` + col); err != nil {
			seed.Close()
			t.Fatalf("drop %s: %v", col, err)
		}
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	row, err := s.Get(ctx, "old")
	if err != nil || row == nil {
		t.Fatalf("get old = %+v err=%v", row, err)
	}
	if row.Subagent || row.SubagentSource != "" {
		t.Fatalf("old row = %+v, want zero subagent fields", row)
	}
}

func TestStoreConversationPersistenceAndCleanup(t *testing.T) {
	st, _ := openStoreAt(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

	// Empty turn 1 title gets filled by turn 2; turn 3 does not overwrite; subagent never writes title.
	if err := st.Insert(ctx, Request{
		ID: "r1", SID: "s1", TS: base, Provider: "p1", Model: "m1",
		ConversationID: "conv-a", AgentID: "", ConversationTitle: "",
		Status: 200,
	}); err != nil {
		t.Fatalf("Insert r1: %v", err)
	}
	if err := st.Insert(ctx, Request{
		ID: "r2", SID: "s2", TS: base.Add(time.Minute), Provider: "p1", Model: "m1",
		ConversationID: "conv-a", AgentID: "ag-1", Subagent: true, ConversationTitle: "Subagent should not write",
		Status: 200,
	}); err != nil {
		t.Fatalf("Insert r2: %v", err)
	}
	if err := st.Insert(ctx, Request{
		ID: "r3", SID: "s3", TS: base.Add(2 * time.Minute), Provider: "p1", Model: "m1",
		ConversationID: "conv-a", ConversationTitle: "Real first main title",
		Status: 200,
	}); err != nil {
		t.Fatalf("Insert r3: %v", err)
	}
	if err := st.Insert(ctx, Request{
		ID: "r4", SID: "s4", TS: base.Add(3 * time.Minute), Provider: "p1", Model: "m1",
		ConversationID: "conv-a", ConversationTitle: "Later turn must not overwrite",
		Status: 200,
	}); err != nil {
		t.Fatalf("Insert r4: %v", err)
	}
	// Second older conversation to test Cleanup.
	if err := st.Insert(ctx, Request{
		ID: "r-old", SID: "s-old", TS: base.Add(-48 * time.Hour), Provider: "p1", Model: "m1",
		ConversationID: "conv-old", ConversationTitle: "Expired conversation",
		Status: 200,
	}); err != nil {
		t.Fatalf("Insert r-old: %v", err)
	}

	got, err := st.Get(ctx, "r2")
	if err != nil || got == nil {
		t.Fatalf("Get r2: %v, %v", got, err)
	}
	if got.ConversationID != "conv-a" || got.AgentID != "ag-1" || got.ConversationTitle != "Real first main title" {
		t.Fatalf("Get r2 = (%q, %q, %q), want (conv-a, ag-1, Real first main title)", got.ConversationID, got.AgentID, got.ConversationTitle)
	}

	rows, err := st.Query(ctx, Filter{ConversationID: "conv-a"})
	if err != nil {
		t.Fatalf("Query by ConversationID: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("Query len = %d, want 4", len(rows))
	}

	// Cleanup deletes expired conv-old while preserving active conv-a.
	if err := st.Cleanup(ctx, base.Add(-24*time.Hour), base.Add(-24*time.Hour), base.Add(-24*time.Hour)); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	var remaining int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM conversations`).Scan(&remaining); err != nil {
		t.Fatalf("count conversations: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("remaining conversations = %d, want 1", remaining)
	}
}

func TestStoreMigrateClearsSyntheticConversationTitles(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "stats.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for i, title := range []string{
		"Here is the first message of the conversation: <message> old</message> Reply with only the title.",
		"Here is the first message of the conversation: <message> truncated old </mes…",
		"Here is the conversation so far: <conversation> old turns </conversation> Current title: old Reply with only a different title.",
		"<session> old session prompt </session> Write the title in the predominant language.",
		"<EXTREMELY_IMPORTANT> You have superpowers. old",
		"<EXTREMELY_IMPORTANT> You have superpowers. </EXTREMELY_IMPORTANT>\n\nReview ginuerzh/cuttle#10",
		"This session is being continued from a previous conversation that ran out of context.",
		"[Compressed conversation section] C4b4 slice is COMPLETE",
		"<command-args>接口增加授权用户字段，前端需要</command-args>",
		"Real conversation title",
	} {
		if err := s.Insert(ctx, Request{
			ID: "r" + string(rune('0'+i)), SID: "s" + string(rune('0'+i)), TS: base.Add(time.Duration(i) * time.Minute),
			Provider: "p1", Model: "m1", ConversationID: "conv-" + string(rune('a'+i)), ConversationTitle: title, Status: 200,
		}); err != nil {
			t.Fatalf("Insert %d: %v", i, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	for i, want := range []string{
		"old",
		"truncated old",
		"",
		"old session prompt",
		"",
		"Review ginuerzh/cuttle#10",
		"",
		"",
		"接口增加授权用户字段，前端需要",
		"Real conversation title",
	} {
		var got string
		if err := reopened.db.QueryRowContext(ctx, `SELECT title FROM conversations WHERE conversation_id = ?`, "conv-"+string(rune('a'+i))).Scan(&got); err != nil {
			t.Fatalf("query %d: %v", i, err)
		}
		if got != want {
			t.Fatalf("title %d = %q, want %q", i, got, want)
		}
	}
}
