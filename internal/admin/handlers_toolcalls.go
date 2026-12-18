package admin

import (
	"net/http"
	"strings"

	"github.com/ginuerzh/cuttle/internal/stats"
)

type toolCallsResponse struct {
	Calls          []stats.ToolCall `json:"calls"`
	TruncatedCalls bool             `json:"truncatedCalls"`
}

// handleToolCalls returns the tool-call timeline for one conversation or one
// request. conversation wins when both are supplied.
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

	var (
		calls     []stats.ToolCall
		truncated bool
		err       error
	)
	if convID != "" {
		calls, truncated, err = s.stats.ToolCallsByConversation(r.Context(), convID, limit)
	} else {
		calls, truncated, err = s.stats.ToolCallsByRequest(r.Context(), reqID, limit)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if calls == nil {
		calls = []stats.ToolCall{}
	}
	writeJSON(w, http.StatusOK, toolCallsResponse{Calls: calls, TruncatedCalls: truncated})
}
