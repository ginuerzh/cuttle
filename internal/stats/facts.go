package stats

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ginuerzh/llm-api-converter/engine"

	"github.com/ginuerzh/cuttle/internal/toolaudit"
)

const factTTL = 10 * time.Minute

// Fact holds the per-request facts observed by the protocol engine.
type Fact struct {
	Provider          string
	Protocol          string
	InboundProtocol   string
	ErrorStage        string
	ErrorDirection    string
	UpstreamError     string
	UpstreamErrorTy   string
	FinishReason      string
	SawDone           bool
	SSEPhase          string
	EventIndex        int
	ClientModel       string
	Model             string
	Effort            string
	InputTokens       int
	OutputTokens      int
	CachedTokens      int
	Stream            bool
	ConversationTitle string
	FirstResponseAt   time.Time
	Updated           time.Time

	collector        *toolaudit.Collector
	attempt          int
	ToolsFingerprint string
	AuditEvidence    *toolaudit.Evidence
	ToolCalls        []toolaudit.Call
	ToolResults      []toolaudit.Result
	ToolAuditState   string
	GenParams        string
	ContentCounts    string
	SystemSHA256     string
	SystemTokens     int
	CacheWriteTokens int
	ReasoningTokens  int
}

// Facts correlates engine observations with the recorder by session id.
const (
	maxTitledConversations = 4096
	maxSeenToolAudit       = 65536
)

type Facts struct {
	mu          sync.Mutex
	m           map[string]Fact
	titled      map[string]struct{}
	toolSeen    map[string]struct{}
	toolResSeen map[string]struct{}
}

// NewFacts creates an empty fact store.
func NewFacts() *Facts {
	return &Facts{
		m:      make(map[string]Fact),
		titled: make(map[string]struct{}),
	}
}

// Add merges one engine result into the fact for sid.
func (f *Facts) Add(sid, provider, protocol string, res engine.Result) {
	if f == nil || sid == "" {
		return
	}
	now := time.Now()

	f.mu.Lock()
	defer f.mu.Unlock()

	fact := f.m[sid]
	if provider != "" {
		fact.Provider = provider
	}
	if protocol != "" {
		fact.Protocol = protocol
	}
	if res.ClientModel != "" {
		fact.ClientModel = res.ClientModel
	}
	if res.TargetModel != "" {
		fact.Model = res.TargetModel
	}
	if res.Effort != "" {
		fact.Effort = res.Effort
	}
	fact.InputTokens = max(fact.InputTokens, normalizedInputTokens(protocol, res))
	fact.OutputTokens = max(fact.OutputTokens, res.OutputTokens)
	fact.CachedTokens = max(fact.CachedTokens, res.CachedTokens)
	fact.Stream = fact.Stream || res.Stream
	fact.Updated = now
	f.m[sid] = fact

	for k, v := range f.m {
		if now.Sub(v.Updated) > factTTL {
			delete(f.m, k)
		}
	}
}

// normalizedInputTokens returns total input tokens for stats. Anthropic's
// input_tokens excludes cache reads, so add cached_tokens there; OpenAI-style
// usage already includes cached tokens in prompt_tokens and must not be
// double-counted.
func normalizedInputTokens(protocol string, res engine.Result) int {
	if strings.EqualFold(protocol, "anthropic") {
		return res.InputTokens + res.CachedTokens
	}
	return res.InputTokens
}

// AddInboundProtocol records the client-facing protocol for sid.
func (f *Facts) AddInboundProtocol(sid, protocol string) {
	if f == nil || sid == "" || protocol == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	fact := f.m[sid]
	fact.InboundProtocol = protocol
	fact.Updated = time.Now()
	f.m[sid] = fact
}

// AddRewriteError records where a body rewrite failed.
func (f *Facts) AddRewriteError(sid, stage, direction, ssePhase string, eventIndex int) {
	if f == nil || sid == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	fact := f.m[sid]
	fact.ErrorStage = stage
	fact.ErrorDirection = direction
	fact.SSEPhase = ssePhase
	fact.EventIndex = eventIndex
	fact.Updated = time.Now()
	f.m[sid] = fact
}

// AddUpstreamError records a sanitized error summary observed in an upstream
// response body. The recorder uses it when the transport error is empty.
func (f *Facts) AddUpstreamError(sid, message, typ string) {
	if f == nil || sid == "" || message == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	fact := f.m[sid]
	fact.UpstreamError = message
	fact.UpstreamErrorTy = typ
	fact.Updated = time.Now()
	f.m[sid] = fact
}

