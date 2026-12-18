// Package capture decides which requests get body previews and buffers the
// original/rewritten payloads for the stats recorder.
package capture

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"math/rand/v2"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	MaxRuleLimit  = 1000
	MaxRuleTTL    = time.Hour
	maxSessions   = 1000
	maxTotalBytes = 64 << 20
)

// Preview field names recorded in Capture.TruncatedFields. They are the JSON
// names of the corresponding Capture fields so the admin console can map them
// without a second translation table.
const (
	FieldRequestOriginal   = "requestOriginal"
	FieldRequestRewritten  = "requestRewritten"
	FieldResponseOriginal  = "responseOriginal"
	FieldResponseRewritten = "responseRewritten"
	FieldSSEFirstOriginal  = "sseFirstOriginal"
	FieldSSEFirstRewritten = "sseFirstRewritten"
	FieldSSELastOriginal   = "sseLastOriginal"
	FieldSSELastRewritten  = "sseLastRewritten"
	FieldHeaderSnapshot    = "headerSnapshot"
)

// Policy is the global capture policy.
type Policy struct {
	Mode       string
	SampleRate float64
	MaxBytes   int
	Retain     time.Duration
	// HeaderNames narrows the stored header snapshot: nil or empty means
	// every header, a non-empty slice is the exact set.
	HeaderNames []string
}

// Rule is one in-memory on-demand capture rule.
type Rule struct {
	ID          string        `json:"id"`
	Route       string        `json:"route,omitempty"`
	Node        string        `json:"node,omitempty"`
	Provider    string        `json:"provider,omitempty"`
	ClientModel string        `json:"clientModel,omitempty"`
	Reason      string        `json:"reason"`
	Limit       int           `json:"limit"`
	TTL         time.Duration `json:"ttl"`
	Created     time.Time     `json:"created"`
	Expires     time.Time     `json:"expires"`
	Used        int           `json:"used"`
}

// CaptureScope is one exact-scope rule's budget state for the graph.
type CaptureScope struct {
	Route    string `json:"route,omitempty"`
	Node     string `json:"node,omitempty"`
	Provider string `json:"provider,omitempty"`
	Used     int    `json:"used"`
	Limit    int    `json:"limit"`
}

// Capture is the bounded preview set persisted for one request.
type Capture struct {
	RequestOriginal         string            `json:"requestOriginal,omitempty"`
	RequestRewritten        string            `json:"requestRewritten,omitempty"`
	ResponseOriginal        string            `json:"responseOriginal,omitempty"`
	ResponseRewritten       string            `json:"responseRewritten,omitempty"`
	SSEFirstOriginal        string            `json:"sseFirstOriginal,omitempty"`
	SSEFirstRewritten       string            `json:"sseFirstRewritten,omitempty"`
	SSELastOriginal         string            `json:"sseLastOriginal,omitempty"`
	SSELastRewritten        string            `json:"sseLastRewritten,omitempty"`
	RequestSHA256           string            `json:"requestSha256,omitempty"`
	ResponseSHA256          string            `json:"responseSha256,omitempty"`
	RequestHeaders          map[string]string `json:"requestHeaders,omitempty"`
	RequestHeadersForwarded map[string]string `json:"requestHeadersForwarded,omitempty"`
	ResponseHeadersOriginal map[string]string `json:"responseHeadersOriginal,omitempty"`
	ResponseHeaders         map[string]string `json:"responseHeaders,omitempty"`
	// Origin freezes which capture path claimed the request: header, errors,
	// sample or rule. Empty means a legacy row with unknown origin.
	Origin string `json:"captureOrigin,omitempty"`
	// SSERetention records how much of the SSE stream was kept: first_last
	// for the current first/last previews. Empty means unknown/legacy or no
	// SSE stream captured.
	SSERetention string `json:"sseRetention,omitempty"`
	// TruncatedFields lists the preview fields clipped to Policy.MaxBytes.
	TruncatedFields []string  `json:"truncatedFields,omitempty"`
	SSIEvents       int       `json:"sseEvents,omitempty"`
	Reason          string    `json:"reason,omitempty"`
	OnError         bool      `json:"-"`
	CreatedAt       time.Time `json:"createdAt,omitempty"`
}

