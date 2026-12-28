package stats

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/ginuerzh/cuttle/internal/toolaudit"
)

// ToolChainCall is one tool call attributed to its origin turn within a
// conversation. The embedded ToolCall is the stored row (after any Gemini
// heuristic merge); the computed fields say which turn produced the call.
type ToolChainCall struct {
	LaterSuccessID string `json:"laterSuccessId,omitempty"`
	ToolCall
	Turn            int    `json:"turn,omitempty"`
	ResultTurn      int    `json:"resultTurn,omitempty"`
	ResultState     string `json:"resultState,omitempty"`
	OriginTurn      int    `json:"originTurn,omitempty"`
	OriginRequestID string `json:"originRequestId,omitempty"`
	OriginAgentID   string `json:"originAgentId,omitempty"`
	OriginSubagent  bool   `json:"originSubagent,omitempty"`
	OriginUnknown   bool   `json:"originUnknown,omitempty"`
	Orphan          bool   `json:"orphan,omitempty"`
}

// ToolAuditGap is one completeness defect found in a conversation. Turn,
// RequestID and CallID are set when the defect can be pinned to one.
type ToolAuditGap struct {
	Kind      string `json:"kind"`
	Turn      int    `json:"turn,omitempty"`
	RequestID string `json:"requestId,omitempty"`
	CallID    string `json:"callId,omitempty"`
}

// ToolAuditCompleteness is the read-time verdict for one conversation:
// complete, gapped or unknown, plus the gaps behind it and caveats that do
// not downgrade the verdict.
type ToolAuditCompleteness struct {
	Verdict string         `json:"verdict"`
	Gaps    []ToolAuditGap `json:"gaps"`
	Caveats []string       `json:"caveats,omitempty"`
}

// ToolAuditEvidence counts raw capture availability over the auditable
// turns. The counters overlap: a captured turn with a body and first/last
// SSE retention counts in Captured, BodyCaptured and SSEFirstLast alike.
type ToolAuditEvidence struct {
	Turns        int `json:"turns"`
	Captured     int `json:"captured"`
	BodyCaptured int `json:"bodyCaptured"`
	HeaderOnly   int `json:"headerOnly"`
	Missing      int `json:"missing"`
	Legacy       int `json:"legacy"`
	SSEFirstLast int `json:"sseFirstLast"`
	Truncated    int `json:"truncated"`
}

// ConversationToolAudit is the conversation tool-chain read model: the
// attributed calls, whether the call query was truncated, the completeness
// verdict and the capture evidence counts.
type ConversationToolAudit struct {
	Calls          []ToolChainCall       `json:"calls"`
	TruncatedCalls bool                  `json:"truncatedCalls"`
	Completeness   ToolAuditCompleteness `json:"completeness"`
	Evidence       ToolAuditEvidence     `json:"evidence"`
}

// auditTurn is one conversation turn plus its capture metadata, as loaded
// by ToolAuditConversation. Turn numbering matches ConversationDetail:
// every request row consumes a number, including skipped ones.
type auditTurn struct {
	Turn            int
	RequestID       string
	AuditState      string
	Coverage        string
	Gaps            []string
	FinishReason    string
	Subagent        bool
	AgentID         string
	HasCapture      bool
	HasBody         bool
	CaptureOrigin   string
	SSERetention    string
	TruncatedFields string
}

// ToolAuditConversation computes the tool-chain read model for one
// conversation: at most the first maxConversationTurns turns (matching
// ConversationDetail numbering) joined with their capture rows in one
// query, plus the conversation's tool calls through
// ToolCallsByConversation. An unknown conversation (or an empty id)
// yields empty calls, an unknown verdict and zero evidence, never nil.
func (s *Store) ToolAuditConversation(ctx context.Context, conversationID string, limit int) (*ConversationToolAudit, error) {
	if conversationID == "" {
		out := buildConversationToolAudit(nil, nil, false, false)
		return &out, nil
	}
	turns, err := loadAuditTurns(ctx, s.db, conversationID, maxConversationTurns+1)
	if err != nil {
		return nil, err
	}
	truncatedTurns := len(turns) > maxConversationTurns
	if truncatedTurns {
		turns = turns[:maxConversationTurns]
	}
	for i := range turns {
		turns[i].Turn = i + 1
	}

	calls, truncatedCalls, err := s.ToolCallsByConversation(ctx, conversationID, limit)
	if err != nil {
		return nil, err
	}
	out := buildConversationToolAudit(turns, calls, truncatedTurns, truncatedCalls)
	return &out, nil
}

