package capture

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func testManager(p Policy) *Manager {
	m := NewManager(p)
	m.now = func() time.Time { return time.Unix(1000, 0) }
	return m
}

func TestPolicyModes(t *testing.T) {
	off := testManager(Policy{Mode: "off", MaxBytes: 64})
	if _, ok := off.Start("s1", "r", "", "", "m"); ok {
		t.Fatal("off mode captured")
	}

	errs := testManager(Policy{Mode: "errors", MaxBytes: 64})
	reason, ok := errs.Start("s1", "r", "", "", "m")
	if !ok || reason != "mode:errors" {
		t.Fatalf("errors mode = %q/%v", reason, ok)
	}
	cap, ok := errs.Finish("s1")
	if !ok || !cap.OnError {
		t.Fatalf("errors capture = %+v/%v", cap, ok)
	}

	all := testManager(Policy{Mode: "sample", SampleRate: 1, MaxBytes: 64})
	if _, ok := all.Start("s1", "r", "", "", "m"); !ok {
		t.Fatal("sampleRate 1 did not capture")
	}
	none := testManager(Policy{Mode: "sample", SampleRate: 0, MaxBytes: 64})
	if _, ok := none.Start("s1", "r", "", "", "m"); ok {
		t.Fatal("sampleRate 0 captured")
	}
}