type session struct {
	capture      Capture
	reqHash      hash.Hash
	respHash     hash.Hash
	reqHashUsed  bool
	respHashUsed bool
	sseSeen      bool
	bytes        int
	attempt      int
	truncated    map[string]bool
}

// Manager owns the policy, on-demand rules and per-SID buffers.
type Manager struct {
	mu         sync.Mutex
	policy     Policy
	rules      []Rule
	sessions   map[string]*session
	nextID     int
	totalBytes int
	now        func() time.Time
	rand       func() float64
}

// NewManager creates a manager with the given policy.
func NewManager(p Policy) *Manager {
	if p.MaxBytes <= 0 {
		p.MaxBytes = 1048576
	}
	p.HeaderNames = copyHeaderNames(p.HeaderNames)
	return &Manager{
		policy:   p,
		sessions: make(map[string]*session),
		now:      time.Now,
		rand:     rand.Float64,
	}
}

// SetPolicy updates the global policy; active sessions keep their current
// settings.
func (m *Manager) SetPolicy(p Policy) {
	if p.MaxBytes <= 0 {
		p.MaxBytes = 1048576
	}
	p.HeaderNames = copyHeaderNames(p.HeaderNames)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.policy = p
}

// PolicySnapshot is a consistent point-in-time view of the header capture
// policy, read under one lock so a concurrent reload cannot mix fields from
// two generations.
type PolicySnapshot struct {
	Mode           string
	HeadersEnabled bool
	HeaderNames    []string
}

func headersEnabledForMode(mode string) bool {
	switch mode {
	case "header", "errors", "sample":
		return true
	default:
		return false
	}
}

// PolicySnapshot returns the normalised mode, whether headers are enabled, and
// a copy of the configured header narrowing list under a single lock.
func (m *Manager) PolicySnapshot() PolicySnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	mode := strings.ToLower(strings.TrimSpace(m.policy.Mode))
	return PolicySnapshot{
		Mode:           mode,
		HeadersEnabled: headersEnabledForMode(mode),
		HeaderNames:    copyHeaderNames(m.policy.HeaderNames),
	}
}

// Mode returns the current capture mode, normalised the same way
// HeadersEnabled normalises it (trimmed and lower-cased). It lets callers
// label a synthesised header snapshot with the configured mode, e.g.
// "mode:header", without reading the policy directly.
func (m *Manager) Mode() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return strings.ToLower(strings.TrimSpace(m.policy.Mode))
}

// HeadersEnabled reports whether the current mode stores header snapshots:
// true for header, errors and sample, false for off and empty.
func (m *Manager) HeadersEnabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return headersEnabledForMode(strings.ToLower(strings.TrimSpace(m.policy.Mode)))
}

// HeaderNames returns a copy of the configured header narrowing set, or nil
// when the policy is unnarrowed.
func (m *Manager) HeaderNames() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return copyHeaderNames(m.policy.HeaderNames)
}

