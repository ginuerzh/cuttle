package stats

import (
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func chargedHeaderBytes(m map[string]string) int {
	total := 0
	for name, value := range m {
		total += len(name) + len(value) + 4
	}
	return total
}

func TestCaptureHeaders(t *testing.T) {
	tests := []struct {
		name  string
		h     http.Header
		names []string
		want  map[string]string
	}{
		{
			name: "nil header map",
			h:    nil,
			want: nil,
		},
		{
			name: "empty header map",
			h:    http.Header{},
			want: nil,
		},
		{
			name:  "nil names copies every header lower-cased and joined",
			names: nil,
			h: http.Header{
				"Authorization": {"Bearer secret"},
				"User-Agent":    {"cli/1.0", "extra"},
				"Set-Cookie":    {"session=secret"},
			},
			want: map[string]string{
				"authorization": "Bearer secret",
				"user-agent":    "cli/1.0, extra",
				"set-cookie":    "session=secret",
			},
		},
		{
			name:  "empty names copies every header",
			names: []string{},
			h: http.Header{
				"X-Custom": {"v"},
			},
			want: map[string]string{"x-custom": "v"},
		},
		{
			name:  "non-empty names keeps only listed headers",
			names: []string{"accept"},
			h: http.Header{
				"Accept":        {"application/json"},
				"Authorization": {"Bearer secret"},
				"User-Agent":    {"cli"},
			},
			want: map[string]string{"accept": "application/json"},
		},
		{
			name:  "set-cookie multi-value joined in order",
			names: nil,
			h: http.Header{
				"Set-Cookie": {"a=1, x", "b=2"},
			},
			want: map[string]string{"set-cookie": "a=1, x, b=2"},
		},
		{
			name:  "listed name absent from map is simply absent",
			names: []string{"accept", "x-missing"},
			h: http.Header{
				"Accept": {"application/json"},
			},
			want: map[string]string{"accept": "application/json"},
		},
		{
			name:  "blank-only names stores nothing",
			names: []string{""},
			h: http.Header{
				"Authorization": {"Bearer secret"},
				"Accept":        {"application/json"},
			},
			want: nil,
		},
		{
			name:  "whitespace-only names stores nothing",
			names: []string{" "},
			h: http.Header{
				"Authorization": {"Bearer secret"},
				"Accept":        {"application/json"},
			},
			want: nil,
		},
		{
			name:  "listed names match case-insensitively",
			names: []string{"Accept"},
			h: http.Header{
				"Accept": {"application/json"},
			},
			want: map[string]string{"accept": "application/json"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := captureHeaders(tc.h, tc.names)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("captureHeaders() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestCaptureHeadersBudgetClipsOversizeDeterministically(t *testing.T) {
	h := http.Header{}
	for i := range 32 {
		// Distinct names with ~1 KiB values so the total charged size
		// comfortably exceeds the budget.
		name := fmt.Sprintf("X-Big-Header-%02d", i)
		h[name] = []string{strings.Repeat("v", 1024)}
	}
	// Sanity: input charged size must exceed the budget.
	full := make(map[string]string, len(h))
	for k, vs := range h {
		full[strings.ToLower(k)] = strings.Join(vs, ", ")
	}
	if chargedHeaderBytes(full) <= maxHeaderSnapshotBytes {
		t.Fatalf("test input charged size %d does not exceed budget %d", chargedHeaderBytes(full), maxHeaderSnapshotBytes)
	}

	b := newHeaderBudget()
	got := b.capture(h, nil)
	if got == nil {
		t.Fatal("capture returned nil for oversize input")
	}
	if !b.truncated {
		t.Fatalf("truncated = false, want true after clipping (left=%d, got=%d headers)", b.left, len(got))
	}
	if sum := chargedHeaderBytes(got); sum > maxHeaderSnapshotBytes {
		t.Fatalf("charged sum %d exceeds budget %d", sum, maxHeaderSnapshotBytes)
	}
	if b.left != maxHeaderSnapshotBytes-chargedHeaderBytes(got) {
		t.Fatalf("budget left = %d, want %d (budget minus charged %d)", b.left, maxHeaderSnapshotBytes-chargedHeaderBytes(got), chargedHeaderBytes(got))
	}
	// Whole pairs only: every kept value is intact.
	for name, value := range got {
		if value != strings.Repeat("v", 1024) {
			t.Fatalf("header %q value length = %d, want intact 1024", name, len(value))
		}
	}
	// Deterministic: a second run over the same input yields the same key set.
	got2 := captureHeaders(h, nil)
	if !reflect.DeepEqual(got, got2) {
		t.Fatalf("second run differs:\nfirst:  %+v\nsecond: %+v", got, got2)
	}
	// Sorted order: kept keys are a prefix of the sorted name list.
	sorted := make([]string, 0, len(full))
	for name := range full {
		sorted = append(sorted, name)
	}
	sort.Strings(sorted)
	for _, name := range sorted[:len(got)] {
		if _, ok := got[name]; !ok {
			t.Fatalf("kept headers are not the sorted prefix: missing %q (kept %+v)", name, got)
		}
	}
}

func TestCaptureHeadersFirstPairExceedsBudget(t *testing.T) {
	h := http.Header{
		"X-Big": {strings.Repeat("v", maxHeaderSnapshotBytes)},
	}
	b := newHeaderBudget()
	got := b.capture(h, nil)
	if got != nil {
		t.Fatalf("capture() = %+v, want nil when the first pair alone exceeds the budget", got)
	}
	if !b.truncated {
		t.Fatal("truncated = false, want true when the first pair exceeds the budget")
	}
	if b.left != maxHeaderSnapshotBytes {
		t.Fatalf("budget left = %d, want %d (nothing charged for a dropped pair)", b.left, maxHeaderSnapshotBytes)
	}
}

func TestCaptureHeadersSharedBudgetIsCumulative(t *testing.T) {
	b := newHeaderBudget()
	firstHeader := http.Header{
		"X-A": {strings.Repeat("a", 10000)},
	}
	first := b.capture(firstHeader, nil)
	if want := map[string]string{"x-a": strings.Repeat("a", 10000)}; !reflect.DeepEqual(first, want) {
		t.Fatalf("first capture() = %+v, want x-a only", first)
	}
	if b.truncated {
		t.Fatal("truncated = true after first capture, want false (first pair fits)")
	}

	// With a fresh budget both 6000-byte values would fit; with the shared
	// budget left after x-a, only the first (in sorted order) fits.
	secondHeader := http.Header{
		"X-B": {strings.Repeat("b", 6000)},
		"X-C": {strings.Repeat("c", 6000)},
	}
	second := b.capture(secondHeader, nil)
	if want := map[string]string{"x-b": strings.Repeat("b", 6000)}; !reflect.DeepEqual(second, want) {
		t.Fatalf("second capture() = %d headers, want only x-b (cumulative budget)", len(second))
	}
	if !b.truncated {
		t.Fatal("truncated = false after second capture, want true (x-c clipped by shared budget)")
	}
	total := chargedHeaderBytes(first) + chargedHeaderBytes(second)
	if total > maxHeaderSnapshotBytes {
		t.Fatalf("combined charged sum %d exceeds budget %d", total, maxHeaderSnapshotBytes)
	}
	if b.left != maxHeaderSnapshotBytes-total {
		t.Fatalf("budget left = %d, want %d (budget minus combined charged %d)", b.left, maxHeaderSnapshotBytes-total, total)
	}
}

func TestCaptureHeadersEmptyValueSlice(t *testing.T) {
	if got := captureHeaders(http.Header{"X-Empty": {}}, nil); got != nil {
		t.Fatalf("captureHeaders() = %+v, want nil for header with no values", got)
	}
}

func TestCaptureHeadersOversizePairDoesNotStarveSmallerHeaders(t *testing.T) {
	h := http.Header{
		"Authorization": {strings.Repeat("a", maxHeaderSnapshotBytes)},
		"Content-Type":  {"application/json"},
		"User-Agent":    {"cli/1.0"},
	}
	b := newHeaderBudget()
	got := b.capture(h, nil)
	want := map[string]string{
		"content-type": "application/json",
		"user-agent":   "cli/1.0",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("capture() = %+v, want %+v", got, want)
	}
	if !b.truncated {
		t.Fatal("truncated = false, want true when oversize header is skipped")
	}
}

func TestCaptureHeadersJoinsDuplicateNonCanonicalKeys(t *testing.T) {
	h := http.Header{
		"X-Foo": {"a"},
		"x-foo": {"b"},
	}
	got := captureHeaders(h, nil)
	want := map[string]string{"x-foo": "a, b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("captureHeaders() = %+v, want %+v", got, want)
	}
}