// sortAuditGaps orders gaps deterministically: global gaps (turn 0) first,
// then gaps by turn ascending with turnless gaps last, preserving the
// original relative order for ties (stable sort).
func sortAuditGaps(gaps []ToolAuditGap) {
	sort.SliceStable(gaps, func(i, j int) bool {
		isGlobal := func(g ToolAuditGap) bool {
			return g.Kind == "truncated_turns" || g.Kind == "truncated_calls"
		}
		gi, gj := isGlobal(gaps[i]), isGlobal(gaps[j])
		if gi != gj {
			return gi
		}
		if gi && gj {
			return false // stable: keep assembly order (turns before calls)
		}
		ti, tj := gaps[i].Turn, gaps[j].Turn
		if ti == 0 && tj == 0 {
			return false
		}
		if ti == 0 {
			return false // turnless goes last
		}
		if tj == 0 {
			return true
		}
		return ti < tj
	})
}

// buildConversationToolAudit is the pure read model behind
// ToolAuditConversation: Gemini heuristic dedup, origin attribution,
// gaps/caveats/verdict and capture evidence. Gaps are ordered: global
// truncations first, then by turn ascending (turnless last), preserving
// relative order for ties. Skipped turns keep their number but take no part
// in threads, evidence or the verdict.
func buildConversationToolAudit(turnsIn []auditTurn, callsIn []ToolCall, truncatedTurns, truncatedCalls bool) ConversationToolAudit {
	turns := make([]auditTurn, len(turnsIn))
	copy(turns, turnsIn)
	for i := range turns {
		if turns[i].Turn == 0 {
			turns[i].Turn = i + 1
		}
	}

	byRequest := make(map[string]int, len(turns))
	var auditable []int
	for i, t := range turns {
		if t.RequestID != "" {
			if _, ok := byRequest[t.RequestID]; !ok {
				byRequest[t.RequestID] = i
			}
		}
		if t.AuditState != toolaudit.AuditStateSkipped {
			auditable = append(auditable, i)
		}
	}

	// Auditable turns grouped by agent thread, each list in turn order.
	threads := make(map[string][]int)
	for _, idx := range auditable {
		k := auditThreadKey(turns[idx])
		threads[k] = append(threads[k], idx)
	}
	// Thread lists are sorted by turn. Do not rescan the thread per call.
	prevInThread := func(t auditTurn) *auditTurn {
		list := threads[auditThreadKey(t)]
		i := sort.Search(len(list), func(i int) bool { return turns[list[i]].Turn >= t.Turn })
		if i == 0 {
			return nil
		}
		return &turns[list[i-1]]
	}
	nextInThread := func(t auditTurn) *auditTurn {
		list := threads[auditThreadKey(t)]
		i := sort.Search(len(list), func(i int) bool { return turns[list[i]].Turn > t.Turn })
		if i == len(list) {
			return nil
		}
		return &turns[list[i]]
	}
	threadLastTurn := make(map[string]int, len(threads))
	for k, list := range threads {
		last := 0
		for _, idx := range list {
			if turns[idx].Turn > last {
				last = turns[idx].Turn
			}
		}
		threadLastTurn[k] = last
	}

	work := geminiDedup(workCallsCopy(callsIn), turns, byRequest, nextInThread)

	out := ConversationToolAudit{
		Calls:          []ToolChainCall{},
		TruncatedCalls: truncatedCalls,
	}
	var callGaps []ToolAuditGap
	heuristic, unknownOrigin := false, false

	for i := range work {
		c := work[i]
		if c.Pairing == "heuristic" {
			heuristic = true
		}
		chain := ToolChainCall{ToolCall: c}
		if c.ResultRequestID != "" {
			chain.ResultState = "reported"
		}
		firstSeen := turnOf(byRequest, turns, c.RequestID)

		if c.ToolName == "" {
			// Orphan result-only row: kept in the calls, attributed to the
			// turn that first saw it, and only ever an orphan_result gap.
			chain.Orphan = true
			if firstSeen != nil {
				chain.OriginTurn = firstSeen.Turn
				chain.OriginRequestID = firstSeen.RequestID
				chain.OriginAgentID = firstSeen.AgentID
				chain.OriginSubagent = firstSeen.Subagent
			} else {
				chain.OriginUnknown = true
				if c.AgentID != "" {
					chain.OriginAgentID = c.AgentID
					chain.OriginSubagent = true
				}
			}
			gap := ToolAuditGap{Kind: "orphan_result", RequestID: c.RequestID, CallID: c.CallID}
			if firstSeen != nil {
				gap.Turn = firstSeen.Turn
			}
			callGaps = append(callGaps, gap)
		} else {
			thread, effectiveTurn := attributeCall(&chain, c, firstSeen, prevInThread)
			if chain.OriginUnknown {
				unknownOrigin = true
			}
			gapReq := chain.OriginRequestID
			if gapReq == "" && firstSeen != nil {
				gapReq = firstSeen.RequestID
			}
			if gapReq == "" {
				gapReq = c.RequestID
			}
			if c.ArgumentsTruncated {
				callGaps = append(callGaps, ToolAuditGap{Kind: "arguments_truncated", Turn: effectiveTurn, RequestID: gapReq, CallID: c.CallID})
			}
			if c.ResultTruncated {
				callGaps = append(callGaps, ToolAuditGap{Kind: "result_truncated", Turn: effectiveTurn, RequestID: gapReq, CallID: c.CallID})
			}
			if c.ResultRequestID == "" && effectiveTurn > 0 {
				if threadLastTurn[thread] <= effectiveTurn {
					if !chain.OriginUnknown && !truncatedTurns {
						chain.ResultState = "pending"
					}
				} else {
					chain.ResultState = "missing"
					callGaps = append(callGaps, ToolAuditGap{Kind: "missing_result", Turn: effectiveTurn, RequestID: gapReq, CallID: c.CallID})
				}
			}
		}
		if chain.OriginUnknown {
			unknownOrigin = true
		}
		out.Calls = append(out.Calls, chain)
	}

	var turnGaps []ToolAuditGap
	hasOK, hasUnknown := false, false
	for _, idx := range auditable {
		t := turns[idx]
		switch t.AuditState {
		case toolaudit.AuditStateOK:
			if t.Coverage == "unknown" {
				hasUnknown = true
			} else {
				hasOK = true
			}
			for _, reason := range t.Gaps {
				turnGaps = append(turnGaps, ToolAuditGap{Kind: reason, Turn: t.Turn, RequestID: t.RequestID})
			}
		case toolaudit.AuditStateOff:
			turnGaps = append(turnGaps, ToolAuditGap{Kind: "audit_off", Turn: t.Turn, RequestID: t.RequestID})
		case toolaudit.AuditStateUnavailable:
			turnGaps = append(turnGaps, ToolAuditGap{Kind: "audit_unavailable", Turn: t.Turn, RequestID: t.RequestID})
		default:
			// Legacy ("") and any unrecognized state: unknown audit state,
			// never proves completeness.
			hasUnknown = true
			turnGaps = append(turnGaps, ToolAuditGap{Kind: "legacy", Turn: t.Turn, RequestID: t.RequestID})
		}
	}

	responses := make(map[string]bool)
	for _, ch := range out.Calls {
		if ch.ToolName != "" && isResponseSource(ch.ToolCall) {
			responses[ch.OriginRequestID] = true
		}
	}
	var tailGaps []ToolAuditGap
	for _, idx := range auditable {
		t := turns[idx]
		if t.Turn != threadLastTurn[auditThreadKey(t)] {
			continue
		}
		if t.AuditState != toolaudit.AuditStateOK || t.FinishReason != "tool_calls" {
			continue
		}
		if !responses[t.RequestID] {
			tailGaps = append(tailGaps, ToolAuditGap{Kind: "tail_call_missing", Turn: t.Turn, RequestID: t.RequestID})
		}
	}

	for _, idx := range auditable {
		t := turns[idx]
		out.Evidence.Turns++
		if !t.HasCapture {
			out.Evidence.Missing++
			continue
		}
		out.Evidence.Captured++
		if t.HasBody {
			out.Evidence.BodyCaptured++
		} else {
			out.Evidence.HeaderOnly++
		}
		if t.CaptureOrigin == "" {
			out.Evidence.Legacy++
		}
		if t.SSERetention == "first_last" {
			out.Evidence.SSEFirstLast++
		}
		if t.TruncatedFields != "" {
			out.Evidence.Truncated++
		}
	}

	gaps := []ToolAuditGap{}
	if truncatedTurns {
		gaps = append(gaps, ToolAuditGap{Kind: "truncated_turns"})
	}
	if truncatedCalls {
		gaps = append(gaps, ToolAuditGap{Kind: "truncated_calls"})
	}
	gaps = append(gaps, turnGaps...)
	gaps = append(gaps, callGaps...)
	gaps = append(gaps, tailGaps...)
	sortAuditGaps(gaps)

	var caveats []string
	if heuristic {
		caveats = append(caveats, "heuristic_pairing")
	}
	if unknownOrigin {
		caveats = append(caveats, "unknown_origin")
	}

	verdict := "unknown"
	switch {
	case len(auditable) == 0:
		// No auditable turns: nothing to judge.
	case !hasOK && hasUnknown:
		// Legacy and unsupported turns cannot establish completeness.
	case hasOK:
		if len(gaps) > 0 {
			verdict = "gapped"
		} else {
			verdict = "complete"
		}
	default:
		// No ok turn and no legacy turn: all off/unavailable.
		verdict = "gapped"
	}

	out.Completeness = ToolAuditCompleteness{
		Verdict: verdict,
		Gaps:    gaps,
		Caveats: caveats,
	}
	return out
}

