package admin

import (
	"net/http"
	"strings"

	"github.com/ginuerzh/cuttle/internal/stats"
)

type toolCallsResponse struct {
	Calls          []stats.ToolChainCall        `json:"calls"`
	TruncatedCalls bool                         `json:"truncatedCalls"`
	Completeness   *stats.ToolAuditCompleteness `json:"completeness,omitempty"`
	Evidence       *stats.ToolAuditEvidence     `json:"evidence,omitempty"`
}

// handleToolCalls returns the tool-call timeline for one conversation or one
// request. conversation wins when both are supplied. Conversation responses
// also carry the tool-audit completeness verdict and capture evidence;
// request responses omit both.
func (s *Server) handleToolCalls(w http.ResponseWriter, r *http.Request) {
	if s.stats == nil {
		writeError(w, http.StatusServiceUnavailable, "stats disabled")
		return
	}
	q := r.URL.Query()
	convID := strings.TrimSpace(q.Get("conversation"))
	reqID := strings.TrimSpace(q.Get("request"))
	if convID == "" && reqID == "" {
		writeError(w, http.StatusBadRequest, "conversation or request is required")
		return
	}
	limit := atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}

	resp := toolCallsResponse{Calls: []stats.ToolChainCall{}}
	if convID != "" {
		audit, err := s.stats.ToolAuditConversation(r.Context(), convID, limit)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if audit != nil {
			resp.Calls = audit.Calls
			resp.TruncatedCalls = audit.TruncatedCalls
			completeness := audit.Completeness
			if completeness.Gaps == nil {
				completeness.Gaps = []stats.ToolAuditGap{}
			}
			resp.Completeness = &completeness
			evidence := audit.Evidence
			resp.Evidence = &evidence
		} else {
			resp.Completeness = &stats.ToolAuditCompleteness{Verdict: "unknown", Gaps: []stats.ToolAuditGap{}}
			resp.Evidence = &stats.ToolAuditEvidence{}
		}
	} else {
		calls, truncated, err := s.stats.ToolCallsByRequest(r.Context(), reqID, limit)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		resp.TruncatedCalls = truncated
		for _, c := range calls {
			resp.Calls = append(resp.Calls, stats.ToolChainCall{ToolCall: c})
		}
	}
	if resp.Calls == nil {
		resp.Calls = []stats.ToolChainCall{}
	}
	writeJSON(w, http.StatusOK, resp)
}
