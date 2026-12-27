package stats

import "github.com/ginuerzh/cuttle/internal/toolaudit"

type builtToolCall struct {
	row       ToolCall
	hasCall   bool
	hasResult bool
}

// buildToolCallRows converts the extracted tool facts into store rows. Calls
// are emitted in document order first (capped at MaxCallsPerRequest), then any
// result whose call was not in this request. Truncated fields keep the marker
// flags so the audit surface can report partial data.
func buildToolCallRows(req Request, fact Fact) []builtToolCall {
	if len(fact.ToolCalls) == 0 && len(fact.ToolResults) == 0 {
		return nil
	}
	scope := req.ConversationID
	if scope == "" {
		scope = "req:" + req.ID
	}
	results := make(map[string]toolaudit.Result, len(fact.ToolResults))
	for _, r := range fact.ToolResults {
		results[r.CallID] = r
	}
	used := make(map[string]bool, len(fact.ToolResults))

	var out []builtToolCall
	for _, c := range fact.ToolCalls {
		if len(out) >= toolaudit.MaxCallsPerRequest {
			break
		}
		name, nameTrunc := toolaudit.TruncateBytes(c.ToolName, toolaudit.MaxToolNameBytes)
		if nameTrunc && fact.AuditEvidence != nil {
			fact.AuditEvidence.Gap("tool_name_truncated")
		}
		args, argsTrunc := toolaudit.TruncateBytes(c.Arguments, toolaudit.MaxArgumentsBytes)
		source := "request"
		if c.FromResponse {
			source = "response"
		}
		row := ToolCall{
			Scope:              scope,
			CallID:             c.CallID,
			RequestID:          req.ID,
			ConversationID:     req.ConversationID,
			AgentID:            req.AgentID,
			ToolName:           name,
			Arguments:          args,
			ArgumentsTruncated: argsTrunc,
			Pairing:            c.Pairing,
			Source:             source,
			ResponseOrdinal:    c.Ordinal,
			TS:                 req.TS,
		}
		if c.Arguments != "" {
			row.ArgumentsFingerprint = toolaudit.ArgumentsFingerprint(c.Arguments)
		}
		b := builtToolCall{row: row, hasCall: true}
		if r, ok := results[c.CallID]; ok {
			b.setResult(req.ID, r)
			used[c.CallID] = true
		}
		out = append(out, b)
	}
	for _, r := range fact.ToolResults {
		if len(out) >= toolaudit.MaxCallsPerRequest {
			break
		}
		if used[r.CallID] {
			continue
		}
		b := builtToolCall{row: ToolCall{
			Scope: scope, CallID: r.CallID, RequestID: req.ID, ConversationID: req.ConversationID, AgentID: req.AgentID, Source: "request", TS: req.TS,
		}}
		b.setResult(req.ID, r)
		out = append(out, b)
	}
	if len(fact.ToolCalls)+len(results)-len(used) > len(out) && fact.AuditEvidence != nil {
		fact.AuditEvidence.Gap("tool_row_limit")
	}
	return out
}

func (b *builtToolCall) setResult(requestID string, r toolaudit.Result) {
	b.row.Result, b.row.ResultTruncated = toolaudit.TruncateBytes(r.Result, toolaudit.MaxArgumentsBytes)
	b.row.ResultRequestID = requestID
	b.row.IsError = r.IsError
	b.row.ResultFingerprint = r.Fingerprint
	b.row.ResultStatus = r.Status
	if r.IsError {
		b.row.ResultStatus = "error"
	}
	b.hasResult = true
}

func toolCallRows(built []builtToolCall) []ToolCall {
	out := make([]ToolCall, len(built))
	for i, b := range built {
		out[i] = b.row
	}
	return out
}