func copyHeaderNames(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

// AddRule creates a bounded on-demand rule.
func (m *Manager) AddRule(route, node, provider, clientModel, reason string, limit int, ttl time.Duration) (Rule, error) {
	if limit <= 0 || limit > MaxRuleLimit {
		return Rule{}, fmt.Errorf("limit must be between 1 and %d", MaxRuleLimit)
	}
	if ttl <= 0 || ttl > MaxRuleTTL {
		return Rule{}, fmt.Errorf("ttl must be between 1s and %s", MaxRuleTTL)
	}
	if strings.TrimSpace(reason) == "" {
		return Rule{}, fmt.Errorf("reason is required")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.nextID++
	now := m.now()
	r := Rule{
		ID:          fmt.Sprintf("cap-%d", m.nextID),
		Route:       strings.TrimSpace(route),
		Node:        strings.TrimSpace(node),
		Provider:    strings.TrimSpace(provider),
		ClientModel: strings.TrimSpace(clientModel),
		Reason:      reason,
		Limit:       limit,
		TTL:         ttl,
		Created:     now,
		Expires:     now.Add(ttl),
	}
	m.rules = append(m.rules, r)
	return r, nil
}

// Rules returns active rules, pruning expired and exhausted entries.
func (m *Manager) Rules() []Rule {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneRulesLocked()
	return append([]Rule(nil), m.rules...)
}

// Scopes returns the active rules scoped to exactly one entity dimension. A
// rule carrying a client-model glob is never an exact entity scope.
func (m *Manager) Scopes() []CaptureScope {
	var out []CaptureScope
	for _, r := range m.Rules() {
		if r.ClientModel != "" {
			continue
		}
		n := 0
		for _, set := range []bool{r.Route != "", r.Node != "", r.Provider != ""} {
			if set {
				n++
			}
		}
		if n != 1 {
			continue
		}
		out = append(out, CaptureScope{Route: r.Route, Node: r.Node, Provider: r.Provider, Used: r.Used, Limit: r.Limit})
	}
	return out
}

// RemoveRule deletes one rule.
func (m *Manager) RemoveRule(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rules {
		if m.rules[i].ID == id {
			m.rules = append(m.rules[:i], m.rules[i+1:]...)
			return true
		}
	}
	return false
}

// Start decides whether the request identified by sid is captured.
func (m *Manager) Start(sid, route, node, provider, clientModel string) (string, bool) {
	if sid == "" {
		return "", false
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if s, ok := m.sessions[sid]; ok {
		return s.capture.Reason, true
	}
	m.pruneRulesLocked()

	for i := range m.rules {
		r := &m.rules[i]
		if r.Used >= r.Limit {
			continue
		}
		if r.Route != "" && r.Route != route {
			continue
		}
		if r.Node != "" && r.Node != node {
			continue
		}
		if r.Provider != "" && r.Provider != provider {
			continue
		}
		if r.ClientModel != "" && !globMatch(r.ClientModel, clientModel) {
			continue
		}
		if len(m.sessions) >= maxSessions || m.totalBytes >= maxTotalBytes {
			return "", false
		}
		r.Used++
		reason := "rule:" + r.ID
		sessionReason := r.Reason
		if sessionReason == "" {
			sessionReason = reason
		}
		m.sessions[sid] = newSession(sessionReason, "rule", false, m.now())
		return reason, true
	}

	switch strings.ToLower(strings.TrimSpace(m.policy.Mode)) {
	case "errors":
		if len(m.sessions) >= maxSessions || m.totalBytes >= maxTotalBytes {
			return "", false
		}
		m.sessions[sid] = newSession("mode:errors", "errors", true, m.now())
		return "mode:errors", true
	case "sample":
		if m.policy.SampleRate > 0 && m.rand() < m.policy.SampleRate {
			if len(m.sessions) >= maxSessions || m.totalBytes >= maxTotalBytes {
				return "", false
			}
			m.sessions[sid] = newSession("mode:sample", "sample", false, m.now())
			return "mode:sample", true
		}
	}
	return "", false
}

// Offer buffers one rewrite call. Rewritten is nil when the engine failed. A
// request-direction offer carrying a new attempt replaces everything captured
// for the previous attempts, so a retried request keeps only the final one.
func (m *Manager) Offer(sid, direction string, original, rewritten []byte, ssePhase string, eventIndex, attempt int) {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, ok := m.sessions[sid]
	if !ok {
		return
	}
	request := strings.EqualFold(strings.TrimSpace(direction), "request")
	if request && attempt != s.attempt {
		m.totalBytes -= s.bytes
		if m.totalBytes < 0 {
			m.totalBytes = 0
		}
		prev := s.capture
		*s = *newSession(prev.Reason, prev.Origin, prev.OnError, prev.CreatedAt)
		s.attempt = attempt
	}
	if m.totalBytes+len(original)+len(rewritten) > maxTotalBytes {
		m.deleteLocked(sid)
		return
	}
	m.totalBytes += len(original) + len(rewritten)
	s.bytes += len(original) + len(rewritten)
	maxBytes := m.policy.MaxBytes

	if request {
		var trunc bool
		s.capture.RequestOriginal, trunc = appendPreview(s.capture.RequestOriginal, original, maxBytes)
		s.markTruncated(FieldRequestOriginal, trunc)
		s.capture.RequestRewritten, trunc = appendPreview(s.capture.RequestRewritten, rewritten, maxBytes)
		s.markTruncated(FieldRequestRewritten, trunc)
		if len(rewritten) > 0 {
			s.reqHashUsed = true
			s.reqHash.Write(rewritten)
		}
		return
	}

	if strings.TrimSpace(ssePhase) != "" || eventIndex > 0 {
		if len(original) > 0 {
			s.capture.SSIEvents++
			if s.capture.SSERetention == "" {
				s.capture.SSERetention = "first_last"
			}
		}
		if len(original) > 0 {
			var trunc bool
			if !s.sseSeen {
				s.capture.SSEFirstOriginal, trunc = clip(original, maxBytes)
				s.markTruncated(FieldSSEFirstOriginal, trunc)
				s.capture.SSEFirstRewritten, trunc = clip(rewritten, maxBytes)
				s.markTruncated(FieldSSEFirstRewritten, trunc)
				s.sseSeen = true
			}
			s.capture.SSELastOriginal, trunc = clip(original, maxBytes)
			s.markTruncated(FieldSSELastOriginal, trunc)
			s.capture.SSELastRewritten, trunc = clip(rewritten, maxBytes)
			s.markTruncated(FieldSSELastRewritten, trunc)
		}
		if len(rewritten) > 0 {
			s.respHashUsed = true
			s.respHash.Write(rewritten)
		}
		return
	}

	var trunc bool
	s.capture.ResponseOriginal, trunc = appendPreview(s.capture.ResponseOriginal, original, maxBytes)
	s.markTruncated(FieldResponseOriginal, trunc)
	s.capture.ResponseRewritten, trunc = appendPreview(s.capture.ResponseRewritten, rewritten, maxBytes)
	s.markTruncated(FieldResponseRewritten, trunc)
	if len(rewritten) > 0 {
		s.respHashUsed = true
		s.respHash.Write(rewritten)
	}
}

// Finish removes and returns the capture for sid.
func (m *Manager) Finish(sid string) (*Capture, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, ok := m.sessions[sid]
	if !ok {
		return nil, false
	}
	m.deleteLocked(sid)

	out := s.capture
	out.TruncatedFields = truncatedFields(s.truncated)
	if s.reqHashUsed {
		out.RequestSHA256 = hex.EncodeToString(s.reqHash.Sum(nil))
	}
	if s.respHashUsed {
		out.ResponseSHA256 = hex.EncodeToString(s.respHash.Sum(nil))
	}
	return &out, true
}

func newSession(reason, origin string, onError bool, now time.Time) *session {
	return &session{
		capture:  Capture{Reason: reason, Origin: origin, OnError: onError, CreatedAt: now},
		reqHash:  sha256.New(),
		respHash: sha256.New(),
		attempt:  -1,
	}
}

func (s *session) markTruncated(field string, trunc bool) {
	if !trunc {
		return
	}
	if s.truncated == nil {
		s.truncated = make(map[string]bool)
	}
	s.truncated[field] = true
}

func truncatedFields(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for field := range m {
		out = append(out, field)
	}
	sort.Strings(out)
	return out
}

func (m *Manager) deleteLocked(sid string) {
	s, ok := m.sessions[sid]
	if !ok {
		return
	}
	m.totalBytes -= s.bytes
	if m.totalBytes < 0 {
		m.totalBytes = 0
	}
	delete(m.sessions, sid)
}

func (m *Manager) pruneRulesLocked() {
	if len(m.rules) == 0 {
		return
	}
	now := m.now()
	out := m.rules[:0]
	for _, r := range m.rules {
		if r.Used >= r.Limit || !now.Before(r.Expires) {
			continue
		}
		out = append(out, r)
	}
	m.rules = out
}

func globMatch(pattern, value string) bool {
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	value = strings.ToLower(strings.TrimSpace(value))
	if pattern == "" {
		return true
	}
	expr := "^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, ".*") + "$"
	re, err := regexp.Compile(expr)
	if err != nil {
		return false
	}
	return re.MatchString(value)
}

func clip(b []byte, max int) (string, bool) {
	if max <= 0 || len(b) <= max {
		return string(b), false
	}
	return string(b[:max]), true
}

func appendPreview(dst string, b []byte, max int) (string, bool) {
	if len(b) == 0 {
		return dst, false
	}
	if len(dst) >= max {
		return dst, true
	}
	if remaining := max - len(dst); len(b) > remaining {
		return dst + string(b[:remaining]), true
	}
	return dst + string(b), false
}