func workCallsCopy(calls []ToolCall) []ToolCall {
	work := make([]ToolCall, len(calls))
	copy(work, calls)
	return work
}

func turnOf(byRequest map[string]int, turns []auditTurn, requestID string) *auditTurn {
	idx, ok := byRequest[requestID]
	if !ok {
		return nil
	}
	return &turns[idx]
}

func auditThreadKey(t auditTurn) string {
	if t.AgentID != "" {
		return "agent:" + t.AgentID
	}
	if t.Subagent {
		return "subagent"
	}
	return "main"
}

// attributeCall fills the computed origin fields of chain for one non-orphan
// call and returns the call's thread key plus its effective turn (the
// origin turn, or the first-seen turn when the origin is unknown).
func attributeCall(chain *ToolChainCall, c ToolCall, firstSeen *auditTurn, prevInThread func(auditTurn) *auditTurn) (string, int) {
	if firstSeen == nil {
		chain.OriginUnknown = true
		if c.AgentID != "" {
			chain.OriginAgentID = c.AgentID
			chain.OriginSubagent = true
			return "agent:" + c.AgentID, 0
		}
		return "unknown", 0
	}
	thread := auditThreadKey(*firstSeen)
	if isResponseSource(c) {
		if firstSeen.AuditState != toolaudit.AuditStateSkipped {
			chain.OriginTurn = firstSeen.Turn
			chain.OriginRequestID = firstSeen.RequestID
			chain.OriginAgentID = firstSeen.AgentID
			chain.OriginSubagent = firstSeen.Subagent
			return thread, firstSeen.Turn
		}
	} else if prev := prevInThread(*firstSeen); prev != nil {
		chain.OriginTurn = prev.Turn
		chain.OriginRequestID = prev.RequestID
		chain.OriginAgentID = prev.AgentID
		chain.OriginSubagent = prev.Subagent
		return auditThreadKey(*prev), prev.Turn
	}
	// No usable origin turn: the call keeps its first-seen turn's identity
	// for grouping, but reports the origin as unknown.
	chain.OriginUnknown = true
	chain.OriginAgentID = firstSeen.AgentID
	chain.OriginSubagent = firstSeen.Subagent
	return thread, firstSeen.Turn
}