func TestRuleMatchGlobLimitTTL(t *testing.T) {
	m := testManager(Policy{Mode: "off", MaxBytes: 64})
	rule, err := m.AddRule("fast", "", "", "claude-*", "investigate", 1, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if reason, ok := m.Start("s1", "fast", "", "", "CLAUDE-sonnet-4-5"); !ok || reason != "rule:"+rule.ID {
		t.Fatalf("glob match = %q/%v", reason, ok)
	}
	if _, ok := m.Start("s2", "fast", "", "", "gpt-4.5"); ok {
		t.Fatal("non-matching client model captured")
	}
	if _, ok := m.Start("s3", "slow", "", "", "claude-sonnet-4-5"); ok {
		t.Fatal("non-matching route captured")
	}
	if _, ok := m.Start("s4", "fast", "", "", "claude-opus"); ok {
		t.Fatal("limit was not enforced")
	}

	m.now = func() time.Time { return time.Unix(1000+3601, 0) }
	if _, ok := m.Start("s5", "fast", "", "", "claude-sonnet-4-5"); ok {
		t.Fatal("expired rule captured")
	}
}

func TestOldestRuleWins(t *testing.T) {
	m := testManager(Policy{Mode: "off", MaxBytes: 64})
	first, err := m.AddRule("", "", "", "", "first", 10, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.AddRule("fast", "", "", "claude-*", "second", 10, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	reason, ok := m.Start("s1", "fast", "", "", "claude-sonnet-4-5")
	if !ok || reason != "rule:"+first.ID {
		t.Fatalf("winner = %q/%v, want oldest %s", reason, ok, first.ID)
	}
	rules := m.Rules()
	if len(rules) != 2 || rules[0].Used != 1 || rules[1].Used != 0 {
		t.Fatalf("rules = %+v", rules)
	}
	_ = second
}

func TestSSEFirstLastCount(t *testing.T) {
	m := testManager(Policy{Mode: "errors", MaxBytes: 64})
	if _, ok := m.Start("s1", "r", "", "", "m"); !ok {
		t.Fatal("not captured")
	}
	m.Offer("s1", "response", []byte("o1"), []byte("r1"), "start", 0, 0)
	m.Offer("s1", "response", []byte("o2"), []byte("r2"), "event", 1, 0)
	m.Offer("s1", "response", []byte("o3"), []byte("r3"), "event", 2, 0)
	cap, ok := m.Finish("s1")
	if !ok {
		t.Fatal("finish failed")
	}
	if cap.SSIEvents != 3 {
		t.Fatalf("SSIEvents = %d", cap.SSIEvents)
	}
	if cap.SSEFirstOriginal != "o1" || cap.SSEFirstRewritten != "r1" {
		t.Fatalf("first = %+v", cap)
	}
	if cap.SSELastOriginal != "o3" || cap.SSELastRewritten != "r3" {
		t.Fatalf("last = %+v", cap)
	}
}

func TestPreviewsTruncated(t *testing.T) {
	m := testManager(Policy{Mode: "errors", MaxBytes: 4})
	if _, ok := m.Start("s1", "r", "", "", "m"); !ok {
		t.Fatal("not captured")
	}
	m.Offer("s1", "request", []byte("abcdef"), []byte("ghijkl"), "", 0, 0)
	cap, _ := m.Finish("s1")
	if cap.RequestOriginal != "abcd" || cap.RequestRewritten != "ghij" {
		t.Fatalf("previews = %+v", cap)
	}
	want := sha256.Sum256([]byte("ghijkl"))
	if cap.RequestSHA256 != hex.EncodeToString(want[:]) {
		t.Fatalf("hash = %q", cap.RequestSHA256)
	}
	if len(cap.TruncatedFields) != 2 ||
		cap.TruncatedFields[0] != FieldRequestOriginal ||
		cap.TruncatedFields[1] != FieldRequestRewritten {
		t.Fatalf("truncatedFields = %+v", cap.TruncatedFields)
	}
}

func TestExactLimitNotTruncated(t *testing.T) {
	m := testManager(Policy{Mode: "errors", MaxBytes: 6})
	if _, ok := m.Start("s1", "r", "", "", "m"); !ok {
		t.Fatal("not captured")
	}
	m.Offer("s1", "request", []byte("abcdef"), []byte("ghijkl"), "", 0, 0)
	cap, _ := m.Finish("s1")
	if len(cap.TruncatedFields) != 0 {
		t.Fatalf("truncatedFields = %+v, want none", cap.TruncatedFields)
	}
}

func TestSecondChunkMarksTruncated(t *testing.T) {
	m := testManager(Policy{Mode: "errors", MaxBytes: 8})
	if _, ok := m.Start("s1", "r", "", "", "m"); !ok {
		t.Fatal("not captured")
	}
	m.Offer("s1", "request", []byte("abcd"), []byte("efgh"), "", 0, 0)
	m.Offer("s1", "request", []byte("efghij"), []byte("klmnop"), "", 0, 0)
	cap, _ := m.Finish("s1")
	if cap.RequestOriginal != "abcdefgh" {
		t.Fatalf("requestOriginal = %q", cap.RequestOriginal)
	}
	if len(cap.TruncatedFields) != 2 ||
		cap.TruncatedFields[0] != FieldRequestOriginal ||
		cap.TruncatedFields[1] != FieldRequestRewritten {
		t.Fatalf("truncatedFields = %+v", cap.TruncatedFields)
	}
}

func TestNewAttemptReplacesPreviousCapture(t *testing.T) {
	m := testManager(Policy{Mode: "errors", MaxBytes: 64})
	if _, ok := m.Start("s1", "r", "", "", "m"); !ok {
		t.Fatal("not captured")
	}
	m.Offer("s1", "request", []byte("a"), []byte("ra"), "", 0, 0)
	m.Offer("s1", "response", []byte("o"), []byte("ro"), "", 0, 0)
	m.Offer("s1", "request", []byte("a"), []byte("rb"), "", 0, 1)
	// Attempt 0 charged 6 bytes (request a/ra, response o/ro); attempt 1 replaces
	// them and charges 3 (request a/rb). The reset has to happen before this
	// offer is accounted, otherwise the counter would be wrong here.
	if m.totalBytes != 3 {
		t.Fatalf("totalBytes = %d, want 3 after the attempt-1 offer", m.totalBytes)
	}
	cap, ok := m.Finish("s1")
	if !ok {
		t.Fatal("finish failed")
	}
	if cap.RequestRewritten != "rb" {
		t.Fatalf("requestRewritten = %q, want rb", cap.RequestRewritten)
	}
	if cap.ResponseRewritten != "" {
		t.Fatalf("responseRewritten = %q, want empty", cap.ResponseRewritten)
	}
	want := sha256.Sum256([]byte("rb"))
	if cap.RequestSHA256 != hex.EncodeToString(want[:]) {
		t.Fatalf("requestSha256 = %q", cap.RequestSHA256)
	}
	if m.totalBytes != 0 {
		t.Fatalf("totalBytes = %d, want 0 after finish", m.totalBytes)
	}
}

func TestFailedRewriteKeepsOriginal(t *testing.T) {
	m := testManager(Policy{Mode: "errors", MaxBytes: 64})
	if _, ok := m.Start("s1", "r", "", "", "m"); !ok {
		t.Fatal("not captured")
	}
	m.Offer("s1", "response", []byte("original"), nil, "", 0, 0)
	cap, _ := m.Finish("s1")
	if cap.ResponseOriginal != "original" || cap.ResponseRewritten != "" {
		t.Fatalf("capture = %+v", cap)
	}
}

func TestFinishRemovesSession(t *testing.T) {
	m := testManager(Policy{Mode: "errors", MaxBytes: 64})
	if _, ok := m.Start("s1", "r", "", "", "m"); !ok {
		t.Fatal("not captured")
	}
	if _, ok := m.Finish("s1"); !ok {
		t.Fatal("first finish failed")
	}
	if _, ok := m.Finish("s1"); ok {
		t.Fatal("second finish returned a capture")
	}
}

func TestSSELastIgnoresSyntheticEnd(t *testing.T) {
	m := testManager(Policy{Mode: "errors", MaxBytes: 64})
	if _, ok := m.Start("s1", "r", "", "", "m"); !ok {
		t.Fatal("not captured")
	}
	m.Offer("s1", "response", []byte("o1"), []byte("r1"), "start", 0, 0)
	m.Offer("s1", "response", []byte("o2"), []byte("r2"), "event", 1, 0)
	m.Offer("s1", "response", nil, []byte("message_stop"), "end", 2, 0)
	cap, _ := m.Finish("s1")
	if cap.SSELastOriginal != "o2" || cap.SSELastRewritten != "r2" {
		t.Fatalf("last = %q/%q", cap.SSELastOriginal, cap.SSELastRewritten)
	}
	if cap.SSIEvents != 2 {
		t.Fatalf("events = %d", cap.SSIEvents)
	}
}

func TestHeadersEnabledFollowsMode(t *testing.T) {
	cases := []struct {
		mode string
		want bool
	}{
		{mode: "off", want: false},
		{mode: "", want: false},
		{mode: "header", want: true},
		{mode: "errors", want: true},
		{mode: "sample", want: true},
		{mode: "HEADER", want: true},
		{mode: " Errors ", want: true},
		{mode: " SAMPLE ", want: true},
		{mode: " Off ", want: false},
	}
	for _, tc := range cases {
		m := testManager(Policy{Mode: tc.mode, MaxBytes: 64})
		if got := m.HeadersEnabled(); got != tc.want {
			t.Errorf("HeadersEnabled(mode=%q) = %v, want %v", tc.mode, got, tc.want)
		}
	}
}

func TestModeReturnsNormalizedMode(t *testing.T) {
	cases := []struct {
		mode string
		want string
	}{
		{mode: "off", want: "off"},
		{mode: "", want: ""},
		{mode: "HEADER", want: "header"},
		{mode: " Errors ", want: "errors"},
		{mode: " SAMPLE ", want: "sample"},
	}
	for _, tc := range cases {
		m := testManager(Policy{Mode: tc.mode, MaxBytes: 64})
		if got := m.Mode(); got != tc.want {
			t.Errorf("Mode(mode=%q) = %q, want %q", tc.mode, got, tc.want)
		}
	}

	// Mode follows SetPolicy, like the rest of the policy reads.
	m := testManager(Policy{Mode: "off", MaxBytes: 64})
	m.SetPolicy(Policy{Mode: " Header ", MaxBytes: 64})
	if got := m.Mode(); got != "header" {
		t.Fatalf("Mode() after SetPolicy = %q, want header", got)
	}
}

func TestHeaderNamesReturnsCopy(t *testing.T) {
	m := testManager(Policy{Mode: "header", MaxBytes: 64})
	names := []string{"x-a"}
	m.SetPolicy(Policy{Mode: "header", MaxBytes: 64, HeaderNames: names})
	// Mutating the caller's slice after SetPolicy must not widen or change the set.
	names[0] = "x-mutated"
	got := m.HeaderNames()
	if len(got) != 1 || got[0] != "x-a" {
		t.Fatalf("HeaderNames() = %v, want [x-a]", got)
	}
	got[0] = "x-b"
	again := m.HeaderNames()
	if len(again) != 1 || again[0] != "x-a" {
		t.Fatalf("HeaderNames() after mutating the returned slice = %v, want [x-a]", again)
	}

	unnarrowed := testManager(Policy{Mode: "header", MaxBytes: 64})
	if got := unnarrowed.HeaderNames(); got != nil {
		t.Fatalf("HeaderNames() with no narrowing = %v, want nil", got)
	}
}

func TestStartSetsOrigin(t *testing.T) {
	errs := testManager(Policy{Mode: "errors", MaxBytes: 64})
	if _, ok := errs.Start("s1", "r", "", "", "m"); !ok {
		t.Fatal("not captured")
	}
	if cap, _ := errs.Finish("s1"); cap.Origin != "errors" {
		t.Fatalf("errors origin = %q", cap.Origin)
	}

	sample := testManager(Policy{Mode: "sample", SampleRate: 1, MaxBytes: 64})
	if _, ok := sample.Start("s2", "r", "", "", "m"); !ok {
		t.Fatal("sample not captured")
	}
	if cap, _ := sample.Finish("s2"); cap.Origin != "sample" {
		t.Fatalf("sample origin = %q", cap.Origin)
	}

	m := testManager(Policy{Mode: "off", MaxBytes: 64})
	if _, err := m.AddRule("r", "", "", "", "why", 10, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Start("s3", "r", "", "", "m"); !ok {
		t.Fatal("rule not captured")
	}
	if cap, _ := m.Finish("s3"); cap.Origin != "rule" {
		t.Fatalf("rule origin = %q", cap.Origin)
	}
}

func TestOfferSSESetsFirstLastRetention(t *testing.T) {
	m := testManager(Policy{Mode: "errors", MaxBytes: 64})
	if _, ok := m.Start("s1", "r", "", "", "m"); !ok {
		t.Fatal("not captured")
	}
	m.Offer("s1", "response", []byte("data: x"), []byte("data: x"), "start", 0, 0)
	cap, _ := m.Finish("s1")
	if cap.SSERetention != "first_last" {
		t.Fatalf("sse retention = %q, want first_last", cap.SSERetention)
	}
}

func TestAttemptResetPreservesOriginResetsRetention(t *testing.T) {
	m := testManager(Policy{Mode: "errors", MaxBytes: 64})
	if _, ok := m.Start("s1", "r", "", "", "m"); !ok {
		t.Fatal("not captured")
	}
	m.Offer("s1", "request", []byte("a"), []byte("ra"), "", 0, 0)
	m.Offer("s1", "response", []byte("data: x"), []byte("data: x"), "start", 0, 0)
	m.Offer("s1", "request", []byte("a"), []byte("rb"), "", 0, 1)
	cap, _ := m.Finish("s1")
	if cap.Origin != "errors" {
		t.Fatalf("origin after reset = %q, want errors", cap.Origin)
	}
	if cap.SSERetention != "" {
		t.Fatalf("retention after reset = %q, want empty", cap.SSERetention)
	}
}

func TestRuleReasonInCapture(t *testing.T) {
	m := testManager(Policy{Mode: "off", MaxBytes: 64})
	if _, err := m.AddRule("fast", "", "", "claude-*", "investigate", 10, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Start("s1", "fast", "", "", "claude-sonnet"); !ok {
		t.Fatal("not captured")
	}
	cap, _ := m.Finish("s1")
	if cap.Reason != "investigate" {
		t.Fatalf("reason = %q", cap.Reason)
	}
}

func TestPolicySnapshotReturnsConsistentCopy(t *testing.T) {
	m := testManager(Policy{Mode: " Header ", MaxBytes: 64, HeaderNames: []string{"accept"}})
	snap := m.PolicySnapshot()
	if snap.Mode != "header" || !snap.HeadersEnabled {
		t.Fatalf("PolicySnapshot() = %+v, want mode=header headersEnabled=true", snap)
	}
	if len(snap.HeaderNames) != 1 || snap.HeaderNames[0] != "accept" {
		t.Fatalf("PolicySnapshot().HeaderNames = %v, want [accept]", snap.HeaderNames)
	}
	snap.HeaderNames[0] = "mutated"
	if again := m.PolicySnapshot(); again.HeaderNames[0] != "accept" {
		t.Fatalf("PolicySnapshot() aliased internal slice: %v", again.HeaderNames)
	}
}

func TestRuleNodeProviderMatching(t *testing.T) {
	m := NewManager(Policy{})
	rule, err := m.AddRule("", "n1", "", "", "panel:quick", 200, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if rule.Node != "n1" || rule.Provider != "" {
		t.Fatalf("rule = %+v", rule)
	}
	if _, ok := m.Start("s1", "r1", "n1", "p1", "m"); !ok {
		t.Fatal("node-scoped rule should match its node")
	}
	if _, ok := m.Start("s2", "r1", "n2", "p1", "m"); ok {
		t.Fatal("node-scoped rule must not match a sibling node")
	}
}

func TestRuleDimensionsAreAND(t *testing.T) {
	m := NewManager(Policy{})
	if _, err := m.AddRule("r1", "n1", "p1", "", "both", 5, time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Start("s1", "r1", "n1", "p1", "m"); !ok {
		t.Fatal("all dimensions equal should match")
	}
	if _, ok := m.Start("s2", "r1", "n1", "p2", "m"); ok {
		t.Fatal("provider mismatch must not match")
	}
	if _, ok := m.Start("s3", "r2", "n1", "p1", "m"); ok {
		t.Fatal("route mismatch must not match")
	}
}

func TestScopesSkipClientModelRules(t *testing.T) {
	m := testManager(Policy{Mode: "off", MaxBytes: 64})
	if _, err := m.AddRule("r1", "", "", "claude-*", "modal", 200, time.Minute); err != nil {
		t.Fatal(err)
	}
	if got := m.Scopes(); len(got) != 0 {
		t.Fatalf("route+model rule scopes = %+v, want none", got)
	}
	if _, err := m.AddRule("r1", "", "", "", "panel:quick", 200, time.Minute); err != nil {
		t.Fatal(err)
	}
	got := m.Scopes()
	if len(got) != 1 || got[0].Route != "r1" || got[0].Node != "" || got[0].Provider != "" || got[0].Used != 0 || got[0].Limit != 200 {
		t.Fatalf("route-only rule scopes = %+v, want one route row", got)
	}
}

func TestRuleNodeProviderJSON(t *testing.T) {
	m := NewManager(Policy{})
	rule, err := m.AddRule("", "n1", "p1", "", "both", 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(rule)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"node":"n1"`) || !strings.Contains(string(b), `"provider":"p1"`) {
		t.Fatalf("rule JSON = %s, want node/provider fields", b)
	}
	empty, err := m.AddRule("", "", "", "", "unscoped", 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	b, err = json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"node":`) || strings.Contains(string(b), `"provider":`) {
		t.Fatalf("empty-scope rule JSON = %s, want node/provider omitted", b)
	}
}