// AddStreamState records the terminal state observed in a response stream.
func (f *Facts) AddStreamState(sid, finishReason string, sawDone bool) {
	if f == nil || sid == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	fact := f.m[sid]
	if finishReason != "" {
		fact.FinishReason = finishReason
	}
	fact.SawDone = fact.SawDone || sawDone
	fact.Updated = time.Now()
	f.m[sid] = fact
}

// MarkFirstResponse records the first response event for sid exactly once.
func (f *Facts) MarkFirstResponse(sid string, at time.Time) {
	if f == nil || sid == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	fact := f.m[sid]
	if fact.FirstResponseAt.IsZero() {
		fact.FirstResponseAt = at
		fact.Updated = at
		f.m[sid] = fact
	}
}

// AddConversationTitle records the first-turn title for sid idempotently so
// upstream retries on the same sid never overwrite the initial extraction.
func (f *Facts) AddConversationTitle(sid, title string) {
	if f == nil || sid == "" || title == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	fact := f.m[sid]
	if fact.ConversationTitle != "" {
		return
	}
	fact.ConversationTitle = title
	fact.Updated = time.Now()
	f.m[sid] = fact
}

// HasConversationTitle reports whether sid already carries an extracted title.
func (f *Facts) HasConversationTitle(sid string) bool {
	if f == nil || sid == "" {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.m[sid].ConversationTitle != ""
}

// MarkConversationTitled records that a conversation already has a stored title
// in a bounded in-memory set so subsequent turns can skip redundant work.
func (f *Facts) MarkConversationTitled(conversationID string) {
	if f == nil || conversationID == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.titled == nil {
		f.titled = make(map[string]struct{})
	}
	if len(f.titled) >= maxTitledConversations {
		clear(f.titled)
	}
	f.titled[conversationID] = struct{}{}
}

// IsConversationTitled reports whether conversationID is known to have a title.
func (f *Facts) IsConversationTitled(conversationID string) bool {
	if f == nil || conversationID == "" {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.titled[conversationID]
	return ok
}

// ToolCollector binds state to the existing SID lifetime, including eviction
// and Take on cancellation. Some SSE callbacks omit the attempt field (-1).
// Replace the collector on retry, even if the retry fails before responding.
func (f *Facts) ToolCollector(sid string, attempt int) *toolaudit.Collector {
	if f == nil || sid == "" {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	fact := f.m[sid]
	if fact.collector != nil && attempt >= 0 && attempt < fact.attempt {
		return nil
	}
	if fact.collector == nil || attempt > fact.attempt {
		if fact.collector != nil {
			// A discarded finish must not satisfy the new attempt's tail.
			fact.FinishReason, fact.SawDone = "", false
		}
		fact.collector = &toolaudit.Collector{}
		fact.attempt = max(0, attempt)
		fact.Updated = time.Now()
		f.m[sid] = fact
	}
	return fact.collector
}

// AddToolAudit merges extracted tool-call audit facts into sid's fact.
func (f *Facts) AddToolAudit(sid string, af toolaudit.Facts) {
	if f == nil || sid == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	fact := f.m[sid]
	for _, c := range af.Calls {
		merged := false
		for i := range fact.ToolCalls {
			if fact.ToolCalls[i].CallID == c.CallID {
				if fact.ToolCalls[i].ToolName == "" {
					fact.ToolCalls[i].ToolName = c.ToolName
				}
				if fact.ToolCalls[i].Arguments == "" {
					fact.ToolCalls[i].Arguments = c.Arguments
				}
				if fact.ToolCalls[i].Pairing == "" {
					fact.ToolCalls[i].Pairing = c.Pairing
				}
				merged = true
				break
			}
		}
		if !merged {
			fact.ToolCalls = append(fact.ToolCalls, c)
		}
	}
	for _, r := range af.Results {
		merged := false
		for i := range fact.ToolResults {
			if fact.ToolResults[i].CallID == r.CallID {
				if fact.ToolResults[i].Result == "" {
					fact.ToolResults[i].Result = r.Result
					fact.ToolResults[i].Fingerprint = r.Fingerprint
				}
				if fact.ToolResults[i].Status == "" || r.IsError {
					fact.ToolResults[i].Status = r.Status
				}
				fact.ToolResults[i].IsError = fact.ToolResults[i].IsError || r.IsError
				merged = true
				break
			}
		}
		if !merged {
			fact.ToolResults = append(fact.ToolResults, r)
		}
	}
	if af.ToolsFingerprint != "" {
		fact.ToolsFingerprint = af.ToolsFingerprint
	}
	if af.GenParams != "" {
		fact.GenParams = af.GenParams
	}
	if af.ContentCounts != "" {
		fact.ContentCounts = af.ContentCounts
	}
	if af.SystemSHA256 != "" {
		fact.SystemSHA256 = af.SystemSHA256
		fact.SystemTokens = af.SystemTokens
	}
	fact.Updated = time.Now()
	f.m[sid] = fact
}

// auditStateRank orders tool-audit states by precedence: a state backed by an
// actual audit run outranks one where the audit was not attempted.
func auditStateRank(state string) int {
	switch state {
	case toolaudit.AuditStateOK:
		return 3
	case toolaudit.AuditStateSkipped:
		return 2
	case toolaudit.AuditStateOff:
		return 1
	default:
		return 0
	}
}

// AddToolAuditState records sid's tool-audit state, keeping the higher-ranked
// state (ok > skipped > off > unavailable). Empty state is ignored.
func (f *Facts) AddToolAuditState(sid, state string) {
	if f == nil || sid == "" || state == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	fact := f.m[sid]
	if auditStateRank(state) > auditStateRank(fact.ToolAuditState) {
		fact.ToolAuditState = state
	}
	fact.Updated = time.Now()
	f.m[sid] = fact
}

// AddUsageDetails records finer-grained usage counters, keeping the maximum.
func (f *Facts) AddUsageDetails(sid string, cacheWrite, reasoning int) {
	if f == nil || sid == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	fact := f.m[sid]
	if cacheWrite > fact.CacheWriteTokens {
		fact.CacheWriteTokens = cacheWrite
	}
	if reasoning > fact.ReasoningTokens {
		fact.ReasoningTokens = reasoning
	}
	fact.Updated = time.Now()
	f.m[sid] = fact
}

func toolSeenKey(scope, callID string) string { return scope + "\x00" + callID }

func (f *Facts) setHas(set map[string]struct{}, key string) bool {
	_, ok := set[key]
	return ok
}

func (f *Facts) markSet(set *map[string]struct{}, key string) {
	if *set == nil {
		*set = make(map[string]struct{})
	}
	if len(*set) >= maxSeenToolAudit {
		clear(*set)
	}
	(*set)[key] = struct{}{}
}

// HasToolAuditCall reports whether callID was already persisted for scope.
func (f *Facts) HasToolAuditCall(scope, callID string) bool {
	if f == nil || callID == "" {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.setHas(f.toolSeen, toolSeenKey(scope, callID))
}

// HasToolAuditResult reports whether callID's result was already persisted for scope.
func (f *Facts) HasToolAuditResult(scope, callID string) bool {
	if f == nil || callID == "" {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.setHas(f.toolResSeen, toolSeenKey(scope, callID))
}

// MarkToolAuditCall records that callID was persisted for scope.
func (f *Facts) MarkToolAuditCall(scope, callID string) {
	if f == nil || callID == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.markSet(&f.toolSeen, toolSeenKey(scope, callID))
}

// MarkToolAuditResult records that callID's result was persisted for scope.
func (f *Facts) MarkToolAuditResult(scope, callID string) {
	if f == nil || callID == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.markSet(&f.toolResSeen, toolSeenKey(scope, callID))
}

// Take removes and returns the fact for sid.
func (f *Facts) Take(sid string) (Fact, bool) {
	if f == nil || sid == "" {
		return Fact{}, false
	}
	f.mu.Lock()

	fact, ok := f.m[sid]
	if ok {
		delete(f.m, sid)
	}
	f.mu.Unlock()
	if fact.collector != nil {
		calls, evidence := fact.collector.Finish()
		fact.collector = nil
		evidence.ToolsFingerprint = fact.ToolsFingerprint
		fact.AuditEvidence = &evidence
		fact.mergeResponseCalls(calls)
	}
	return fact, ok
}

// A request predates its response. A result in that request cannot belong
// to a new proposal, even if a provider reuses an ID. Preserve history and
// mark the collision instead of manufacturing a successful round trip.
func (fact *Fact) mergeResponseCalls(calls []toolaudit.Call) {
	if len(calls) == 0 {
		return
	}
	if len(fact.ToolCalls)+len(fact.ToolResults) > 0 {
		// Bound the lookup by response size, independently of history length.
		fresh := make(map[string]bool, len(calls))
		for _, c := range calls {
			fresh[c.CallID] = true
		}
		for _, c := range fact.ToolCalls {
			delete(fresh, c.CallID)
		}
		for _, r := range fact.ToolResults {
			delete(fresh, r.CallID)
		}
		if len(fresh) != len(calls) {
			fact.AuditEvidence.Gap("tool_identity_conflict")
			calls = slices.DeleteFunc(calls, func(c toolaudit.Call) bool { return !fresh[c.CallID] })
		}
	}
	// Prioritize the current response when replayed history fills the row cap.
	fact.ToolCalls = append(calls, fact.ToolCalls...)
}