// isResponseSource reports whether a row was extracted from a response:
// an explicit response source, or a legacy Gemini response row whose
// source predates the column and is only visible in the call id prefix.
func isResponseSource(c ToolCall) bool {
	return c.Source == "response" ||
		(c.Source == "" && strings.HasPrefix(c.CallID, "gemini:resp:"))
}

func isGeminiResponse(c ToolCall) bool {
	return c.Pairing == "heuristic" && c.ToolName != "" && isResponseSource(c)
}

func isGeminiCandidate(c ToolCall) bool {
	if c.Pairing != "heuristic" || c.ToolName == "" {
		return false
	}
	if c.Source != "request" && c.Source != "" {
		return false
	}
	return !strings.HasPrefix(c.CallID, "gemini:resp:") &&
		!strings.HasPrefix(c.CallID, "gemini:orphan:")
}

// geminiDedup collapses a Gemini response-side heuristic row with the
// request-side row that recovers it in the immediately following
// non-skipped turn of the same thread: the result fields move into the
// response row (unless it already has a result) and the candidate drops.
// Matching is FIFO over identical name+arguments; unmatched rows stay.
func geminiDedup(work []ToolCall, turns []auditTurn, byRequest map[string]int, nextInThread func(auditTurn) *auditTurn) []ToolCall {
	type key struct{ request, name, arguments string }
	candidates := make(map[key][]int)
	for j, c := range work {
		if isGeminiCandidate(c) {
			k := key{c.RequestID, c.ToolName, c.Arguments}
			candidates[k] = append(candidates[k], j)
		}
	}
	dropped := make([]bool, len(work))
	for i := range work {
		resp := work[i]
		if !isGeminiResponse(resp) {
			continue
		}
		respTurn := turnOf(byRequest, turns, resp.RequestID)
		if respTurn == nil {
			continue
		}
		next := nextInThread(*respTurn)
		if next == nil {
			continue
		}
		k := key{next.RequestID, resp.ToolName, resp.Arguments}
		if queue := candidates[k]; len(queue) > 0 {
			j := queue[0]
			candidates[k] = queue[1:]
			cand := work[j]
			if work[i].ResultRequestID == "" {
				work[i].ResultCallID = cand.CallID
				work[i].Result = cand.Result
				work[i].ResultTruncated = cand.ResultTruncated
				work[i].ResultRequestID = cand.ResultRequestID
				work[i].IsError = cand.IsError
				work[i].ResultStatus = cand.ResultStatus
				work[i].ResultFingerprint = cand.ResultFingerprint
			}

			dropped[j] = true
		}
	}
	out := make([]ToolCall, 0, len(work))
	for i, c := range work {
		if !dropped[i] {
			out = append(out, c)
		}
	}
	return out
}

