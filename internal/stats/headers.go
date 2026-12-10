package stats

import (
	"net/http"
	"sort"
	"strings"
)

// maxHeaderSnapshotBytes bounds the charged size of a header snapshot:
// len(name)+len(value)+4 per kept pair, summed across every map sharing one
// headerBudget. It is a fixed constant, not a config field.
const maxHeaderSnapshotBytes = 16 << 10

// headerBudget tracks the remaining snapshot budget across several header
// maps so the four capture maps together stay within maxHeaderSnapshotBytes.
// truncated reports that at least one pair was dropped because it would have
// exceeded the budget.
type headerBudget struct {
	left      int
	truncated bool
}

func newHeaderBudget() *headerBudget {
	return &headerBudget{left: maxHeaderSnapshotBytes}
}

// capture returns the subset of h to store: every header when names is nil or
// empty, otherwise only the listed names (matched case-insensitively after
// trimming); a non-empty names list that normalizes to no names (blank
// entries only) is an empty exact set and stores nothing. Keys are
// lower-cased and multi-value headers are joined with
// ", " in received order. Pairs are copied in sorted name order so the clip
// is deterministic; each pair is charged len(name)+len(value)+4 against the
// budget, and any pair that would exceed the remaining budget is skipped while
// setting truncated, so one oversize header does not starve smaller headers. Returns nil when nothing was copied.
func (b *headerBudget) capture(h http.Header, names []string) map[string]string {
	if len(h) == 0 {
		return nil
	}
	hasNames := len(names) > 0
	allowed := make(map[string]bool, len(names))
	for _, name := range names {
		if n := strings.ToLower(strings.TrimSpace(name)); n != "" {
			allowed[n] = true
		}
	}
	// Normalize keys first so sorting and filtering see lower-cased names.
	// Raw keys are visited in sorted order so even duplicate lower-cased
	// names resolve deterministically.
	rawKeys := make([]string, 0, len(h))
	for key := range h {
		rawKeys = append(rawKeys, key)
	}
	sort.Strings(rawKeys)
	normalized := make(map[string]string, len(h))
	keys := make([]string, 0, len(h))
	for _, key := range rawKeys {
		values := h[key]
		if len(values) == 0 {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(key))
		if name == "" {
			continue
		}
		if hasNames && !allowed[name] {
			continue
		}
		joined := strings.Join(values, ", ")
		if prev, seen := normalized[name]; seen {
			normalized[name] = prev + ", " + joined
		} else {
			keys = append(keys, name)
			normalized[name] = joined
		}
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)
	var out map[string]string
	for _, name := range keys {
		value := normalized[name]
		charge := len(name) + len(value) + 4
		if charge > b.left {
			b.truncated = true
			continue
		}
		b.left -= charge
		if out == nil {
			out = make(map[string]string, len(keys))
		}
		out[name] = value
	}
	return out
}

// captureHeaders captures h under one fresh budget, for callers that do not
// share a budget across several maps.
func captureHeaders(h http.Header, names []string) map[string]string {
	return newHeaderBudget().capture(h, names)
}