func loadAuditTurns(ctx context.Context, q timelineReader, conversationID string, limit int) ([]auditTurn, error) {
	rows, err := q.QueryContext(ctx, `SELECT
		r.request_id, r.subagent, r.agent_id, r.finish_reason, r.tool_audit_state, r.stream, COALESCE(r.audit_evidence,''),
		(c.request_id IS NOT NULL), COALESCE(c.has_body, 0), COALESCE(c.capture_origin, ''),
		COALESCE(c.sse_retention, ''), COALESCE(c.truncated_fields, '')
		FROM requests r
		LEFT JOIN request_captures c ON c.request_id = r.request_id
		WHERE r.conversation_id = ?
		ORDER BY r.ts ASC, r.seq ASC
		LIMIT ?`, conversationID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var turns []auditTurn
	for rows.Next() {
		var t auditTurn
		var subagent, hasCapture, hasBody, stream int
		var raw string
		if err := rows.Scan(&t.RequestID, &subagent, &t.AgentID, &t.FinishReason, &t.AuditState, &stream, &raw,
			&hasCapture, &hasBody, &t.CaptureOrigin, &t.SSERetention, &t.TruncatedFields); err != nil {
			return nil, err
		}
		if raw != "" {
			var e toolaudit.Evidence
			if json.Unmarshal([]byte(raw), &e) != nil || e.Coverage == "" {
				t.Coverage, t.Gaps = "unknown", []string{"tool_response_unavailable"}
			} else {
				t.Coverage, t.Gaps = e.Coverage, e.Gaps
			}
		} else if stream != 0 {
			// Rows predating assembly cannot attest to complete streams.
			t.Coverage, t.Gaps = "unknown", []string{"tool_response_unavailable"}
		}
		t.Subagent = subagent != 0
		t.HasCapture = hasCapture != 0
		t.HasBody = hasBody != 0
		turns = append(turns, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	return turns, nil
}
